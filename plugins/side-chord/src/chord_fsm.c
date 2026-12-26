#include "chord_fsm.h"

#include <ctype.h>
#include <stdio.h>
#include <string.h>

static void copy_lower_trimmed(const char *src, char *dst, size_t cap) {
    if (!dst || cap == 0) {
        return;
    }
    dst[0] = '\0';
    if (!src) {
        return;
    }
    while (*src && isspace((unsigned char)*src)) {
        src++;
    }
    size_t len = strlen(src);
    while (len > 0 && isspace((unsigned char)src[len - 1])) {
        len--;
    }
    if (len >= cap) {
        len = cap - 1;
    }
    for (size_t i = 0; i < len; i++) {
        dst[i] = (char)tolower((unsigned char)src[i]);
    }
    dst[len] = '\0';
}

static void parse_combo(const char *body, char *out_key, size_t key_cap, uint32_t *out_mods) {
    out_key[0] = '\0';
    *out_mods = 0;
    if (!body || !*body) {
        return;
    }
    char buf[64];
    copy_lower_trimmed(body, buf, sizeof(buf));
    char *tok = buf;
    char last_token[48] = {0};
    while (tok && *tok) {
        char *plus = strchr(tok, '+');
        if (plus) {
            *plus = '\0';
        }
        char part[48];
        copy_lower_trimmed(tok, part, sizeof(part));
        if (part[0] != '\0') {
            if (plus != NULL) {
                if (strcmp(part, "cmd") == 0 || strcmp(part, "command") == 0 || strcmp(part, "meta") == 0 || strcmp(part, "super") == 0) {
                    *out_mods |= SC_MOD_CMD;
                } else if (strcmp(part, "shift") == 0) {
                    *out_mods |= SC_MOD_SHIFT;
                } else if (strcmp(part, "ctrl") == 0 || strcmp(part, "control") == 0) {
                    *out_mods |= SC_MOD_CTRL;
                } else if (strcmp(part, "alt") == 0 || strcmp(part, "opt") == 0 || strcmp(part, "option") == 0) {
                    *out_mods |= SC_MOD_ALT;
                } else if (strcmp(part, "fn") == 0) {
                    *out_mods |= SC_MOD_FN;
                } else {
                    snprintf(last_token, sizeof(last_token), "%s", part);
                }
            } else {
                snprintf(last_token, sizeof(last_token), "%s", part);
            }
        }
        tok = plus ? (plus + 1) : NULL;
    }
    snprintf(out_key, key_cap, "%s", last_token);
}

void sc_parse_slot(const char *expr, sc_slot_binding_t *out) {
    if (!out) {
        return;
    }
    memset(out, 0, sizeof(*out));
    char norm[64];
    copy_lower_trimmed(expr, norm, sizeof(norm));
    if (norm[0] == '\0' || strcmp(norm, "passthrough") == 0 || strcmp(norm, "none") == 0) {
        out->kind = SC_SLOT_PASSTHROUGH;
        snprintf(out->expr, sizeof(out->expr), "passthrough");
        return;
    }

    const char *body = norm;
    if (strncmp(norm, "hold:", 5) == 0) {
        out->kind = SC_SLOT_HOLD;
        body = norm + 5;
    } else if (strncmp(norm, "repeat:", 7) == 0) {
        out->kind = SC_SLOT_REPEAT;
        body = norm + 7;
    } else if (strncmp(norm, "key:", 4) == 0) {
        out->kind = SC_SLOT_KEY;
        body = norm + 4;
    } else {
        out->kind = SC_SLOT_KEY;
    }

    parse_combo(body, out->key_name, sizeof(out->key_name), &out->modifiers);
    if (out->key_name[0] == '\0') {
        out->kind = SC_SLOT_PASSTHROUGH;
        snprintf(out->expr, sizeof(out->expr), "passthrough");
        return;
    }
    snprintf(out->expr, sizeof(out->expr), "%s", norm);
}

void sc_config_default(sc_config_t *cfg) {
    if (!cfg) {
        return;
    }
    memset(cfg, 0, sizeof(*cfg));
    cfg->up_button = 4;
    cfg->down_button = 3;
    cfg->up_hold_ms = 190;
    cfg->down_hold_ms = 240;
    cfg->repeat_interval_ms = 45;
    cfg->chord_hold_ms = 240;
    sc_parse_slot("return", &cfg->up_tap);
    sc_parse_slot("hold:fn", &cfg->up_hold);
    sc_parse_slot("delete", &cfg->down_tap);
    sc_parse_slot("repeat:delete", &cfg->down_hold);
    sc_parse_slot("f1", &cfg->chord_tap);
    sc_parse_slot("escape", &cfg->chord_hold);
}

