//go:build darwin

package menubar_test

import (
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/pocketlake/tuck/internal/plugins/menubar"
	"github.com/pocketlake/tuck/internal/sysbridge"
)

func assertJSONKeysAreBooleans(t *testing.T, context string, raw map[string]any, keys []string) {
	t.Helper()
	for _, k := range keys {
		val, exists := raw[k]
		if !exists {
			continue
		}
		if _, ok := val.(bool); !ok {
			t.Errorf("%s: key %q serialized as %T (%v), want JSON bool", context, k, val, val)
		}
	}
}

// TestLiveDylibMenuBarJSONContractUnmarshal executes the real compiled libtuck_sys.dylib
// read-only JSON probes and verifies every boolean field serializes as a real JSON bool
// (never 0/1 int) and unmarshals cleanly into Tuck's Go structs, including real live WID capture.
func TestLiveDylibMenuBarJSONContractUnmarshal(t *testing.T) {
	// 1. Live geometry snapshot (catches Objective-C @(a || b) -> int 0/1 regression on conflict_detected).
	rawGeom, err := sysbridge.MenuBarProbeGeometryJSON()
	if err != nil {
		t.Fatalf("MenuBarProbeGeometryJSON failed: %v", err)
	}
	var genericGeom map[string]any
	if err := json.Unmarshal([]byte(rawGeom), &genericGeom); err != nil {
		t.Fatalf("geometry JSON invalid: %v\nraw=%s", err, rawGeom)
	}
	assertJSONKeysAreBooleans(t, "probe_geometry", genericGeom, []string{
		"screen_capture_access",
		"accessibility_trusted",
		"menu_bar_auto_hide",
		"conflict_detected",
		"separator_found",
		"separator_on_screen",
		"spacer_found",
		"spacer_on_screen",
		"spacer_order_valid",
		"always_hidden_sep_found",
		"always_hidden_sep_on_screen",
		"always_hidden_spacer_found",
		"always_hidden_spacer_on_screen",
		"alt_drag_available",
		"alt_spacer_found",
	})
	if itemsAny, ok := genericGeom["items"].([]any); ok {
		for idx, it := range itemsAny {
			if m, ok := it.(map[string]any); ok {
				assertJSONKeysAreBooleans(t, "probe_geometry.items", m, []string{
					"on_screen",
					"immovable",
					"has_real_pixels",
					"alt_on_screen",
				})
			} else {
				t.Fatalf("probe_geometry.items[%d] is %T, want object", idx, it)
			}
		}
	}

	var snap menubar.LiveSnapshot
	if err := json.Unmarshal([]byte(rawGeom), &snap); err != nil {
		t.Fatalf("json.Unmarshal into LiveSnapshot failed: %v\nraw=%s", err, rawGeom)
	}
	for _, it := range snap.Items {
		if menubar.IsHelperProcessIdentity(it.BundleID) ||
			menubar.IsHelperProcessIdentity(it.Title) ||
			menubar.IsHelperProcessIdentity(it.Owner) {
			t.Errorf("live geometry probe leaked background helper process: %+v", it)
		}
		if menubar.IsTuckOwnItem(it) {
			t.Errorf("live geometry probe leaked Tuck own status item: %+v", it)
		}
		if it.OwnerPID <= 0 {
			t.Errorf("live geometry probe item missing real CG owner_pid: %+v", it)
		}
	}

	// 2. Live read-only AX identity resolver JSON contract.
	rawAX, err := sysbridge.MenuBarResolveAXJSON(600)
	if err != nil {
		t.Fatalf("MenuBarResolveAXJSON failed: %v", err)
	}
	var genericAX map[string]any
	if err := json.Unmarshal([]byte(rawAX), &genericAX); err != nil {
		t.Fatalf("resolve_ax JSON invalid: %v\nraw=%s", err, rawAX)
	}
	assertJSONKeysAreBooleans(t, "resolve_ax", genericAX, []string{"trusted"})
	var axResp struct {
		Trusted    bool                          `json:"trusted"`
		Identities map[string]menubar.AXIdentity `json:"identities"`
	}
	if err := json.Unmarshal([]byte(rawAX), &axResp); err != nil {
		t.Fatalf("json.Unmarshal resolve_ax failed: %v\nraw=%s", err, rawAX)
	}

	// 3. Live icon capture contract with REAL live WIDs + a bogus nonexistent WID (999999999)
	// verifying that every icon entry serializes real JSON bools AND a NULL CGWindowListCreateImage
	// capture failure NEVER sets empty_on_screen=true.
	reqWIDs := make([]string, 0, len(snap.Items)+1)
	onScreenWIDs := make(map[string]bool)
	for _, it := range snap.Items {
		if it.WindowID == 0 {
			continue
		}
		s := strconv.FormatUint(uint64(it.WindowID), 10)
		reqWIDs = append(reqWIDs, s)
		if it.OnScreen {
			onScreenWIDs[s] = true
		}
	}
	const bogusWID = "999999999"
	reqWIDs = append(reqWIDs, bogusWID)

	rawCap, err := sysbridge.MenuBarCaptureIconsJSON(strings.Join(reqWIDs, ","))
	if err != nil {
		t.Fatalf("MenuBarCaptureIconsJSON failed: %v", err)
	}
	var genericCap map[string]any
	if err := json.Unmarshal([]byte(rawCap), &genericCap); err != nil {
		t.Fatalf("capture_icons JSON invalid: %v\nraw=%s", err, rawCap)
	}
	assertJSONKeysAreBooleans(t, "capture_icons", genericCap, []string{"screen_capture_access"})
	var capResp struct {
		ScreenCaptureAccess bool `json:"screen_capture_access"`
		Icons               map[string]struct {
			PNGB64        string `json:"png_b64"`
			HasRealPixels bool   `json:"has_real_pixels"`
			EmptyOnScreen bool   `json:"empty_on_screen"`
			Source        string `json:"source"`
		} `json:"icons"`
	}
	if err := json.Unmarshal([]byte(rawCap), &capResp); err != nil {
		t.Fatalf("json.Unmarshal capture_icons failed: %v\nraw=%s", err, rawCap)
	}
	if iconsMap, ok := genericCap["icons"].(map[string]any); ok {
		if len(iconsMap) == 0 {
			t.Fatalf("capture_icons returned empty icons map for non-empty WIDs %v", reqWIDs)
		}
		for wid, v := range iconsMap {
			if m, ok := v.(map[string]any); ok {
				assertJSONKeysAreBooleans(t, "capture_icons.icons["+wid+"]", m, []string{"has_real_pixels", "empty_on_screen"})
			}
		}
	}
	if bogus, ok := capResp.Icons[bogusWID]; !ok {
		t.Fatalf("capture_icons missing entry for bogus WID %s", bogusWID)
	} else if bogus.EmptyOnScreen {
		t.Fatalf("P1-1 regression: failed NULL capture for nonexistent WID %s must NOT set empty_on_screen=true: %+v", bogusWID, bogus)
	}
	if capResp.ScreenCaptureAccess {
		for wid := range onScreenWIDs {
			ic, ok := capResp.Icons[wid]
			if !ok {
				t.Errorf("capture_icons missing entry for live on-screen WID %s", wid)
				continue
			}
			if ic.EmptyOnScreen {
				t.Errorf("live real on-screen menu bar icon WID %s unexpectedly flagged empty_on_screen=true: %+v", wid, ic)
			}
		}
	}

	// 4. Read-only user idle timer contract (must never touch cursor or return negative duration).
	idleMs := sysbridge.MenuBarUserIdleMs()
	if idleMs < 0 {
		t.Fatalf("MenuBarUserIdleMs returned negative value %d", idleMs)
	}
}

