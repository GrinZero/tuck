#import <Foundation/Foundation.h>
#import <IOKit/IOKitLib.h>
#import <IOKit/IOMessage.h>
#import <IOKit/hid/IOHIDManager.h>
#import <IOKit/hid/IOHIDDevice.h>
#import <IOKit/hidsystem/IOHIDLib.h>
#import <IOKit/pwr_mgt/IOPMLib.h>
#import <Security/Security.h>

#include "hidpp20.h"

#include <pthread.h>
#include <stdint.h>
#include <string.h>
#include <unistd.h>

/*
 * Lightweight, non-exclusive macOS IOKit HID++ 2.0 transport for Logitech mice.
 *
 * Safety guarantees:
 * - Always opens IOHIDDevice with kIOHIDOptionsTypeNone (never seizes devices).
 * - Opens only for the duration of one short bounded transaction (~20-80ms), then closes immediately.
 * - Background reconnect & system-wake monitor uses strictly read-only IORegistry notifications
 *   (IOServiceAddMatchingNotification) + IORegisterForSystemPower (immediately allowing sleep),
 *   never holding open HID handles and never touching CGEventTap.
 */

typedef void (*md_monitor_event_fn)(const char *kind, const char *message, const char *payload_json, void *ctx);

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

static inline NSNumber *md_json_bool(BOOL v) {
    return [NSNumber numberWithBool:v ? YES : NO];
}

static BOOL md_is_tcc_denied(IOReturn kr) {
    return (kr == kIOReturnNotPermitted || kr == kIOReturnNotPrivileged);
}

static NSString *md_io_return_hex(IOReturn kr) {
    return [NSString stringWithFormat:@"0x%08x", (uint32_t)kr];
}

static NSString *md_input_monitoring_access_string(IOHIDAccessType access) {
    switch (access) {
    case kIOHIDAccessTypeGranted:
        return @"granted";
    case kIOHIDAccessTypeDenied:
        return @"denied";
    default:
        return @"unknown";
    }
}

NSDictionary *md_app_identity_dict(void) {
    static NSDictionary *s_cachedIdentity = nil;
    static dispatch_once_t onceToken;
    dispatch_once(&onceToken, ^{
        @autoreleasepool {
            NSBundle *mainBundle = [NSBundle mainBundle];
            NSString *bundleID = mainBundle.bundleIdentifier ?: @"";
            NSString *bundlePath = mainBundle.bundlePath ?: @"";
            NSString *displayName = mainBundle.infoDictionary[@"CFBundleDisplayName"]
                ?: mainBundle.infoDictionary[@"CFBundleName"]
                ?: [[NSProcessInfo processInfo] processName]
                ?: @"Tuck";
            NSString *execPath = [[NSProcessInfo processInfo].arguments firstObject] ?: @"";
            BOOL isBundledApp = [bundlePath hasSuffix:@".app"] && bundleID.length > 0;

            NSString *signingMode = @"unsigned";
            NSString *signingID = @"";
            SecCodeRef selfCode = NULL;
            if (SecCodeCopySelf(kSecCSDefaultFlags, &selfCode) == errSecSuccess && selfCode != NULL) {
                CFDictionaryRef info = NULL;
                if (SecCodeCopySigningInformation(selfCode, kSecCSSigningInformation, &info) == errSecSuccess && info != NULL) {
                    NSDictionary *infoDict = (__bridge NSDictionary *)info;
                    NSString *ident = infoDict[(__bridge NSString *)kSecCodeInfoIdentifier];
                    if ([ident isKindOfClass:[NSString class]]) {
                        signingID = ident;
                    }
                    NSNumber *flagsNum = infoDict[(__bridge NSString *)kSecCodeInfoFlags];
                    uint32_t flags = flagsNum ? [flagsNum unsignedIntValue] : 0;
                    if ((flags & kSecCodeSignatureAdhoc) != 0) {
                        signingMode = @"adhoc";
                    } else if (signingID.length > 0) {
                        signingMode = @"signed";
                    }
                    CFRelease(info);
                }
                CFRelease(selfCode);
            }

            s_cachedIdentity = @{
                @"bundle_id": bundleID,
                @"bundle_name": displayName,
                @"bundle_path": bundlePath,
                @"executable_path": execPath,
                @"is_bundled_app": md_json_bool(isBundledApp),
                @"signing_mode": signingMode,
                @"signing_identifier": signingID
            };
        }
    });
    return s_cachedIdentity;
}

static pthread_mutex_t g_im_cache_lock = PTHREAD_MUTEX_INITIALIZER;
static CFAbsoluteTime g_im_access_cached_at = 0;
static IOHIDAccessType g_im_access_cached = kIOHIDAccessTypeUnknown;

static IOHIDAccessType md_cached_input_monitoring_access(BOOL forceRefresh) {
    CFAbsoluteTime now = CFAbsoluteTimeGetCurrent();
    pthread_mutex_lock(&g_im_cache_lock);
    if (!forceRefresh && g_im_access_cached_at > 0 && (now - g_im_access_cached_at) < 1.0) {
        IOHIDAccessType cached = g_im_access_cached;
        pthread_mutex_unlock(&g_im_cache_lock);
        return cached;
    }
    pthread_mutex_unlock(&g_im_cache_lock);
    IOHIDAccessType access = IOHIDCheckAccess(kIOHIDRequestTypeListenEvent);
    pthread_mutex_lock(&g_im_cache_lock);
    g_im_access_cached = access;
    g_im_access_cached_at = CFAbsoluteTimeGetCurrent();
    pthread_mutex_unlock(&g_im_cache_lock);
    return access;
}

NSDictionary *md_check_input_monitoring_status(void) {
    @autoreleasepool {
        IOHIDAccessType access = md_cached_input_monitoring_access(NO);
        return @{
            @"input_monitoring_access": md_input_monitoring_access_string(access),
            @"granted": md_json_bool(access == kIOHIDAccessTypeGranted),
            @"denied": md_json_bool(access == kIOHIDAccessTypeDenied),
            @"app_identity": md_app_identity_dict()
        };
    }
}

NSDictionary *md_request_input_monitoring_access(void) {
    @autoreleasepool {
        bool ok = IOHIDRequestAccess(kIOHIDRequestTypeListenEvent);
        IOHIDAccessType access = md_cached_input_monitoring_access(YES);
        return @{
            @"requested": md_json_bool(YES),
            @"granted": md_json_bool(ok || access == kIOHIDAccessTypeGranted),
            @"input_monitoring_access": md_input_monitoring_access_string(access),
            @"app_identity": md_app_identity_dict()
        };
    }
}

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
            *out_err = [NSString stringWithFormat:@"IOHIDDeviceSetReport failed (%@)", md_io_return_hex(kr)];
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

static NSString *reg_prop_string(io_service_t service, CFStringRef key) {
    CFTypeRef prop = IORegistryEntryCreateCFProperty(service, key, kCFAllocatorDefault, 0);
    if (!prop) return @"";
    NSString *out = @"";
    if (CFGetTypeID(prop) == CFStringGetTypeID()) {
        out = [(__bridge NSString *)prop copy];
    }
    CFRelease(prop);
    return out;
}

static int64_t reg_prop_int(io_service_t service, CFStringRef key, BOOL *found) {
    CFTypeRef prop = IORegistryEntryCreateCFProperty(service, key, kCFAllocatorDefault, 0);
    if (!prop) {
        if (found) *found = NO;
        return 0;
    }
    int64_t val = 0;
    BOOL ok = NO;
    if (CFGetTypeID(prop) == CFNumberGetTypeID()) {
        ok = CFNumberGetValue((CFNumberRef)prop, kCFNumberSInt64Type, &val);
    }
    CFRelease(prop);
    if (found) *found = ok;
    return ok ? val : 0;
}

static BOOL usage_pairs_has_hidpp(CFTypeRef pairsRef, BOOL *out_is_ble_hidpp) {
    if (!pairsRef || CFGetTypeID(pairsRef) != CFArrayGetTypeID()) {
        return NO;
    }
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
    return NO;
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
    return usage_pairs_has_hidpp(pairsRef, out_is_ble_hidpp);
}

