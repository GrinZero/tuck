#include "hidpp20.h"

#include <string.h>

void hidpp20_build_long_report(
    uint8_t out20[HIDPP_LONG_LEN],
    uint8_t dev_idx,
    uint8_t feat_idx,
    uint8_t func_id,
    uint8_t sw_id,
    const uint8_t *params,
    size_t param_len
) {
    memset(out20, 0, HIDPP_LONG_LEN);
    out20[0] = HIDPP_REPORT_ID_LONG;
    out20[1] = dev_idx;
    out20[2] = feat_idx;
    out20[3] = (uint8_t)(((func_id & 0x0F) << 4) | (sw_id & 0x0F));
    if (params && param_len > 0) {
        size_t n = param_len > 16 ? 16 : param_len;
        memcpy(out20 + 4, params, n);
    }
}

bool hidpp20_normalize_long_report(
    const uint8_t *raw,
    size_t raw_len,
    uint32_t report_id,
    uint8_t out20[HIDPP_LONG_LEN]
) {
    if (!raw || !out20) {
        return false;
    }
    if (raw_len == HIDPP_LONG_LEN && raw[0] == HIDPP_REPORT_ID_LONG) {
        memcpy(out20, raw, HIDPP_LONG_LEN);
        return true;
    }
    if (raw_len == (HIDPP_LONG_LEN - 1) && report_id == HIDPP_REPORT_ID_LONG) {
        out20[0] = HIDPP_REPORT_ID_LONG;
        memcpy(out20 + 1, raw, HIDPP_LONG_LEN - 1);
        return true;
    }
    if (raw_len == 7 && raw[0] == HIDPP_REPORT_ID_SHORT) {
        memset(out20, 0, HIDPP_LONG_LEN);
        memcpy(out20, raw, 7);
        return true;
    }
    if (raw_len == 6 && report_id == HIDPP_REPORT_ID_SHORT) {
        memset(out20, 0, HIDPP_LONG_LEN);
        out20[0] = HIDPP_REPORT_ID_SHORT;
        memcpy(out20 + 1, raw, 6);
        return true;
    }
    return false;
}

bool hidpp20_match_response(
    const uint8_t frame20[HIDPP_LONG_LEN],
    uint8_t expect_dev_idx,
    uint8_t expect_feat_idx,
    uint8_t expect_func_id,
    uint8_t expect_sw_id,
    bool *out_is_error,
    uint8_t *out_error_code
) {
    if (!frame20) {
        return false;
    }
    if (out_is_error) *out_is_error = false;
    if (out_error_code) *out_error_code = 0;

    bool dev_ok = (frame20[1] == expect_dev_idx) ||
                  (expect_dev_idx == HIDPP_DEV_DIRECT && frame20[1] == 0x00);
    if (!dev_ok) {
        return false;
    }

    uint8_t expect_func_sw = (uint8_t)(((expect_func_id & 0x0F) << 4) | (expect_sw_id & 0x0F));

    /* HID++ 2.0 error report: [reportID, devIdx, 0xFF, origFeatIdx, origFuncSw, errCode, ...] */
    if (frame20[2] == 0xFF && frame20[3] == expect_feat_idx && frame20[4] == expect_func_sw) {
        if (out_is_error) *out_is_error = true;
        if (out_error_code) *out_error_code = frame20[5];
        return true;
    }

    /* HID++ 1.0 error report: [0x10, devIdx, 0x8F, origSubId, origAddr, errCode, 0] */
    if (frame20[0] == HIDPP_REPORT_ID_SHORT && frame20[2] == 0x8F && frame20[3] == expect_feat_idx) {
        if (out_is_error) *out_is_error = true;
        if (out_error_code) *out_error_code = frame20[5];
        return true;
    }

    /* Normal HID++ 2.0 response */
    if (frame20[2] == expect_feat_idx && frame20[3] == expect_func_sw) {
        return true;
    }

    return false;
}

static void sort_u16_asc(uint16_t *arr, uint8_t n) {
    for (uint8_t i = 1; i < n; i++) {
        uint16_t key = arr[i];
        int j = (int)i - 1;
        while (j >= 0 && arr[j] > key) {
            arr[j + 1] = arr[j];
            j--;
        }
        arr[j + 1] = key;
    }
}

