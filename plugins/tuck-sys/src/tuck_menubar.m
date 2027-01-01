#import <ApplicationServices/ApplicationServices.h>
#import <Cocoa/Cocoa.h>
#import <CoreFoundation/CoreFoundation.h>
#import <CoreGraphics/CoreGraphics.h>

#include <dlfcn.h>
#include <math.h>
#include <stdatomic.h>
#include <stdbool.h>
#include <stddef.h>
#include <stdint.h>
#include <stdlib.h>
#include <string.h>
#include <unistd.h>

// =========================================================================
// Clean-room Native MenuBar Organizer (Three-Zone NSStatusItems, Ordered
// Event Queue, Graded Conflict Detection, Geometry Fast-Path, Bounded AX
// Identity Cache, On-Demand Icon Capture, Safe Minimized Physical Cmd+Drag)
// =========================================================================

typedef CGImageRef (*tuck_CGWindowListCreateImageFn)(CGRect, CGWindowListOption, CGWindowID, CGWindowImageOption);
typedef uint32_t TuckCGSConnectionID;
typedef TuckCGSConnectionID (*tuck_CGSMainConnectionIDFn)(void);
typedef CGError (*tuck_CGSGetScreenRectForWindowFn)(TuckCGSConnectionID cid, CGWindowID wid, CGRect *outRect);

static tuck_CGWindowListCreateImageFn tuckGetCGWindowListCreateImage(void) {
    static tuck_CGWindowListCreateImageFn fn = NULL;
    static dispatch_once_t onceToken;
    dispatch_once(&onceToken, ^{
        void *handle = dlopen("/System/Library/Frameworks/CoreGraphics.framework/CoreGraphics", RTLD_LAZY);
        if (handle) {
            fn = (tuck_CGWindowListCreateImageFn)dlsym(handle, "CGWindowListCreateImage");
        }
    });
    return fn;
}

static BOOL tuckGetWindowFrameCGS(CGWindowID wid, CGRect *outRect) {
    if (wid == 0 || !outRect) return NO;
    static tuck_CGSMainConnectionIDFn mainConnFn = NULL;
    static tuck_CGSGetScreenRectForWindowFn getRectFn = NULL;
    static dispatch_once_t onceToken;
    dispatch_once(&onceToken, ^{
        void *handle = dlopen("/System/Library/Frameworks/CoreGraphics.framework/CoreGraphics", RTLD_LAZY);
        if (handle) {
            mainConnFn = (tuck_CGSMainConnectionIDFn)dlsym(handle, "CGSMainConnectionID");
            getRectFn = (tuck_CGSGetScreenRectForWindowFn)dlsym(handle, "CGSGetScreenRectForWindow");
        }
    });
    if (mainConnFn && getRectFn) {
        CGRect rect = CGRectZero;
        if (getRectFn(mainConnFn(), wid, &rect) == kCGErrorSuccess &&
            !CGRectIsNull(rect) &&
            isfinite(rect.origin.x) && isfinite(rect.origin.y) &&
            isfinite(rect.size.width) && isfinite(rect.size.height) &&
            rect.size.height > 0.0) {
            *outRect = rect;
            return YES;
        }
    }
    CFArrayRef arr = CGWindowListCopyWindowInfo(kCGWindowListOptionIncludingWindow, wid);
    if (!arr) return NO;
    BOOL found = NO;
    NSArray *list = (__bridge NSArray *)arr;
    if (list.count > 0 && [list[0] isKindOfClass:[NSDictionary class]]) {
        NSDictionary *win = (NSDictionary *)list[0];
        id boundsObj = win[(id)kCGWindowBounds];
        CGRect rect = CGRectZero;
        if ([boundsObj isKindOfClass:[NSDictionary class]] &&
            CGRectMakeWithDictionaryRepresentation((__bridge CFDictionaryRef)boundsObj, &rect) &&
            isfinite(rect.origin.x) && isfinite(rect.origin.y) &&
            isfinite(rect.size.width) && isfinite(rect.size.height) &&
            rect.size.height > 0.0) {
            *outRect = rect;
            found = YES;
        }
    }
    CFRelease(arr);
    return found;
}

static atomic_uint_fast64_t gTuckMenuBarTriggerSeq = 0;
static atomic_bool gTuckMenuBarEnabled = false;
static atomic_bool gTuckHiddenCollapsed = true;
static atomic_bool gTuckAlwaysHiddenEnabled = false;
static atomic_bool gTuckAlwaysHiddenCollapsed = true;
static atomic_bool gTuckSyntheticDragActive = false;
static atomic_int gTuckHoverDelayMs = 250;
// Highest non-zero controller generation accepted by tuck_menubar_set_controller_v2.
// Stale calls (generation < gTuckControllerGen) are dropped synchronously before dispatch
// AND re-checked on the main queue so late enable calls can never recreate ghost NSStatusItems.
static atomic_uint_fast64_t gTuckControllerGen = 0;

static atomic_uint gTuckSepWindowNumber = 0;
static atomic_uint gTuckSpacerWindowNumber = 0;
static atomic_uint gTuckAHSepWindowNumber = 0;
static atomic_uint gTuckAHSpacerWindowNumber = 0;
static atomic_uint gTuckOwnTrayWindowNumber = 0;
static atomic_int gTuckOwnTrayX = 0;
static atomic_int gTuckOwnTrayW = 0;
static atomic_bool gTuckOwnTrayValid = false;

// Ordered event queue (replaces 120ms polling ticker).
static NSCondition *gTuckEventCond = nil;
static NSMutableArray<NSDictionary *> *gTuckEventQueue = nil;
static atomic_bool gTuckEventWakeFlag = false;
static const NSUInteger kTuckMaxEventQueue = 64;

// In-memory icon pixel cache with version/TTL & explicit clear on permission loss.
static NSLock *gTuckIconCacheLock = nil;
static NSMutableDictionary<NSString *, NSDictionary *> *gTuckIconPixelCache = nil;
static NSMutableArray<NSString *> *gTuckIconCacheOrder = nil;
static const NSUInteger kTuckMaxIconCacheEntries = 64;
static const NSTimeInterval kTuckIconCacheTTL = 60.0;

// Bounded AX identity cache (maps CGWindowID -> resolved source app/bundle/title/disambiguator).
static NSLock *gTuckAXCacheLock = nil;
static NSMutableDictionary<NSNumber *, NSDictionary *> *gTuckAXByWID = nil;
static NSMutableDictionary<NSNumber *, NSNumber *> *gTuckAXNoExtrasExpiry = nil;
static NSMutableSet<NSNumber *> *gTuckAXKnownExtrasPIDs = nil;
static uint64_t gTuckAXLastWinSig = 0;
static CFAbsoluteTime gTuckAXCacheUpdatedAt = 0;
static const NSTimeInterval kTuckAXCacheTTL = 30.0;
static const NSTimeInterval kTuckAXNoExtrasTTL = 10.0;

// Short-TTL caches for slow OS IPC queries in the geometry hot path (invalidated on workspace/permission events).
static NSLock *gTuckProbeCacheLock = nil;
static BOOL gTuckCachedScreenCap = NO;
static CFAbsoluteTime gTuckCachedScreenCapAt = 0;
static NSArray<NSString *> *gTuckCachedCompetitorApps = nil;
static CFAbsoluteTime gTuckCachedCompetitorAppsAt = 0;
static BOOL gTuckCachedAutoHide = NO;
static CFAbsoluteTime gTuckCachedAutoHideAt = 0;

// Cached screen & notch metrics updated on main thread.
static NSLock *gTuckScreenMetricsLock = nil;
static CGDirectDisplayID gTuckNotchDispID = kCGNullDirectDisplay;
static int gTuckPrimaryScreenW = 0;
static int gTuckPrimaryNotchLeftX = 0;
static int gTuckPrimaryNotchRightX = 0;

// Cached Cocoa-coordinate menu bar hit bands (pure C array: zero [NSScreen screens] IPC on pointer events).
#define kTuckMaxCachedScreenBands 16
typedef struct {
    CGFloat minX;
    CGFloat maxX;
    CGFloat barBottomY;
    CGFloat maxY;
} TuckScreenBand;
static TuckScreenBand gTuckScreenBands[kTuckMaxCachedScreenBands];
static int gTuckScreenBandCount = 0;

// Main-thread NSStatusItems, monitors, and state diffs.
static NSStatusItem *gTuckSeparatorItem = nil;
static NSStatusItem *gTuckSpacerItem = nil;
static NSStatusItem *gTuckAHSeparatorItem = nil;
static NSStatusItem *gTuckAHSpacerItem = nil;

static BOOL gTuckMoveOverrideActive = NO;
static BOOL gTuckMoveOverrideCompactSep = NO;
static BOOL gTuckMoveOverrideAnchorSpacer = NO;
static BOOL gTuckMoveOverrideAnchorAHSpacer = NO;
static atomic_int_fast64_t gTuckScrombleSeq = 1;

static NSString *gTuckInstalledTrigger = nil;
static NSString *gTuckAppliedStyle = nil;
static BOOL gTuckHasAppliedSeparatorOnce = NO;
static BOOL gTuckLastSeparatorCollapsed = YES;
static BOOL gTuckLastShowDragMarkers = NO;
static BOOL gTuckTuckBarExpanded = NO;
static NSTrackingArea *gTuckSeparatorTrackingArea = nil;
static dispatch_source_t gTuckWhaleAnimTimer = nil;
static CFAbsoluteTime gTuckWhaleAnimStartAt = 0;
static double gTuckWhaleAnimDuration = 0.42;
static double gTuckWhaleAnimFromCollapsed = 1.0;
static double gTuckWhaleAnimToCollapsed = 1.0;
static BOOL gTuckWhaleAnimIsHoverPulse = NO;
static NSImage *gTuckWhaleStaticLeftImg = nil;
static NSImage *gTuckWhaleStaticRightImg = nil;
static BOOL gTuckWorkspaceObserversInstalled = NO;
static BOOL gTuckLeaveBarMonitorActive = NO;
static BOOL gTuckMouseWasInBar = NO;
static BOOL gTuckSysCmdDragInProgress = NO;
static uint64_t gTuckSysDragSeq = 0;
static CGPoint gTuckSysDragStartCocoaPt = {0, 0};
static BOOL gTuckSysDragMoved = NO;
static uint32_t gTuckSysDragHitWID = 0;
static uint64_t gTuckHoverToken = 0;
static BOOL gTuckHoverArmed = YES;
static CFAbsoluteTime gTuckLastScrollEventAt = 0;
static uint64_t gTuckOrderVerifyToken = 0;
static CFAbsoluteTime gTuckLastOrderRebuildAt = 0;
static NSInteger gTuckOrderAnomalyStreak = 0;
static const double kTuckOrderRebuildCooldownSec = 5.0;

static id gTuckHoverGlobalMonitor = nil;
static id gTuckHoverLocalMonitor = nil;
static id gTuckScrollGlobalMonitor = nil;
static id gTuckScrollLocalMonitor = nil;
static id gTuckSysDragGlobalMonitor = nil;
static id gTuckSysDragLocalMonitor = nil;
static id gTuckLeaveGlobalMonitor = nil;
static id gTuckLeaveLocalMonitor = nil;

static id gTuckObsLaunch = nil;
static id gTuckObsTerminate = nil;
static id gTuckObsSpace = nil;
static id gTuckObsScreen = nil;

static inline NSNumber *tuckJSONBool(BOOL v) {
    return [NSNumber numberWithBool:v ? YES : NO];
}

static char *tuck_mb_strdup_nsstring(NSString *str, const char *fallback) {
    const char *cstr = str ? [str UTF8String] : NULL;
    if (!cstr) {
        cstr = fallback ? fallback : "";
    }
    return strdup(cstr);
}

static BOOL tuckReadDoubleFromDict(NSDictionary<NSString *, id> *dict, NSString *key, double *outVal) {
    if (!dict || !key) return NO;
    id obj = dict[key];
    if (!obj) return NO;
    double v = 0.0;
    if ([obj isKindOfClass:[NSNumber class]]) {
        if (CFGetTypeID((__bridge CFTypeRef)obj) == CFBooleanGetTypeID()) {
            return NO;
        }
        v = [obj doubleValue];
    } else if ([obj isKindOfClass:[NSString class]]) {
        NSString *trimmed = [(NSString *)obj stringByTrimmingCharactersInSet:[NSCharacterSet whitespaceAndNewlineCharacterSet]];
        if (trimmed.length == 0) return NO;
        const char *cstr = [trimmed UTF8String];
        if (!cstr || cstr[0] == '\0') return NO;
        char *endptr = NULL;
        errno = 0;
        v = strtod(cstr, &endptr);
        if (errno != 0 || endptr == cstr || (endptr && *endptr != '\0')) {
            return NO;
        }
    } else {
        return NO;
    }
    if (!isfinite(v)) return NO;
    if (outVal) *outVal = v;
    return YES;
}

static void tuckRunOnMainSyncIfAppRunning(dispatch_block_t block) {
    if (!block) return;
    if ([NSThread isMainThread]) {
        block();
    } else if (NSApp != nil) {
        dispatch_sync(dispatch_get_main_queue(), block);
    }
}

static void tuckEnsureMenuBarState(void) {
    static dispatch_once_t onceToken;
    dispatch_once(&onceToken, ^{
        gTuckEventCond = [[NSCondition alloc] init];
        gTuckEventQueue = [NSMutableArray array];
        gTuckIconCacheLock = [[NSLock alloc] init];
        gTuckIconPixelCache = [NSMutableDictionary dictionary];
        gTuckIconCacheOrder = [NSMutableArray array];
        gTuckAXCacheLock = [[NSLock alloc] init];
        gTuckAXByWID = [NSMutableDictionary dictionary];
        gTuckAXNoExtrasExpiry = [NSMutableDictionary dictionary];
        gTuckAXKnownExtrasPIDs = [NSMutableSet set];
        gTuckProbeCacheLock = [[NSLock alloc] init];
        gTuckScreenMetricsLock = [[NSLock alloc] init];
    });
}

static void tuckPushMenuBarEvent(NSDictionary *ev) {
    if (!ev) return;
    tuckEnsureMenuBarState();
    [gTuckEventCond lock];
    @try {
        if (gTuckEventQueue.count >= kTuckMaxEventQueue) {
            [gTuckEventQueue removeObjectAtIndex:0];
        }
        [gTuckEventQueue addObject:ev];
        [gTuckEventCond signal];
    } @finally {
        [gTuckEventCond unlock];
    }
}

static void tuckCurrentSeparatorAnchor(int *outX, int *outY, uint32_t *outDispID) {
    int ax = 0, ay = 32;
    uint32_t disp = (uint32_t)CGMainDisplayID();
    if (gTuckSeparatorItem && gTuckSeparatorItem.button && gTuckSeparatorItem.button.window) {
        NSWindow *win = gTuckSeparatorItem.button.window;
        NSRect wf = win.frame;
        NSScreen *sc = win.screen ?: [[NSScreen screens] firstObject];
        if (sc) {
            NSNumber *num = sc.deviceDescription[@"NSScreenNumber"];
            if (num) disp = [num unsignedIntValue];
            CGRect cgB = CGDisplayBounds((CGDirectDisplayID)disp);
            CGFloat relX = NSMidX(wf) - sc.frame.origin.x;
            CGFloat relTop = NSMaxY(sc.frame) - NSMinY(wf);
            ax = (int)llround(cgB.origin.x + relX);
            ay = (int)llround(cgB.origin.y + relTop);
        }
    }
    if (outX) *outX = ax;
    if (outY) *outY = ay;
    if (outDispID) *outDispID = disp;
}

static void tuckRefreshPrimaryScreenMetricsOnMain(void) {
    tuckEnsureMenuBarState();
    NSArray<NSScreen *> *screens = [NSScreen screens];
    NSScreen *primary = [screens firstObject];
    if (!primary) return;
    int sw = (int)llround(primary.frame.size.width);
    int nl = 0, nr = 0;
    CGDirectDisplayID notchDisp = kCGNullDirectDisplay;
    int bandCount = 0;
    for (NSScreen *sc in screens) {
        if (bandCount < kTuckMaxCachedScreenBands) {
            NSRect f = sc.frame;
            gTuckScreenBands[bandCount].minX = NSMinX(f) - 2.0;
            gTuckScreenBands[bandCount].maxX = NSMaxX(f) + 2.0;
            gTuckScreenBands[bandCount].barBottomY = NSMaxY(f) - 44.0;
            gTuckScreenBands[bandCount].maxY = NSMaxY(f) + 4.0;
            bandCount++;
        }
        if (@available(macOS 12.0, *)) {
            if (notchDisp == kCGNullDirectDisplay && sc.safeAreaInsets.top > 0) {
                NSRect auxL = sc.auxiliaryTopLeftArea;
                NSRect auxR = sc.auxiliaryTopRightArea;
                if (auxL.size.width > 0 && auxR.size.width > 0) {
                    NSNumber *num = sc.deviceDescription[@"NSScreenNumber"];
                    notchDisp = num ? (CGDirectDisplayID)[num unsignedIntValue] : CGMainDisplayID();
                    CGRect cgB = CGDisplayBounds(notchDisp);
                    nl = (int)llround(cgB.origin.x + (NSMaxX(auxL) - sc.frame.origin.x));
                    nr = (int)llround(cgB.origin.x + (NSMinX(auxR) - sc.frame.origin.x));
                }
            }
        }
    }
    gTuckScreenBandCount = bandCount;
    [gTuckScreenMetricsLock lock];
    gTuckNotchDispID = notchDisp;
    gTuckPrimaryScreenW = sw;
    gTuckPrimaryNotchLeftX = nl;
    gTuckPrimaryNotchRightX = nr;
    [gTuckScreenMetricsLock unlock];
}

// Forward declarations for native whale-tail separator renderer & animation control.
static void tuckStopWhaleAnimTimer(void);
static void tuckStartWhaleHoverPulse(void);
static void tuckUpdateStatusItemWindowNumbers(void);

@interface TuckMenuBarButtonTarget : NSObject
- (void)onSeparatorClick:(id)sender;
- (void)mouseEntered:(NSEvent *)event;
- (void)mouseExited:(NSEvent *)event;
@end

@implementation TuckMenuBarButtonTarget
- (void)onSeparatorClick:(id)sender {
    (void)sender;
    @autoreleasepool {
        @try {
            atomic_fetch_add(&gTuckMenuBarTriggerSeq, 1);
            int ax = 0, ay = 32;
            uint32_t disp = 0;
            tuckCurrentSeparatorAnchor(&ax, &ay, &disp);
            BOOL optHeld = (([NSEvent modifierFlags] & NSEventModifierFlagOption) != 0);
            if (optHeld && atomic_load(&gTuckAlwaysHiddenEnabled)) {
                tuckPushMenuBarEvent(@{
                    @"type": @"toggle_always_hidden",
                    @"source": @"option_click",
                    @"anchor_x": @(ax),
                    @"anchor_y": @(ay),
                    @"display_id": @(disp),
                });
                return;
            }
            tuckPushMenuBarEvent(@{
                @"type": @"toggle",
                @"source": @"click",
                @"anchor_x": @(ax),
                @"anchor_y": @(ay),
                @"display_id": @(disp),
            });
        } @catch (NSException *ex) {
            (void)ex;
        }
    }
}

- (void)mouseEntered:(NSEvent *)event {
    (void)event;
    @autoreleasepool {
        @try {
            tuckStartWhaleHoverPulse();
        } @catch (NSException *ex) {
            (void)ex;
        }
    }
}

- (void)mouseExited:(NSEvent *)event {
    (void)event;
}
@end

static TuckMenuBarButtonTarget *gTuckSeparatorTarget = nil;

static inline double tuckClampD(double v, double lo, double hi) {
    return v < lo ? lo : (v > hi ? hi : v);
}

static BOOL tuckReduceMotionEnabled(void) {
    NSWorkspace *ws = [NSWorkspace sharedWorkspace];
    if (ws && [ws respondsToSelector:@selector(accessibilityDisplayShouldReduceMotion)]) {
        return ws.accessibilityDisplayShouldReduceMotion;
    }
    return NO;
}

// The 16 pt silhouette leaves 1 pt inside the template and 4 pt outside
// on each side. Text and drag markers still use AppKit sizing.
static const CGFloat kTuckWhaleImageSize = 18.0;
static const CGFloat kTuckWhaleSlotWidth = 26.0;

static CGFloat tuckSeparatorLength(NSString *style, BOOL showDragMarkers) {
    if (gTuckMoveOverrideCompactSep) return 16.0;
    if (!showDragMarkers && [style isEqualToString:@"whale"]) return kTuckWhaleSlotWidth;
    return NSVariableStatusItemLength;
}

// The AppKit template and offscreen renderer both use a top-left origin.
void tuck_menubar_draw_whale_tail_cg(
    CGContextRef ctx,
    CGFloat width,
    CGFloat height,
    double from_collapsed,
    double to_collapsed,
    double progress,
    double hover_pulse,
    int32_t dark_mode
) {
    if (!ctx || width <= 0.0 || height <= 0.0) return;

    double p = tuckClampD(progress, 0.0, 1.0);
    double from = from_collapsed > 0.5 ? -1.0 : 1.0; // Left = collapsed.
    double to = to_collapsed > 0.5 ? -1.0 : 1.0;
    double dir = from + (to - from) * (0.5 - 0.5 * cos(M_PI * p));
    double lift = (from == to ? 0.0 : 1.2 * sin(M_PI * p))
                + 0.45 * sin(M_PI * tuckClampD(hover_pulse, 0.0, 1.0));
    CGFloat scale = fmin(width, height) / kTuckWhaleImageSize;
    CGFloat ink = dark_mode ? 1.0 : 0.0;
    CGContextSaveGState(ctx);
    CGContextTranslateCTM(ctx, width * 0.5, height * 0.5);
    CGContextScaleCTM(ctx, scale, scale);
    CGContextTranslateCTM(ctx, -9.0, -9.0);
    CGContextSetRGBFillColor(ctx, ink, ink, ink, 1);
    CGContextSetRGBStrokeColor(ctx, ink, ink, ink, 1);

    // Trace the flukes in their local coordinates, then finish the same
    // path in image coordinates so the base always rests above the wave.
    CGFloat base = 9.0 - 2.7 * dir;
    CGAffineTransform pivot = CGAffineTransformMakeTranslation(9.0 + 0.72 * dir, 7.25 - lift);
    pivot = CGAffineTransformScale(CGAffineTransformRotate(pivot, 0.38 * dir), 0.86, 0.95);
    CGPoint neck = CGPointApplyAffineTransform(CGPointMake(-1.85, 0.9), pivot);
    CGContextBeginPath(ctx);
    CGContextMoveToPoint(ctx, base - 2.8, 12.8);
    CGContextAddCurveToPoint(ctx, base - 1.5, 11.75, 7.2 + 0.4 * dir, 9.2 - lift, neck.x, neck.y);
    CGContextSaveGState(ctx);
    CGContextConcatCTM(ctx, pivot);
    CGContextAddCurveToPoint(ctx, -3.0, 0.2, -6.8, 0.6, -7.5, -2.85);
    CGContextAddCurveToPoint(ctx, -7.7, -3.65, -7.5, -4.0, -6.7, -3.95);
    CGContextAddCurveToPoint(ctx, -3.6, -3.85, -1.6, -3.35, 0.0, -1.1);
    CGContextAddCurveToPoint(ctx, 1.6, -3.35, 3.6, -3.85, 6.7, -3.95);
    CGContextAddCurveToPoint(ctx, 7.5, -4.0, 7.7, -3.65, 7.5, -2.85);
    CGContextAddCurveToPoint(ctx, 6.8, 0.6, 3.0, 0.2, 1.85, 0.9);
    CGContextRestoreGState(ctx);
    CGContextAddCurveToPoint(ctx, 10.8 + 0.4 * dir, 9.2 - lift, base + 1.5, 11.75, base + 2.8, 12.8);
    CGContextClosePath(ctx);
    CGContextFillPath(ctx);

    CGContextSetLineWidth(ctx, 1.6);
    CGContextSetLineCap(ctx, kCGLineCapRound);
    CGContextMoveToPoint(ctx, 1.8, 15.25);
    CGContextAddCurveToPoint(ctx, 6.6, 13.7, 11.4, 16.8, 16.2, 15.25);
    CGContextStrokePath(ctx);
    CGContextRestoreGState(ctx);
}

static NSImage *tuckCreateWhaleTailTemplateImage(
    double fromCollapsed,
    double toCollapsed,
    double progress,
    double hoverPulse
) {
    NSSize sz = NSMakeSize(kTuckWhaleImageSize, kTuckWhaleImageSize);
    NSImage *img = [NSImage imageWithSize:sz flipped:YES drawingHandler:^BOOL(NSRect dstRect) {
        CGContextRef ctx = [[NSGraphicsContext currentContext] CGContext];
        if (!ctx) return NO;
        tuck_menubar_draw_whale_tail_cg(
            ctx,
            dstRect.size.width,
            dstRect.size.height,
            fromCollapsed,
            toCollapsed,
            progress,
            hoverPulse,
            0
        );
        return YES;
    }];
    img.template = YES;
    return img;
}

static NSImage *tuckCachedStaticWhaleTailImage(BOOL collapsed) {
    if (collapsed) {
        if (!gTuckWhaleStaticLeftImg) {
            gTuckWhaleStaticLeftImg = tuckCreateWhaleTailTemplateImage(1.0, 1.0, 1.0, 0.0);
        }
        return gTuckWhaleStaticLeftImg;
    }
    if (!gTuckWhaleStaticRightImg) {
        gTuckWhaleStaticRightImg = tuckCreateWhaleTailTemplateImage(0.0, 0.0, 1.0, 0.0);
    }
    return gTuckWhaleStaticRightImg;
}

static void tuckStopWhaleAnimTimer(void) {
    if (gTuckWhaleAnimTimer != nil) {
        dispatch_source_cancel(gTuckWhaleAnimTimer);
        gTuckWhaleAnimTimer = nil;
    }
    gTuckWhaleAnimIsHoverPulse = NO;
}

static void tuckClearSeparatorTrackingArea(void) {
    if (gTuckSeparatorTrackingArea != nil && gTuckSeparatorItem && gTuckSeparatorItem.button) {
        [gTuckSeparatorItem.button removeTrackingArea:gTuckSeparatorTrackingArea];
    }
    gTuckSeparatorTrackingArea = nil;
}

static void tuckInstallSeparatorTrackingArea(NSStatusBarButton *btn) {
    if (!btn || !gTuckSeparatorTarget) return;
    tuckClearSeparatorTrackingArea();
    NSTrackingAreaOptions opts = NSTrackingMouseEnteredAndExited | NSTrackingActiveAlways | NSTrackingInVisibleRect;
    gTuckSeparatorTrackingArea = [[NSTrackingArea alloc] initWithRect:NSZeroRect options:opts owner:gTuckSeparatorTarget userInfo:nil];
    [btn addTrackingArea:gTuckSeparatorTrackingArea];
}