static BOOL registry_service_has_hidpp_channel(io_service_t service, BOOL *out_is_ble_hidpp) {
    if (out_is_ble_hidpp) *out_is_ble_hidpp = NO;
    int64_t maxOut = reg_prop_int(service, CFSTR(kIOHIDMaxOutputReportSizeKey), NULL);
    int64_t maxIn = reg_prop_int(service, CFSTR(kIOHIDMaxInputReportSizeKey), NULL);
    if (maxOut < HIDPP_LONG_LEN && maxIn < HIDPP_LONG_LEN) {
        return NO;
    }
    int64_t primaryUP = reg_prop_int(service, CFSTR(kIOHIDPrimaryUsagePageKey), NULL);
    if (primaryUP == 0xFF43) {
        if (out_is_ble_hidpp) *out_is_ble_hidpp = YES;
        return YES;
    }
    if (primaryUP == 0xFF00) {
        return YES;
    }
    CFTypeRef pairsRef = IORegistryEntryCreateCFProperty(service, CFSTR(kIOHIDDeviceUsagePairsKey), kCFAllocatorDefault, 0);
    BOOL ok = usage_pairs_has_hidpp(pairsRef, out_is_ble_hidpp);
    if (pairsRef) {
        CFRelease(pairsRef);
    }
    return ok;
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

/* Immutable HID++ 2.0 capability cache strictly for direct devices (dev_idx == HIDPP_DEV_DIRECT).
 * Receiver slots (dev_idx 1..6) intentionally bypass this cache because swapping a different mouse
 * onto the same Unifying/Bolt receiver slot keeps the receiver IOHIDDeviceRef identical.
 * Guarded by g_caps_cache_lock and cleared on HID hotplug/unplug and system wake. */
typedef struct {
    char key[256];
    uint8_t feat_idx;
    uint8_t feat_ver;
    bool onboard_profiles;
    hidpp_dpi_caps_t caps;
    uint16_t default_dpi;
    uint16_t last_known_dpi;
    bool valid;
} md_dpi_caps_cache_entry_t;

#define MD_DPI_CAPS_CACHE_MAX 16
static pthread_mutex_t g_caps_cache_lock = PTHREAD_MUTEX_INITIALIZER;
static md_dpi_caps_cache_entry_t g_dpi_caps_cache[MD_DPI_CAPS_CACHE_MAX];

static BOOL md_make_caps_cache_key(IOHIDDeviceRef dev, uint8_t dev_idx, char *out, size_t out_sz) {
    if (dev_idx != HIDPP_DEV_DIRECT) {
        if (out && out_sz > 0) out[0] = '\0';
        return NO;
    }
    int64_t vid = hid_prop_int(dev, CFSTR(kIOHIDVendorIDKey), NULL);
    int64_t pid = hid_prop_int(dev, CFSTR(kIOHIDProductIDKey), NULL);
    int64_t loc = hid_prop_int(dev, CFSTR(kIOHIDLocationIDKey), NULL);
    NSString *serial = hid_prop_string(dev, CFSTR(kIOHIDSerialNumberKey));
    NSString *product = hid_prop_string(dev, CFSTR(kIOHIDProductKey)) ?: @"";
    NSString *transport = hid_prop_string(dev, CFSTR(kIOHIDTransportKey)) ?: @"";
    NSString *dk = make_device_key(vid, pid, serial, loc);
    snprintf(out, out_sz, "%s|%s|%s#%u",
             dk.UTF8String ?: "",
             product.UTF8String ?: "",
             transport.UTF8String ?: "",
             (unsigned)dev_idx);
    return YES;
}

static BOOL md_caps_cache_copy(const char *key, md_dpi_caps_cache_entry_t *out) {
    if (!key || key[0] == '\0') return NO;
    pthread_mutex_lock(&g_caps_cache_lock);
    for (int i = 0; i < MD_DPI_CAPS_CACHE_MAX; i++) {
        if (g_dpi_caps_cache[i].valid && strcmp(g_dpi_caps_cache[i].key, key) == 0) {
            if (out) *out = g_dpi_caps_cache[i];
            pthread_mutex_unlock(&g_caps_cache_lock);
            return YES;
        }
    }
    pthread_mutex_unlock(&g_caps_cache_lock);
    return NO;
}

static void md_caps_cache_store(
    const char *key,
    uint8_t feat_idx,
    uint8_t feat_ver,
    bool onboard_profiles,
    const hidpp_dpi_caps_t *caps,
    uint16_t default_dpi,
    uint16_t cur_dpi
) {
    if (!key || key[0] == '\0' || !hidpp20_caps_valid(caps)) return;
    pthread_mutex_lock(&g_caps_cache_lock);
    md_dpi_caps_cache_entry_t *slot = NULL;
    for (int i = 0; i < MD_DPI_CAPS_CACHE_MAX; i++) {
        if (g_dpi_caps_cache[i].valid && strcmp(g_dpi_caps_cache[i].key, key) == 0) {
            slot = &g_dpi_caps_cache[i];
            break;
        }
    }
    if (!slot) {
        for (int i = 0; i < MD_DPI_CAPS_CACHE_MAX; i++) {
            if (!g_dpi_caps_cache[i].valid) {
                slot = &g_dpi_caps_cache[i];
                break;
            }
        }
    }
    if (!slot) {
        slot = &g_dpi_caps_cache[0];
    }
    snprintf(slot->key, sizeof(slot->key), "%s", key);
    slot->feat_idx = feat_idx;
    slot->feat_ver = feat_ver;
    slot->onboard_profiles = onboard_profiles;
    slot->caps = *caps;
    slot->default_dpi = default_dpi;
    slot->last_known_dpi = cur_dpi;
    slot->valid = true;
    pthread_mutex_unlock(&g_caps_cache_lock);
}

static void md_caps_cache_evict(const char *key) {
    if (!key || key[0] == '\0') return;
    pthread_mutex_lock(&g_caps_cache_lock);
    for (int i = 0; i < MD_DPI_CAPS_CACHE_MAX; i++) {
        if (g_dpi_caps_cache[i].valid && strcmp(g_dpi_caps_cache[i].key, key) == 0) {
            g_dpi_caps_cache[i].valid = false;
        }
    }
    pthread_mutex_unlock(&g_caps_cache_lock);
}

static void md_caps_cache_clear_all(void) {
    pthread_mutex_lock(&g_caps_cache_lock);
    for (int i = 0; i < MD_DPI_CAPS_CACHE_MAX; i++) {
        g_dpi_caps_cache[i].valid = false;
    }
    pthread_mutex_unlock(&g_caps_cache_lock);
}

/* Finalizes direct-device capability cache state after a DPI write attempt:
 * ONLY updates cache when readback verification succeeded and caps are valid;
 * otherwise explicitly evicts the entry so failed re-probes never poison cache. */
static void md_caps_cache_finalize_write(
    BOOL allow_cache,
    const char *cache_key,
    BOOL readback_verified,
    uint8_t feat_idx,
    uint8_t feat_ver,
    bool onboard_profiles,
    const hidpp_dpi_caps_t *caps,
    uint16_t default_dpi,
    uint16_t current_dpi
) {
    if (!allow_cache || !cache_key || cache_key[0] == '\0') {
        return;
    }
    if (readback_verified && hidpp20_caps_valid(caps)) {
        md_caps_cache_store(cache_key, feat_idx, feat_ver, onboard_profiles, caps, default_dpi, current_dpi);
    } else {
        md_caps_cache_evict(cache_key);
    }
}

typedef struct {
    BOOL (*reprobe)(void *ctx, uint8_t *feat_idx, uint8_t *feat_ver, BOOL *onboard_profiles,
                    hidpp_dpi_caps_t *caps, uint16_t *cur_dpi, uint16_t *def_dpi);
    BOOL (*write_and_readback)(void *ctx, uint8_t feat_idx, uint16_t snapped,
                               BOOL *out_readback_parsed, uint16_t *out_verified_cur, uint16_t *out_verified_def);
    void *ctx;
} md_dpi_retry_ops_t;

/* Shared mismatch-retry state machine (used both by md_set_hidpp_dpi and native self-test):
 * - Evicts stale cache entry immediately.
 * - Resets readbackParsed/readbackVerified BEFORE re-probing.
 * - Probes into isolated temporary structs so partial/failed hidpp20_parse_dpi_list memset
 *   can never zero or corrupt caller caps.
 * - Commits retry state & cache ONLY when re-probe + write + readback verification ALL succeed. */
static BOOL md_retry_set_dpi_after_mismatch(
    const char *cache_key,
    uint16_t requested_dpi,
    uint8_t *io_feat_idx,
    uint8_t *io_feat_ver,
    BOOL *io_onboard_profiles,
    hidpp_dpi_caps_t *io_caps,
    uint16_t *io_cur_dpi,
    uint16_t *io_def_dpi,
    uint16_t *io_snapped,
    BOOL *io_readback_parsed,
    uint16_t *io_verified_cur,
    uint16_t *io_verified_def,
    const md_dpi_retry_ops_t *ops
) {
    md_caps_cache_evict(cache_key);
    /* Reset prior mismatched readback state BEFORE re-probing so failed re-probe never reuses it. */
    *io_readback_parsed = NO;
    *io_verified_cur = 0;

    uint8_t retryFeatIdx = 0;
    uint8_t retryFeatVer = 0;
    BOOL retryOnboard = NO;
    hidpp_dpi_caps_t retryCaps;
    memset(&retryCaps, 0, sizeof(retryCaps));
    uint16_t retryCur = 0;
    uint16_t retryDef = 0;

    if (!ops || !ops->reprobe || !ops->write_and_readback) {
        return NO;
    }
    if (!ops->reprobe(ops->ctx, &retryFeatIdx, &retryFeatVer, &retryOnboard, &retryCaps, &retryCur, &retryDef) ||
        !hidpp20_caps_valid(&retryCaps)) {
        return NO;
    }

    *io_feat_idx = retryFeatIdx;
    *io_feat_ver = retryFeatVer;
    *io_onboard_profiles = retryOnboard;
    *io_caps = retryCaps;
    *io_cur_dpi = retryCur;
    *io_def_dpi = retryDef;
    *io_snapped = hidpp20_snap_dpi(&retryCaps, requested_dpi);
    *io_verified_def = retryDef;

    BOOL rbParsed = NO;
    uint16_t vCur = 0;
    uint16_t vDef = retryDef;
    if (!ops->write_and_readback(ops->ctx, retryFeatIdx, *io_snapped, &rbParsed, &vCur, &vDef)) {
        *io_readback_parsed = NO;
        *io_verified_cur = 0;
        return NO;
    }
    *io_readback_parsed = rbParsed;
    *io_verified_cur = vCur;
    *io_verified_def = vDef;
    return rbParsed && (vCur == *io_snapped);
}

static BOOL query_dpi_on_open_device(
    IOHIDDeviceRef dev,
    uint8_t dev_idx,
    uint8_t *out_feat_idx,
    uint8_t *out_feat_ver,
    BOOL *out_onboard_profiles,
    hidpp_dpi_caps_t *out_caps,
    uint16_t *out_current_dpi,
    uint16_t *out_default_dpi,
    NSString **out_err
) {
    if (out_feat_ver) *out_feat_ver = 0;
    if (out_onboard_profiles) *out_onboard_profiles = NO;

    char cacheKey[256];
    BOOL allowCache = md_make_caps_cache_key(dev, dev_idx, cacheKey, sizeof(cacheKey));
    uint8_t frame[HIDPP_LONG_LEN];
    uint8_t sensor0[1] = { 0x00 };

    /* Fast path (direct devices only): reuse cached immutable feature index/version/DPI caps &
     * onboard-profiles flag, issuing only 1 HID++ getSensorDpi exchange instead of 5 (~4x faster BLE reads). */
    md_dpi_caps_cache_entry_t cached;
    if (allowCache && md_caps_cache_copy(cacheKey, &cached)) {
        NSString *fastErr = nil;
        uint16_t curDpi = 0;
        uint16_t defDpi = cached.default_dpi;
        if (hidpp_exchange(dev, dev_idx, cached.feat_idx, 0x02, sensor0, 1, frame, &fastErr) &&
            hidpp20_parse_sensor_dpi(frame, NULL, &curDpi, &defDpi)) {
            if (out_feat_idx) *out_feat_idx = cached.feat_idx;
            if (out_feat_ver) *out_feat_ver = cached.feat_ver;
            if (out_onboard_profiles) *out_onboard_profiles = cached.onboard_profiles ? YES : NO;
            if (out_caps) *out_caps = cached.caps;
            if (out_current_dpi) *out_current_dpi = curDpi;
            if (out_default_dpi) *out_default_dpi = defDpi;
            md_caps_cache_store(cacheKey, cached.feat_idx, cached.feat_ver, cached.onboard_profiles,
                                &cached.caps, defDpi > 0 ? defDpi : cached.default_dpi, curDpi);
            return YES;
        }
        md_caps_cache_evict(cacheKey);
    }

    uint8_t feat_req[2] = {
        (uint8_t)(HIDPP_FEATURE_ADJ_DPI >> 8),
        (uint8_t)(HIDPP_FEATURE_ADJ_DPI & 0xFF)
    };
    if (!hidpp_exchange(dev, dev_idx, 0x00, 0x00, feat_req, 2, frame, out_err)) {
        return NO;
    }
    uint8_t dpi_feat_idx = frame[4];
    uint8_t dpi_feat_ver = frame[6];
    if (dpi_feat_idx == 0) {
        if (out_err) *out_err = @"Device does not expose HID++ 2.0 Adjustable DPI (0x2201)";
        return NO;
    }
    if (out_feat_idx) *out_feat_idx = dpi_feat_idx;
    if (out_feat_ver) *out_feat_ver = dpi_feat_ver;

    /* getSensorCount (func 0) */
    if (!hidpp_exchange(dev, dev_idx, dpi_feat_idx, 0x00, NULL, 0, frame, out_err)) {
        return NO;
    }
    if (frame[4] == 0) {
        if (out_err) *out_err = @"Mouse reports 0 DPI sensors";
        return NO;
    }

    /* getSensorDpiList (func 1, sensor 0) */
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

    /* Strictly read-only capability check: does the mouse expose 0x8100 Onboard Profiles? */
    BOOL hasOnboard = NO;
    if (out_onboard_profiles) {
        uint8_t ob_req[2] = {
            (uint8_t)(HIDPP_FEATURE_ONBOARD_PROFILES >> 8),
            (uint8_t)(HIDPP_FEATURE_ONBOARD_PROFILES & 0xFF)
        };
        uint8_t ob_frame[HIDPP_LONG_LEN];
        NSString *ignoredErr = nil;
        if (hidpp_exchange_once(dev, dev_idx, 0x00, 0x00, HIDPP_SW_ID_DEFAULT, ob_req, 2, 0.35, ob_frame, &ignoredErr)) {
            hasOnboard = (ob_frame[4] != 0);
            *out_onboard_profiles = hasOnboard;
        }
    }

    if (allowCache && out_caps) {
        md_caps_cache_store(
            cacheKey, dpi_feat_idx, dpi_feat_ver, hasOnboard ? true : false, out_caps,
            out_default_dpi ? *out_default_dpi : 0,
            out_current_dpi ? *out_current_dpi : 0
        );
    }

    return YES;
}

static NSMutableDictionary *build_device_dict_fields(
    NSString *product,
    NSString *manufacturer,
    NSString *transport,
    NSString *serial,
    int64_t vid,
    int64_t pid,
    int64_t locationID,
    BOOL hasBattery,
    int64_t battery,
    uint8_t dev_idx,
    BOOL supported,
    uint8_t feat_idx,
    uint8_t feat_ver,
    BOOL onboard_profiles,
    const hidpp_dpi_caps_t *caps,
    uint16_t current_dpi,
    uint16_t default_dpi,
    BOOL perm_denied,
    IOReturn io_ret,
    NSString *err_msg
) {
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
        @"is_m575": md_json_bool(isM575),
        @"device_index": @(dev_idx),
        @"hidpp_supported": md_json_bool(supported),
        @"feature_index": @(feat_idx),
        @"dpi_feature_version": @(feat_ver),
        @"onboard_profiles_supported": md_json_bool(onboard_profiles),
        @"current_dpi": @(supported ? current_dpi : 0),
        @"default_dpi": @(supported ? default_dpi : 0),
        @"is_range": md_json_bool(supported && caps && caps->is_range),
        @"min_dpi": @(supported && caps ? caps->min_dpi : 0),
        @"max_dpi": @(supported && caps ? caps->max_dpi : 0),
        @"step": @(supported && caps ? caps->step : 0),
        @"discrete_dpis": discreteArr,
        @"permission_denied": md_json_bool(perm_denied)
    }];
    if (hasBattery && battery >= 0) {
        d[@"battery_percent"] = @(battery);
    }
    if (io_ret != kIOReturnSuccess) {
        d[@"io_return"] = @(io_ret);
        d[@"io_return_hex"] = md_io_return_hex(io_ret);
    }
    if (err_msg.length > 0) {
        d[@"error"] = err_msg;
    }
    return d;
}

