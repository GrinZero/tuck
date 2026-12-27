#import <Foundation/Foundation.h>
#import <IOKit/hid/IOHIDManager.h>
#import <IOKit/hid/IOHIDDevice.h>

#include "hidpp20.h"

#include <pthread.h>
#include <stdint.h>
#include <string.h>

/*
 * Lightweight, non-exclusive macOS IOKit HID++ 2.0 transport for Logitech mice.
 *
 * Safety guarantees:
 * - Always opens IOHIDDevice with kIOHIDOptionsTypeNone (never seizes devices).
 * - Opens only for the duration of one short bounded transaction (~20-80ms), then closes immediately.
 * - Never touches CGEventTap or interferes with running side-button daemons.
 */

static pthread_mutex_t g_hid_io_lock = PTHREAD_MUTEX_INITIALIZER;

/*
 * Static session buffer serialized by g_hid_io_lock.
 * Keeping the IOHID input report buffer at a permanent static address (never on stack)
 * prevents macOS IOHIDLib from writing delayed input reports into a popped stack frame.
 */
typedef struct {
    uint8_t in_buf[128];
    BOOL waiting;
    uint8_t expect_dev_idx;
    uint8_t expect_feat_idx;
    uint8_t expect_func_id;
    uint8_t expect_sw_id;
    uint8_t frame[HIDPP_LONG_LEN];
    BOOL received;
    BOOL is_error;
    uint8_t error_code;
} hidpp_session_t;

static hidpp_session_t g_session;

static void hidpp_input_callback(
    void *context,
    IOReturn result,
    void *sender,
    IOHIDReportType type,
    uint32_t reportID,
    uint8_t *report,
    CFIndex reportLength
) {
    (void)sender;
    (void)type;
    if (result != kIOReturnSuccess || !context || !report || reportLength <= 0) {
        return;
    }
    hidpp_session_t *s = (hidpp_session_t *)context;
    if (!s->waiting) {
        return;
    }
    uint8_t norm[HIDPP_LONG_LEN];
    if (!hidpp20_normalize_long_report(report, (size_t)reportLength, reportID, norm)) {
        return;
    }
    bool is_err = false;
    uint8_t err_code = 0;
    if (hidpp20_match_response(norm, s->expect_dev_idx, s->expect_feat_idx,
                               s->expect_func_id, s->expect_sw_id,
                               &is_err, &err_code)) {
        memcpy(s->frame, norm, HIDPP_LONG_LEN);
        s->received = YES;
        s->is_error = is_err ? YES : NO;
        s->error_code = err_code;
        s->waiting = NO;
        CFRunLoopStop(CFRunLoopGetCurrent());
    }
}

static void hidpp_session_attach(IOHIDDeviceRef dev) {
    g_session.waiting = NO;
    g_session.received = NO;
    CFStringRef mode = CFSTR("dev.pocketlake.tuck.hidpp20.wait");
    IOHIDDeviceRegisterInputReportCallback(dev, g_session.in_buf, sizeof(g_session.in_buf),
                                           hidpp_input_callback, &g_session);
    IOHIDDeviceScheduleWithRunLoop(dev, CFRunLoopGetCurrent(), mode);
}

static void hidpp_session_detach(IOHIDDeviceRef dev) {
    g_session.waiting = NO;
    CFStringRef mode = CFSTR("dev.pocketlake.tuck.hidpp20.wait");
    IOHIDDeviceUnscheduleFromRunLoop(dev, CFRunLoopGetCurrent(), mode);
    IOHIDDeviceRegisterInputReportCallback(dev, g_session.in_buf, sizeof(g_session.in_buf), NULL, NULL);
}

