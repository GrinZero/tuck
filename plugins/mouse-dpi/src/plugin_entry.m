#import <Foundation/Foundation.h>

#include "hidpp20.h"
#include "nsgo_nativeext.h"

#include <pthread.h>
#include <stdatomic.h>
#include <stdint.h>
#include <string.h>

/* Forward declarations from hid_transport.m */
typedef void (*md_monitor_event_fn)(const char *kind, const char *message, const char *payload_json, void *ctx);
extern NSDictionary *md_list_hidpp_devices_result(void);
extern NSDictionary *md_set_hidpp_dpi(NSString *targetDeviceKey, uint16_t requestedDpi);
extern NSDictionary *md_check_input_monitoring_status(void);
extern NSDictionary *md_request_input_monitoring_access(void);
extern void md_monitor_start(md_monitor_event_fn callback, void *ctx);
extern void md_monitor_stop(void);
extern BOOL md_run_caps_cache_self_test(void);

static nsgo_nativeext_bytes_v1 str_bytes(const char *s) {
    nsgo_nativeext_bytes_v1 b;
    b.ptr = (const uint8_t *)s;
    b.len = s ? (uint64_t)strlen(s) : 0;
    return b;
}

static nsgo_nativeext_status_t write_nsdata_out(NSData *data, nsgo_nativeext_buffer_v1 *output) {
    uint64_t need = data ? (uint64_t)data.length : 0;
    if (!output) {
        return NSGO_NATIVEEXT_OK;
    }
    if (!output->ptr || output->cap < need) {
        output->len = need;
        return NSGO_NATIVEEXT_ERR_BUFFER_TOO_SMALL;
    }
    if (need > 0) {
        memcpy(output->ptr, data.bytes, (size_t)need);
    }
    output->len = need;
    return NSGO_NATIVEEXT_OK;
}

typedef struct mouse_dpi_plugin {
    nsgo_nativeext_host_v1 host;
    nsgo_nativeext_handle_t meta_handle;
    atomic_bool active;
    bool auto_apply_on_launch;
    bool auto_restore_on_reconnect;
} mouse_dpi_plugin_t;

static pthread_mutex_t g_dpi_plugin_lock = PTHREAD_MUTEX_INITIALIZER;
static mouse_dpi_plugin_t g_dpi_plugin;

static NSString *md_safe_utf8(const char *s, NSString *fallback) {
    if (!s) return fallback;
    NSString *str = [NSString stringWithUTF8String:s];
    return str ?: fallback;
}

static void on_dpi_monitor_event(const char *kind, const char *message, const char *payload_json, void *ctx) {
    mouse_dpi_plugin_t *p = (mouse_dpi_plugin_t *)ctx;
    if (!p || !atomic_load(&p->active)) {
        return;
    }
    pthread_mutex_lock(&g_dpi_plugin_lock);
    nsgo_nativeext_host_v1 host = p->host;
    bool isActive = atomic_load(&p->active);
    pthread_mutex_unlock(&g_dpi_plugin_lock);
    if (!isActive || !host.invoke_host) {
        return;
    }
    @autoreleasepool {
        @try {
            NSDictionary *ev = @{
                @"kind": md_safe_utf8(kind, @"dpi_event"),
                @"message": md_safe_utf8(message, @""),
                @"payload": md_safe_utf8(payload_json, @"")
            };
            NSData *json = [NSJSONSerialization dataWithJSONObject:ev options:0 error:nil];
            if (!json) {
                return;
            }
            nsgo_nativeext_invoke_v1 req;
            memset(&req, 0, sizeof(req));
            req.struct_size = (uint32_t)sizeof(req);
            req.flags = NSGO_NATIVEEXT_INVOKE_ASYNC;
            req.service = str_bytes("toolkit.events");
            req.method = str_bytes("emit");
            req.payload.ptr = (const uint8_t *)json.bytes;
            req.payload.len = (uint64_t)json.length;
            (void)host.invoke_host(host.host_handle, &req);
        } @catch (NSException *ex) {
            (void)ex;
        }
    }
}

