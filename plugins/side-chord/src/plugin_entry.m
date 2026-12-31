#import <Foundation/Foundation.h>

#include "chord_fsm.h"
#include "nsgo_nativeext.h"

#include <pthread.h>
#include <stdatomic.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

/* Forward declarations from hid_probe.m & event_tap.m */
typedef struct sc_tap_engine sc_tap_engine_t;
typedef void (*sc_action_notify_fn)(const char *slot_name, const char *expr, const char *action_kind, uint64_t activation_epoch, void *ctx);

extern NSData *sc_probe_hid_devices_json(void);
extern sc_tap_engine_t *sc_tap_engine_create(sc_action_notify_fn notify_fn, void *notify_ctx);
extern void sc_tap_engine_set_epoch(sc_tap_engine_t *eng, uint64_t epoch);
extern void sc_tap_engine_drain_notifications(void);
extern void sc_tap_engine_stop(sc_tap_engine_t *eng);
extern void sc_tap_engine_destroy(sc_tap_engine_t *eng);
extern bool sc_tap_engine_apply_config(sc_tap_engine_t *eng, const sc_config_t *cfg, bool enable_live);
extern NSDictionary *sc_tap_engine_status_dict(sc_tap_engine_t *eng, bool plugin_active);
extern bool sc_tap_engine_test_stop_with_notify(sc_action_notify_fn notify_fn, uint64_t epoch, void *notify_ctx);
extern NSDictionary *sc_tap_engine_eval_esc_guard(const char *expr, bool is_down, uint64_t user_mods);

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

typedef struct side_chord_plugin {
    nsgo_nativeext_host_v1 host;
    nsgo_nativeext_handle_t meta_handle;
    sc_tap_engine_t *engine;
    sc_config_t current_cfg;
    bool live_requested;
    atomic_bool active;
    atomic_uint_fast64_t activation_epoch;
} side_chord_plugin_t;

/*
 * Strict lock hierarchy (deadlock-free by construction):
 *   1. g_plugin_lock: serializes plugin lifecycle & engine control (init/activate/deactivate/destroy/apply_config/get_status).
 *      NEVER acquired by the event tap thread or on_live_action_notify!
 *   2. eng->lock (inside event_tap.m): never held across pthread_join or dispatch_pending_notifies.
 *   3. g_notify_lock (LEAF lock): ONLY protects {g_notify_enabled, g_notify_host}; never calls any function while held.
 */
static pthread_mutex_t g_plugin_lock = PTHREAD_MUTEX_INITIALIZER;
static pthread_mutex_t g_notify_lock = PTHREAD_MUTEX_INITIALIZER;
static bool g_notify_enabled = false;
static nsgo_nativeext_host_v1 g_notify_host;
static side_chord_plugin_t g_plugin;

static void set_notify_state(bool enabled, const nsgo_nativeext_host_v1 *host_opt) {
    pthread_mutex_lock(&g_notify_lock);
    g_notify_enabled = enabled;
    if (host_opt) {
        g_notify_host = *host_opt;
    } else if (!enabled) {
        g_notify_host.invoke_host = NULL;
    }
    pthread_mutex_unlock(&g_notify_lock);
}

static NSString *safe_utf8_string(const char *s, NSString *fallback) {
    if (!s) return fallback;
    NSString *str = [NSString stringWithUTF8String:s];
    return str ?: fallback;
}