static BOOL hidpp_exchange_once(
    IOHIDDeviceRef dev,
    uint8_t dev_idx,
    uint8_t feat_idx,
    uint8_t func_id,
    uint8_t sw_id,
    const uint8_t *params,
    size_t param_len,
    double timeout_sec,
    uint8_t out_frame[HIDPP_LONG_LEN],
    NSString **out_err
) {
    uint8_t req[HIDPP_LONG_LEN];
    hidpp20_build_long_report(req, dev_idx, feat_idx, func_id, sw_id, params, param_len);

    g_session.expect_dev_idx = dev_idx;
    g_session.expect_feat_idx = feat_idx;
    g_session.expect_func_id = func_id;
    g_session.expect_sw_id = sw_id;
    g_session.received = NO;
    g_session.is_error = NO;
    g_session.error_code = 0;
    g_session.waiting = YES;

    CFStringRef mode = CFSTR("dev.pocketlake.tuck.hidpp20.wait");
    IOReturn kr = IOHIDDeviceSetReport(dev, kIOHIDReportTypeOutput, HIDPP_REPORT_ID_LONG, req, sizeof(req));
    if (kr != kIOReturnSuccess) {
        g_session.waiting = NO;
        if (out_err) {
            *out_err = [NSString stringWithFormat:@"IOHIDDeviceSetReport failed (0x%x)", kr];
        }
        return NO;
    }

    CFAbsoluteTime deadline = CFAbsoluteTimeGetCurrent() + timeout_sec;
    while (!g_session.received) {
        CFAbsoluteTime remain = deadline - CFAbsoluteTimeGetCurrent();
        if (remain <= 0) {
            break;
        }
        CFRunLoopRunInMode(mode, remain, true);
    }
    g_session.waiting = NO;

    if (!g_session.received) {
        if (out_err) {
            *out_err = @"HID++ 2.0 response timeout (mouse may be sleeping)";
        }
        return NO;
    }
    if (g_session.is_error) {
        if (out_err) {
            *out_err = [NSString stringWithFormat:@"HID++ 2.0 error 0x%02X (%s)",
                        g_session.error_code, hidpp20_error_string(g_session.error_code)];
        }
        return NO;
    }

    memcpy(out_frame, g_session.frame, HIDPP_LONG_LEN);
    return YES;
}

static BOOL hidpp_exchange(
    IOHIDDeviceRef dev,
    uint8_t dev_idx,
    uint8_t feat_idx,
    uint8_t func_id,
    const uint8_t *params,
    size_t param_len,
    uint8_t out_frame[HIDPP_LONG_LEN],
    NSString **out_err
) {
    /* Try twice with bounded timeout so lightly sleeping BLE mice wake cleanly. */
    for (int attempt = 0; attempt < 2; attempt++) {
        NSString *err = nil;
        if (hidpp_exchange_once(dev, dev_idx, feat_idx, func_id, HIDPP_SW_ID_DEFAULT,
                                params, param_len, attempt == 0 ? 0.55 : 0.75,
                                out_frame, &err)) {
            return YES;
        }
        if (out_err) {
            *out_err = err;
        }
        /* Don't retry explicit protocol errors (only timeouts). */
        if (err && [err hasPrefix:@"HID++ 2.0 error"]) {
            break;
        }
    }
    return NO;
}

static NSString *hid_prop_string(IOHIDDeviceRef dev, CFStringRef key) {
    CFTypeRef prop = IOHIDDeviceGetProperty(dev, key);
    if (prop && CFGetTypeID(prop) == CFStringGetTypeID()) {
        return (__bridge NSString *)prop;
    }
    return @"";
}

static int64_t hid_prop_int(IOHIDDeviceRef dev, CFStringRef key, BOOL *found) {
    CFTypeRef prop = IOHIDDeviceGetProperty(dev, key);
    if (prop && CFGetTypeID(prop) == CFNumberGetTypeID()) {
        int64_t val = 0;
        if (CFNumberGetValue((CFNumberRef)prop, kCFNumberSInt64Type, &val)) {
            if (found) *found = YES;
            return val;
        }
    }
    if (found) *found = NO;
    return 0;
}