bool hidpp20_parse_dpi_list(
    const uint8_t *list_bytes,
    size_t list_len,
    hidpp_dpi_caps_t *out_caps
) {
    if (!list_bytes || !out_caps || list_len < 2) {
        return false;
    }
    memset(out_caps, 0, sizeof(*out_caps));

    uint16_t raw_vals[HIDPP_MAX_DISCRETE_DPIS];
    uint8_t raw_count = 0;

    for (size_t i = 0; i + 1 < list_len && raw_count < HIDPP_MAX_DISCRETE_DPIS; i += 2) {
        uint16_t v = (uint16_t)(((uint16_t)list_bytes[i] << 8) | list_bytes[i + 1]);
        if (v == 0) {
            break;
        }
        raw_vals[raw_count++] = v;
    }

    if (raw_count == 0) {
        return false;
    }

    /* Check for Logitech HID++ 2.0 range encoding: [min, 0xE000 | step, max] */
    if (raw_count >= 3 && (raw_vals[1] & 0xE000) == 0xE000) {
        uint16_t min_v = raw_vals[0];
        uint16_t step_v = (uint16_t)(raw_vals[1] & 0x1FFF);
        uint16_t max_v = raw_vals[2];
        if (min_v > 0 && step_v > 0 && max_v >= min_v) {
            out_caps->is_range = true;
            out_caps->min_dpi = min_v;
            out_caps->max_dpi = max_v;
            out_caps->step = step_v;
            return true;
        }
    }

    /* Otherwise treat as discrete DPI values (ignore any stray step markers) */
    uint8_t n = 0;
    for (uint8_t i = 0; i < raw_count && n < HIDPP_MAX_DISCRETE_DPIS; i++) {
        if ((raw_vals[i] & 0xE000) == 0xE000) {
            continue;
        }
        out_caps->discrete_values[n++] = raw_vals[i];
    }
    if (n == 0) {
        return false;
    }
    sort_u16_asc(out_caps->discrete_values, n);
    out_caps->is_range = false;
    out_caps->discrete_count = n;
    out_caps->min_dpi = out_caps->discrete_values[0];
    out_caps->max_dpi = out_caps->discrete_values[n - 1];
    out_caps->step = 0;
    return true;
}

bool hidpp20_caps_valid(const hidpp_dpi_caps_t *caps) {
    if (!caps) {
        return false;
    }
    if (caps->is_range) {
        return caps->min_dpi > 0 && caps->max_dpi >= caps->min_dpi && caps->step > 0;
    }
    return caps->discrete_count > 0 && caps->discrete_values[0] > 0;
}

uint16_t hidpp20_snap_dpi(const hidpp_dpi_caps_t *caps, uint16_t requested_dpi) {
    if (!caps) {
        return requested_dpi;
    }
    if (caps->is_range) {
        if (requested_dpi <= caps->min_dpi) {
            return caps->min_dpi;
        }
        if (requested_dpi >= caps->max_dpi) {
            return caps->max_dpi;
        }
        if (caps->step == 0) {
            return requested_dpi;
        }
        uint32_t offset = (uint32_t)(requested_dpi - caps->min_dpi);
        uint32_t steps = (offset + (uint32_t)(caps->step / 2)) / (uint32_t)caps->step;
        uint32_t snapped = (uint32_t)caps->min_dpi + steps * (uint32_t)caps->step;
        if (snapped > caps->max_dpi) {
            snapped = caps->max_dpi;
        }
        return (uint16_t)snapped;
    }

    if (caps->discrete_count == 0) {
        return requested_dpi;
    }
    uint16_t best = caps->discrete_values[0];
    uint32_t best_diff = (requested_dpi > best) ? (uint32_t)(requested_dpi - best) : (uint32_t)(best - requested_dpi);
    for (uint8_t i = 1; i < caps->discrete_count; i++) {
        uint16_t cand = caps->discrete_values[i];
        uint32_t diff = (requested_dpi > cand) ? (uint32_t)(requested_dpi - cand) : (uint32_t)(cand - requested_dpi);
        if (diff < best_diff) {
            best = cand;
            best_diff = diff;
        }
    }
    return best;
}

bool hidpp20_parse_sensor_dpi(
    const uint8_t frame20[HIDPP_LONG_LEN],
    uint8_t *out_sensor_idx,
    uint16_t *out_current_dpi,
    uint16_t *out_default_dpi
) {
    if (!frame20) {
        return false;
    }
    if (out_sensor_idx) *out_sensor_idx = frame20[4];
    uint16_t cur = (uint16_t)(((uint16_t)frame20[5] << 8) | frame20[6]);
    uint16_t def = (uint16_t)(((uint16_t)frame20[7] << 8) | frame20[8]);
    if (cur == 0) {
        return false;
    }
    if (out_current_dpi) *out_current_dpi = cur;
    if (out_default_dpi) *out_default_dpi = def;
    return true;
}

const char *hidpp20_error_string(uint8_t err_code) {
    switch (err_code) {
    case 0x00: return "NoError";
    case 0x01: return "Unknown";
    case 0x02: return "InvalidArgument";
    case 0x03: return "OutOfRange";
    case 0x04: return "HWError";
    case 0x05: return "LogiTechInternal";
    case 0x06: return "InvalidFeatureIndex";
    case 0x07: return "InvalidFunctionID";
    case 0x08: return "Busy";
    case 0x09: return "Unsupported";
    default:   return "HIDPPError";
    }
}