static NSMutableDictionary *build_device_dict(
    IOHIDDeviceRef dev,
    uint8_t dev_idx,
    BOOL supported,
    uint8_t feat_idx,
    uint8_t feat_ver,
    BOOL onboard_profiles,
    const hidpp_dpi_caps_t *caps,
    uint16_t current_dpi,
    uint16_t default_dpi,
    BOOL perm_denied,
    IOReturn io_ret,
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

    return build_device_dict_fields(
        product, manufacturer, transport, serial,
        vid, pid, locationID, hasBattery, battery,
        dev_idx, supported, feat_idx, feat_ver, onboard_profiles,
        caps, current_dpi, default_dpi, perm_denied, io_ret, err_msg
    );
}

/*
 * Strictly read-only IORegistry scan for Logitech HID++ 2.0 devices.
 * Works even when TCC denies IOHIDManagerOpen / IOHIDDeviceOpen so Tuck can
 * distinguish "ERGO M575 is connected but blocked by Input Monitoring TCC"
 * from "No mouse connected".
 */
static NSMutableArray<NSDictionary *> *probe_logitech_hidpp_readonly(BOOL permDenied, IOReturn ioRet, NSString *errMsg) {
    NSMutableArray<NSDictionary *> *out = [NSMutableArray array];
    NSMutableSet<NSString *> *seenKeys = [NSMutableSet set];

    io_iterator_t iter = 0;
    CFMutableDictionaryRef matching = IOServiceMatching("IOHIDDevice");
    if (!matching) {
        return out;
    }
    if (IOServiceGetMatchingServices(kIOMainPortDefault, matching, &iter) != KERN_SUCCESS) {
        return out;
    }

    io_service_t svc = 0;
    while ((svc = IOIteratorNext(iter)) != 0) {
        int64_t vid = reg_prop_int(svc, CFSTR(kIOHIDVendorIDKey), NULL);
        if (vid != 0x046D) {
            IOObjectRelease(svc);
            continue;
        }
        BOOL isBle = NO;
        if (!registry_service_has_hidpp_channel(svc, &isBle)) {
            IOObjectRelease(svc);
            continue;
        }
        int64_t pid = reg_prop_int(svc, CFSTR(kIOHIDProductIDKey), NULL);
        int64_t loc = reg_prop_int(svc, CFSTR(kIOHIDLocationIDKey), NULL);
        NSString *serial = reg_prop_string(svc, CFSTR(kIOHIDSerialNumberKey));
        NSString *devKey = make_device_key(vid, pid, serial, loc);
        if ([seenKeys containsObject:devKey]) {
            IOObjectRelease(svc);
            continue;
        }
        [seenKeys addObject:devKey];

        NSString *product = reg_prop_string(svc, CFSTR(kIOHIDProductKey));
        NSString *manufacturer = reg_prop_string(svc, CFSTR(kIOHIDManufacturerKey));
        NSString *transport = reg_prop_string(svc, CFSTR(kIOHIDTransportKey));
        BOOL hasBattery = NO;
        int64_t battery = reg_prop_int(svc, CFSTR("BatteryPercent"), &hasBattery);
        IOObjectRelease(svc);

        NSMutableDictionary *d = build_device_dict_fields(
            product, manufacturer, transport, serial,
            vid, pid, loc, hasBattery, battery,
            HIDPP_DEV_DIRECT, NO, 0, 0, NO, NULL, 0, 0,
            permDenied, ioRet, errMsg
        );
        d[@"read_only_fallback"] = md_json_bool(YES);
        [out addObject:d];
    }
    IOObjectRelease(iter);
    return out;
}

