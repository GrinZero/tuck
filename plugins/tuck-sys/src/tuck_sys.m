#import <ApplicationServices/ApplicationServices.h>
#import <Cocoa/Cocoa.h>
#import <CoreFoundation/CoreFoundation.h>
#import <CoreGraphics/CoreGraphics.h>
#import <IOKit/pwr_mgt/IOPMLib.h>
#import <IOKit/ps/IOPowerSources.h>
#import <IOKit/ps/IOPSKeys.h>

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
// 2. Capture & Pin (ScreenCaptureAccess + Window Snap + NSPasteboard)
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
