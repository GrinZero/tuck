#import <ApplicationServices/ApplicationServices.h>
#import <CoreFoundation/CoreFoundation.h>
#import <CoreGraphics/CoreGraphics.h>
#import <Foundation/Foundation.h>

#include "chord_fsm.h"

#include <pthread.h>
#include <sched.h>
#include <stdatomic.h>
#include <string.h>
#include <time.h>

typedef void (*sc_action_notify_fn)(const char *slot_name, const char *expr, const char *action_kind, uint64_t activation_epoch, void *ctx);

#define SC_MAX_PENDING_NOTIFIES 8

typedef struct sc_pending_notify {
    char slot_name[32];
    char expr[64];
    char action_kind[24];
    uint64_t activation_epoch;
} sc_pending_notify_t;

typedef struct sc_tap_engine {
    pthread_mutex_t lock;
    sc_fsm_t fsm;
    sc_config_t cfg;

    bool live_requested;
    bool running;
    bool thread_started;
    bool stop_requested;
    pthread_t thread;
    CFRunLoopRef runloop;
    CFRunLoopSourceRef stop_source;
    CFMachPortRef tap;
    CFRunLoopSourceRef tap_source;
    CFRunLoopTimerRef deadline_timer;
    CGEventSourceRef event_source;

    atomic_uint_fast64_t middle_passthrough_count;
    atomic_uint_fast64_t intercepted_count;
    atomic_uint_fast64_t action_count;
    atomic_uint_fast64_t activation_epoch;

    char last_action[128];
    char last_error[160];

    sc_pending_notify_t pending_notifies[SC_MAX_PENDING_NOTIFIES];
    size_t pending_notify_count;

    sc_action_notify_fn notify_fn;
    void *notify_ctx;
} sc_tap_engine_t;

static dispatch_queue_t sc_notify_queue(void) {
    static dispatch_queue_t q = nil;
    static dispatch_once_t onceToken;
    dispatch_once(&onceToken, ^{
        q = dispatch_queue_create("dev.pocketlake.tuck.sidechord.notify", DISPATCH_QUEUE_SERIAL);
    });
    return q;
}

static uint64_t monotonic_ms(void) {
    return clock_gettime_nsec_np(CLOCK_UPTIME_RAW) / 1000000ULL;
}

static bool lookup_keycode(const char *key, CGKeyCode *out_code, bool *out_is_fn_key) {
    *out_is_fn_key = false;
    if (!key || !*key) return false;

    static const struct { const char *name; CGKeyCode code; bool fn; } table[] = {
        {"return", 36, false}, {"enter", 36, false},
        {"tab", 48, false}, {"space", 49, false},
        {"delete", 51, false}, {"backspace", 51, false},
        {"escape", 53, false}, {"esc", 53, false},
        {"fn", 63, true}, {"forwarddelete", 117, false}, {"del", 117, false},
        {"home", 115, true}, {"end", 119, true},
        {"pageup", 116, true}, {"pagedown", 121, true},
        {"left", 123, false}, {"right", 124, false}, {"down", 125, false}, {"up", 126, false},
        {"f1", 122, true}, {"f2", 120, true}, {"f3", 99, true}, {"f4", 118, true},
        {"f5", 96, true}, {"f6", 97, true}, {"f7", 98, true}, {"f8", 100, true},
        {"f9", 101, true}, {"f10", 109, true}, {"f11", 103, true}, {"f12", 111, true},
        {"a", 0, false}, {"s", 1, false}, {"d", 2, false}, {"f", 3, false},
        {"h", 4, false}, {"g", 5, false}, {"z", 6, false}, {"x", 7, false},
        {"c", 8, false}, {"v", 9, false}, {"b", 11, false}, {"q", 12, false},
        {"w", 13, false}, {"e", 14, false}, {"r", 15, false}, {"y", 16, false},
        {"t", 17, false}, {"1", 18, false}, {"2", 19, false}, {"3", 20, false},
        {"4", 21, false}, {"6", 22, false}, {"5", 23, false}, {"=", 24, false},
        {"9", 25, false}, {"7", 26, false}, {"-", 27, false}, {"8", 28, false},
        {"0", 29, false}, {"]", 30, false}, {"o", 31, false}, {"u", 32, false},
        {"[", 33, false}, {"i", 34, false}, {"p", 35, false}, {"l", 37, false},
        {"j", 38, false}, {"'", 39, false}, {"k", 40, false}, {";", 41, false},
        {"\\", 42, false}, {",", 43, false}, {"/", 44, false}, {"n", 45, false},
        {"m", 46, false}, {".", 47, false}, {"`", 50, false},
        {"cmd", 55, false}, {"command", 55, false},
        {"shift", 56, false}, {"alt", 58, false}, {"opt", 58, false}, {"option", 58, false},
        {"ctrl", 59, false}, {"control", 59, false},
    };
    for (size_t i = 0; i < sizeof(table) / sizeof(table[0]); i++) {
        if (strcmp(key, table[i].name) == 0) {
            *out_code = table[i].code;
            *out_is_fn_key = table[i].fn;
            return true;
        }
    }
    return false;
}