static void tuckRunWhaleAnim(double fromCollapsed, double toCollapsed, double durationSec, BOOL isHoverPulse) {
    tuckStopWhaleAnimTimer();
    if (!gTuckSeparatorItem || !gTuckSeparatorItem.button) return;
    if (tuckReduceMotionEnabled()) {
        gTuckSeparatorItem.button.image = tuckCachedStaticWhaleTailImage(toCollapsed > 0.5);
        return;
    }

    gTuckWhaleAnimStartAt = CFAbsoluteTimeGetCurrent();
    gTuckWhaleAnimDuration = durationSec > 0.05 ? durationSec : 0.42;
    gTuckWhaleAnimFromCollapsed = fromCollapsed;
    gTuckWhaleAnimToCollapsed = toCollapsed;
    gTuckWhaleAnimIsHoverPulse = isHoverPulse;

    dispatch_source_t timer = dispatch_source_create(DISPATCH_SOURCE_TYPE_TIMER, 0, 0, dispatch_get_main_queue());
    if (!timer) {
        gTuckSeparatorItem.button.image = tuckCachedStaticWhaleTailImage(toCollapsed > 0.5);
        return;
    }
    gTuckWhaleAnimTimer = timer;
    uint64_t intervalNs = (uint64_t)llround(1000000000.0 / 60.0);
    dispatch_source_set_timer(timer, DISPATCH_TIME_NOW, intervalNs, 1000000ULL);
    dispatch_source_set_event_handler(timer, ^{
        @autoreleasepool {
            @try {
                if (gTuckWhaleAnimTimer != timer || !gTuckSeparatorItem || !gTuckSeparatorItem.button ||
                    !gTuckAppliedStyle || ![gTuckAppliedStyle isEqualToString:@"whale"] || gTuckLastShowDragMarkers) {
                    tuckStopWhaleAnimTimer();
                    return;
                }
                double elapsed = CFAbsoluteTimeGetCurrent() - gTuckWhaleAnimStartAt;
                double p = tuckClampD(elapsed / gTuckWhaleAnimDuration, 0.0, 1.0);
                if (p >= 1.0) {
                    gTuckSeparatorItem.button.image = tuckCachedStaticWhaleTailImage(gTuckWhaleAnimToCollapsed > 0.5);
                    tuckStopWhaleAnimTimer();
                    return;
                }
                if (gTuckWhaleAnimIsHoverPulse) {
                    gTuckSeparatorItem.button.image = tuckCreateWhaleTailTemplateImage(
                        gTuckWhaleAnimToCollapsed, gTuckWhaleAnimToCollapsed, 1.0, p);
                } else {
                    gTuckSeparatorItem.button.image = tuckCreateWhaleTailTemplateImage(
                        gTuckWhaleAnimFromCollapsed, gTuckWhaleAnimToCollapsed, p, 0.0);
                }
            } @catch (NSException *ex) {
                (void)ex;
                tuckStopWhaleAnimTimer();
            }
        }
    });
    dispatch_resume(timer);
}

static void tuckStartWhaleHoverPulse(void) {
    if (!atomic_load(&gTuckMenuBarEnabled)) return;
    if (!gTuckAppliedStyle || ![gTuckAppliedStyle isEqualToString:@"whale"]) return;
    if (gTuckLastShowDragMarkers) return;
    if (tuckReduceMotionEnabled()) return;
    // Do not interrupt an active Left <-> Right transition animation.
    if (gTuckWhaleAnimTimer != nil && !gTuckWhaleAnimIsHoverPulse) return;
    double cur = gTuckLastSeparatorCollapsed ? 1.0 : 0.0;
    tuckRunWhaleAnim(cur, cur, 0.28, YES);
}

static NSString *tuckSeparatorTitle(const char *style, int32_t collapsed, int32_t showDragMarkers) {
    if (showDragMarkers) {
        return @"‹│";
    }
    if (style && strcmp(style, "dots") == 0) {
        return collapsed ? @"•••" : @"•";
    }
    if (style && strcmp(style, "whale") == 0) {
        return @"";
    }
    return collapsed ? @"‹" : @"›";
}

static void tuckApplySeparatorVisual(
    NSStatusBarButton *btn,
    NSString *styleStr,
    BOOL collapsed,
    BOOL showDragMarkers,
    BOOL allowAnimate
) {
    if (!btn) return;
    BOOL useWhaleImage = (!showDragMarkers && [styleStr isEqualToString:@"whale"]);
    BOOL prevCollapsed = gTuckLastSeparatorCollapsed;
    BOOL prevWasWhale = (gTuckAppliedStyle != nil && [gTuckAppliedStyle isEqualToString:@"whale"] && !gTuckLastShowDragMarkers);

    gTuckAppliedStyle = [styleStr copy];
    gTuckLastSeparatorCollapsed = collapsed;
    gTuckLastShowDragMarkers = showDragMarkers;

    if (useWhaleImage) {
        btn.title = @"";
        btn.imagePosition = NSImageOnly;
        BOOL shouldAnim = allowAnimate && gTuckHasAppliedSeparatorOnce && prevWasWhale &&
                          (prevCollapsed != collapsed) && !tuckReduceMotionEnabled();
        if (shouldAnim) {
            tuckRunWhaleAnim(prevCollapsed ? 1.0 : 0.0, collapsed ? 1.0 : 0.0, 0.42, NO);
        } else {
            tuckStopWhaleAnimTimer();
            btn.image = tuckCachedStaticWhaleTailImage(collapsed);
        }
    } else {
        tuckStopWhaleAnimTimer();
        btn.image = nil;
        btn.imagePosition = NSNoImage;
        NSString *wantTitle = tuckSeparatorTitle(styleStr.UTF8String, collapsed ? 1 : 0, showDragMarkers ? 1 : 0);
        if (![btn.title isEqualToString:wantTitle]) {
            btn.title = wantTitle;
        }
        btn.font = [NSFont systemFontOfSize:13 weight:NSFontWeightSemibold];
    }
    gTuckHasAppliedSeparatorOnce = YES;
}

static BOOL tuckIsPointInAnyMenuBarBand(NSPoint cocoaPt) {
    int count = gTuckScreenBandCount;
    if (count > 0) {
        for (int i = 0; i < count; i++) {
            const TuckScreenBand *b = &gTuckScreenBands[i];
            if (cocoaPt.x >= b->minX && cocoaPt.x <= b->maxX &&
                cocoaPt.y >= b->barBottomY && cocoaPt.y <= b->maxY) {
                return YES;
            }
        }
        return NO;
    }
    for (NSScreen *sc in [NSScreen screens]) {
        if (cocoaPt.x >= NSMinX(sc.frame) - 2.0 && cocoaPt.x <= NSMaxX(sc.frame) + 2.0) {
            CGFloat barBottom = NSMaxY(sc.frame) - 44.0;
            if (cocoaPt.y >= barBottom && cocoaPt.y <= NSMaxY(sc.frame) + 4.0) {
                return YES;
            }
        }
    }
    return NO;
}

static void tuckClearTriggerMonitors(void) {
    if (gTuckHoverGlobalMonitor) { [NSEvent removeMonitor:gTuckHoverGlobalMonitor]; gTuckHoverGlobalMonitor = nil; }
    if (gTuckHoverLocalMonitor) { [NSEvent removeMonitor:gTuckHoverLocalMonitor]; gTuckHoverLocalMonitor = nil; }
    if (gTuckScrollGlobalMonitor) { [NSEvent removeMonitor:gTuckScrollGlobalMonitor]; gTuckScrollGlobalMonitor = nil; }
    if (gTuckScrollLocalMonitor) { [NSEvent removeMonitor:gTuckScrollLocalMonitor]; gTuckScrollLocalMonitor = nil; }
    gTuckInstalledTrigger = nil;
    gTuckHoverToken++;
    gTuckHoverArmed = YES;
}

static void tuckClearAuxMonitors(void) {
    if (gTuckSysDragGlobalMonitor) { [NSEvent removeMonitor:gTuckSysDragGlobalMonitor]; gTuckSysDragGlobalMonitor = nil; }
    if (gTuckSysDragLocalMonitor) { [NSEvent removeMonitor:gTuckSysDragLocalMonitor]; gTuckSysDragLocalMonitor = nil; }
    if (gTuckLeaveGlobalMonitor) { [NSEvent removeMonitor:gTuckLeaveGlobalMonitor]; gTuckLeaveGlobalMonitor = nil; }
    if (gTuckLeaveLocalMonitor) { [NSEvent removeMonitor:gTuckLeaveLocalMonitor]; gTuckLeaveLocalMonitor = nil; }
    gTuckLeaveBarMonitorActive = NO;
    gTuckSysCmdDragInProgress = NO;
}

static void tuckClearWorkspaceObservers(void) {
    if (!gTuckWorkspaceObserversInstalled) return;
    NSNotificationCenter *wsNC = [[NSWorkspace sharedWorkspace] notificationCenter];
    if (gTuckObsLaunch) { [wsNC removeObserver:gTuckObsLaunch]; gTuckObsLaunch = nil; }
    if (gTuckObsTerminate) { [wsNC removeObserver:gTuckObsTerminate]; gTuckObsTerminate = nil; }
    if (gTuckObsSpace) { [wsNC removeObserver:gTuckObsSpace]; gTuckObsSpace = nil; }
    if (gTuckObsScreen) { [[NSNotificationCenter defaultCenter] removeObserver:gTuckObsScreen]; gTuckObsScreen = nil; }
    gTuckWorkspaceObserversInstalled = NO;
}

static void tuckHandleHoverMoveEvent(void) {
    if (!atomic_load(&gTuckMenuBarEnabled)) return;
    if (atomic_load(&gTuckSyntheticDragActive)) return;
    if (!gTuckSeparatorItem || !gTuckSeparatorItem.button || !gTuckSeparatorItem.button.window) return;
    NSRect winFrame = gTuckSeparatorItem.button.window.frame;
    NSPoint loc = [NSEvent mouseLocation];
    BOOL inBand = tuckIsPointInAnyMenuBarBand(loc);

    if (!inBand) {
        gTuckHoverArmed = YES;
        gTuckHoverToken++;
        return;
    }

    if (!atomic_load(&gTuckHiddenCollapsed) || !gTuckHoverArmed) {
        return;
    }

    if (NSPointInRect(loc, NSInsetRect(winFrame, -10, -4))) {
        gTuckHoverArmed = NO;
        uint64_t token = ++gTuckHoverToken;
        int delayMs = atomic_load(&gTuckHoverDelayMs);
        if (delayMs < 100) delayMs = 250;
        dispatch_after(dispatch_time(DISPATCH_TIME_NOW, (int64_t)delayMs * NSEC_PER_MSEC), dispatch_get_main_queue(), ^{
            @autoreleasepool {
                @try {
                    if (token != gTuckHoverToken || !atomic_load(&gTuckMenuBarEnabled) || !atomic_load(&gTuckHiddenCollapsed)) {
                        return;
                    }
                    NSPoint nowLoc = [NSEvent mouseLocation];
                    if (gTuckSeparatorItem && gTuckSeparatorItem.button && gTuckSeparatorItem.button.window) {
                        NSRect curFrame = gTuckSeparatorItem.button.window.frame;
                        if (NSPointInRect(nowLoc, NSInsetRect(curFrame, -16, -6))) {
                            atomic_fetch_add(&gTuckMenuBarTriggerSeq, 1);
                            int ax = 0, ay = 32;
                            uint32_t disp = 0;
                            tuckCurrentSeparatorAnchor(&ax, &ay, &disp);
                            tuckPushMenuBarEvent(@{
                                @"type": @"show",
                                @"source": @"hover",
                                @"anchor_x": @(ax),
                                @"anchor_y": @(ay),
                                @"display_id": @(disp),
                            });
                        }
                    }
                } @catch (NSException *ex) {
                    (void)ex;
                }
            }
        });
    }
}

static void tuckHandleScrollEvent(NSEvent *ev) {
    if (!ev || !atomic_load(&gTuckMenuBarEnabled)) return;
    if (!gTuckSeparatorItem || !gTuckSeparatorItem.button || !gTuckSeparatorItem.button.window) return;
    NSPoint loc = [NSEvent mouseLocation];
    if (!tuckIsPointInAnyMenuBarBand(loc)) return;

    CGFloat dy = ev.scrollingDeltaY;
    CGFloat dx = ev.scrollingDeltaX;
    if (fabs(dy) < 1.5 && fabs(dx) < 1.5) return;

    CFAbsoluteTime now = CFAbsoluteTimeGetCurrent();
    if (now - gTuckLastScrollEventAt < 0.35) return;
    gTuckLastScrollEventAt = now;

    // Directional scroll: down/left reveals hidden items; up/right hides them back.
    BOOL wantShow = (fabs(dy) >= fabs(dx)) ? (dy < 0.0) : (dx < 0.0);
    atomic_fetch_add(&gTuckMenuBarTriggerSeq, 1);
    int ax = 0, ay = 32;
    uint32_t disp = 0;
    tuckCurrentSeparatorAnchor(&ax, &ay, &disp);
    tuckPushMenuBarEvent(@{
        @"type": wantShow ? @"show" : @"hide",
        @"source": @"scroll",
        @"anchor_x": @(ax),
        @"anchor_y": @(ay),
        @"display_id": @(disp),
    });
}

static uint32_t tuckHitTestMenuBarWindowAtCocoaPoint(NSPoint cocoaPt) {
    CGRect mainBounds = CGDisplayBounds(CGMainDisplayID());
    CGFloat cgX = cocoaPt.x;
    CGFloat cgY = mainBounds.size.height - cocoaPt.y;

    CFArrayRef winList = CGWindowListCopyWindowInfo(
        kCGWindowListOptionOnScreenOnly | kCGWindowListExcludeDesktopElements,
        kCGNullWindowID
    );
    if (!winList) return 0;

    pid_t myPID = getpid();
    uint32_t sepWinNum = atomic_load(&gTuckSepWindowNumber);
    uint32_t spacerWinNum = atomic_load(&gTuckSpacerWindowNumber);
    uint32_t ahSepWinNum = atomic_load(&gTuckAHSepWindowNumber);
    uint32_t ahSpacerWinNum = atomic_load(&gTuckAHSpacerWindowNumber);

    uint32_t bestWID = 0;
    CGFloat bestArea = CGFLOAT_MAX;

    CFIndex count = CFArrayGetCount(winList);
    for (CFIndex i = 0; i < count; i++) {
        NSDictionary *info = (__bridge NSDictionary *)CFArrayGetValueAtIndex(winList, i);
        if (![info isKindOfClass:[NSDictionary class]]) continue;
        if ([info[(id)kCGWindowLayer] intValue] != 25) continue;
        if ([info[(id)kCGWindowAlpha] doubleValue] <= 0.01) continue;

        pid_t ownerPID = (pid_t)[info[(id)kCGWindowOwnerPID] intValue];
        if (ownerPID == myPID) continue;

        uint32_t wid = [info[(id)kCGWindowNumber] unsignedIntValue];
        if (wid == 0 || wid == sepWinNum || wid == spacerWinNum || wid == ahSepWinNum || wid == ahSpacerWinNum) {
            continue;
        }
        CGRect bounds = CGRectZero;
        NSDictionary *bDict = info[(id)kCGWindowBounds];
        if (!bDict || !CGRectMakeWithDictionaryRepresentation((__bridge CFDictionaryRef)bDict, &bounds)) {
            continue;
        }
        if (bounds.size.width < 12.0 || bounds.size.width > 460.0 || bounds.size.height < 10.0) {
            continue;
        }
        if (cgX >= CGRectGetMinX(bounds) - 2.0 && cgX <= CGRectGetMaxX(bounds) + 2.0 &&
            cgY >= CGRectGetMinY(bounds) - 2.0 && cgY <= CGRectGetMaxY(bounds) + 2.0) {
            CGFloat area = bounds.size.width * bounds.size.height;
            if (area < bestArea) {
                bestArea = area;
                bestWID = wid;
            }
        }
    }
    CFRelease(winList);
    return bestWID;
}

static void tuckHandleSysDragEvent(NSEvent *ev) {
    if (!ev || !atomic_load(&gTuckMenuBarEnabled)) return;
    if (atomic_load(&gTuckSyntheticDragActive)) return;

    NSEventType t = ev.type;
    if (t == NSEventTypeLeftMouseDown) {
        BOOL cmdHeld = (ev.modifierFlags & NSEventModifierFlagCommand) != 0;
        NSPoint loc = [NSEvent mouseLocation];
        if (cmdHeld && tuckIsPointInAnyMenuBarBand(loc)) {
            if (!gTuckSysCmdDragInProgress) {
                gTuckSysCmdDragInProgress = YES;
                gTuckSysDragSeq++;
                gTuckSysDragStartCocoaPt = CGPointMake(loc.x, loc.y);
                gTuckSysDragMoved = NO;
                gTuckSysDragHitWID = tuckHitTestMenuBarWindowAtCocoaPoint(loc);
                tuckPushMenuBarEvent(@{
                    @"type": @"sys_drag_start",
                    @"source": @"cmd_drag",
                    @"drag_seq": @(gTuckSysDragSeq),
                    @"window_id": @(gTuckSysDragHitWID),
                });
            }
        }
    } else if (t == NSEventTypeLeftMouseDragged) {
        if (gTuckSysCmdDragInProgress && !gTuckSysDragMoved) {
            NSPoint loc = [NSEvent mouseLocation];
            double dx = (double)loc.x - (double)gTuckSysDragStartCocoaPt.x;
            double dy = (double)loc.y - (double)gTuckSysDragStartCocoaPt.y;
            if (hypot(dx, dy) >= 4.0) {
                gTuckSysDragMoved = YES;
            }
        }
    } else if (t == NSEventTypeLeftMouseUp) {
        if (gTuckSysCmdDragInProgress) {
            uint64_t seq = gTuckSysDragSeq;
            uint32_t hitWID = gTuckSysDragHitWID;
            BOOL moved = gTuckSysDragMoved;
            gTuckSysCmdDragInProgress = NO;
            gTuckSysDragMoved = NO;
            gTuckSysDragHitWID = 0;
            tuckPushMenuBarEvent(@{
                @"type": @"sys_drag_end",
                @"source": @"cmd_drag",
                @"drag_seq": @(seq),
                @"window_id": @(hitWID),
                @"drag_moved": tuckJSONBool(moved),
            });
        }
    } else if (t == NSEventTypeFlagsChanged) {
        if (gTuckSysCmdDragInProgress && (ev.modifierFlags & NSEventModifierFlagCommand) == 0) {
            uint64_t seq = gTuckSysDragSeq;
            uint32_t hitWID = gTuckSysDragHitWID;
            BOOL moved = gTuckSysDragMoved;
            gTuckSysCmdDragInProgress = NO;
            gTuckSysDragMoved = NO;
            gTuckSysDragHitWID = 0;
            tuckPushMenuBarEvent(@{
                @"type": @"sys_drag_end",
                @"source": @"cmd_drag",
                @"drag_seq": @(seq),
                @"window_id": @(hitWID),
                @"drag_moved": tuckJSONBool(moved),
            });
        }
    }
}

static void tuckHandleLeaveBarEvent(void) {
    if (!atomic_load(&gTuckMenuBarEnabled)) return;
    if (atomic_load(&gTuckHiddenCollapsed)) return;
    if (atomic_load(&gTuckSyntheticDragActive)) return;
    BOOL inBand = tuckIsPointInAnyMenuBarBand([NSEvent mouseLocation]);
    if (inBand) {
        gTuckMouseWasInBar = YES;
        return;
    }
    if (gTuckMouseWasInBar) {
        gTuckMouseWasInBar = NO;
        tuckPushMenuBarEvent(@{@"type": @"mouse_left_bar", @"source": @"pointer"});
    }
}

// Install global/local MouseMoved leave-bar monitors ONLY while inline menu bar is expanded.
// When collapsed (99.9% of uptime and 100% of Tuck Bar mode), WindowServer sends 0 mouse-move wakeups!
static void tuckSyncLeaveBarMonitor(BOOL wantActive) {
    if (wantActive) {
        if (!gTuckLeaveBarMonitorActive) {
            gTuckLeaveBarMonitorActive = YES;
            gTuckMouseWasInBar = tuckIsPointInAnyMenuBarBand([NSEvent mouseLocation]);
            gTuckLeaveGlobalMonitor = [NSEvent addGlobalMonitorForEventsMatchingMask:NSEventMaskMouseMoved handler:^(NSEvent *ev) {
                (void)ev;
                @try { tuckHandleLeaveBarEvent(); } @catch (NSException *ex) { (void)ex; }
            }];
            gTuckLeaveLocalMonitor = [NSEvent addLocalMonitorForEventsMatchingMask:NSEventMaskMouseMoved handler:^NSEvent *(NSEvent *ev) {
                @try { tuckHandleLeaveBarEvent(); } @catch (NSException *ex) { (void)ex; }
                return ev;
            }];
        }
    } else if (gTuckLeaveBarMonitorActive) {
        if (gTuckLeaveGlobalMonitor) { [NSEvent removeMonitor:gTuckLeaveGlobalMonitor]; gTuckLeaveGlobalMonitor = nil; }
        if (gTuckLeaveLocalMonitor) { [NSEvent removeMonitor:gTuckLeaveLocalMonitor]; gTuckLeaveLocalMonitor = nil; }
        gTuckLeaveBarMonitorActive = NO;
        gTuckMouseWasInBar = NO;
    }
}

static void tuckInstallTriggerMonitorsIfChanged(NSString *trigger) {
    if (gTuckInstalledTrigger && [gTuckInstalledTrigger isEqualToString:trigger]) {
        return;
    }
    tuckClearTriggerMonitors();
    gTuckInstalledTrigger = [trigger copy];

    if ([trigger isEqualToString:@"hover"]) {
        gTuckHoverGlobalMonitor = [NSEvent addGlobalMonitorForEventsMatchingMask:NSEventMaskMouseMoved handler:^(NSEvent *ev) {
            (void)ev;
            @try { tuckHandleHoverMoveEvent(); } @catch (NSException *ex) { (void)ex; }
        }];
        gTuckHoverLocalMonitor = [NSEvent addLocalMonitorForEventsMatchingMask:NSEventMaskMouseMoved handler:^NSEvent *(NSEvent *ev) {
            @try { tuckHandleHoverMoveEvent(); } @catch (NSException *ex) { (void)ex; }
            return ev;
        }];
    } else if ([trigger isEqualToString:@"scroll"]) {
        gTuckScrollGlobalMonitor = [NSEvent addGlobalMonitorForEventsMatchingMask:NSEventMaskScrollWheel handler:^(NSEvent *ev) {
            @try { tuckHandleScrollEvent(ev); } @catch (NSException *ex) { (void)ex; }
        }];
        gTuckScrollLocalMonitor = [NSEvent addLocalMonitorForEventsMatchingMask:NSEventMaskScrollWheel handler:^NSEvent *(NSEvent *ev) {
            @try { tuckHandleScrollEvent(ev); } @catch (NSException *ex) { (void)ex; }
            return ev;
        }];
    }
}

static void tuckInstallAuxMonitorsOnce(void) {
    if (gTuckSysDragGlobalMonitor == nil) {
        NSEventMask dragMask = NSEventMaskLeftMouseDown | NSEventMaskLeftMouseDragged | NSEventMaskLeftMouseUp | NSEventMaskFlagsChanged;
        gTuckSysDragGlobalMonitor = [NSEvent addGlobalMonitorForEventsMatchingMask:dragMask handler:^(NSEvent *ev) {
            @try { tuckHandleSysDragEvent(ev); } @catch (NSException *ex) { (void)ex; }
        }];
        gTuckSysDragLocalMonitor = [NSEvent addLocalMonitorForEventsMatchingMask:dragMask handler:^NSEvent *(NSEvent *ev) {
            @try { tuckHandleSysDragEvent(ev); } @catch (NSException *ex) { (void)ex; }
            return ev;
        }];
    }
    if (!gTuckWorkspaceObserversInstalled) {
        gTuckWorkspaceObserversInstalled = YES;
        NSNotificationCenter *wsNC = [[NSWorkspace sharedWorkspace] notificationCenter];
        gTuckObsLaunch = [wsNC addObserverForName:NSWorkspaceDidLaunchApplicationNotification object:nil queue:[NSOperationQueue mainQueue] usingBlock:^(NSNotification *n) {
            (void)n;
            @try {
                [gTuckAXCacheLock lock];
                @try {
                    [gTuckAXNoExtrasExpiry removeAllObjects];
                    gTuckAXLastWinSig = 0;
                } @finally {
                    [gTuckAXCacheLock unlock];
                }
                [gTuckProbeCacheLock lock];
                @try {
                    gTuckCachedCompetitorAppsAt = 0;
                } @finally {
                    [gTuckProbeCacheLock unlock];
                }
                tuckUpdateStatusItemWindowNumbers();
                tuckPushMenuBarEvent(@{@"type": @"layout_changed", @"source": @"app_launch"});
            } @catch (NSException *ex) {
                (void)ex;
            }
        }];
        gTuckObsTerminate = [wsNC addObserverForName:NSWorkspaceDidTerminateApplicationNotification object:nil queue:[NSOperationQueue mainQueue] usingBlock:^(NSNotification *n) {
            (void)n;
            @try {
                [gTuckAXCacheLock lock];
                @try {
                    gTuckAXCacheUpdatedAt = 0;
                    gTuckAXLastWinSig = 0;
                    [gTuckAXNoExtrasExpiry removeAllObjects];
                    [gTuckAXKnownExtrasPIDs removeAllObjects];
                } @finally {
                    [gTuckAXCacheLock unlock];
                }
                [gTuckProbeCacheLock lock];
                @try {
                    gTuckCachedCompetitorAppsAt = 0;
                } @finally {
                    [gTuckProbeCacheLock unlock];
                }
                tuckUpdateStatusItemWindowNumbers();
                tuckPushMenuBarEvent(@{@"type": @"layout_changed", @"source": @"app_terminate"});
            } @catch (NSException *ex) {
                (void)ex;
            }
        }];
        gTuckObsSpace = [wsNC addObserverForName:NSWorkspaceActiveSpaceDidChangeNotification object:nil queue:[NSOperationQueue mainQueue] usingBlock:^(NSNotification *n) {
            (void)n;
            @try {
                [gTuckProbeCacheLock lock];
                @try {
                    gTuckCachedAutoHideAt = 0;
                } @finally {
                    [gTuckProbeCacheLock unlock];
                }
                tuckPushMenuBarEvent(@{@"type": @"layout_changed", @"source": @"space_change"});
            } @catch (NSException *ex) {
                (void)ex;
            }
        }];
        gTuckObsScreen = [[NSNotificationCenter defaultCenter] addObserverForName:NSApplicationDidChangeScreenParametersNotification object:nil queue:[NSOperationQueue mainQueue] usingBlock:^(NSNotification *n) {
            (void)n;
            @try {
                tuckRefreshPrimaryScreenMetricsOnMain();
                tuckUpdateStatusItemWindowNumbers();
                [gTuckProbeCacheLock lock];
                @try {
                    gTuckCachedAutoHideAt = 0;
                } @finally {
                    [gTuckProbeCacheLock unlock];
                }
                tuckPushMenuBarEvent(@{@"type": @"layout_changed", @"source": @"screen_change"});
            } @catch (NSException *ex) {
                (void)ex;
            }
        }];
    }
}

typedef struct {
    CGFloat sepLen;
    CGFloat spacerLen;
    CGFloat ahSepLen;
    CGFloat ahSpacerLen;
} TuckStatusItemTargetSizes;

typedef enum {
    TuckOrderDecisionOK = 0,
    TuckOrderDecisionDeferRecheck = 1,
    TuckOrderDecisionRebuild = 2,
    TuckOrderDecisionCooldownSkip = 3,
} TuckOrderDecision;

static TuckStatusItemTargetSizes tuckComputeStatusItemTargetSizes(
    BOOL hiddenCollapsed,
    BOOL alwaysHiddenEnabled,
    BOOL alwaysHiddenCollapsed,
    BOOL showDragMarkers,
    NSString *styleStr,
    BOOL moveOverrideActive,
    BOOL compactSep,
    BOOL anchorSpacer,
    BOOL anchorAHSpacer
) {
    TuckStatusItemTargetSizes s;
    if (compactSep) {
        s.sepLen = 16.0;
    } else if (!showDragMarkers && [styleStr isEqualToString:@"whale"]) {
        s.sepLen = kTuckWhaleSlotWidth;
    } else {
        s.sepLen = NSVariableStatusItemLength;
    }
    s.spacerLen = (hiddenCollapsed && !showDragMarkers)
        ? 10000.0
        : ((moveOverrideActive && anchorSpacer) ? 12.0 : 0.0);
    if (alwaysHiddenEnabled) {
        s.ahSepLen = showDragMarkers ? 20.0 : (alwaysHiddenCollapsed ? 0.0 : 14.0);
        s.ahSpacerLen = (alwaysHiddenCollapsed && !showDragMarkers)
            ? 10000.0
            : ((moveOverrideActive && anchorAHSpacer) ? 12.0 : 0.0);
    } else {
        s.ahSepLen = 0.0;
        s.ahSpacerLen = 0.0;
    }
    return s;
}

static BOOL tuckIsDividerOrderAnomalous(
    BOOL sepValid,
    CGFloat sepMinX,
    BOOL spacerValid,
    CGFloat spacerMinX,
    CGFloat spacerWidth,
    BOOL ahEnabled,
    BOOL ahSpacerValid,
    CGFloat ahSpacerMinX,
    CGFloat ahSpacerWidth
) {
    if (sepValid && spacerValid && spacerWidth > 0.5 && spacerMinX > sepMinX + 2.0) {
        return YES;
    }
    if (ahEnabled && spacerValid && ahSpacerValid && ahSpacerWidth > 0.5 && spacerWidth > 0.5 &&
        ahSpacerMinX > spacerMinX + 2.0) {
        return YES;
    }
    if (ahEnabled && sepValid && ahSpacerValid && ahSpacerWidth > 0.5 &&
        ahSpacerMinX > sepMinX + 2.0) {
        return YES;
    }
    return NO;
}