static void sort_device_results(NSMutableArray<NSDictionary *> *results) {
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
}

NSDictionary *md_list_hidpp_devices_result(void) {
    pthread_mutex_lock(&g_hid_io_lock);
    IOHIDManagerRef mgr = NULL;
    BOOL mgrOpen = NO;
    @autoreleasepool {
        @try {
            NSMutableArray<NSDictionary *> *results = [NSMutableArray array];
            NSMutableSet<NSString *> *seenKeys = [NSMutableSet set];
            IOHIDAccessType access = md_cached_input_monitoring_access(YES);
            NSString *accessStr = md_input_monitoring_access_string(access);
            NSDictionary *appIdentity = md_app_identity_dict();

            mgr = IOHIDManagerCreate(kCFAllocatorDefault, kIOHIDOptionsTypeNone);
            if (!mgr) {
                return @{
                    @"devices": @[],
                    @"permission_denied": @NO,
                    @"input_monitoring_access": accessStr,
                    @"error": @"Failed to create IOHIDManager",
                    @"app_identity": appIdentity
                };
            }
            NSDictionary *match = @{ @(kIOHIDVendorIDKey): @(0x046D) };
            IOHIDManagerSetDeviceMatching(mgr, (__bridge CFDictionaryRef)match);
            IOReturn kr = IOHIDManagerOpen(mgr, kIOHIDOptionsTypeNone);
            if (kr != kIOReturnSuccess) {
                BOOL permDenied = md_is_tcc_denied(kr) || (access == kIOHIDAccessTypeDenied);
                NSString *errMsg = permDenied
                    ? [NSString stringWithFormat:@"IOHIDManagerOpen denied by macOS Input Monitoring TCC (%@)", md_io_return_hex(kr)]
                    : [NSString stringWithFormat:@"IOHIDManagerOpen failed (%@)", md_io_return_hex(kr)];
                NSMutableArray<NSDictionary *> *roDevs = probe_logitech_hidpp_readonly(permDenied, kr, errMsg);
                sort_device_results(roDevs);

                NSMutableDictionary *resp = [NSMutableDictionary dictionaryWithDictionary:@{
                    @"devices": roDevs,
                    @"permission_denied": md_json_bool(permDenied),
                    @"input_monitoring_access": accessStr,
                    @"io_return": @(kr),
                    @"io_return_hex": md_io_return_hex(kr),
                    @"error": errMsg,
                    @"app_identity": appIdentity
                }];
                if (permDenied) {
                    resp[@"permission_kind"] = @"input_monitoring";
                }
                return resp;
            }
            mgrOpen = YES;

            BOOL anyPermDenied = NO;
            IOReturn firstPermRet = kIOReturnSuccess;
            NSString *firstPermErr = nil;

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
                    BOOL devPermDenied = md_is_tcc_denied(openRes);
                    NSString *err = devPermDenied
                        ? [NSString stringWithFormat:@"IOHIDDeviceOpen denied by macOS Input Monitoring TCC (%@)", md_io_return_hex(openRes)]
                        : [NSString stringWithFormat:@"IOHIDDeviceOpen failed (%@)", md_io_return_hex(openRes)];
                    if (devPermDenied && !anyPermDenied) {
                        anyPermDenied = YES;
                        firstPermRet = openRes;
                        firstPermErr = err;
                    }
                    [results addObject:build_device_dict(dev, HIDPP_DEV_DIRECT, NO, 0, 0, NO, NULL, 0, 0, devPermDenied, openRes, err)];
                    continue;
                }
                hidpp_session_attach(dev);

                uint8_t featIdx = 0;
                uint8_t featVer = 0;
                BOOL onboardProfiles = NO;
                hidpp_dpi_caps_t caps;
                memset(&caps, 0, sizeof(caps));
                uint16_t curDpi = 0, defDpi = 0;
                NSString *err = nil;

                BOOL ok = query_dpi_on_open_device(dev, HIDPP_DEV_DIRECT, &featIdx, &featVer, &onboardProfiles, &caps, &curDpi, &defDpi, &err);
                if (ok) {
                    [results addObject:build_device_dict(dev, HIDPP_DEV_DIRECT, YES, featIdx, featVer, onboardProfiles, &caps, curDpi, defDpi, NO, kIOReturnSuccess, nil)];
                } else if (!isBleHidpp) {
                    /* Possible USB receiver (Bolt / Unifying): probe slots 1..6 cleanly */
                    BOOL foundSlot = NO;
                    for (uint8_t slot = 1; slot <= 6; slot++) {
                        NSString *slotErr = nil;
                        uint8_t slotVer = 0;
                        BOOL slotOB = NO;
                        if (query_dpi_on_open_device(dev, slot, &featIdx, &slotVer, &slotOB, &caps, &curDpi, &defDpi, &slotErr)) {
                            NSMutableDictionary *slotDict = build_device_dict(dev, slot, YES, featIdx, slotVer, slotOB, &caps, curDpi, defDpi, NO, kIOReturnSuccess, nil);
                            slotDict[@"device_key"] = [NSString stringWithFormat:@"%@:slot%u", devKey, slot];
                            [results addObject:slotDict];
                            foundSlot = YES;
                        }
                    }
                    if (!foundSlot) {
                        [results addObject:build_device_dict(dev, HIDPP_DEV_DIRECT, NO, 0, 0, NO, NULL, 0, 0, NO, kIOReturnSuccess, err)];
                    }
                } else {
                    [results addObject:build_device_dict(dev, HIDPP_DEV_DIRECT, NO, 0, 0, NO, NULL, 0, 0, NO, kIOReturnSuccess, err)];
                }

                hidpp_session_detach(dev);
                IOHIDDeviceClose(dev, kIOHIDOptionsTypeNone);
            }

            /*
             * On newer macOS versions, IOHIDManagerOpen may succeed while IOHIDManagerCopyDevices
             * returns an empty set when TCC Input Monitoring (ListenEvent) is not granted.
             * Cross-check read-only IORegistry so we never misreport TCC denial as "no device".
             */
            if (results.count == 0 && access != kIOHIDAccessTypeGranted) {
                NSString *roErr = @"IOHIDDeviceOpen blocked by macOS Input Monitoring TCC";
                NSMutableArray<NSDictionary *> *roDevs = probe_logitech_hidpp_readonly(YES, kIOReturnNotPermitted, roErr);
                if (roDevs.count > 0 || access == kIOHIDAccessTypeDenied) {
                    anyPermDenied = YES;
                    firstPermRet = kIOReturnNotPermitted;
                    firstPermErr = roErr;
                    [results addObjectsFromArray:roDevs];
                }
            }

            sort_device_results(results);

            NSMutableDictionary *resp = [NSMutableDictionary dictionaryWithDictionary:@{
                @"devices": results,
                @"permission_denied": md_json_bool(anyPermDenied),
                @"input_monitoring_access": accessStr,
                @"app_identity": appIdentity
            }];
            if (anyPermDenied) {
                resp[@"permission_kind"] = @"input_monitoring";
                resp[@"io_return"] = @(firstPermRet);
                resp[@"io_return_hex"] = md_io_return_hex(firstPermRet);
                if (firstPermErr.length > 0) {
                    resp[@"error"] = firstPermErr;
                }
            }
            return resp;
        } @catch (NSException *ex) {
            return @{
                @"devices": @[],
                @"permission_denied": @NO,
                @"error": ex.reason ?: @"HID enumeration exception"
            };
        } @finally {
            if (mgr) {
                if (mgrOpen) {
                    IOHIDManagerClose(mgr, kIOHIDOptionsTypeNone);
                }
                CFRelease(mgr);
            }
            pthread_mutex_unlock(&g_hid_io_lock);
        }
    }
}

typedef struct {
    IOHIDDeviceRef dev;
    uint8_t dev_idx;
    NSString * __strong *err;
    NSString * __strong *rb_err;
} md_live_retry_ctx_t;

static BOOL md_live_retry_reprobe(
    void *ctx,
    uint8_t *feat_idx,
    uint8_t *feat_ver,
    BOOL *onboard_profiles,
    hidpp_dpi_caps_t *caps,
    uint16_t *cur_dpi,
    uint16_t *def_dpi
) {
    md_live_retry_ctx_t *r = (md_live_retry_ctx_t *)ctx;
    NSString *localErr = nil;
    BOOL ok = query_dpi_on_open_device(r->dev, r->dev_idx, feat_idx, feat_ver, onboard_profiles, caps, cur_dpi, def_dpi, &localErr);
    if (localErr && r->err) {
        *(r->err) = localErr;
    }
    return ok;
}