static CGEventFlags current_user_modifiers(void) {
    CGEventFlags raw = CGEventSourceFlagsState(kCGEventSourceStateCombinedSessionState);
    return raw & (kCGEventFlagMaskShift | kCGEventFlagMaskControl |
                  kCGEventFlagMaskAlternate | kCGEventFlagMaskCommand);
}

static CGEventFlags mods_to_cgflags(uint32_t mods) {
    CGEventFlags f = 0;
    if (mods & SC_MOD_SHIFT) f |= kCGEventFlagMaskShift;
    if (mods & SC_MOD_CTRL)  f |= kCGEventFlagMaskControl;
    if (mods & SC_MOD_ALT)   f |= kCGEventFlagMaskAlternate;
    if (mods & SC_MOD_CMD)   f |= kCGEventFlagMaskCommand;
    if (mods & SC_MOD_FN)    f |= kCGEventFlagMaskSecondaryFn;
    return f;
}

static const CGEventFlags kSCModifierFlagsMask =
    kCGEventFlagMaskShift | kCGEventFlagMaskControl |
    kCGEventFlagMaskAlternate | kCGEventFlagMaskCommand |
    kCGEventFlagMaskSecondaryFn;

/*
 * Computes the EXACT CGKeyCode and final CGEventFlags to pass to CGEventSetFlags,
 * and enforces the bare-ESC safety invariant against the actual dispatched flags:
 * never broadcast keyCode 53 (Escape) when effective modifier flags are 0 or no
 * modifier was configured on the binding (e.g. escape / hold:escape / hold:cmd+escape).
 */
static bool compute_effective_dispatch_flags(
    const sc_slot_binding_t *binding,
    bool is_hold,
    bool is_down,
    CGEventFlags user_mods,
    CGKeyCode *out_code,
    CGEventFlags *out_flags
) {
    if (!binding || !out_code || !out_flags) {
        return false;
    }
    CGKeyCode code = 0;
    bool is_fn = false;
    if (!lookup_keycode(binding->key_name, &code, &is_fn)) {
        return false;
    }
    CGEventFlags flags = 0;
    if (is_hold) {
        /* Merge configured combo modifiers (e.g. hold:cmd+escape) with physical modifiers. */
        flags = user_mods | mods_to_cgflags(binding->modifiers);
        if (is_fn) {
            flags |= kCGEventFlagMaskSecondaryFn;
        }
        CGEventFlags modFlag = 0;
        if (strcmp(binding->key_name, "fn") == 0) modFlag = kCGEventFlagMaskSecondaryFn;
        else if (strcmp(binding->key_name, "shift") == 0) modFlag = kCGEventFlagMaskShift;
        else if (strcmp(binding->key_name, "ctrl") == 0 || strcmp(binding->key_name, "control") == 0) modFlag = kCGEventFlagMaskControl;
        else if (strcmp(binding->key_name, "alt") == 0 || strcmp(binding->key_name, "opt") == 0 || strcmp(binding->key_name, "option") == 0) modFlag = kCGEventFlagMaskAlternate;
        else if (strcmp(binding->key_name, "cmd") == 0 || strcmp(binding->key_name, "command") == 0) modFlag = kCGEventFlagMaskCommand;
        if (is_down) {
            flags |= modFlag;
        } else {
            flags &= ~modFlag;
        }
    } else {
        flags = (binding->modifiers != 0) ? mods_to_cgflags(binding->modifiers) : user_mods;
        if (is_fn) {
            flags |= kCGEventFlagMaskSecondaryFn;
        }
    }
    /* Hard safety invariant on the FINAL dispatched flags: never broadcast bare ESC. */
    if (code == 53 && ((flags & kSCModifierFlagsMask) == 0 || binding->modifiers == 0)) {
        return false;
    }
    *out_code = code;
    *out_flags = flags;
    return true;
}

