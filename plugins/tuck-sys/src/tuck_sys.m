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
static NSMutableDictionary<NSString *, NSString *> *gTuckIconPixelCache = nil;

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
static id gTuckScrollMonitor = nil;
static NSDate *gTuckLastTriggerAt = nil;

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
    if (gTuckScrollMonitor != nil) {
        [NSEvent removeMonitor:gTuckScrollMonitor];
        gTuckScrollMonitor = nil;
    }
}

static void tuckInstallTriggerMonitors(NSString *trigger) {
    tuckClearMonitors();
    if ([trigger isEqualToString:@"hover"]) {
        gTuckHoverMonitor = [NSEvent addGlobalMonitorForEventsMatchingMask:NSEventMaskMouseMoved handler:^(NSEvent *ev) {
            (void)ev;
            if (!gTuckSeparatorItem || !gTuckSeparatorItem.button || !gTuckSeparatorItem.button.window) {
                return;
            }
            NSRect winFrame = gTuckSeparatorItem.button.window.frame;
            NSPoint loc = [NSEvent mouseLocation];
            if (NSPointInRect(loc, NSInsetRect(winFrame, -4, -2))) {
                NSDate *now = [NSDate date];
                if (!gTuckLastTriggerAt || [now timeIntervalSinceDate:gTuckLastTriggerAt] > 0.65) {
                    gTuckLastTriggerAt = now;
                    atomic_fetch_add(&gTuckMenuBarTriggerSeq, 1);
                }
            }
        }];
    } else if ([trigger isEqualToString:@"scroll"]) {
        gTuckScrollMonitor = [NSEvent addGlobalMonitorForEventsMatchingMask:NSEventMaskScrollWheel handler:^(NSEvent *ev) {
            if (!gTuckSeparatorItem || !gTuckSeparatorItem.button || !gTuckSeparatorItem.button.window) {
                return;
            }
            NSRect winFrame = gTuckSeparatorItem.button.window.frame;
            NSPoint loc = [NSEvent mouseLocation];
            if (NSPointInRect(loc, NSInsetRect(winFrame, -16, -4)) && fabs(ev.scrollingDeltaY) > 1.0) {
                NSDate *now = [NSDate date];
                if (!gTuckLastTriggerAt || [now timeIntervalSinceDate:gTuckLastTriggerAt] > 0.5) {
                    gTuckLastTriggerAt = now;
                    atomic_fetch_add(&gTuckMenuBarTriggerSeq, 1);
                }
            }
        }];
    }
}

uint64_t tuck_menubar_trigger_seq(void) {
    return (uint64_t)atomic_load(&gTuckMenuBarTriggerSeq);
}