static TuckOrderDecision tuckEvaluateOrderAnomalyDecision(
    BOOL anomalous,
    NSInteger *streakInOut,
    CFAbsoluteTime now,
    CFAbsoluteTime lastRebuildAt,
    double cooldownSec
) {
    if (!anomalous) {
        if (streakInOut) *streakInOut = 0;
        return TuckOrderDecisionOK;
    }
    NSInteger nextStreak = (streakInOut ? *streakInOut : 0) + 1;
    if (streakInOut) *streakInOut = nextStreak;
    if (nextStreak < 2) {
        return TuckOrderDecisionDeferRecheck;
    }
    if (lastRebuildAt > 0.0 && (now - lastRebuildAt) < cooldownSec) {
        return TuckOrderDecisionCooldownSkip;
    }
    if (streakInOut) *streakInOut = 0;
    return TuckOrderDecisionRebuild;
}

static NSDictionary *tuckEvaluateSavedStatusItemPositions(NSDictionary<NSString *, id> *all) {
    NSString *sepKey = @"NSStatusItem Preferred Position dev.pocketlake.tuck.menubar.separator";
    NSString *spacerKey = @"NSStatusItem Preferred Position dev.pocketlake.tuck.menubar.spacer";
    NSString *ahSepKey = @"NSStatusItem Preferred Position dev.pocketlake.tuck.menubar.always_hidden_sep";
    NSString *ahSpacerKey = @"NSStatusItem Preferred Position dev.pocketlake.tuck.menubar.always_hidden_spacer";

    double sepVal = 0.0, spacerVal = 0.0, ahSepVal = 0.0, ahSpacerVal = 0.0;
    BOOL hasSep = tuckReadDoubleFromDict(all, sepKey, &sepVal);
    BOOL hasSpacer = tuckReadDoubleFromDict(all, spacerKey, &spacerVal);
    BOOL hasAHSep = tuckReadDoubleFromDict(all, ahSepKey, &ahSepVal);
    BOOL hasAHSpacer = tuckReadDoubleFromDict(all, ahSpacerKey, &ahSpacerVal);

    // Valid preferred position order (larger = further LEFT):
    // sepPos <= spacerPos <= ahSepPos <= ahSpacerPos.
    // Missing right-hand tray "Item-*" keys (or removing a corrupt tray key) must NEVER
    // wipe valid divider/spacer anchor keys.
    BOOL resetDividers = NO;
    if ((all[sepKey] != nil && !hasSep) ||
        (all[spacerKey] != nil && !hasSpacer) ||
        (all[ahSepKey] != nil && !hasAHSep) ||
        (all[ahSpacerKey] != nil && !hasAHSpacer)) {
        resetDividers = YES;
    }
    BOOL present[4] = {hasSep, hasSpacer, hasAHSep, hasAHSpacer};
    double vals[4] = {sepVal, spacerVal, ahSepVal, ahSpacerVal};
    for (int i = 0; i < 4 && !resetDividers; i++) {
        if (!present[i]) continue;
        for (int j = i + 1; j < 4; j++) {
            if (!present[j]) continue;
            if (vals[j] < vals[i]) {
                resetDividers = YES;
                break;
            }
        }
    }

    NSMutableArray<NSString *> *badTrayKeys = [NSMutableArray array];
    double guardPos = hasSep ? sepVal : (hasSpacer ? spacerVal : 0.0);

    for (id kObj in all) {
        if (![kObj isKindOfClass:[NSString class]]) continue;
        NSString *k = (NSString *)kObj;
        if ([k hasPrefix:@"NSStatusItem Preferred Position Item-"]) {
            double v = 0.0;
            if (!tuckReadDoubleFromDict(all, k, &v)) {
                [badTrayKeys addObject:k];
            } else if (!resetDividers && guardPos > 0.0 && v >= guardPos - 1.0) {
                [badTrayKeys addObject:k];
            }
        }
    }

    NSMutableArray<NSString *> *removeKeys = [NSMutableArray arrayWithArray:badTrayKeys];
    if (resetDividers) {
        [removeKeys addObject:sepKey];
        [removeKeys addObject:spacerKey];
        [removeKeys addObject:ahSepKey];
        [removeKeys addObject:ahSpacerKey];
    }
    return @{
        @"reset_dividers": tuckJSONBool(resetDividers),
        @"remove_keys": removeKeys,
    };
}

static void tuckSanitizeSavedStatusItemPositions(void) {
    NSUserDefaults *ud = [NSUserDefaults standardUserDefaults];
    NSDictionary *eval = tuckEvaluateSavedStatusItemPositions([ud dictionaryRepresentation]);
    NSArray<NSString *> *removeKeys = eval[@"remove_keys"];
    for (NSString *k in removeKeys) {
        [ud removeObjectForKey:k];
    }
}

static void tuckUpdateStatusItemWindowNumbers(void) {
    uint32_t sepNum = 0, spacerNum = 0, ahSepNum = 0, ahSpacerNum = 0;
    NSWindow *sepWin = (gTuckSeparatorItem && gTuckSeparatorItem.button) ? gTuckSeparatorItem.button.window : nil;
    NSWindow *spacerWin = (gTuckSpacerItem && gTuckSpacerItem.button) ? gTuckSpacerItem.button.window : nil;
    NSWindow *ahSepWin = (gTuckAHSeparatorItem && gTuckAHSeparatorItem.button) ? gTuckAHSeparatorItem.button.window : nil;
    NSWindow *ahSpacerWin = (gTuckAHSpacerItem && gTuckAHSpacerItem.button) ? gTuckAHSpacerItem.button.window : nil;
    if (sepWin && sepWin.windowNumber > 0) sepNum = (uint32_t)sepWin.windowNumber;
    if (spacerWin && spacerWin.windowNumber > 0) spacerNum = (uint32_t)spacerWin.windowNumber;
    if (ahSepWin && ahSepWin.windowNumber > 0) ahSepNum = (uint32_t)ahSepWin.windowNumber;
    if (ahSpacerWin && ahSpacerWin.windowNumber > 0) ahSpacerNum = (uint32_t)ahSpacerWin.windowNumber;
    atomic_store(&gTuckSepWindowNumber, sepNum);
    atomic_store(&gTuckSpacerWindowNumber, spacerNum);
    atomic_store(&gTuckAHSepWindowNumber, ahSepNum);
    atomic_store(&gTuckAHSpacerWindowNumber, ahSpacerNum);

    // Track Tuck's own tray NSStatusBarWindow (created by desktop.NewTray) directly from
    // AppKit so macOS 26 Control Center hosting can never leak Tuck's whale tray icon into
    // managed Visible items even before async AX resolves.
    uint32_t trayNum = 0;
    int trayX = 0;
    int trayW = 0;
    BOOL trayValid = NO;
    if (NSApp != nil) {
        NSArray<NSScreen *> *screens = [NSScreen screens];
        NSScreen *primarySc = screens.firstObject;
        for (NSWindow *w in [NSApp windows]) {
            if (!w || w == sepWin || w == spacerWin || w == ahSepWin || w == ahSpacerWin) continue;
            NSString *cls = NSStringFromClass([w class]);
            if (![cls containsString:@"StatusBar"]) continue;
            NSRect wf = w.frame;
            if (!isfinite(wf.origin.x) || !isfinite(wf.size.width) || wf.size.width < 12.0 || wf.size.width > 240.0) continue;
            if (w.windowNumber > 0) {
                trayNum = (uint32_t)w.windowNumber;
            }
            NSScreen *sc = w.screen ?: primarySc;
            if (sc) {
                NSNumber *num = sc.deviceDescription[@"NSScreenNumber"];
                CGDirectDisplayID disp = num ? (CGDirectDisplayID)[num unsignedIntValue] : CGMainDisplayID();
                CGRect cgB = CGDisplayBounds(disp);
                trayX = (int)llround(cgB.origin.x + (NSMinX(wf) - sc.frame.origin.x));
                trayW = (int)llround(NSWidth(wf));
                trayValid = YES;
                break;
            }
        }
    }
    atomic_store(&gTuckOwnTrayWindowNumber, trayNum);
    atomic_store(&gTuckOwnTrayX, trayX);
    atomic_store(&gTuckOwnTrayW, trayW);
    atomic_store(&gTuckOwnTrayValid, trayValid);
}

static void tuckCreateStatusItems(NSStatusBar *bar, BOOL alwaysHiddenEnabled) {
    if (gTuckSeparatorTarget == nil) {
        gTuckSeparatorTarget = [[TuckMenuBarButtonTarget alloc] init];
    }
    if (gTuckSeparatorItem == nil) {
        gTuckSeparatorItem = [bar statusItemWithLength:NSVariableStatusItemLength];
        gTuckSeparatorItem.autosaveName = @"dev.pocketlake.tuck.menubar.separator";
        gTuckSeparatorItem.button.target = gTuckSeparatorTarget;
        gTuckSeparatorItem.button.action = @selector(onSeparatorClick:);
        gTuckSeparatorItem.button.toolTip = @"Tuck 顶栏收纳（点击展开/收起隐藏图标）";
        tuckInstallSeparatorTrackingArea(gTuckSeparatorItem.button);
    }
    if (gTuckSpacerItem == nil) {
        gTuckSpacerItem = [bar statusItemWithLength:0.0];
        gTuckSpacerItem.autosaveName = @"dev.pocketlake.tuck.menubar.spacer";
        gTuckSpacerItem.button.title = @"";
        gTuckSpacerItem.button.enabled = NO;
    }
    if (alwaysHiddenEnabled) {
        if (gTuckAHSeparatorItem == nil) {
            gTuckAHSeparatorItem = [bar statusItemWithLength:0.0];
            gTuckAHSeparatorItem.autosaveName = @"dev.pocketlake.tuck.menubar.always_hidden_sep";
            gTuckAHSeparatorItem.button.title = @"";
            gTuckAHSeparatorItem.button.enabled = NO;
        }
        if (gTuckAHSpacerItem == nil) {
            gTuckAHSpacerItem = [bar statusItemWithLength:0.0];
            gTuckAHSpacerItem.autosaveName = @"dev.pocketlake.tuck.menubar.always_hidden_spacer";
            gTuckAHSpacerItem.button.title = @"";
            gTuckAHSpacerItem.button.enabled = NO;
        }
    } else {
        if (gTuckAHSpacerItem != nil) {
            [bar removeStatusItem:gTuckAHSpacerItem];
            gTuckAHSpacerItem = nil;
        }
        if (gTuckAHSeparatorItem != nil) {
            [bar removeStatusItem:gTuckAHSeparatorItem];
            gTuckAHSeparatorItem = nil;
        }
    }
}

static void tuckApplyAllStatusItemSizesAndVisuals(
    NSString *styleStr,
    BOOL hiddenCollapsed,
    BOOL alwaysHiddenEnabled,
    BOOL alwaysHiddenCollapsed,
    BOOL showDragMarkers,
    BOOL animateSeparator
) {
    NSString *effectiveStyle = styleStr ?: @"whale";
    BOOL visualCollapsed = hiddenCollapsed && !gTuckTuckBarExpanded;
    TuckStatusItemTargetSizes sz = tuckComputeStatusItemTargetSizes(
        hiddenCollapsed,
        alwaysHiddenEnabled,
        alwaysHiddenCollapsed,
        showDragMarkers,
        effectiveStyle,
        gTuckMoveOverrideActive,
        gTuckMoveOverrideCompactSep,
        gTuckMoveOverrideAnchorSpacer,
        gTuckMoveOverrideAnchorAHSpacer
    );

    if (gTuckSeparatorItem && gTuckSeparatorItem.button) {
        tuckApplySeparatorVisual(
            gTuckSeparatorItem.button,
            effectiveStyle,
            visualCollapsed,
            showDragMarkers,
            animateSeparator
        );
    }
    if (gTuckSeparatorItem && fabs(gTuckSeparatorItem.length - sz.sepLen) > 0.5) {
        gTuckSeparatorItem.length = sz.sepLen;
    }
    if (gTuckSpacerItem && fabs(gTuckSpacerItem.length - sz.spacerLen) > 0.5) {
        gTuckSpacerItem.length = sz.spacerLen;
    }
    if (alwaysHiddenEnabled && gTuckAHSeparatorItem && gTuckAHSpacerItem) {
        NSString *ahTitle = showDragMarkers ? @"⫴" : (alwaysHiddenCollapsed ? @"" : @"·");
        if (gTuckAHSeparatorItem.button && ![gTuckAHSeparatorItem.button.title isEqualToString:ahTitle]) {
            gTuckAHSeparatorItem.button.title = ahTitle;
            gTuckAHSeparatorItem.button.font = [NSFont systemFontOfSize:12 weight:NSFontWeightMedium];
        }
        if (fabs(gTuckAHSeparatorItem.length - sz.ahSepLen) > 0.5) {
            gTuckAHSeparatorItem.length = sz.ahSepLen;
        }
        if (fabs(gTuckAHSpacerItem.length - sz.ahSpacerLen) > 0.5) {
            gTuckAHSpacerItem.length = sz.ahSpacerLen;
        }
    }
}

static void tuckVerifyDividerOrderAfterDelay(uint64_t token, int64_t delayMs) {
    dispatch_after(dispatch_time(DISPATCH_TIME_NOW, delayMs * NSEC_PER_MSEC), dispatch_get_main_queue(), ^{
        @autoreleasepool {
            @try {
                if (token != gTuckOrderVerifyToken || NSApp == nil || !atomic_load(&gTuckMenuBarEnabled)) {
                    return;
                }
                if (gTuckSysCmdDragInProgress || atomic_load(&gTuckSyntheticDragActive)) {
                    return;
                }
                tuckUpdateStatusItemWindowNumbers();
                NSWindow *sepWin = gTuckSeparatorItem.button.window;
                NSWindow *spacerWin = gTuckSpacerItem.button.window;
                BOOL ahEnabled = atomic_load(&gTuckAlwaysHiddenEnabled);
                NSWindow *ahSpacerWin = (ahEnabled && gTuckAHSpacerItem) ? gTuckAHSpacerItem.button.window : nil;

                BOOL sepValid = (sepWin != nil && NSWidth(sepWin.frame) > 0.5);
                BOOL spacerValid = (spacerWin != nil);
                BOOL ahSpacerValid = (ahSpacerWin != nil);
                BOOL anomalous = tuckIsDividerOrderAnomalous(
                    sepValid, sepValid ? NSMinX(sepWin.frame) : 0.0,
                    spacerValid, spacerValid ? NSMinX(spacerWin.frame) : 0.0, spacerValid ? NSWidth(spacerWin.frame) : 0.0,
                    ahEnabled, ahSpacerValid, ahSpacerValid ? NSMinX(ahSpacerWin.frame) : 0.0, ahSpacerValid ? NSWidth(ahSpacerWin.frame) : 0.0
                );

                CFAbsoluteTime now = CFAbsoluteTimeGetCurrent();
                TuckOrderDecision dec = tuckEvaluateOrderAnomalyDecision(
                    anomalous,
                    &gTuckOrderAnomalyStreak,
                    now,
                    gTuckLastOrderRebuildAt,
                    kTuckOrderRebuildCooldownSec
                );
                if (dec == TuckOrderDecisionDeferRecheck) {
                    tuckVerifyDividerOrderAfterDelay(token, 220);
                    return;
                }
                if (dec != TuckOrderDecisionRebuild) {
                    return;
                }

                gTuckLastOrderRebuildAt = now;
                NSStatusBar *bar = [NSStatusBar systemStatusBar];
                NSUserDefaults *ud = [NSUserDefaults standardUserDefaults];
                [ud removeObjectForKey:@"NSStatusItem Preferred Position dev.pocketlake.tuck.menubar.separator"];
                [ud removeObjectForKey:@"NSStatusItem Preferred Position dev.pocketlake.tuck.menubar.spacer"];
                [ud removeObjectForKey:@"NSStatusItem Preferred Position dev.pocketlake.tuck.menubar.always_hidden_sep"];
                [ud removeObjectForKey:@"NSStatusItem Preferred Position dev.pocketlake.tuck.menubar.always_hidden_spacer"];
                tuckStopWhaleAnimTimer();
                tuckClearSeparatorTrackingArea();
                if (gTuckAHSpacerItem) { [bar removeStatusItem:gTuckAHSpacerItem]; gTuckAHSpacerItem = nil; }
                if (gTuckAHSeparatorItem) { [bar removeStatusItem:gTuckAHSeparatorItem]; gTuckAHSeparatorItem = nil; }
                if (gTuckSpacerItem) { [bar removeStatusItem:gTuckSpacerItem]; gTuckSpacerItem = nil; }
                if (gTuckSeparatorItem) { [bar removeStatusItem:gTuckSeparatorItem]; gTuckSeparatorItem = nil; }
                tuckCreateStatusItems(bar, ahEnabled);
                tuckApplyAllStatusItemSizesAndVisuals(
                    gTuckAppliedStyle ?: @"whale",
                    atomic_load(&gTuckHiddenCollapsed),
                    ahEnabled,
                    atomic_load(&gTuckAlwaysHiddenCollapsed),
                    gTuckLastShowDragMarkers,
                    NO
                );
                tuckUpdateStatusItemWindowNumbers();
                tuckPushMenuBarEvent(@{@"type": @"layout_changed", @"source": @"order_rebuilt"});
            } @catch (NSException *ex) {
                (void)ex;
            }
        }
    });
}

uint64_t tuck_menubar_trigger_seq(void) {
    return (uint64_t)atomic_load(&gTuckMenuBarTriggerSeq);
}

void tuck_menubar_sanitize_positions(void) {
    dispatch_block_t work = ^{
        @autoreleasepool {
            @try {
                tuckSanitizeSavedStatusItemPositions();
            } @catch (NSException *ex) {
                (void)ex;
            }
        }
    };
    if ([NSThread isMainThread] || NSApp == nil) {
        work();
    } else {
        dispatch_sync(dispatch_get_main_queue(), work);
    }
}

int32_t tuck_menubar_is_mouse_in_bar(void) {
    CGEventRef ev = CGEventCreate(NULL);
    if (!ev) return 0;
    CGPoint pt = CGEventGetLocation(ev);
    CFRelease(ev);

    uint32_t dispCount = 0;
    CGDirectDisplayID disp = kCGNullDirectDisplay;
    if (CGGetDisplaysWithPoint(pt, 1, &disp, &dispCount) == kCGErrorSuccess && dispCount > 0) {
        CGRect bounds = CGDisplayBounds(disp);
        CGFloat relY = pt.y - bounds.origin.y;
        return (relY >= -2.0 && relY <= 44.0) ? 1 : 0;
    }
    return (pt.y >= -2.0 && pt.y <= 44.0) ? 1 : 0;
}

void tuck_menubar_wake_events(void) {
    tuckEnsureMenuBarState();
    [gTuckEventCond lock];
    atomic_store(&gTuckEventWakeFlag, true);
    [gTuckEventCond broadcast];
    [gTuckEventCond unlock];
}

char *tuck_menubar_wait_event_json(int32_t timeout_ms) {
    @autoreleasepool {
        @try {
            tuckEnsureMenuBarState();
            if (timeout_ms > 3600000) timeout_ms = 3600000;
            NSDictionary *ev = nil;
            [gTuckEventCond lock];
            @try {
                if (gTuckEventQueue.count == 0 && !atomic_load(&gTuckEventWakeFlag) && timeout_ms > 0) {
                    NSDate *until = [NSDate dateWithTimeIntervalSinceNow:(double)timeout_ms / 1000.0];
                    [gTuckEventCond waitUntilDate:until];
                }
                if (gTuckEventQueue.count > 0) {
                    ev = gTuckEventQueue.firstObject;
                    [gTuckEventQueue removeObjectAtIndex:0];
                }
                atomic_store(&gTuckEventWakeFlag, false);
            } @finally {
                [gTuckEventCond unlock];
            }

            if (!ev) {
                return NULL;
            }
            NSData *data = [NSJSONSerialization dataWithJSONObject:ev options:0 error:nil];
            if (!data) {
                return NULL;
            }
            NSString *str = [[NSString alloc] initWithData:data encoding:NSUTF8StringEncoding];
            const char *cstr = str ? [str UTF8String] : NULL;
            return cstr ? strdup(cstr) : NULL;
        } @catch (NSException *ex) {
            (void)ex;
            return NULL;
        }
    }
}

void tuck_menubar_set_move_override(
    int32_t active,
    int32_t compact_sep,
    int32_t anchor_spacer,
    int32_t anchor_ah_spacer
) {
    tuckRunOnMainSyncIfAppRunning(^{
        @autoreleasepool {
            @try {
                if (!atomic_load(&gTuckMenuBarEnabled)) {
                    gTuckMoveOverrideActive = NO;
                    gTuckMoveOverrideCompactSep = NO;
                    gTuckMoveOverrideAnchorSpacer = NO;
                    gTuckMoveOverrideAnchorAHSpacer = NO;
                    return;
                }
                gTuckMoveOverrideActive = (active != 0);
                gTuckMoveOverrideCompactSep = (active != 0 && compact_sep != 0);
                gTuckMoveOverrideAnchorSpacer = (active != 0 && anchor_spacer != 0);
                gTuckMoveOverrideAnchorAHSpacer = (active != 0 && anchor_ah_spacer != 0);

                if (gTuckSeparatorItem) {
                    CGFloat sepLen = tuckSeparatorLength(gTuckAppliedStyle, gTuckLastShowDragMarkers);
                    if (fabs(gTuckSeparatorItem.length - sepLen) > 0.5) {
                        gTuckSeparatorItem.length = sepLen;
                    }
                }
                if (gTuckSpacerItem) {
                    BOOL collapsed = atomic_load(&gTuckHiddenCollapsed) && !gTuckLastShowDragMarkers;
                    CGFloat spLen = collapsed ? 10000.0 : (gTuckMoveOverrideAnchorSpacer ? 12.0 : 0.0);
                    if (fabs(gTuckSpacerItem.length - spLen) > 0.5) {
                        gTuckSpacerItem.length = spLen;
                    }
                }
                if (gTuckAHSpacerItem && atomic_load(&gTuckAlwaysHiddenEnabled)) {
                    BOOL ahCollapsed = atomic_load(&gTuckAlwaysHiddenCollapsed) && !gTuckLastShowDragMarkers;
                    CGFloat ahSpLen = ahCollapsed ? 10000.0 : (gTuckMoveOverrideAnchorAHSpacer ? 12.0 : 0.0);
                    if (fabs(gTuckAHSpacerItem.length - ahSpLen) > 0.5) {
                        gTuckAHSpacerItem.length = ahSpLen;
                    }
                }
                tuckUpdateStatusItemWindowNumbers();
            } @catch (NSException *ex) {
                (void)ex;
            }
        }
    });
}

void tuck_menubar_set_controller_v2(
    int32_t enabled,
    int32_t hidden_collapsed,
    int32_t always_hidden_enabled,
    int32_t always_hidden_collapsed,
    int32_t show_drag_markers,
    const char *style,
    const char *trigger,
    int32_t hover_delay_ms,
    uint64_t generation
) {
    @autoreleasepool {
        NSString *styleStr = (style ? [NSString stringWithUTF8String:style] : nil) ?: @"whale";
        NSString *triggerStr = (trigger ? [NSString stringWithUTF8String:trigger] : nil) ?: @"click";
        if (hover_delay_ms < 100) hover_delay_ms = 250;
        if (hover_delay_ms > 1200) hover_delay_ms = 1200;

        // Enforce monotonic controller generation synchronously BEFORE dispatching to main queue
        // so an immediate disable/close rejects any stale enable before it can touch NSStatusBar.
        if (generation > 0) {
            uint64_t cur = atomic_load(&gTuckControllerGen);
            while (generation > cur) {
                if (atomic_compare_exchange_weak(&gTuckControllerGen, &cur, generation)) {
                    break;
                }
            }
            if (generation < cur) {
                return;
            }
        }
        atomic_store(&gTuckHoverDelayMs, hover_delay_ms);

        dispatch_block_t work = ^{
            @autoreleasepool {
                @try {
                    if (NSApp == nil) {
                        return;
                    }
                    if (generation > 0 && generation < atomic_load(&gTuckControllerGen)) {
                        return;
                    }
                    tuckEnsureMenuBarState();
                    tuckRefreshPrimaryScreenMetricsOnMain();
                    NSStatusBar *bar = [NSStatusBar systemStatusBar];

                    if (!enabled) {
                        atomic_store(&gTuckMenuBarEnabled, false);
                        atomic_store(&gTuckHiddenCollapsed, false);
                        atomic_store(&gTuckAlwaysHiddenEnabled, false);
                        atomic_store(&gTuckAlwaysHiddenCollapsed, false);
                        tuckStopWhaleAnimTimer();
                        tuckClearSeparatorTrackingArea();
                        tuckClearTriggerMonitors();
                        tuckClearAuxMonitors();
                        tuckClearWorkspaceObservers();
                        if (gTuckAHSpacerItem != nil) { [bar removeStatusItem:gTuckAHSpacerItem]; gTuckAHSpacerItem = nil; }
                        if (gTuckAHSeparatorItem != nil) { [bar removeStatusItem:gTuckAHSeparatorItem]; gTuckAHSeparatorItem = nil; }
                        if (gTuckSpacerItem != nil) { [bar removeStatusItem:gTuckSpacerItem]; gTuckSpacerItem = nil; }
                        if (gTuckSeparatorItem != nil) { [bar removeStatusItem:gTuckSeparatorItem]; gTuckSeparatorItem = nil; }
                        atomic_store(&gTuckSepWindowNumber, 0);
                        atomic_store(&gTuckSpacerWindowNumber, 0);
                        atomic_store(&gTuckAHSepWindowNumber, 0);
                        atomic_store(&gTuckAHSpacerWindowNumber, 0);
                        gTuckMoveOverrideActive = NO;
                        gTuckMoveOverrideCompactSep = NO;
                        gTuckMoveOverrideAnchorSpacer = NO;
                        gTuckMoveOverrideAnchorAHSpacer = NO;
                        gTuckAppliedStyle = nil;
                        gTuckHasAppliedSeparatorOnce = NO;
                        gTuckTuckBarExpanded = NO;
                        gTuckOrderVerifyToken++;
                        gTuckOrderAnomalyStreak = 0;
                        tuckPushMenuBarEvent(@{
                            @"type": @"applied",
                            @"generation": @(generation),
                            @"enabled": tuckJSONBool(NO),
                        });
                        return;
                    }

                    BOOL newlyCreated = (gTuckSeparatorItem == nil || gTuckSpacerItem == nil);
                    if (newlyCreated) {
                        tuckSanitizeSavedStatusItemPositions();
                    }
                    tuckCreateStatusItems(bar, always_hidden_enabled != 0);

                    // A physical reveal (e.g. clicking a floating item or Cmd-drag)
                    // dismisses the Tuck Bar, so its visual override must not survive.
                    if (!hidden_collapsed) gTuckTuckBarExpanded = NO;
                    tuckApplyAllStatusItemSizesAndVisuals(
                        styleStr,
                        hidden_collapsed != 0,
                        always_hidden_enabled != 0,
                        always_hidden_collapsed != 0,
                        show_drag_markers != 0,
                        YES
                    );

                    tuckUpdateStatusItemWindowNumbers();
                    atomic_store(&gTuckMenuBarEnabled, true);
                    atomic_store(&gTuckHiddenCollapsed, hidden_collapsed != 0);
                    atomic_store(&gTuckAlwaysHiddenEnabled, always_hidden_enabled != 0);
                    atomic_store(&gTuckAlwaysHiddenCollapsed, always_hidden_collapsed != 0);
                    if (hidden_collapsed) {
                        gTuckHoverArmed = YES;
                    }
                    // Defer physical order verification until AppKit/WindowServer settles after width changes.
                    gTuckOrderVerifyToken++;
                    gTuckOrderAnomalyStreak = 0;
                    tuckVerifyDividerOrderAfterDelay(gTuckOrderVerifyToken, 180);
                    tuckInstallTriggerMonitorsIfChanged(triggerStr);
                    tuckInstallAuxMonitorsOnce();
                    tuckSyncLeaveBarMonitor(hidden_collapsed == 0);

                    tuckPushMenuBarEvent(@{
                        @"type": @"applied",
                        @"generation": @(generation),
                        @"enabled": tuckJSONBool(YES),
                    });
                } @catch (NSException *ex) {
                    (void)ex;
                }
            }
        };

        if ([NSThread isMainThread]) {
            work();
        } else {
            dispatch_async(dispatch_get_main_queue(), work);
        }
    }
}