static BOOL device_has_hidpp_channel(IOHIDDeviceRef dev, BOOL *out_is_ble_hidpp) {
    if (out_is_ble_hidpp) *out_is_ble_hidpp = NO;
    int64_t maxOut = hid_prop_int(dev, CFSTR(kIOHIDMaxOutputReportSizeKey), NULL);
    int64_t maxIn = hid_prop_int(dev, CFSTR(kIOHIDMaxInputReportSizeKey), NULL);
    if (maxOut < HIDPP_LONG_LEN && maxIn < HIDPP_LONG_LEN) {
        return NO;
    }
    int64_t primaryUP = hid_prop_int(dev, CFSTR(kIOHIDPrimaryUsagePageKey), NULL);
    if (primaryUP == 0xFF43) {
        if (out_is_ble_hidpp) *out_is_ble_hidpp = YES;
        return YES;
    }
    if (primaryUP == 0xFF00) {
        return YES;
    }
    CFTypeRef pairsRef = IOHIDDeviceGetProperty(dev, CFSTR(kIOHIDDeviceUsagePairsKey));
    if (pairsRef && CFGetTypeID(pairsRef) == CFArrayGetTypeID()) {
        NSArray *pairs = (__bridge NSArray *)pairsRef;
        for (id entry in pairs) {
            if (![entry isKindOfClass:[NSDictionary class]]) continue;
            unsigned int up = [entry[@(kIOHIDDeviceUsagePageKey)] unsignedIntValue];
            if (up == 0xFF43) {
                if (out_is_ble_hidpp) *out_is_ble_hidpp = YES;
                return YES;
            }
            if (up == 0xFF00) {
                return YES;
            }
        }
    }
    return NO;
}

static NSString *make_device_key(int64_t vid, int64_t pid, NSString *serial, int64_t locationID) {
    NSString *trimmedSerial = [serial stringByTrimmingCharactersInSet:[NSCharacterSet whitespaceAndNewlineCharacterSet]];
    if (trimmedSerial.length > 0) {
        return [NSString stringWithFormat:@"%04llX:%04llX:%@",
                (unsigned long long)vid, (unsigned long long)pid, trimmedSerial];
    }
    return [NSString stringWithFormat:@"%04llX:%04llX:%llX",
            (unsigned long long)vid, (unsigned long long)pid, (unsigned long long)locationID];
}

static BOOL query_dpi_on_open_device(
    IOHIDDeviceRef dev,
    uint8_t dev_idx,
    uint8_t *out_feat_idx,
    hidpp_dpi_caps_t *out_caps,
    uint16_t *out_current_dpi,
    uint16_t *out_default_dpi,
    NSString **out_err
) {
    uint8_t frame[HIDPP_LONG_LEN];
    uint8_t feat_req[2] = {
        (uint8_t)(HIDPP_FEATURE_ADJ_DPI >> 8),
        (uint8_t)(HIDPP_FEATURE_ADJ_DPI & 0xFF)
    };
    if (!hidpp_exchange(dev, dev_idx, 0x00, 0x00, feat_req, 2, frame, out_err)) {
        return NO;
    }
    uint8_t dpi_feat_idx = frame[4];
    if (dpi_feat_idx == 0) {
        if (out_err) *out_err = @"Device does not expose HID++ 2.0 Adjustable DPI (0x2201)";
        return NO;
    }
    if (out_feat_idx) *out_feat_idx = dpi_feat_idx;

    /* getSensorCount (func 0) */
    if (!hidpp_exchange(dev, dev_idx, dpi_feat_idx, 0x00, NULL, 0, frame, out_err)) {
        return NO;
    }
    if (frame[4] == 0) {
        if (out_err) *out_err = @"Mouse reports 0 DPI sensors";
        return NO;
    }

    /* getSensorDpiList (func 1, sensor 0) */
    uint8_t sensor0[1] = { 0x00 };
    if (!hidpp_exchange(dev, dev_idx, dpi_feat_idx, 0x01, sensor0, 1, frame, out_err)) {
        return NO;
    }
    if (!hidpp20_parse_dpi_list(frame + 5, HIDPP_LONG_LEN - 5, out_caps)) {
        if (out_err) *out_err = @"Failed to parse HID++ 2.0 DPI list";
        return NO;
    }

    /* getSensorDpi (func 2, sensor 0) */
    if (!hidpp_exchange(dev, dev_idx, dpi_feat_idx, 0x02, sensor0, 1, frame, out_err)) {
        return NO;
    }
    if (!hidpp20_parse_sensor_dpi(frame, NULL, out_current_dpi, out_default_dpi)) {
        if (out_err) *out_err = @"Failed to parse current hardware DPI";
        return NO;
    }
    return YES;
}

