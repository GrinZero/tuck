//go:build darwin

package uiapp_test

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nativeext"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"github.com/pocketlake/tuck/internal/brand"
	"github.com/pocketlake/tuck/internal/safety"
	"github.com/pocketlake/tuck/internal/uiapp"
)

func assertMapBoolKeys(t *testing.T, ctx string, m map[string]any, keys []string) {
	t.Helper()
	for _, k := range keys {
		v, ok := m[k]
		if !ok {
			continue
		}
		if _, isBool := v.(bool); !isBool {
			t.Errorf("%s: key %q serialized as %T (%v), want JSON bool", ctx, k, v, v)
		}
	}
}

// TestLiveNativeExtPluginsJSONContractUnmarshal invokes the real compiled libside_chord.dylib
// and libmouse_dpi.dylib read-only endpoints and asserts every boolean field is a genuine JSON
// bool and unmarshals cleanly into Go structs (never silently failing on 0/1 numbers).
func TestLiveNativeExtPluginsJSONContractUnmarshal(t *testing.T) {
	if !nativeext.Supported {
		t.Skip("desktop nativeext required")
	}

	pluginsDir, err := filepath.Abs(filepath.Join("..", "..", "plugins"))
	if err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(t.TempDir(), "config.json")

	var ctrl *uiapp.Controller
	nsgotest.Start(t, func(cx *core.Scope) core.Node {
		ctrl = uiapp.NewController(cx, uiapp.LaunchOptions{
			ConfigPath:        cfgPath,
			PluginDirs:        []string{pluginsDir},
			SkipTray:          true,
			InitialAppearance: core.AppearanceDark,
			ConflictStatus:    safety.ConflictDaemonStatus{Detected: true},
		})
		return uiapp.SettingsRootView(cx, ctrl)
	}, nsgotest.Size(1040, 660))

	// 1. side-chord: get_status (catches @(AXIsProcessTrusted()) unsigned char -> int 0/1 regression!)
	rawSideStatus, err := ctrl.Manager().Invoke(brand.SideChordPluginID, "get_status", nil)
	if err != nil {
		t.Fatalf("side-chord get_status failed: %v", err)
	}
	var genericSideStatus map[string]any
	if err := json.Unmarshal(rawSideStatus, &genericSideStatus); err != nil {
		t.Fatalf("side-chord get_status invalid JSON: %v\nraw=%s", err, string(rawSideStatus))
	}
	assertMapBoolKeys(t, "side-chord.get_status", genericSideStatus, []string{
		"active",
		"live_capture_requested",
		"live_tap_active",
		"accessibility_trusted",
		"middle_button_passthrough",
	})
	var sideSt uiapp.SideChordStatus
	if err := json.Unmarshal(rawSideStatus, &sideSt); err != nil {
		t.Fatalf("json.Unmarshal side-chord get_status into SideChordStatus failed: %v\nraw=%s", err, string(rawSideStatus))
	}
	if !sideSt.MiddleButtonPassthrough {
		t.Fatalf("expected MiddleButtonPassthrough=true from live side-chord dylib")
	}

	// 2. side-chord: probe_devices (strictly read-only IORegistry scan)
	rawProbe, err := ctrl.Manager().Invoke(brand.SideChordPluginID, "probe_devices", nil)
	if err != nil {
		t.Fatalf("side-chord probe_devices failed: %v", err)
	}
	var genericDevs []map[string]any
	if err := json.Unmarshal(rawProbe, &genericDevs); err != nil {
		t.Fatalf("side-chord probe_devices invalid JSON: %v\nraw=%s", err, string(rawProbe))
	}
	for _, d := range genericDevs {
		assertMapBoolKeys(t, "side-chord.probe_devices", d, []string{"is_m575", "read_only_probe"})
	}
	var hidDevs []uiapp.HIDDevice
	if err := json.Unmarshal(rawProbe, &hidDevs); err != nil {
		t.Fatalf("json.Unmarshal side-chord probe_devices into []HIDDevice failed: %v\nraw=%s", err, string(rawProbe))
	}

	// 3. side-chord: simulate_event (100% isolated dry-run FSM)
	rawSim, err := ctrl.Manager().Invoke(brand.SideChordPluginID, "simulate_event", []byte(`{"scenario":"down_hold"}`))
	if err != nil {
		t.Fatalf("side-chord simulate_event failed: %v", err)
	}
	var genericSim map[string]any
	if err := json.Unmarshal(rawSim, &genericSim); err != nil {
		t.Fatalf("side-chord simulate_event invalid JSON: %v\nraw=%s", err, string(rawSim))
	}
	assertMapBoolKeys(t, "side-chord.simulate_event", genericSim, []string{"dry_run", "middle_button_passthrough"})
	if acts, ok := genericSim["actions"].([]any); ok {
		for _, a := range acts {
			if am, ok := a.(map[string]any); ok {
				assertMapBoolKeys(t, "side-chord.simulate_event.actions", am, []string{"autorepeat"})
			}
		}
	}
	var simResp uiapp.SimResponse
	if err := json.Unmarshal(rawSim, &simResp); err != nil {
		t.Fatalf("json.Unmarshal side-chord simulate_event into SimResponse failed: %v\nraw=%s", err, string(rawSim))
	}

	// 4. mouse-dpi: get_status + self_test + list_devices (strictly read-only, never writes hardware DPI)
	rawDPIStatus, err := ctrl.Manager().Invoke(brand.MouseDPIPluginID, "get_status", nil)
	if err != nil {
		t.Fatalf("mouse-dpi get_status failed: %v", err)
	}
	var genericDPIStatus map[string]any
	if err := json.Unmarshal(rawDPIStatus, &genericDPIStatus); err != nil {
		t.Fatalf("mouse-dpi get_status invalid JSON: %v\nraw=%s", err, string(rawDPIStatus))
	}
	assertMapBoolKeys(t, "mouse-dpi.get_status", genericDPIStatus, []string{
		"active",
		"auto_apply_on_launch",
		"auto_restore_on_reconnect",
	})

	rawSelfTest, err := ctrl.Manager().Invoke(brand.MouseDPIPluginID, "test_codec", nil)
	if err != nil {
		t.Fatalf("mouse-dpi test_codec failed: %v", err)
	}
	var genericSelfTest map[string]any
	if err := json.Unmarshal(rawSelfTest, &genericSelfTest); err != nil {
		t.Fatalf("mouse-dpi test_codec invalid JSON: %v\nraw=%s", err, string(rawSelfTest))
	}
	assertMapBoolKeys(t, "mouse-dpi.test_codec", genericSelfTest, []string{"m575_ok", "discrete_ok", "error_match_ok", "caps_cache_retry_ok"})

	rawDPIList, err := ctrl.Manager().Invoke(brand.MouseDPIPluginID, "list_devices", nil)
	if err != nil {
		t.Fatalf("mouse-dpi list_devices failed: %v", err)
	}
	var genericDPIList map[string]any
	if err := json.Unmarshal(rawDPIList, &genericDPIList); err != nil {
		t.Fatalf("mouse-dpi list_devices invalid JSON: %v\nraw=%s", err, string(rawDPIList))
	}
	assertMapBoolKeys(t, "mouse-dpi.list_devices", genericDPIList, []string{"permission_denied"})
	if appID, ok := genericDPIList["app_identity"].(map[string]any); ok {
		assertMapBoolKeys(t, "mouse-dpi.app_identity", appID, []string{"is_bundled_app"})
	}
	if devs, ok := genericDPIList["devices"].([]any); ok {
		for _, d := range devs {
			if dm, ok := d.(map[string]any); ok {
				assertMapBoolKeys(t, "mouse-dpi.devices", dm, []string{
					"is_m575",
					"hidpp_supported",
					"onboard_profiles_supported",
					"is_range",
					"permission_denied",
					"read_only_fallback",
				})
			}
		}
	}
	var dpiList uiapp.DPIListResponse
	if err := json.Unmarshal(rawDPIList, &dpiList); err != nil {
		t.Fatalf("json.Unmarshal mouse-dpi list_devices into DPIListResponse failed: %v\nraw=%s", err, string(rawDPIList))
	}
}