static NSData *run_codec_self_test(void) {
    /* 1. ERGO M575 range format: 100..2000 step 50 */
    uint8_t m575_list[15] = { 0x00, 0x64, 0xE0, 0x32, 0x07, 0xD0, 0, 0, 0, 0, 0, 0, 0, 0, 0 };
    hidpp_dpi_caps_t m575_caps;
    bool m575_ok = hidpp20_parse_dpi_list(m575_list, sizeof(m575_list), &m575_caps);

    /* 2. Discrete format: 400, 800, 1200, 1600 */
    uint8_t disc_list[15] = { 0x01, 0x90, 0x03, 0x20, 0x04, 0xB0, 0x06, 0x40, 0, 0, 0, 0, 0, 0, 0 };
    hidpp_dpi_caps_t disc_caps;
    bool disc_ok = hidpp20_parse_dpi_list(disc_list, sizeof(disc_list), &disc_caps);

    /* 3. Frame normalization & error matching */
    uint8_t raw19[19] = { 0xFF, 0xFF, 0x09, 0x3A, 0x03, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0 };
    uint8_t norm20[HIDPP_LONG_LEN];
    bool norm_ok = hidpp20_normalize_long_report(raw19, sizeof(raw19), HIDPP_REPORT_ID_LONG, norm20);
    bool is_err = false;
    uint8_t err_code = 0;
    bool match_ok = norm_ok && hidpp20_match_response(norm20, 0xFF, 0x09, 0x03, 0x0A, &is_err, &err_code);

    BOOL caps_cache_retry_ok = md_run_caps_cache_self_test();

    NSDictionary *res = @{
        @"m575_ok": [NSNumber numberWithBool:(m575_ok && m575_caps.is_range && m575_caps.min_dpi == 100 && m575_caps.max_dpi == 2000 && m575_caps.step == 50) ? YES : NO],
        @"m575_snap_1120": @(hidpp20_snap_dpi(&m575_caps, 1120)),
        @"m575_snap_1130": @(hidpp20_snap_dpi(&m575_caps, 1130)),
        @"m575_snap_low": @(hidpp20_snap_dpi(&m575_caps, 50)),
        @"m575_snap_high": @(hidpp20_snap_dpi(&m575_caps, 4000)),
        @"discrete_ok": [NSNumber numberWithBool:(disc_ok && !disc_caps.is_range && disc_caps.discrete_count == 4 && disc_caps.min_dpi == 400 && disc_caps.max_dpi == 1600) ? YES : NO],
        @"discrete_snap_1100": @(hidpp20_snap_dpi(&disc_caps, 1100)),
        @"error_match_ok": [NSNumber numberWithBool:(match_ok && is_err && err_code == 0x03) ? YES : NO],
        @"caps_cache_retry_ok": [NSNumber numberWithBool:caps_cache_retry_ok]
    };
    return [NSJSONSerialization dataWithJSONObject:res options:0 error:nil]
               ?: [@"{}" dataUsingEncoding:NSUTF8StringEncoding];
}

static nsgo_nativeext_status_t mouse_dpi_init(
    const nsgo_nativeext_host_v1 *host,
    const nsgo_nativeext_bytes_v1 *config,
    nsgo_nativeext_handle_t *out_instance
) {
    (void)config;
    if (!host || !out_instance) {
        return NSGO_NATIVEEXT_ERR_INVALID_ARG;
    }
    @autoreleasepool {
        @try {
            md_monitor_stop();
            pthread_mutex_lock(&g_dpi_plugin_lock);
            memset(&g_dpi_plugin, 0, sizeof(g_dpi_plugin));
            g_dpi_plugin.host = *host;
            atomic_store(&g_dpi_plugin.active, false);
            g_dpi_plugin.auto_apply_on_launch = true;
            g_dpi_plugin.auto_restore_on_reconnect = true;
            pthread_mutex_unlock(&g_dpi_plugin_lock);
            *out_instance = 1;
            return NSGO_NATIVEEXT_OK;
        } @catch (NSException *ex) {
            (void)ex;
            return NSGO_NATIVEEXT_ERR_INTERNAL;
        }
    }
}