void tuck_menubar_set_controller(int32_t enabled, int32_t collapsed, const char *style, const char *trigger) {
    tuck_menubar_set_controller_v2(enabled, collapsed, 0, 1, 0, style, trigger, 250, 0);
}

void tuck_menubar_set_separator_expanded(int32_t expanded) {
    dispatch_block_t work = ^{
        @autoreleasepool {
            @try {
                if (NSApp == nil || !atomic_load(&gTuckMenuBarEnabled)) {
                    return;
                }
                gTuckTuckBarExpanded = (expanded != 0);
                if (!gTuckSeparatorItem || !gTuckSeparatorItem.button) {
                    return;
                }
                NSString *styleStr = gTuckAppliedStyle ?: @"whale";
                BOOL visualCollapsed = atomic_load(&gTuckHiddenCollapsed) && !gTuckTuckBarExpanded;
                tuckApplySeparatorVisual(
                    gTuckSeparatorItem.button,
                    styleStr,
                    visualCollapsed,
                    gTuckLastShowDragMarkers,
                    YES
                );
            } @catch (NSException *ex) {
                (void)ex;
            }
        }
    };
    if ([NSThread isMainThread]) {
        work();
    } else {
        dispatch_async(dispatch_get_main_queue(), work);
    }
}

// =========================================================================
// Icon Pixel Cache & Clean Template Fallback (On-Demand Only)
// =========================================================================

void tuck_menubar_clear_icon_cache(void) {
    tuckEnsureMenuBarState();
    [gTuckIconCacheLock lock];
    [gTuckIconPixelCache removeAllObjects];
    [gTuckIconCacheOrder removeAllObjects];
    [gTuckIconCacheLock unlock];
    [gTuckProbeCacheLock lock];
    gTuckCachedScreenCapAt = 0;
    [gTuckProbeCacheLock unlock];
}

static NSDictionary *tuckLoadMemCachedIcon(NSString *cacheKey) {
    if (cacheKey.length == 0) return nil;
    tuckEnsureMenuBarState();
    CFAbsoluteTime now = CFAbsoluteTimeGetCurrent();
    [gTuckIconCacheLock lock];
    NSDictionary *entry = gTuckIconPixelCache[cacheKey];
    if (entry) {
        double ts = [entry[@"ts"] doubleValue];
        if (now - ts > kTuckIconCacheTTL) {
            [gTuckIconPixelCache removeObjectForKey:cacheKey];
            [gTuckIconCacheOrder removeObject:cacheKey];
            entry = nil;
        }
    }
    [gTuckIconCacheLock unlock];
    return entry;
}

static void tuckSaveMemCachedIcon(NSString *cacheKey, NSString *b64, BOOL hasRealPixels, NSString *source) {
    if (cacheKey.length == 0 || b64.length == 0) return;
    tuckEnsureMenuBarState();
    [gTuckIconCacheLock lock];
    if (gTuckIconPixelCache[cacheKey] == nil) {
        if (gTuckIconCacheOrder.count >= kTuckMaxIconCacheEntries) {
            NSString *oldest = gTuckIconCacheOrder.firstObject;
            if (oldest) {
                [gTuckIconPixelCache removeObjectForKey:oldest];
                [gTuckIconCacheOrder removeObjectAtIndex:0];
            }
        }
        [gTuckIconCacheOrder addObject:cacheKey];
    }
    gTuckIconPixelCache[cacheKey] = @{
        @"png_b64": b64,
        @"has_real_pixels": tuckJSONBool(hasRealPixels),
        @"source": source ?: @"live",
        @"ts": @(CFAbsoluteTimeGetCurrent()),
    };
    [gTuckIconCacheLock unlock];
}

static NSData *tuckEncodeVisibleCGImagePNG(CGImageRef cg, BOOL *outTransparentEmpty) {
    if (outTransparentEmpty) *outTransparentEmpty = NO;
    if (!cg) return nil;
    size_t w = CGImageGetWidth(cg);
    size_t h = CGImageGetHeight(cg);
    if (w < 4 || h < 4 || w > 2048 || h > 2048) return nil;

    // Normalize any CGImage (including 10-bit/16-bit/float16 HDR or planar bitmaps) into a
    // canonical 8-bit RGBA sRGB buffer so alpha inspection can never read out of bounds.
    CGColorSpaceRef cs = CGColorSpaceCreateWithName(kCGColorSpaceSRGB);
    if (!cs) return nil;
    size_t bpr = w * 4;
    uint8_t *buf = (uint8_t *)calloc(h, bpr);
    if (!buf) {
        CGColorSpaceRelease(cs);
        return nil;
    }
    CGContextRef bctx = CGBitmapContextCreate(
        buf, w, h, 8, bpr, cs,
        kCGImageAlphaPremultipliedLast | kCGBitmapByteOrder32Big
    );
    CGColorSpaceRelease(cs);
    if (!bctx) {
        free(buf);
        return nil;
    }
    CGContextDrawImage(bctx, CGRectMake(0, 0, (CGFloat)w, (CGFloat)h), cg);

    size_t nonZero = 0;
    for (size_t y = 0; y < h && nonZero < 10; y++) {
        const uint8_t *row = buf + y * bpr;
        for (size_t x = 0; x < w; x++) {
            if (row[x * 4 + 3] > 12) {
                nonZero++;
                if (nonZero >= 10) break;
            }
        }
    }
    if (nonZero < 10) {
        // Verified: valid CGImage was captured and drawn, and pixel inspection proved it is fully transparent.
        if (outTransparentEmpty) *outTransparentEmpty = YES;
        CGContextRelease(bctx);
        free(buf);
        return nil;
    }
    CGImageRef normCG = CGBitmapContextCreateImage(bctx);
    CGContextRelease(bctx);
    free(buf);
    if (!normCG) return nil;
    NSBitmapImageRep *rep = [[NSBitmapImageRep alloc] initWithCGImage:normCG];
    CGImageRelease(normCG);
    if (!rep) return nil;
    return [rep representationUsingType:NSBitmapImageFileTypePNG properties:@{}];
}

static NSString *tuckEncodePNGToBase64(NSBitmapImageRep *rep) {
    if (!rep) return @"";
    NSData *png = [rep representationUsingType:NSBitmapImageFileTypePNG properties:@{}];
    if (!png || png.length == 0) return @"";
    return [png base64EncodedStringWithOptions:0] ?: @"";
}

static NSString *tuckRenderSFSymbolPNG(NSString *symbolName, CGFloat widthPt, CGFloat heightPt, NSString *badgeText) {
    if (!symbolName || symbolName.length == 0) return @"";
    if (!isfinite(widthPt) || widthPt < 16.0) widthPt = 28.0;
    if (!isfinite(heightPt) || heightPt < 16.0) heightPt = 28.0;
    if (widthPt > 256.0) widthPt = 256.0;
    if (heightPt > 256.0) heightPt = 256.0;

    if (@available(macOS 11.0, *)) {
        NSImage *sym = [NSImage imageWithSystemSymbolName:symbolName accessibilityDescription:nil];
        if (!sym) return @"";
        if (@available(macOS 12.0, *)) {
            NSImageSymbolConfiguration *sizeCfg = [NSImageSymbolConfiguration configurationWithPointSize:16.0 weight:NSFontWeightMedium];
            NSImageSymbolConfiguration *colCfg = [NSImageSymbolConfiguration configurationWithHierarchicalColor:[NSColor whiteColor]];
            NSImageSymbolConfiguration *cfg = [sizeCfg configurationByApplyingConfiguration:colCfg];
            sym = [sym imageWithSymbolConfiguration:cfg] ?: sym;
        }
        NSInteger pw = (NSInteger)fmax(56, round(widthPt * 2.0));
        NSInteger ph = (NSInteger)fmax(56, round(heightPt * 2.0));
        NSBitmapImageRep *rep = [[NSBitmapImageRep alloc]
            initWithBitmapDataPlanes:NULL
                          pixelsWide:pw
                          pixelsHigh:ph
                       bitsPerSample:8
                     samplesPerPixel:4
                            hasAlpha:YES
                            isPlanar:NO
                      colorSpaceName:NSCalibratedRGBColorSpace
                         bytesPerRow:0
                        bitsPerPixel:0];
        if (!rep) return @"";
        rep.size = NSMakeSize(widthPt, heightPt);
        NSGraphicsContext *gc = [NSGraphicsContext graphicsContextWithBitmapImageRep:rep];
        if (!gc) return @"";
        [NSGraphicsContext saveGraphicsState];
        @try {
            [NSGraphicsContext setCurrentContext:gc];
            [[NSColor clearColor] setFill];
            NSRectFill(NSMakeRect(0, 0, widthPt, heightPt));

            NSSize iconSz = sym.size;
            CGFloat iw = isfinite(iconSz.width) ? fmax(1.0, iconSz.width) : 18.0;
            CGFloat ih = isfinite(iconSz.height) ? fmax(1.0, iconSz.height) : 18.0;
            CGFloat scale = fmin(20.5 / iw, 19.5 / ih);
            CGFloat dw = iw * scale;
            CGFloat dh = ih * scale;
            CGFloat dx = badgeText.length > 0 ? 6.0 : (widthPt - dw) * 0.5;
            CGFloat dy = (heightPt - dh) * 0.5;
            [sym drawInRect:NSMakeRect(dx, dy, dw, dh) fromRect:NSZeroRect operation:NSCompositingOperationSourceOver fraction:0.96];

            if (rep.bitmapData && !rep.isPlanar && rep.bitsPerSample == 8 && rep.samplesPerPixel >= 4 &&
                rep.pixelsWide >= pw && rep.pixelsHigh >= ph && rep.bytesPerRow >= pw * rep.samplesPerPixel) {
                uint8_t *px = rep.bitmapData;
                NSInteger bpr = rep.bytesPerRow;
                NSInteger spp = rep.samplesPerPixel;
                for (NSInteger y = 0; y < ph; y++) {
                    uint8_t *row = px + (size_t)y * (size_t)bpr;
                    for (NSInteger x = 0; x < pw; x++) {
                        uint8_t a = row[(size_t)x * (size_t)spp + 3];
                        if (a > 0) {
                            row[(size_t)x * (size_t)spp + 0] = a;
                            row[(size_t)x * (size_t)spp + 1] = a;
                            row[(size_t)x * (size_t)spp + 2] = a;
                        }
                    }
                }
            }
            if (badgeText.length > 0) {
                NSDictionary *attrs = @{
                    NSFontAttributeName: [NSFont systemFontOfSize:13 weight:NSFontWeightSemibold],
                    NSForegroundColorAttributeName: [NSColor whiteColor],
                };
                [badgeText drawAtPoint:NSMakePoint(dx + dw + 4.0, (heightPt - 16.0) * 0.5) withAttributes:attrs];
            }
        } @finally {
            [NSGraphicsContext restoreGraphicsState];
        }
        return tuckEncodePNGToBase64(rep);
    }
    return @"";
}

static NSString *tuckRenderAppIconPNG(NSImage *appIcon, CGFloat widthPt, CGFloat heightPt, NSString *badgeText) {
    if (!appIcon) return @"";
    if (!isfinite(widthPt) || widthPt < 16.0) widthPt = 28.0;
    if (!isfinite(heightPt) || heightPt < 16.0) heightPt = 28.0;
    if (widthPt > 256.0) widthPt = 256.0;
    if (heightPt > 256.0) heightPt = 256.0;

    NSInteger pw = (NSInteger)fmax(56, round(widthPt * 2.0));
    NSInteger ph = (NSInteger)fmax(56, round(heightPt * 2.0));
    NSBitmapImageRep *rep = [[NSBitmapImageRep alloc]
        initWithBitmapDataPlanes:NULL
                      pixelsWide:pw
                      pixelsHigh:ph
                   bitsPerSample:8
                 samplesPerPixel:4
                        hasAlpha:YES
                        isPlanar:NO
                  colorSpaceName:NSCalibratedRGBColorSpace
                     bytesPerRow:0
                    bitsPerPixel:0];
    if (!rep) return @"";
    rep.size = NSMakeSize(widthPt, heightPt);
    NSGraphicsContext *gc = [NSGraphicsContext graphicsContextWithBitmapImageRep:rep];
    if (!gc) return @"";
    [NSGraphicsContext saveGraphicsState];
    @try {
        [NSGraphicsContext setCurrentContext:gc];
        [[NSColor clearColor] setFill];
        NSRectFill(NSMakeRect(0, 0, widthPt, heightPt));

        CGFloat side = 20.0;
        NSDictionary *badgeAttrs = @{
            NSFontAttributeName: [NSFont systemFontOfSize:12 weight:NSFontWeightSemibold],
            NSForegroundColorAttributeName: [NSColor whiteColor],
        };
        CGFloat badgeW = badgeText.length > 0 ? [badgeText sizeWithAttributes:badgeAttrs].width : 0.0;
        CGFloat totalW = side + (badgeText.length > 0 ? (4.0 + badgeW) : 0.0);
        CGFloat dx = (widthPt - totalW) * 0.5;
        CGFloat dy = (heightPt - side) * 0.5;
        [appIcon drawInRect:NSMakeRect(dx, dy, side, side) fromRect:NSZeroRect operation:NSCompositingOperationSourceOver fraction:0.98];

        if (badgeText.length > 0) {
            NSSize bSz = [badgeText sizeWithAttributes:badgeAttrs];
            [badgeText drawAtPoint:NSMakePoint(dx + side + 4.0, (heightPt - bSz.height) * 0.5) withAttributes:badgeAttrs];
        }
    } @finally {
        [NSGraphicsContext restoreGraphicsState];
    }
    return tuckEncodePNGToBase64(rep);
}

// =========================================================================
// Competitor / External Menu Bar Manager Graded Conflict Detection
// =========================================================================

static NSArray<NSString *> *tuckRunningCompetitorManagersCached(pid_t myPID) {
    tuckEnsureMenuBarState();
    CFAbsoluteTime now = CFAbsoluteTimeGetCurrent();
    [gTuckProbeCacheLock lock];
    if (gTuckCachedCompetitorApps != nil && (now - gTuckCachedCompetitorAppsAt) < 2.0) {
        NSArray<NSString *> *res = gTuckCachedCompetitorApps;
        [gTuckProbeCacheLock unlock];
        return res;
    }
    [gTuckProbeCacheLock unlock];

    NSMutableOrderedSet<NSString *> *found = [NSMutableOrderedSet orderedSet];
    NSArray<NSRunningApplication *> *apps = [[NSWorkspace sharedWorkspace] runningApplications];
    for (NSRunningApplication *app in apps) {
        if (app.processIdentifier == myPID) continue;
        NSString *bid = app.bundleIdentifier ?: @"";
        if ([bid isEqualToString:@"com.jordanbaird.Ice"]) {
            [found addObject:@"Ice"];
        } else if ([bid hasPrefix:@"com.surteesstudios.Bartender"] || [bid hasPrefix:@"com.macbartender."]) {
            [found addObject:@"Bartender"];
        } else if ([bid isEqualToString:@"com.dwarvesv.minimalbar"]) {
            [found addObject:@"Hidden Bar"];
        } else if ([bid isEqualToString:@"com.mortennn.Dozer"]) {
            [found addObject:@"Dozer"];
        } else if ([bid isEqualToString:@"dev.pocketlake.tuck"] || [bid isEqualToString:@"dev.grinzero.tuck"]) {
            [found addObject:[NSString stringWithFormat:@"Tuck (PID %d)", app.processIdentifier]];
        }
    }
    NSArray<NSString *> *arr = [found array];
    [gTuckProbeCacheLock lock];
    gTuckCachedCompetitorApps = arr;
    gTuckCachedCompetitorAppsAt = now;
    [gTuckProbeCacheLock unlock];
    return arr;
}

static NSDictionary *tuckDetectExternalManagers(NSArray<NSDictionary *> *allStatusWins, pid_t myPID,
                                                uint32_t sepWinNum, uint32_t spacerWinNum,
                                                uint32_t ahSepWinNum, uint32_t ahSpacerWinNum) {
    NSMutableOrderedSet<NSString *> *managers = [NSMutableOrderedSet orderedSetWithArray:tuckRunningCompetitorManagersCached(myPID)];
    int externalSpacerCount = 0;
    BOOL externalControlWinFound = NO;

    for (NSDictionary *w in allStatusWins) {
        uint32_t wid = [w[@"wid"] unsignedIntValue];
        pid_t ownerPID = (pid_t)[w[@"pid"] intValue];
        NSString *title = w[@"title"] ?: @"";
        int width = [w[@"w"] intValue];

        BOOL isOwn = (ownerPID == myPID) ||
                     (sepWinNum != 0 && wid == sepWinNum) ||
                     (spacerWinNum != 0 && wid == spacerWinNum) ||
                     (ahSepWinNum != 0 && wid == ahSepWinNum) ||
                     (ahSpacerWinNum != 0 && wid == ahSpacerWinNum) ||
                     [title containsString:@"dev.pocketlake.tuck.menubar."];
        if (isOwn) continue;

        if ([title hasPrefix:@"Ice.ControlItem."]) {
            [managers addObject:@"Ice"];
            externalControlWinFound = YES;
        } else if ([title containsString:@"Bartender"]) {
            [managers addObject:@"Bartender"];
            externalControlWinFound = YES;
        } else if ([title containsString:@"dev.grinzero.tuck.menubar."]) {
            [managers addObject:@"Tuck (旧版实例)"];
            externalControlWinFound = YES;
        }
        if (width >= 460) {
            externalSpacerCount++;
        }
    }

    NSString *level = @"none";
    if (managers.count > 0 && (externalSpacerCount > 0 || externalControlWinFound || managers.count > 0)) {
        level = @"confirmed";
    } else if (externalSpacerCount > 0) {
        level = @"suspected";
    }

    BOOL conflictDetected = ([level isEqualToString:@"confirmed"] || [level isEqualToString:@"suspected"]) ? YES : NO;
    return @{
        @"conflict_level": level,
        @"conflict_detected": tuckJSONBool(conflictDetected),
        @"conflict_managers": [managers array],
        @"external_spacer_count": @(externalSpacerCount),
    };
}

static BOOL tuckIsMenuBarAutoHidden(void) {
    tuckEnsureMenuBarState();
    CFAbsoluteTime now = CFAbsoluteTimeGetCurrent();
    [gTuckProbeCacheLock lock];
    if (gTuckCachedAutoHideAt > 0 && (now - gTuckCachedAutoHideAt) < 2.0) {
        BOOL cached = gTuckCachedAutoHide;
        [gTuckProbeCacheLock unlock];
        return cached;
    }
    [gTuckProbeCacheLock unlock];

    CFPropertyListRef val = CFPreferencesCopyAppValue(CFSTR("_HIHideMenuBar"), kCFPreferencesAnyApplication);
    BOOL hidden = NO;
    if (val) {
        if (CFGetTypeID(val) == CFBooleanGetTypeID()) {
            hidden = CFBooleanGetValue((CFBooleanRef)val);
        }
        CFRelease(val);
    }
    [gTuckProbeCacheLock lock];
    gTuckCachedAutoHide = hidden;
    gTuckCachedAutoHideAt = now;
    [gTuckProbeCacheLock unlock];
    return hidden;
}

static BOOL tuckCachedPreflightScreenCapture(void) {
    tuckEnsureMenuBarState();
    CFAbsoluteTime now = CFAbsoluteTimeGetCurrent();
    [gTuckProbeCacheLock lock];
    if (gTuckCachedScreenCapAt > 0 && (now - gTuckCachedScreenCapAt) < 1.0) {
        BOOL cached = gTuckCachedScreenCap;
        [gTuckProbeCacheLock unlock];
        return cached;
    }
    [gTuckProbeCacheLock unlock];

    BOOL hasScreenCap = YES;
    if (@available(macOS 10.15, *)) {
        hasScreenCap = CGPreflightScreenCaptureAccess();
    }
    [gTuckProbeCacheLock lock];
    gTuckCachedScreenCap = hasScreenCap;
    gTuckCachedScreenCapAt = now;
    [gTuckProbeCacheLock unlock];
    return hasScreenCap;
}

static BOOL tuckIsBackgroundHelperIdentifier(NSString *raw) {
    if (!raw || raw.length == 0) return NO;
    NSString *low = [[raw stringByTrimmingCharactersInSet:[NSCharacterSet whitespaceAndNewlineCharacterSet]] lowercaseString];
    if (low.length == 0) return NO;
    // Strictly match known headless/background subprocess helpers (Electron/Chromium/WebKit/XPC)
    // and NEVER blanket-reject arbitrary "*.helper" bundles such as legitimate VPN/tool menu bar companions.
    if ([low hasPrefix:@"com.electron."] && ([low hasSuffix:@".helper"] || [low containsString:@".helper."])) {
        return YES;
    }
    if ([low containsString:@".helper.renderer"] ||
        [low containsString:@".helper.gpu"] ||
        [low containsString:@".helper.plugin"] ||
        [low containsString:@".helper.alerts"] ||
        [low containsString:@".helper.network"] ||
        [low containsString:@".helper.utility"] ||
        [low containsString:@".helper.eh"] ||
        [low containsString:@".helper.np"] ||
        [low containsString:@"helper (renderer)"] ||
        [low containsString:@"helper (gpu)"] ||
        [low containsString:@"helper (plugin)"] ||
        [low containsString:@"helper (alerts)"] ||
        [low containsString:@"helper (network)"] ||
        [low containsString:@"helper (utility)"] ||
        [low hasSuffix:@".xpc"] ||
        [low hasSuffix:@".xpcservice"] ||
        [low containsString:@"crashpad_handler"] ||
        [low isEqualToString:@"com.apple.safariplatformsupport.helper"] ||
        [low hasPrefix:@"com.apple.webkit."]) {
        return YES;
    }
    return NO;
}

// Preserve same-slot (x, width) candidates before AX/pixel evidence exists so a low-WID empty shell
// can NEVER blindly evict a high-WID real icon; only drop an off-screen shadow overlapping an
// on-screen window at the exact same slot.
static NSArray<NSDictionary *> *tuckFilterOverlappingGeometryWins(NSArray<NSDictionary *> *sortedWins) {
    if (sortedWins.count <= 1) {
        return sortedWins ?: @[];
    }
    NSMutableArray<NSDictionary *> *out = [NSMutableArray arrayWithCapacity:sortedWins.count];
    NSUInteger i = 0;
    while (i < sortedWins.count) {
        NSDictionary *first = sortedWins[i];
        int fx = [first[@"x"] intValue];
        int fw = [first[@"w"] intValue];
        NSUInteger j = i + 1;
        BOOL groupHasOnScreen = [first[@"on_screen"] boolValue];
        while (j < sortedWins.count) {
            NSDictionary *cand = sortedWins[j];
            int cx = [cand[@"x"] intValue];
            int cw = [cand[@"w"] intValue];
            if (abs(cx - fx) <= 2 && abs(cw - fw) <= 2) {
                if ([cand[@"on_screen"] boolValue]) {
                    groupHasOnScreen = YES;
                }
                j++;
            } else {
                break;
            }
        }
        for (NSUInteger k = i; k < j; k++) {
            NSDictionary *cand = sortedWins[k];
            if (groupHasOnScreen && ![cand[@"on_screen"] boolValue]) {
                continue;
            }
            [out addObject:cand];
        }
        i = j;
    }
    return out;
}

static BOOL tuckIsSystemHostOwnerName(NSString *ownerName) {
    if (!ownerName || ownerName.length == 0) return NO;
    return [ownerName isEqualToString:@"Control Center"] ||
           [ownerName isEqualToString:@"SystemUIServer"] ||
           [ownerName isEqualToString:@"Spotlight"] ||
           [ownerName isEqualToString:@"TextInputMenuAgent"] ||
           [ownerName isEqualToString:@"Window Server"];
}

static BOOL tuckIsProhibitedBackgroundPID(pid_t pid, NSString *ownerName) {
    if (pid <= 0) return NO;
    if (tuckIsSystemHostOwnerName(ownerName)) return NO;
    NSRunningApplication *app = [NSRunningApplication runningApplicationWithProcessIdentifier:pid];
    if (!app) {
        // Pure UNIX daemon / XPC service without an AppKit NSRunningApplication cannot own a real NSStatusItem.
        return YES;
    }
    if (app.activationPolicy == NSApplicationActivationPolicyProhibited) {
        return YES;
    }
    if (tuckIsBackgroundHelperIdentifier(app.bundleIdentifier) ||
        tuckIsBackgroundHelperIdentifier(app.localizedName)) {
        return YES;
    }
    return NO;
}

static NSString *tuckFriendlyDisplayName(NSString *owner, NSString *winTitle, NSString *axApp, NSString *axDesc) {
    if ([winTitle isEqualToString:@"Clock"]) return @"时钟";
    if ([winTitle isEqualToString:@"Battery"]) return @"电池";
    if ([winTitle isEqualToString:@"BentoBox-0"]) return @"控制中心";
    if ([winTitle isEqualToString:@"Siri"]) return @"Siri";
    if ([winTitle isEqualToString:@"WiFi"]) return @"Wi-Fi";
    if (axDesc.length > 0 && ([axApp isEqualToString:@"TextInputMenuAgent"] || [axApp isEqualToString:@"Control Center"])) {
        if ([axDesc hasPrefix:@"Wi"]) return @"Wi-Fi";
        return axDesc;
    }
    if (axApp.length > 0 && ![axApp isEqualToString:@"Control Center"]) {
        return axApp;
    }
    if (winTitle.length > 0 && ![winTitle hasPrefix:@"Item-"]) {
        return winTitle;
    }
    return owner.length > 0 ? owner : @"菜单栏项";
}

// =========================================================================
// Fast Geometry-Only Probe (ZERO AX IPC, ZERO Pixel Capture, ZERO Disk I/O)
// =========================================================================