void tuck_menubar_set_controller(int32_t enabled, int32_t collapsed, const char *style, const char *trigger) {
    NSString *styleStr = style ? [NSString stringWithUTF8String:style] : @"chevron";
    NSString *triggerStr = trigger ? [NSString stringWithUTF8String:trigger] : @"click";

    dispatch_block_t work = ^{
        if (NSApp == nil) {
            return;
        }
        NSStatusBar *bar = [NSStatusBar systemStatusBar];
        if (!enabled) {
            tuckClearMonitors();
            if (gTuckSpacerItem != nil) {
                [bar removeStatusItem:gTuckSpacerItem];
                gTuckSpacerItem = nil;
            }
            if (gTuckSeparatorItem != nil) {
                [bar removeStatusItem:gTuckSeparatorItem];
                gTuckSeparatorItem = nil;
            }
            return;
        }

        if (gTuckSeparatorTarget == nil) {
            gTuckSeparatorTarget = [[TuckMenuBarButtonTarget alloc] init];
        }
        if (gTuckSeparatorItem == nil) {
            gTuckSeparatorItem = [bar statusItemWithLength:NSVariableStatusItemLength];
            gTuckSeparatorItem.autosaveName = @"dev.grinzero.tuck.menubar.separator";
            gTuckSeparatorItem.button.target = gTuckSeparatorTarget;
            gTuckSeparatorItem.button.action = @selector(onSeparatorClick:);
            gTuckSeparatorItem.button.toolTip = @"Tuck 顶栏收纳（点击展开/收起隐藏图标）";
        }
        if (gTuckSpacerItem == nil) {
            gTuckSpacerItem = [bar statusItemWithLength:0.0];
            gTuckSpacerItem.autosaveName = @"dev.grinzero.tuck.menubar.spacer";
            gTuckSpacerItem.button.title = @"";
        }

        gTuckSeparatorItem.button.title = tuckSeparatorTitle(styleStr.UTF8String, collapsed);
        gTuckSeparatorItem.button.font = [NSFont systemFontOfSize:13 weight:NSFontWeightSemibold];
        gTuckSpacerItem.length = collapsed ? 10000.0 : 0.0;
        tuckInstallTriggerMonitors(triggerStr);
    };

    if ([NSThread isMainThread]) {
        work();
    } else {
        dispatch_async(dispatch_get_main_queue(), work);
    }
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
static NSString *tuckRenderSFSymbolPNG(NSString *symbolName, CGFloat widthPt, CGFloat heightPt, NSString *badgeText) {
    if (@available(macOS 11.0, *)) {
        NSImage *sym = [NSImage imageWithSystemSymbolName:symbolName accessibilityDescription:nil];
        if (!sym) {
            return @"";
        }
        if (@available(macOS 12.0, *)) {
            NSImageSymbolConfiguration *cfg = [NSImageSymbolConfiguration configurationWithPointSize:14.5 weight:NSFontWeightMedium];
            sym = [sym imageWithSymbolConfiguration:cfg] ?: sym;
        }
        NSInteger pw = (NSInteger)fmax(48, round(widthPt * 2.0));
        NSInteger ph = (NSInteger)fmax(48, round(heightPt * 2.0));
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
        CGFloat scale = fmin(18.0 / fmax(1.0, iconSz.width), 17.0 / fmax(1.0, iconSz.height));
        CGFloat dw = iconSz.width * scale;
        CGFloat dh = iconSz.height * scale;
        CGFloat dx = (widthPt - dw) * 0.5;
        if (badgeText.length > 0) {
            dx = 6.0;
        }
        CGFloat dy = (heightPt - dh) * 0.5;

        // Draw white tinted SF Symbol
        NSImage *tinted = [[NSImage alloc] initWithSize:NSMakeSize(dw, dh)];
        [tinted lockFocus];
        [sym drawInRect:NSMakeRect(0, 0, dw, dh) fromRect:NSZeroRect operation:NSCompositingOperationSourceOver fraction:1.0];
        [[NSColor whiteColor] set];
        NSRectFillUsingOperation(NSMakeRect(0, 0, dw, dh), NSCompositingOperationSourceAtop);
        [tinted unlockFocus];
        [tinted drawInRect:NSMakeRect(dx, dy, dw, dh) fromRect:NSZeroRect operation:NSCompositingOperationSourceOver fraction:0.96];

        if (badgeText.length > 0) {
            NSDictionary *attrs = @{
                NSFontAttributeName: [NSFont systemFontOfSize:12 weight:NSFontWeightSemibold],
                NSForegroundColorAttributeName: [NSColor whiteColor],
            };
            [badgeText drawAtPoint:NSMakePoint(dx + dw + 4.0, (heightPt - 15.0) * 0.5) withAttributes:attrs];
        }
        [NSGraphicsContext restoreGraphicsState];
        return tuckEncodePNGToBase64(rep);
    }
    return @"";
}

// Render a real macOS running application icon (2x Retina transparent PNG) + optional live badge (e.g. WeChat "1").
static NSString *tuckRenderAppIconPNG(NSImage *appIcon, CGFloat widthPt, CGFloat heightPt, NSString *badgeText) {
    if (!appIcon) {
        return @"";
    }
    NSInteger pw = (NSInteger)fmax(48, round(widthPt * 2.0));
    NSInteger ph = (NSInteger)fmax(48, round(heightPt * 2.0));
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

    CGFloat iconSide = 19.0;
    CGFloat dx = (widthPt - iconSide) * 0.5;
    if (badgeText.length > 0) {
        dx = 6.0;
    }
    CGFloat dy = (heightPt - iconSide) * 0.5;
    [appIcon drawInRect:NSMakeRect(dx, dy, iconSide, iconSide)
               fromRect:NSZeroRect
              operation:NSCompositingOperationSourceOver
               fraction:0.96];

    if (badgeText.length > 0) {
        NSDictionary *attrs = @{
            NSFontAttributeName: [NSFont systemFontOfSize:12 weight:NSFontWeightSemibold],
            NSForegroundColorAttributeName: [NSColor whiteColor],
        };
        [badgeText drawAtPoint:NSMakePoint(dx + iconSide + 4.0, (heightPt - 15.0) * 0.5) withAttributes:attrs];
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

char *tuck_menubar_list_items_json(void) {
    @autoreleasepool {
        CGMainDisplayID();
        if (gTuckIconPixelCache == nil) {
            gTuckIconPixelCache = [NSMutableDictionary dictionary];
        }

        BOOL hasScreenCap = NO;
        if (@available(macOS 10.15, *)) {
            hasScreenCap = CGPreflightScreenCaptureAccess();
        } else {
            hasScreenCap = YES;
        }
        BOOL axTrusted = AXIsProcessTrusted();
        tuck_CGWindowListCreateImageFn captureFn = hasScreenCap ? tuckGetCGWindowListCreateImage() : NULL;
        NSArray<NSDictionary *> *axItems = tuckProbeAXExtrasItems();

        CFArrayRef list = CGWindowListCopyWindowInfo(kCGWindowListOptionAll, kCGNullWindowID);
        if (!list) {
            return strdup("{\"screen_capture_access\":false,\"accessibility_trusted\":false,\"items\":[]}");
        }

        int32_t statusLayer = CGWindowLevelForKey(kCGStatusWindowLevelKey);
        NSMutableArray<NSDictionary *> *rawWins = [NSMutableArray array];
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
            // Authentic macOS status bar items sit at y == 0 with height ~22..44pt and width 14..460pt.
            if (fabs(rect.origin.y) > 2.0 || rect.size.height < 18.0 || rect.size.height > 44.0) {
                continue;
            }
            // Skip huge off-screen spacer windows (e.g. length=5000..10000).
            if (rect.size.width < 12.0 || rect.size.width > 460.0) {
                continue;
            }
            NSString *title = win[(id)kCGWindowName] ?: @"";
            if ([title containsString:@"menubar.spacer"] || [title isEqualToString:@"Ice.ControlItem.Hidden"] ||
                [title isEqualToString:@"Ice.ControlItem.Visible"] || [title isEqualToString:@"dev.grinzero.tuck.menubar.separator"]) {
                continue;
            }
            [rawWins addObject:@{
                @"wid": win[(id)kCGWindowNumber] ?: @(0),
                @"pid": win[(id)kCGWindowOwnerPID] ?: @(0),
                @"owner": win[(id)kCGWindowOwnerName] ?: @"",
                @"title": title,
                @"on_screen": win[(id)kCGWindowIsOnscreen] ?: @(NO),
                @"x": @((int)round(rect.origin.x)),
                @"w": @((int)round(rect.size.width)),
                @"h": @((int)round(rect.size.height)),
            }];
        }
        CFRelease(list);

        [rawWins sortUsingComparator:^NSComparisonResult(NSDictionary *a, NSDictionary *b) {
            return [a[@"x"] compare:b[@"x"]];
        }];

        NSMutableArray<NSDictionary *> *outItems = [NSMutableArray array];
        NSMutableSet<NSNumber *> *usedAX = [NSMutableSet set];

        for (NSDictionary *w in rawWins) {
            CGWindowID wid = [w[@"wid"] unsignedIntValue];
            int x = [w[@"x"] intValue];
            int width = [w[@"w"] intValue];
            int height = [w[@"h"] intValue];
            BOOL onScreen = [w[@"on_screen"] boolValue] && x >= 0;
            NSString *owner = w[@"owner"];
            NSString *winTitle = w[@"title"];

            // Match closest AXExtrasMenuBar item by x coordinate to recover real app identity & live badge.
            NSDictionary *matchedAX = nil;
            NSInteger bestIdx = -1;
            int bestDist = 18;
            for (NSUInteger i = 0; i < axItems.count; i++) {
                if ([usedAX containsObject:@(i)]) continue;
                NSDictionary *ax = axItems[i];
                int dist = abs([ax[@"x"] intValue] - x);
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

            // Exclude Tuck's own tray/control items from the managed icon strip to avoid self-clutter.
            if ([axBundle isEqualToString:@"dev.grinzero.tuck"] || [axApp isEqualToString:@"Tuck"]) {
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
            NSString *zone = onScreen ? @"visible" : @"hidden";

            NSString *pngB64 = @"";
            BOOL hasRealPixels = NO;

            // 1. Highest fidelity: live 2x Retina window pixel capture when on-screen.
            if (onScreen && captureFn != NULL) {
                CGImageRef cg = captureFn(CGRectNull, kCGWindowListOptionIncludingWindow, wid,
                                          kCGWindowImageBoundsIgnoreFraming | kCGWindowImageBestResolution);
                if (cg != NULL) {
                    NSBitmapImageRep *rep = [[NSBitmapImageRep alloc] initWithCGImage:cg];
                    pngB64 = tuckEncodePNGToBase64(rep);
                    CGImageRelease(cg);
                    if (pngB64.length > 0) {
                        hasRealPixels = YES;
                        gTuckIconPixelCache[stableID] = pngB64;
                    }
                }
            }

            // 2. Cached real pixel PNG from earlier when the item was expanded/on-screen.
            if (pngB64.length == 0 && gTuckIconPixelCache[stableID].length > 0) {
                pngB64 = gTuckIconPixelCache[stableID];
                hasRealPixels = YES;
            }

            // 3. Authentic native fallback for already-offscreen items (SF Symbol for macOS system items, real app icon for 3rd-party apps).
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
                @"width": @(width),
                @"height": @(height),
                @"on_screen": @(onScreen),
                @"immovable": @(immovable),
                @"has_real_pixels": @(hasRealPixels),
                @"icon_png_b64": pngB64 ?: @"",
            }];
        }

        NSDictionary *envelope = @{
            @"screen_capture_access": @(hasScreenCap),
            @"accessibility_trusted": @(axTrusted),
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

// Perform authentic macOS Cmd+Drag across the menu bar to reposition a movable status item.
// Strictly requires Accessibility trust and only acts on on-screen status bar items (y = 12).
int32_t tuck_menubar_cmd_drag(int32_t from_x, int32_t to_x) {
    if (!AXIsProcessTrusted()) {
        return -1;
    }
    if (from_x < 0 || to_x < 0 || abs(from_x - to_x) < 6) {
        return -2;
    }
    @autoreleasepool {
        CGEventSourceRef src = CGEventSourceCreate(kCGEventSourceStateHIDSystemState);
        if (!src) {
            return -3;
        }
        // Save current pointer location so we restore cursor unobtrusively.
        CGEventRef curEv = CGEventCreate(NULL);
        CGPoint origPt = curEv ? CGEventGetLocation(curEv) : CGPointMake(400, 400);
        if (curEv) CFRelease(curEv);

        CGPoint startPt = CGPointMake((CGFloat)from_x, 12.0);
        CGPoint endPt = CGPointMake((CGFloat)to_x, 12.0);

        CGEventRef moveStart = CGEventCreateMouseEvent(src, kCGEventMouseMoved, startPt, kCGMouseButtonLeft);
        CGEventPost(kCGHIDEventTap, moveStart);
        CFRelease(moveStart);
        usleep(20000);

        CGEventRef down = CGEventCreateMouseEvent(src, kCGEventLeftMouseDown, startPt, kCGMouseButtonLeft);
        CGEventSetFlags(down, kCGEventFlagMaskCommand);
        CGEventPost(kCGHIDEventTap, down);
        CFRelease(down);
        usleep(30000);

        const int steps = 10;
        for (int i = 1; i <= steps; i++) {
            CGFloat t = (CGFloat)i / (CGFloat)steps;
            CGPoint pt = CGPointMake(startPt.x + (endPt.x - startPt.x) * t, 12.0);
            CGEventRef drag = CGEventCreateMouseEvent(src, kCGEventLeftMouseDragged, pt, kCGMouseButtonLeft);
            CGEventSetFlags(drag, kCGEventFlagMaskCommand);
            CGEventPost(kCGHIDEventTap, drag);
            CFRelease(drag);
            usleep(12000);
        }

        CGEventRef up = CGEventCreateMouseEvent(src, kCGEventLeftMouseUp, endPt, kCGMouseButtonLeft);
        CGEventSetFlags(up, kCGEventFlagMaskCommand);
        CGEventPost(kCGHIDEventTap, up);
        CFRelease(up);
        usleep(20000);

        CGEventRef restore = CGEventCreateMouseEvent(src, kCGEventMouseMoved, origPt, kCGMouseButtonLeft);
        CGEventPost(kCGHIDEventTap, restore);
        CFRelease(restore);

        CFRelease(src);
        return 0;
    }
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
