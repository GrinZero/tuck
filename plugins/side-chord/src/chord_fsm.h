#ifndef SIDE_CHORD_FSM_H
#define SIDE_CHORD_FSM_H

#include <stdbool.h>
#include <stdint.h>

#ifdef __cplusplus
extern "C" {
#endif

typedef enum sc_slot_kind {
    SC_SLOT_PASSTHROUGH = 0,
    SC_SLOT_KEY = 1,
    SC_SLOT_HOLD = 2,
    SC_SLOT_REPEAT = 3
} sc_slot_kind_t;

enum {
    SC_MOD_SHIFT = 1u << 0,
    SC_MOD_CTRL  = 1u << 1,
    SC_MOD_ALT   = 1u << 2,
    SC_MOD_CMD   = 1u << 3,
    SC_MOD_FN    = 1u << 4
};

typedef struct sc_slot_binding {
    sc_slot_kind_t kind;
    char expr[64];
    char key_name[48];
    uint32_t modifiers;
} sc_slot_binding_t;

typedef struct sc_config {
    int up_button;
    int down_button;
    uint64_t up_hold_ms;
    uint64_t down_hold_ms;
    uint64_t repeat_interval_ms;
    uint64_t chord_hold_ms;
    sc_slot_binding_t up_tap;
    sc_slot_binding_t up_hold;
    sc_slot_binding_t down_tap;
    sc_slot_binding_t down_hold;
    sc_slot_binding_t chord_tap;
    sc_slot_binding_t chord_hold;
} sc_config_t;

typedef enum sc_action_type {
    SC_ACT_KEY_TAP = 1,
    SC_ACT_HOLD_DOWN = 2,
    SC_ACT_HOLD_UP = 3,
    SC_ACT_PASSTHROUGH = 4
} sc_action_type_t;

typedef struct sc_action_event {
    sc_action_type_t type;
    const char *slot_name;
    sc_slot_binding_t binding;
    bool is_autorepeat;
    uint64_t at_ms;
} sc_action_event_t;

typedef void (*sc_action_cb)(const sc_action_event_t *ev, void *user_data);

typedef struct sc_fsm {
    sc_config_t cfg;
    sc_action_cb cb;
    void *user_data;

    bool is_up_pressed;
    bool is_down_pressed;

    bool up_hold_active;
    bool up_hold_is_hold_mod;
    bool up_hold_is_repeat;

    bool down_hold_active;
    bool down_hold_is_hold_mod;
    bool down_hold_is_repeat;

    bool chord_active;
    bool chord_action_fired;
    bool chord_hold_is_hold_mod;
    bool chord_hold_is_repeat;

    bool consumed_up_until_release;
    bool consumed_down_until_release;

    bool up_timer_armed;
    uint64_t up_timer_at_ms;

    bool down_timer_armed;
    uint64_t down_timer_at_ms;

    bool repeat_timer_armed;
    uint64_t repeat_timer_at_ms;
    int repeat_source; /* 1 = up, 2 = down, 3 = chord */

    bool chord_timer_armed;
    uint64_t chord_timer_at_ms;
} sc_fsm_t;

void sc_config_default(sc_config_t *cfg);
void sc_config_normalize(sc_config_t *cfg);
void sc_parse_slot(const char *expr, sc_slot_binding_t *out);

void sc_fsm_init(sc_fsm_t *fsm, const sc_config_t *cfg, sc_action_cb cb, void *user_data);
void sc_fsm_update_config(sc_fsm_t *fsm, const sc_config_t *cfg, uint64_t now_ms);
bool sc_fsm_should_intercept(const sc_config_t *cfg, int64_t button_number);

void sc_fsm_on_button_down(sc_fsm_t *fsm, int64_t button_number, uint64_t now_ms);
void sc_fsm_on_button_up(sc_fsm_t *fsm, int64_t button_number, uint64_t now_ms);
void sc_fsm_tick(sc_fsm_t *fsm, uint64_t now_ms);
void sc_fsm_reset(sc_fsm_t *fsm, uint64_t now_ms);

/* Returns UINT64_MAX if no timer is currently armed. */
uint64_t sc_fsm_next_deadline_ms(const sc_fsm_t *fsm);

#ifdef __cplusplus
}
#endif

#endif /* SIDE_CHORD_FSM_H */