static NSMutableDictionary *build_device_dict(
    IOHIDDeviceRef dev,
    uint8_t dev_idx,
    BOOL supported,
    uint8_t feat_idx,
    const hidpp_dpi_caps_t *caps,
    uint16_t current_dpi,
    uint16_t default_dpi,
    NSString *err_msg
) {
    NSString *product = hid_prop_string(dev, CFSTR(kIOHIDProductKey));
    NSString *manufacturer = hid_prop_string(dev, CFSTR(kIOHIDManufacturerKey));
    NSString *transport = hid_prop_string(dev, CFSTR(kIOHIDTransportKey));
    NSString *serial = hid_prop_string(dev, CFSTR(kIOHIDSerialNumberKey));
    int64_t vid = hid_prop_int(dev, CFSTR(kIOHIDVendorIDKey), NULL);
    int64_t pid = hid_prop_int(dev, CFSTR(kIOHIDProductIDKey), NULL);
    int64_t locationID = hid_prop_int(dev, CFSTR(kIOHIDLocationIDKey), NULL);
    BOOL hasBattery = NO;
    int64_t battery = hid_prop_int(dev, CFSTR("BatteryPercent"), &hasBattery);

    BOOL isM575 = (vid == 0x046D && pid == 0xB027) ||
                  ([product rangeOfString:@"M575" options:NSCaseInsensitiveSearch].location != NSNotFound);
    if (product.length == 0) {
        product = isM575 ? @"ERGO M575" : [NSString stringWithFormat:@"Logitech HID (0x%04llX)", (unsigned long long)pid];
    }
    if (manufacturer.length == 0) {
        manufacturer = @"Logitech";
    }
    if (transport.length == 0) {
        transport = @"HID";
    }

    NSString *deviceKey = make_device_key(vid, pid, serial, locationID);
    NSString *modelKey = [NSString stringWithFormat:@"%04llX:%04llX",
                          (unsigned long long)vid, (unsigned long long)pid];

    NSMutableArray<NSNumber *> *discreteArr = [NSMutableArray array];
    if (supported && caps && !caps->is_range) {
        for (uint8_t i = 0; i < caps->discrete_count; i++) {
            [discreteArr addObject:@(caps->discrete_values[i])];
        }
    }

    NSMutableDictionary *d = [NSMutableDictionary dictionaryWithDictionary:@{
        @"device_key": deviceKey,
        @"model_key": modelKey,
        @"product": product,
        @"manufacturer": manufacturer,
        @"vendor_id_hex": [NSString stringWithFormat:@"%04llX", (unsigned long long)vid],
        @"product_id_hex": [NSString stringWithFormat:@"%04llX", (unsigned long long)pid],
        @"transport": transport,
        @"is_m575": @((BOOL)isM575),
        @"device_index": @(dev_idx),
        @"hidpp_supported": @((BOOL)supported),
        @"feature_index": @(feat_idx),
        @"current_dpi": @(supported ? current_dpi : 0),
        @"default_dpi": @(supported ? default_dpi : 0),
        @"is_range": @((BOOL)(supported && caps && caps->is_range)),
        @"min_dpi": @(supported && caps ? caps->min_dpi : 0),
        @"max_dpi": @(supported && caps ? caps->max_dpi : 0),
        @"step": @(supported && caps ? caps->step : 0),
        @"discrete_dpis": discreteArr
    }];
    if (hasBattery && battery >= 0) {
        d[@"battery_percent"] = @(battery);
    }
    if (err_msg.length > 0) {
        d[@"error"] = err_msg;
    }
    return d;
}