static void synth_key_tap(sc_tap_engine_t *eng, const sc_slot_binding_t *binding, bool is_autorepeat) {
    if (!eng || !binding) {
        return;
    }
    CGKeyCode code = 0;
    CGEventFlags flags = 0;
    if (!compute_effective_dispatch_flags(binding, false, true, current_user_modifiers(), &code, &flags)) {
        return;
    }
    CGEventRef down = CGEventCreateKeyboardEvent(eng->event_source, code, true);
    CGEventRef up = CGEventCreateKeyboardEvent(eng->event_source, code, false);
    if (!down || !up) {
        if (down) CFRelease(down);
        if (up) CFRelease(up);
        return;
    }
    CGEventSetFlags(down, flags);
    CGEventSetFlags(up, flags);
    if (is_autorepeat) {
        CGEventSetIntegerValueField(down, kCGKeyboardEventAutorepeat, 1);
    }
    CGEventPost(kCGHIDEventTap, down);
    CGEventPost(kCGHIDEventTap, up);
    CFRelease(down);
    CFRelease(up);
}

static void synth_hold_state(sc_tap_engine_t *eng, const sc_slot_binding_t *binding, bool is_down) {
    if (!eng || !binding) {
        return;
    }
    CGKeyCode code = 0;
    CGEventFlags flags = 0;
    if (!compute_effective_dispatch_flags(binding, true, is_down, current_user_modifiers(), &code, &flags)) {
        return;
    }
    CGEventRef ev = CGEventCreateKeyboardEvent(eng->event_source, code, is_down);
    if (!ev) {
        return;
    }
    CGEventSetFlags(ev, flags);
    CGEventPost(kCGHIDEventTap, ev);
    CFRelease(ev);
}

static void engine_fsm_action_cb(const sc_action_event_t *ev, void *user_data) {
    sc_tap_engine_t *eng = (sc_tap_engine_t *)user_data;
    const char *kind_str = "tap";
    switch (ev->type) {
    case SC_ACT_KEY_TAP:
        kind_str = ev->is_autorepeat ? "repeat" : "tap";
        synth_key_tap(eng, &ev->binding, ev->is_autorepeat);
        break;
    case SC_ACT_HOLD_DOWN:
        kind_str = "hold_down";
        synth_hold_state(eng, &ev->binding, true);
        break;
    case SC_ACT_HOLD_UP:
        kind_str = "hold_up";
        synth_hold_state(eng, &ev->binding, false);
        break;
    case SC_ACT_PASSTHROUGH:
        kind_str = "passthrough";
        break;
    }
    atomic_fetch_add(&eng->action_count, 1);
    const char *slot = ev->slot_name ? ev->slot_name : "slot";
    snprintf(eng->last_action, sizeof(eng->last_action), "%s -> %s (%s)",
             slot, ev->binding.expr, kind_str);
    /* Queue notification to dispatch asynchronously AFTER eng->lock is released:
     * keeps CGEventTap real-time critical path allocation-free and guarantees zero lock inversion. */
    if (eng->notify_fn && eng->pending_notify_count < SC_MAX_PENDING_NOTIFIES) {
        sc_pending_notify_t *pn = &eng->pending_notifies[eng->pending_notify_count++];
        snprintf(pn->slot_name, sizeof(pn->slot_name), "%s", slot);
        snprintf(pn->expr, sizeof(pn->expr), "%s", ev->binding.expr);
        snprintf(pn->action_kind, sizeof(pn->action_kind), "%s", kind_str);
        pn->activation_epoch = (uint64_t)atomic_load(&eng->activation_epoch);
    }
}