static NSDictionary *tuckCollectGeometrySnapshotDict(void) {
    tuckEnsureMenuBarState();
    if ([NSThread isMainThread]) {
        tuckRefreshPrimaryScreenMetricsOnMain();
        tuckUpdateStatusItemWindowNumbers();
    } else if (NSApp != nil) {
        dispatch_async(dispatch_get_main_queue(), ^{
            @autoreleasepool {
                @try {
                    tuckRefreshPrimaryScreenMetricsOnMain();
                    tuckUpdateStatusItemWindowNumbers();
                } @catch (NSException *ex) {
                    (void)ex;
                }
            }
        });
    }

    CGDirectDisplayID activeDisps[16];
    uint32_t dispCount = 0;
    if (CGGetActiveDisplayList(16, activeDisps, &dispCount) != kCGErrorSuccess || dispCount == 0) {
        activeDisps[0] = CGMainDisplayID();
        dispCount = 1;
    }
    CGRect dispBounds[16];
    for (uint32_t i = 0; i < dispCount; i++) {
        dispBounds[i] = CGDisplayBounds(activeDisps[i]);
    }

    CGDirectDisplayID notchDispID = kCGNullDirectDisplay;
    int cachedNotchLeftX = 0;
    int cachedNotchRightX = 0;
    [gTuckScreenMetricsLock lock];
    notchDispID = gTuckNotchDispID;
    cachedNotchLeftX = gTuckPrimaryNotchLeftX;
    cachedNotchRightX = gTuckPrimaryNotchRightX;
    [gTuckScreenMetricsLock unlock];

    BOOL hasScreenCap = tuckCachedPreflightScreenCapture();
    BOOL axTrusted = AXIsProcessTrusted();
    BOOL menuAutoHide = tuckIsMenuBarAutoHidden();

    CFArrayRef list = CGWindowListCopyWindowInfo(kCGWindowListOptionAll, kCGNullWindowID);
    if (!list) {
        return @{
            @"screen_capture_access": tuckJSONBool(hasScreenCap),
            @"accessibility_trusted": tuckJSONBool(axTrusted),
            @"menu_bar_auto_hide": tuckJSONBool(menuAutoHide),
            @"conflict_level": @"none",
            @"conflict_detected": tuckJSONBool(NO),
            @"conflict_managers": @[],
            @"external_spacer_count": @(0),
            @"items": @[],
        };
    }

    int32_t statusLayer = CGWindowLevelForKey(kCGStatusWindowLevelKey);
    pid_t myPID = getpid();
    uint32_t sepWinNum = atomic_load(&gTuckSepWindowNumber);
    uint32_t spacerWinNum = atomic_load(&gTuckSpacerWindowNumber);
    uint32_t ahSepWinNum = atomic_load(&gTuckAHSepWindowNumber);
    uint32_t ahSpacerWinNum = atomic_load(&gTuckAHSpacerWindowNumber);
    uint32_t ownTrayWinNum = atomic_load(&gTuckOwnTrayWindowNumber);
    int ownTrayX = atomic_load(&gTuckOwnTrayX);
    int ownTrayW = atomic_load(&gTuckOwnTrayW);
    BOOL ownTrayValid = atomic_load(&gTuckOwnTrayValid);

    NSMutableArray<NSMutableArray<NSDictionary *> *> *winsByDisp = [NSMutableArray arrayWithCapacity:dispCount];
    for (uint32_t i = 0; i < dispCount; i++) {
        [winsByDisp addObject:[NSMutableArray array]];
    }
    NSMutableArray<NSDictionary *> *allStatusWins = [NSMutableArray array];

    int activeSepDispIdx = -1;
    BOOL activeSepOnScreen = NO;
    NSArray *arr = (__bridge NSArray *)list;
    for (id winObj in arr) {
        if (![winObj isKindOfClass:[NSDictionary class]]) continue;
        NSDictionary *win = (NSDictionary *)winObj;
        id layerObj = win[(id)kCGWindowLayer];
        if (![layerObj isKindOfClass:[NSNumber class]] || [(NSNumber *)layerObj intValue] != statusLayer) continue;

        id boundsObj = win[(id)kCGWindowBounds];
        CGRect rect = CGRectZero;
        if (![boundsObj isKindOfClass:[NSDictionary class]] ||
            !CGRectMakeWithDictionaryRepresentation((__bridge CFDictionaryRef)boundsObj, &rect)) continue;
        if (!isfinite(rect.origin.x) || !isfinite(rect.origin.y) ||
            !isfinite(rect.size.width) || !isfinite(rect.size.height)) continue;
        if (rect.size.height < 18.0 || rect.size.height > 44.0) continue;

        id widObj = win[(id)kCGWindowNumber];
        id pidObj = win[(id)kCGWindowOwnerPID];
        id titleObj = win[(id)kCGWindowName];
        id ownerObj = win[(id)kCGWindowOwnerName];
        id onScrObj = win[(id)kCGWindowIsOnscreen];
        id alphaObj = win[(id)kCGWindowAlpha];
        CGWindowID wid = [widObj isKindOfClass:[NSNumber class]] ? (CGWindowID)[(NSNumber *)widObj unsignedIntValue] : 0;
        pid_t ownerPID = [pidObj isKindOfClass:[NSNumber class]] ? (pid_t)[(NSNumber *)pidObj intValue] : 0;
        NSString *title = [titleObj isKindOfClass:[NSString class]] ? (NSString *)titleObj : @"";
        NSString *ownerName = [ownerObj isKindOfClass:[NSString class]] ? (NSString *)ownerObj : @"";
        BOOL winOnScreen = [onScrObj isKindOfClass:[NSNumber class]] ? [(NSNumber *)onScrObj boolValue] : NO;
        double winAlpha = [alphaObj isKindOfClass:[NSNumber class]] ? [(NSNumber *)alphaObj doubleValue] : 1.0;

        NSDictionary *rec = @{
            @"wid": @(wid),
            @"pid": @(ownerPID),
            @"owner": ownerName,
            @"title": title,
            @"on_screen": tuckJSONBool(winOnScreen),
            @"alpha": @(winAlpha),
            @"x": @((int)llround(rect.origin.x)),
            @"y": @((int)llround(rect.origin.y)),
            @"w": @((int)llround(rect.size.width)),
            @"h": @((int)llround(rect.size.height)),
        };
        [allStatusWins addObject:rec];

        if ((sepWinNum != 0 && wid == sepWinNum) || [title isEqualToString:@"dev.pocketlake.tuck.menubar.separator"]) {
            int sepMatched = -1;
            double bestScore = 1e18;
            for (uint32_t i = 0; i < dispCount; i++) {
                CGRect db = dispBounds[i];
                if (fabs(rect.origin.y - db.origin.y) > 2.5) continue;
                if (rect.origin.x >= db.origin.x - 2.0 && rect.origin.x < db.origin.x + db.size.width + 2.0) {
                    sepMatched = (int)i;
                    break;
                }
                double dist = fabs(rect.origin.x - db.origin.x);
                if (rect.origin.x < db.origin.x && dist < bestScore) {
                    bestScore = dist;
                    sepMatched = (int)i;
                }
            }
            if (sepMatched >= 0 && (!activeSepOnScreen || winOnScreen)) {
                activeSepDispIdx = sepMatched;
                activeSepOnScreen = winOnScreen;
            }
        }
    }
    CFRelease(list);

    int scanDispIdx = activeSepDispIdx >= 0 ? activeSepDispIdx : 0;
    CGRect scanBounds = dispBounds[scanDispIdx];

    // Assign every status window to its true display, keeping off-screen windows pushed left
    // of scanDispIdx (such as collapsed spacers and hidden icons on a multi-monitor setup
    // with a display to the left of the active display) bound to scanDispIdx instead of
    // misassigning them to the left-side display.
    for (NSDictionary *rec in allStatusWins) {
        CGWindowID wid = [rec[@"wid"] unsignedIntValue];
        NSString *title = rec[@"title"] ?: @"";
        BOOL winOnScreen = [rec[@"on_screen"] boolValue];
        double rx = [rec[@"x"] doubleValue];
        double ry = [rec[@"y"] doubleValue];

        BOOL isTuckCtrl = (sepWinNum != 0 && wid == sepWinNum) ||
                          (spacerWinNum != 0 && wid == spacerWinNum) ||
                          (ahSepWinNum != 0 && wid == ahSepWinNum) ||
                          (ahSpacerWinNum != 0 && wid == ahSpacerWinNum) ||
                          [title isEqualToString:@"dev.pocketlake.tuck.menubar.separator"] ||
                          [title isEqualToString:@"dev.pocketlake.tuck.menubar.spacer"] ||
                          [title containsString:@"dev.pocketlake.tuck.menubar.always_hidden_sep"] ||
                          [title containsString:@"dev.pocketlake.tuck.menubar.always_hidden_spacer"];

        int matchedDisp = -1;
        if (!winOnScreen && fabs(ry - scanBounds.origin.y) <= 2.5 && rx < scanBounds.origin.x) {
            if (isTuckCtrl || rx < scanBounds.origin.x - 400.0) {
                matchedDisp = scanDispIdx;
            }
        }
        if (matchedDisp < 0) {
            double bestScore = 1e18;
            for (uint32_t i = 0; i < dispCount; i++) {
                CGRect db = dispBounds[i];
                if (fabs(ry - db.origin.y) > 2.5) continue;
                BOOL insideX = (rx >= db.origin.x - 2.0 && rx < db.origin.x + db.size.width + 2.0);
                if (insideX) {
                    matchedDisp = (int)i;
                    break;
                }
                double dist = fabs(rx - db.origin.x);
                if (rx < db.origin.x && dist < bestScore) {
                    bestScore = dist;
                    matchedDisp = (int)i;
                }
            }
        }
        if (matchedDisp < 0) continue;
        [winsByDisp[(NSUInteger)matchedDisp] addObject:rec];
    }

    NSDictionary *conflictInfo = tuckDetectExternalManagers(allStatusWins, myPID, sepWinNum, spacerWinNum, ahSepWinNum, ahSpacerWinNum);

    CGDirectDisplayID scanDispID = activeDisps[scanDispIdx];
    int screenOriginX = (int)llround(scanBounds.origin.x);
    int screenW = (int)llround(scanBounds.size.width);
    int notchLeftX = (notchDispID != kCGNullDirectDisplay && scanDispID == notchDispID) ? cachedNotchLeftX : 0;
    int notchRightX = (notchDispID != kCGNullDirectDisplay && scanDispID == notchDispID) ? cachedNotchRightX : 0;

    // Copy current cached AX metadata snapshot (pure memory lock, zero IPC).
    NSDictionary<NSNumber *, NSDictionary *> *axCacheSnap = nil;
    [gTuckAXCacheLock lock];
    axCacheSnap = [gTuckAXByWID copy];
    [gTuckAXCacheLock unlock];

    NSMutableArray<NSDictionary *> *rawWins = [NSMutableArray array];
    BOOL sepFound = NO;
    CGWindowID sepWID = 0;
    pid_t sepOwnerPID = 0;
    int sepX = 0, sepY = 0, sepW = 0, sepH = 0;
    BOOL sepOnScreen = NO;
    BOOL spacerFound = NO;
    CGWindowID spacerWID = 0;
    pid_t spacerOwnerPID = 0;
    int spacerX = 0, spacerY = 0, spacerW = 0, spacerH = 0;
    BOOL spacerOnScreen = NO;
    BOOL ahSepFound = NO;
    CGWindowID ahSepWID = 0;
    pid_t ahSepOwnerPID = 0;
    int ahSepX = 0, ahSepY = 0, ahSepW = 0, ahSepH = 0;
    BOOL ahSepOnScreen = NO;
    BOOL ahSpacerFound = NO;
    CGWindowID ahSpacerWID = 0;
    pid_t ahSpacerOwnerPID = 0;
    int ahSpacerX = 0, ahSpacerY = 0, ahSpacerW = 0, ahSpacerH = 0;
    BOOL ahSpacerOnScreen = NO;
    BOOL selfTrayFound = NO;
    CGWindowID selfTrayWID = 0;
    pid_t selfTrayOwnerPID = 0;
    int selfTrayX = 0, selfTrayW = 0;
    BOOL selfTrayOnScreen = NO;
    BOOL anyOnScreenStatusWin = NO;
    int externalSpacerCount = [conflictInfo[@"external_spacer_count"] intValue];

    // Pass 1: discover Tuck's own zone boundaries and whether the menu bar is currently on-screen
    // on this display BEFORE filtering candidate items (eliminates CGWindowList order dependence).
    for (NSDictionary *w in winsByDisp[(NSUInteger)scanDispIdx]) {
        CGWindowID wid = [w[@"wid"] unsignedIntValue];
        pid_t ownerPID = (pid_t)[w[@"pid"] intValue];
        NSString *title = w[@"title"];
        BOOL winOnScreen = [w[@"on_screen"] boolValue];
        double winAlpha = [w[@"alpha"] doubleValue];
        int x = [w[@"x"] intValue];
        int y = [w[@"y"] intValue];
        int width = [w[@"w"] intValue];
        int height = [w[@"h"] intValue];
        BOOL ctrlOnScreen = winOnScreen && x >= screenOriginX;

        if (winOnScreen && winAlpha > 0.01 && x >= screenOriginX && width >= 12) {
            anyOnScreenStatusWin = YES;
        }

        BOOL isAHSpacer = (ahSpacerWinNum != 0 && wid == ahSpacerWinNum) ||
                          [title containsString:@"dev.pocketlake.tuck.menubar.always_hidden_spacer"];
        if (isAHSpacer) {
            if (!ahSpacerFound || (ctrlOnScreen && !ahSpacerOnScreen) || (ctrlOnScreen == ahSpacerOnScreen && wid > ahSpacerWID)) {
                ahSpacerFound = YES;
                ahSpacerWID = wid;
                ahSpacerOwnerPID = ownerPID;
                ahSpacerX = x;
                ahSpacerY = y;
                ahSpacerW = width;
                ahSpacerH = height;
                ahSpacerOnScreen = ctrlOnScreen;
            }
            continue;
        }
        BOOL isAHSep = (ahSepWinNum != 0 && wid == ahSepWinNum) ||
                       [title containsString:@"dev.pocketlake.tuck.menubar.always_hidden_sep"];
        if (isAHSep) {
            if (!ahSepFound || (ctrlOnScreen && !ahSepOnScreen) || (ctrlOnScreen == ahSepOnScreen && wid > ahSepWID)) {
                ahSepFound = YES;
                ahSepWID = wid;
                ahSepOwnerPID = ownerPID;
                ahSepX = x;
                ahSepY = y;
                ahSepW = width;
                ahSepH = height;
                ahSepOnScreen = ctrlOnScreen;
            }
            continue;
        }
        BOOL isSpacer = (spacerWinNum != 0 && wid == spacerWinNum) ||
                        [title isEqualToString:@"dev.pocketlake.tuck.menubar.spacer"];
        if (isSpacer) {
            if (!spacerFound || (ctrlOnScreen && !spacerOnScreen) || (ctrlOnScreen == spacerOnScreen && wid > spacerWID)) {
                spacerFound = YES;
                spacerWID = wid;
                spacerOwnerPID = ownerPID;
                spacerX = x;
                spacerY = y;
                spacerW = width;
                spacerH = height;
                spacerOnScreen = ctrlOnScreen;
            }
            continue;
        }
        BOOL isSeparator = (sepWinNum != 0 && wid == sepWinNum) ||
                           [title isEqualToString:@"dev.pocketlake.tuck.menubar.separator"];
        if (isSeparator) {
            if (!sepFound || (ctrlOnScreen && !sepOnScreen) || (ctrlOnScreen == sepOnScreen && wid > sepWID)) {
                sepFound = YES;
                sepWID = wid;
                sepOwnerPID = ownerPID;
                sepX = x;
                sepY = y;
                sepW = width;
                sepH = height;
                sepOnScreen = ctrlOnScreen;
            }
            continue;
        }
        NSDictionary *axSelf = axCacheSnap[@(wid)];
        pid_t axSelfPID = axSelf ? (pid_t)[axSelf[@"pid"] intValue] : 0;
        NSString *axSelfBundle = axSelf ? (axSelf[@"bundle_id"] ?: @"") : @"";
        NSString *axSelfApp = axSelf ? (axSelf[@"app_name"] ?: @"") : @"";
        BOOL isOwnTray = (ownTrayWinNum != 0 && wid == ownTrayWinNum) ||
                         (ownTrayValid && ownTrayW >= 12 && [title hasPrefix:@"Item-"] &&
                          abs(x - ownTrayX) <= 6 && abs(width - ownTrayW) <= 6) ||
                         (axSelf != nil &&
                          (axSelfPID == myPID ||
                           [axSelfBundle isEqualToString:@"dev.pocketlake.tuck"] ||
                           [axSelfBundle isEqualToString:@"dev.grinzero.tuck"] ||
                           [axSelfApp isEqualToString:@"Tuck"]));
        if (isOwnTray) {
            if (!selfTrayFound || (ctrlOnScreen && !selfTrayOnScreen) || (ctrlOnScreen == selfTrayOnScreen && wid > selfTrayWID)) {
                selfTrayFound = YES;
                selfTrayWID = wid;
                selfTrayOwnerPID = ownerPID;
                selfTrayX = x;
                selfTrayW = width;
                selfTrayOnScreen = ctrlOnScreen;
            }
            continue;
        }
    }

    // Pass 2: collect genuine managed menu bar items while rejecting invisible (alpha<=0.01),
    // ordered-out/hidden visible-band ghosts, Tuck's own tray window, and prohibited background helpers.
    for (NSDictionary *w in winsByDisp[(NSUInteger)scanDispIdx]) {
        CGWindowID wid = [w[@"wid"] unsignedIntValue];
        pid_t ownerPID = (pid_t)[w[@"pid"] intValue];
        NSString *title = w[@"title"];
        NSString *ownerName = w[@"owner"];
        BOOL winOnScreen = [w[@"on_screen"] boolValue];
        double winAlpha = [w[@"alpha"] doubleValue];
        int x = [w[@"x"] intValue];
        int width = [w[@"w"] intValue];

        if ((ahSpacerWinNum != 0 && wid == ahSpacerWinNum) ||
            (ahSepWinNum != 0 && wid == ahSepWinNum) ||
            (spacerWinNum != 0 && wid == spacerWinNum) ||
            (sepWinNum != 0 && wid == sepWinNum) ||
            (ownTrayWinNum != 0 && wid == ownTrayWinNum) ||
            (selfTrayFound && wid == selfTrayWID)) {
            continue;
        }
        if (ownTrayValid && ownTrayW >= 12 && [title hasPrefix:@"Item-"] &&
            abs(x - ownTrayX) <= 4 && abs(width - ownTrayW) <= 6) {
            continue;
        }
        if (winAlpha <= 0.01) continue;
        if (width < 12 || width > 460) continue;
        if ([title hasPrefix:@"Ice.ControlItem."] ||
            [title containsString:@"dev.pocketlake.tuck"] ||
            [title containsString:@"dev.grinzero.tuck.menubar."]) {
            continue;
        }
        if (ownerPID == myPID) continue;
        if (tuckIsBackgroundHelperIdentifier(title) || tuckIsBackgroundHelperIdentifier(ownerName)) {
            continue;
        }
        if (tuckIsProhibitedBackgroundPID(ownerPID, ownerName)) {
            continue;
        }
        // When the menu bar is visibly on screen (not auto-hidden / not fullscreen), a layer-25
        // window reporting isOnscreen==NO while sitting inside the visible menu bar band (to the
        // right of the on-screen separator, or inside the display outside any hardware notch) is
        // an ordered-out / hidden phantom window rather than a real visible status icon.
        if (!menuAutoHide && anyOnScreenStatusWin && !winOnScreen) {
            if (sepFound && sepOnScreen && x >= sepX - 2) {
                continue;
            }
            if (x >= screenOriginX && !(notchRightX > 0 && x < notchRightX) && (!sepFound || x >= sepX)) {
                continue;
            }
        }
        // Without any active spacer, parked offscreen helper windows far left of the display are ghosts.
        if (!spacerFound && !ahSpacerFound && externalSpacerCount == 0 && !winOnScreen && x < screenOriginX - 4000) {
            continue;
        }
        [rawWins addObject:w];
    }

    BOOL spacerOrderValid = YES;
    if (sepFound && spacerFound) {
        spacerOrderValid = (spacerX <= sepX + 2);
    }
    BOOL ahOrderValid = YES;
    if (ahSepFound) {
        if (spacerFound && spacerOrderValid && ahSepX > spacerX + 2) {
            ahOrderValid = NO;
        } else if (sepFound && ahSepX > sepX + 2) {
            ahOrderValid = NO;
        }
    }
    if (ahSpacerFound) {
        if (ahSepFound && ahSpacerX > ahSepX + 2) {
            ahOrderValid = NO;
        } else if (spacerFound && spacerOrderValid && ahSpacerX > spacerX + 2) {
            ahOrderValid = NO;
        } else if (sepFound && ahSpacerX > sepX + 2) {
            ahOrderValid = NO;
        }
    }

    // Secondary unnotched display mirror discovery (for notch-blocked primary displays).
    BOOL altDragAvailable = NO;
    int altDispIdx = -1;
    int altSepX = 0, altSepY = 0, altSepW = 0, altSepH = 0;
    BOOL altSpacerFound = NO;
    int altSpacerX = 0, altSpacerW = 0;
    int altScreenOriginX = 0, altScreenW = 0;
    NSMutableDictionary<NSString *, NSDictionary *> *altByTitle = [NSMutableDictionary dictionary];
    NSArray<NSDictionary *> *altDispWins = @[];

    for (uint32_t i = 0; i < dispCount; i++) {
        if ((int)i == scanDispIdx) continue;
        if (notchDispID != kCGNullDirectDisplay && activeDisps[i] == notchDispID) continue;
        CGRect ab = dispBounds[i];
        int abOriginX = (int)llround(ab.origin.x);
        for (NSDictionary *sw in winsByDisp[i]) {
            NSString *st = sw[@"title"] ?: @"";
            int swX = [sw[@"x"] intValue];
            int swW = [sw[@"w"] intValue];
            BOOL swOn = [sw[@"on_screen"] boolValue] && swX >= abOriginX;
            if (swOn && [st containsString:@"dev.pocketlake.tuck.menubar.separator"] && swW >= 14 && swW <= 60) {
                altDragAvailable = YES;
                altDispIdx = (int)i;
                altSepX = swX;
                altSepY = [sw[@"y"] intValue];
                altSepW = swW;
                altSepH = [sw[@"h"] intValue];
                altScreenOriginX = abOriginX;
                altScreenW = (int)llround(ab.size.width);
                break;
            }
        }
        if (altDragAvailable) break;
    }
    if (altDragAvailable && altDispIdx >= 0) {
        altDispWins = winsByDisp[(NSUInteger)altDispIdx];
        for (NSDictionary *sw in altDispWins) {
            NSString *st = sw[@"title"] ?: @"";
            int swX = [sw[@"x"] intValue];
            int swW = [sw[@"w"] intValue];
            if ([st containsString:@"dev.pocketlake.tuck.menubar.spacer"]) {
                altSpacerFound = YES;
                altSpacerX = swX;
                altSpacerW = swW;
            }
            if (st.length > 0 && ![st hasPrefix:@"Item-"] && [sw[@"on_screen"] boolValue] && swX >= altScreenOriginX && swW >= 12 && swW <= 460) {
                altByTitle[st] = sw;
            }
        }
    }

    [rawWins sortUsingComparator:^NSComparisonResult(NSDictionary *a, NSDictionary *b) {
        NSComparisonResult cmpX = [a[@"x"] compare:b[@"x"]];
        if (cmpX != NSOrderedSame) return cmpX;
        return [a[@"wid"] compare:b[@"wid"]];
    }];

    // Only drop provably off-screen shadows overlapping an on-screen window at the exact same slot;
    // keep same-visibility same-slot candidates intact so Go can resolve AX + pixel evidence before dedup.
    NSArray<NSDictionary *> *dedupWins = tuckFilterOverlappingGeometryWins(rawWins);

    // Count occurrences of (bundleID + title) to build deterministic disambiguators.
    NSMutableDictionary<NSString *, NSNumber *> *keyCounts = [NSMutableDictionary dictionary];
    NSMutableArray<NSDictionary *> *outItems = [NSMutableArray array];

    for (NSDictionary *w in dedupWins) {
        CGWindowID wid = [w[@"wid"] unsignedIntValue];
        int x = [w[@"x"] intValue];
        int y = [w[@"y"] intValue];
        int width = [w[@"w"] intValue];
        int height = [w[@"h"] intValue];
        int centerX = x + width / 2;
        BOOL onScreen = [w[@"on_screen"] boolValue] && x >= screenOriginX;
        NSString *owner = w[@"owner"] ?: @"";
        NSString *winTitle = w[@"title"] ?: @"";

        NSDictionary *ax = axCacheSnap[@(wid)];
        NSString *axApp = ax ? (ax[@"app_name"] ?: @"") : @"";
        NSString *axBundle = ax ? (ax[@"bundle_id"] ?: @"") : @"";
        NSString *axTitle = ax ? (ax[@"title"] ?: @"") : @"";
        NSString *axDesc = ax ? (ax[@"desc"] ?: @"") : @"";
        pid_t cgOwnerPID = (pid_t)[w[@"pid"] intValue];
        pid_t axPID = ax ? (pid_t)[ax[@"pid"] intValue] : cgOwnerPID;

        if (axPID == myPID ||
            [axBundle isEqualToString:@"dev.pocketlake.tuck"] ||
            [axBundle isEqualToString:@"dev.grinzero.tuck"] ||
            [axApp isEqualToString:@"Tuck"]) {
            continue;
        }
        if (tuckIsBackgroundHelperIdentifier(axBundle) || tuckIsBackgroundHelperIdentifier(axApp)) {
            continue;
        }
        if (sepFound && abs(x - sepX) <= 2 && abs(width - sepW) <= 4) {
            continue;
        }

        NSString *displayName = tuckFriendlyDisplayName(owner, winTitle, axApp, axDesc);
        if (tuckIsBackgroundHelperIdentifier(displayName)) {
            continue;
        }
        NSString *baseKey = axBundle.length > 0
            ? [NSString stringWithFormat:@"%@::%@", axBundle, winTitle.length > 0 ? winTitle : @"item"]
            : [NSString stringWithFormat:@"%@::%@", owner, winTitle.length > 0 ? winTitle : @"item"];
        int seq = [keyCounts[baseKey] intValue];
        keyCounts[baseKey] = @(seq + 1);

        NSString *disambig = [NSString stringWithFormat:@"#%d", seq];
        NSString *identityKey = [NSString stringWithFormat:@"%@::%@", baseKey, disambig];
        NSString *sessionID = [NSString stringWithFormat:@"%@::w%u", baseKey, wid];

        BOOL immovable = [winTitle isEqualToString:@"Clock"] || [winTitle isEqualToString:@"BentoBox-0"] || [winTitle isEqualToString:@"Siri"];

        // Ground-truth three-zone classification:
        // [Always-Hidden] < ahSpacer/ahSep < [Hidden] < spacer/sep < [Visible]
        NSString *zone = @"visible";
        if (ahOrderValid && ahSpacerFound && centerX < ahSpacerX) {
            zone = @"always_hidden";
        } else if (ahOrderValid && ahSepFound && !ahSpacerFound && centerX < ahSepX) {
            zone = @"always_hidden";
        } else if (spacerFound && spacerOrderValid) {
            zone = (centerX < spacerX) ? @"hidden" : @"visible";
        } else if (sepFound) {
            zone = (centerX < sepX) ? @"hidden" : @"visible";
        } else {
            zone = onScreen ? @"visible" : @"hidden";
        }

        BOOL altOnScreen = NO;
        int altX = 0, altY = 0;
        if (altDragAvailable && sepFound) {
            NSDictionary *altMatch = nil;
            if (winTitle.length > 0 && ![winTitle hasPrefix:@"Item-"]) {
                altMatch = altByTitle[winTitle];
            }
            if (!altMatch) {
                int relOffset = x - sepX;
                int expectAltX = altSepX + relOffset;
                for (NSDictionary *sw in altDispWins) {
                    int swX = [sw[@"x"] intValue];
                    int swW = [sw[@"w"] intValue];
                    if ([sw[@"on_screen"] boolValue] && swX >= altScreenOriginX &&
                        abs(swX - expectAltX) <= 4 && abs(swW - width) <= 4) {
                        altMatch = sw;
                        break;
                    }
                }
            }
            if (altMatch) {
                altOnScreen = YES;
                altX = [altMatch[@"x"] intValue] + [altMatch[@"w"] intValue] / 2;
                altY = [altMatch[@"y"] intValue] + [altMatch[@"h"] intValue] / 2;
            }
        }

        [outItems addObject:@{
            @"id": sessionID,
            @"identity_key": identityKey,
            @"disambiguator": disambig,
            @"window_id": @(wid),
            @"display_id": @((uint32_t)scanDispID),
            @"source_pid": @(axPID),
            @"owner_pid": @(cgOwnerPID),
            @"owner": displayName,
            @"app_name": axApp,
            @"bundle_id": axBundle,
            @"title": winTitle,
            @"badge": [axTitle stringByTrimmingCharactersInSet:[NSCharacterSet whitespaceAndNewlineCharacterSet]],
            @"zone": zone,
            @"x": @(x),
            @"y": @(y),
            @"width": @(width),
            @"height": @(height),
            @"on_screen": tuckJSONBool(onScreen),
            @"immovable": tuckJSONBool(immovable),
            @"has_real_pixels": tuckJSONBool(NO),
            @"alt_on_screen": tuckJSONBool(altOnScreen),
            @"alt_x": @(altX),
            @"alt_y": @(altY),
        }];
    }

    return @{
        @"screen_capture_access": tuckJSONBool(hasScreenCap),
        @"accessibility_trusted": tuckJSONBool(axTrusted),
        @"menu_bar_auto_hide": tuckJSONBool(menuAutoHide),
        @"display_id": @((uint32_t)scanDispID),
        @"conflict_level": conflictInfo[@"conflict_level"],
        @"conflict_detected": conflictInfo[@"conflict_detected"],
        @"conflict_managers": conflictInfo[@"conflict_managers"],
        @"external_spacer_count": conflictInfo[@"external_spacer_count"],
        @"separator_found": tuckJSONBool(sepFound),
        @"separator_window_id": @(sepWID),
        @"separator_owner_pid": @(sepOwnerPID),
        @"separator_x": @(sepX),
        @"separator_y": @(sepY),
        @"separator_width": @(sepW),
        @"separator_height": @(sepH),
        @"separator_on_screen": tuckJSONBool(sepOnScreen),
        @"spacer_found": tuckJSONBool(spacerFound),
        @"spacer_window_id": @(spacerWID),
        @"spacer_owner_pid": @(spacerOwnerPID),
        @"spacer_x": @(spacerX),
        @"spacer_y": @(spacerY),
        @"spacer_width": @(spacerW),
        @"spacer_height": @(spacerH),
        @"spacer_on_screen": tuckJSONBool(spacerOnScreen),
        @"spacer_order_valid": tuckJSONBool(spacerOrderValid),
        @"always_hidden_order_valid": tuckJSONBool(ahOrderValid),
        @"always_hidden_sep_found": tuckJSONBool(ahSepFound),
        @"always_hidden_sep_window_id": @(ahSepWID),
        @"always_hidden_sep_owner_pid": @(ahSepOwnerPID),
        @"always_hidden_sep_x": @(ahSepX),
        @"always_hidden_sep_y": @(ahSepY),
        @"always_hidden_sep_width": @(ahSepW),
        @"always_hidden_sep_height": @(ahSepH),
        @"always_hidden_sep_on_screen": tuckJSONBool(ahSepOnScreen),
        @"always_hidden_spacer_found": tuckJSONBool(ahSpacerFound),
        @"always_hidden_spacer_window_id": @(ahSpacerWID),
        @"always_hidden_spacer_owner_pid": @(ahSpacerOwnerPID),
        @"always_hidden_spacer_x": @(ahSpacerX),
        @"always_hidden_spacer_y": @(ahSpacerY),
        @"always_hidden_spacer_width": @(ahSpacerW),
        @"always_hidden_spacer_height": @(ahSpacerH),
        @"always_hidden_spacer_on_screen": tuckJSONBool(ahSpacerOnScreen),
        @"own_tray_found": tuckJSONBool(selfTrayFound),
        @"own_tray_window_id": @(selfTrayWID),
        @"own_tray_owner_pid": @(selfTrayOwnerPID),
        @"own_tray_x": @(selfTrayX),
        @"own_tray_width": @(selfTrayW),
        @"own_tray_on_screen": tuckJSONBool(selfTrayOnScreen),
        @"screen_origin_x": @(screenOriginX),
        @"screen_width": @(screenW),
        @"notch_left_x": @(notchLeftX),
        @"notch_right_x": @(notchRightX),
        @"alt_drag_available": tuckJSONBool(altDragAvailable),
        @"alt_sep_x": @(altSepX),
        @"alt_sep_y": @(altSepY),
        @"alt_sep_width": @(altSepW),
        @"alt_sep_height": @(altSepH),
        @"alt_spacer_found": tuckJSONBool(altSpacerFound),
        @"alt_spacer_x": @(altSpacerX),
        @"alt_spacer_width": @(altSpacerW),
        @"alt_screen_origin_x": @(altScreenOriginX),
        @"alt_screen_width": @(altScreenW),
        @"items": outItems,
    };
}