void sc_config_normalize(sc_config_t *cfg) {
    if (!cfg) {
        return;
    }
    /* Button 2 (middle wheel click) is strictly forbidden from interception. */
    if (cfg->up_button <= 2) {
        cfg->up_button = 4;
    }
    if (cfg->down_button <= 2) {
        cfg->down_button = 3;
    }
    if (cfg->up_button == cfg->down_button) {
        cfg->up_button = 4;
        cfg->down_button = 3;
    }
    if (cfg->up_hold_ms < 80) cfg->up_hold_ms = 80;
    if (cfg->up_hold_ms > 1500) cfg->up_hold_ms = 1500;
    if (cfg->down_hold_ms < 100) cfg->down_hold_ms = 100;
    if (cfg->down_hold_ms > 1500) cfg->down_hold_ms = 1500;
    if (cfg->repeat_interval_ms < 20) cfg->repeat_interval_ms = 20;
    if (cfg->repeat_interval_ms > 500) cfg->repeat_interval_ms = 500;
    if (cfg->chord_hold_ms < 120) cfg->chord_hold_ms = 120;
    if (cfg->chord_hold_ms > 1500) cfg->chord_hold_ms = 1500;
}

bool sc_fsm_should_intercept(const sc_config_t *cfg, int64_t button_number) {
    /* First-line hard invariant: middle click (buttonNumber == 2) ALWAYS passes through untouched. */
    if (button_number == 2) {
        return false;
    }
    if (!cfg) {
        return false;
    }
    return (button_number == cfg->up_button) || (button_number == cfg->down_button);
}

static void emit_action(sc_fsm_t *fsm, sc_action_type_t type, const char *slot_name,
                        const sc_slot_binding_t *binding, bool is_autorepeat, uint64_t now_ms) {
    if (!fsm || !fsm->cb || !binding) {
        return;
    }
    sc_action_event_t ev;
    ev.type = type;
    ev.slot_name = slot_name;
    ev.binding = *binding;
    ev.is_autorepeat = is_autorepeat;
    ev.at_ms = now_ms;
    fsm->cb(&ev, fsm->user_data);
}

static void fire_tap_slot(sc_fsm_t *fsm, const char *slot_name, const sc_slot_binding_t *binding, uint64_t now_ms) {
    if (binding->kind == SC_SLOT_PASSTHROUGH) {
        emit_action(fsm, SC_ACT_PASSTHROUGH, slot_name, binding, false, now_ms);
        return;
    }
    emit_action(fsm, SC_ACT_KEY_TAP, slot_name, binding, false, now_ms);
}

static void clear_timers(sc_fsm_t *fsm) {
    fsm->up_timer_armed = false;
    fsm->down_timer_armed = false;
    fsm->repeat_timer_armed = false;
    fsm->repeat_source = 0;
    fsm->chord_timer_armed = false;
}

static void release_active_holds(sc_fsm_t *fsm, uint64_t now_ms) {
    if (fsm->up_hold_is_hold_mod) {
        fsm->up_hold_is_hold_mod = false;
        emit_action(fsm, SC_ACT_HOLD_UP, "up_hold", &fsm->cfg.up_hold, false, now_ms);
    }
    if (fsm->down_hold_is_hold_mod) {
        fsm->down_hold_is_hold_mod = false;
        emit_action(fsm, SC_ACT_HOLD_UP, "down_hold", &fsm->cfg.down_hold, false, now_ms);
    }
    if (fsm->chord_hold_is_hold_mod) {
        fsm->chord_hold_is_hold_mod = false;
        emit_action(fsm, SC_ACT_HOLD_UP, "chord_hold", &fsm->cfg.chord_hold, false, now_ms);
    }
}

void sc_fsm_init(sc_fsm_t *fsm, const sc_config_t *cfg, sc_action_cb cb, void *user_data) {
    memset(fsm, 0, sizeof(*fsm));
    if (cfg) {
        fsm->cfg = *cfg;
    } else {
        sc_config_default(&fsm->cfg);
    }
    sc_config_normalize(&fsm->cfg);
    fsm->cb = cb;
    fsm->user_data = user_data;
}

