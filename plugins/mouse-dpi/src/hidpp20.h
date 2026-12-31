#ifndef TUCK_HIDPP20_H
#define TUCK_HIDPP20_H

#include <stdbool.h>
#include <stddef.h>
#include <stdint.h>

#ifdef __cplusplus
extern "C" {
#endif

#define HIDPP_REPORT_ID_SHORT 0x10
#define HIDPP_REPORT_ID_LONG  0x11
#define HIDPP_LONG_LEN        20
#define HIDPP_FEATURE_ROOT             0x0000
#define HIDPP_FEATURE_ADJ_DPI          0x2201
#define HIDPP_FEATURE_ONBOARD_PROFILES 0x8100
#define HIDPP_SW_ID_DEFAULT   0x0A
#define HIDPP_DEV_DIRECT      0xFF

#define HIDPP_MAX_DISCRETE_DPIS 16

typedef struct hidpp_dpi_caps {
    bool is_range;
    uint16_t min_dpi;
    uint16_t max_dpi;
    uint16_t step;
    uint8_t discrete_count;
    uint16_t discrete_values[HIDPP_MAX_DISCRETE_DPIS];
} hidpp_dpi_caps_t;

/* Builds a 20-byte HID++ 2.0 long report (Report ID 0x11). */
void hidpp20_build_long_report(
    uint8_t out20[HIDPP_LONG_LEN],
    uint8_t dev_idx,
    uint8_t feat_idx,
    uint8_t func_id,
    uint8_t sw_id,
    const uint8_t *params,
    size_t param_len
);

/* Normalizes a macOS IOHID input report (19 bytes without reportID or 20 bytes with reportID) into a 20-byte frame. */
bool hidpp20_normalize_long_report(
    const uint8_t *raw,
    size_t raw_len,
    uint32_t report_id,
    uint8_t out20[HIDPP_LONG_LEN]
);

/* Checks if frame20 matches an in-flight HID++ 2.0 request (normal reply or 0xFF error reply). */
bool hidpp20_match_response(
    const uint8_t frame20[HIDPP_LONG_LEN],
    uint8_t expect_dev_idx,
    uint8_t expect_feat_idx,
    uint8_t expect_func_id,
    uint8_t expect_sw_id,
    bool *out_is_error,
    uint8_t *out_error_code
);

/* Parses Feature 0x2201 getSensorDpiList response payload (bytes 5..19, 15 bytes). */
bool hidpp20_parse_dpi_list(
    const uint8_t *list_bytes,
    size_t list_len,
    hidpp_dpi_caps_t *out_caps
);

/* Validates that parsed DPI capabilities are non-empty and well-formed (never zeroed). */
bool hidpp20_caps_valid(const hidpp_dpi_caps_t *caps);

/* Clamps and snaps requested_dpi to the nearest valid hardware DPI supported by caps. */
uint16_t hidpp20_snap_dpi(const hidpp_dpi_caps_t *caps, uint16_t requested_dpi);

/* Parses Feature 0x2201 getSensorDpi response payload (bytes 4..19). */
bool hidpp20_parse_sensor_dpi(
    const uint8_t frame20[HIDPP_LONG_LEN],
    uint8_t *out_sensor_idx,
    uint16_t *out_current_dpi,
    uint16_t *out_default_dpi
);

/* Human-readable HID++ 2.0 error code description. */
const char *hidpp20_error_string(uint8_t err_code);

#ifdef __cplusplus
}
#endif

#endif /* TUCK_HIDPP20_H */
