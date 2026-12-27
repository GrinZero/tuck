#import <Cocoa/Cocoa.h>
#import <CoreFoundation/CoreFoundation.h>
#import <CoreGraphics/CoreGraphics.h>
#import <IOKit/pwr_mgt/IOPMLib.h>
#import <IOKit/ps/IOPowerSources.h>
#import <IOKit/ps/IOPSKeys.h>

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
// 2. MenuBar Organizer (Dual NSStatusItem + CGWindowList)
// =========================================================================

static atomic_uint_fast64_t gTuckMenuBarTriggerSeq = 0;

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

char *tuck_menubar_list_items_json(void) {
    @autoreleasepool {
        CFArrayRef list = CGWindowListCopyWindowInfo(kCGWindowListOptionOnScreenOnly, kCGNullWindowID);
        if (!list) {
            return strdup("[]");
        }
        NSMutableArray *items = [NSMutableArray array];
        NSMutableSet *seenOwners = [NSMutableSet set];
        NSArray *arr = (__bridge NSArray *)list;
        int32_t statusLayer = CGWindowLevelForKey(kCGStatusWindowLevelKey);

        for (NSDictionary *win in arr) {
            NSNumber *layerNum = win[(id)kCGWindowLayer];
            if (!layerNum || [layerNum intValue] != statusLayer) {
                continue;
            }
            NSString *owner = win[(id)kCGWindowOwnerName];
            if (!owner || owner.length == 0 || [owner isEqualToString:@"Window Server"]) {
                continue;
            }
            NSDictionary *boundsDict = win[(id)kCGWindowBounds];
            CGRect rect = CGRectZero;
            if (boundsDict) {
                CGRectMakeWithDictionaryRepresentation((__bridge CFDictionaryRef)boundsDict, &rect);
            }
            if (rect.size.width <= 1 || rect.size.height > 44) {
                continue;
            }
            if ([seenOwners containsObject:owner]) {
                continue;
            }
            [seenOwners addObject:owner];
            [items addObject:@{
                @"owner": owner,
                @"x": @((int)rect.origin.x),
                @"width": @((int)rect.size.width),
            }];
        }
        CFRelease(list);

        [items sortUsingComparator:^NSComparisonResult(NSDictionary *a, NSDictionary *b) {
            return [a[@"x"] compare:b[@"x"]];
        }];

        NSData *jsonData = [NSJSONSerialization dataWithJSONObject:items options:0 error:nil];
        if (!jsonData) {
            return strdup("[]");
        }
        NSString *jsonStr = [[NSString alloc] initWithData:jsonData encoding:NSUTF8StringEncoding];
        return strdup(jsonStr ? jsonStr.UTF8String : "[]");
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