static void on_live_action_notify(const char *slot_name, const char *expr, const char *action_kind, uint64_t ev_epoch, void *ctx) {
    side_chord_plugin_t *p = (side_chord_plugin_t *)ctx;
    if (!p || !atomic_load(&p->active) || atomic_load(&p->activation_epoch) != ev_epoch) {
        return;
    }
    /* Leaf lock only: NEVER acquire g_plugin_lock here to prevent AB-BA deadlock with stop/join/drain. */
    pthread_mutex_lock(&g_notify_lock);
    bool enabled = g_notify_enabled;
    nsgo_nativeext_host_v1 host = g_notify_host;
    pthread_mutex_unlock(&g_notify_lock);
    if (!enabled || !atomic_load(&p->active) || atomic_load(&p->activation_epoch) != ev_epoch || !host.invoke_host) {
        return;
    }
    @autoreleasepool {
        @try {
            NSString *slotStr = safe_utf8_string(slot_name, @"slot");
            NSString *exprStr = safe_utf8_string(expr, @"");
            NSString *kindStr = safe_utf8_string(action_kind, @"action");
            NSDictionary *ev = @{
                @"kind": @"action",
                @"message": [NSString stringWithFormat:@"%@ -> %@ (%@)", slotStr, exprStr, kindStr],
                @"payload": exprStr
            };
            NSData *json = [NSJSONSerialization dataWithJSONObject:ev options:0 error:nil];
            if (!json) return;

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

static void parse_config_dict(NSDictionary *dict, sc_config_t *cfg, bool *out_live) {
    sc_config_default(cfg);
    *out_live = false;
    if (![dict isKindOfClass:[NSDictionary class]]) {
        return;
    }
    if ([dict[@"live_capture"] respondsToSelector:@selector(boolValue)]) {
        *out_live = [dict[@"live_capture"] boolValue];
    }
    if ([dict[@"up_button"] respondsToSelector:@selector(intValue)]) {
        cfg->up_button = [dict[@"up_button"] intValue];
    }
    if ([dict[@"down_button"] respondsToSelector:@selector(intValue)]) {
        cfg->down_button = [dict[@"down_button"] intValue];
    }
    if ([dict[@"up_hold_ms"] respondsToSelector:@selector(unsignedLongLongValue)]) {
        cfg->up_hold_ms = [dict[@"up_hold_ms"] unsignedLongLongValue];
    }
    if ([dict[@"down_hold_ms"] respondsToSelector:@selector(unsignedLongLongValue)]) {
        cfg->down_hold_ms = [dict[@"down_hold_ms"] unsignedLongLongValue];
    }
    if ([dict[@"repeat_interval_ms"] respondsToSelector:@selector(unsignedLongLongValue)]) {
        cfg->repeat_interval_ms = [dict[@"repeat_interval_ms"] unsignedLongLongValue];
    }
    if ([dict[@"chord_hold_ms"] respondsToSelector:@selector(unsignedLongLongValue)]) {
        cfg->chord_hold_ms = [dict[@"chord_hold_ms"] unsignedLongLongValue];
    }
    NSDictionary *slots = dict[@"slots"];
    if ([slots isKindOfClass:[NSDictionary class]]) {
        if ([slots[@"up_tap"] isKindOfClass:[NSString class]]) sc_parse_slot([slots[@"up_tap"] UTF8String], &cfg->up_tap);
        if ([slots[@"up_hold"] isKindOfClass:[NSString class]]) sc_parse_slot([slots[@"up_hold"] UTF8String], &cfg->up_hold);
        if ([slots[@"down_tap"] isKindOfClass:[NSString class]]) sc_parse_slot([slots[@"down_tap"] UTF8String], &cfg->down_tap);
        if ([slots[@"down_hold"] isKindOfClass:[NSString class]]) sc_parse_slot([slots[@"down_hold"] UTF8String], &cfg->down_hold);
        if ([slots[@"chord_tap"] isKindOfClass:[NSString class]]) sc_parse_slot([slots[@"chord_tap"] UTF8String], &cfg->chord_tap);
        if ([slots[@"chord_hold"] isKindOfClass:[NSString class]]) sc_parse_slot([slots[@"chord_hold"] UTF8String], &cfg->chord_hold);
    }
    sc_config_normalize(cfg);
}

typedef struct sim_collect_ctx {
    NSMutableArray<NSDictionary *> *actions;
} sim_collect_ctx_t;

static void sim_action_cb(const sc_action_event_t *ev, void *user_data) {
    sim_collect_ctx_t *ctx = (sim_collect_ctx_t *)user_data;
    const char *kind = "tap";
    switch (ev->type) {
    case SC_ACT_KEY_TAP: kind = ev->is_autorepeat ? "repeat" : "tap"; break;
    case SC_ACT_HOLD_DOWN: kind = "hold_down"; break;
    case SC_ACT_HOLD_UP: kind = "hold_up"; break;
    case SC_ACT_PASSTHROUGH: kind = "passthrough"; break;
    }
    [ctx->actions addObject:@{
        @"slot": [NSString stringWithUTF8String:ev->slot_name ?: "slot"] ?: @"slot",
        @"expr": [NSString stringWithUTF8String:ev->binding.expr] ?: @"",
        @"key": [NSString stringWithUTF8String:ev->binding.key_name] ?: @"",
        @"kind": [NSString stringWithUTF8String:kind],
        @"autorepeat": [NSNumber numberWithBool:ev->is_autorepeat ? YES : NO],
        @"at_ms": @((unsigned long long)ev->at_ms)
    }];
}

/*
 * Safe dry-run simulator: runs the real C 3x2 FSM in isolation without posting
 * any system CGEvent (zero interference with live processes and never broadcasts ESC).
 */
static NSData *handle_simulate_event(NSDictionary *req) {
    pthread_mutex_lock(&g_plugin_lock);
    sc_config_t cfg = g_plugin.current_cfg;
    pthread_mutex_unlock(&g_plugin_lock);
    if ([req[@"config"] isKindOfClass:[NSDictionary class]]) {
        bool ignored_live = false;
        parse_config_dict(req[@"config"], &cfg, &ignored_live);
    }

    sim_collect_ctx_t ctx;
    ctx.actions = [NSMutableArray array];

    sc_fsm_t sim;
    sc_fsm_init(&sim, &cfg, sim_action_cb, &ctx);

    BOOL middlePassthrough = !sc_fsm_should_intercept(&cfg, 2);

    NSString *scenario = [req[@"scenario"] isKindOfClass:[NSString class]] ? req[@"scenario"] : nil;
    NSArray *events = [req[@"events"] isKindOfClass:[NSArray class]] ? req[@"events"] : nil;

    if (scenario.length > 0) {
        if ([scenario isEqualToString:@"up_tap"]) {
            sc_fsm_on_button_down(&sim, cfg.up_button, 0);
            sc_fsm_tick(&sim, 80);
            sc_fsm_on_button_up(&sim, cfg.up_button, 80);
        } else if ([scenario isEqualToString:@"up_hold"]) {
            sc_fsm_on_button_down(&sim, cfg.up_button, 0);
            sc_fsm_tick(&sim, cfg.up_hold_ms + 30);
            sc_fsm_on_button_up(&sim, cfg.up_button, cfg.up_hold_ms + 120);
        } else if ([scenario isEqualToString:@"down_tap"]) {
            sc_fsm_on_button_down(&sim, cfg.down_button, 0);
            sc_fsm_tick(&sim, 90);
            sc_fsm_on_button_up(&sim, cfg.down_button, 90);
        } else if ([scenario isEqualToString:@"down_hold"]) {
            sc_fsm_on_button_down(&sim, cfg.down_button, 0);
            sc_fsm_tick(&sim, cfg.down_hold_ms + cfg.repeat_interval_ms * 3 + 5);
            sc_fsm_on_button_up(&sim, cfg.down_button, cfg.down_hold_ms + cfg.repeat_interval_ms * 3 + 10);
        } else if ([scenario isEqualToString:@"chord_tap"]) {
            sc_fsm_on_button_down(&sim, cfg.up_button, 0);
            sc_fsm_on_button_down(&sim, cfg.down_button, 20);
            sc_fsm_tick(&sim, 100);
            sc_fsm_on_button_up(&sim, cfg.up_button, 100);
            sc_fsm_on_button_up(&sim, cfg.down_button, 120);
        } else if ([scenario isEqualToString:@"chord_hold"]) {
            sc_fsm_on_button_down(&sim, cfg.up_button, 0);
            sc_fsm_on_button_down(&sim, cfg.down_button, 20);
            sc_fsm_tick(&sim, 20 + cfg.chord_hold_ms + 20);
            sc_fsm_on_button_up(&sim, cfg.up_button, 20 + cfg.chord_hold_ms + 60);
            sc_fsm_on_button_up(&sim, cfg.down_button, 20 + cfg.chord_hold_ms + 80);
        } else if ([scenario isEqualToString:@"middle_click"]) {
            sc_fsm_on_button_down(&sim, 2, 0);
            sc_fsm_on_button_up(&sim, 2, 50);
        }
    } else if (events.count > 0) {
        for (NSDictionary *ev in events) {
            if (![ev isKindOfClass:[NSDictionary class]]) continue;
            NSString *type = [ev[@"type"] isKindOfClass:[NSString class]] ? ev[@"type"] : @"";
            uint64_t atMs = [ev[@"at_ms"] respondsToSelector:@selector(unsignedLongLongValue)]
                                ? [ev[@"at_ms"] unsignedLongLongValue] : 0;
            int64_t btn = [ev[@"button"] respondsToSelector:@selector(longLongValue)]
                              ? [ev[@"button"] longLongValue] : 0;
            sc_fsm_tick(&sim, atMs);
            if ([type isEqualToString:@"down"]) {
                sc_fsm_on_button_down(&sim, btn, atMs);
            } else if ([type isEqualToString:@"up"]) {
                sc_fsm_on_button_up(&sim, btn, atMs);
            } else if ([type isEqualToString:@"reset"]) {
                sc_fsm_reset(&sim, atMs);
            }
        }
    }

    NSDictionary *resp = @{
        @"dry_run": [NSNumber numberWithBool:YES],
        @"middle_button_passthrough": [NSNumber numberWithBool:middlePassthrough ? YES : NO],
        @"actions": ctx.actions
    };
    return [NSJSONSerialization dataWithJSONObject:resp options:0 error:nil]
               ?: [@"{}" dataUsingEncoding:NSUTF8StringEncoding];
}

static nsgo_nativeext_status_t side_chord_init(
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
            set_notify_state(false, NULL);
            pthread_mutex_lock(&g_plugin_lock);
            sc_tap_engine_t *old_engine = g_plugin.engine;
            g_plugin.engine = NULL;
            atomic_store(&g_plugin.active, false);
            uint64_t nextEpoch = (uint64_t)atomic_fetch_add(&g_plugin.activation_epoch, 1) + 1;
            if (old_engine) {
                sc_tap_engine_set_epoch(old_engine, nextEpoch);
            }
            pthread_mutex_unlock(&g_plugin_lock);
            if (old_engine) {
                sc_tap_engine_destroy(old_engine);
            }

            sc_tap_engine_t *new_engine = sc_tap_engine_create(on_live_action_notify, &g_plugin);
            if (!new_engine) {
                return NSGO_NATIVEEXT_ERR_INTERNAL;
            }

            pthread_mutex_lock(&g_plugin_lock);
            g_plugin.host = *host;
            g_plugin.meta_handle = NSGO_NATIVEEXT_INVALID_HANDLE;
            sc_config_default(&g_plugin.current_cfg);
            g_plugin.live_requested = false;
            atomic_store(&g_plugin.active, false);
            uint64_t initEpoch = (uint64_t)atomic_load(&g_plugin.activation_epoch);
            sc_tap_engine_set_epoch(new_engine, initEpoch);
            g_plugin.engine = new_engine;
            set_notify_state(false, host);
            pthread_mutex_unlock(&g_plugin_lock);

            *out_instance = 1;
            return NSGO_NATIVEEXT_OK;
        } @catch (NSException *ex) {
            (void)ex;
            return NSGO_NATIVEEXT_ERR_INTERNAL;
        }
    }
}

static nsgo_nativeext_status_t side_chord_activate(nsgo_nativeext_handle_t instance) {
    (void)instance;
    @autoreleasepool {
        @try {
            pthread_mutex_lock(&g_plugin_lock);
            nsgo_nativeext_host_v1 host = g_plugin.host;
            uint64_t epoch = (uint64_t)atomic_fetch_add(&g_plugin.activation_epoch, 1) + 1;
            if (g_plugin.engine) {
                sc_tap_engine_set_epoch(g_plugin.engine, epoch);
            }
            atomic_store(&g_plugin.active, true);
            pthread_mutex_unlock(&g_plugin_lock);

            if (!host.invoke_host) {
                atomic_store(&g_plugin.active, false);
                uint64_t nextEpoch = (uint64_t)atomic_fetch_add(&g_plugin.activation_epoch, 1) + 1;
                pthread_mutex_lock(&g_plugin_lock);
                if (g_plugin.engine) {
                    sc_tap_engine_set_epoch(g_plugin.engine, nextEpoch);
                }
                pthread_mutex_unlock(&g_plugin_lock);
                return NSGO_NATIVEEXT_ERR_INVALID_ARG;
            }

            const char *meta_json =
                "{"
                "\"id\":\"dev.pocketlake.tuck.side-chord\","
                "\"name\":\"双侧键 3×2 和弦引擎\","
                "\"version\":\"0.1.0\","
                "\"description\":\"鼠标双侧键 6 槽自定义和弦改键与只读 IOKit HID 探测（中键 btn2 100% 物理直通）\","
                "\"settings_kind\":\"side-chord\","
                "\"capabilities\":[\"cgeventtap\",\"iokit-readonly\",\"dry-run-sim\"]"
                "}";

            nsgo_nativeext_invoke_v1 reg;
            memset(&reg, 0, sizeof(reg));
            reg.struct_size = (uint32_t)sizeof(reg);
            reg.service = str_bytes("toolkit.plugins");
            reg.method = str_bytes("register_meta");
            reg.payload = str_bytes(meta_json);

            nsgo_nativeext_status_t st = host.invoke_host(host.host_handle, &reg);
            if (st != NSGO_NATIVEEXT_OK) {
                atomic_store(&g_plugin.active, false);
                uint64_t nextEpoch = (uint64_t)atomic_fetch_add(&g_plugin.activation_epoch, 1) + 1;
                pthread_mutex_lock(&g_plugin_lock);
                if (g_plugin.engine) {
                    sc_tap_engine_set_epoch(g_plugin.engine, nextEpoch);
                }
                pthread_mutex_unlock(&g_plugin_lock);
                return st;
            }
            pthread_mutex_lock(&g_plugin_lock);
            g_plugin.meta_handle = reg.out_handle;
            set_notify_state(true, &g_plugin.host);
            if (g_plugin.engine) {
                (void)sc_tap_engine_apply_config(g_plugin.engine, &g_plugin.current_cfg, g_plugin.live_requested);
            }
            pthread_mutex_unlock(&g_plugin_lock);
            return NSGO_NATIVEEXT_OK;
        } @catch (NSException *ex) {
            (void)ex;
            set_notify_state(false, NULL);
            atomic_store(&g_plugin.active, false);
            return NSGO_NATIVEEXT_ERR_INTERNAL;
        }
    }
}

static nsgo_nativeext_status_t side_chord_deactivate(nsgo_nativeext_handle_t instance) {
    (void)instance;
    @autoreleasepool {
        @try {
            pthread_mutex_lock(&g_plugin_lock);
            atomic_store(&g_plugin.active, false);
            uint64_t nextEpoch = (uint64_t)atomic_fetch_add(&g_plugin.activation_epoch, 1) + 1;
            set_notify_state(false, NULL);
            sc_tap_engine_t *eng = g_plugin.engine;
            g_plugin.meta_handle = NSGO_NATIVEEXT_INVALID_HANDLE;
            if (eng) {
                sc_tap_engine_set_epoch(eng, nextEpoch);
                /* Safe: on_live_action_notify only uses leaf g_notify_lock, never g_plugin_lock. */
                sc_tap_engine_stop(eng);
            }
            pthread_mutex_unlock(&g_plugin_lock);
            return NSGO_NATIVEEXT_OK;
        } @catch (NSException *ex) {
            (void)ex;
            return NSGO_NATIVEEXT_ERR_INTERNAL;
        }
    }
}

static nsgo_nativeext_status_t side_chord_destroy(nsgo_nativeext_handle_t instance) {
    (void)instance;
    @autoreleasepool {
        @try {
            pthread_mutex_lock(&g_plugin_lock);
            atomic_store(&g_plugin.active, false);
            uint64_t nextEpoch = (uint64_t)atomic_fetch_add(&g_plugin.activation_epoch, 1) + 1;
            set_notify_state(false, NULL);
            sc_tap_engine_t *eng = g_plugin.engine;
            g_plugin.engine = NULL;
            g_plugin.host.invoke_host = NULL;
            if (eng) {
                sc_tap_engine_set_epoch(eng, nextEpoch);
            }
            pthread_mutex_unlock(&g_plugin_lock);
            if (eng) {
                sc_tap_engine_destroy(eng);
            }
            return NSGO_NATIVEEXT_OK;
        } @catch (NSException *ex) {
            (void)ex;
            return NSGO_NATIVEEXT_ERR_INTERNAL;
        }
    }
}

static nsgo_nativeext_status_t side_chord_invoke(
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
                sc_config_t parsedCfg;
                bool parsedLive = false;
                bool hasInputDict = false;
                if (input && input->ptr && input->len > 0) {
                    NSData *data = [NSData dataWithBytes:input->ptr length:(NSUInteger)input->len];
                    id obj = [NSJSONSerialization JSONObjectWithData:data options:0 error:nil];
                    if ([obj isKindOfClass:[NSDictionary class]]) {
                        parse_config_dict((NSDictionary *)obj, &parsedCfg, &parsedLive);
                        hasInputDict = true;
                    }
                }
                pthread_mutex_lock(&g_plugin_lock);
                if (hasInputDict) {
                    g_plugin.current_cfg = parsedCfg;
                    g_plugin.live_requested = parsedLive;
                }
                bool isActive = atomic_load(&g_plugin.active);
                bool ok = g_plugin.engine
                    ? sc_tap_engine_apply_config(g_plugin.engine, &g_plugin.current_cfg, isActive && g_plugin.live_requested)
                    : false;
                NSMutableDictionary *st = [sc_tap_engine_status_dict(g_plugin.engine, isActive) mutableCopy];
                pthread_mutex_unlock(&g_plugin_lock);
                st[@"applied"] = [NSNumber numberWithBool:ok ? YES : NO];
                NSData *resp = [NSJSONSerialization dataWithJSONObject:st options:0 error:nil]
                                   ?: [@"{}" dataUsingEncoding:NSUTF8StringEncoding];
                return write_nsdata_out(resp, output);
            }

            if ([m isEqualToString:@"get_status"]) {
                pthread_mutex_lock(&g_plugin_lock);
                NSDictionary *st = sc_tap_engine_status_dict(g_plugin.engine, atomic_load(&g_plugin.active));
                pthread_mutex_unlock(&g_plugin_lock);
                NSData *resp = [NSJSONSerialization dataWithJSONObject:st ?: @{} options:0 error:nil]
                                   ?: [@"{}" dataUsingEncoding:NSUTF8StringEncoding];
                return write_nsdata_out(resp, output);
            }

            if ([m isEqualToString:@"probe_devices"]) {
                NSData *resp = sc_probe_hid_devices_json();
                return write_nsdata_out(resp, output);
            }

            if ([m isEqualToString:@"simulate_event"]) {
                NSDictionary *req = @{};
                if (input && input->ptr && input->len > 0) {
                    NSData *data = [NSData dataWithBytes:input->ptr length:(NSUInteger)input->len];
                    id obj = [NSJSONSerialization JSONObjectWithData:data options:0 error:nil];
                    if ([obj isKindOfClass:[NSDictionary class]]) {
                        req = (NSDictionary *)obj;
                    }
                }
                NSData *resp = handle_simulate_event(req);
                return write_nsdata_out(resp, output);
            }

            if ([m isEqualToString:@"test_lock_order"]) {
                /*
                 * Deterministic dry-run AB-BA deadlock regression test (zero CGEventTap / CGEventPost):
                 * holds g_plugin_lock (exact same lock state as side_chord_deactivate & apply_config)
                 * while a background worker thread concurrently invokes on_live_action_notify(&g_plugin)
                 * and is joined before returning.
                 */
                pthread_mutex_lock(&g_plugin_lock);
                uint64_t curEpoch = (uint64_t)atomic_load(&g_plugin.activation_epoch);
                bool ok = sc_tap_engine_test_stop_with_notify(on_live_action_notify, curEpoch, &g_plugin);
                pthread_mutex_unlock(&g_plugin_lock);
                NSDictionary *res = @{@"ok": [NSNumber numberWithBool:ok ? YES : NO]};
                NSData *resp = [NSJSONSerialization dataWithJSONObject:res options:0 error:nil]
                                   ?: [@"{\"ok\":false}" dataUsingEncoding:NSUTF8StringEncoding];
                return write_nsdata_out(resp, output);
            }

            if ([m isEqualToString:@"test_esc_guard"]) {
                NSString *expr = @"";
                BOOL isDown = YES;
                uint64_t userMods = 0;
                if (input && input->ptr && input->len > 0) {
                    NSData *data = [NSData dataWithBytes:input->ptr length:(NSUInteger)input->len];
                    id obj = [NSJSONSerialization JSONObjectWithData:data options:0 error:nil];
                    if ([obj isKindOfClass:[NSDictionary class]]) {
                        NSDictionary *dict = (NSDictionary *)obj;
                        if ([dict[@"expr"] isKindOfClass:[NSString class]]) expr = dict[@"expr"];
                        if ([dict[@"is_down"] respondsToSelector:@selector(boolValue)]) isDown = [dict[@"is_down"] boolValue];
                        if ([dict[@"user_mods"] respondsToSelector:@selector(unsignedLongLongValue)]) userMods = [dict[@"user_mods"] unsignedLongLongValue];
                    }
                }
                NSDictionary *res = sc_tap_engine_eval_esc_guard(expr.UTF8String, isDown ? true : false, userMods);
                NSData *resp = [NSJSONSerialization dataWithJSONObject:res ?: @{} options:0 error:nil]
                                   ?: [@"{\"allowed\":false}" dataUsingEncoding:NSUTF8StringEncoding];
                return write_nsdata_out(resp, output);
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
    out->id = str_bytes("dev.pocketlake.tuck.side-chord");
    out->name = str_bytes("双侧键 3×2 和弦引擎");
    out->version = str_bytes("0.1.0");
    out->initialize = side_chord_init;
    out->activate = side_chord_activate;
    out->deactivate = side_chord_deactivate;
    out->destroy = side_chord_destroy;
    out->invoke = side_chord_invoke;
    return NSGO_NATIVEEXT_OK;
}