// TestLiveDylibNativePhantomFilterRules directly verifies the compiled ObjC production helpers
// in libtuck_sys.dylib for P1-1 (NULL vs verified transparent vs opaque CGImage),
// P1-2 (Electron/XPC helpers blocked while legitimate com.vpn.helper preserved), and
// P1-3 (same-slot on-screen candidates both retained before AX/pixel evidence).
func TestLiveDylibNativePhantomFilterRules(t *testing.T) {
	raw, err := sysbridge.MenuBarVerifyPhantomRulesJSON()
	if err != nil {
		t.Fatalf("MenuBarVerifyPhantomRulesJSON failed: %v", err)
	}
	var res struct {
		NullPNGPresent         bool            `json:"null_png_present"`
		NullMarkedEmpty        bool            `json:"null_marked_empty"`
		TransparentPNGPresent  bool            `json:"transparent_png_present"`
		TransparentMarkedEmpty bool            `json:"transparent_marked_empty"`
		OpaquePNGPresent       bool            `json:"opaque_png_present"`
		OpaqueMarkedEmpty      bool            `json:"opaque_marked_empty"`
		HelperChecks           map[string]bool `json:"helper_checks"`
		SameSlotBothOnWIDs     []uint32        `json:"same_slot_both_on_wids"`
		SameSlotMixedWIDs      []uint32        `json:"same_slot_mixed_wids"`
		PositionSanitizeChecks struct {
			MissingTrayResetDividers         bool     `json:"missing_tray_reset_dividers"`
			MissingTrayRemoveCount           int      `json:"missing_tray_remove_count"`
			BadTrayOnlyResetDividers         bool     `json:"bad_tray_only_reset_dividers"`
			BadTrayOnlyRemoveKeys            []string `json:"bad_tray_only_remove_keys"`
			InvertedDividerReset             bool     `json:"inverted_divider_reset_dividers"`
			InvertedDividerRemoveCount       int      `json:"inverted_divider_remove_count"`
			NonNumericStringResetDividers    bool     `json:"non_numeric_string_reset_dividers"`
			TrailingGarbageStringResetDivs   bool     `json:"trailing_garbage_string_reset_dividers"`
			BoolNumberResetDividers          bool     `json:"bool_number_reset_dividers"`
			ValidNumericStringResetDividers  bool     `json:"valid_numeric_string_reset_dividers"`
		} `json:"position_sanitize_checks"`
		OrderVerifyChecks struct {
			FirstAnomalyDefers    bool `json:"first_anomaly_defers"`
			TransientRecoveryOK   bool `json:"transient_recovery_ok"`
			SecondConfirmRebuilds bool `json:"second_confirm_rebuilds"`
			CooldownSkipsRebuild  bool `json:"cooldown_skips_rebuild"`
		} `json:"order_verify_checks"`
		RebuildSizeChecks struct {
			CollapsedSepLen      float64 `json:"collapsed_sep_len"`
			CollapsedSpacerLen   float64 `json:"collapsed_spacer_len"`
			CollapsedAHSepLen    float64 `json:"collapsed_ah_sep_len"`
			CollapsedAHSpacerLen float64 `json:"collapsed_ah_spacer_len"`
			AnchoredSepLen       float64 `json:"anchored_sep_len"`
			AnchoredSpacerLen    float64 `json:"anchored_spacer_len"`
			AnchoredAHSepLen     float64 `json:"anchored_ah_sep_len"`
			AnchoredAHSpacerLen  float64 `json:"anchored_ah_spacer_len"`
		} `json:"rebuild_size_checks"`
	}
	if err := json.Unmarshal([]byte(raw), &res); err != nil {
		t.Fatalf("unmarshal native phantom rules JSON failed: %v\nraw=%s", err, raw)
	}

	// P1-1 checks
	if res.NullPNGPresent || res.NullMarkedEmpty {
		t.Fatalf("P1-1: NULL CGImage must produce png=false, empty=false; got png=%v empty=%v", res.NullPNGPresent, res.NullMarkedEmpty)
	}
	if res.TransparentPNGPresent || !res.TransparentMarkedEmpty {
		t.Fatalf("P1-1: verified 32x32 transparent CGImage must produce png=false, empty=true; got png=%v empty=%v", res.TransparentPNGPresent, res.TransparentMarkedEmpty)
	}
	if !res.OpaquePNGPresent || res.OpaqueMarkedEmpty {
		t.Fatalf("P1-1: opaque 32x32 CGImage must produce png=true, empty=false; got png=%v empty=%v", res.OpaquePNGPresent, res.OpaqueMarkedEmpty)
	}

	// P1-2 checks
	wantHelpers := map[string]bool{
		"electron_lark_helper":       true,
		"electron_lark_renderer":     true,
		"helper_network":             true,
		"safari_autofill_helper":     true,
		"xpc_service":                true,
		"vpn_helper_blocked":         false,
		"onepassword_helper_blocked": false,
	}
	for k, want := range wantHelpers {
		if got := res.HelperChecks[k]; got != want {
			t.Errorf("P1-2: native helper check %q = %v, want %v (all=%+v)", k, got, want, res.HelperChecks)
		}
	}

	// P1-3 checks
	if !slices.Equal(res.SameSlotBothOnWIDs, []uint32{100, 500}) {
		t.Fatalf("P1-3: native geometry overlap filter must retain both same-slot on-screen candidates [100 500], got %v", res.SameSlotBothOnWIDs)
	}
	if !slices.Equal(res.SameSlotMixedWIDs, []uint32{501}) {
		t.Fatalf("P1-3: native geometry overlap filter must drop off-screen shadow overlapping on-screen window [501], got %v", res.SameSlotMixedWIDs)
	}

	// 4. Divider position sanitization checks: missing/bad tray key MUST NOT wipe valid divider keys.
	ps := res.PositionSanitizeChecks
	if ps.MissingTrayResetDividers || ps.MissingTrayRemoveCount != 0 {
		t.Fatalf("missing tray key must preserve all 4 divider keys (reset=false, remove=0), got %+v", ps)
	}
	if ps.BadTrayOnlyResetDividers || !slices.Equal(ps.BadTrayOnlyRemoveKeys, []string{"NSStatusItem Preferred Position Item-0"}) {
		t.Fatalf("bad tray key must remove only that tray key without wiping dividers, got %+v", ps)
	}
	if !ps.InvertedDividerReset || ps.InvertedDividerRemoveCount != 4 {
		t.Fatalf("inverted divider order must reset all 4 divider keys, got %+v", ps)
	}
	if !ps.NonNumericStringResetDividers || !ps.TrailingGarbageStringResetDivs || !ps.BoolNumberResetDividers {
		t.Fatalf("corrupt non-numeric/trailing-garbage/bool divider prefs must trigger reset, got %+v", ps)
	}
	if ps.ValidNumericStringResetDividers {
		t.Fatalf("valid numeric string divider prefs must be accepted without reset, got %+v", ps)
	}

	// 5. Deferred order anomaly confirmation + cooldown state machine.
	ov := res.OrderVerifyChecks
	if !ov.FirstAnomalyDefers || !ov.TransientRecoveryOK || !ov.SecondConfirmRebuilds || !ov.CooldownSkipsRebuild {
		t.Fatalf("deferred order verification / cooldown checks failed: %+v", ov)
	}

	// 6. Rebuild target size restoration for all 4 status items (including always_hidden_spacer = 10000).
	rs := res.RebuildSizeChecks
	if rs.CollapsedSepLen <= 0 || rs.CollapsedSpacerLen != 10000 || rs.CollapsedAHSepLen != 0 || rs.CollapsedAHSpacerLen != 10000 {
		t.Fatalf("collapsed rebuild sizes must restore all 4 items including AH spacer=10000, got %+v", rs)
	}
	if rs.AnchoredSepLen != 16 || rs.AnchoredSpacerLen != 12 || rs.AnchoredAHSepLen != 14 || rs.AnchoredAHSpacerLen != 12 {
		t.Fatalf("anchored rebuild sizes mismatch, got %+v", rs)
	}
}