static BOOL md_live_retry_write_and_readback(
    void *ctx,
    uint8_t feat_idx,
    uint16_t snapped,
    BOOL *out_readback_parsed,
    uint16_t *out_verified_cur,
    uint16_t *out_verified_def
) {
    md_live_retry_ctx_t *r = (md_live_retry_ctx_t *)ctx;
    uint8_t setParams[3] = {
        0x00,
        (uint8_t)(snapped >> 8),
        (uint8_t)(snapped & 0xFF)
    };
    uint8_t frame[HIDPP_LONG_LEN];
    NSString *writeErr = nil;
    if (!hidpp_exchange(r->dev, r->dev_idx, feat_idx, 0x03, setParams, 3, frame, &writeErr)) {
        if (writeErr && r->err) {
            *(r->err) = writeErr;
        }
        return NO;
    }
    uint8_t sensor0[1] = { 0x00 };
    BOOL rbParsed = NO;
    uint16_t vCur = 0;
    uint16_t vDef = *out_verified_def;
    for (int rbTry = 0; rbTry < 2; rbTry++) {
        if (rbTry > 0) usleep(40000);
        NSString *localRbErr = nil;
        if (hidpp_exchange(r->dev, r->dev_idx, feat_idx, 0x02, sensor0, 1, frame, &localRbErr) &&
            hidpp20_parse_sensor_dpi(frame, NULL, &vCur, &vDef)) {
            rbParsed = YES;
            if (vCur == snapped) break;
        }
        if (localRbErr && r->rb_err) {
            *(r->rb_err) = localRbErr;
        }
    }
    *out_readback_parsed = rbParsed;
    *out_verified_cur = vCur;
    *out_verified_def = vDef;
    return YES;
}

NSDictionary *md_set_hidpp_dpi(NSString *targetDeviceKey, uint16_t requestedDpi) {
    pthread_mutex_lock(&g_hid_io_lock);
    IOHIDManagerRef mgr = NULL;
    BOOL mgrOpen = NO;
    CFSetRef devsSet = NULL;
    IOHIDDeviceRef chosenDev = NULL;
    IOHIDDeviceRef fallbackDev = NULL;
    BOOL devOpen = NO;
    BOOL sessionAttached = NO;
    @autoreleasepool {
        @try {
            IOHIDAccessType access = md_cached_input_monitoring_access(YES);
            NSString *accessStr = md_input_monitoring_access_string(access);
            NSDictionary *appIdentity = md_app_identity_dict();

            mgr = IOHIDManagerCreate(kCFAllocatorDefault, kIOHIDOptionsTypeNone);
            if (!mgr) {
                return @{
                    @"ok": @NO,
                    @"readback_verified": @NO,
                    @"permission_denied": @NO,
                    @"input_monitoring_access": accessStr,
                    @"error": @"Failed to create IOHIDManager",
                    @"app_identity": appIdentity
                };
            }
            NSDictionary *match = @{ @(kIOHIDVendorIDKey): @(0x046D) };
            IOHIDManagerSetDeviceMatching(mgr, (__bridge CFDictionaryRef)match);
            IOReturn kr = IOHIDManagerOpen(mgr, kIOHIDOptionsTypeNone);
            if (kr != kIOReturnSuccess) {
                BOOL permDenied = md_is_tcc_denied(kr) || (access == kIOHIDAccessTypeDenied);
                NSString *errMsg = permDenied
                    ? [NSString stringWithFormat:@"IOHIDManagerOpen denied by macOS Input Monitoring TCC (%@)", md_io_return_hex(kr)]
                    : [NSString stringWithFormat:@"IOHIDManagerOpen failed (%@)", md_io_return_hex(kr)];
                NSMutableDictionary *errResp = [NSMutableDictionary dictionaryWithDictionary:@{
                    @"ok": @NO,
                    @"readback_verified": @NO,
                    @"permission_denied": md_json_bool(permDenied),
                    @"input_monitoring_access": accessStr,
                    @"io_return": @(kr),
                    @"io_return_hex": md_io_return_hex(kr),
                    @"error": errMsg,
                    @"app_identity": appIdentity
                }];
                if (permDenied) {
                    errResp[@"permission_kind"] = @"input_monitoring";
                }
                return errResp;
            }
            mgrOpen = YES;

            /* Hold explicit CFSetRef lifetime until CFRetain(chosenDev/fallbackDev) completes (immune to ARC -O2 early release). */
            devsSet = IOHIDManagerCopyDevices(mgr);
            uint8_t chosenIdx = HIDPP_DEV_DIRECT;

            /* Prefer exact device_key match; if empty, prefer ERGO M575 then first retained HID++ device. */
            if (devsSet) {
                CFIndex devCount = CFSetGetCount(devsSet);
                if (devCount > 0) {
                    const void **devVals = (const void **)calloc((size_t)devCount, sizeof(void *));
                    if (devVals) {
                        CFSetGetValues(devsSet, devVals);
                        for (CFIndex i = 0; i < devCount; i++) {
                            IOHIDDeviceRef dev = (IOHIDDeviceRef)devVals[i];
                            if (!dev) continue;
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
                                    chosenDev = (IOHIDDeviceRef)CFRetain(dev);
                                    chosenIdx = HIDPP_DEV_DIRECT;
                                    break;
                                }
                                if ([targetDeviceKey hasPrefix:[devKey stringByAppendingString:@":slot"]]) {
                                    NSString *suffix = [targetDeviceKey substringFromIndex:devKey.length + 5];
                                    int slot = [suffix intValue];
                                    if (slot >= 1 && slot <= 6) {
                                        chosenDev = (IOHIDDeviceRef)CFRetain(dev);
                                        chosenIdx = (uint8_t)slot;
                                        break;
                                    }
                                }
                            } else {
                                NSString *prod = hid_prop_string(dev, CFSTR(kIOHIDProductKey));
                                BOOL isM575 = (vid == 0x046D && pid == 0xB027) ||
                                              ([prod rangeOfString:@"M575" options:NSCaseInsensitiveSearch].location != NSNotFound);
                                if (isM575) {
                                    chosenDev = (IOHIDDeviceRef)CFRetain(dev);
                                    chosenIdx = HIDPP_DEV_DIRECT;
                                    break;
                                }
                                if (!fallbackDev) {
                                    fallbackDev = (IOHIDDeviceRef)CFRetain(dev);
                                }
                            }
                        }
                        free(devVals);
                    }
                }
            }

            if (!chosenDev && targetDeviceKey.length == 0 && fallbackDev) {
                chosenDev = fallbackDev;
                fallbackDev = NULL;
                chosenIdx = HIDPP_DEV_DIRECT;
            }
            if (fallbackDev) {
                CFRelease(fallbackDev);
                fallbackDev = NULL;
            }
            if (devsSet) {
                CFRelease(devsSet);
                devsSet = NULL;
            }

            if (!chosenDev) {
                BOOL permDenied = (access == kIOHIDAccessTypeDenied);
                if (!permDenied && access != kIOHIDAccessTypeGranted) {
                    NSMutableArray *ro = probe_logitech_hidpp_readonly(YES, kIOReturnNotPermitted, @"TCC blocked");
                    if (ro.count > 0) {
                        permDenied = YES;
                    }
                }
                NSMutableDictionary *errResp = [NSMutableDictionary dictionaryWithDictionary:@{
                    @"ok": @NO,
                    @"readback_verified": @NO,
                    @"permission_denied": md_json_bool(permDenied),
                    @"input_monitoring_access": accessStr,
                    @"error": permDenied
                        ? @"IOHIDDeviceOpen blocked by macOS Input Monitoring TCC"
                        : @"Target Logitech HID++ 2.0 mouse not found",
                    @"app_identity": appIdentity
                }];
                if (permDenied) {
                    errResp[@"permission_kind"] = @"input_monitoring";
                    errResp[@"io_return"] = @(kIOReturnNotPermitted);
                    errResp[@"io_return_hex"] = md_io_return_hex(kIOReturnNotPermitted);
                }
                return errResp;
            }

            IOReturn openRes = IOHIDDeviceOpen(chosenDev, kIOHIDOptionsTypeNone);
            if (openRes != kIOReturnSuccess) {
                BOOL permDenied = md_is_tcc_denied(openRes);
                NSString *errMsg = permDenied
                    ? [NSString stringWithFormat:@"IOHIDDeviceOpen denied by macOS Input Monitoring TCC (%@)", md_io_return_hex(openRes)]
                    : [NSString stringWithFormat:@"IOHIDDeviceOpen failed (%@)", md_io_return_hex(openRes)];
                NSMutableDictionary *errResp = [NSMutableDictionary dictionaryWithDictionary:@{
                    @"ok": @NO,
                    @"readback_verified": @NO,
                    @"permission_denied": md_json_bool(permDenied),
                    @"input_monitoring_access": accessStr,
                    @"io_return": @(openRes),
                    @"io_return_hex": md_io_return_hex(openRes),
                    @"error": errMsg,
                    @"app_identity": appIdentity
                }];
                if (permDenied) {
                    errResp[@"permission_kind"] = @"input_monitoring";
                }
                return errResp;
            }
            devOpen = YES;
            hidpp_session_attach(chosenDev);
            sessionAttached = YES;

            uint8_t featIdx = 0;
            uint8_t featVer = 0;
            BOOL onboardProfiles = NO;
            hidpp_dpi_caps_t caps;
            memset(&caps, 0, sizeof(caps));
            uint16_t curDpi = 0, defDpi = 0;
            NSString *err = nil;

            char cacheKey[256];
            BOOL allowCache = md_make_caps_cache_key(chosenDev, chosenIdx, cacheKey, sizeof(cacheKey));
            md_dpi_caps_cache_entry_t cachedEntry;
            BOOL usedCache = allowCache && md_caps_cache_copy(cacheKey, &cachedEntry);
            if (usedCache) {
                featIdx = cachedEntry.feat_idx;
                featVer = cachedEntry.feat_ver;
                onboardProfiles = cachedEntry.onboard_profiles ? YES : NO;
                caps = cachedEntry.caps;
                curDpi = cachedEntry.last_known_dpi;
                defDpi = cachedEntry.default_dpi;
            } else if (!query_dpi_on_open_device(chosenDev, chosenIdx, &featIdx, &featVer, &onboardProfiles, &caps, &curDpi, &defDpi, &err)) {
                return @{
                    @"ok": @NO,
                    @"readback_verified": @NO,
                    @"permission_denied": @NO,
                    @"input_monitoring_access": accessStr,
                    @"error": err ?: @"Failed to query DPI capabilities before writing",
                    @"app_identity": appIdentity
                };
            }

            uint16_t snapped = hidpp20_snap_dpi(&caps, requestedDpi);
            uint8_t setParams[3] = {
                0x00, /* sensor 0 */
                (uint8_t)(snapped >> 8),
                (uint8_t)(snapped & 0xFF)
            };
            uint8_t frame[HIDPP_LONG_LEN];
            BOOL writeOK = hidpp_exchange(chosenDev, chosenIdx, featIdx, 0x03, setParams, 3, frame, &err);
            if (!writeOK && usedCache) {
                /* Cache miss/stale after sleep or topology shift: evict & retry once via isolated temps. */
                md_caps_cache_evict(cacheKey);
                usedCache = NO;
                err = nil;
                uint8_t retryFeatIdx = 0, retryFeatVer = 0;
                BOOL retryOnboard = NO;
                hidpp_dpi_caps_t retryCaps;
                memset(&retryCaps, 0, sizeof(retryCaps));
                uint16_t retryCur = 0, retryDef = 0;
                if (query_dpi_on_open_device(chosenDev, chosenIdx, &retryFeatIdx, &retryFeatVer, &retryOnboard, &retryCaps, &retryCur, &retryDef, &err) &&
                    hidpp20_caps_valid(&retryCaps)) {
                    featIdx = retryFeatIdx;
                    featVer = retryFeatVer;
                    onboardProfiles = retryOnboard;
                    caps = retryCaps;
                    curDpi = retryCur;
                    defDpi = retryDef;
                    snapped = hidpp20_snap_dpi(&caps, requestedDpi);
                    setParams[1] = (uint8_t)(snapped >> 8);
                    setParams[2] = (uint8_t)(snapped & 0xFF);
                    writeOK = hidpp_exchange(chosenDev, chosenIdx, featIdx, 0x03, setParams, 3, frame, &err);
                }
            }
            if (!writeOK) {
                if (allowCache) {
                    md_caps_cache_evict(cacheKey);
                }
                return @{
                    @"ok": @NO,
                    @"readback_verified": @NO,
                    @"permission_denied": @NO,
                    @"input_monitoring_access": accessStr,
                    @"error": err ?: @"Failed to write HID++ 2.0 DPI",
                    @"app_identity": appIdentity
                };
            }

            /* Strict readback via getSensorDpi (func 2) to confirm hardware truly applied snapped DPI. */
            uint8_t sensor0[1] = { 0x00 };
            uint16_t verifiedCur = 0;
            uint16_t verifiedDef = defDpi;
            BOOL readbackParsed = NO;
            NSString *rbErr = nil;
            for (int rbTry = 0; rbTry < 2; rbTry++) {
                if (rbTry > 0) {
                    usleep(40000); /* 40ms settle for BLE GATT commit */
                }
                if (hidpp_exchange(chosenDev, chosenIdx, featIdx, 0x02, sensor0, 1, frame, &rbErr) &&
                    hidpp20_parse_sensor_dpi(frame, NULL, &verifiedCur, &verifiedDef)) {
                    readbackParsed = YES;
                    if (verifiedCur == snapped) {
                        break;
                    }
                }
            }

            BOOL readbackVerified = readbackParsed && (verifiedCur == snapped);
            uint16_t fallbackReportDpi = readbackParsed ? verifiedCur : curDpi;
            if (!readbackVerified && usedCache) {
                /* Cached caps/range might be stale: evict, reset readbackParsed, re-probe into isolated temps & retry once. */
                usedCache = NO;
                err = nil;
                md_live_retry_ctx_t retryCtx = {
                    .dev = chosenDev,
                    .dev_idx = chosenIdx,
                    .err = &err,
                    .rb_err = &rbErr
                };
                md_dpi_retry_ops_t retryOps = {
                    .reprobe = md_live_retry_reprobe,
                    .write_and_readback = md_live_retry_write_and_readback,
                    .ctx = &retryCtx
                };
                readbackVerified = md_retry_set_dpi_after_mismatch(
                    cacheKey, requestedDpi,
                    &featIdx, &featVer, &onboardProfiles, &caps, &curDpi, &defDpi,
                    &snapped, &readbackParsed, &verifiedCur, &verifiedDef,
                    &retryOps
                );
            }
            uint16_t reportDpi = readbackParsed ? verifiedCur : fallbackReportDpi;
            md_caps_cache_finalize_write(
                allowCache, cacheKey, readbackVerified,
                featIdx, featVer, onboardProfiles ? true : false,
                &caps, verifiedDef, verifiedCur
            );

            NSMutableDictionary *devDict = build_device_dict(
                chosenDev, chosenIdx, YES, featIdx, featVer, onboardProfiles,
                &caps, reportDpi, verifiedDef, NO, kIOReturnSuccess, nil
            );
            if (chosenIdx != HIDPP_DEV_DIRECT) {
                devDict[@"device_key"] = [NSString stringWithFormat:@"%@:slot%u", devDict[@"device_key"], chosenIdx];
            }

            if (!readbackVerified) {
                NSString *mismatchErr = readbackParsed
                    ? [NSString stringWithFormat:@"Hardware DPI readback mismatch (expected %u, got %u)", snapped, verifiedCur]
                    : (rbErr ?: @"DPI write completed but hardware readback verification failed");
                return @{
                    @"ok": @NO,
                    @"readback_verified": @NO,
                    @"permission_denied": @NO,
                    @"input_monitoring_access": accessStr,
                    @"requested_dpi": @(requestedDpi),
                    @"snapped_dpi": @(snapped),
                    @"applied_dpi": @(reportDpi),
                    @"previous_dpi": @(curDpi),
                    @"device": devDict,
                    @"error": mismatchErr,
                    @"app_identity": appIdentity
                };
            }

            return @{
                @"ok": @YES,
                @"readback_verified": @YES,
                @"permission_denied": @NO,
                @"input_monitoring_access": accessStr,
                @"requested_dpi": @(requestedDpi),
                @"snapped_dpi": @(snapped),
                @"applied_dpi": @(verifiedCur),
                @"previous_dpi": @(curDpi),
                @"device": devDict,
                @"app_identity": appIdentity
            };
        } @catch (NSException *ex) {
            return @{
                @"ok": @NO,
                @"readback_verified": @NO,
                @"permission_denied": @NO,
                @"error": ex.reason ?: @"HID DPI write exception"
            };
        } @finally {
            if (fallbackDev) {
                CFRelease(fallbackDev);
                fallbackDev = NULL;
            }
            if (devsSet) {
                CFRelease(devsSet);
                devsSet = NULL;
            }
            if (chosenDev) {
                if (sessionAttached) {
                    hidpp_session_detach(chosenDev);
                }
                if (devOpen) {
                    IOHIDDeviceClose(chosenDev, kIOHIDOptionsTypeNone);
                }
                CFRelease(chosenDev);
            }
            if (mgr) {
                if (mgrOpen) {
                    IOHIDManagerClose(mgr, kIOHIDOptionsTypeNone);
                }
                CFRelease(mgr);
            }
            pthread_mutex_unlock(&g_hid_io_lock);
        }
    }
}