char *tuck_menubar_probe_geometry_json(void) {
    @autoreleasepool {
        @try {
            NSDictionary *env = tuckCollectGeometrySnapshotDict();
            NSData *jsonData = [NSJSONSerialization dataWithJSONObject:env options:0 error:nil];
            if (!jsonData) {
                return strdup("{\"screen_capture_access\":false,\"accessibility_trusted\":false,\"items\":[]}");
            }
            NSString *str = [[NSString alloc] initWithData:jsonData encoding:NSUTF8StringEncoding];
            return tuck_mb_strdup_nsstring(str, "{\"items\":[]}");
        } @catch (NSException *ex) {
            (void)ex;
            return strdup("{\"screen_capture_access\":false,\"accessibility_trusted\":false,\"items\":[]}");
        }
    }
}

// =========================================================================
// Async Bounded AX Identity Resolution (80ms per-PID cap, Control Center aware)
// =========================================================================

typedef struct {
    CGWindowID wid;
    pid_t pid;
    int cx;
    int wy;
    BOOL matched;
} TuckAXStatusWin;

static void tuckProbeAppsAXParallel(
    NSArray<NSRunningApplication *> *candidates,
    CFAbsoluteTime start,
    double budgetSec,
    float perAppTimeoutSec,
    NSMutableArray<NSDictionary *> *outItems,
    NSMutableSet<NSNumber *> *outNoExtrasPIDs
) {
    NSUInteger count = candidates.count;
    if (count == 0) return;
    NSLock *collectLock = [[NSLock alloc] init];
    dispatch_queue_t q = dispatch_get_global_queue(QOS_CLASS_USER_INITIATED, 0);
    // Cap concurrent Mach AX IPC workers so 60+ background apps never starve real menu bar apps.
    dispatch_semaphore_t sem = dispatch_semaphore_create(12);
    dispatch_apply(count, q, ^(size_t idx) {
        dispatch_semaphore_wait(sem, DISPATCH_TIME_FOREVER);
        @autoreleasepool {
            @try {
                if (CFAbsoluteTimeGetCurrent() - start >= budgetSec) {
                    return;
                }
                NSRunningApplication *app = candidates[idx];
                pid_t pid = app.processIdentifier;
                AXUIElementRef appEl = AXUIElementCreateApplication(pid);
                if (!appEl) return;
                @try {
                    AXUIElementSetMessagingTimeout(appEl, perAppTimeoutSec);

                    CFTypeRef extras = NULL;
                    AXError axErr = AXUIElementCopyAttributeValue(appEl, CFSTR("AXExtrasMenuBar"), &extras);
                    if (axErr == kAXErrorSuccess && extras) {
                        @try {
                            if (CFGetTypeID(extras) == AXUIElementGetTypeID()) {
                                AXUIElementSetMessagingTimeout((AXUIElementRef)extras, perAppTimeoutSec);
                                CFTypeRef children = NULL;
                                if (AXUIElementCopyAttributeValue((AXUIElementRef)extras, kAXChildrenAttribute, &children) == kAXErrorSuccess && children) {
                                    @try {
                                        if (CFGetTypeID(children) == CFArrayGetTypeID()) {
                                            NSArray *arr = (__bridge NSArray *)children;
                                            NSMutableArray<NSDictionary *> *local = [NSMutableArray arrayWithCapacity:arr.count];
                                            NSString *appName = app.localizedName ?: @"";
                                            NSString *bundleID = app.bundleIdentifier ?: @"";
                                            static CFArrayRef sAXAttrs = NULL;
                                            static dispatch_once_t attrsOnce;
                                            dispatch_once(&attrsOnce, ^{
                                                CFStringRef keys[4] = {
                                                    kAXPositionAttribute,
                                                    kAXSizeAttribute,
                                                    kAXTitleAttribute,
                                                    kAXDescriptionAttribute,
                                                };
                                                sAXAttrs = CFArrayCreate(kCFAllocatorDefault, (const void **)keys, 4, &kCFTypeArrayCallBacks);
                                            });
                                            for (id child in arr) {
                                                CFTypeRef childCF = (__bridge CFTypeRef)child;
                                                if (!childCF || CFGetTypeID(childCF) != AXUIElementGetTypeID()) continue;
                                                AXUIElementRef cEl = (AXUIElementRef)childCF;
                                                AXUIElementSetMessagingTimeout(cEl, perAppTimeoutSec);
                                                CGPoint pt = CGPointZero;
                                                CGSize sz = CGSizeZero;
                                                NSString *t = @"";
                                                NSString *d = @"";
                                                // Single batched Mach IPC fetches all 4 attributes in one round-trip (4x fewer RPCs).
                                                CFArrayRef vals = NULL;
                                                if (sAXAttrs && AXUIElementCopyMultipleAttributeValues(cEl, sAXAttrs, 0, &vals) == kAXErrorSuccess && vals) {
                                                    @try {
                                                        CFIndex n = CFArrayGetCount(vals);
                                                        if (n >= 1) {
                                                            CFTypeRef v = CFArrayGetValueAtIndex(vals, 0);
                                                            if (v && CFGetTypeID(v) == AXValueGetTypeID()) {
                                                                AXValueGetValue((AXValueRef)v, kAXValueCGPointType, &pt);
                                                            }
                                                        }
                                                        if (n >= 2) {
                                                            CFTypeRef v = CFArrayGetValueAtIndex(vals, 1);
                                                            if (v && CFGetTypeID(v) == AXValueGetTypeID()) {
                                                                AXValueGetValue((AXValueRef)v, kAXValueCGSizeType, &sz);
                                                            }
                                                        }
                                                        if (n >= 3) {
                                                            CFTypeRef v = CFArrayGetValueAtIndex(vals, 2);
                                                            if (v && CFGetTypeID(v) == CFStringGetTypeID()) {
                                                                t = [(__bridge NSString *)v copy];
                                                            }
                                                        }
                                                        if (n >= 4) {
                                                            CFTypeRef v = CFArrayGetValueAtIndex(vals, 3);
                                                            if (v && CFGetTypeID(v) == CFStringGetTypeID()) {
                                                                d = [(__bridge NSString *)v copy];
                                                            }
                                                        }
                                                    } @finally {
                                                        CFRelease(vals);
                                                    }
                                                }
                                                if (!isfinite(pt.x) || !isfinite(pt.y) || !isfinite(sz.width) || !isfinite(sz.height)) continue;
                                                // Ignore zero-sized / disabled macOS 26 parked AX slots (e.g. (0,1117) 0x0 or (-1,1116)).
                                                if (sz.width < 4 || sz.width > 500 || sz.height < 4 || sz.height > 64) continue;
                                                [local addObject:@{
                                                    @"app_name": appName,
                                                    @"bundle_id": bundleID,
                                                    @"pid": @(pid),
                                                    @"x": @((int)round(pt.x)),
                                                    @"y": @((int)round(pt.y)),
                                                    @"w": @((int)round(sz.width)),
                                                    @"title": t ?: @"",
                                                    @"desc": d ?: @"",
                                                }];
                                            }
                                            if (local.count > 0) {
                                                [collectLock lock];
                                                @try {
                                                    [outItems addObjectsFromArray:local];
                                                } @finally {
                                                    [collectLock unlock];
                                                }
                                            }
                                        }
                                    } @finally {
                                        CFRelease(children);
                                    }
                                }
                            }
                        } @finally {
                            CFRelease(extras);
                        }
                    } else if (outNoExtrasPIDs != nil &&
                               (axErr == kAXErrorAttributeUnsupported || axErr == kAXErrorNoValue || axErr == kAXErrorInvalidUIElement)) {
                        [collectLock lock];
                        @try {
                            [outNoExtrasPIDs addObject:@(pid)];
                        } @finally {
                            [collectLock unlock];
                        }
                    }
                } @finally {
                    CFRelease(appEl);
                }
            } @catch (NSException *ex) {
                (void)ex;
            } @finally {
                dispatch_semaphore_signal(sem);
            }
        }
    });
}

void tuck_menubar_clear_ax_cache(void) {
    tuckEnsureMenuBarState();
    [gTuckAXCacheLock lock];
    @try {
        [gTuckAXByWID removeAllObjects];
        [gTuckAXNoExtrasExpiry removeAllObjects];
        [gTuckAXKnownExtrasPIDs removeAllObjects];
        gTuckAXLastWinSig = 0;
        gTuckAXCacheUpdatedAt = 0;
    } @finally {
        [gTuckAXCacheLock unlock];
    }
}

char *tuck_menubar_resolve_ax_json(int32_t timeout_ms) {
    @autoreleasepool {
        @try {
            tuckEnsureMenuBarState();
            if (!AXIsProcessTrusted()) {
                return strdup("{\"trusted\":false,\"identities\":{}}");
            }
            if (timeout_ms < 100) timeout_ms = 350;
            if (timeout_ms > 2000) timeout_ms = 2000;

            CFAbsoluteTime start = CFAbsoluteTimeGetCurrent();
            double budgetSec = (double)timeout_ms / 1000.0;

            // 1. Collect current CG status-layer windows FIRST (~1-2ms) so we know exact candidate PIDs & layout signature.
            CFArrayRef list = CGWindowListCopyWindowInfo(kCGWindowListOptionAll, kCGNullWindowID);
            TuckAXStatusWin statusWins[256];
            int statusCount = 0;
            uint64_t winSig = 1469598103934665603ULL;
            NSMutableSet<NSNumber *> *statusPIDs = [NSMutableSet set];
            if (list) {
                @try {
                    int32_t statusLayer = CGWindowLevelForKey(kCGStatusWindowLevelKey);
                    NSArray *wins = (__bridge NSArray *)list;
                    for (id winObj in wins) {
                        if (![winObj isKindOfClass:[NSDictionary class]]) continue;
                        NSDictionary *win = (NSDictionary *)winObj;
                        id layerObj = win[(id)kCGWindowLayer];
                        if (![layerObj isKindOfClass:[NSNumber class]] || [(NSNumber *)layerObj intValue] != statusLayer) continue;
                        id boundsObj = win[(id)kCGWindowBounds];
                        CGRect rect = CGRectZero;
                        if (![boundsObj isKindOfClass:[NSDictionary class]] ||
                            !CGRectMakeWithDictionaryRepresentation((__bridge CFDictionaryRef)boundsObj, &rect)) continue;
                        if (!isfinite(rect.origin.x) || !isfinite(rect.origin.y) ||
                            !isfinite(rect.size.width) || !isfinite(rect.size.height)) continue;
                        if (rect.size.height < 18.0 || rect.size.height > 44.0 || rect.size.width < 12.0 || rect.size.width > 460.0) continue;
                        id alphaObj = win[(id)kCGWindowAlpha];
                        if ([alphaObj isKindOfClass:[NSNumber class]] && [(NSNumber *)alphaObj doubleValue] <= 0.01) continue;
                        id titleObj = win[(id)kCGWindowName];
                        NSString *wTitle = [titleObj isKindOfClass:[NSString class]] ? (NSString *)titleObj : @"";
                        if (tuckIsBackgroundHelperIdentifier(wTitle)) continue;
                        id widObj = win[(id)kCGWindowNumber];
                        if (![widObj isKindOfClass:[NSNumber class]]) continue;
                        id pidObj = win[(id)kCGWindowOwnerPID];
                        id ownerObj = win[(id)kCGWindowOwnerName];
                        NSString *wOwner = [ownerObj isKindOfClass:[NSString class]] ? (NSString *)ownerObj : @"";
                        pid_t ownerPID = [pidObj isKindOfClass:[NSNumber class]] ? (pid_t)[(NSNumber *)pidObj intValue] : 0;
                        if (tuckIsBackgroundHelperIdentifier(wOwner) || tuckIsProhibitedBackgroundPID(ownerPID, wOwner)) continue;
                        if (statusCount < 256) {
                            CGWindowID wid = (CGWindowID)[(NSNumber *)widObj unsignedIntValue];
                            int cx = (int)llround(rect.origin.x + rect.size.width / 2.0);
                            int wy = (int)llround(rect.origin.y);
                            statusWins[statusCount].wid = wid;
                            statusWins[statusCount].pid = ownerPID;
                            statusWins[statusCount].cx = cx;
                            statusWins[statusCount].wy = wy;
                            statusWins[statusCount].matched = NO;
                            statusCount++;
                            winSig = (winSig ^ (uint64_t)wid) * 1099511628211ULL;
                            winSig = (winSig ^ (uint64_t)(uint32_t)cx) * 1099511628211ULL;
                            winSig = (winSig ^ (uint64_t)(uint32_t)wy) * 1099511628211ULL;
                            if (ownerPID > 0) {
                                [statusPIDs addObject:@(ownerPID)];
                            }
                        }
                    }
                } @finally {
                    CFRelease(list);
                }
            }

            // Fast-path: if status-window geometry signature is unchanged and cache was updated < 2s ago
            // (invalidated immediately on app launch/terminate or layout change), return verified cached identities.
            // Whenever the status-bar layout signature changes (e.g. an existing app or Control Center module enables
            // a new menu bar icon), immediately clear the bounded negative PID cache so newly enabled items are never missed!
            NSMutableSet<NSNumber *> *noExtrasSnap = nil;
            NSSet<NSNumber *> *knownExtrasSnap = nil;
            NSMutableDictionary<NSString *, NSDictionary *> *cachedOut = nil;
            [gTuckAXCacheLock lock];
            @try {
                BOOL sigChanged = (gTuckAXLastWinSig != 0 && winSig != gTuckAXLastWinSig);
                if (sigChanged) {
                    [gTuckAXNoExtrasExpiry removeAllObjects];
                }
                if (statusCount > 0 && winSig == gTuckAXLastWinSig && gTuckAXCacheUpdatedAt > 0 &&
                    (start - gTuckAXCacheUpdatedAt) < 2.0) {
                    cachedOut = [NSMutableDictionary dictionaryWithCapacity:(NSUInteger)statusCount];
                    for (int w = 0; w < statusCount; w++) {
                        NSDictionary *hit = gTuckAXByWID[@(statusWins[w].wid)];
                        if (hit) {
                            cachedOut[[NSString stringWithFormat:@"%u", statusWins[w].wid]] = hit;
                        }
                    }
                } else {
                    knownExtrasSnap = [gTuckAXKnownExtrasPIDs copy];
                    noExtrasSnap = [NSMutableSet set];
                    NSMutableArray<NSNumber *> *expiredKeys = nil;
                    for (NSNumber *pidKey in gTuckAXNoExtrasExpiry) {
                        double expAt = [gTuckAXNoExtrasExpiry[pidKey] doubleValue];
                        if (expAt > start) {
                            [noExtrasSnap addObject:pidKey];
                        } else {
                            if (!expiredKeys) expiredKeys = [NSMutableArray array];
                            [expiredKeys addObject:pidKey];
                        }
                    }
                    if (expiredKeys.count > 0) {
                        [gTuckAXNoExtrasExpiry removeObjectsForKeys:expiredKeys];
                    }
                }
            } @finally {
                [gTuckAXCacheLock unlock];
            }

            if (cachedOut != nil) {
                NSDictionary *resp = @{
                    @"trusted": tuckJSONBool(YES),
                    @"elapsed_ms": @((int)llround((CFAbsoluteTimeGetCurrent() - start) * 1000.0)),
                    @"identities": cachedOut,
                };
                NSData *jsonData = [NSJSONSerialization dataWithJSONObject:resp options:0 error:nil];
                if (!jsonData) return strdup("{\"trusted\":true,\"identities\":{}}");
                NSString *str = [[NSString alloc] initWithData:jsonData encoding:NSUTF8StringEncoding];
                return tuck_mb_strdup_nsstring(str, "{\"trusted\":true,\"identities\":{}}");
            }

            NSMutableArray<NSRunningApplication *> *priorityApps = [NSMutableArray arrayWithCapacity:statusPIDs.count + 4];
            NSMutableArray<NSRunningApplication *> *fallbackApps = [NSMutableArray array];
            pid_t myPID = getpid();
            BOOL callerOnMain = [NSThread isMainThread];
            NSArray<NSRunningApplication *> *allApps = [[NSWorkspace sharedWorkspace] runningApplications];
            for (NSRunningApplication *app in allApps) {
                if (app.activationPolicy == NSApplicationActivationPolicyProhibited) continue;
                if (tuckIsBackgroundHelperIdentifier(app.bundleIdentifier) ||
                    tuckIsBackgroundHelperIdentifier(app.localizedName)) {
                    continue;
                }
                if (app.processIdentifier == myPID) {
                    if (!callerOnMain) {
                        [priorityApps addObject:app];
                    }
                    continue;
                }
                NSNumber *pidNum = @(app.processIdentifier);
                if ([statusPIDs containsObject:pidNum] || [knownExtrasSnap containsObject:pidNum]) {
                    [priorityApps addObject:app];
                } else if (![noExtrasSnap containsObject:pidNum]) {
                    [fallbackApps addObject:app];
                }
            }

            // 2. Pass 1: probe apps owning status-layer windows or known menu bar apps first (~5-25ms).
            NSMutableArray<NSDictionary *> *axItems = [NSMutableArray array];
            tuckProbeAppsAXParallel(priorityApps, start, budgetSec, 0.20f, axItems, nil);

            NSMutableDictionary<NSString *, NSDictionary *> *outMap = [NSMutableDictionary dictionary];
            NSMutableDictionary<NSNumber *, NSDictionary *> *freshCache = [NSMutableDictionary dictionary];
            NSMutableSet<NSNumber *> *usedAX = [NSMutableSet set];

            TuckAXStatusWin *winsPtr = statusWins;
            int (^matchUnmatched)(void) = ^int {
                int remaining = 0;
                for (int w = 0; w < statusCount; w++) {
                    if (winsPtr[w].matched) continue;
                    int cx = winsPtr[w].cx;
                    int wy = winsPtr[w].wy;
                    NSDictionary *matched = nil;
                    NSInteger bestIdx = -1;
                    int bestDist = 14;
                    for (NSUInteger i = 0; i < axItems.count; i++) {
                        if ([usedAX containsObject:@(i)]) continue;
                        NSDictionary *ax = axItems[i];
                        if (abs([ax[@"y"] intValue] - wy) > 14) continue;
                        int axCenterX = [ax[@"x"] intValue] + [ax[@"w"] intValue] / 2;
                        int dist = abs(axCenterX - cx);
                        if (dist <= bestDist) {
                            bestDist = dist;
                            matched = ax;
                            bestIdx = (NSInteger)i;
                        }
                    }
                    if (bestIdx >= 0 && matched) {
                        winsPtr[w].matched = YES;
                        [usedAX addObject:@(bestIdx)];
                        freshCache[@(winsPtr[w].wid)] = matched;
                        outMap[[NSString stringWithFormat:@"%u", winsPtr[w].wid]] = matched;
                    } else {
                        remaining++;
                    }
                }
                return remaining;
            };

            int unmatched = matchUnmatched();

            // 3. Pass 2 (only if Control Center-hosted or unmatched windows remain AND uncached apps exist):
            // probe remaining candidates in parallel and record non-menubar PIDs into negative cache.
            if (unmatched > 0 && fallbackApps.count > 0 && (CFAbsoluteTimeGetCurrent() - start < budgetSec)) {
                NSMutableSet<NSNumber *> *newNoExtras = [NSMutableSet set];
                tuckProbeAppsAXParallel(fallbackApps, start, budgetSec, 0.15f, axItems, newNoExtras);
                if (newNoExtras.count > 0) {
                    NSNumber *expiry = @(CFAbsoluteTimeGetCurrent() + kTuckAXNoExtrasTTL);
                    [gTuckAXCacheLock lock];
                    @try {
                        for (NSNumber *pidKey in newNoExtras) {
                            gTuckAXNoExtrasExpiry[pidKey] = expiry;
                        }
                    } @finally {
                        [gTuckAXCacheLock unlock];
                    }
                }
                unmatched = matchUnmatched();
            }

            if (statusCount > 0) {
                [gTuckAXCacheLock lock];
                @try {
                    if (CFAbsoluteTimeGetCurrent() - gTuckAXCacheUpdatedAt > kTuckAXCacheTTL) {
                        [gTuckAXByWID removeAllObjects];
                    }
                    [gTuckAXByWID addEntriesFromDictionary:freshCache];
                    for (NSDictionary *axEntry in axItems) {
                        NSNumber *axPidNum = axEntry[@"pid"];
                        if (axPidNum && [axPidNum intValue] > 0) {
                            [gTuckAXKnownExtrasPIDs addObject:axPidNum];
                        }
                    }
                    // Only stamp fast-path winSig when every status window resolved; if transient CPU
                    // load caused any miss, allow the next refresh to re-probe unmatched items immediately.
                    gTuckAXLastWinSig = (unmatched == 0) ? winSig : 0;
                    gTuckAXCacheUpdatedAt = CFAbsoluteTimeGetCurrent();
                } @finally {
                    [gTuckAXCacheLock unlock];
                }
            }

            NSDictionary *resp = @{
                @"trusted": tuckJSONBool(YES),
                @"elapsed_ms": @((int)llround((CFAbsoluteTimeGetCurrent() - start) * 1000.0)),
                @"identities": outMap,
            };
            NSData *jsonData = [NSJSONSerialization dataWithJSONObject:resp options:0 error:nil];
            if (!jsonData) return strdup("{\"trusted\":true,\"identities\":{}}");
            NSString *str = [[NSString alloc] initWithData:jsonData encoding:NSUTF8StringEncoding];
            return tuck_mb_strdup_nsstring(str, "{\"trusted\":true,\"identities\":{}}");
        } @catch (NSException *ex) {
            (void)ex;
            return strdup("{\"trusted\":false,\"identities\":{}}");
        }
    }
}

// =========================================================================
// On-Demand Batch Icon Capture (Zero Background Capture When Hidden)
// =========================================================================