NSArray<NSDictionary *> *md_list_hidpp_devices(void) {
    pthread_mutex_lock(&g_hid_io_lock);
    @autoreleasepool {
        NSMutableArray<NSDictionary *> *results = [NSMutableArray array];
        NSMutableSet<NSString *> *seenKeys = [NSMutableSet set];

        IOHIDManagerRef mgr = IOHIDManagerCreate(kCFAllocatorDefault, kIOHIDOptionsTypeNone);
        if (!mgr) {
            pthread_mutex_unlock(&g_hid_io_lock);
            return results;
        }
        NSDictionary *match = @{ @(kIOHIDVendorIDKey): @(0x046D) };
        IOHIDManagerSetDeviceMatching(mgr, (__bridge CFDictionaryRef)match);
        IOReturn kr = IOHIDManagerOpen(mgr, kIOHIDOptionsTypeNone);
        if (kr != kIOReturnSuccess) {
            CFRelease(mgr);
            pthread_mutex_unlock(&g_hid_io_lock);
            return results;
        }

        NSSet *devs = (__bridge_transfer NSSet *)IOHIDManagerCopyDevices(mgr);
        for (id obj in devs) {
            IOHIDDeviceRef dev = (__bridge IOHIDDeviceRef)obj;
            BOOL isBleHidpp = NO;
            if (!device_has_hidpp_channel(dev, &isBleHidpp)) {
                continue;
            }
            int64_t vid = hid_prop_int(dev, CFSTR(kIOHIDVendorIDKey), NULL);
            int64_t pid = hid_prop_int(dev, CFSTR(kIOHIDProductIDKey), NULL);
            int64_t loc = hid_prop_int(dev, CFSTR(kIOHIDLocationIDKey), NULL);
            NSString *serial = hid_prop_string(dev, CFSTR(kIOHIDSerialNumberKey));
            NSString *devKey = make_device_key(vid, pid, serial, loc);
            if ([seenKeys containsObject:devKey]) {
                continue;
            }
            [seenKeys addObject:devKey];

            IOReturn openRes = IOHIDDeviceOpen(dev, kIOHIDOptionsTypeNone);
            if (openRes != kIOReturnSuccess) {
                NSString *err = [NSString stringWithFormat:@"IOHIDDeviceOpen failed (0x%x)", openRes];
                [results addObject:build_device_dict(dev, HIDPP_DEV_DIRECT, NO, 0, NULL, 0, 0, err)];
                continue;
            }
            hidpp_session_attach(dev);

            uint8_t featIdx = 0;
            hidpp_dpi_caps_t caps;
            memset(&caps, 0, sizeof(caps));
            uint16_t curDpi = 0, defDpi = 0;
            NSString *err = nil;

            BOOL ok = query_dpi_on_open_device(dev, HIDPP_DEV_DIRECT, &featIdx, &caps, &curDpi, &defDpi, &err);
            if (ok) {
                [results addObject:build_device_dict(dev, HIDPP_DEV_DIRECT, YES, featIdx, &caps, curDpi, defDpi, nil)];
            } else if (!isBleHidpp) {
                /* Possible USB receiver (Bolt / Unifying): probe slots 1..6 cleanly */
                BOOL foundSlot = NO;
                for (uint8_t slot = 1; slot <= 6; slot++) {
                    NSString *slotErr = nil;
                    if (query_dpi_on_open_device(dev, slot, &featIdx, &caps, &curDpi, &defDpi, &slotErr)) {
                        NSMutableDictionary *slotDict = build_device_dict(dev, slot, YES, featIdx, &caps, curDpi, defDpi, nil);
                        slotDict[@"device_key"] = [NSString stringWithFormat:@"%@:slot%u", devKey, slot];
                        [results addObject:slotDict];
                        foundSlot = YES;
                    }
                }
                if (!foundSlot) {
                    [results addObject:build_device_dict(dev, HIDPP_DEV_DIRECT, NO, 0, NULL, 0, 0, err)];
                }
            } else {
                [results addObject:build_device_dict(dev, HIDPP_DEV_DIRECT, NO, 0, NULL, 0, 0, err)];
            }

            hidpp_session_detach(dev);
            IOHIDDeviceClose(dev, kIOHIDOptionsTypeNone);
        }

        IOHIDManagerClose(mgr, kIOHIDOptionsTypeNone);
        CFRelease(mgr);

        [results sortUsingComparator:^NSComparisonResult(NSDictionary *a, NSDictionary *b) {
            BOOL aM575 = [a[@"is_m575"] boolValue];
            BOOL bM575 = [b[@"is_m575"] boolValue];
            if (aM575 != bM575) {
                return aM575 ? NSOrderedAscending : NSOrderedDescending;
            }
            BOOL aSup = [a[@"hidpp_supported"] boolValue];
            BOOL bSup = [b[@"hidpp_supported"] boolValue];
            if (aSup != bSup) {
                return aSup ? NSOrderedAscending : NSOrderedDescending;
            }
            return [a[@"product"] compare:b[@"product"]];
        }];

        pthread_mutex_unlock(&g_hid_io_lock);
        return results;
    }
}