/* =========================================================================
 * Lightweight, Read-Only HID Reconnect & System Wake Monitor
 * ========================================================================= */

typedef struct md_monitor {
    pthread_mutex_t lock;
    pthread_cond_t cond;
    pthread_t thread;
    BOOL thread_started;
    BOOL runloop_ready;
    BOOL stop_requested;
    CFRunLoopRef run_loop;
    CFRunLoopSourceRef stop_source;

    IONotificationPortRef hid_port;
    io_iterator_t match_iter;
    io_iterator_t term_iter;

    io_connect_t root_power_domain;
    IONotificationPortRef power_port;
    io_object_t power_notifier;

    md_monitor_event_fn callback;
    void *callback_ctx;
} md_monitor_t;

static md_monitor_t g_monitor = {
    .lock = PTHREAD_MUTEX_INITIALIZER,
    .cond = PTHREAD_COND_INITIALIZER,
};

static void md_monitor_invoke_callback(md_monitor_t *mon, const char *kind, const char *msg, const char *payload) {
    if (!mon) return;
    pthread_mutex_lock(&mon->lock);
    md_monitor_event_fn cb = mon->callback;
    void *ctx = mon->callback_ctx;
    BOOL stopped = mon->stop_requested;
    pthread_mutex_unlock(&mon->lock);
    if (!stopped && cb) {
        cb(kind ?: "dpi_event", msg ?: "", payload ?: "{}", ctx);
    }
}