static size_t drain_pending_notifies_locked(
    sc_tap_engine_t *eng,
    sc_pending_notify_t *out_items,
    sc_action_notify_fn *out_fn,
    void **out_ctx
) {
    size_t n = eng->pending_notify_count;
    if (n > SC_MAX_PENDING_NOTIFIES) {
        n = SC_MAX_PENDING_NOTIFIES;
    }
    if (n > 0) {
        memcpy(out_items, eng->pending_notifies, n * sizeof(sc_pending_notify_t));
        eng->pending_notify_count = 0;
    }
    *out_fn = eng->notify_fn;
    *out_ctx = eng->notify_ctx;
    return n;
}

static void dispatch_pending_notifies(
    const sc_pending_notify_t *items,
    size_t count,
    sc_action_notify_fn fn,
    void *ctx
) {
    if (!fn || count == 0) {
        return;
    }
    for (size_t i = 0; i < count; i++) {
        NSString *slotCopy = [NSString stringWithUTF8String:items[i].slot_name] ?: @"slot";
        NSString *exprCopy = [NSString stringWithUTF8String:items[i].expr] ?: @"";
        NSString *kindCopy = [NSString stringWithUTF8String:items[i].action_kind] ?: @"tap";
        uint64_t epoch = items[i].activation_epoch;
        dispatch_async(sc_notify_queue(), ^{
            fn(slotCopy.UTF8String, exprCopy.UTF8String, kindCopy.UTF8String, epoch, ctx);
        });
    }
}

static void reschedule_timer_locked(sc_tap_engine_t *eng) {
    if (!eng->runloop || !eng->deadline_timer) {
        return;
    }
    uint64_t next_ms = sc_fsm_next_deadline_ms(&eng->fsm);
    if (next_ms == UINT64_MAX) {
        CFRunLoopTimerSetNextFireDate(eng->deadline_timer, CFAbsoluteTimeGetCurrent() + 3600.0);
        return;
    }
    uint64_t now = monotonic_ms();
    double delta_sec = (next_ms > now) ? ((double)(next_ms - now) / 1000.0) : 0.001;
    CFRunLoopTimerSetNextFireDate(eng->deadline_timer, CFAbsoluteTimeGetCurrent() + delta_sec);
}

static void deadline_timer_cb(CFRunLoopTimerRef timer, void *info) {
    (void)timer;
    sc_tap_engine_t *eng = (sc_tap_engine_t *)info;
    if (!eng) return;
    @autoreleasepool {
        @try {
            sc_pending_notify_t pending[SC_MAX_PENDING_NOTIFIES];
            sc_action_notify_fn fn = NULL;
            void *ctx = NULL;
            pthread_mutex_lock(&eng->lock);
            sc_fsm_tick(&eng->fsm, monotonic_ms());
            reschedule_timer_locked(eng);
            size_t count = drain_pending_notifies_locked(eng, pending, &fn, &ctx);
            pthread_mutex_unlock(&eng->lock);
            dispatch_pending_notifies(pending, count, fn, ctx);
        } @catch (NSException *ex) {
            (void)ex;
        }
    }
}

