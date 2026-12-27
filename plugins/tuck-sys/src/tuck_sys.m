#import <ApplicationServices/ApplicationServices.h>
#import <Cocoa/Cocoa.h>
#import <CoreFoundation/CoreFoundation.h>
#import <CoreGraphics/CoreGraphics.h>
#import <IOKit/pwr_mgt/IOPMLib.h>
#import <IOKit/ps/IOPowerSources.h>
#import <IOKit/ps/IOPSKeys.h>

#include <dlfcn.h>
#include <math.h>
#include <stdatomic.h>
#include <stdbool.h>
#include <stddef.h>
#include <stdint.h>
#include <stdlib.h>
#include <string.h>

// =========================================================================
// 1. KeepAwake (IOKit IOPMAssertion + IOPowerSources)
// =========================================================================

int32_t tuck_iopm_acquire(const char *assertion_type, const char *reason, uint32_t *out_id) {
    if (!assertion_type || !reason || !out_id) {
        return -1;
    }
    CFStringRef cfType = CFStringCreateWithCString(kCFAllocatorDefault, assertion_type, kCFStringEncodingUTF8);
    CFStringRef cfReason = CFStringCreateWithCString(kCFAllocatorDefault, reason, kCFStringEncodingUTF8);
    if (!cfType || !cfReason) {
        if (cfType) CFRelease(cfType);
        if (cfReason) CFRelease(cfReason);
        return -2;
    }
    IOPMAssertionID aid = kIOPMNullAssertionID;
    IOReturn ret = IOPMAssertionCreateWithName(cfType, kIOPMAssertionLevelOn, cfReason, &aid);
    CFRelease(cfType);
    CFRelease(cfReason);
    if (ret == kIOReturnSuccess) {
        *out_id = (uint32_t)aid;
    }
    return (int32_t)ret;
}

int32_t tuck_iopm_release(uint32_t assertion_id) {
    if (assertion_id == 0) {
        return 0;
    }
    return (int32_t)IOPMAssertionRelease((IOPMAssertionID)assertion_id);
}

void tuck_iops_read_power(int32_t *has_battery, int32_t *percent, int32_t *on_ac) {
    if (!has_battery || !percent || !on_ac) {
        return;
    }
    *has_battery = 0;
    *percent = 100;
    *on_ac = 1;

    CFTypeRef blob = IOPSCopyPowerSourcesInfo();
    if (!blob) {
        return;
    }
    CFArrayRef sources = IOPSCopyPowerSourcesList(blob);
    if (!sources) {
        CFRelease(blob);
        return;
    }
    CFIndex count = CFArrayGetCount(sources);
    for (CFIndex i = 0; i < count; i++) {
        CFTypeRef ps = CFArrayGetValueAtIndex(sources, i);
        CFDictionaryRef desc = IOPSGetPowerSourceDescription(blob, ps);
        if (!desc) {
            continue;
        }
        CFStringRef state = CFDictionaryGetValue(desc, CFSTR(kIOPSPowerSourceStateKey));
        if (state && CFEqual(state, CFSTR(kIOPSBatteryPowerValue))) {
            *on_ac = 0;
        } else if (state && CFEqual(state, CFSTR(kIOPSACPowerValue))) {
            *on_ac = 1;
        }
        CFNumberRef curCap = CFDictionaryGetValue(desc, CFSTR(kIOPSCurrentCapacityKey));
        CFNumberRef maxCap = CFDictionaryGetValue(desc, CFSTR(kIOPSMaxCapacityKey));
        if (curCap && maxCap) {
            int cur = 0, maxVal = 0;
            CFNumberGetValue(curCap, kCFNumberIntType, &cur);
            CFNumberGetValue(maxCap, kCFNumberIntType, &maxVal);
            if (maxVal > 0) {
                *has_battery = 1;
                int pct = (cur * 100) / maxVal;
                if (pct < 0) pct = 0;
                if (pct > 100) pct = 100;
                *percent = pct;
            }
        }
    }
    CFRelease(sources);
    CFRelease(blob);
}

// =========================================================================
// 2. MenuBar Organizer (Dual NSStatusItem + Live Real Pixel & AX Capture + Cmd-Drag)
// =========================================================================

typedef CGImageRef (*tuck_CGWindowListCreateImageFn)(CGRect, CGWindowListOption, CGWindowID, CGWindowImageOption);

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

static atomic_uint_fast64_t gTuckMenuBarTriggerSeq = 0;
static atomic_bool gTuckMenuBarEnabled = false;
static atomic_bool gTuckMenuBarCollapsed = false;
static atomic_uint gTuckSepWindowNumber = 0;
static atomic_uint gTuckSpacerWindowNumber = 0;

static NSLock *gTuckIconCacheLock = nil;
static NSMutableDictionary<NSString *, NSString *> *gTuckIconPixelCache = nil;
static NSMutableArray<NSString *> *gTuckIconCacheOrder = nil;
static const NSUInteger kTuckMaxIconCacheEntries = 64;

static NSLock *gTuckScreenMetricsLock = nil;
static CGDirectDisplayID gTuckNotchDispID = kCGNullDirectDisplay;
static int gTuckPrimaryScreenW = 0;
static int gTuckPrimaryNotchLeftX = 0;
static int gTuckPrimaryNotchRightX = 0;

static void tuckEnsureMenuBarLocks(void) {
    static dispatch_once_t onceToken;
    dispatch_once(&onceToken, ^{
        gTuckIconCacheLock = [[NSLock alloc] init];
        gTuckIconPixelCache = [NSMutableDictionary dictionary];
        gTuckIconCacheOrder = [NSMutableArray array];
        gTuckScreenMetricsLock = [[NSLock alloc] init];
    });
}

static void tuckRefreshPrimaryScreenMetricsOnMain(void) {
    tuckEnsureMenuBarLocks();
    NSScreen *primary = [[NSScreen screens] firstObject];
    if (!primary) return;
    int sw = (int)llround(primary.frame.size.width);
    int nl = 0, nr = 0;
    CGDirectDisplayID notchDisp = kCGNullDirectDisplay;
    if (@available(macOS 12.0, *)) {
        for (NSScreen *sc in [NSScreen screens]) {
            if (sc.safeAreaInsets.top > 0) {
                NSRect auxL = sc.auxiliaryTopLeftArea;
                NSRect auxR = sc.auxiliaryTopRightArea;
                if (auxL.size.width > 0 && auxR.size.width > 0) {
                    NSNumber *num = sc.deviceDescription[@"NSScreenNumber"];
                    notchDisp = num ? (CGDirectDisplayID)[num unsignedIntValue] : CGMainDisplayID();
                    CGRect cgB = CGDisplayBounds(notchDisp);
                    nl = (int)llround(cgB.origin.x + (NSMaxX(auxL) - sc.frame.origin.x));
                    nr = (int)llround(cgB.origin.x + (NSMinX(auxR) - sc.frame.origin.x));
                    break;
                }
            }
        }
    }
    [gTuckScreenMetricsLock lock];
    gTuckNotchDispID = notchDisp;
    gTuckPrimaryScreenW = sw;
    gTuckPrimaryNotchLeftX = nl;
    gTuckPrimaryNotchRightX = nr;
    [gTuckScreenMetricsLock unlock];
}

@interface TuckMenuBarButtonTarget : NSObject
- (void)onSeparatorClick:(id)sender;
@end

@implementation TuckMenuBarButtonTarget
- (void)onSeparatorClick:(id)sender {
    (void)sender;
    atomic_fetch_add(&gTuckMenuBarTriggerSeq, 1);
}
@end

static NSStatusItem *gTuckSeparatorItem = nil;
static NSStatusItem *gTuckSpacerItem = nil;
static TuckMenuBarButtonTarget *gTuckSeparatorTarget = nil;
static id gTuckHoverMonitor = nil;
static id gTuckLocalHoverMonitor = nil;
static id gTuckScrollMonitor = nil;
static id gTuckLocalScrollMonitor = nil;
static NSDate *gTuckLastTriggerAt = nil;
static BOOL gTuckHoverArmed = YES;

static NSString *tuckSeparatorTitle(const char *style, int32_t collapsed) {
    if (style && strcmp(style, "dots") == 0) {
        return collapsed ? @"•••" : @"•";
    }
    if (style && strcmp(style, "whale") == 0) {
        return collapsed ? @"⋖" : @"⋗";
    }
    return collapsed ? @"‹" : @"›";
}

static void tuckClearMonitors(void) {
    if (gTuckHoverMonitor != nil) {
        [NSEvent removeMonitor:gTuckHoverMonitor];
        gTuckHoverMonitor = nil;
    }
    if (gTuckLocalHoverMonitor != nil) {
        [NSEvent removeMonitor:gTuckLocalHoverMonitor];
        gTuckLocalHoverMonitor = nil;
    }
    if (gTuckScrollMonitor != nil) {
        [NSEvent removeMonitor:gTuckScrollMonitor];
        gTuckScrollMonitor = nil;
    }
    if (gTuckLocalScrollMonitor != nil) {
        [NSEvent removeMonitor:gTuckLocalScrollMonitor];
        gTuckLocalScrollMonitor = nil;
    }
    gTuckHoverArmed = YES;
}