static nsgo_nativeext_status_t mouse_dpi_activate(nsgo_nativeext_handle_t instance) {
    (void)instance;
    @autoreleasepool {
        @try {
            pthread_mutex_lock(&g_dpi_plugin_lock);
            nsgo_nativeext_host_v1 host = g_dpi_plugin.host;
            atomic_store(&g_dpi_plugin.active, true);
            pthread_mutex_unlock(&g_dpi_plugin_lock);

            if (!host.invoke_host) {
                atomic_store(&g_dpi_plugin.active, false);
                return NSGO_NATIVEEXT_ERR_INVALID_ARG;
            }

            const char *meta_json =
                "{"
                "\"id\":\"dev.pocketlake.tuck.mouse-dpi\","
                "\"name\":\"鼠标 DPI（HID++ 2.0）\","
                "\"version\":\"0.3.5\","
                "\"description\":\"通过轻量 HID++ 2.0 指令直连读写罗技鼠标硬件 DPI，支持蓝牙重连与唤醒自动恢复\","
                "\"settings_kind\":\"mouse-dpi\","
                "\"capabilities\":[\"hidpp20-dpi\",\"iokit-non-exclusive\",\"reconnect-monitor\"]"
                "}";

            nsgo_nativeext_invoke_v1 reg;
            memset(&reg, 0, sizeof(reg));
            reg.struct_size = (uint32_t)sizeof(reg);
            reg.service = str_bytes("toolkit.plugins");
            reg.method = str_bytes("register_meta");
            reg.payload = str_bytes(meta_json);

            nsgo_nativeext_status_t st = host.invoke_host(host.host_handle, &reg);
            if (st != NSGO_NATIVEEXT_OK) {
                atomic_store(&g_dpi_plugin.active, false);
                return st;
            }
            pthread_mutex_lock(&g_dpi_plugin_lock);
            g_dpi_plugin.meta_handle = reg.out_handle;
            pthread_mutex_unlock(&g_dpi_plugin_lock);
            md_monitor_start(on_dpi_monitor_event, &g_dpi_plugin);
            return NSGO_NATIVEEXT_OK;
        } @catch (NSException *ex) {
            (void)ex;
            atomic_store(&g_dpi_plugin.active, false);
            return NSGO_NATIVEEXT_ERR_INTERNAL;
        }
    }
}

static nsgo_nativeext_status_t mouse_dpi_deactivate(nsgo_nativeext_handle_t instance) {
    (void)instance;
    @autoreleasepool {
        @try {
            atomic_store(&g_dpi_plugin.active, false);
            md_monitor_stop();
            pthread_mutex_lock(&g_dpi_plugin_lock);
            g_dpi_plugin.meta_handle = NSGO_NATIVEEXT_INVALID_HANDLE;
            pthread_mutex_unlock(&g_dpi_plugin_lock);
            return NSGO_NATIVEEXT_OK;
        } @catch (NSException *ex) {
            (void)ex;
            return NSGO_NATIVEEXT_ERR_INTERNAL;
        }
    }
}

static nsgo_nativeext_status_t mouse_dpi_destroy(nsgo_nativeext_handle_t instance) {
    (void)instance;
    @autoreleasepool {
        @try {
            atomic_store(&g_dpi_plugin.active, false);
            md_monitor_stop();
            pthread_mutex_lock(&g_dpi_plugin_lock);
            g_dpi_plugin.host.invoke_host = NULL;
            pthread_mutex_unlock(&g_dpi_plugin_lock);
            return NSGO_NATIVEEXT_OK;
        } @catch (NSException *ex) {
            (void)ex;
            return NSGO_NATIVEEXT_ERR_INTERNAL;
        }
    }
}