static CGEventRef event_tap_callback(CGEventTapProxy proxy, CGEventType type, CGEventRef event, void *user_info) {
    (void)proxy;
    /*
     * FIRST-LINE HARD INVARIANT:
     * Middle wheel button (buttonNumber == 2) ALWAYS passes through 100% physically untouched
     * to protect Unity / Blender viewport navigation.
     */
    if (type == kCGEventOtherMouseDown || type == kCGEventOtherMouseUp || type == kCGEventOtherMouseDragged) {
        int64_t btn = CGEventGetIntegerValueField(event, kCGMouseEventButtonNumber);
        if (btn == 2) {
            sc_tap_engine_t *eng = (sc_tap_engine_t *)user_info;
            if (eng) {
                atomic_fetch_add(&eng->middle_passthrough_count, 1);
            }
            return event;
        }
    }

    sc_tap_engine_t *eng = (sc_tap_engine_t *)user_info;
    if (!eng) {
        return event;
    }

    @autoreleasepool {
        @try {
            sc_pending_notify_t pending[SC_MAX_PENDING_NOTIFIES];
            sc_action_notify_fn fn = NULL;
            void *ctx = NULL;
            size_t count = 0;

            if (type == kCGEventTapDisabledByTimeout || type == kCGEventTapDisabledByUserInput) {
                pthread_mutex_lock(&eng->lock);
                sc_fsm_reset(&eng->fsm, monotonic_ms());
                if (eng->tap && !eng->stop_requested) {
                    CGEventTapEnable(eng->tap, true);
                }
                reschedule_timer_locked(eng);
                count = drain_pending_notifies_locked(eng, pending, &fn, &ctx);
                pthread_mutex_unlock(&eng->lock);
                dispatch_pending_notifies(pending, count, fn, ctx);
                return event;
            }

            int64_t btn = CGEventGetIntegerValueField(event, kCGMouseEventButtonNumber);
            pthread_mutex_lock(&eng->lock);
            bool intercept = sc_fsm_should_intercept(&eng->fsm.cfg, btn);
            if (!intercept) {
                pthread_mutex_unlock(&eng->lock);
                return event;
            }

            atomic_fetch_add(&eng->intercepted_count, 1);
            uint64_t now = monotonic_ms();
            CGEventRef ret = event;
            if (type == kCGEventOtherMouseDown) {
                sc_fsm_on_button_down(&eng->fsm, btn, now);
                reschedule_timer_locked(eng);
                ret = NULL;
            } else if (type == kCGEventOtherMouseUp) {
                sc_fsm_on_button_up(&eng->fsm, btn, now);
                reschedule_timer_locked(eng);
                ret = NULL;
            } else if (type == kCGEventOtherMouseDragged) {
                ret = NULL;
            }
            count = drain_pending_notifies_locked(eng, pending, &fn, &ctx);
            pthread_mutex_unlock(&eng->lock);
            dispatch_pending_notifies(pending, count, fn, ctx);
            return ret;
        } @catch (NSException *ex) {
            (void)ex;
            return event;
        }
    }
}

static void sc_tap_stop_source_perform(void *info) {
    (void)info;
    CFRunLoopStop(CFRunLoopGetCurrent());
}