char *tuck_menubar_capture_icons_json(const char *wids_csv) {
    @autoreleasepool {
        @try {
            tuckEnsureMenuBarState();
            BOOL hasScreenCap = NO;
            if (@available(macOS 10.15, *)) {
                hasScreenCap = CGPreflightScreenCaptureAccess();
            } else {
                hasScreenCap = YES;
            }
            if (!hasScreenCap) {
                // Revocation hygiene: immediately drop captured sensitive pixels from cache.
                tuck_menubar_clear_icon_cache();
            }

            NSMutableSet<NSNumber *> *wantedWIDs = [NSMutableSet set];
            if (wids_csv && wids_csv[0] != '\0') {
                NSString *csv = [NSString stringWithUTF8String:wids_csv];
                if (csv) {
                    for (NSString *tok in [csv componentsSeparatedByString:@","]) {
                        if (wantedWIDs.count >= 256) break;
                        long long v = [tok longLongValue];
                        if (v > 0 && v <= UINT32_MAX) [wantedWIDs addObject:@((uint32_t)v)];
                    }
                }
            }
            if (wantedWIDs.count == 0) {
                return strdup(hasScreenCap
                    ? "{\"screen_capture_access\":true,\"icons\":{}}"
                    : "{\"screen_capture_access\":false,\"icons\":{}}");
            }

            tuck_CGWindowListCreateImageFn captureFn = hasScreenCap ? tuckGetCGWindowListCreateImage() : NULL;
            NSDictionary<NSNumber *, NSDictionary *> *axCacheSnap = nil;
            [gTuckAXCacheLock lock];
            @try {
                axCacheSnap = [gTuckAXByWID copy];
            } @finally {
                [gTuckAXCacheLock unlock];
            }

            // Look up metadata (including on-screen status) for wanted window IDs.
            CGDirectDisplayID capDisps[16];
            uint32_t capDispCount = 0;
            if (CGGetActiveDisplayList(16, capDisps, &capDispCount) != kCGErrorSuccess || capDispCount == 0) {
                capDisps[0] = CGMainDisplayID();
                capDispCount = 1;
            }
            CGRect capDispBounds[16];
            for (uint32_t i = 0; i < capDispCount; i++) {
                capDispBounds[i] = CGDisplayBounds(capDisps[i]);
            }

            NSMutableDictionary<NSNumber *, NSDictionary *> *winMeta = [NSMutableDictionary dictionary];
            CFArrayRef list = CGWindowListCopyWindowInfo(kCGWindowListOptionAll, kCGNullWindowID);
            if (list) {
                @try {
                    for (id winObj in (__bridge NSArray *)list) {
                        if (![winObj isKindOfClass:[NSDictionary class]]) continue;
                        NSDictionary *win = (NSDictionary *)winObj;
                        id widObj = win[(id)kCGWindowNumber];
                        if (![widObj isKindOfClass:[NSNumber class]]) continue;
                        CGWindowID wid = (CGWindowID)[(NSNumber *)widObj unsignedIntValue];
                        if (![wantedWIDs containsObject:@(wid)]) continue;
                        id boundsObj = win[(id)kCGWindowBounds];
                        CGRect rect = CGRectZero;
                        if ([boundsObj isKindOfClass:[NSDictionary class]]) {
                            CGRectMakeWithDictionaryRepresentation((__bridge CFDictionaryRef)boundsObj, &rect);
                        }
                        double rw = isfinite(rect.size.width) ? fmax(24.0, fmin(256.0, rect.size.width)) : 28.0;
                        double rh = isfinite(rect.size.height) ? fmax(24.0, fmin(256.0, rect.size.height)) : 28.0;
                        id titleObj = win[(id)kCGWindowName];
                        id ownerObj = win[(id)kCGWindowOwnerName];
                        id pidObj = win[(id)kCGWindowOwnerPID];
                        id onScrObj = win[(id)kCGWindowIsOnscreen];
                        BOOL rawOnScr = [onScrObj isKindOfClass:[NSNumber class]] ? [(NSNumber *)onScrObj boolValue] : NO;
                        BOOL inAnyDispX = NO;
                        for (uint32_t i = 0; i < capDispCount; i++) {
                            CGRect db = capDispBounds[i];
                            if (fabs(rect.origin.y - db.origin.y) <= 2.5 &&
                                rect.origin.x >= db.origin.x - 2.0 &&
                                rect.origin.x < db.origin.x + db.size.width + 2.0) {
                                inAnyDispX = YES;
                                break;
                            }
                        }
                        winMeta[@(wid)] = @{
                            @"title": [titleObj isKindOfClass:[NSString class]] ? (NSString *)titleObj : @"",
                            @"owner": [ownerObj isKindOfClass:[NSString class]] ? (NSString *)ownerObj : @"",
                            @"pid": [pidObj isKindOfClass:[NSNumber class]] ? (NSNumber *)pidObj : @(0),
                            @"on_screen": tuckJSONBool(rawOnScr && inAnyDispX),
                            @"w": @((int)llround(rw)),
                            @"h": @((int)llround(rh)),
                        };
                    }
                } @finally {
                    CFRelease(list);
                }
            }

            NSMutableDictionary<NSString *, NSDictionary *> *iconsOut = [NSMutableDictionary dictionary];
            for (NSNumber *widNum in wantedWIDs) {
                CGWindowID wid = [widNum unsignedIntValue];
                NSDictionary *meta = winMeta[widNum];
                NSDictionary *ax = axCacheSnap[widNum];
                NSString *winTitle = meta ? (meta[@"title"] ?: @"") : @"";
                BOOL metaOnScreen = meta ? [meta[@"on_screen"] boolValue] : NO;
                NSString *axApp = ax ? (ax[@"app_name"] ?: @"") : @"";
                NSString *axBundle = ax ? (ax[@"bundle_id"] ?: @"") : @"";
                NSString *axDesc = ax ? (ax[@"desc"] ?: @"") : @"";
                NSString *axTitle = ax ? (ax[@"title"] ?: @"") : @"";
                pid_t axPID = ax ? (pid_t)[ax[@"pid"] intValue] : (meta ? (pid_t)[meta[@"pid"] intValue] : 0);
                CGFloat width = meta ? [meta[@"w"] doubleValue] : 28.0;
                CGFloat height = meta ? [meta[@"h"] doubleValue] : 28.0;

                NSString *cacheKey = axBundle.length > 0
                    ? [NSString stringWithFormat:@"%@::%@", axBundle, winTitle.length > 0 ? winTitle : @"item"]
                    : [NSString stringWithFormat:@"w%u", wid];

                NSString *pngB64 = @"";
                BOOL hasReal = NO;
                BOOL emptyOnScreen = NO;
                BOOL captureFailed = NO;
                NSString *src = @"fallback";

                if (captureFn != NULL) {
                    CGImageRef cg = captureFn(CGRectNull, kCGWindowListOptionIncludingWindow, wid,
                                              kCGWindowImageBoundsIgnoreFraming | kCGWindowImageBestResolution);
                    if (cg != NULL) {
                        BOOL verifiedTransparent = NO;
                        NSData *pngData = tuckEncodeVisibleCGImagePNG(cg, &verifiedTransparent);
                        CGImageRelease(cg);
                        if (pngData && pngData.length > 0) {
                            pngB64 = [pngData base64EncodedStringWithOptions:0] ?: @"";
                            if (pngB64.length > 0) {
                                hasReal = YES;
                                src = @"live";
                                tuckSaveMemCachedIcon(cacheKey, pngB64, YES, @"live");
                            } else {
                                captureFailed = YES;
                            }
                        } else if (verifiedTransparent && metaOnScreen) {
                            // ONLY mark empty_on_screen when a valid CGImage was captured and pixel
                            // inspection verified it contains <10 visible alpha pixels while on-screen.
                            emptyOnScreen = YES;
                        } else {
                            captureFailed = YES;
                        }
                    } else {
                        // CGWindowListCreateImage returned NULL (transient capture/permissions/backing failure):
                        // NEVER misclassify a capture failure as a verified empty on-screen phantom window!
                        captureFailed = YES;
                    }
                }

                if (pngB64.length == 0 && hasScreenCap && !emptyOnScreen) {
                    NSDictionary *cached = tuckLoadMemCachedIcon(cacheKey);
                    if (cached) {
                        pngB64 = cached[@"png_b64"] ?: @"";
                        hasReal = [cached[@"has_real_pixels"] boolValue];
                        src = @"cache";
                    }
                }

                if (pngB64.length == 0 && !emptyOnScreen) {
                    __block NSString *fallbackB64 = @"";
                    tuckRunOnMainSyncIfAppRunning(^{
                        @autoreleasepool {
                            @try {
                                if ([winTitle isEqualToString:@"WiFi"] || [axDesc hasPrefix:@"Wi"]) {
                                    fallbackB64 = tuckRenderSFSymbolPNG(@"wifi", width, height, @"");
                                } else if ([winTitle isEqualToString:@"Battery"]) {
                                    fallbackB64 = tuckRenderSFSymbolPNG(@"battery.100", width, height, @"");
                                } else if ([winTitle isEqualToString:@"BentoBox-0"]) {
                                    fallbackB64 = tuckRenderSFSymbolPNG(@"switch.2", width, height, @"");
                                } else if ([axApp isEqualToString:@"Spotlight"] || [winTitle isEqualToString:@"Spotlight"]) {
                                    fallbackB64 = tuckRenderSFSymbolPNG(@"magnifyingglass", width, height, @"");
                                } else if ([winTitle isEqualToString:@"Sound"]) {
                                    fallbackB64 = tuckRenderSFSymbolPNG(@"speaker.wave.2.fill", width, height, @"");
                                } else if ([winTitle isEqualToString:@"Display"]) {
                                    fallbackB64 = tuckRenderSFSymbolPNG(@"sun.max.fill", width, height, @"");
                                } else if ([winTitle isEqualToString:@"FocusModes"]) {
                                    fallbackB64 = tuckRenderSFSymbolPNG(@"moon.fill", width, height, @"");
                                } else if ([winTitle isEqualToString:@"Clock"]) {
                                    fallbackB64 = tuckRenderSFSymbolPNG(@"clock", width, height, @"");
                                } else if (axPID > 0) {
                                    NSRunningApplication *runApp = [NSRunningApplication runningApplicationWithProcessIdentifier:axPID];
                                    NSString *runBid = runApp ? (runApp.bundleIdentifier ?: @"") : @"";
                                    // NEVER stamp Control Center's own app icon onto unresolved third-party or phantom windows!
                                    BOOL isSystemHost = [runBid isEqualToString:@"com.apple.controlcenter"] ||
                                                        [runBid isEqualToString:@"com.apple.systemuiserver"] ||
                                                        [runBid isEqualToString:@"com.apple.WindowManager"];
                                    if (runApp && runApp.icon && !isSystemHost &&
                                        runApp.activationPolicy != NSApplicationActivationPolicyProhibited &&
                                        !tuckIsBackgroundHelperIdentifier(runBid)) {
                                        NSString *badge = [axTitle stringByTrimmingCharactersInSet:[NSCharacterSet whitespaceAndNewlineCharacterSet]];
                                        fallbackB64 = tuckRenderAppIconPNG(runApp.icon, width, height, badge);
                                    }
                                }
                            } @catch (NSException *ex) {
                                (void)ex;
                                fallbackB64 = @"";
                            }
                        }
                    });
                    pngB64 = fallbackB64 ?: @"";
                }

                NSString *finalSrc = emptyOnScreen ? @"empty_on_screen" : ((pngB64.length == 0 && captureFailed) ? @"capture_failed" : src);
                iconsOut[[NSString stringWithFormat:@"%u", wid]] = @{
                    @"png_b64": pngB64 ?: @"",
                    @"has_real_pixels": tuckJSONBool(hasReal),
                    @"empty_on_screen": tuckJSONBool(emptyOnScreen),
                    @"source": finalSrc,
                };
            }

            NSDictionary *resp = @{
                @"screen_capture_access": tuckJSONBool(hasScreenCap),
                @"icons": iconsOut,
            };
            NSData *jsonData = [NSJSONSerialization dataWithJSONObject:resp options:0 error:nil];
            if (!jsonData) return strdup("{\"screen_capture_access\":false,\"icons\":{}}");
            NSString *str = [[NSString alloc] initWithData:jsonData encoding:NSUTF8StringEncoding];
            return tuck_mb_strdup_nsstring(str, "{\"screen_capture_access\":false,\"icons\":{}}");
        } @catch (NSException *ex) {
            (void)ex;
            return strdup("{\"screen_capture_access\":false,\"icons\":{}}");
        }
    }
}

char *tuck_menubar_list_items_json_ex(int32_t include_icons) {
    (void)include_icons;
    return tuck_menubar_probe_geometry_json();
}

char *tuck_menubar_list_items_json(void) {
    return tuck_menubar_probe_geometry_json();
}

// Pure read-only native self-test exercising the compiled ObjC pixel-transparency classifier,
// helper-identifier filter, and geometry same-slot overlap filter without touching NSStatusBar.
char *tuck_menubar_verify_phantom_rules_json(void) {
    @autoreleasepool {
        @try {
            // 1. P1-1: Distinguish NULL / invalid capture vs verified transparent CGImage vs opaque CGImage.
            BOOL nullEmpty = YES;
            NSData *nullPNG = tuckEncodeVisibleCGImagePNG(NULL, &nullEmpty);

            BOOL transEmpty = NO;
            NSData *transPNG = nil;
            BOOL opaqueEmpty = YES;
            NSData *opaquePNG = nil;

            CGColorSpaceRef cs = CGColorSpaceCreateWithName(kCGColorSpaceSRGB);
            if (cs) {
                uint8_t *clearBuf = (uint8_t *)calloc(32 * 32, 4);
                CGContextRef clearCtx = clearBuf ? CGBitmapContextCreate(clearBuf, 32, 32, 8, 32 * 4, cs,
                                                                         kCGImageAlphaPremultipliedLast | kCGBitmapByteOrder32Big) : NULL;
                if (clearCtx) {
                    CGImageRef clearCG = CGBitmapContextCreateImage(clearCtx);
                    CGContextRelease(clearCtx);
                    if (clearCG) {
                        transPNG = tuckEncodeVisibleCGImagePNG(clearCG, &transEmpty);
                        CGImageRelease(clearCG);
                    }
                }
                free(clearBuf);

                uint8_t *solidBuf = (uint8_t *)calloc(32 * 32, 4);
                if (solidBuf) {
                    for (size_t i = 0; i < 32 * 32; i++) {
                        solidBuf[i * 4 + 0] = 255;
                        solidBuf[i * 4 + 1] = 255;
                        solidBuf[i * 4 + 2] = 255;
                        solidBuf[i * 4 + 3] = 255;
                    }
                    CGContextRef solidCtx = CGBitmapContextCreate(solidBuf, 32, 32, 8, 32 * 4, cs,
                                                                  kCGImageAlphaPremultipliedLast | kCGBitmapByteOrder32Big);
                    if (solidCtx) {
                        CGImageRef solidCG = CGBitmapContextCreateImage(solidCtx);
                        CGContextRelease(solidCtx);
                        if (solidCG) {
                            opaquePNG = tuckEncodeVisibleCGImagePNG(solidCG, &opaqueEmpty);
                            CGImageRelease(solidCG);
                        }
                    }
                    free(solidBuf);
                }
                CGColorSpaceRelease(cs);
            }

            // 2. P1-2: Helper filter must block Electron/Chromium/XPC subprocesses while preserving VPN/tool companions.
            NSDictionary *helperChecks = @{
                @"electron_lark_helper": tuckJSONBool(tuckIsBackgroundHelperIdentifier(@"com.electron.lark.helper")),
                @"electron_lark_renderer": tuckJSONBool(tuckIsBackgroundHelperIdentifier(@"com.electron.lark.helper.renderer")),
                @"helper_network": tuckJSONBool(tuckIsBackgroundHelperIdentifier(@"com.vendor.app.helper.network")),
                @"safari_autofill_helper": tuckJSONBool(tuckIsBackgroundHelperIdentifier(@"com.apple.SafariPlatformSupport.Helper")),
                @"xpc_service": tuckJSONBool(tuckIsBackgroundHelperIdentifier(@"com.vendor.agent.xpc")),
                @"vpn_helper_blocked": tuckJSONBool(tuckIsBackgroundHelperIdentifier(@"com.vpn.helper")),
                @"onepassword_helper_blocked": tuckJSONBool(tuckIsBackgroundHelperIdentifier(@"com.agilebits.onepassword7-helper")),
            };

            // 3. P1-3: Same-slot geometry filter must keep BOTH on-screen candidates (low-WID shell + high-WID real icon),
            // while still dropping an off-screen shadow overlapping an on-screen window at the exact same slot.
            NSArray<NSDictionary *> *sameSlotBothOn = @[
                @{@"wid": @(100), @"x": @(1348), @"w": @(38), @"on_screen": tuckJSONBool(YES)},
                @{@"wid": @(500), @"x": @(1348), @"w": @(38), @"on_screen": tuckJSONBool(YES)},
            ];
            NSArray<NSDictionary *> *keptBoth = tuckFilterOverlappingGeometryWins(sameSlotBothOn);
            NSMutableArray<NSNumber *> *keptBothWIDs = [NSMutableArray array];
            for (NSDictionary *d in keptBoth) [keptBothWIDs addObject:d[@"wid"]];

            NSArray<NSDictionary *> *sameSlotMixed = @[
                @{@"wid": @(101), @"x": @(1348), @"w": @(38), @"on_screen": tuckJSONBool(NO)},
                @{@"wid": @(501), @"x": @(1348), @"w": @(38), @"on_screen": tuckJSONBool(YES)},
            ];
            NSArray<NSDictionary *> *keptMixed = tuckFilterOverlappingGeometryWins(sameSlotMixed);
            NSMutableArray<NSNumber *> *keptMixedWIDs = [NSMutableArray array];
            for (NSDictionary *d in keptMixed) [keptMixedWIDs addObject:d[@"wid"]];

            // 4. Divider position sanitization: missing tray key or corrupt tray key must NOT wipe valid divider keys.
            NSDictionary *missingTrayEval = tuckEvaluateSavedStatusItemPositions(@{
                @"NSStatusItem Preferred Position dev.pocketlake.tuck.menubar.separator": @(320.0),
                @"NSStatusItem Preferred Position dev.pocketlake.tuck.menubar.spacer": @(340.0),
                @"NSStatusItem Preferred Position dev.pocketlake.tuck.menubar.always_hidden_sep": @(360.0),
                @"NSStatusItem Preferred Position dev.pocketlake.tuck.menubar.always_hidden_spacer": @(380.0),
            });
            NSDictionary *badTrayOnlyEval = tuckEvaluateSavedStatusItemPositions(@{
                @"NSStatusItem Preferred Position Item-0": @(500.0),
                @"NSStatusItem Preferred Position dev.pocketlake.tuck.menubar.separator": @(320.0),
                @"NSStatusItem Preferred Position dev.pocketlake.tuck.menubar.spacer": @(340.0),
            });
            NSDictionary *invertedDividerEval = tuckEvaluateSavedStatusItemPositions(@{
                @"NSStatusItem Preferred Position dev.pocketlake.tuck.menubar.separator": @(400.0),
                @"NSStatusItem Preferred Position dev.pocketlake.tuck.menubar.spacer": @(300.0),
            });
            NSDictionary *nonNumericStringEval = tuckEvaluateSavedStatusItemPositions(@{
                @"NSStatusItem Preferred Position dev.pocketlake.tuck.menubar.separator": @"corrupt",
                @"NSStatusItem Preferred Position dev.pocketlake.tuck.menubar.spacer": @(340.0),
                @"NSStatusItem Preferred Position dev.pocketlake.tuck.menubar.always_hidden_sep": @(360.0),
                @"NSStatusItem Preferred Position dev.pocketlake.tuck.menubar.always_hidden_spacer": @(380.0),
            });
            NSDictionary *trailingGarbageStringEval = tuckEvaluateSavedStatusItemPositions(@{
                @"NSStatusItem Preferred Position dev.pocketlake.tuck.menubar.separator": @"320px",
                @"NSStatusItem Preferred Position dev.pocketlake.tuck.menubar.spacer": @(340.0),
            });
            NSDictionary *boolNumberEval = tuckEvaluateSavedStatusItemPositions(@{
                @"NSStatusItem Preferred Position dev.pocketlake.tuck.menubar.separator": @YES,
                @"NSStatusItem Preferred Position dev.pocketlake.tuck.menubar.spacer": @(340.0),
            });
            NSDictionary *validNumericStringEval = tuckEvaluateSavedStatusItemPositions(@{
                @"NSStatusItem Preferred Position dev.pocketlake.tuck.menubar.separator": @"320.5",
                @"NSStatusItem Preferred Position dev.pocketlake.tuck.menubar.spacer": @"340.0",
            });

            // 5. Deferred order anomaly decision state machine + cooldown + 4-item target size recovery.
            NSInteger streak = 0;
            TuckOrderDecision dec1 = tuckEvaluateOrderAnomalyDecision(YES, &streak, 100.0, 0.0, 5.0);
            TuckOrderDecision decRecover = tuckEvaluateOrderAnomalyDecision(NO, &streak, 100.2, 0.0, 5.0);
            BOOL recoveredStreakZero = (streak == 0);
            TuckOrderDecision dec2a = tuckEvaluateOrderAnomalyDecision(YES, &streak, 101.0, 0.0, 5.0);
            TuckOrderDecision dec2b = tuckEvaluateOrderAnomalyDecision(YES, &streak, 101.25, 0.0, 5.0);
            TuckOrderDecision decCool1 = tuckEvaluateOrderAnomalyDecision(YES, &streak, 102.0, 101.25, 5.0);
            TuckOrderDecision decCool2 = tuckEvaluateOrderAnomalyDecision(YES, &streak, 102.25, 101.25, 5.0);

            TuckStatusItemTargetSizes rebuildCollapsed = tuckComputeStatusItemTargetSizes(
                YES, YES, YES, NO, @"whale", NO, NO, NO, NO
            );
            TuckStatusItemTargetSizes rebuildExpandedAnchored = tuckComputeStatusItemTargetSizes(
                NO, YES, NO, NO, @"whale", YES, YES, YES, YES
            );

            NSDictionary *resp = @{
                @"null_png_present": tuckJSONBool(nullPNG != nil && nullPNG.length > 0),
                @"null_marked_empty": tuckJSONBool(nullEmpty),
                @"transparent_png_present": tuckJSONBool(transPNG != nil && transPNG.length > 0),
                @"transparent_marked_empty": tuckJSONBool(transEmpty),
                @"opaque_png_present": tuckJSONBool(opaquePNG != nil && opaquePNG.length > 0),
                @"opaque_marked_empty": tuckJSONBool(opaqueEmpty),
                @"helper_checks": helperChecks,
                @"same_slot_both_on_wids": keptBothWIDs,
                @"same_slot_mixed_wids": keptMixedWIDs,
                @"position_sanitize_checks": @{
                    @"missing_tray_reset_dividers": missingTrayEval[@"reset_dividers"],
                    @"missing_tray_remove_count": @([(NSArray *)missingTrayEval[@"remove_keys"] count]),
                    @"bad_tray_only_reset_dividers": badTrayOnlyEval[@"reset_dividers"],
                    @"bad_tray_only_remove_keys": badTrayOnlyEval[@"remove_keys"],
                    @"inverted_divider_reset_dividers": invertedDividerEval[@"reset_dividers"],
                    @"inverted_divider_remove_count": @([(NSArray *)invertedDividerEval[@"remove_keys"] count]),
                    @"non_numeric_string_reset_dividers": nonNumericStringEval[@"reset_dividers"],
                    @"trailing_garbage_string_reset_dividers": trailingGarbageStringEval[@"reset_dividers"],
                    @"bool_number_reset_dividers": boolNumberEval[@"reset_dividers"],
                    @"valid_numeric_string_reset_dividers": validNumericStringEval[@"reset_dividers"],
                },
                @"order_verify_checks": @{
                    @"first_anomaly_defers": tuckJSONBool(dec1 == TuckOrderDecisionDeferRecheck),
                    @"transient_recovery_ok": tuckJSONBool(decRecover == TuckOrderDecisionOK && recoveredStreakZero),
                    @"second_confirm_rebuilds": tuckJSONBool(dec2a == TuckOrderDecisionDeferRecheck && dec2b == TuckOrderDecisionRebuild),
                    @"cooldown_skips_rebuild": tuckJSONBool(decCool1 == TuckOrderDecisionDeferRecheck && decCool2 == TuckOrderDecisionCooldownSkip),
                },
                @"rebuild_size_checks": @{
                    @"collapsed_sep_len": @(rebuildCollapsed.sepLen),
                    @"collapsed_spacer_len": @(rebuildCollapsed.spacerLen),
                    @"collapsed_ah_sep_len": @(rebuildCollapsed.ahSepLen),
                    @"collapsed_ah_spacer_len": @(rebuildCollapsed.ahSpacerLen),
                    @"anchored_sep_len": @(rebuildExpandedAnchored.sepLen),
                    @"anchored_spacer_len": @(rebuildExpandedAnchored.spacerLen),
                    @"anchored_ah_sep_len": @(rebuildExpandedAnchored.ahSepLen),
                    @"anchored_ah_spacer_len": @(rebuildExpandedAnchored.ahSpacerLen),
                },
            };
            NSData *jsonData = [NSJSONSerialization dataWithJSONObject:resp options:0 error:nil];
            if (!jsonData) return strdup("{}");
            NSString *str = [[NSString alloc] initWithData:jsonData encoding:NSUTF8StringEncoding];
            return tuck_mb_strdup_nsstring(str, "{}");
        } @catch (NSException *ex) {
            (void)ex;
            return strdup("{}");
        }
    }
}

// =========================================================================
// Safe Minimized Physical Cmd+Drag & Click-Through (Ice-Grade Cursor Guard)
// =========================================================================

static BOOL tuckReadCurrentCursor(CGPoint *outPt) {
    CGEventRef ev = CGEventCreate(NULL);
    if (!ev) return NO;
    if (outPt) *outPt = CGEventGetLocation(ev);
    CFRelease(ev);
    return YES;
}

static BOOL tuckAnyUserMouseButtonOrModifierActive(void) {
    // Query hardware HID state (NOT CombinedSessionState) so Tuck's own synthetic
    // kCGSessionEventTap Cmd-drag events never self-trigger user_intervened (-10)
    // on consecutive moves while still immediately yielding to any physical user input.
    CGEventSourceStateID st = kCGEventSourceStateHIDSystemState;
    for (uint32_t btn = 0; btn < 8; btn++) {
        if (CGEventSourceButtonState(st, (CGMouseButton)btn)) {
            return YES;
        }
    }
    CGEventFlags flags = CGEventSourceFlagsState(st);
    CGEventFlags activeMods = flags & (kCGEventFlagMaskCommand |
                                       kCGEventFlagMaskControl |
                                       kCGEventFlagMaskAlternate |
                                       kCGEventFlagMaskShift);
    return activeMods != 0;
}

// Returns the minimum idle duration in milliseconds since the user's last physical hardware
// mouse movement, drag, button press/release, scroll wheel, or key event. Returns 0
// immediately whenever any hardware mouse button or modifier key is actively held.
int32_t tuck_menubar_user_idle_ms(void) {
    if (tuckAnyUserMouseButtonOrModifierActive()) {
        return 0;
    }
    CGEventSourceStateID st = kCGEventSourceStateHIDSystemState;
    const CGEventType types[] = {
        kCGEventMouseMoved,
        kCGEventLeftMouseDown,
        kCGEventLeftMouseUp,
        kCGEventLeftMouseDragged,
        kCGEventRightMouseDown,
        kCGEventRightMouseUp,
        kCGEventRightMouseDragged,
        kCGEventOtherMouseDown,
        kCGEventOtherMouseUp,
        kCGEventOtherMouseDragged,
        kCGEventScrollWheel,
        kCGEventKeyDown,
        kCGEventFlagsChanged,
    };
    double minSec = 3600.0;
    for (size_t i = 0; i < sizeof(types) / sizeof(types[0]); i++) {
        CFTimeInterval sec = CGEventSourceSecondsSinceLastEventType(st, types[i]);
        if (sec < 0.0) sec = 0.0;
        if (sec < minSec) minSec = sec;
    }
    if (minSec > 3600.0) minSec = 3600.0;
    return (int32_t)llround(minSec * 1000.0);
}

static void tuckPermitLocalEvents(CGEventSourceRef src) {
    if (src) {
        CGEventSourceSetLocalEventsSuppressionInterval(src, 0.0);
        CGEventSourceSetLocalEventsFilterDuringSuppressionState(
            src,
            kCGEventFilterMaskPermitAllEvents,
            kCGEventSuppressionStateSuppressionInterval
        );
        CGEventSourceSetLocalEventsFilterDuringSuppressionState(
            src,
            kCGEventFilterMaskPermitAllEvents,
            kCGEventSuppressionStateRemoteMouseDrag
        );
    }
    CGEventSourceRef combined = CGEventSourceCreate(kCGEventSourceStateCombinedSessionState);
    if (combined) {
        CGEventSourceSetLocalEventsSuppressionInterval(combined, 0.0);
        CGEventSourceSetLocalEventsFilterDuringSuppressionState(
            combined,
            kCGEventFilterMaskPermitAllEvents,
            kCGEventSuppressionStateSuppressionInterval
        );
        CGEventSourceSetLocalEventsFilterDuringSuppressionState(
            combined,
            kCGEventFilterMaskPermitAllEvents,
            kCGEventSuppressionStateRemoteMouseDrag
        );
        CFRelease(combined);
    }
}