void sc_fsm_reset(sc_fsm_t *fsm, uint64_t now_ms) {
    if (!fsm) {
        return;
    }
    clear_timers(fsm);
    release_active_holds(fsm, now_ms);
    fsm->is_up_pressed = false;
    fsm->is_down_pressed = false;
    fsm->up_hold_active = false;
    fsm->up_hold_is_repeat = false;
    fsm->down_hold_active = false;
    fsm->down_hold_is_repeat = false;
    fsm->chord_active = false;
    fsm->chord_action_fired = false;
    fsm->chord_hold_is_repeat = false;
    fsm->consumed_up_until_release = false;
    fsm->consumed_down_until_release = false;
}

void sc_fsm_update_config(sc_fsm_t *fsm, const sc_config_t *cfg, uint64_t now_ms) {
    if (!fsm || !cfg) {
        return;
    }
    sc_fsm_reset(fsm, now_ms);
    fsm->cfg = *cfg;
    sc_config_normalize(&fsm->cfg);
}

static void start_chord_cycle(sc_fsm_t *fsm, uint64_t now_ms) {
    fsm->up_timer_armed = false;
    fsm->down_timer_armed = false;
    fsm->repeat_timer_armed = false;
    fsm->repeat_source = 0;

    fsm->chord_active = true;
    fsm->chord_action_fired = false;
    fsm->chord_timer_armed = true;
    fsm->chord_timer_at_ms = now_ms + fsm->cfg.chord_hold_ms;
}

void sc_fsm_on_button_down(sc_fsm_t *fsm, int64_t button_number, uint64_t now_ms) {
    if (!fsm || !sc_fsm_should_intercept(&fsm->cfg, button_number)) {
        return;
    }

    if (button_number == fsm->cfg.up_button) {
        if (fsm->is_up_pressed) {
            return;
        }
        fsm->is_up_pressed = true;

        /* Regression guard: if ▼ is already repeating/holding, consume ▲ until release. */
        if (fsm->down_hold_active) {
            fsm->consumed_up_until_release = true;
            return;
        }

        /* Simultaneous ▲ + ▼ chord while ▼ has not crossed hold threshold yet. */
        if (fsm->is_down_pressed && !fsm->up_hold_active && !fsm->chord_active && !fsm->consumed_down_until_release) {
            start_chord_cycle(fsm, now_ms);
            return;
        }
        if (fsm->chord_active || fsm->up_hold_active || fsm->consumed_down_until_release) {
            if (fsm->consumed_down_until_release) {
                fsm->consumed_up_until_release = true;
            }
            return;
        }

        fsm->up_timer_armed = true;
        fsm->up_timer_at_ms = now_ms + fsm->cfg.up_hold_ms;
    } else if (button_number == fsm->cfg.down_button) {
        if (fsm->is_down_pressed) {
            return;
        }
        fsm->is_down_pressed = true;

        /* Regression guard: if ▲ is already in active hold, consume ▼ until release. */
        if (fsm->up_hold_active) {
            fsm->consumed_down_until_release = true;
            return;
        }

        /* Simultaneous ▲ + ▼ chord while ▲ has not crossed hold threshold yet. */
        if (fsm->is_up_pressed && !fsm->down_hold_active && !fsm->chord_active && !fsm->consumed_up_until_release) {
            start_chord_cycle(fsm, now_ms);
            return;
        }
        if (fsm->chord_active || fsm->down_hold_active || fsm->consumed_up_until_release) {
            if (fsm->consumed_up_until_release) {
                fsm->consumed_down_until_release = true;
            }
            return;
        }

        fsm->down_timer_armed = true;
        fsm->down_timer_at_ms = now_ms + fsm->cfg.down_hold_ms;
    }
}

static void maybe_clear_cycle(sc_fsm_t *fsm) {
    if (!fsm->is_up_pressed && !fsm->is_down_pressed) {
        fsm->chord_active = false;
        fsm->chord_action_fired = false;
        fsm->consumed_up_until_release = false;
        fsm->consumed_down_until_release = false;
    }
}