static void *tap_thread_main(void *arg) {
    sc_tap_engine_t *eng = (sc_tap_engine_t *)arg;
    @autoreleasepool {
        @try {
            CGEventMask mask = CGEventMaskBit(kCGEventOtherMouseDown) |
                               CGEventMaskBit(kCGEventOtherMouseUp) |
                               CGEventMaskBit(kCGEventOtherMouseDragged);
            CFMachPortRef tap = CGEventTapCreate(
                kCGSessionEventTap,
                kCGHeadInsertEventTap,
                kCGEventTapOptionDefault,
                mask,
                event_tap_callback,
                eng
            );
            if (!tap) {
                pthread_mutex_lock(&eng->lock);
                snprintf(eng->last_error, sizeof(eng->last_error),
                         "CGEventTapCreate failed (check Accessibility permission)");
                eng->running = false;
                pthread_mutex_unlock(&eng->lock);
                return NULL;
            }

            CFRunLoopRef rl = CFRunLoopGetCurrent();
            CFRunLoopSourceRef src = CFMachPortCreateRunLoopSource(kCFAllocatorDefault, tap, 0);
            CFRunLoopTimerContext tctx = {0, eng, NULL, NULL, NULL};
            CFRunLoopTimerRef timer = CFRunLoopTimerCreate(
                kCFAllocatorDefault,
                CFAbsoluteTimeGetCurrent() + 3600.0,
                3600.0,
                0, 0,
                deadline_timer_cb,
                &tctx
            );
            CFRunLoopSourceContext stopCtx;
            memset(&stopCtx, 0, sizeof(stopCtx));
            stopCtx.perform = sc_tap_stop_source_perform;
            CFRunLoopSourceRef stopSrc = CFRunLoopSourceCreate(kCFAllocatorDefault, 0, &stopCtx);
            if (!src || !timer || !stopSrc) {
                if (stopSrc) {
                    CFRunLoopSourceInvalidate(stopSrc);
                    CFRelease(stopSrc);
                }
                if (timer) {
                    CFRunLoopTimerInvalidate(timer);
                    CFRelease(timer);
                }
                if (src) {
                    CFRelease(src);
                }
                CFMachPortInvalidate(tap);
                CFRelease(tap);
                pthread_mutex_lock(&eng->lock);
                snprintf(eng->last_error, sizeof(eng->last_error),
                         "failed to create CGEventTap runloop source or timer");
                eng->running = false;
                pthread_mutex_unlock(&eng->lock);
                return NULL;
            }

            CFRunLoopAddSource(rl, stopSrc, kCFRunLoopCommonModes);
            CFRunLoopAddSource(rl, src, kCFRunLoopCommonModes);
            CFRunLoopAddTimer(rl, timer, kCFRunLoopCommonModes);

            pthread_mutex_lock(&eng->lock);
            eng->runloop = (CFRunLoopRef)CFRetain(rl);
            eng->stop_source = (CFRunLoopSourceRef)CFRetain(stopSrc);
            eng->tap = tap;
            eng->tap_source = src;
            eng->deadline_timer = timer;
            eng->last_error[0] = '\0';
            bool already_stopped = eng->stop_requested;
            pthread_mutex_unlock(&eng->lock);

            if (!already_stopped) {
                CGEventTapEnable(tap, true);
                for (;;) {
                    pthread_mutex_lock(&eng->lock);
                    bool should_stop = eng->stop_requested;
                    pthread_mutex_unlock(&eng->lock);
                    if (should_stop) {
                        break;
                    }
                    /* Zero idle wakeups/sec; latched v0 stop_source guarantees immediate stop. */
                    CFRunLoopRunInMode(kCFRunLoopDefaultMode, 3600.0, false);
                }
            }

            pthread_mutex_lock(&eng->lock);
            sc_fsm_reset(&eng->fsm, monotonic_ms());
            eng->pending_notify_count = 0;
            CGEventTapEnable(tap, false);
            CFRunLoopRemoveTimer(rl, timer, kCFRunLoopCommonModes);
            CFRunLoopRemoveSource(rl, src, kCFRunLoopCommonModes);
            CFRunLoopRemoveSource(rl, stopSrc, kCFRunLoopCommonModes);
            CFRunLoopTimerInvalidate(timer);
            CFRunLoopSourceInvalidate(stopSrc);
            CFMachPortInvalidate(tap);
            if (eng->stop_source) {
                CFRelease(eng->stop_source);
                eng->stop_source = NULL;
            }
            CFRelease(stopSrc);
            CFRelease(timer);
            CFRelease(src);
            CFRelease(tap);
            if (eng->runloop) {
                CFRelease(eng->runloop);
                eng->runloop = NULL;
            }
            eng->deadline_timer = NULL;
            eng->tap_source = NULL;
            eng->tap = NULL;
            eng->running = false;
            pthread_mutex_unlock(&eng->lock);
        } @catch (NSException *ex) {
            (void)ex;
            pthread_mutex_lock(&eng->lock);
            eng->running = false;
            pthread_mutex_unlock(&eng->lock);
        }
    }
    return NULL;
}

sc_tap_engine_t *sc_tap_engine_create(sc_action_notify_fn notify_fn, void *notify_ctx) {
    sc_tap_engine_t *eng = (sc_tap_engine_t *)calloc(1, sizeof(sc_tap_engine_t));
    if (!eng) return NULL;
    pthread_mutex_init(&eng->lock, NULL);
    sc_config_default(&eng->cfg);
    sc_fsm_init(&eng->fsm, &eng->cfg, engine_fsm_action_cb, eng);
    eng->event_source = CGEventSourceCreate(kCGEventSourceStateHIDSystemState);
    eng->notify_fn = notify_fn;
    eng->notify_ctx = notify_ctx;
    return eng;
}

void sc_tap_engine_set_epoch(sc_tap_engine_t *eng, uint64_t epoch) {
    if (!eng) return;
    atomic_store(&eng->activation_epoch, epoch);
}