static void tuckHandleHoverMoveEvent(void) {
    if (!gTuckSeparatorItem || !gTuckSeparatorItem.button || !gTuckSeparatorItem.button.window) {
        return;
    }
    NSRect winFrame = gTuckSeparatorItem.button.window.frame;
    NSPoint loc = [NSEvent mouseLocation];
    NSScreen *sc = gTuckSeparatorItem.button.window.screen ?: [[NSScreen screens] firstObject];
    CGFloat barBottom = sc ? (NSMaxY(sc.frame) - 44.0) : (NSMinY(winFrame) - 10.0);

    // Re-arm hover once pointer leaves the top menu bar band so hovering never flickers.
    if (loc.y < barBottom) {
        gTuckHoverArmed = YES;
        return;
    }

    // Hover trigger only expands when currently collapsed; auto-collapse or click collapses back.
    if (!atomic_load(&gTuckMenuBarCollapsed) || !gTuckHoverArmed) {
        return;
    }
    if (NSPointInRect(loc, NSInsetRect(winFrame, -4, -2))) {
        NSDate *now = [NSDate date];
        if (!gTuckLastTriggerAt || [now timeIntervalSinceDate:gTuckLastTriggerAt] > 0.65) {
            gTuckLastTriggerAt = now;
            gTuckHoverArmed = NO;
            atomic_fetch_add(&gTuckMenuBarTriggerSeq, 1);
        }
    }
}

static void tuckHandleScrollEvent(NSEvent *ev) {
    if (!ev || !gTuckSeparatorItem || !gTuckSeparatorItem.button || !gTuckSeparatorItem.button.window) {
        return;
    }
    NSRect winFrame = gTuckSeparatorItem.button.window.frame;
    NSPoint loc = [NSEvent mouseLocation];
    if (NSPointInRect(loc, NSInsetRect(winFrame, -16, -4)) && fabs(ev.scrollingDeltaY) > 1.0) {
        NSDate *now = [NSDate date];
        if (!gTuckLastTriggerAt || [now timeIntervalSinceDate:gTuckLastTriggerAt] > 0.55) {
            gTuckLastTriggerAt = now;
            atomic_fetch_add(&gTuckMenuBarTriggerSeq, 1);
        }
    }
}

static void tuckInstallTriggerMonitors(NSString *trigger) {
    tuckClearMonitors();
    if ([trigger isEqualToString:@"hover"]) {
        gTuckHoverMonitor = [NSEvent addGlobalMonitorForEventsMatchingMask:NSEventMaskMouseMoved handler:^(NSEvent *ev) {
            (void)ev;
            tuckHandleHoverMoveEvent();
        }];
        gTuckLocalHoverMonitor = [NSEvent addLocalMonitorForEventsMatchingMask:NSEventMaskMouseMoved handler:^NSEvent *(NSEvent *ev) {
            tuckHandleHoverMoveEvent();
            return ev;
        }];
    } else if ([trigger isEqualToString:@"scroll"]) {
        gTuckScrollMonitor = [NSEvent addGlobalMonitorForEventsMatchingMask:NSEventMaskScrollWheel handler:^(NSEvent *ev) {
            tuckHandleScrollEvent(ev);
        }];
        gTuckLocalScrollMonitor = [NSEvent addLocalMonitorForEventsMatchingMask:NSEventMaskScrollWheel handler:^NSEvent *(NSEvent *ev) {
            tuckHandleScrollEvent(ev);
            return ev;
        }];
    }
}

static void tuckSanitizeSavedStatusItemPositions(void) {
    NSUserDefaults *ud = [NSUserDefaults standardUserDefaults];
    NSString *sepKey = @"NSStatusItem Preferred Position dev.pocketlake.tuck.menubar.separator";
    NSString *spacerKey = @"NSStatusItem Preferred Position dev.pocketlake.tuck.menubar.spacer";
    NSNumber *sepPos = [ud objectForKey:sepKey];
    NSNumber *spacerPos = [ud objectForKey:spacerKey];

    // In NSStatusItem Preferred Position, larger numbers are further LEFT from the right screen edge.
    // Valid layout requires: trayItemPos < sepPos <= spacerPos.
    BOOL resetSeparatorAndSpacer = NO;
    if (sepPos != nil && spacerPos != nil && [spacerPos doubleValue] < [sepPos doubleValue]) {
        resetSeparatorAndSpacer = YES;
    }

    NSDictionary<NSString *, id> *all = [ud dictionaryRepresentation];
    BOOL hasTrayRightOfSep = NO;
    NSMutableArray<NSString *> *badTrayKeys = [NSMutableArray array];
    double sepVal = sepPos ? [sepPos doubleValue] : 0.0;
    double spacerVal = spacerPos ? [spacerPos doubleValue] : sepVal;
    double guardPos = (sepPos != nil) ? sepVal : spacerVal;

    for (NSString *k in all) {
        if ([k hasPrefix:@"NSStatusItem Preferred Position Item-"]) {
            id val = all[k];
            if ([val respondsToSelector:@selector(doubleValue)]) {
                double v = [val doubleValue];
                if (guardPos > 0.0 && v >= guardPos - 1.0) {
                    [badTrayKeys addObject:k];
                } else if (sepPos != nil && v < sepVal - 1.0) {
                    hasTrayRightOfSep = YES;
                }
            }
        }
    }

    // If any Tuck tray icon was saved to the left of separator, or separator exists without a saved tray
    // position to its right, clear all three keys so macOS lays out [tray] <- [separator] <- [spacer]
    // cleanly in creation order and never hides Tuck's own tray whale icon.
    if (badTrayKeys.count > 0 || (sepPos != nil && !hasTrayRightOfSep)) {
        resetSeparatorAndSpacer = YES;
    }
    for (NSString *k in badTrayKeys) {
        [ud removeObjectForKey:k];
    }
    if (resetSeparatorAndSpacer) {
        [ud removeObjectForKey:sepKey];
        [ud removeObjectForKey:spacerKey];
    }
}

static void tuckUpdateStatusItemWindowNumbers(void) {
    uint32_t sepNum = 0;
    uint32_t spacerNum = 0;
    if (gTuckSeparatorItem && gTuckSeparatorItem.button && gTuckSeparatorItem.button.window) {
        NSInteger wn = gTuckSeparatorItem.button.window.windowNumber;
        if (wn > 0) sepNum = (uint32_t)wn;
    }
    if (gTuckSpacerItem && gTuckSpacerItem.button && gTuckSpacerItem.button.window) {
        NSInteger wn = gTuckSpacerItem.button.window.windowNumber;
        if (wn > 0) spacerNum = (uint32_t)wn;
    }
    atomic_store(&gTuckSepWindowNumber, sepNum);
    atomic_store(&gTuckSpacerWindowNumber, spacerNum);
}

static void tuckCreateStatusItems(NSStatusBar *bar) {
    if (gTuckSeparatorTarget == nil) {
        gTuckSeparatorTarget = [[TuckMenuBarButtonTarget alloc] init];
    }
    if (gTuckSeparatorItem == nil) {
        gTuckSeparatorItem = [bar statusItemWithLength:NSVariableStatusItemLength];
        gTuckSeparatorItem.autosaveName = @"dev.pocketlake.tuck.menubar.separator";
        gTuckSeparatorItem.button.target = gTuckSeparatorTarget;
        gTuckSeparatorItem.button.action = @selector(onSeparatorClick:);
        gTuckSeparatorItem.button.toolTip = @"Tuck 顶栏收纳（点击展开/收起隐藏图标）";
    }
    if (gTuckSpacerItem == nil) {
        // Created AFTER separator so macOS places spacer immediately to the LEFT of separator.
        gTuckSpacerItem = [bar statusItemWithLength:0.0];
        gTuckSpacerItem.autosaveName = @"dev.pocketlake.tuck.menubar.spacer";
        gTuckSpacerItem.button.title = @"";
        gTuckSpacerItem.button.enabled = NO;
    }
}

uint64_t tuck_menubar_trigger_seq(void) {
    return (uint64_t)atomic_load(&gTuckMenuBarTriggerSeq);
}

void tuck_menubar_sanitize_positions(void) {
    if ([NSThread isMainThread]) {
        tuckSanitizeSavedStatusItemPositions();
    } else {
        dispatch_sync(dispatch_get_main_queue(), ^{
            tuckSanitizeSavedStatusItemPositions();
        });
    }
}