static nsgo_nativeext_status_t mouse_dpi_invoke(
    nsgo_nativeext_handle_t instance,
    const nsgo_nativeext_bytes_v1 *method,
    const nsgo_nativeext_bytes_v1 *input,
    nsgo_nativeext_buffer_v1 *output
) {
    (void)instance;
    if (!method || !method->ptr || method->len == 0) {
        return NSGO_NATIVEEXT_ERR_INVALID_ARG;
    }
    @autoreleasepool {
        @try {
            NSString *m = [[NSString alloc] initWithBytes:method->ptr length:(NSUInteger)method->len encoding:NSUTF8StringEncoding];
            if (!m) {
                return NSGO_NATIVEEXT_ERR_INVALID_ARG;
            }

            if ([m isEqualToString:@"apply_config"]) {
                bool hasApply = false, valApply = false;
                bool hasRestore = false, valRestore = false;
                if (input && input->ptr && input->len > 0) {
                    NSData *data = [NSData dataWithBytes:input->ptr length:(NSUInteger)input->len];
                    id obj = [NSJSONSerialization JSONObjectWithData:data options:0 error:nil];
                    if ([obj isKindOfClass:[NSDictionary class]]) {
                        NSDictionary *dict = (NSDictionary *)obj;
                        if ([dict[@"auto_apply_on_launch"] respondsToSelector:@selector(boolValue)]) {
                            hasApply = true;
                            valApply = [dict[@"auto_apply_on_launch"] boolValue];
                        }
                        if ([dict[@"auto_restore_on_reconnect"] respondsToSelector:@selector(boolValue)]) {
                            hasRestore = true;
                            valRestore = [dict[@"auto_restore_on_reconnect"] boolValue];
                        }
                    }
                }
                pthread_mutex_lock(&g_dpi_plugin_lock);
                if (hasApply) g_dpi_plugin.auto_apply_on_launch = valApply;
                if (hasRestore) g_dpi_plugin.auto_restore_on_reconnect = valRestore;
                bool isActive = atomic_load(&g_dpi_plugin.active);
                bool curApply = g_dpi_plugin.auto_apply_on_launch;
                bool curRestore = g_dpi_plugin.auto_restore_on_reconnect;
                pthread_mutex_unlock(&g_dpi_plugin_lock);
                NSDictionary *resp = @{
                    @"active": [NSNumber numberWithBool:isActive ? YES : NO],
                    @"auto_apply_on_launch": [NSNumber numberWithBool:curApply ? YES : NO],
                    @"auto_restore_on_reconnect": [NSNumber numberWithBool:curRestore ? YES : NO],
                    @"applied": @YES
                };
                NSData *json = [NSJSONSerialization dataWithJSONObject:resp options:0 error:nil]
                                   ?: [@"{}" dataUsingEncoding:NSUTF8StringEncoding];
                return write_nsdata_out(json, output);
            }

            if ([m isEqualToString:@"get_status"]) {
                NSDictionary *perm = md_check_input_monitoring_status() ?: @{};
                pthread_mutex_lock(&g_dpi_plugin_lock);
                bool isActive = atomic_load(&g_dpi_plugin.active);
                bool curApply = g_dpi_plugin.auto_apply_on_launch;
                bool curRestore = g_dpi_plugin.auto_restore_on_reconnect;
                pthread_mutex_unlock(&g_dpi_plugin_lock);
                NSDictionary *resp = @{
                    @"active": [NSNumber numberWithBool:isActive ? YES : NO],
                    @"auto_apply_on_launch": [NSNumber numberWithBool:curApply ? YES : NO],
                    @"auto_restore_on_reconnect": [NSNumber numberWithBool:curRestore ? YES : NO],
                    @"input_monitoring_access": perm[@"input_monitoring_access"] ?: @"unknown",
                    @"app_identity": perm[@"app_identity"] ?: @{}
                };
                NSData *json = [NSJSONSerialization dataWithJSONObject:resp options:0 error:nil]
                                   ?: [@"{}" dataUsingEncoding:NSUTF8StringEncoding];
                return write_nsdata_out(json, output);
            }

            if ([m isEqualToString:@"list_devices"]) {
                NSDictionary *resp = md_list_hidpp_devices_result();
                NSData *json = [NSJSONSerialization dataWithJSONObject:resp ?: @{ @"devices": @[] } options:0 error:nil]
                                   ?: [@"{\"devices\":[]}" dataUsingEncoding:NSUTF8StringEncoding];
                return write_nsdata_out(json, output);
            }

            if ([m isEqualToString:@"request_input_monitoring"]) {
                NSDictionary *resp = md_request_input_monitoring_access();
                NSData *json = [NSJSONSerialization dataWithJSONObject:resp ?: @{} options:0 error:nil]
                                   ?: [@"{}" dataUsingEncoding:NSUTF8StringEncoding];
                return write_nsdata_out(json, output);
            }

            if ([m isEqualToString:@"set_dpi"]) {
                NSDictionary *req = @{};
                if (input && input->ptr && input->len > 0) {
                    NSData *data = [NSData dataWithBytes:input->ptr length:(NSUInteger)input->len];
                    id obj = [NSJSONSerialization JSONObjectWithData:data options:0 error:nil];
                    if ([obj isKindOfClass:[NSDictionary class]]) {
                        req = (NSDictionary *)obj;
                    }
                }
                NSString *devKey = [req[@"device_key"] isKindOfClass:[NSString class]] ? req[@"device_key"] : @"";
                int dpiVal = [req[@"dpi"] respondsToSelector:@selector(intValue)] ? [req[@"dpi"] intValue] : 0;
                if (dpiVal <= 0 || dpiVal > 32000) {
                    NSDictionary *errResp = @{ @"ok": @NO, @"readback_verified": @NO, @"error": @"Invalid DPI value" };
                    NSData *json = [NSJSONSerialization dataWithJSONObject:errResp options:0 error:nil];
                    return write_nsdata_out(json, output);
                }
                NSDictionary *res = md_set_hidpp_dpi(devKey, (uint16_t)dpiVal)
                    ?: @{ @"ok": @NO, @"readback_verified": @NO, @"error": @"empty DPI response" };
                NSData *json = [NSJSONSerialization dataWithJSONObject:res options:0 error:nil]
                                   ?: [@"{\"ok\":false}" dataUsingEncoding:NSUTF8StringEncoding];
                return write_nsdata_out(json, output);
            }

            if ([m isEqualToString:@"test_codec"]) {
                NSData *json = run_codec_self_test();
                return write_nsdata_out(json, output);
            }

            return NSGO_NATIVEEXT_ERR_NOT_FOUND;
        } @catch (NSException *ex) {
            (void)ex;
            return NSGO_NATIVEEXT_ERR_INTERNAL;
        }
    }
}