void sc_tap_engine_drain_notifications(void) {
    // Synchronize with serial notify queue so all in-flight async callbacks complete
    // before deactivate/destroy returns (deadlock-free: notify queue never takes eng->lock).
    dispatch_sync(sc_notify_queue(), ^{});
}

void sc_tap_engine_stop(sc_tap_engine_t *eng) {
    if (!eng) return;
    pthread_mutex_lock(&eng->lock);
    bool should_join = eng->thread_started;
    eng->thread_started = false;
    eng->stop_requested = true;
    CFRunLoopRef rl = eng->runloop;
    if (rl) {
        CFRetain(rl);
    }
    CFRunLoopSourceRef stopSrc = eng->stop_source;
    if (stopSrc) {
        CFRetain(stopSrc);
    }
    pthread_t th = eng->thread;
    pthread_mutex_unlock(&eng->lock);

    if (stopSrc) {
        CFRunLoopSourceSignal(stopSrc);
        CFRelease(stopSrc);
    }
    if (rl) {
        CFRunLoopWakeUp(rl);
        CFRunLoopStop(rl);
        CFRelease(rl);
    }
    if (should_join) {
        pthread_join(th, NULL);
    }
    sc_tap_engine_drain_notifications();
}

void sc_tap_engine_destroy(sc_tap_engine_t *eng) {
    if (!eng) return;
    sc_tap_engine_stop(eng);
    if (eng->event_source) {
        CFRelease(eng->event_source);
        eng->event_source = NULL;
    }
    pthread_mutex_destroy(&eng->lock);
    free(eng);
}

bool sc_tap_engine_apply_config(sc_tap_engine_t *eng, const sc_config_t *cfg, bool enable_live) {
    if (!eng || !cfg) return false;

    pthread_mutex_lock(&eng->lock);
    eng->cfg = *cfg;
    sc_config_normalize(&eng->cfg);
    sc_fsm_update_config(&eng->fsm, &eng->cfg, monotonic_ms());
    eng->pending_notify_count = 0;
    eng->live_requested = enable_live;
    bool has_thread = eng->thread_started;
    bool is_running = eng->running;
    pthread_mutex_unlock(&eng->lock);

    if (!enable_live) {
        if (has_thread) {
            sc_tap_engine_stop(eng);
        }
        pthread_mutex_lock(&eng->lock);
        eng->last_error[0] = '\0';
        pthread_mutex_unlock(&eng->lock);
        return true;
    }

    if (!AXIsProcessTrusted()) {
        if (has_thread) {
            sc_tap_engine_stop(eng);
        }
        pthread_mutex_lock(&eng->lock);
        snprintf(eng->last_error, sizeof(eng->last_error),
                 "Accessibility permission required before live CGEventTap can start");
        pthread_mutex_unlock(&eng->lock);
        return false;
    }

    if (has_thread && !is_running) {
        /* Reap a previous tap thread that exited early (e.g. CGEventTapCreate failed). */
        sc_tap_engine_stop(eng);
    }

    pthread_mutex_lock(&eng->lock);
    if (!eng->thread_started) {
        eng->running = true;
        eng->stop_requested = false;
        if (pthread_create(&eng->thread, NULL, tap_thread_main, eng) != 0) {
            eng->running = false;
            snprintf(eng->last_error, sizeof(eng->last_error), "failed to start event tap thread");
            pthread_mutex_unlock(&eng->lock);
            return false;
        }
        eng->thread_started = true;
    }
    pthread_mutex_unlock(&eng->lock);
    return true;
}

typedef struct sc_lock_test_ctx {
    sc_action_notify_fn notify_fn;
    void *notify_ctx;
    uint64_t epoch;
    atomic_bool stop;
    atomic_int fires;
} sc_lock_test_ctx_t;

static void *sc_lock_test_worker(void *arg) {
    sc_lock_test_ctx_t *tctx = (sc_lock_test_ctx_t *)arg;
    for (int i = 0; i < 64 && !atomic_load(&tctx->stop); i++) {
        if (tctx->notify_fn) {
            tctx->notify_fn("up_tap", "return", "tap", tctx->epoch, tctx->notify_ctx);
        }
        atomic_fetch_add(&tctx->fires, 1);
    }
    return NULL;
}