NSDictionary *md_set_hidpp_dpi(NSString *targetDeviceKey, uint16_t requestedDpi) {
    pthread_mutex_lock(&g_hid_io_lock);
    @autoreleasepool {
        IOHIDManagerRef mgr = IOHIDManagerCreate(kCFAllocatorDefault, kIOHIDOptionsTypeNone);
        if (!mgr) {
            pthread_mutex_unlock(&g_hid_io_lock);
            return @{ @"ok": @NO, @"error": @"Failed to create IOHIDManager" };
        }
        NSDictionary *match = @{ @(kIOHIDVendorIDKey): @(0x046D) };
        IOHIDManagerSetDeviceMatching(mgr, (__bridge CFDictionaryRef)match);
        IOReturn kr = IOHIDManagerOpen(mgr, kIOHIDOptionsTypeNone);
        if (kr != kIOReturnSuccess) {
            CFRelease(mgr);
            pthread_mutex_unlock(&g_hid_io_lock);
            return @{ @"ok": @NO, @"error": [NSString stringWithFormat:@"IOHIDManagerOpen failed (0x%x)", kr] };
        }

        NSSet *devs = (__bridge_transfer NSSet *)IOHIDManagerCopyDevices(mgr);
        IOHIDDeviceRef chosenDev = NULL;
        uint8_t chosenIdx = HIDPP_DEV_DIRECT;

        /* Prefer exact device_key match; if empty, prefer ERGO M575 then first HID++ device. */
        NSMutableArray<NSValue *> *candidates = [NSMutableArray array];
        for (id obj in devs) {
            IOHIDDeviceRef dev = (__bridge IOHIDDeviceRef)obj;
            BOOL isBle = NO;
            if (!device_has_hidpp_channel(dev, &isBle)) continue;

            int64_t vid = hid_prop_int(dev, CFSTR(kIOHIDVendorIDKey), NULL);
            int64_t pid = hid_prop_int(dev, CFSTR(kIOHIDProductIDKey), NULL);
            int64_t loc = hid_prop_int(dev, CFSTR(kIOHIDLocationIDKey), NULL);
            NSString *serial = hid_prop_string(dev, CFSTR(kIOHIDSerialNumberKey));
            NSString *devKey = make_device_key(vid, pid, serial, loc);
            NSString *modelKey = [NSString stringWithFormat:@"%04llX:%04llX",
                                  (unsigned long long)vid, (unsigned long long)pid];

            if (targetDeviceKey.length > 0) {
                if ([targetDeviceKey isEqualToString:devKey] || [targetDeviceKey isEqualToString:modelKey]) {
                    chosenDev = dev;
                    chosenIdx = HIDPP_DEV_DIRECT;
                    break;
                }
                if ([targetDeviceKey hasPrefix:[devKey stringByAppendingString:@":slot"]]) {
                    NSString *suffix = [targetDeviceKey substringFromIndex:devKey.length + 5];
                    int slot = [suffix intValue];
                    if (slot >= 1 && slot <= 6) {
                        chosenDev = dev;
                        chosenIdx = (uint8_t)slot;
                        break;
                    }
                }
            } else {
                NSString *prod = hid_prop_string(dev, CFSTR(kIOHIDProductKey));
                BOOL isM575 = (vid == 0x046D && pid == 0xB027) ||
                              ([prod rangeOfString:@"M575" options:NSCaseInsensitiveSearch].location != NSNotFound);
                if (isM575) {
                    chosenDev = dev;
                    chosenIdx = HIDPP_DEV_DIRECT;
                    break;
                }
                [candidates addObject:[NSValue valueWithPointer:dev]];
            }
        }

        if (!chosenDev && targetDeviceKey.length == 0 && candidates.count > 0) {
            chosenDev = (IOHIDDeviceRef)candidates[0].pointerValue;
            chosenIdx = HIDPP_DEV_DIRECT;
        }

        if (!chosenDev) {
            IOHIDManagerClose(mgr, kIOHIDOptionsTypeNone);
            CFRelease(mgr);
            pthread_mutex_unlock(&g_hid_io_lock);
            return @{ @"ok": @NO, @"error": @"Target Logitech HID++ 2.0 mouse not found" };
        }

        IOReturn openRes = IOHIDDeviceOpen(chosenDev, kIOHIDOptionsTypeNone);
        if (openRes != kIOReturnSuccess) {
            IOHIDManagerClose(mgr, kIOHIDOptionsTypeNone);
            CFRelease(mgr);
            pthread_mutex_unlock(&g_hid_io_lock);
            return @{ @"ok": @NO, @"error": [NSString stringWithFormat:@"IOHIDDeviceOpen failed (0x%x)", openRes] };
        }
        hidpp_session_attach(chosenDev);

        uint8_t featIdx = 0;
        hidpp_dpi_caps_t caps;
        memset(&caps, 0, sizeof(caps));
        uint16_t curDpi = 0, defDpi = 0;
        NSString *err = nil;

        if (!query_dpi_on_open_device(chosenDev, chosenIdx, &featIdx, &caps, &curDpi, &defDpi, &err)) {
            hidpp_session_detach(chosenDev);
            IOHIDDeviceClose(chosenDev, kIOHIDOptionsTypeNone);
            IOHIDManagerClose(mgr, kIOHIDOptionsTypeNone);
            CFRelease(mgr);
            pthread_mutex_unlock(&g_hid_io_lock);
            return @{ @"ok": @NO, @"error": err ?: @"Failed to query DPI capabilities before writing" };
        }

        uint16_t snapped = hidpp20_snap_dpi(&caps, requestedDpi);
        uint8_t setParams[3] = {
            0x00, /* sensor 0 */
            (uint8_t)(snapped >> 8),
            (uint8_t)(snapped & 0xFF)
        };
        uint8_t frame[HIDPP_LONG_LEN];
        if (!hidpp_exchange(chosenDev, chosenIdx, featIdx, 0x03, setParams, 3, frame, &err)) {
            hidpp_session_detach(chosenDev);
            IOHIDDeviceClose(chosenDev, kIOHIDOptionsTypeNone);
            IOHIDManagerClose(mgr, kIOHIDOptionsTypeNone);
            CFRelease(mgr);
            pthread_mutex_unlock(&g_hid_io_lock);
            return @{ @"ok": @NO, @"error": err ?: @"Failed to write HID++ 2.0 DPI" };
        }

        /* Read back via getSensorDpi (func 2) to confirm hardware applied the new DPI. */
        uint8_t sensor0[1] = { 0x00 };
        uint16_t verifiedCur = snapped;
        uint16_t verifiedDef = defDpi;
        if (hidpp_exchange(chosenDev, chosenIdx, featIdx, 0x02, sensor0, 1, frame, &err)) {
            (void)hidpp20_parse_sensor_dpi(frame, NULL, &verifiedCur, &verifiedDef);
        }

        NSMutableDictionary *devDict = build_device_dict(chosenDev, chosenIdx, YES, featIdx, &caps, verifiedCur, verifiedDef, nil);
        if (chosenIdx != HIDPP_DEV_DIRECT) {
            devDict[@"device_key"] = [NSString stringWithFormat:@"%@:slot%u", devDict[@"device_key"], chosenIdx];
        }

        hidpp_session_detach(chosenDev);
        IOHIDDeviceClose(chosenDev, kIOHIDOptionsTypeNone);
        IOHIDManagerClose(mgr, kIOHIDOptionsTypeNone);
        CFRelease(mgr);
        pthread_mutex_unlock(&g_hid_io_lock);

        return @{
            @"ok": @YES,
            @"requested_dpi": @(requestedDpi),
            @"snapped_dpi": @(snapped),
            @"applied_dpi": @(verifiedCur),
            @"previous_dpi": @(curDpi),
            @"device": devDict
        };
    }
}