NSGO_NATIVEEXT_EXPORT nsgo_nativeext_status_t nsgo_nativeext_entry_v1(
    const nsgo_nativeext_handshake_v1 *handshake,
    nsgo_nativeext_descriptor_v1 *out
) {
    if (!handshake || !out ||
        handshake->struct_size < sizeof(*handshake) ||
        out->struct_size < sizeof(*out)) {
        return NSGO_NATIVEEXT_ERR_ABI_MISMATCH;
    }
    out->struct_size = (uint32_t)sizeof(*out);
    out->abi_major = NSGO_NATIVEEXT_ABI_MAJOR;
    out->abi_minor = NSGO_NATIVEEXT_ABI_MINOR;
    out->flags = 0;
    out->required_capabilities = NSGO_NATIVEEXT_CAP_HOST_SERVICE;
    out->optional_capabilities = NSGO_NATIVEEXT_CAP_LOG | NSGO_NATIVEEXT_CAP_ENGINE_POST | NSGO_NATIVEEXT_CAP_RESOURCES;
    out->id = str_bytes("dev.pocketlake.tuck.mouse-dpi");
    out->name = str_bytes("鼠标 DPI（HID++ 2.0）");
    out->version = str_bytes("0.3.5");
    out->initialize = mouse_dpi_init;
    out->activate = mouse_dpi_activate;
    out->deactivate = mouse_dpi_deactivate;
    out->destroy = mouse_dpi_destroy;
    out->invoke = mouse_dpi_invoke;
    return NSGO_NATIVEEXT_OK;
}