void sc_fsm_on_button_up(sc_fsm_t *fsm, int64_t button_number, uint64_t now_ms) {
    if (!fsm || !sc_fsm_should_intercept(&fsm->cfg, button_number)) {
        return;
    }

    if (button_number == fsm->cfg.up_button) {
        if (!fsm->is_up_pressed) {
            return;
        }
        fsm->is_up_pressed = false;
        fsm->up_timer_armed = false;
        if (fsm->repeat_source == 1 || fsm->repeat_source == 3) {
            fsm->repeat_timer_armed = false;
            fsm->repeat_source = 0;
        }

        if (fsm->consumed_up_until_release) {
            fsm->consumed_up_until_release = false;
        } else if (fsm->chord_active) {
            fsm->chord_timer_armed = false;
            if (fsm->chord_hold_is_hold_mod) {
                fsm->chord_hold_is_hold_mod = false;
                emit_action(fsm, SC_ACT_HOLD_UP, "chord_hold", &fsm->cfg.chord_hold, false, now_ms);
            } else if (!fsm->chord_action_fired) {
                fsm->chord_action_fired = true;
                fire_tap_slot(fsm, "chord_tap", &fsm->cfg.chord_tap, now_ms);
            }
            fsm->chord_hold_is_repeat = false;
        } else if (fsm->up_hold_active) {
            fsm->up_hold_active = false;
            if (fsm->up_hold_is_hold_mod) {
                fsm->up_hold_is_hold_mod = false;
                emit_action(fsm, SC_ACT_HOLD_UP, "up_hold", &fsm->cfg.up_hold, false, now_ms);
            }
            fsm->up_hold_is_repeat = false;
        } else {
            fire_tap_slot(fsm, "up_tap", &fsm->cfg.up_tap, now_ms);
        }

        maybe_clear_cycle(fsm);
    } else if (button_number == fsm->cfg.down_button) {
        if (!fsm->is_down_pressed) {
            return;
        }
        fsm->is_down_pressed = false;
        fsm->down_timer_armed = false;
        if (fsm->repeat_source == 2 || fsm->repeat_source == 3) {
            fsm->repeat_timer_armed = false;
            fsm->repeat_source = 0;
        }

        if (fsm->consumed_down_until_release) {
            fsm->consumed_down_until_release = false;
        } else if (fsm->chord_active) {
            fsm->chord_timer_armed = false;
            if (fsm->chord_hold_is_hold_mod) {
                fsm->chord_hold_is_hold_mod = false;
                emit_action(fsm, SC_ACT_HOLD_UP, "chord_hold", &fsm->cfg.chord_hold, false, now_ms);
            } else if (!fsm->chord_action_fired) {
                fsm->chord_action_fired = true;
                fire_tap_slot(fsm, "chord_tap", &fsm->cfg.chord_tap, now_ms);
            }
            fsm->chord_hold_is_repeat = false;
        } else if (fsm->down_hold_active) {
            fsm->down_hold_active = false;
            if (fsm->down_hold_is_hold_mod) {
                fsm->down_hold_is_hold_mod = false;
                emit_action(fsm, SC_ACT_HOLD_UP, "down_hold", &fsm->cfg.down_hold, false, now_ms);
            }
            fsm->down_hold_is_repeat = false;
        } else if (!fsm->up_hold_active) {
            fire_tap_slot(fsm, "down_tap", &fsm->cfg.down_tap, now_ms);
        }

        maybe_clear_cycle(fsm);
    }
}

static void trigger_hold_slot(sc_fsm_t *fsm, const char *slot_name, const sc_slot_binding_t *binding,
                              int source_id, bool *is_hold_mod, bool *is_repeat, uint64_t now_ms) {
    switch (binding->kind) {
    case SC_SLOT_PASSTHROUGH:
        emit_action(fsm, SC_ACT_PASSTHROUGH, slot_name, binding, false, now_ms);
        break;
    case SC_SLOT_HOLD:
        *is_hold_mod = true;
        emit_action(fsm, SC_ACT_HOLD_DOWN, slot_name, binding, false, now_ms);
        break;
    case SC_SLOT_REPEAT:
        *is_repeat = true;
        emit_action(fsm, SC_ACT_KEY_TAP, slot_name, binding, false, now_ms);
        fsm->repeat_timer_armed = true;
        fsm->repeat_source = source_id;
        fsm->repeat_timer_at_ms = now_ms + fsm->cfg.repeat_interval_ms;
        break;
    case SC_SLOT_KEY:
        emit_action(fsm, SC_ACT_KEY_TAP, slot_name, binding, false, now_ms);
        break;
    }
}