static void md_monitor_emit_device_iterator(md_monitor_t *mon, io_iterator_t iter, const char *kind, BOOL emit) {
    @try {
        io_service_t svc = 0;
        NSMutableSet<NSString *> *emittedKeys = emit ? [NSMutableSet set] : nil;
        while ((svc = IOIteratorNext(iter)) != 0) {
            if (!emit) {
                IOObjectRelease(svc);
                continue;
            }
            int64_t vid = reg_prop_int(svc, CFSTR(kIOHIDVendorIDKey), NULL);
            BOOL isBle = NO;
            if (vid != 0x046D || !registry_service_has_hidpp_channel(svc, &isBle)) {
                IOObjectRelease(svc);
                continue;
            }
            int64_t pid = reg_prop_int(svc, CFSTR(kIOHIDProductIDKey), NULL);
            int64_t loc = reg_prop_int(svc, CFSTR(kIOHIDLocationIDKey), NULL);
            NSString *serial = reg_prop_string(svc, CFSTR(kIOHIDSerialNumberKey));
            NSString *product = reg_prop_string(svc, CFSTR(kIOHIDProductKey));
            NSString *transport = reg_prop_string(svc, CFSTR(kIOHIDTransportKey));
            IOObjectRelease(svc);

            if (product.length == 0) {
                product = (vid == 0x046D && pid == 0xB027)
                    ? @"ERGO M575"
                    : [NSString stringWithFormat:@"Logitech HID (0x%04llX)", (unsigned long long)pid];
            }
            NSString *devKey = make_device_key(vid, pid, serial, loc);
            if ([emittedKeys containsObject:devKey]) {
                continue;
            }
            [emittedKeys addObject:devKey];

            NSString *modelKey = [NSString stringWithFormat:@"%04llX:%04llX",
                                  (unsigned long long)vid, (unsigned long long)pid];
            NSDictionary *payloadObj = @{
                @"device_key": devKey,
                @"model_key": modelKey,
                @"product": product,
                @"transport": transport.length > 0 ? transport : @"HID"
            };
            NSData *payloadData = [NSJSONSerialization dataWithJSONObject:payloadObj options:0 error:nil];
            NSString *payloadStr = payloadData
                ? [[NSString alloc] initWithData:payloadData encoding:NSUTF8StringEncoding]
                : @"{}";
            NSString *msg = [NSString stringWithFormat:@"%@ (%@)", product, transport.length > 0 ? transport : @"HID"];

            md_monitor_invoke_callback(mon, kind, msg.UTF8String, payloadStr.UTF8String);
        }
    } @catch (NSException *ex) {
        (void)ex;
    }
}

static void md_on_hid_matched(void *refcon, io_iterator_t iterator) {
    @autoreleasepool {
        md_monitor_t *mon = (md_monitor_t *)refcon;
        if (!mon) return;
        md_caps_cache_clear_all();
        md_monitor_emit_device_iterator(mon, iterator, "dpi_device_connected", YES);
    }
}

static void md_on_hid_terminated(void *refcon, io_iterator_t iterator) {
    @autoreleasepool {
        md_monitor_t *mon = (md_monitor_t *)refcon;
        if (!mon) return;
        md_caps_cache_clear_all();
        md_monitor_emit_device_iterator(mon, iterator, "dpi_device_disconnected", YES);
    }
}

static void md_on_power_message(void *refcon, io_service_t service, uint32_t messageType, void *messageArgument) {
    (void)service;
    md_monitor_t *mon = (md_monitor_t *)refcon;
    if (!mon) return;

    @autoreleasepool {
        @try {
            switch (messageType) {
            case kIOMessageCanSystemSleep:
            case kIOMessageSystemWillSleep:
                if (mon->root_power_domain != MACH_PORT_NULL) {
                    IOAllowPowerChange(mon->root_power_domain, (intptr_t)messageArgument);
                }
                break;
            case kIOMessageSystemHasPoweredOn:
                md_caps_cache_clear_all();
                md_monitor_invoke_callback(mon, "dpi_system_wake", "macOS system wake detected", "{}");
                break;
            default:
                break;
            }
        } @catch (NSException *ex) {
            (void)ex;
        }
    }
}

static CFMutableDictionaryRef create_logitech_hid_matching(void) {
    CFMutableDictionaryRef dict = IOServiceMatching("IOHIDDevice");
    if (!dict) return NULL;
    int32_t vid = 0x046D;
    CFNumberRef vidNum = CFNumberCreate(kCFAllocatorDefault, kCFNumberSInt32Type, &vid);
    if (vidNum) {
        CFDictionarySetValue(dict, CFSTR(kIOHIDVendorIDKey), vidNum);
        CFRelease(vidNum);
    }
    return dict;
}

static void md_monitor_stop_source_perform(void *info) {
    (void)info;
    CFRunLoopStop(CFRunLoopGetCurrent());
}

static void *md_monitor_thread_main(void *arg) {
    md_monitor_t *mon = (md_monitor_t *)arg;
    @autoreleasepool {
        CFRunLoopRef rl = CFRunLoopGetCurrent();
        CFRunLoopSourceContext stopCtx;
        memset(&stopCtx, 0, sizeof(stopCtx));
        stopCtx.perform = md_monitor_stop_source_perform;
        CFRunLoopSourceRef stopSrc = CFRunLoopSourceCreate(kCFAllocatorDefault, 0, &stopCtx);
        if (stopSrc) {
            CFRunLoopAddSource(rl, stopSrc, kCFRunLoopDefaultMode);
        }

        mon->hid_port = IONotificationPortCreate(kIOMainPortDefault);
        if (mon->hid_port) {
            CFRunLoopSourceRef hidSrc = IONotificationPortGetRunLoopSource(mon->hid_port);
            if (hidSrc) {
                CFRunLoopAddSource(rl, hidSrc, kCFRunLoopDefaultMode);
            }
            CFMutableDictionaryRef m1 = create_logitech_hid_matching();
            if (m1 && IOServiceAddMatchingNotification(mon->hid_port, kIOFirstMatchNotification, m1,
                                                       md_on_hid_matched, mon, &mon->match_iter) == KERN_SUCCESS) {
                /* Drain initial matches silently so startup does not emit fake reconnects. */
                md_monitor_emit_device_iterator(mon, mon->match_iter, "dpi_device_connected", NO);
            }
            CFMutableDictionaryRef m2 = create_logitech_hid_matching();
            if (m2 && IOServiceAddMatchingNotification(mon->hid_port, kIOTerminatedNotification, m2,
                                                       md_on_hid_terminated, mon, &mon->term_iter) == KERN_SUCCESS) {
                md_monitor_emit_device_iterator(mon, mon->term_iter, "dpi_device_disconnected", NO);
            }
        }

        mon->root_power_domain = IORegisterForSystemPower(mon, &mon->power_port, md_on_power_message, &mon->power_notifier);
        if (mon->root_power_domain != MACH_PORT_NULL && mon->power_port) {
            CFRunLoopSourceRef pwrSrc = IONotificationPortGetRunLoopSource(mon->power_port);
            if (pwrSrc) {
                CFRunLoopAddSource(rl, pwrSrc, kCFRunLoopDefaultMode);
            }
        }

        pthread_mutex_lock(&mon->lock);
        mon->run_loop = (CFRunLoopRef)CFRetain(rl);
        mon->stop_source = stopSrc ? (CFRunLoopSourceRef)CFRetain(stopSrc) : NULL;
        mon->runloop_ready = YES;
        pthread_cond_broadcast(&mon->cond);
        pthread_mutex_unlock(&mon->lock);

        for (;;) {
            pthread_mutex_lock(&mon->lock);
            BOOL shouldStop = mon->stop_requested;
            pthread_mutex_unlock(&mon->lock);
            if (shouldStop) {
                break;
            }
            /* Block cleanly with 0 idle wakeups/sec; latched v0 stop_source guarantees immediate stop. */
            CFRunLoopRunInMode(kCFRunLoopDefaultMode, 3600.0, false);
        }

        if (mon->power_notifier != IO_OBJECT_NULL) {
            IODeregisterForSystemPower(&mon->power_notifier);
            mon->power_notifier = IO_OBJECT_NULL;
        }
        if (mon->power_port) {
            CFRunLoopSourceRef pwrSrc = IONotificationPortGetRunLoopSource(mon->power_port);
            if (pwrSrc) {
                CFRunLoopRemoveSource(rl, pwrSrc, kCFRunLoopDefaultMode);
            }
            IONotificationPortDestroy(mon->power_port);
            mon->power_port = NULL;
        }
        if (mon->root_power_domain != MACH_PORT_NULL) {
            IOServiceClose(mon->root_power_domain);
            mon->root_power_domain = MACH_PORT_NULL;
        }
        if (mon->match_iter != IO_OBJECT_NULL) {
            IOObjectRelease(mon->match_iter);
            mon->match_iter = IO_OBJECT_NULL;
        }
        if (mon->term_iter != IO_OBJECT_NULL) {
            IOObjectRelease(mon->term_iter);
            mon->term_iter = IO_OBJECT_NULL;
        }
        if (mon->hid_port) {
            CFRunLoopSourceRef hidSrc = IONotificationPortGetRunLoopSource(mon->hid_port);
            if (hidSrc) {
                CFRunLoopRemoveSource(rl, hidSrc, kCFRunLoopDefaultMode);
            }
            IONotificationPortDestroy(mon->hid_port);
            mon->hid_port = NULL;
        }

        pthread_mutex_lock(&mon->lock);
        if (mon->stop_source) {
            CFRelease(mon->stop_source);
            mon->stop_source = NULL;
        }
        if (mon->run_loop) {
            CFRelease(mon->run_loop);
            mon->run_loop = NULL;
        }
        mon->runloop_ready = NO;
        pthread_mutex_unlock(&mon->lock);
        if (stopSrc) {
            CFRunLoopRemoveSource(rl, stopSrc, kCFRunLoopDefaultMode);
            CFRunLoopSourceInvalidate(stopSrc);
            CFRelease(stopSrc);
        }
    }
    return NULL;
}