bool sc_tap_engine_test_stop_with_notify(sc_action_notify_fn notify_fn, uint64_t epoch, void *notify_ctx) {
    for (int iter = 0; iter < 8; iter++) {
        sc_lock_test_ctx_t tctx;
        tctx.notify_fn = notify_fn;
        tctx.notify_ctx = notify_ctx;
        tctx.epoch = epoch;
        atomic_init(&tctx.stop, false);
        atomic_init(&tctx.fires, 0);
        pthread_t th;
        if (pthread_create(&th, NULL, sc_lock_test_worker, &tctx) != 0) {
            return false;
        }
        /* Wait briefly until worker enters notify_fn or completes, then join while caller holds g_plugin_lock. */
        while (atomic_load(&tctx.fires) == 0) {
            sched_yield();
        }
        atomic_store(&tctx.stop, true);
        pthread_join(th, NULL);
    }
    sc_tap_engine_drain_notifications();
    return true;
}

/*
 * Pure dry-run verifier for the actual dispatched flags & bare-ESC safety gate (zero CGEventPost).
 */
NSDictionary *sc_tap_engine_eval_esc_guard(const char *expr, bool is_down, uint64_t user_mods) {
    sc_slot_binding_t binding;
    sc_parse_slot(expr ?: "", &binding);
    bool is_hold = (binding.kind == SC_SLOT_HOLD);
    CGKeyCode code = 0;
    CGEventFlags flags = 0;
    bool allowed = compute_effective_dispatch_flags(&binding, is_hold, is_down, (CGEventFlags)user_mods, &code, &flags);
    return @{
        @"allowed": [NSNumber numberWithBool:allowed ? YES : NO],
        @"is_hold": [NSNumber numberWithBool:is_hold ? YES : NO],
        @"keycode": @((int)code),
        @"effective_flags": @((unsigned long long)flags),
        @"effective_mod_flags": @((unsigned long long)(flags & kSCModifierFlagsMask)),
        @"configured_mods": @((unsigned long long)binding.modifiers),
    };
}

NSDictionary *sc_tap_engine_status_dict(sc_tap_engine_t *eng, bool plugin_active) {
    @try {
        if (!eng) {
            return @{@"active": [NSNumber numberWithBool:plugin_active ? YES : NO]};
        }
        pthread_mutex_lock(&eng->lock);
        BOOL liveRequested = eng->live_requested ? YES : NO;
        BOOL liveActive = (eng->running && (eng->tap != NULL)) ? YES : NO;
        NSString *lastAction = [NSString stringWithUTF8String:eng->last_action] ?: @"";
        NSString *lastError = [NSString stringWithUTF8String:eng->last_error] ?: @"";
        int upBtn = eng->cfg.up_button;
        int downBtn = eng->cfg.down_button;
        pthread_mutex_unlock(&eng->lock);

        BOOL axTrusted = AXIsProcessTrusted() ? YES : NO;
        return @{
            @"active": [NSNumber numberWithBool:plugin_active ? YES : NO],
            @"live_capture_requested": [NSNumber numberWithBool:liveRequested],
            @"live_tap_active": [NSNumber numberWithBool:liveActive],
            @"accessibility_trusted": [NSNumber numberWithBool:axTrusted],
            @"middle_button_passthrough": [NSNumber numberWithBool:YES],
            @"middle_passthrough_count": @((unsigned long long)atomic_load(&eng->middle_passthrough_count)),
            @"intercepted_count": @((unsigned long long)atomic_load(&eng->intercepted_count)),
            @"action_count": @((unsigned long long)atomic_load(&eng->action_count)),
            @"up_button": @(upBtn),
            @"down_button": @(downBtn),
            @"last_action": lastAction,
            @"last_error": lastError
        };
    } @catch (NSException *ex) {
        return @{
            @"active": [NSNumber numberWithBool:plugin_active ? YES : NO],
            @"last_error": ex.reason ?: @"status exception"
        };
    }
}