int32_t tuck_menubar_is_mouse_in_bar(void) {
    CGEventRef ev = CGEventCreate(NULL);
    if (!ev) {
        return 0;
    }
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

void tuck_menubar_set_controller(int32_t enabled, int32_t collapsed, const char *style, const char *trigger) {
    NSString *styleStr = style ? [NSString stringWithUTF8String:style] : @"chevron";
    NSString *triggerStr = trigger ? [NSString stringWithUTF8String:trigger] : @"click";

    dispatch_block_t work = ^{
        if (NSApp == nil) {
            return;
        }
        tuckRefreshPrimaryScreenMetricsOnMain();
        NSStatusBar *bar = [NSStatusBar systemStatusBar];
        if (!enabled) {
            atomic_store(&gTuckMenuBarEnabled, false);
            atomic_store(&gTuckMenuBarCollapsed, false);
            tuckClearMonitors();
            if (gTuckSpacerItem != nil) {
                [bar removeStatusItem:gTuckSpacerItem];
                gTuckSpacerItem = nil;
            }
            if (gTuckSeparatorItem != nil) {
                [bar removeStatusItem:gTuckSeparatorItem];
                gTuckSeparatorItem = nil;
            }
            atomic_store(&gTuckSepWindowNumber, 0);
            atomic_store(&gTuckSpacerWindowNumber, 0);
            return;
        }

        BOOL newlyCreated = (gTuckSeparatorItem == nil || gTuckSpacerItem == nil);
        if (newlyCreated) {
            tuckSanitizeSavedStatusItemPositions();
        }
        tuckCreateStatusItems(bar);

        gTuckSeparatorItem.button.title = tuckSeparatorTitle(styleStr.UTF8String, collapsed);
        gTuckSeparatorItem.button.font = [NSFont systemFontOfSize:13 weight:NSFontWeightSemibold];
        gTuckSpacerItem.length = collapsed ? 10000.0 : 0.0;

        // Verify physical left-to-right order: spacer MUST sit to the LEFT of separator.
        NSWindow *sepWin = gTuckSeparatorItem.button.window;
        NSWindow *spacerWin = gTuckSpacerItem.button.window;
        if (sepWin != nil && spacerWin != nil) {
            CGFloat sepMinX = NSMinX(sepWin.frame);
            CGFloat spacerMinX = NSMinX(spacerWin.frame);
            if (spacerMinX > sepMinX + 2.0) {
                NSUserDefaults *ud = [NSUserDefaults standardUserDefaults];
                [ud removeObjectForKey:@"NSStatusItem Preferred Position dev.pocketlake.tuck.menubar.separator"];
                [ud removeObjectForKey:@"NSStatusItem Preferred Position dev.pocketlake.tuck.menubar.spacer"];
                [bar removeStatusItem:gTuckSpacerItem];
                gTuckSpacerItem = nil;
                [bar removeStatusItem:gTuckSeparatorItem];
                gTuckSeparatorItem = nil;
                tuckCreateStatusItems(bar);
                gTuckSeparatorItem.button.title = tuckSeparatorTitle(styleStr.UTF8String, collapsed);
                gTuckSeparatorItem.button.font = [NSFont systemFontOfSize:13 weight:NSFontWeightSemibold];
                gTuckSpacerItem.length = collapsed ? 10000.0 : 0.0;
            }
        }

        tuckUpdateStatusItemWindowNumbers();
        atomic_store(&gTuckMenuBarEnabled, true);
        atomic_store(&gTuckMenuBarCollapsed, collapsed != 0);
        if (collapsed) {
            gTuckHoverArmed = YES;
        }
        tuckInstallTriggerMonitors(triggerStr);
    };

    if ([NSThread isMainThread]) {
        work();
    } else {
        dispatch_async(dispatch_get_main_queue(), work);
    }
}

static NSString *tuckIconCacheDir(void) {
    static NSString *dir = nil;
    static dispatch_once_t onceToken;
    dispatch_once(&onceToken, ^{
        NSArray<NSString *> *caches = NSSearchPathForDirectoriesInDomains(NSCachesDirectory, NSUserDomainMask, YES);
        NSString *base = caches.firstObject ?: NSTemporaryDirectory();
        dir = [base stringByAppendingPathComponent:@"dev.pocketlake.tuck/menubar-icons"];
        [[NSFileManager defaultManager] createDirectoryAtPath:dir withIntermediateDirectories:YES attributes:nil error:nil];
    });
    return dir;
}

static NSString *tuckIconCacheFileForKey(NSString *cacheKey) {
    if (cacheKey.length == 0) return nil;
    NSCharacterSet *allowed = [NSCharacterSet characterSetWithCharactersInString:@"abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789._-"];
    NSMutableString *safe = [NSMutableString stringWithCapacity:cacheKey.length];
    for (NSUInteger i = 0; i < cacheKey.length; i++) {
        unichar c = [cacheKey characterAtIndex:i];
        if ([allowed characterIsMember:c]) {
            [safe appendFormat:@"%C", c];
        } else {
            [safe appendString:@"_"];
        }
    }
    if (safe.length > 96) {
        [safe deleteCharactersInRange:NSMakeRange(96, safe.length - 96)];
    }
    return [tuckIconCacheDir() stringByAppendingPathComponent:[safe stringByAppendingString:@".png"]];
}

static NSString *tuckLoadCachedIconPNG(NSString *cacheKey) {
    if (cacheKey.length == 0) return @"";
    tuckEnsureMenuBarLocks();
    [gTuckIconCacheLock lock];
    NSString *mem = gTuckIconPixelCache[cacheKey];
    [gTuckIconCacheLock unlock];
    if (mem.length > 0) return mem;

    NSString *path = tuckIconCacheFileForKey(cacheKey);
    if (!path) return @"";
    NSData *data = [NSData dataWithContentsOfFile:path];
    if (!data || data.length == 0) return @"";
    NSString *b64 = [data base64EncodedStringWithOptions:0] ?: @"";
    if (b64.length > 0) {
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
        gTuckIconPixelCache[cacheKey] = b64;
        [gTuckIconCacheLock unlock];
    }
    return b64;
}

static void tuckSaveCachedIconPNG(NSString *cacheKey, NSData *pngData, NSString *b64) {
    if (cacheKey.length == 0 || b64.length == 0) return;
    tuckEnsureMenuBarLocks();
    BOOL changed = YES;
    [gTuckIconCacheLock lock];
    NSString *prev = gTuckIconPixelCache[cacheKey];
    if (prev != nil && [prev isEqualToString:b64]) {
        changed = NO;
    } else {
        if (prev == nil) {
            if (gTuckIconCacheOrder.count >= kTuckMaxIconCacheEntries) {
                NSString *oldest = gTuckIconCacheOrder.firstObject;
                if (oldest) {
                    [gTuckIconPixelCache removeObjectForKey:oldest];
                    [gTuckIconCacheOrder removeObjectAtIndex:0];
                }
            }
            [gTuckIconCacheOrder addObject:cacheKey];
        }
        gTuckIconPixelCache[cacheKey] = b64;
    }
    [gTuckIconCacheLock unlock];

    if (changed) {
        NSString *path = tuckIconCacheFileForKey(cacheKey);
        if (path && pngData && pngData.length > 0) {
            [pngData writeToFile:path atomically:YES];
        }
    }
}

// Single-pass alpha visibility check + PNG encoding (avoids allocating two NSBitmapImageReps per icon).
static NSData *tuckEncodeVisibleCGImagePNG(CGImageRef cg) {
    if (!cg) return nil;
    size_t w = CGImageGetWidth(cg);
    size_t h = CGImageGetHeight(cg);
    if (w < 4 || h < 4) return nil;
    NSBitmapImageRep *rep = [[NSBitmapImageRep alloc] initWithCGImage:cg];
    if (!rep) return nil;
    if (rep.bitmapData && rep.samplesPerPixel >= 4) {
        const uint8_t *px = rep.bitmapData;
        NSInteger bpr = rep.bytesPerRow;
        NSInteger spp = rep.samplesPerPixel;
        size_t nonZero = 0;
        for (size_t y = 0; y < h && nonZero < 10; y++) {
            const uint8_t *row = px + y * (size_t)bpr;
            for (size_t x = 0; x < w; x++) {
                if (row[x * (size_t)spp + 3] > 12) {
                    nonZero++;
                    if (nonZero >= 10) break;
                }
            }
        }
        if (nonZero < 10) {
            return nil;
        }
    }
    return [rep representationUsingType:NSBitmapImageFileTypePNG properties:@{}];
}

static NSString *tuckEncodePNGToBase64(NSBitmapImageRep *rep) {
    if (!rep) {
        return @"";
    }
    NSData *png = [rep representationUsingType:NSBitmapImageFileTypePNG properties:@{}];
    if (!png || png.length == 0) {
        return @"";
    }
    return [png base64EncodedStringWithOptions:0] ?: @"";
}

// Render an authentic white macOS SF Symbol onto a 2x Retina transparent PNG matching menu bar look.
// Thread-safe: draws directly into a bitmap context without using deprecated/main-thread lockFocus.
static NSString *tuckRenderSFSymbolPNG(NSString *symbolName, CGFloat widthPt, CGFloat heightPt, NSString *badgeText) {
    if (@available(macOS 11.0, *)) {
        NSImage *sym = [NSImage imageWithSystemSymbolName:symbolName accessibilityDescription:nil];
        if (!sym) {
            return @"";
        }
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
        if (!rep) {
            return @"";
        }
        rep.size = NSMakeSize(widthPt, heightPt);
        [NSGraphicsContext saveGraphicsState];
        [NSGraphicsContext setCurrentContext:[NSGraphicsContext graphicsContextWithBitmapImageRep:rep]];
        [[NSColor clearColor] setFill];
        NSRectFill(NSMakeRect(0, 0, widthPt, heightPt));

        NSSize iconSz = sym.size;
        CGFloat scale = fmin(20.5 / fmax(1.0, iconSz.width), 19.5 / fmax(1.0, iconSz.height));
        CGFloat dw = iconSz.width * scale;
        CGFloat dh = iconSz.height * scale;
        CGFloat dx = (widthPt - dw) * 0.5;
        if (badgeText.length > 0) {
            dx = 6.0;
        }
        CGFloat dy = (heightPt - dh) * 0.5;

        [sym drawInRect:NSMakeRect(dx, dy, dw, dh) fromRect:NSZeroRect operation:NSCompositingOperationSourceOver fraction:0.96];

        // Ensure crisp premultiplied white tint across all macOS versions without calling lockFocus.
        if (rep.bitmapData && rep.samplesPerPixel >= 4) {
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
        [NSGraphicsContext restoreGraphicsState];
        return tuckEncodePNGToBase64(rep);
    }
    return @"";
}

// Convert a running app's bundle icon into a clean transparent-background white macOS menu bar template glyph
// by stripping the opaque Big Sur squircle tile background and keeping only the crisp foreground silhouette.
static NSImage *tuckExtractMenuBarTemplateImage(NSImage *appIcon) {
    if (!appIcon) return nil;
    const int N = 64;
    CGColorSpaceRef cs = CGColorSpaceCreateWithName(kCGColorSpaceSRGB);
    uint8_t *src = (uint8_t *)calloc((size_t)N * (size_t)N * 4, 1);
    if (!src) {
        CGColorSpaceRelease(cs);
        return nil;
    }
    CGContextRef ctx = CGBitmapContextCreate(src, N, N, 8, N * 4, cs, kCGImageAlphaPremultipliedLast | kCGBitmapByteOrder32Big);
    if (!ctx) {
        free(src);
        CGColorSpaceRelease(cs);
        return nil;
    }
    NSGraphicsContext *saved = [NSGraphicsContext currentContext];
    NSGraphicsContext *ngc = [NSGraphicsContext graphicsContextWithCGContext:ctx flipped:YES];
    [NSGraphicsContext setCurrentContext:ngc];
    [appIcon drawInRect:NSMakeRect(0, 0, N, N) fromRect:NSZeroRect operation:NSCompositingOperationSourceOver fraction:1.0];
    [NSGraphicsContext setCurrentContext:saved];
    CGContextRelease(ctx);

    // Find tight opaque bounding box of the app icon inside the 64x64 canvas.
    int minX = N, maxX = -1, minY = N, maxY = -1;
    for (int y = 0; y < N; y++) {
        for (int x = 0; x < N; x++) {
            uint8_t a = src[(y * N + x) * 4 + 3];
            if (a > 60) {
                if (x < minX) minX = x;
                if (x > maxX) maxX = x;
                if (y < minY) minY = y;
                if (y > maxY) maxY = y;
            }
        }
    }
    if (maxX - minX < 8 || maxY - minY < 8) {
        free(src);
        CGColorSpaceRelease(cs);
        return nil;
    }
    int bw = maxX - minX + 1;
    int bh = maxY - minY + 1;

    // Sample the inner perimeter ring (15% inset from icon bbox) to detect whether this is a boxed squircle tile.
    int insetX = MAX(3, (int)round(bw * 0.16));
    int insetY = MAX(3, (int)round(bh * 0.16));
    int ringTotal = 0, ringOpaque = 0;
    double sumR = 0, sumG = 0, sumB = 0;

    int xL = minX + insetX;
    int xR = maxX - insetX;
    int yT = minY + insetY;
    int yB = maxY - insetY;

    // Sample 4 inner-ring segments (avoiding rounded outer corners and avoiding center glyph)
    for (int x = xL; x <= xR; x++) {
        int ys[2] = { yT, yB };
        for (int k = 0; k < 2; k++) {
            int idx = (ys[k] * N + x) * 4;
            uint8_t a = src[idx + 3];
            ringTotal++;
            if (a > 180) {
                ringOpaque++;
                double af = (double)a / 255.0;
                sumR += src[idx] / af;
                sumG += src[idx + 1] / af;
                sumB += src[idx + 2] / af;
            }
        }
    }
    for (int y = yT + 1; y < yB; y++) {
        int xs[2] = { xL, xR };
        for (int k = 0; k < 2; k++) {
            int idx = (y * N + xs[k]) * 4;
            uint8_t a = src[idx + 3];
            ringTotal++;
            if (a > 180) {
                ringOpaque++;
                double af = (double)a / 255.0;
                sumR += src[idx] / af;
                sumG += src[idx + 1] / af;
                sumB += src[idx + 2] / af;
            }
        }
    }

    uint8_t *dst = (uint8_t *)calloc((size_t)N * (size_t)N * 4, 1);
    if (!dst) {
        free(src);
        CGColorSpaceRelease(cs);
        return nil;
    }

    BOOL alreadyTransparentSilhouette = (ringTotal > 0 && ((double)ringOpaque / (double)ringTotal) < 0.65);

    if (alreadyTransparentSilhouette) {
        // Icon is already a non-square shape (no tile background) — tint cleanly to crisp white template.
        for (int i = 0; i < N * N; i++) {
            uint8_t a = src[i * 4 + 3];
            uint8_t outA = (uint8_t)round((double)a * 0.96);
            dst[i * 4 + 0] = outA;
            dst[i * 4 + 1] = outA;
            dst[i * 4 + 2] = outA;
            dst[i * 4 + 3] = outA;
        }
    } else {
        double bgR = ringOpaque > 0 ? sumR / ringOpaque : 128.0;
        double bgG = ringOpaque > 0 ? sumG / ringOpaque : 128.0;
        double bgB = ringOpaque > 0 ? sumB / ringOpaque : 128.0;

        // Per-row edge background color to cleanly remove vertical gradients on macOS squircle tiles.
        double rowR[64], rowG[64], rowB[64];
        BOOL rowValid[64];
        for (int y = 0; y < N; y++) {
            double rr = 0, rg = 0, rb = 0;
            int cnt = 0;
            int samples[4] = { minX + 4, minX + insetX, maxX - insetX, maxX - 4 };
            for (int s = 0; s < 4; s++) {
                int sx = samples[s];
                if (sx < minX || sx > maxX) continue;
                int idx = (y * N + sx) * 4;
                uint8_t a = src[idx + 3];
                if (a > 200) {
                    double af = (double)a / 255.0;
                    double pr = src[idx] / af;
                    double pg = src[idx + 1] / af;
                    double pb = src[idx + 2] / af;
                    double d = sqrt(0.30 * (pr - bgR) * (pr - bgR) + 0.59 * (pg - bgG) * (pg - bgG) + 0.11 * (pb - bgB) * (pb - bgB));
                    if (d < 55.0) {
                        rr += pr; rg += pg; rb += pb; cnt++;
                    }
                }
            }
            if (cnt > 0) {
                rowR[y] = rr / cnt; rowG[y] = rg / cnt; rowB[y] = rb / cnt;
                rowValid[y] = YES;
            } else {
                rowR[y] = bgR; rowG[y] = bgG; rowB[y] = bgB;
                rowValid[y] = NO;
            }
        }

        // Keep strictly inside the tile interior (trim outer 4px squircle rim & drop shadow).
        int padEdge = MAX(4, (int)round(bw * 0.10));
        int fgCount = 0;
        for (int y = minY + padEdge; y <= maxY - padEdge; y++) {
            for (int x = minX + padEdge; x <= maxX - padEdge; x++) {
                int idx = (y * N + x) * 4;
                uint8_t a = src[idx + 3];
                if (a < 30) continue;
                double af = (double)a / 255.0;
                double r = fmin(255.0, src[idx] / af);
                double g = fmin(255.0, src[idx + 1] / af);
                double b = fmin(255.0, src[idx + 2] / af);

                double dGlobal = sqrt(0.30 * (r - bgR) * (r - bgR) + 0.59 * (g - bgG) * (g - bgG) + 0.11 * (b - bgB) * (b - bgB));
                double dRow = rowValid[y]
                    ? sqrt(0.30 * (r - rowR[y]) * (r - rowR[y]) + 0.59 * (g - rowG[y]) * (g - rowG[y]) + 0.11 * (b - rowB[y]) * (b - rowB[y]))
                    : dGlobal;
                double dist = fmin(dGlobal, dRow);

                // Smooth ramp: background (< 24) -> transparent; foreground (> 54) -> solid crisp white
                double mask = (dist - 24.0) / 30.0;
                if (mask <= 0.0) continue;
                if (mask > 1.0) mask = 1.0;

                // Softly attenuate outer corners of the crop region so no square rim survives
                double edgeMarginX = fmin((double)(x - (minX + padEdge)), (double)((maxX - padEdge) - x));
                double edgeMarginY = fmin((double)(y - (minY + padEdge)), (double)((maxY - padEdge) - y));
                double edgeFade = fmin(1.0, fmin(edgeMarginX, edgeMarginY) / 2.5);
                mask *= edgeFade;

                uint8_t outA = (uint8_t)round(mask * af * 246.0);
                if (outA > 20) fgCount++;
                dst[idx + 0] = outA;
                dst[idx + 1] = outA;
                dst[idx + 2] = outA;
                dst[idx + 3] = outA;
            }
        }

        // Guard: if the extracted silhouette is empty (e.g. totally flat icon), draw a clean soft white circle glyph.
        if (fgCount < 16) {
            memset(dst, 0, (size_t)N * (size_t)N * 4);
            for (int y = 16; y < 48; y++) {
                for (int x = 16; x < 48; x++) {
                    double dx = x - 31.5, dy = y - 31.5;
                    double rad = sqrt(dx * dx + dy * dy);
                    if (rad <= 14.0 && rad >= 9.0) {
                        uint8_t outA = 235;
                        int idx = (y * N + x) * 4;
                        dst[idx] = outA; dst[idx + 1] = outA; dst[idx + 2] = outA; dst[idx + 3] = outA;
                    }
                }
            }
        }
    }

    // Crop tightly around the extracted foreground glyph so it scales full & centered in the menu bar capsule.
    int gMinX = N, gMaxX = -1, gMinY = N, gMaxY = -1;
    for (int y = 0; y < N; y++) {
        for (int x = 0; x < N; x++) {
            if (dst[(y * N + x) * 4 + 3] > 28) {
                if (x < gMinX) gMinX = x;
                if (x > gMaxX) gMaxX = x;
                if (y < gMinY) gMinY = y;
                if (y > gMaxY) gMaxY = y;
            }
        }
    }
    CGContextRef outCtx = CGBitmapContextCreate(dst, N, N, 8, N * 4, cs, kCGImageAlphaPremultipliedLast | kCGBitmapByteOrder32Big);
    CGImageRef fullCG = outCtx ? CGBitmapContextCreateImage(outCtx) : NULL;
    CGContextRelease(outCtx);
    free(src);
    free(dst);
    CGColorSpaceRelease(cs);
    if (!fullCG) return nil;

    CGImageRef croppedCG = NULL;
    if (gMaxX - gMinX >= 4 && gMaxY - gMinY >= 4) {
        int pad = 2;
        int cx = MAX(0, gMinX - pad);
        int cy = MAX(0, gMinY - pad);
        int cw = MIN(N - cx, (gMaxX - gMinX + 1) + pad * 2);
        int ch = MIN(N - cy, (gMaxY - gMinY + 1) + pad * 2);
        croppedCG = CGImageCreateWithImageInRect(fullCG, CGRectMake(cx, cy, cw, ch));
    }
    CGImageRef finalCG = croppedCG ?: fullCG;
    NSImage *result = [[NSImage alloc] initWithCGImage:finalCG size:NSMakeSize(CGImageGetWidth(finalCG), CGImageGetHeight(finalCG))];
    if (croppedCG) CGImageRelease(croppedCG);
    CGImageRelease(fullCG);
    return result;
}

// Render a running application's extracted transparent white menu-bar template glyph + optional live badge (e.g. WeChat "2").
static NSString *tuckRenderAppIconPNG(NSImage *appIcon, CGFloat widthPt, CGFloat heightPt, NSString *badgeText) {
    if (!appIcon) {
        return @"";
    }
    NSImage *glyph = tuckExtractMenuBarTemplateImage(appIcon) ?: appIcon;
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
    if (!rep) {
        return @"";
    }
    rep.size = NSMakeSize(widthPt, heightPt);
    [NSGraphicsContext saveGraphicsState];
    [NSGraphicsContext setCurrentContext:[NSGraphicsContext graphicsContextWithBitmapImageRep:rep]];
    [[NSColor clearColor] setFill];
    NSRectFill(NSMakeRect(0, 0, widthPt, heightPt));

    NSSize gSz = glyph.size;
    CGFloat maxSide = 20.5;
    CGFloat scale = fmin(maxSide / fmax(1.0, gSz.width), maxSide / fmax(1.0, gSz.height));
    CGFloat dw = gSz.width * scale;
    CGFloat dh = gSz.height * scale;

    NSDictionary *badgeAttrs = @{
        NSFontAttributeName: [NSFont systemFontOfSize:13 weight:NSFontWeightSemibold],
        NSForegroundColorAttributeName: [NSColor whiteColor],
    };
    CGFloat badgeW = badgeText.length > 0 ? [badgeText sizeWithAttributes:badgeAttrs].width : 0.0;
    CGFloat totalW = dw + (badgeText.length > 0 ? (4.0 + badgeW) : 0.0);
    CGFloat dx = (widthPt - totalW) * 0.5;
    CGFloat dy = (heightPt - dh) * 0.5;

    [glyph drawInRect:NSMakeRect(dx, dy, dw, dh)
             fromRect:NSZeroRect
            operation:NSCompositingOperationSourceOver
             fraction:0.98];

    if (badgeText.length > 0) {
        NSSize bSz = [badgeText sizeWithAttributes:badgeAttrs];
        [badgeText drawAtPoint:NSMakePoint(dx + dw + 4.0, (heightPt - bSz.height) * 0.5) withAttributes:badgeAttrs];
    }
    [NSGraphicsContext restoreGraphicsState];
    return tuckEncodePNGToBase64(rep);
}

// Gather read-only AXExtrasMenuBar metadata across running apps to identify off-screen/third-party menu bar icons.
static NSArray<NSDictionary *> *tuckProbeAXExtrasItems(void) {
    if (!AXIsProcessTrusted()) {
        return @[];
    }
    NSMutableArray<NSDictionary *> *out = [NSMutableArray array];
    NSArray<NSRunningApplication *> *apps = [[NSWorkspace sharedWorkspace] runningApplications];
    for (NSRunningApplication *app in apps) {
        if (app.activationPolicy == NSApplicationActivationPolicyProhibited) {
            continue;
        }
        AXUIElementRef appEl = AXUIElementCreateApplication(app.processIdentifier);
        if (!appEl) {
            continue;
        }
        CFTypeRef extras = NULL;
        if (AXUIElementCopyAttributeValue(appEl, CFSTR("AXExtrasMenuBar"), &extras) == kAXErrorSuccess && extras) {
            CFTypeRef children = NULL;
            if (AXUIElementCopyAttributeValue((AXUIElementRef)extras, kAXChildrenAttribute, &children) == kAXErrorSuccess && children) {
                NSArray *arr = (__bridge NSArray *)children;
                for (id child in arr) {
                    CFTypeRef posVal = NULL, sizeVal = NULL, titleVal = NULL, descVal = NULL;
                    AXUIElementCopyAttributeValue((__bridge AXUIElementRef)child, kAXPositionAttribute, &posVal);
                    AXUIElementCopyAttributeValue((__bridge AXUIElementRef)child, kAXSizeAttribute, &sizeVal);
                    AXUIElementCopyAttributeValue((__bridge AXUIElementRef)child, kAXTitleAttribute, &titleVal);
                    AXUIElementCopyAttributeValue((__bridge AXUIElementRef)child, kAXDescriptionAttribute, &descVal);
                    CGPoint pt = CGPointZero;
                    CGSize sz = CGSizeZero;
                    if (posVal) {
                        AXValueGetValue(posVal, kAXValueCGPointType, &pt);
                        CFRelease(posVal);
                    }
                    if (sizeVal) {
                        AXValueGetValue(sizeVal, kAXValueCGSizeType, &sz);
                        CFRelease(sizeVal);
                    }
                    NSString *t = titleVal ? (__bridge_transfer NSString *)titleVal : @"";
                    NSString *d = descVal ? (__bridge_transfer NSString *)descVal : @"";
                    if (sz.width < 4 || sz.width > 500) {
                        continue;
                    }
                    [out addObject:@{
                        @"app_name": app.localizedName ?: @"",
                        @"bundle_id": app.bundleIdentifier ?: @"",
                        @"pid": @(app.processIdentifier),
                        @"x": @((int)round(pt.x)),
                        @"y": @((int)round(pt.y)),
                        @"w": @((int)round(sz.width)),
                        @"title": t ?: @"",
                        @"desc": d ?: @"",
                    }];
                }
                CFRelease(children);
            }
            CFRelease(extras);
        }
        CFRelease(appEl);
    }
    return out;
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

char *tuck_menubar_list_items_json_ex(int32_t include_icons) {
    @autoreleasepool {
        tuckEnsureMenuBarLocks();
        if ([NSThread isMainThread]) {
            tuckRefreshPrimaryScreenMetricsOnMain();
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

        BOOL hasScreenCap = NO;
        if (@available(macOS 10.15, *)) {
            hasScreenCap = CGPreflightScreenCaptureAccess();
        } else {
            hasScreenCap = YES;
        }
        BOOL axTrusted = AXIsProcessTrusted();
        tuck_CGWindowListCreateImageFn captureFn = (include_icons && hasScreenCap) ? tuckGetCGWindowListCreateImage() : NULL;
        NSArray<NSDictionary *> *axItems = tuckProbeAXExtrasItems();

        CFArrayRef list = CGWindowListCopyWindowInfo(kCGWindowListOptionAll, kCGNullWindowID);
        if (!list) {
            return strdup("{\"screen_capture_access\":false,\"accessibility_trusted\":false,\"items\":[]}");
        }

        int32_t statusLayer = CGWindowLevelForKey(kCGStatusWindowLevelKey);
        pid_t myPID = getpid();
        uint32_t sepWinNum = atomic_load(&gTuckSepWindowNumber);
        uint32_t spacerWinNum = atomic_load(&gTuckSpacerWindowNumber);

        // Group all layer==statusLayer menu bar windows by display index so multi-display setups
        // never mix coordinates across displays and always align with the active display's AXExtrasMenuBar.
        NSMutableArray<NSMutableArray<NSDictionary *> *> *winsByDisp = [NSMutableArray arrayWithCapacity:dispCount];
        for (uint32_t i = 0; i < dispCount; i++) {
            [winsByDisp addObject:[NSMutableArray array]];
        }

        int activeSepDispIdx = -1;
        NSArray *arr = (__bridge NSArray *)list;
        for (NSDictionary *win in arr) {
            NSNumber *layerNum = win[(id)kCGWindowLayer];
            if (!layerNum || [layerNum intValue] != statusLayer) {
                continue;
            }
            NSDictionary *boundsDict = win[(id)kCGWindowBounds];
            CGRect rect = CGRectZero;
            if (!boundsDict || !CGRectMakeWithDictionaryRepresentation((__bridge CFDictionaryRef)boundsDict, &rect)) {
                continue;
            }
            if (rect.size.height < 18.0 || rect.size.height > 44.0) {
                continue;
            }

            // Match this status window to its exact display (supports negative origin.x / origin.y).
            int matchedDisp = -1;
            double bestScore = 1e18;
            for (uint32_t i = 0; i < dispCount; i++) {
                CGRect db = dispBounds[i];
                if (fabs(rect.origin.y - db.origin.y) > 2.5) {
                    continue;
                }
                BOOL insideX = (rect.origin.x >= db.origin.x - 2.0 && rect.origin.x < db.origin.x + db.size.width + 2.0);
                if (insideX) {
                    matchedDisp = (int)i;
                    break;
                }
                // Off-screen (collapsed left of display) windows have x < db.origin.x on the same rowY.
                double dist = fabs(rect.origin.x - db.origin.x);
                if (rect.origin.x < db.origin.x && dist < bestScore) {
                    bestScore = dist;
                    matchedDisp = (int)i;
                }
            }
            if (matchedDisp < 0) {
                continue;
            }

            CGWindowID wid = (CGWindowID)[win[(id)kCGWindowNumber] unsignedIntValue];
            pid_t ownerPID = (pid_t)[win[(id)kCGWindowOwnerPID] intValue];
            NSString *title = win[(id)kCGWindowName] ?: @"";
            NSString *ownerName = win[(id)kCGWindowOwnerName] ?: @"";
            BOOL winOnScreen = [win[(id)kCGWindowIsOnscreen] boolValue];

            if ((sepWinNum != 0 && wid == sepWinNum) || [title containsString:@".tuck.menubar.separator"]) {
                activeSepDispIdx = matchedDisp;
            }

            [winsByDisp[(NSUInteger)matchedDisp] addObject:@{
                @"wid": @(wid),
                @"pid": @(ownerPID),
                @"owner": ownerName,
                @"title": title,
                @"on_screen": @(winOnScreen),
                @"x": @((int)llround(rect.origin.x)),
                @"y": @((int)llround(rect.origin.y)),
                @"w": @((int)llround(rect.size.width)),
                @"h": @((int)llround(rect.size.height)),
            }];
        }
        CFRelease(list);

        // Select the active display row: prefer the display hosting Tuck's real separator window
        // (which macOS moves dynamically to the active display, matching AXExtrasMenuBar coordinates).
        int scanDispIdx = activeSepDispIdx;
        if (scanDispIdx < 0 && axItems.count > 0) {
            for (NSDictionary *ax in axItems) {
                int axW = [ax[@"w"] intValue];
                int axY = [ax[@"y"] intValue];
                if (axW < 12) continue;
                for (uint32_t i = 0; i < dispCount; i++) {
                    if (fabs((double)axY - dispBounds[i].origin.y) <= 12.0) {
                        scanDispIdx = (int)i;
                        break;
                    }
                }
                if (scanDispIdx >= 0) break;
            }
        }
        if (scanDispIdx < 0) {
            scanDispIdx = 0;
        }

        CGRect scanBounds = dispBounds[scanDispIdx];
        CGDirectDisplayID scanDispID = activeDisps[scanDispIdx];
        int screenOriginX = (int)llround(scanBounds.origin.x);
        int screenW = (int)llround(scanBounds.size.width);
        int notchLeftX = (notchDispID != kCGNullDirectDisplay && scanDispID == notchDispID) ? cachedNotchLeftX : 0;
        int notchRightX = (notchDispID != kCGNullDirectDisplay && scanDispID == notchDispID) ? cachedNotchRightX : 0;

        NSMutableArray<NSDictionary *> *rawWins = [NSMutableArray array];
        BOOL sepFound = NO;
        int sepX = 0, sepY = 0, sepW = 0, sepH = 0;
        BOOL sepOnScreen = NO;
        BOOL spacerFound = NO;
        int spacerX = 0, spacerW = 0;

        for (NSDictionary *w in winsByDisp[(NSUInteger)scanDispIdx]) {
            CGWindowID wid = [w[@"wid"] unsignedIntValue];
            pid_t ownerPID = (pid_t)[w[@"pid"] intValue];
            NSString *title = w[@"title"];
            BOOL winOnScreen = [w[@"on_screen"] boolValue];
            int x = [w[@"x"] intValue];
            int y = [w[@"y"] intValue];
            int width = [w[@"w"] intValue];
            int height = [w[@"h"] intValue];

            BOOL isSpacer = (spacerWinNum != 0 && wid == spacerWinNum) ||
                            [title containsString:@".tuck.menubar.spacer"] ||
                            [title containsString:@"menubar.spacer"];
            if (isSpacer) {
                spacerFound = YES;
                spacerX = x;
                spacerW = width;
                continue;
            }

            BOOL isSeparator = (sepWinNum != 0 && wid == sepWinNum) ||
                               [title containsString:@".tuck.menubar.separator"];
            if (isSeparator) {
                sepFound = YES;
                sepX = x;
                sepY = y;
                sepW = width;
                sepH = height;
                sepOnScreen = winOnScreen && x >= screenOriginX;
                continue;
            }

            // Skip huge off-screen spacer windows from other apps (e.g. Ice / Bartender / Hidden Bar).
            if (width < 12 || width > 460) {
                continue;
            }
            if ([title isEqualToString:@"Ice.ControlItem.Hidden"] ||
                [title isEqualToString:@"Ice.ControlItem.Visible"] ||
                [title containsString:@"dev.pocketlake.tuck"]) {
                continue;
            }
            if (ownerPID == myPID) {
                continue;
            }
            [rawWins addObject:w];
        }

        // Fallback: recover separator via AXExtrasMenuBar if CGWindowName was generic (e.g. "Item-0").
        if (!sepFound) {
            for (NSDictionary *ax in axItems) {
                pid_t axPID = (pid_t)[ax[@"pid"] intValue];
                NSString *axBundle = ax[@"bundle_id"] ?: @"";
                NSString *axTitle = ax[@"title"] ?: @"";
                int axW = [ax[@"w"] intValue];
                BOOL isSelf = (axPID == myPID) || [axBundle isEqualToString:@"dev.pocketlake.tuck"];
                if (!isSelf) continue;
                BOOL looksLikeSep = [axTitle isEqualToString:@"‹"] || [axTitle isEqualToString:@"›"] ||
                                    [axTitle isEqualToString:@"•••"] || [axTitle isEqualToString:@"•"] ||
                                    [axTitle isEqualToString:@"⋖"] || [axTitle isEqualToString:@"⋗"];
                if (looksLikeSep && axW >= 12 && axW <= 80) {
                    sepFound = YES;
                    sepX = [ax[@"x"] intValue];
                    sepY = (int)llround(scanBounds.origin.y);
                    sepW = axW;
                    sepH = 30;
                    sepOnScreen = (sepX >= screenOriginX && (notchRightX == 0 || sepX >= notchRightX));
                    break;
                }
            }
        }

        BOOL spacerOrderValid = YES;
        if (sepFound && spacerFound) {
            spacerOrderValid = (spacerX <= sepX + 2);
        }

        // Single-display secondary fallback: pick ONE unnotched other display where Tuck's separator
        // mirror is on-screen so multi-display setups never mix windows from two different displays.
        BOOL altDragAvailable = NO;
        int altDispIdx = -1;
        int altSepX = 0, altSepY = 0, altSepW = 0, altSepH = 0;
        BOOL altSpacerFound = NO;
        int altSpacerX = 0, altSpacerW = 0;
        int altScreenOriginX = 0, altScreenW = 0;
        NSMutableDictionary<NSString *, NSDictionary *> *altByBundle = [NSMutableDictionary dictionary];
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
                if (swOn &&
                    ([st isEqualToString:@"dev.pocketlake.tuck"] || [st containsString:@".tuck.menubar.separator"]) &&
                    swW >= 14 && swW <= 60 && (!sepFound || abs(swW - sepW) <= 4)) {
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
                if ([st containsString:@".tuck.menubar.spacer"] ||
                    ([st isEqualToString:@"dev.pocketlake.tuck"] &&
                     (swW > 460 || (swX < altSepX && swW <= 24 && abs((swX + swW) - altSepX) <= 60)))) {
                    altSpacerFound = YES;
                    altSpacerX = swX;
                    altSpacerW = swW;
                }
                if (st.length > 0 && [sw[@"on_screen"] boolValue] && swX >= altScreenOriginX && swW >= 12 && swW <= 460) {
                    altByBundle[st] = sw;
                }
            }
        }

        [rawWins sortUsingComparator:^NSComparisonResult(NSDictionary *a, NSDictionary *b) {
            return [a[@"x"] compare:b[@"x"]];
        }];

        NSMutableArray<NSDictionary *> *outItems = [NSMutableArray array];
        NSMutableSet<NSNumber *> *usedAX = [NSMutableSet set];

        for (NSDictionary *w in rawWins) {
            CGWindowID wid = [w[@"wid"] unsignedIntValue];
            int x = [w[@"x"] intValue];
            int y = [w[@"y"] intValue];
            int width = [w[@"w"] intValue];
            int height = [w[@"h"] intValue];
            int centerX = x + width / 2;
            BOOL onScreen = [w[@"on_screen"] boolValue] && x >= screenOriginX;
            NSString *owner = w[@"owner"];
            NSString *winTitle = w[@"title"];

            // Match closest AXExtrasMenuBar item by center X coordinate on the same display row.
            NSDictionary *matchedAX = nil;
            NSInteger bestIdx = -1;
            int bestDist = 18;
            for (NSUInteger i = 0; i < axItems.count; i++) {
                if ([usedAX containsObject:@(i)]) continue;
                NSDictionary *ax = axItems[i];
                int axY = [ax[@"y"] intValue];
                if (abs(axY - y) > 16) continue;
                int axCenterX = [ax[@"x"] intValue] + [ax[@"w"] intValue] / 2;
                int dist = abs(axCenterX - centerX);
                if (dist <= bestDist) {
                    bestDist = dist;
                    matchedAX = ax;
                    bestIdx = (NSInteger)i;
                }
            }
            if (bestIdx >= 0) {
                [usedAX addObject:@(bestIdx)];
            }

            NSString *axApp = matchedAX ? (matchedAX[@"app_name"] ?: @"") : @"";
            NSString *axBundle = matchedAX ? (matchedAX[@"bundle_id"] ?: @"") : @"";
            NSString *axTitle = matchedAX ? (matchedAX[@"title"] ?: @"") : @"";
            NSString *axDesc = matchedAX ? (matchedAX[@"desc"] ?: @"") : @"";
            pid_t axPID = matchedAX ? (pid_t)[matchedAX[@"pid"] intValue] : (pid_t)[w[@"pid"] intValue];

            // Strictly exclude ALL of Tuck's own status items (tray whale icon, separator, spacer).
            if (axPID == myPID || [axBundle isEqualToString:@"dev.pocketlake.tuck"] || [axApp isEqualToString:@"Tuck"]) {
                continue;
            }
            if (sepFound && abs(x - sepX) <= 2 && abs(width - sepW) <= 4) {
                continue;
            }

            NSString *displayName = tuckFriendlyDisplayName(owner, winTitle, axApp, axDesc);
            NSString *stableID = [NSString stringWithFormat:@"%u", wid];
            if (axBundle.length > 0 && winTitle.length > 0) {
                stableID = [NSString stringWithFormat:@"%@::%@::%u", axBundle, winTitle, wid];
            } else if (winTitle.length > 0) {
                stableID = [NSString stringWithFormat:@"%@::%u", winTitle, wid];
            }

            BOOL immovable = [winTitle isEqualToString:@"Clock"] || [winTitle isEqualToString:@"BentoBox-0"] || [winTitle isEqualToString:@"Siri"];

            // Ground-truth zone classification:
            // When Tuck's spacer is present and in valid order (left of separator), ONLY items strictly to the
            // left of spacer are actually pushed off-screen on collapse (true hidden zone).
            NSString *zone = @"visible";
            if (spacerFound && spacerOrderValid) {
                zone = (centerX < spacerX) ? @"hidden" : @"visible";
            } else if (sepFound) {
                zone = (centerX < sepX) ? @"hidden" : @"visible";
            } else {
                zone = onScreen ? @"visible" : @"hidden";
            }

            // Look up optional secondary-display on-screen drag mirror on the SINGLE selected alt display.
            BOOL altOnScreen = NO;
            int altX = 0, altY = 0;
            if (altDragAvailable && sepFound) {
                NSDictionary *altMatch = nil;
                if (axBundle.length > 0) {
                    altMatch = altByBundle[axBundle];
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

            NSString *pngB64 = @"";
            BOOL hasRealPixels = NO;
            if (include_icons) {
                NSString *cacheKey = (axBundle.length > 0)
                    ? [NSString stringWithFormat:@"%@::%@", axBundle, winTitle.length > 0 ? winTitle : @"item"]
                    : stableID;

                // 1. Live 2x Retina single-window transparent pixel slice via kCGWindowNumber (single bitmap pass).
                if (captureFn != NULL) {
                    CGImageRef cg = captureFn(CGRectNull, kCGWindowListOptionIncludingWindow, wid,
                                              kCGWindowImageBoundsIgnoreFraming | kCGWindowImageBestResolution);
                    if (cg != NULL) {
                        NSData *pngData = tuckEncodeVisibleCGImagePNG(cg);
                        CGImageRelease(cg);
                        if (pngData && pngData.length > 0) {
                            pngB64 = [pngData base64EncodedStringWithOptions:0] ?: @"";
                            if (pngB64.length > 0) {
                                hasRealPixels = YES;
                                tuckSaveCachedIconPNG(cacheKey, pngData, pngB64);
                            }
                        }
                    }
                }

                // 2. Cached real transparent pixel PNG from when the item was expanded/on-screen.
                if (pngB64.length == 0) {
                    NSString *cached = tuckLoadCachedIconPNG(cacheKey);
                    if (cached.length > 0) {
                        pngB64 = cached;
                        hasRealPixels = YES;
                    }
                }

                // 3. Transparent-background white template fallback when WindowServer reclaimed backing store.
                if (pngB64.length == 0) {
                    if ([winTitle isEqualToString:@"WiFi"] || [axDesc hasPrefix:@"Wi"]) {
                        pngB64 = tuckRenderSFSymbolPNG(@"wifi", width, height, @"");
                    } else if ([winTitle isEqualToString:@"Battery"]) {
                        pngB64 = tuckRenderSFSymbolPNG(@"battery.100", width, height, @"");
                    } else if ([winTitle isEqualToString:@"BentoBox-0"]) {
                        pngB64 = tuckRenderSFSymbolPNG(@"switch.2", width, height, @"");
                    } else if ([axApp isEqualToString:@"Spotlight"]) {
                        pngB64 = tuckRenderSFSymbolPNG(@"magnifyingglass", width, height, @"");
                    } else if (axPID > 0) {
                        NSRunningApplication *runApp = [NSRunningApplication runningApplicationWithProcessIdentifier:axPID];
                        if (runApp && runApp.icon) {
                            NSString *badge = [axTitle stringByTrimmingCharactersInSet:[NSCharacterSet whitespaceAndNewlineCharacterSet]];
                            pngB64 = tuckRenderAppIconPNG(runApp.icon, width, height, badge);
                        }
                    }
                }
            }

            [outItems addObject:@{
                @"id": stableID,
                @"window_id": @(wid),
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
                @"on_screen": @(onScreen),
                @"immovable": @(immovable),
                @"has_real_pixels": @(hasRealPixels),
                @"icon_png_b64": pngB64 ?: @"",
                @"alt_on_screen": @(altOnScreen),
                @"alt_x": @(altX),
                @"alt_y": @(altY),
            }];
        }

        NSDictionary *envelope = @{
            @"screen_capture_access": @(hasScreenCap),
            @"accessibility_trusted": @(axTrusted),
            @"separator_found": @(sepFound),
            @"separator_x": @(sepX),
            @"separator_y": @(sepY),
            @"separator_width": @(sepW),
            @"separator_height": @(sepH),
            @"separator_on_screen": @(sepOnScreen),
            @"spacer_found": @(spacerFound),
            @"spacer_x": @(spacerX),
            @"spacer_width": @(spacerW),
            @"spacer_order_valid": @(spacerOrderValid),
            @"screen_origin_x": @(screenOriginX),
            @"screen_width": @(screenW),
            @"notch_left_x": @(notchLeftX),
            @"notch_right_x": @(notchRightX),
            @"alt_drag_available": @(altDragAvailable),
            @"alt_sep_x": @(altSepX),
            @"alt_sep_y": @(altSepY),
            @"alt_sep_width": @(altSepW),
            @"alt_sep_height": @(altSepH),
            @"alt_spacer_found": @(altSpacerFound),
            @"alt_spacer_x": @(altSpacerX),
            @"alt_spacer_width": @(altSpacerW),
            @"alt_screen_origin_x": @(altScreenOriginX),
            @"alt_screen_width": @(altScreenW),
            @"items": outItems,
        };
        NSData *jsonData = [NSJSONSerialization dataWithJSONObject:envelope options:0 error:nil];
        if (!jsonData) {
            return strdup("{\"screen_capture_access\":false,\"accessibility_trusted\":false,\"items\":[]}");
        }
        NSString *jsonStr = [[NSString alloc] initWithData:jsonData encoding:NSUTF8StringEncoding];
        return strdup(jsonStr ? jsonStr.UTF8String : "{\"items\":[]}");
    }
}

char *tuck_menubar_list_items_json(void) {
    return tuck_menubar_list_items_json_ex(1);
}

// Perform authentic macOS Cmd+Drag across the menu bar to reposition a movable status item.
// Sends full Command FlagsChanged down/up, real vertical center Y, smooth stepped drag, and restores cursor.
int32_t tuck_menubar_cmd_drag_ex(int32_t from_x, int32_t from_y, int32_t to_x, int32_t to_y, int32_t steps) {
    if (!AXIsProcessTrusted()) {
        return -1;
    }
    if (abs(from_x - to_x) < 4) {
        return -2;
    }
    if (steps < 8) steps = 16;
    if (steps > 40) steps = 40;

    @autoreleasepool {
        CGEventSourceRef src = CGEventSourceCreate(kCGEventSourceStateHIDSystemState);
        if (!src) {
            return -3;
        }
        // Save current pointer location so we restore cursor unobtrusively.
        CGEventRef curEv = CGEventCreate(NULL);
        CGPoint origPt = curEv ? CGEventGetLocation(curEv) : CGPointMake(400, 400);
        if (curEv) CFRelease(curEv);

        CGPoint startPt = CGPointMake((CGFloat)from_x, (CGFloat)from_y);
        CGPoint endPt = CGPointMake((CGFloat)to_x, (CGFloat)to_y);

        // 1. Move cursor smoothly to the icon's true vertical & horizontal center.
        CGEventRef moveStart = CGEventCreateMouseEvent(src, kCGEventMouseMoved, startPt, kCGMouseButtonLeft);
        if (moveStart) {
            CGEventSetFlags(moveStart, 0);
            CGEventPost(kCGHIDEventTap, moveStart);
            CFRelease(moveStart);
        }
        usleep(30000);

        // 2. Press Command modifier (kVK_Command = 55) via native keyboard event (do NOT override event type
        // to kCGEventFlagsChanged, which prevents macOS 15/26 HID state from entering menu-bar reorder mode).
        CGEventRef cmdDown = CGEventCreateKeyboardEvent(src, (CGKeyCode)55, true);
        if (cmdDown) {
            CGEventSetFlags(cmdDown, kCGEventFlagMaskCommand);
            CGEventPost(kCGHIDEventTap, cmdDown);
            CFRelease(cmdDown);
        }
        usleep(30000);

        // 3. Left mouse down while holding Command.
        CGEventRef down = CGEventCreateMouseEvent(src, kCGEventLeftMouseDown, startPt, kCGMouseButtonLeft);
        if (down) {
            CGEventSetFlags(down, kCGEventFlagMaskCommand);
            CGEventSetIntegerValueField(down, kCGMouseEventClickState, 1);
            CGEventPost(kCGHIDEventTap, down);
            CFRelease(down);
        }
        usleep(60000);

        // 4. Smooth multi-step drag across the menu bar separator with delta fields populated.
        CGPoint prevPt = startPt;
        for (int i = 1; i <= steps; i++) {
            CGFloat t = (CGFloat)i / (CGFloat)steps;
            CGPoint pt = CGPointMake(
                round(startPt.x + (endPt.x - startPt.x) * t),
                round(startPt.y + (endPt.y - startPt.y) * t)
            );
            CGEventRef drag = CGEventCreateMouseEvent(src, kCGEventLeftMouseDragged, pt, kCGMouseButtonLeft);
            if (drag) {
                CGEventSetFlags(drag, kCGEventFlagMaskCommand);
                CGEventSetIntegerValueField(drag, kCGMouseEventDeltaX, (int64_t)(pt.x - prevPt.x));
                CGEventSetIntegerValueField(drag, kCGMouseEventDeltaY, (int64_t)(pt.y - prevPt.y));
                CGEventPost(kCGHIDEventTap, drag);
                CFRelease(drag);
            }
            prevPt = pt;
            usleep(15000);
        }
        usleep(60000);

        // 5. Release left mouse button at target slot.
        CGEventRef up = CGEventCreateMouseEvent(src, kCGEventLeftMouseUp, endPt, kCGMouseButtonLeft);
        if (up) {
            CGEventSetFlags(up, kCGEventFlagMaskCommand);
            CGEventSetIntegerValueField(up, kCGMouseEventClickState, 1);
            CGEventPost(kCGHIDEventTap, up);
            CFRelease(up);
        }
        usleep(30000);

        // 6. Release Command modifier cleanly.
        CGEventRef cmdUp = CGEventCreateKeyboardEvent(src, (CGKeyCode)55, false);
        if (cmdUp) {
            CGEventSetFlags(cmdUp, 0);
            CGEventPost(kCGHIDEventTap, cmdUp);
            CFRelease(cmdUp);
        }
        usleep(20000);

        // 7. Restore pointer to its original location.
        CGEventRef restore = CGEventCreateMouseEvent(src, kCGEventMouseMoved, origPt, kCGMouseButtonLeft);
        if (restore) {
            CGEventSetFlags(restore, 0);
            CGEventPost(kCGHIDEventTap, restore);
            CFRelease(restore);
        }

        CFRelease(src);
        return 0;
    }
}

int32_t tuck_menubar_cmd_drag(int32_t from_x, int32_t to_x) {
    return tuck_menubar_cmd_drag_ex(from_x, 16, to_x, 16, 16);
}

// =========================================================================
// 3. Capture & Pin (ScreenCaptureAccess + Window Snap + NSPasteboard)
// =========================================================================

int32_t tuck_capture_preflight_access(void) {
    if (@available(macOS 10.15, *)) {
        return CGPreflightScreenCaptureAccess() ? 1 : 0;
    }
    return 1;
}

char *tuck_capture_list_windows_json(void) {
    @autoreleasepool {
        CFArrayRef list = CGWindowListCopyWindowInfo(
            kCGWindowListOptionOnScreenOnly | kCGWindowListExcludeDesktopElements,
            kCGNullWindowID
        );
        if (!list) {
            return strdup("[]");
        }
        NSMutableArray *result = [NSMutableArray array];
        NSArray *arr = (__bridge NSArray *)list;
        for (NSDictionary *win in arr) {
            NSNumber *layerNum = win[(id)kCGWindowLayer];
            if (!layerNum || [layerNum intValue] != 0) {
                continue;
            }
            NSNumber *alphaNum = win[(id)kCGWindowAlpha];
            if (alphaNum && [alphaNum doubleValue] <= 0.01) {
                continue;
            }
            NSDictionary *boundsDict = win[(id)kCGWindowBounds];
            CGRect rect = CGRectZero;
            if (!boundsDict || !CGRectMakeWithDictionaryRepresentation((__bridge CFDictionaryRef)boundsDict, &rect)) {
                continue;
            }
            if (rect.size.width < 80 || rect.size.height < 60) {
                continue;
            }
            NSString *owner = win[(id)kCGWindowOwnerName] ?: @"";
            NSString *title = win[(id)kCGWindowName] ?: @"";
            [result addObject:@{
                @"owner": owner,
                @"title": title,
                @"x": @((int)rect.origin.x),
                @"y": @((int)rect.origin.y),
                @"width": @((int)rect.size.width),
                @"height": @((int)rect.size.height),
            }];
        }
        CFRelease(list);
        NSData *data = [NSJSONSerialization dataWithJSONObject:result options:0 error:nil];
        if (!data) {
            return strdup("[]");
        }
        NSString *str = [[NSString alloc] initWithData:data encoding:NSUTF8StringEncoding];
        return strdup(str ? str.UTF8String : "[]");
    }
}

int32_t tuck_capture_copy_png_clipboard(const void *bytes, uint64_t len) {
    if (!bytes || len == 0) {
        return 0;
    }
    @autoreleasepool {
        NSData *data = [NSData dataWithBytes:bytes length:(NSUInteger)len];
        if (!data) {
            return 0;
        }
        NSPasteboard *pb = [NSPasteboard generalPasteboard];
        [pb clearContents];
        BOOL ok = [pb setData:data forType:NSPasteboardTypePNG];
        return ok ? 1 : 0;
    }
}

void tuck_free_cstring(char *ptr) {
    if (ptr) {
        free(ptr);
    }
}