void md_monitor_start(md_monitor_event_fn callback, void *ctx) {
    pthread_mutex_lock(&g_monitor.lock);
    if (g_monitor.thread_started) {
        g_monitor.callback = callback;
        g_monitor.callback_ctx = ctx;
        pthread_mutex_unlock(&g_monitor.lock);
        return;
    }
    g_monitor.callback = callback;
    g_monitor.callback_ctx = ctx;
    g_monitor.stop_requested = NO;
    g_monitor.runloop_ready = NO;
    if (pthread_create(&g_monitor.thread, NULL, md_monitor_thread_main, &g_monitor) == 0) {
        g_monitor.thread_started = YES;
        while (!g_monitor.runloop_ready) {
            pthread_cond_wait(&g_monitor.cond, &g_monitor.lock);
        }
    }
    pthread_mutex_unlock(&g_monitor.lock);
}

void md_monitor_stop(void) {
    pthread_mutex_lock(&g_monitor.lock);
    if (!g_monitor.thread_started) {
        pthread_mutex_unlock(&g_monitor.lock);
        return;
    }
    g_monitor.stop_requested = YES;
    g_monitor.callback = NULL;
    g_monitor.callback_ctx = NULL;
    CFRunLoopRef rl = g_monitor.run_loop;
    if (rl) {
        CFRetain(rl);
    }
    CFRunLoopSourceRef stopSrc = g_monitor.stop_source;
    if (stopSrc) {
        CFRetain(stopSrc);
    }
    pthread_t th = g_monitor.thread;
    g_monitor.thread_started = NO;
    pthread_mutex_unlock(&g_monitor.lock);

    if (stopSrc) {
        CFRunLoopSourceSignal(stopSrc);
        CFRelease(stopSrc);
    }
    if (rl) {
        CFRunLoopWakeUp(rl);
        CFRunLoopStop(rl);
        CFRelease(rl);
    }
    pthread_join(th, NULL);
}

/* Pure side-effect-free self-test exercising the real capability cache & mismatch-retry state machine:
 * 1. Rejects zeroed/invalid hidpp_dpi_caps_t in md_caps_cache_store.
 * 2. When cached write readback mismatches and re-probe fails (after hidpp20_parse_dpi_list zeroes
 *    out_caps on an empty payload), readbackParsed is reset, caller caps stay intact, and cache
 *    is evicted and NEVER repopulated with stale or zeroed caps.
 * 3. When cached write readback mismatches and re-probe succeeds but rewrite fails, cache stays evicted.
 * 4. When cached write readback mismatches and re-probe + rewrite + readback all succeed, cache is
 *    updated cleanly with the new validated caps. */
typedef struct {
    int mode; /* 0 = reprobe fails after zeroing caps, 1 = reprobe ok / write fails, 2 = reprobe+write+readback ok */
} md_selftest_retry_ctx_t;

static BOOL md_selftest_reprobe(
    void *ctx,
    uint8_t *feat_idx,
    uint8_t *feat_ver,
    BOOL *onboard_profiles,
    hidpp_dpi_caps_t *caps,
    uint16_t *cur_dpi,
    uint16_t *def_dpi
) {
    md_selftest_retry_ctx_t *st = (md_selftest_retry_ctx_t *)ctx;
    if (st->mode == 0) {
        /* Simulate hidpp20_parse_dpi_list zeroing out_caps then failing on empty bytes. */
        uint8_t empty[15] = {0};
        (void)hidpp20_parse_dpi_list(empty, sizeof(empty), caps);
        return NO;
    }
    uint8_t new_list[15] = { 0x01, 0x90, 0xE0, 0x64, 0x0F, 0xA0, 0, 0, 0, 0, 0, 0, 0, 0, 0 }; /* 400..4000 step 100 */
    if (!hidpp20_parse_dpi_list(new_list, sizeof(new_list), caps)) {
        return NO;
    }
    *feat_idx = 0x0B;
    *feat_ver = 0x02;
    *onboard_profiles = YES;
    *cur_dpi = 800;
    *def_dpi = 1000;
    return YES;
}

static BOOL md_selftest_write_and_readback(
    void *ctx,
    uint8_t feat_idx,
    uint16_t snapped,
    BOOL *out_readback_parsed,
    uint16_t *out_verified_cur,
    uint16_t *out_verified_def
) {
    (void)feat_idx;
    md_selftest_retry_ctx_t *st = (md_selftest_retry_ctx_t *)ctx;
    if (st->mode == 1) {
        return NO;
    }
    *out_readback_parsed = YES;
    *out_verified_cur = snapped;
    *out_verified_def = 1000;
    return YES;
}

BOOL md_run_caps_cache_self_test(void) {
    const char *testKey = "SELFTEST:046D:B027:UNIT|M575|BLE#255";
    md_caps_cache_evict(testKey);

    /* 1. Zeroed caps must be rejected by md_caps_cache_store. */
    hidpp_dpi_caps_t zeroCaps;
    memset(&zeroCaps, 0, sizeof(zeroCaps));
    md_caps_cache_store(testKey, 0x09, 0x01, false, &zeroCaps, 800, 800);
    md_dpi_caps_cache_entry_t probe;
    if (md_caps_cache_copy(testKey, &probe)) {
        md_caps_cache_evict(testKey);
        return NO;
    }

    /* Seed valid stale caps (100..2000 step 50). */
    uint8_t old_list[15] = { 0x00, 0x64, 0xE0, 0x32, 0x07, 0xD0, 0, 0, 0, 0, 0, 0, 0, 0, 0 };
    hidpp_dpi_caps_t oldCaps;
    if (!hidpp20_parse_dpi_list(old_list, sizeof(old_list), &oldCaps)) {
        return NO;
    }

    /* 2. Mismatched readback (readbackParsed=YES initially) + failed re-probe must NOT store stale or zeroed caps. */
    md_caps_cache_store(testKey, 0x09, 0x01, false, &oldCaps, 400, 400);
    uint8_t featIdx = 0x09, featVer = 0x01;
    BOOL onboard = NO;
    hidpp_dpi_caps_t caps = oldCaps;
    uint16_t curDpi = 400, defDpi = 400, snapped = 1200, vCur = 800, vDef = 400;
    BOOL rbParsed = YES;
    md_selftest_retry_ctx_t ctx0 = { .mode = 0 };
    md_dpi_retry_ops_t ops0 = { .reprobe = md_selftest_reprobe, .write_and_readback = md_selftest_write_and_readback, .ctx = &ctx0 };
    BOOL verified0 = md_retry_set_dpi_after_mismatch(
        testKey, 1200, &featIdx, &featVer, &onboard, &caps, &curDpi, &defDpi,
        &snapped, &rbParsed, &vCur, &vDef, &ops0
    );
    md_caps_cache_finalize_write(YES, testKey, verified0, featIdx, featVer, onboard ? true : false, &caps, vDef, vCur);
    if (verified0 || rbParsed || !hidpp20_caps_valid(&caps) || md_caps_cache_copy(testKey, &probe)) {
        md_caps_cache_evict(testKey);
        return NO;
    }

    /* 3. Re-probe succeeds but rewrite fails -> cache must remain evicted. */
    md_caps_cache_store(testKey, 0x09, 0x01, false, &oldCaps, 400, 400);
    rbParsed = YES;
    vCur = 800;
    md_selftest_retry_ctx_t ctx1 = { .mode = 1 };
    md_dpi_retry_ops_t ops1 = { .reprobe = md_selftest_reprobe, .write_and_readback = md_selftest_write_and_readback, .ctx = &ctx1 };
    BOOL verified1 = md_retry_set_dpi_after_mismatch(
        testKey, 2400, &featIdx, &featVer, &onboard, &caps, &curDpi, &defDpi,
        &snapped, &rbParsed, &vCur, &vDef, &ops1
    );
    md_caps_cache_finalize_write(YES, testKey, verified1, featIdx, featVer, onboard ? true : false, &caps, vDef, vCur);
    if (verified1 || rbParsed || md_caps_cache_copy(testKey, &probe)) {
        md_caps_cache_evict(testKey);
        return NO;
    }

    /* 4. Re-probe + rewrite + readback all succeed -> cache must store new validated caps (max 4000, dpi 2400). */
    md_caps_cache_store(testKey, 0x09, 0x01, false, &oldCaps, 400, 400);
    rbParsed = YES;
    vCur = 800;
    md_selftest_retry_ctx_t ctx2 = { .mode = 2 };
    md_dpi_retry_ops_t ops2 = { .reprobe = md_selftest_reprobe, .write_and_readback = md_selftest_write_and_readback, .ctx = &ctx2 };
    BOOL verified2 = md_retry_set_dpi_after_mismatch(
        testKey, 2400, &featIdx, &featVer, &onboard, &caps, &curDpi, &defDpi,
        &snapped, &rbParsed, &vCur, &vDef, &ops2
    );
    md_caps_cache_finalize_write(YES, testKey, verified2, featIdx, featVer, onboard ? true : false, &caps, vDef, vCur);
    BOOL ok = verified2 && rbParsed && md_caps_cache_copy(testKey, &probe) &&
              probe.feat_idx == 0x0B && probe.caps.max_dpi == 4000 && probe.last_known_dpi == 2400;
    md_caps_cache_evict(testKey);
    return ok;
}