void sc_fsm_tick(sc_fsm_t *fsm, uint64_t now_ms) {
    if (!fsm) {
        return;
    }

    if (fsm->chord_timer_armed && now_ms >= fsm->chord_timer_at_ms) {
        uint64_t fire_at = fsm->chord_timer_at_ms;
        fsm->chord_timer_armed = false;
        if (fsm->chord_active && fsm->is_up_pressed && fsm->is_down_pressed && !fsm->chord_action_fired) {
            fsm->chord_action_fired = true;
            trigger_hold_slot(fsm, "chord_hold", &fsm->cfg.chord_hold, 3,
                              &fsm->chord_hold_is_hold_mod, &fsm->chord_hold_is_repeat, fire_at);
        }
    }

    if (fsm->up_timer_armed && now_ms >= fsm->up_timer_at_ms) {
        uint64_t fire_at = fsm->up_timer_at_ms;
        fsm->up_timer_armed = false;
        if (fsm->is_up_pressed && !fsm->is_down_pressed && !fsm->chord_active && !fsm->consumed_up_until_release) {
            fsm->up_hold_active = true;
            trigger_hold_slot(fsm, "up_hold", &fsm->cfg.up_hold, 1,
                              &fsm->up_hold_is_hold_mod, &fsm->up_hold_is_repeat, fire_at);
        }
    }

    if (fsm->down_timer_armed && now_ms >= fsm->down_timer_at_ms) {
        uint64_t fire_at = fsm->down_timer_at_ms;
        fsm->down_timer_armed = false;
        if (fsm->is_down_pressed && !fsm->is_up_pressed && !fsm->chord_active && !fsm->consumed_down_until_release) {
            fsm->down_hold_active = true;
            trigger_hold_slot(fsm, "down_hold", &fsm->cfg.down_hold, 2,
                              &fsm->down_hold_is_hold_mod, &fsm->down_hold_is_repeat, fire_at);
        }
    }

    /* Advance repeat timer deterministically (cap loop for safety on huge simulated jumps). */
    int guard = 0;
    while (fsm->repeat_timer_armed && now_ms >= fsm->repeat_timer_at_ms && guard < 128) {
        guard++;
        uint64_t fire_at = fsm->repeat_timer_at_ms;
        if (fsm->repeat_source == 1 && fsm->is_up_pressed && fsm->up_hold_is_repeat) {
            emit_action(fsm, SC_ACT_KEY_TAP, "up_hold", &fsm->cfg.up_hold, true, fire_at);
            fsm->repeat_timer_at_ms = fire_at + fsm->cfg.repeat_interval_ms;
        } else if (fsm->repeat_source == 2 && fsm->is_down_pressed && fsm->down_hold_is_repeat) {
            emit_action(fsm, SC_ACT_KEY_TAP, "down_hold", &fsm->cfg.down_hold, true, fire_at);
            fsm->repeat_timer_at_ms = fire_at + fsm->cfg.repeat_interval_ms;
        } else if (fsm->repeat_source == 3 && fsm->is_up_pressed && fsm->is_down_pressed && fsm->chord_hold_is_repeat) {
            emit_action(fsm, SC_ACT_KEY_TAP, "chord_hold", &fsm->cfg.chord_hold, true, fire_at);
            fsm->repeat_timer_at_ms = fire_at + fsm->cfg.repeat_interval_ms;
        } else {
            fsm->repeat_timer_armed = false;
            fsm->repeat_source = 0;
            break;
        }
    }
}

uint64_t sc_fsm_next_deadline_ms(const sc_fsm_t *fsm) {
    if (!fsm) {
        return UINT64_MAX;
    }
    uint64_t earliest = UINT64_MAX;
    if (fsm->up_timer_armed && fsm->up_timer_at_ms < earliest) earliest = fsm->up_timer_at_ms;
    if (fsm->down_timer_armed && fsm->down_timer_at_ms < earliest) earliest = fsm->down_timer_at_ms;
    if (fsm->chord_timer_armed && fsm->chord_timer_at_ms < earliest) earliest = fsm->chord_timer_at_ms;
    if (fsm->repeat_timer_armed && fsm->repeat_timer_at_ms < earliest) earliest = fsm->repeat_timer_at_ms;
    return earliest;
}