int32_t tuck_menubar_cmd_drag_ex(int32_t from_x, int32_t from_y, int32_t to_x, int32_t to_y, int32_t steps) {
    if (!AXIsProcessTrusted()) {
        return -1;
    }
    if (llabs((long long)from_x - (long long)to_x) < 4) {
        return -2;
    }
    if (tuckAnyUserMouseButtonOrModifierActive()) {
        return -10; // User is actively holding a mouse button or modifier; never hijack.
    }
    if (steps < 6) steps = 8;
    if (steps > 12) steps = 12;

    @autoreleasepool {
        CGEventSourceRef src = CGEventSourceCreate(kCGEventSourceStateHIDSystemState);
        if (!src) {
            return -3;
        }
        tuckPermitLocalEvents(src);

        atomic_store(&gTuckSyntheticDragActive, true);
        CGPoint origPt = CGPointMake(400, 400);
        BOOL hasOrig = tuckReadCurrentCursor(&origPt);
        CGPoint startPt = CGPointMake((CGFloat)from_x, (CGFloat)from_y);
        CGPoint endPt = CGPointMake((CGFloat)to_x, (CGFloat)to_y);

        BOOL cursorHidden = NO;
        BOOL mouseDissociated = NO;
        BOOL cmdPressed = NO;
        BOOL mousePressed = NO;
        int32_t result = 0;

        // Ice-grade atomic cursor shield: hide cursor, dissociate hardware mouse from cursor
        // during the brief (~90ms) Cmd+Drag window, and warp silently so the pointer never
        // visibly jumps to the top menu bar or fights the user's hand.
        if (CGDisplayHideCursor(CGMainDisplayID()) == kCGErrorSuccess) {
            cursorHidden = YES;
        }
        if (CGAssociateMouseAndMouseCursorPosition(false) == kCGErrorSuccess) {
            mouseDissociated = YES;
        }
        CGWarpMouseCursorPosition(startPt);
        usleep(8000);

        CGEventRef cmdDown = CGEventCreateKeyboardEvent(src, (CGKeyCode)55, true);
        if (!cmdDown) {
            result = -4;
            goto cleanup;
        }
        CGEventSetFlags(cmdDown, kCGEventFlagMaskCommand);
        CGEventPost(kCGHIDEventTap, cmdDown);
        CFRelease(cmdDown);
        cmdPressed = YES;
        usleep(8000);

        CGEventRef down = CGEventCreateMouseEvent(src, kCGEventLeftMouseDown, startPt, kCGMouseButtonLeft);
        if (!down) {
            result = -4;
            goto cleanup;
        }
        CGEventSetFlags(down, kCGEventFlagMaskCommand);
        CGEventSetIntegerValueField(down, kCGMouseEventClickState, 1);
        CGEventPost(kCGHIDEventTap, down);
        CFRelease(down);
        mousePressed = YES;
        usleep(16000);

        CGPoint prevPt = startPt;
        for (int i = 1; i <= steps; i++) {
            CGFloat t = (CGFloat)i / (CGFloat)steps;
            CGPoint pt = CGPointMake(
                round(startPt.x + (endPt.x - startPt.x) * t),
                round(startPt.y + (endPt.y - startPt.y) * t)
            );
            CGEventRef drag = CGEventCreateMouseEvent(src, kCGEventLeftMouseDragged, pt, kCGMouseButtonLeft);
            if (!drag) {
                result = -4;
                goto cleanup;
            }
            CGEventSetFlags(drag, kCGEventFlagMaskCommand);
            CGEventSetIntegerValueField(drag, kCGMouseEventDeltaX, (int64_t)(pt.x - prevPt.x));
            CGEventSetIntegerValueField(drag, kCGMouseEventDeltaY, (int64_t)(pt.y - prevPt.y));
            CGEventPost(kCGHIDEventTap, drag);
            CFRelease(drag);
            prevPt = pt;
            usleep(4500);
        }
        usleep(14000);

    cleanup:
        if (mousePressed) {
            CGEventRef up = CGEventCreateMouseEvent(src, kCGEventLeftMouseUp, endPt, kCGMouseButtonLeft);
            if (up) {
                CGEventSetFlags(up, cmdPressed ? kCGEventFlagMaskCommand : 0);
                CGEventSetIntegerValueField(up, kCGMouseEventClickState, 1);
                CGEventPost(kCGHIDEventTap, up);
                CFRelease(up);
            }
            usleep(8000);
        }
        if (cmdPressed) {
            CGEventRef cmdUp = CGEventCreateKeyboardEvent(src, (CGKeyCode)55, false);
            if (cmdUp) {
                CGEventSetFlags(cmdUp, 0);
                CGEventPost(kCGHIDEventTap, cmdUp);
                CFRelease(cmdUp);
            }
            usleep(8000);
        }
        if (hasOrig && result != -10) {
            // Silently warp back before showing cursor so zero jump or spurious MouseMoved occurs.
            CGWarpMouseCursorPosition(origPt);
        }
        if (mouseDissociated) {
            CGAssociateMouseAndMouseCursorPosition(true);
        }
        if (cursorHidden) {
            CGDisplayShowCursor(CGMainDisplayID());
        }
        tuckPermitLocalEvents(src);
        CFRelease(src);
        atomic_store(&gTuckSyntheticDragActive, false);
        return result;
    }
}

int32_t tuck_menubar_cmd_drag(int32_t from_x, int32_t to_x) {
    return tuck_menubar_cmd_drag_ex(from_x, 16, to_x, 16, 8);
}

// =========================================================================
// Ice-Aligned Window-Anchored Move Engine (CGEventField 0x33 + scrombleEvent)
// =========================================================================

static const CGEventField kTuckCGEventFieldWindowID = (CGEventField)0x33;

static BOOL tuckRectsNearlyEqual(CGRect a, CGRect b) {
    return fabs(a.origin.x - b.origin.x) <= 0.5 &&
           fabs(a.origin.y - b.origin.y) <= 0.5 &&
           fabs(a.size.width - b.size.width) <= 0.5 &&
           fabs(a.size.height - b.size.height) <= 0.5;
}

static BOOL tuckWindowHasCorrectPosition(CGWindowID srcWID, CGWindowID targetWID, BOOL placeLeft) {
    CGRect sf = CGRectZero;
    CGRect tf = CGRectZero;
    if (!tuckGetWindowFrameCGS(srcWID, &sf) || !tuckGetWindowFrameCGS(targetWID, &tf)) {
        return NO;
    }
    if (placeLeft) {
        return fabs(CGRectGetMaxX(sf) - CGRectGetMinX(tf)) <= 2.0;
    }
    return fabs(CGRectGetMinX(sf) - CGRectGetMaxX(tf)) <= 2.0;
}

static BOOL tuckWindowIsOnRequestedSide(CGWindowID srcWID, CGWindowID targetWID, BOOL placeLeft) {
    CGRect sf = CGRectZero;
    CGRect tf = CGRectZero;
    if (!tuckGetWindowFrameCGS(srcWID, &sf) || !tuckGetWindowFrameCGS(targetWID, &tf)) {
        return NO;
    }
    if (placeLeft) {
        return CGRectGetMaxX(sf) <= CGRectGetMinX(tf) + 2.0;
    }
    return CGRectGetMinX(sf) >= CGRectGetMaxX(tf) - 2.0;
}

static int64_t tuckNextEventUserData(void) {
    int64_t seq = (int64_t)atomic_fetch_add(&gTuckScrombleSeq, 1);
    return (int64_t)0x5455434B00000000LL | (seq & 0xFFFFFFFFLL);
}

static CGEventRef tuckCreateMenuBarItemEvent(
    CGEventType mouseType,
    CGEventFlags flags,
    CGPoint location,
    CGWindowID windowID,
    pid_t targetPID,
    CGEventSourceRef source,
    int64_t userData
) {
    CGEventRef ev = CGEventCreateMouseEvent(source, mouseType, location, kCGMouseButtonLeft);
    if (!ev) return NULL;
    CGEventSetFlags(ev, flags);
    CGEventSetIntegerValueField(ev, kCGEventTargetUnixProcessID, (int64_t)targetPID);
    CGEventSetIntegerValueField(ev, kCGEventSourceUserData, userData);
    CGEventSetIntegerValueField(ev, kCGMouseEventWindowUnderMousePointer, (int64_t)windowID);
    CGEventSetIntegerValueField(ev, kCGMouseEventWindowUnderMousePointerThatCanHandleThisEvent, (int64_t)windowID);
    CGEventSetIntegerValueField(ev, kTuckCGEventFieldWindowID, (int64_t)windowID);
    return ev;
}

typedef struct {
    CFMachPortRef tap1;
    CFMachPortRef tap2;
    CFRunLoopRef rl;
    CGEventRef realEvent;
    pid_t ownerPID;
    int64_t nullUserData;
    int64_t expectedUserData;
    int64_t expectedWID;
    BOOL step1Done;
    BOOL completed;
} TuckScrombleCtx;

static CGEventRef tuckScrombleTap1CB(
    CGEventTapProxy proxy,
    CGEventType type,
    CGEventRef event,
    void *refcon
) {
    (void)proxy;
    TuckScrombleCtx *ctx = (TuckScrombleCtx *)refcon;
    if (!ctx) return event;
    if (type == kCGEventTapDisabledByTimeout || type == kCGEventTapDisabledByUserInput) {
        if (ctx->tap1 && !ctx->step1Done) {
            CGEventTapEnable(ctx->tap1, true);
        }
        return event;
    }
    if (!event) return event;
    if (CGEventGetIntegerValueField(event, kCGEventSourceUserData) != ctx->nullUserData) {
        return event;
    }
    if (!ctx->step1Done) {
        ctx->step1Done = YES;
        if (ctx->tap1) {
            CGEventTapEnable(ctx->tap1, false);
        }
        if (ctx->realEvent) {
            CGEventPost(kCGSessionEventTap, ctx->realEvent);
        }
    }
    return NULL; // Discard the synthetic null marker event.
}

static CGEventRef tuckScrombleTap2CB(
    CGEventTapProxy proxy,
    CGEventType type,
    CGEventRef event,
    void *refcon
) {
    (void)proxy;
    TuckScrombleCtx *ctx = (TuckScrombleCtx *)refcon;
    if (!ctx) return event;
    if (type == kCGEventTapDisabledByTimeout || type == kCGEventTapDisabledByUserInput) {
        if (ctx->tap2 && !ctx->completed) {
            CGEventTapEnable(ctx->tap2, true);
        }
        return event;
    }
    if (!event || ctx->completed) return event;
    if (CGEventGetIntegerValueField(event, kCGEventSourceUserData) != ctx->expectedUserData ||
        CGEventGetIntegerValueField(event, kCGMouseEventWindowUnderMousePointer) != ctx->expectedWID ||
        CGEventGetIntegerValueField(event, kCGMouseEventWindowUnderMousePointerThatCanHandleThisEvent) != ctx->expectedWID ||
        CGEventGetIntegerValueField(event, kTuckCGEventFieldWindowID) != ctx->expectedWID) {
        return event;
    }
    ctx->completed = YES;
    if (ctx->tap2) {
        CGEventTapEnable(ctx->tap2, false);
    }
    if (ctx->realEvent) {
        CGEventPostToPid(ctx->ownerPID, ctx->realEvent);
    }
    if (ctx->rl) {
        CFRunLoopStop(ctx->rl);
    }
    return event;
}

static int32_t tuckScrombleEventToPidAndSession(
    CGEventRef ev,
    pid_t ownerPID,
    int64_t expectedUserData,
    CGWindowID expectedWID,
    int timeoutMs
) {
    if (!ev || ownerPID <= 0) return -4;
    CGEventRef nullEv = CGEventCreate(NULL);
    if (!nullEv) return -4;
    int64_t nullUD = tuckNextEventUserData();
    CGEventSetIntegerValueField(nullEv, kCGEventSourceUserData, nullUD);

    TuckScrombleCtx ctx;
    memset(&ctx, 0, sizeof(ctx));
    ctx.rl = CFRunLoopGetCurrent();
    ctx.realEvent = ev;
    ctx.ownerPID = ownerPID;
    ctx.nullUserData = nullUD;
    ctx.expectedUserData = expectedUserData;
    ctx.expectedWID = (int64_t)expectedWID;

    CGEventType evType = CGEventGetType(ev);
    ctx.tap1 = CGEventTapCreateForPid(
        ownerPID,
        kCGTailAppendEventTap,
        kCGEventTapOptionDefault,
        CGEventMaskBit(kCGEventNull),
        tuckScrombleTap1CB,
        &ctx
    );
    ctx.tap2 = CGEventTapCreate(
        kCGSessionEventTap,
        kCGTailAppendEventTap,
        kCGEventTapOptionListenOnly,
        CGEventMaskBit(evType),
        tuckScrombleTap2CB,
        &ctx
    );
    if (!ctx.tap1 || !ctx.tap2) {
        if (ctx.tap1) {
            CGEventTapEnable(ctx.tap1, false);
            CFMachPortInvalidate(ctx.tap1);
            CFRelease(ctx.tap1);
        }
        if (ctx.tap2) {
            CGEventTapEnable(ctx.tap2, false);
            CFMachPortInvalidate(ctx.tap2);
            CFRelease(ctx.tap2);
        }
        CFRelease(nullEv);
        return -20; // Event tap unsupported or denied on this macOS version / process.
    }

    CFRunLoopSourceRef src1 = CFMachPortCreateRunLoopSource(kCFAllocatorDefault, ctx.tap1, 0);
    CFRunLoopSourceRef src2 = CFMachPortCreateRunLoopSource(kCFAllocatorDefault, ctx.tap2, 0);
    if (!src1 || !src2) {
        if (src1) CFRelease(src1);
        if (src2) CFRelease(src2);
        CGEventTapEnable(ctx.tap1, false);
        CGEventTapEnable(ctx.tap2, false);
        CFMachPortInvalidate(ctx.tap1);
        CFMachPortInvalidate(ctx.tap2);
        CFRelease(ctx.tap1);
        CFRelease(ctx.tap2);
        CFRelease(nullEv);
        return -20;
    }

    CFRunLoopAddSource(ctx.rl, src1, kCFRunLoopDefaultMode);
    CFRunLoopAddSource(ctx.rl, src2, kCFRunLoopDefaultMode);
    CGEventTapEnable(ctx.tap1, true);
    CGEventTapEnable(ctx.tap2, true);

    CGEventPostToPid(ownerPID, nullEv);

    CFAbsoluteTime deadline = CFAbsoluteTimeGetCurrent() + (double)timeoutMs / 1000.0;
    while (!ctx.completed) {
        double rem = deadline - CFAbsoluteTimeGetCurrent();
        if (rem <= 0.0) break;
        CFRunLoopRunInMode(kCFRunLoopDefaultMode, rem, true);
    }

    CFRunLoopRemoveSource(ctx.rl, src1, kCFRunLoopDefaultMode);
    CFRunLoopRemoveSource(ctx.rl, src2, kCFRunLoopDefaultMode);
    CGEventTapEnable(ctx.tap1, false);
    CGEventTapEnable(ctx.tap2, false);
    CFMachPortInvalidate(ctx.tap1);
    CFMachPortInvalidate(ctx.tap2);
    CFRelease(src1);
    CFRelease(src2);
    CFRelease(ctx.tap1);
    CFRelease(ctx.tap2);
    CFRelease(nullEv);

    return ctx.completed ? 0 : -22;
}

typedef struct {
    CFMachPortRef tap;
    CFRunLoopRef rl;
    int64_t expectedUserData;
    int64_t expectedWID;
    BOOL received;
} TuckWaitRecvCtx;

static CGEventRef tuckWaitRecvTapCB(
    CGEventTapProxy proxy,
    CGEventType type,
    CGEventRef event,
    void *refcon
) {
    (void)proxy;
    TuckWaitRecvCtx *ctx = (TuckWaitRecvCtx *)refcon;
    if (!ctx) return event;
    if (type == kCGEventTapDisabledByTimeout || type == kCGEventTapDisabledByUserInput) {
        if (ctx->tap && !ctx->received) {
            CGEventTapEnable(ctx->tap, true);
        }
        return event;
    }
    if (!event || ctx->received) return event;
    if (CGEventGetIntegerValueField(event, kCGEventSourceUserData) != ctx->expectedUserData ||
        CGEventGetIntegerValueField(event, kCGMouseEventWindowUnderMousePointer) != ctx->expectedWID ||
        CGEventGetIntegerValueField(event, kCGMouseEventWindowUnderMousePointerThatCanHandleThisEvent) != ctx->expectedWID ||
        CGEventGetIntegerValueField(event, kTuckCGEventFieldWindowID) != ctx->expectedWID) {
        return event;
    }
    ctx->received = YES;
    if (ctx->tap) {
        CGEventTapEnable(ctx->tap, false);
    }
    if (ctx->rl) {
        CFRunLoopStop(ctx->rl);
    }
    return event;
}

static void tuckPostFallbackEventToSession(
    CGEventRef fallbackEv,
    int64_t expectedUserData,
    CGWindowID expectedWID,
    int timeoutMs
) {
    if (!fallbackEv) return;
    TuckWaitRecvCtx ctx;
    memset(&ctx, 0, sizeof(ctx));
    ctx.rl = CFRunLoopGetCurrent();
    ctx.expectedUserData = expectedUserData;
    ctx.expectedWID = (int64_t)expectedWID;
    ctx.tap = CGEventTapCreate(
        kCGSessionEventTap,
        kCGTailAppendEventTap,
        kCGEventTapOptionListenOnly,
        CGEventMaskBit(CGEventGetType(fallbackEv)),
        tuckWaitRecvTapCB,
        &ctx
    );
    if (!ctx.tap) {
        CGEventPost(kCGSessionEventTap, fallbackEv);
        usleep(12000);
        return;
    }
    CFRunLoopSourceRef src = CFMachPortCreateRunLoopSource(kCFAllocatorDefault, ctx.tap, 0);
    if (!src) {
        CGEventTapEnable(ctx.tap, false);
        CFMachPortInvalidate(ctx.tap);
        CFRelease(ctx.tap);
        CGEventPost(kCGSessionEventTap, fallbackEv);
        usleep(12000);
        return;
    }
    CFRunLoopAddSource(ctx.rl, src, kCFRunLoopDefaultMode);
    CGEventTapEnable(ctx.tap, true);

    CGEventPost(kCGSessionEventTap, fallbackEv);

    CFAbsoluteTime deadline = CFAbsoluteTimeGetCurrent() + (double)timeoutMs / 1000.0;
    while (!ctx.received) {
        double rem = deadline - CFAbsoluteTimeGetCurrent();
        if (rem <= 0.0) break;
        CFRunLoopRunInMode(kCFRunLoopDefaultMode, rem, true);
    }

    CFRunLoopRemoveSource(ctx.rl, src, kCFRunLoopDefaultMode);
    CGEventTapEnable(ctx.tap, false);
    CFMachPortInvalidate(ctx.tap);
    CFRelease(src);
    CFRelease(ctx.tap);
}

static BOOL tuckWaitForWindowFrameChange(CGWindowID wid, CGRect beforeFrame, int timeoutMs) {
    CFAbsoluteTime deadline = CFAbsoluteTimeGetCurrent() + (double)timeoutMs / 1000.0;
    while (CFAbsoluteTimeGetCurrent() < deadline) {
        CGRect cur = CGRectZero;
        if (tuckGetWindowFrameCGS(wid, &cur) && !tuckRectsNearlyEqual(cur, beforeFrame)) {
            return YES;
        }
        usleep(4000);
    }
    return NO;
}

static void tuckWakeUpMenuBarItem(CGWindowID srcWID, pid_t ownerPID, CGEventSourceRef src) {
    CGRect frame = CGRectZero;
    if (!tuckGetWindowFrameCGS(srcWID, &frame)) return;
    CGPoint mid = CGPointMake(CGRectGetMidX(frame), CGRectGetMidY(frame));
    int64_t downUD = tuckNextEventUserData();
    int64_t upUD = tuckNextEventUserData();
    CGEventRef downEv = tuckCreateMenuBarItemEvent(kCGEventLeftMouseDown, kCGEventFlagMaskCommand, mid, srcWID, ownerPID, src, downUD);
    CGEventRef upEv = tuckCreateMenuBarItemEvent(kCGEventLeftMouseUp, 0, mid, srcWID, ownerPID, src, upUD);
    if (downEv && upEv) {
        if (tuckScrombleEventToPidAndSession(downEv, ownerPID, downUD, srcWID, 80) == 0) {
            (void)tuckScrombleEventToPidAndSession(upEv, ownerPID, upUD, srcWID, 80);
        } else {
            tuckPostFallbackEventToSession(upEv, upUD, srcWID, 60);
        }
    }
    if (downEv) CFRelease(downEv);
    if (upEv) CFRelease(upEv);
}

// Moves a menu bar status item window relative to a target anchor window (left or right)
// following Ice's window-anchored Cmd-down/up scromble protocol so moves succeed even when
// the target separator/spacer or source sits behind the hardware notch or off-screen.
// Return codes:
//   0   = moved and positioned cleanly
//  -1   = Accessibility not granted
//  -2   = invalid arguments
//  -3   = event source creation failed
//  -4   = event creation failed
//  -10  = user actively holding mouse button or modifier
//  -20  = CGEventTap creation denied/unsupported (caller may degrade safely)
//  -21  = source or target window frame unavailable
//  -22  = event tap handshake timed out
//  -23  = window frame did not change after move attempts
//  -24  = frame changed but did not settle on requested target side
int32_t tuck_menubar_move_window_anchored(
    uint32_t src_wid,
    int32_t owner_pid,
    uint32_t target_wid,
    int32_t place_left
) {
    if (!AXIsProcessTrusted()) {
        return -1;
    }
    if (src_wid == 0 || target_wid == 0 || src_wid == target_wid || owner_pid <= 0) {
        return -2;
    }
    if (tuckAnyUserMouseButtonOrModifierActive()) {
        return -10;
    }

    @autoreleasepool {
        BOOL wantLeft = (place_left != 0);
        CGRect initialFrame = CGRectZero;
        CGRect targetCheckFrame = CGRectZero;
        if (!tuckGetWindowFrameCGS((CGWindowID)src_wid, &initialFrame) ||
            !tuckGetWindowFrameCGS((CGWindowID)target_wid, &targetCheckFrame)) {
            return -21;
        }
        if (tuckWindowHasCorrectPosition((CGWindowID)src_wid, (CGWindowID)target_wid, wantLeft)) {
            return 0;
        }

        CGEventSourceRef src = CGEventSourceCreate(kCGEventSourceStateHIDSystemState);
        if (!src) {
            return -3;
        }
        tuckPermitLocalEvents(src);

        atomic_store(&gTuckSyntheticDragActive, true);
        CGPoint origPt = CGPointMake(400, 400);
        BOOL hasOrig = tuckReadCurrentCursor(&origPt);
        BOOL cursorHidden = (CGDisplayHideCursor(CGMainDisplayID()) == kCGErrorSuccess);

        int32_t result = -23;
        const int maxAttempts = 3;

        for (int attempt = 1; attempt <= maxAttempts; attempt++) {
            if (tuckAnyUserMouseButtonOrModifierActive()) {
                result = -10;
                break;
            }
            CGRect srcFrame = CGRectZero;
            CGRect dstFrame = CGRectZero;
            if (!tuckGetWindowFrameCGS((CGWindowID)src_wid, &srcFrame) ||
                !tuckGetWindowFrameCGS((CGWindowID)target_wid, &dstFrame)) {
                result = -21;
                break;
            }

            CGPoint startPt = CGPointMake(20000.0, 20000.0);
            CGPoint endPt = wantLeft
                ? CGPointMake(CGRectGetMinX(dstFrame), CGRectGetMidY(dstFrame))
                : CGPointMake(CGRectGetMaxX(dstFrame), CGRectGetMidY(dstFrame));
            CGPoint fallbackPt = CGPointMake(CGRectGetMidX(srcFrame), CGRectGetMidY(srcFrame));

            int64_t downUD = tuckNextEventUserData();
            int64_t upUD = tuckNextEventUserData();
            int64_t fbUD = tuckNextEventUserData();

            CGEventRef downEv = tuckCreateMenuBarItemEvent(
                kCGEventLeftMouseDown, kCGEventFlagMaskCommand, startPt, (CGWindowID)src_wid, (pid_t)owner_pid, src, downUD);
            CGEventRef upEv = tuckCreateMenuBarItemEvent(
                kCGEventLeftMouseUp, 0, endPt, (CGWindowID)target_wid, (pid_t)owner_pid, src, upUD);
            CGEventRef fbEv = tuckCreateMenuBarItemEvent(
                kCGEventLeftMouseUp, 0, fallbackPt, (CGWindowID)src_wid, (pid_t)owner_pid, src, fbUD);

            if (!downEv || !upEv || !fbEv) {
                if (downEv) CFRelease(downEv);
                if (upEv) CFRelease(upEv);
                if (fbEv) CFRelease(fbEv);
                result = -4;
                break;
            }

            tuckPermitLocalEvents(src);

            int32_t rc = tuckScrombleEventToPidAndSession(downEv, (pid_t)owner_pid, downUD, (CGWindowID)src_wid, 120);
            if (rc == 0) {
                (void)tuckWaitForWindowFrameChange((CGWindowID)src_wid, srcFrame, 90);
                CGRect midFrame = srcFrame;
                (void)tuckGetWindowFrameCGS((CGWindowID)src_wid, &midFrame);
                rc = tuckScrombleEventToPidAndSession(upEv, (pid_t)owner_pid, upUD, (CGWindowID)target_wid, 120);
                if (rc == 0) {
                    (void)tuckWaitForWindowFrameChange((CGWindowID)src_wid, midFrame, 120);
                }
            }

            if (rc != 0) {
                tuckPostFallbackEventToSession(fbEv, fbUD, (CGWindowID)src_wid, 80);
                CFRelease(downEv);
                CFRelease(upEv);
                CFRelease(fbEv);
                result = rc;
                if (rc == -20) {
                    break; // Event tap unsupported/denied; do not retry.
                }
                if (attempt < maxAttempts) {
                    tuckWakeUpMenuBarItem((CGWindowID)src_wid, (pid_t)owner_pid, src);
                    usleep(25000);
                }
                continue;
            }

            CFRelease(downEv);
            CFRelease(upEv);
            CFRelease(fbEv);

            // Wait up to 700ms for macOS to finish animating/settling the moved status item.
            BOOL positioned = NO;
            CFAbsoluteTime settleDeadline = CFAbsoluteTimeGetCurrent() + 0.70;
            while (CFAbsoluteTimeGetCurrent() < settleDeadline) {
                if (tuckWindowHasCorrectPosition((CGWindowID)src_wid, (CGWindowID)target_wid, wantLeft)) {
                    positioned = YES;
                    break;
                }
                usleep(15000);
            }
            if (positioned) {
                result = 0;
                break;
            }

            CGRect afterFrame = CGRectZero;
            if (tuckGetWindowFrameCGS((CGWindowID)src_wid, &afterFrame) &&
                !tuckRectsNearlyEqual(afterFrame, initialFrame)) {
                if (tuckWindowIsOnRequestedSide((CGWindowID)src_wid, (CGWindowID)target_wid, wantLeft)) {
                    result = 0;
                    break;
                }
                result = -24;
            } else {
                result = -23;
            }

            if (attempt < maxAttempts) {
                tuckWakeUpMenuBarItem((CGWindowID)src_wid, (pid_t)owner_pid, src);
                usleep(25000);
            }
        }

        if (hasOrig && result != -10) {
            CGWarpMouseCursorPosition(origPt);
        }
        if (cursorHidden) {
            CGDisplayShowCursor(CGMainDisplayID());
        }
        tuckPermitLocalEvents(src);
        CFRelease(src);
        atomic_store(&gTuckSyntheticDragActive, false);
        return result;
    }
}

int32_t tuck_menubar_click_at(int32_t x, int32_t y) {
    if (!AXIsProcessTrusted()) {
        return -1;
    }
    if (tuckAnyUserMouseButtonOrModifierActive()) {
        return -10;
    }
    @autoreleasepool {
        CGEventSourceRef src = CGEventSourceCreate(kCGEventSourceStateHIDSystemState);
        if (!src) return -3;
        tuckPermitLocalEvents(src);

        atomic_store(&gTuckSyntheticDragActive, true);
        CGPoint origPt = CGPointMake(400, 400);
        BOOL hasOrig = tuckReadCurrentCursor(&origPt);
        CGPoint targetPt = CGPointMake((CGFloat)x, (CGFloat)y);

        BOOL cursorHidden = NO;
        BOOL mouseDissociated = NO;
        int32_t result = 0;

        CGEventRef down = CGEventCreateMouseEvent(src, kCGEventLeftMouseDown, targetPt, kCGMouseButtonLeft);
        CGEventRef up = CGEventCreateMouseEvent(src, kCGEventLeftMouseUp, targetPt, kCGMouseButtonLeft);
        if (!down || !up) {
            if (down) CFRelease(down);
            if (up) CFRelease(up);
            result = -4;
            goto cleanup;
        }
        CGEventSetIntegerValueField(down, kCGMouseEventClickState, 1);
        CGEventSetIntegerValueField(up, kCGMouseEventClickState, 1);

        if (tuckAnyUserMouseButtonOrModifierActive()) {
            CFRelease(down);
            CFRelease(up);
            result = -10;
            goto cleanup;
        }

        if (CGDisplayHideCursor(CGMainDisplayID()) == kCGErrorSuccess) {
            cursorHidden = YES;
        }
        if (CGAssociateMouseAndMouseCursorPosition(false) == kCGErrorSuccess) {
            mouseDissociated = YES;
        }
        CGWarpMouseCursorPosition(targetPt);
        usleep(6000);
        CGEventPost(kCGHIDEventTap, down);
        usleep(10000);
        CGEventPost(kCGHIDEventTap, up);
        usleep(10000);

        CFRelease(down);
        CFRelease(up);

    cleanup:
        if (hasOrig && result != -10) {
            CGWarpMouseCursorPosition(origPt);
        }
        if (mouseDissociated) {
            CGAssociateMouseAndMouseCursorPosition(true);
        }
        if (cursorHidden) {
            CGDisplayShowCursor(CGMainDisplayID());
        }
        tuckPermitLocalEvents(src);
        CFRelease(src);
        atomic_store(&gTuckSyntheticDragActive, false);
        return result;
    }
}
