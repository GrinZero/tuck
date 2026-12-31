#import <ApplicationServices/ApplicationServices.h>
#import <CoreFoundation/CoreFoundation.h>
#import <CoreGraphics/CoreGraphics.h>
#import <Foundation/Foundation.h>

#include "chord_fsm.h"

#include <mach/mach_time.h>
#include <pthread.h>
#include <stdatomic.h>
#include <string.h>

typedef void (*sc_action_notify_fn)(const char *slot_name, const char *expr, const char *action_kind, uint64_t activation_epoch, void *ctx);

typedef struct sc_tap_engine {
    pthread_mutex_t lock;
    sc_fsm_t fsm;
    sc_config_t cfg;

    bool live_requested;
    bool running;
    bool stop_requested;
    pthread_t thread;
    CFRunLoopRef runloop;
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
    static mach_timebase_info_data_t tb = {0, 0};
    if (tb.denom == 0) {
        mach_timebase_info(&tb);
    }
    uint64_t t = mach_absolute_time();
    return (t * tb.numer) / (tb.denom * 1000000ULL);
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

static void synth_key_tap(sc_tap_engine_t *eng, const sc_slot_binding_t *binding, bool is_autorepeat) {
    CGKeyCode code = 0;
    bool is_fn = false;
    if (!lookup_keycode(binding->key_name, &code, &is_fn)) {
        return;
    }
    /* Safety invariant: never broadcast a bare ESC (keyCode 53 with no modifiers) to the system. */
    if (code == 53 && binding->modifiers == 0) {
        return;
    }
    CGEventRef down = CGEventCreateKeyboardEvent(eng->event_source, code, true);
    CGEventRef up = CGEventCreateKeyboardEvent(eng->event_source, code, false);
    if (!down || !up) {
        if (down) CFRelease(down);
        if (up) CFRelease(up);
        return;
    }
    CGEventFlags flags = binding->modifiers != 0 ? mods_to_cgflags(binding->modifiers) : current_user_modifiers();
    if (is_fn) {
        flags |= kCGEventFlagMaskSecondaryFn;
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
    CGKeyCode code = 0;
    bool is_fn = false;
    if (!lookup_keycode(binding->key_name, &code, &is_fn)) {
        return;
    }
    CGEventRef ev = CGEventCreateKeyboardEvent(eng->event_source, code, is_down);
    if (!ev) {
        return;
    }
    CGEventFlags flags = current_user_modifiers();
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
    snprintf(eng->last_action, sizeof(eng->last_action), "%s -> %s (%s)",
             ev->slot_name ? ev->slot_name : "slot", ev->binding.expr, kind_str);
    if (eng->notify_fn) {
        // Dispatch host event notification asynchronously off the real-time CGEventTap critical path,
        // stamped with activation_epoch so deactivated or re-activated lifecycles drop stale events safely.
        sc_action_notify_fn fn = eng->notify_fn;
        void *nctx = eng->notify_ctx;
        uint64_t epoch = (uint64_t)atomic_load(&eng->activation_epoch);
        NSString *slotCopy = [NSString stringWithUTF8String:(ev->slot_name ? ev->slot_name : "slot")] ?: @"slot";
        NSString *exprCopy = [NSString stringWithUTF8String:ev->binding.expr] ?: @"";
        NSString *kindCopy = [NSString stringWithUTF8String:kind_str] ?: @"tap";
        dispatch_async(sc_notify_queue(), ^{
            fn(slotCopy.UTF8String, exprCopy.UTF8String, kindCopy.UTF8String, epoch, nctx);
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
    pthread_mutex_lock(&eng->lock);
    sc_fsm_tick(&eng->fsm, monotonic_ms());
    reschedule_timer_locked(eng);
    pthread_mutex_unlock(&eng->lock);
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

    if (type == kCGEventTapDisabledByTimeout || type == kCGEventTapDisabledByUserInput) {
        pthread_mutex_lock(&eng->lock);
        sc_fsm_reset(&eng->fsm, monotonic_ms());
        if (eng->tap) {
            CGEventTapEnable(eng->tap, true);
        }
        reschedule_timer_locked(eng);
        pthread_mutex_unlock(&eng->lock);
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
    if (type == kCGEventOtherMouseDown) {
        sc_fsm_on_button_down(&eng->fsm, btn, now);
        reschedule_timer_locked(eng);
        pthread_mutex_unlock(&eng->lock);
        return NULL;
    } else if (type == kCGEventOtherMouseUp) {
        sc_fsm_on_button_up(&eng->fsm, btn, now);
        reschedule_timer_locked(eng);
        pthread_mutex_unlock(&eng->lock);
        return NULL;
    } else if (type == kCGEventOtherMouseDragged) {
        pthread_mutex_unlock(&eng->lock);
        return NULL;
    }
    pthread_mutex_unlock(&eng->lock);
    return event;
}

static void *tap_thread_main(void *arg) {
    sc_tap_engine_t *eng = (sc_tap_engine_t *)arg;
    @autoreleasepool {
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

        pthread_mutex_lock(&eng->lock);
        eng->runloop = rl;
        eng->tap = tap;
        eng->tap_source = src;
        eng->deadline_timer = timer;
        eng->last_error[0] = '\0';
        bool already_stopped = eng->stop_requested;
        pthread_mutex_unlock(&eng->lock);

        CFRunLoopAddSource(rl, src, kCFRunLoopCommonModes);
        CFRunLoopAddTimer(rl, timer, kCFRunLoopCommonModes);
        if (!already_stopped) {
            CGEventTapEnable(tap, true);
            CFRunLoopRun();
        }

        pthread_mutex_lock(&eng->lock);
        sc_fsm_reset(&eng->fsm, monotonic_ms());
        CGEventTapEnable(tap, false);
        CFRunLoopRemoveTimer(rl, timer, kCFRunLoopCommonModes);
        CFRunLoopRemoveSource(rl, src, kCFRunLoopCommonModes);
        CFRelease(timer);
        CFRelease(src);
        CFRelease(tap);
        eng->deadline_timer = NULL;
        eng->tap_source = NULL;
        eng->tap = NULL;
        eng->runloop = NULL;
        eng->running = false;
        pthread_mutex_unlock(&eng->lock);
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
    bool was_running = eng->running;
    eng->stop_requested = true;
    CFRunLoopRef rl = eng->runloop;
    pthread_t th = eng->thread;
    pthread_mutex_unlock(&eng->lock);

    if (was_running) {
        if (rl) {
            CFRunLoopStop(rl);
        }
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
    eng->live_requested = enable_live;
    bool is_running = eng->running;
    pthread_mutex_unlock(&eng->lock);

    if (!enable_live) {
        if (is_running) {
            sc_tap_engine_stop(eng);
        }
        pthread_mutex_lock(&eng->lock);
        eng->last_error[0] = '\0';
        pthread_mutex_unlock(&eng->lock);
        return true;
    }

    if (!AXIsProcessTrusted()) {
        if (is_running) {
            sc_tap_engine_stop(eng);
        }
        pthread_mutex_lock(&eng->lock);
        snprintf(eng->last_error, sizeof(eng->last_error),
                 "Accessibility permission required before live CGEventTap can start");
        pthread_mutex_unlock(&eng->lock);
        return false;
    }

    if (!is_running) {
        pthread_mutex_lock(&eng->lock);
        if (!eng->running) {
            eng->running = true;
            eng->stop_requested = false;
            if (pthread_create(&eng->thread, NULL, tap_thread_main, eng) != 0) {
                eng->running = false;
                snprintf(eng->last_error, sizeof(eng->last_error), "failed to start event tap thread");
                pthread_mutex_unlock(&eng->lock);
                return false;
            }
        }
        pthread_mutex_unlock(&eng->lock);
    }
    return true;
}

NSDictionary *sc_tap_engine_status_dict(sc_tap_engine_t *eng, bool plugin_active) {
    if (!eng) {
        return @{@"active": [NSNumber numberWithBool:plugin_active ? YES : NO]};
    }
    pthread_mutex_lock(&eng->lock);
    BOOL liveRequested = eng->live_requested ? YES : NO;
    BOOL liveActive = (eng->running && (eng->tap != NULL)) ? YES : NO;
    NSString *lastAction = [NSString stringWithUTF8String:eng->last_action];
    NSString *lastError = [NSString stringWithUTF8String:eng->last_error];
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
        @"last_action": lastAction ?: @"",
        @"last_error": lastError ?: @""
    };
}
