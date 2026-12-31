package plugin_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nativeext"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"github.com/pocketlake/tuck/internal/brand"
	"github.com/pocketlake/tuck/internal/config"
	"github.com/pocketlake/tuck/internal/plugin"
	"github.com/pocketlake/tuck/internal/plugins/capture"
	"github.com/pocketlake/tuck/internal/plugins/keepawake"
	"github.com/pocketlake/tuck/internal/plugins/menubar"
)

func TestMain(m *testing.M) { nsgotest.Main(m) }

type simAction struct {
	Slot       string `json:"slot"`
	Expr       string `json:"expr"`
	Key        string `json:"key"`
	Kind       string `json:"kind"`
	Autorepeat bool   `json:"autorepeat"`
	AtMs       uint64 `json:"at_ms"`
}

type simResponse struct {
	DryRun                  bool        `json:"dry_run"`
	MiddleButtonPassthrough bool        `json:"middle_button_passthrough"`
	Actions                 []simAction `json:"actions"`
}

func repoPluginsDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.Abs(filepath.Join("..", "..", "plugins"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "side-chord", "nsgo-extension.yaml")); err != nil {
		t.Fatalf("side-chord plugin manifest missing at %s (run ./scripts/build-plugins.sh first): %v", dir, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "mouse-dpi", "nsgo-extension.yaml")); err != nil {
		t.Fatalf("mouse-dpi plugin manifest missing at %s (run ./scripts/build-plugins.sh first): %v", dir, err)
	}
	return dir
}

func invokeSim(t *testing.T, app *nsgotest.App, mgr *plugin.Manager, req any) simResponse {
	t.Helper()
	payload, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	var out []byte
	var callErr error
	app.PostTest(func() {
		out, callErr = mgr.Invoke(brand.SideChordPluginID, "simulate_event", payload)
	})
	app.Settle()
	if callErr != nil {
		t.Fatalf("simulate_event failed: %v", callErr)
	}
	var resp simResponse
	if err := json.Unmarshal(out, &resp); err != nil {
		t.Fatalf("unmarshal simResponse: %v (raw=%s)", err, string(out))
	}
	if !resp.DryRun || !resp.MiddleButtonPassthrough {
		t.Fatalf("expected dry_run=true & middle_button_passthrough=true, got %+v", resp)
	}
	return resp
}

type noopPowerBackend struct{}

func (noopPowerBackend) Acquire(_, _ string) (uint32, error) { return 1, nil }
func (noopPowerBackend) Release(uint32) error                { return nil }
func (noopPowerBackend) ReadPowerInfo() keepawake.PowerInfo {
	return keepawake.PowerInfo{HasBattery: true, BatteryPercent: 85, OnACPower: true}
}

func TestUnifiedNativePluginHostAnd3x2StateMachine(t *testing.T) {
	if !nativeext.Supported {
		t.Skip("desktop nativeext required")
	}

	pluginsDir := repoPluginsDir(t)

	var mgr *plugin.Manager
	var backend *plugin.NativeExtBackend
	cfg := config.DefaultAppConfig()

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		builtin := plugin.NewBuiltinBackend()
		builtin.Register(menubar.Meta(), func(cb plugin.HostCallbacks) plugin.PluginInstance {
			return menubar.New(cb, false)
		})
		builtin.Register(capture.Meta(), func(cb plugin.HostCallbacks) plugin.PluginInstance {
			return capture.New(cb)
		})
		builtin.Register(keepawake.Meta(), func(cb plugin.HostCallbacks) plugin.PluginInstance {
			return keepawake.New(cb, noopPowerBackend{})
		})

		backend = plugin.NewNativeExtBackend(cx)
		mgr = plugin.NewManager(
			[]string{pluginsDir},
			plugin.HostCallbacks{},
			builtin,
			backend,
		)
		if err := mgr.DiscoverAndLoad(context.Background(), cfg); err != nil {
			t.Errorf("DiscoverAndLoad: %v", err)
		}
		return core.Text{Content: "host-ready"}
	}, nsgotest.Size(400, 300))

	caps := mgr.HostCapabilities()
	if !caps.SystemAPI || !caps.FileAccess || !caps.TrayWidget || !caps.Stage3DScene {
		t.Fatalf("expected unsandboxed unified host capabilities, got %+v", caps)
	}

	snaps := mgr.Snapshots()
	if len(snaps) != 5 {
		t.Fatalf("expected 5 unified native plugins (3 builtin + 2 nativeext), got %d: %+v", len(snaps), snaps)
	}
	snapByID := make(map[string]plugin.Snapshot, len(snaps))
	for _, s := range snaps {
		snapByID[s.ID] = s
	}
	if s := snapByID[brand.MenuBarPluginID]; s.ID == "" || s.Track != plugin.TrackBuiltin || s.State != plugin.StateActive {
		t.Fatalf("unexpected menubar snapshot: %+v", s)
	}
	if s := snapByID[brand.CapturePluginID]; s.ID == "" || s.Track != plugin.TrackBuiltin || s.State != plugin.StateActive {
		t.Fatalf("unexpected capture snapshot: %+v", s)
	}
	if s := snapByID[brand.KeepAwakePluginID]; s.ID == "" || s.Track != plugin.TrackBuiltin || s.State != plugin.StateLoaded {
		t.Fatalf("unexpected keepawake snapshot (should start safely inactive): %+v", s)
	}
	if s := snapByID[brand.SideChordPluginID]; s.ID == "" || s.Track != plugin.TrackNativeExt || s.State != plugin.StateActive {
		t.Fatalf("unexpected side-chord nativeext snapshot: %+v", s)
	}
	if s := snapByID[brand.MouseDPIPluginID]; s.ID == "" || s.Track != plugin.TrackNativeExt || s.State != plugin.StateActive {
		t.Fatalf("unexpected mouse-dpi nativeext snapshot: %+v", s)
	}

	// 1. Default ▲ tap -> Enter (return)
	t.Run("UpTapEnter", func(t *testing.T) {
		resp := invokeSim(t, app, mgr, map[string]any{"scenario": "up_tap"})
		if len(resp.Actions) != 1 || resp.Actions[0].Slot != "up_tap" || resp.Actions[0].Expr != "return" || resp.Actions[0].Kind != "tap" {
			t.Fatalf("unexpected up_tap actions: %+v", resp.Actions)
		}
	})

	// 2. Default ▲ hold >=190ms -> hold:fn down + up
	t.Run("UpHoldFn", func(t *testing.T) {
		resp := invokeSim(t, app, mgr, map[string]any{"scenario": "up_hold"})
		if len(resp.Actions) != 2 ||
			resp.Actions[0].Kind != "hold_down" || resp.Actions[0].Key != "fn" ||
			resp.Actions[1].Kind != "hold_up" || resp.Actions[1].Key != "fn" {
			t.Fatalf("unexpected up_hold actions: %+v", resp.Actions)
		}
	})

	// 3. Default ▼ tap -> Delete
	t.Run("DownTapDelete", func(t *testing.T) {
		resp := invokeSim(t, app, mgr, map[string]any{"scenario": "down_tap"})
		if len(resp.Actions) != 1 || resp.Actions[0].Slot != "down_tap" || resp.Actions[0].Expr != "delete" {
			t.Fatalf("unexpected down_tap actions: %+v", resp.Actions)
		}
	})

	// 4. Default ▼ hold >=240ms -> repeat:delete
	t.Run("DownHoldRepeatDelete", func(t *testing.T) {
		resp := invokeSim(t, app, mgr, map[string]any{"scenario": "down_hold"})
		if len(resp.Actions) < 4 {
			t.Fatalf("expected >=4 repeat delete actions, got %+v", resp.Actions)
		}
		if resp.Actions[0].Kind != "tap" || resp.Actions[0].Autorepeat {
			t.Fatalf("first repeat action should have autorepeat=false: %+v", resp.Actions[0])
		}
		for i := 1; i < len(resp.Actions); i++ {
			if resp.Actions[i].Kind != "repeat" || !resp.Actions[i].Autorepeat || resp.Actions[i].Key != "delete" {
				t.Fatalf("action[%d] should be autorepeat delete: %+v", i, resp.Actions[i])
			}
		}
	})

	// 5. Default ▲+▼ tap -> F1
	t.Run("ChordTapF1", func(t *testing.T) {
		resp := invokeSim(t, app, mgr, map[string]any{"scenario": "chord_tap"})
		if len(resp.Actions) != 1 || resp.Actions[0].Slot != "chord_tap" || resp.Actions[0].Expr != "f1" {
			t.Fatalf("unexpected chord_tap actions: %+v", resp.Actions)
		}
	})

	// 6. Default ▲+▼ hold -> ESC
	t.Run("ChordHoldESC", func(t *testing.T) {
		resp := invokeSim(t, app, mgr, map[string]any{"scenario": "chord_hold"})
		if len(resp.Actions) != 1 || resp.Actions[0].Slot != "chord_hold" || resp.Actions[0].Expr != "escape" {
			t.Fatalf("unexpected chord_hold actions: %+v", resp.Actions)
		}
	})

	// 7. Middle wheel click buttonNumber == 2 -> 100% passthrough
	t.Run("MiddleButtonZeroIntercept", func(t *testing.T) {
		resp := invokeSim(t, app, mgr, map[string]any{"scenario": "middle_click"})
		if len(resp.Actions) != 0 {
			t.Fatalf("middle button must never produce intercepted actions: %+v", resp.Actions)
		}
	})

	// 8. Overlap guard
	t.Run("OverlapGuardUpHoldConsumesDown", func(t *testing.T) {
		resp := invokeSim(t, app, mgr, map[string]any{
			"events": []map[string]any{
				{"type": "down", "button": 4, "at_ms": 0},
				{"type": "down", "button": 3, "at_ms": 220},
				{"type": "up", "button": 3, "at_ms": 260},
				{"type": "up", "button": 4, "at_ms": 300},
			},
		})
		if len(resp.Actions) != 2 || resp.Actions[0].Kind != "hold_down" || resp.Actions[1].Kind != "hold_up" {
			t.Fatalf("overlap guard failed: %+v", resp.Actions)
		}
	})

	// 9. Reset releases hold without broadcasting ESC
	t.Run("ResetReleasesHoldWithoutESC", func(t *testing.T) {
		resp := invokeSim(t, app, mgr, map[string]any{
			"events": []map[string]any{
				{"type": "down", "button": 4, "at_ms": 0},
				{"type": "reset", "button": 0, "at_ms": 230},
			},
		})
		if len(resp.Actions) != 2 || resp.Actions[0].Kind != "hold_down" || resp.Actions[1].Kind != "hold_up" {
			t.Fatalf("expected hold_down + hold_up on reset, got %+v", resp.Actions)
		}
		for _, a := range resp.Actions {
			if a.Key == "escape" || a.Key == "esc" {
				t.Fatalf("reset must never broadcast ESC: %+v", resp.Actions)
			}
		}
	})

	// 10. Hot-update custom 6-slot bindings via apply_config
	t.Run("CustomSlotHotApply", func(t *testing.T) {
		sc := config.DefaultSideChordConfig()
		sc.Slots.UpTap = "cmd+c"
		sc.Slots.DownTap = "passthrough"
		sc.Slots.ChordHold = "hold:shift"
		cfg.SetSideChord(sc)

		var applyErr error
		app.PostTest(func() {
			applyErr = mgr.ApplyAppConfig(cfg)
		})
		app.Settle()
		if applyErr != nil {
			t.Fatalf("ApplyAppConfig failed: %v", applyErr)
		}

		r1 := invokeSim(t, app, mgr, map[string]any{"scenario": "up_tap"})
		if len(r1.Actions) != 1 || r1.Actions[0].Expr != "cmd+c" || r1.Actions[0].Key != "c" {
			t.Fatalf("custom up_tap mismatch: %+v", r1.Actions)
		}
		r2 := invokeSim(t, app, mgr, map[string]any{"scenario": "down_tap"})
		if len(r2.Actions) != 1 || r2.Actions[0].Kind != "passthrough" {
			t.Fatalf("custom passthrough mismatch: %+v", r2.Actions)
		}
	})

	// 11. Read-only IOKit HID probe
	t.Run("ReadOnlyHIDProbe", func(t *testing.T) {
		var raw []byte
		var probeErr error
		app.PostTest(func() {
			raw, probeErr = mgr.Invoke(brand.SideChordPluginID, "probe_devices", nil)
		})
		app.Settle()
		if probeErr != nil {
			t.Fatalf("probe_devices failed: %v", probeErr)
		}
		var list []map[string]any
		if err := json.Unmarshal(raw, &list); err != nil {
			t.Fatalf("probe_devices returned invalid JSON: %v (%s)", err, string(raw))
		}
	})

	// 11b. Mouse DPI HID++ 2.0 codec self-test & read-only list_devices
	t.Run("MouseDPIHIDPP20CodecAndList", func(t *testing.T) {
		var codecRaw []byte
		var codecErr error
		app.PostTest(func() {
			codecRaw, codecErr = mgr.Invoke(brand.MouseDPIPluginID, "test_codec", nil)
		})
		app.Settle()
		if codecErr != nil {
			t.Fatalf("mouse-dpi test_codec failed: %v", codecErr)
		}
		var codec struct {
			M575OK           bool `json:"m575_ok"`
			M575Snap1120     int  `json:"m575_snap_1120"`
			M575Snap1130     int  `json:"m575_snap_1130"`
			M575SnapLow      int  `json:"m575_snap_low"`
			M575SnapHigh     int  `json:"m575_snap_high"`
			DiscreteOK       bool `json:"discrete_ok"`
			DiscreteSnap1100 int  `json:"discrete_snap_1100"`
			ErrorMatchOK     bool `json:"error_match_ok"`
			CapsCacheRetryOK bool `json:"caps_cache_retry_ok"`
		}
		if err := json.Unmarshal(codecRaw, &codec); err != nil {
			t.Fatalf("unmarshal test_codec: %v (raw=%s)", err, string(codecRaw))
		}
		if !codec.M575OK || codec.M575Snap1120 != 1100 || codec.M575Snap1130 != 1150 ||
			codec.M575SnapLow != 100 || codec.M575SnapHigh != 2000 ||
			!codec.DiscreteOK || codec.DiscreteSnap1100 != 1200 || !codec.ErrorMatchOK || !codec.CapsCacheRetryOK {
			t.Fatalf("HID++ 2.0 codec & caps-cache retry self-test failed: %+v", codec)
		}

		var listRaw []byte
		var listErr error
		app.PostTest(func() {
			listRaw, listErr = mgr.Invoke(brand.MouseDPIPluginID, "list_devices", nil)
		})
		app.Settle()
		if listErr != nil {
			t.Fatalf("mouse-dpi list_devices failed: %v", listErr)
		}
		var resp struct {
			Devices               []map[string]any `json:"devices"`
			PermissionDenied      bool             `json:"permission_denied"`
			InputMonitoringAccess string           `json:"input_monitoring_access"`
			AppIdentity           map[string]any   `json:"app_identity"`
		}
		if err := json.Unmarshal(listRaw, &resp); err != nil {
			t.Fatalf("mouse-dpi list_devices invalid JSON: %v (raw=%s)", err, string(listRaw))
		}
		if resp.InputMonitoringAccess == "" {
			t.Fatalf("expected input_monitoring_access in list_devices response: %s", string(listRaw))
		}
		if len(resp.AppIdentity) == 0 {
			t.Fatalf("expected app_identity in list_devices response: %s", string(listRaw))
		}

		var stRaw []byte
		var stErr error
		app.PostTest(func() {
			stRaw, stErr = mgr.Invoke(brand.MouseDPIPluginID, "get_status", nil)
		})
		app.Settle()
		if stErr != nil {
			t.Fatalf("mouse-dpi get_status failed: %v", stErr)
		}
		var st struct {
			Active                 bool           `json:"active"`
			AutoApplyOnLaunch      bool           `json:"auto_apply_on_launch"`
			AutoRestoreOnReconnect bool           `json:"auto_restore_on_reconnect"`
			InputMonitoringAccess  string         `json:"input_monitoring_access"`
			AppIdentity            map[string]any `json:"app_identity"`
		}
		if err := json.Unmarshal(stRaw, &st); err != nil {
			t.Fatalf("mouse-dpi get_status invalid JSON: %v (raw=%s)", err, string(stRaw))
		}
		if !st.Active || st.InputMonitoringAccess == "" || len(st.AppIdentity) == 0 {
			t.Fatalf("unexpected mouse-dpi get_status: %+v", st)
		}
	})

	// 12. SideChord AB-BA lock-order regression test (P0 #1: g_plugin_lock + stop/join vs on_live_action_notify).
	t.Run("SideChordLockOrderNoABBADeadlock", func(t *testing.T) {
		done := make(chan error, 1)
		var raw []byte
		go func() {
			var err error
			app.PostTest(func() {
				raw, err = mgr.Invoke(brand.SideChordPluginID, "test_lock_order", nil)
			})
			app.Settle()
			done <- err
		}()
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("side-chord test_lock_order failed: %v", err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("DEADLOCK REGRESSION: side-chord test_lock_order hung (AB-BA lock inversion)")
		}
		var res struct {
			OK bool `json:"ok"`
		}
		if err := json.Unmarshal(raw, &res); err != nil || !res.OK {
			t.Fatalf("expected test_lock_order ok=true, err=%v raw=%s", err, string(raw))
		}
	})

	// 12b. SideChord effective dispatched flags bare-ESC guard (ensures hold:cmd+escape merges Cmd
	//      and neither tap nor hold can ever broadcast bare ESC with effective_mod_flags == 0).
	t.Run("SideChordEffectiveFlagsBareESCGuard", func(t *testing.T) {
		type escEval struct {
			Allowed           bool   `json:"allowed"`
			IsHold            bool   `json:"is_hold"`
			Keycode           int    `json:"keycode"`
			EffectiveFlags    uint64 `json:"effective_flags"`
			EffectiveModFlags uint64 `json:"effective_mod_flags"`
			ConfiguredMods    uint64 `json:"configured_mods"`
		}
		eval := func(expr string, isDown bool, userMods uint64) escEval {
			reqBytes, _ := json.Marshal(map[string]any{
				"expr":      expr,
				"is_down":   isDown,
				"user_mods": userMods,
			})
			var raw []byte
			var err error
			app.PostTest(func() {
				raw, err = mgr.Invoke(brand.SideChordPluginID, "test_esc_guard", reqBytes)
			})
			app.Settle()
			if err != nil {
				t.Fatalf("test_esc_guard(%q) failed: %v", expr, err)
			}
			var out escEval
			if uerr := json.Unmarshal(raw, &out); uerr != nil {
				t.Fatalf("test_esc_guard(%q) invalid JSON: %v raw=%s", expr, uerr, string(raw))
			}
			return out
		}

		// Bare escape tap & hold:escape MUST be blocked regardless of physical modifiers.
		if r := eval("escape", true, 0); r.Allowed {
			t.Fatalf("bare escape tap must be blocked: %+v", r)
		}
		if r := eval("hold:escape", true, 0); r.Allowed {
			t.Fatalf("bare hold:escape down must be blocked: %+v", r)
		}
		if r := eval("hold:escape", false, 0x20000); r.Allowed {
			t.Fatalf("bare hold:escape up must be blocked even with physical Shift: %+v", r)
		}
		// Configured hold:cmd+escape with NO physical modifiers MUST merge kCGEventFlagMaskCommand (0x100000)
		// into the actual dispatched flags so it NEVER broadcasts bare ESC!
		const cgFlagCommand = 0x100000
		for _, down := range []bool{true, false} {
			r := eval("hold:cmd+escape", down, 0)
			if !r.Allowed || !r.IsHold || r.Keycode != 53 {
				t.Fatalf("expected hold:cmd+escape (down=%v) allowed with keycode 53: %+v", down, r)
			}
			if r.EffectiveModFlags&cgFlagCommand == 0 {
				t.Fatalf("REGRESSION: hold:cmd+escape (down=%v) dispatched without Cmd flag (bare ESC leak): %+v", down, r)
			}
		}
		if r := eval("cmd+escape", true, 0); !r.Allowed || r.EffectiveModFlags&cgFlagCommand == 0 {
			t.Fatalf("expected cmd+escape tap allowed with Cmd flag: %+v", r)
		}
		if r := eval("hold:fn", true, 0); !r.Allowed || !r.IsHold {
			t.Fatalf("expected hold:fn allowed: %+v", r)
		}
	})

	// 13. Deactivate -> Reactivate -> Close resident lifecycle
	t.Run("PluginLifecycle", func(t *testing.T) {
		var err error
		app.PostTest(func() { err = mgr.SetEnabled(brand.SideChordPluginID, false, nil) })
		app.Settle()
		if err != nil {
			t.Fatalf("deactivate failed: %v", err)
		}
		findState := func(id string) plugin.PluginState {
			for _, s := range mgr.Snapshots() {
				if s.ID == id {
					return s.State
				}
			}
			return ""
		}
		if got := findState(brand.SideChordPluginID); got != plugin.StateDeactivated {
			t.Fatalf("state after deactivate = %s, want deactivated", got)
		}

		app.PostTest(func() { err = mgr.SetEnabled(brand.SideChordPluginID, true, nil) })
		app.Settle()
		if err != nil {
			t.Fatalf("reactivate failed: %v", err)
		}
		if got := findState(brand.SideChordPluginID); got != plugin.StateActive {
			t.Fatalf("state after reactivate = %s, want active", got)
		}

		app.PostTest(func() { err = mgr.Close() })
		app.Settle()
		if err != nil {
			t.Fatalf("close failed: %v", err)
		}
		if !backend.Host().RestartRequired() {
			t.Fatalf("expected RestartRequired=true for resident nativeext after Close")
		}
	})
}

type countingStubPlugin struct {
	meta          plugin.PluginMeta
	state         plugin.PluginState
	applyCalls    int
	activateCalls int
}

func (s *countingStubPlugin) ID() string                 { return s.meta.ID }
func (s *countingStubPlugin) Track() plugin.RuntimeTrack { return plugin.TrackBuiltin }
func (s *countingStubPlugin) Meta() plugin.PluginMeta    { return s.meta }
func (s *countingStubPlugin) State() plugin.PluginState  { return s.state }
func (s *countingStubPlugin) Activate() error {
	s.activateCalls++
	s.state = plugin.StateActive
	return nil
}
func (s *countingStubPlugin) Deactivate() error {
	s.state = plugin.StateDeactivated
	return nil
}
func (s *countingStubPlugin) ApplyConfig(json.RawMessage) error {
	s.applyCalls++
	return nil
}
func (s *countingStubPlugin) Invoke(string, []byte) ([]byte, error) { return []byte("{}"), nil }
func (s *countingStubPlugin) Resident() bool                        { return false }
func (s *countingStubPlugin) RestartRequired() bool                 { return false }
func (s *countingStubPlugin) Close() error                          { return s.Deactivate() }

func TestManagerPerPluginDiffDispatchZeroUnchangedApply(t *testing.T) {
	bb := plugin.NewBuiltinBackend()
	mbStub := &countingStubPlugin{meta: plugin.PluginMeta{ID: brand.MenuBarPluginID, Name: "MB", Track: plugin.TrackBuiltin}}
	kaStub := &countingStubPlugin{meta: plugin.PluginMeta{ID: brand.KeepAwakePluginID, Name: "KA", Track: plugin.TrackBuiltin}}
	bb.Register(mbStub.meta, func(plugin.HostCallbacks) plugin.PluginInstance { return mbStub })
	bb.Register(kaStub.meta, func(plugin.HostCallbacks) plugin.PluginInstance { return kaStub })

	mgr := plugin.NewManager(nil, plugin.HostCallbacks{}, bb)
	cfg := config.DefaultAppConfig()
	if err := mgr.DiscoverAndLoad(context.Background(), cfg); err != nil {
		t.Fatalf("DiscoverAndLoad: %v", err)
	}

	mbBefore := mbStub.applyCalls
	kaBefore := kaStub.applyCalls
	kaActBefore := kaStub.activateCalls

	// Mutate ONLY MenuBar config and call ApplyAppConfig -> KeepAwake must receive ZERO ApplyConfig/Activate calls!
	mc := cfg.MenuBar()
	mc.SeparatorStyle = "dots"
	cfg.SetMenuBar(mc)
	if err := mgr.ApplyAppConfig(cfg); err != nil {
		t.Fatalf("ApplyAppConfig: %v", err)
	}
	if mbStub.applyCalls != mbBefore+1 {
		t.Fatalf("expected MenuBar applyCalls=%d, got %d", mbBefore+1, mbStub.applyCalls)
	}
	if kaStub.applyCalls != kaBefore || kaStub.activateCalls != kaActBefore {
		t.Fatalf("unchanged KeepAwake plugin must receive 0 calls; apply=%d->%d activate=%d->%d",
			kaBefore, kaStub.applyCalls, kaActBefore, kaStub.activateCalls)
	}

	// Simulate KeepAwake running, then autonomously expiring via SyncAppliedRecord -> subsequent MenuBar change MUST NOT restart KeepAwake!
	kc := cfg.KeepAwake()
	kc.Enabled = true
	cfg.SetKeepAwake(kc)
	_ = mgr.ApplyPluginConfig(brand.KeepAwakePluginID, cfg.Plugins[brand.KeepAwakePluginID])
	_ = kaStub.Deactivate()
	kc.Enabled = false
	cfg.SetKeepAwake(kc)
	mgr.SyncAppliedRecord(brand.KeepAwakePluginID, cfg.Plugins[brand.KeepAwakePluginID])
	kaActAfterExpire := kaStub.activateCalls

	mc.ExpandTrigger = "hover"
	cfg.SetMenuBar(mc)
	_ = mgr.ApplyAppConfig(cfg)
	if kaStub.activateCalls != kaActAfterExpire || kaStub.State() == plugin.StateActive {
		t.Fatalf("expired KeepAwake was wrongly restarted after MenuBar config update")
	}
}

type threadSafeStubPlugin struct {
	mu          sync.Mutex
	meta        plugin.PluginMeta
	state       plugin.PluginState
	onInvoke    func()
	closeCalled bool
}

func (s *threadSafeStubPlugin) ID() string                 { return s.meta.ID }
func (s *threadSafeStubPlugin) Track() plugin.RuntimeTrack { return plugin.TrackBuiltin }
func (s *threadSafeStubPlugin) Meta() plugin.PluginMeta    { return s.meta }
func (s *threadSafeStubPlugin) State() plugin.PluginState {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state
}
func (s *threadSafeStubPlugin) Activate() error {
	s.mu.Lock()
	s.state = plugin.StateActive
	s.mu.Unlock()
	return nil
}
func (s *threadSafeStubPlugin) Deactivate() error {
	s.mu.Lock()
	s.state = plugin.StateDeactivated
	s.mu.Unlock()
	return nil
}
func (s *threadSafeStubPlugin) ApplyConfig(json.RawMessage) error { return nil }
func (s *threadSafeStubPlugin) Invoke(string, []byte) ([]byte, error) {
	if s.onInvoke != nil {
		s.onInvoke()
	}
	return []byte(`{"ok":true}`), nil
}
func (s *threadSafeStubPlugin) Resident() bool        { return false }
func (s *threadSafeStubPlugin) RestartRequired() bool { return false }
func (s *threadSafeStubPlugin) Close() error {
	s.mu.Lock()
	s.closeCalled = true
	s.state = plugin.StateDeactivated
	s.mu.Unlock()
	return nil
}

func TestManagerConcurrentInvokeApplyAndCloseRace(t *testing.T) {
	// 1. Deterministic barrier test proving Invoke and Close truly overlap in time and
	//    Close waits for in-flight Invoke to finish before tearing down the plugin instance.
	invokeEntered := make(chan struct{})
	releaseInvoke := make(chan struct{})
	var enterOnce sync.Once
	blockingStub := &threadSafeStubPlugin{
		meta: plugin.PluginMeta{ID: brand.MenuBarPluginID, Name: "MB", Track: plugin.TrackBuiltin},
		onInvoke: func() {
			enterOnce.Do(func() { close(invokeEntered) })
			<-releaseInvoke
		},
	}
	bb1 := plugin.NewBuiltinBackend()
	bb1.Register(blockingStub.meta, func(plugin.HostCallbacks) plugin.PluginInstance { return blockingStub })
	mgr1 := plugin.NewManager(nil, plugin.HostCallbacks{}, bb1)
	if err := mgr1.DiscoverAndLoad(context.Background(), config.DefaultAppConfig()); err != nil {
		t.Fatalf("DiscoverAndLoad: %v", err)
	}

	invokeDone := make(chan error, 1)
	go func() {
		_, err := mgr1.Invoke(brand.MenuBarPluginID, "slow_ping", nil)
		invokeDone <- err
	}()
	select {
	case <-invokeEntered:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for Invoke to enter plugin")
	}

	closeDone := make(chan error, 1)
	go func() {
		closeDone <- mgr1.Close()
	}()

	// Close MUST wait while Invoke holds opMu.RLock (must NOT race-close plugin under Invoke).
	select {
	case <-closeDone:
		t.Fatal("Close() returned before in-flight Invoke() finished (opMu isolation broken)")
	case <-time.After(40 * time.Millisecond):
	}
	blockingStub.mu.Lock()
	closedPrematurely := blockingStub.closeCalled
	blockingStub.mu.Unlock()
	if closedPrematurely {
		t.Fatal("plugin Close() executed while Invoke() was still in flight")
	}

	// Release Invoke; both Invoke and Close must complete promptly and subsequent Invoke must fail.
	close(releaseInvoke)
	select {
	case err := <-invokeDone:
		if err != nil {
			t.Fatalf("in-flight Invoke failed unexpectedly: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for in-flight Invoke to finish")
	}
	select {
	case err := <-closeDone:
		if err != nil {
			t.Fatalf("Close failed: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for Close to finish")
	}
	if _, err := mgr1.Invoke(brand.MenuBarPluginID, "ping", nil); err == nil {
		t.Fatalf("expected error when invoking plugin after Manager.Close()")
	}

	// 2. High-concurrency Invoke + ApplyAppConfig + Snapshots + SetEnabled + overlapping Close stress under -race.
	bb2 := plugin.NewBuiltinBackend()
	stub := &threadSafeStubPlugin{meta: plugin.PluginMeta{ID: brand.MenuBarPluginID, Name: "MB", Track: plugin.TrackBuiltin}}
	bb2.Register(stub.meta, func(plugin.HostCallbacks) plugin.PluginInstance { return stub })
	mgr := plugin.NewManager(nil, plugin.HostCallbacks{}, bb2)
	mgr.SetRefreshHook(func() {
		panic("simulated refresh hook panic")
	})

	cfg := config.DefaultAppConfig()
	if err := mgr.DiscoverAndLoad(context.Background(), cfg); err != nil {
		t.Fatalf("DiscoverAndLoad: %v", err)
	}

	var wg sync.WaitGroup
	for g := 0; g < 6; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 30; i++ {
				switch (id + i) % 4 {
				case 0:
					_, _ = mgr.Invoke(brand.MenuBarPluginID, "ping", nil)
				case 1:
					c := cfg.Clone()
					mc := c.MenuBar()
					mc.AutoCollapseSec = 5 + (i % 5)
					c.SetMenuBar(mc)
					_ = mgr.ApplyAppConfig(c)
				case 2:
					_ = mgr.Snapshots()
				case 3:
					_ = mgr.SetEnabled(brand.MenuBarPluginID, (i%2) == 0, nil)
				}
			}
		}(g)
	}
	// Fire Close CONCURRENTLY while worker goroutines are still hammering Invoke/Apply/SetEnabled!
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			time.Sleep(2 * time.Millisecond)
			_ = mgr.Close()
		}()
	}
	wg.Wait()

	if _, err := mgr.Invoke(brand.MenuBarPluginID, "ping", nil); err == nil {
		t.Fatalf("expected error when invoking plugin after concurrent Manager.Close()")
	}
}

type strictNativeStubPlugin struct {
	meta          plugin.PluginMeta
	state         plugin.PluginState
	activateCalls int
	applyCalls    int
	failNextApply bool
	lastConfig    json.RawMessage
}

func (s *strictNativeStubPlugin) ID() string                 { return s.meta.ID }
func (s *strictNativeStubPlugin) Track() plugin.RuntimeTrack { return plugin.TrackNativeExt }
func (s *strictNativeStubPlugin) Meta() plugin.PluginMeta    { return s.meta }
func (s *strictNativeStubPlugin) State() plugin.PluginState  { return s.state }
func (s *strictNativeStubPlugin) Activate() error {
	s.activateCalls++
	s.state = plugin.StateActive
	return nil
}
func (s *strictNativeStubPlugin) Deactivate() error {
	s.state = plugin.StateDeactivated
	return nil
}
func (s *strictNativeStubPlugin) ApplyConfig(raw json.RawMessage) error {
	s.applyCalls++
	// Mirror NSGo nativeext/bridge_desktop.go:773-776: reject Invoke/ApplyConfig unless Active.
	if s.state != plugin.StateActive {
		return errors.New("native extension is not active")
	}
	if s.failNextApply {
		s.failNextApply = false
		return errors.New("transient apply failure")
	}
	s.lastConfig = append([]byte(nil), raw...)
	return nil
}
func (s *strictNativeStubPlugin) Invoke(string, []byte) ([]byte, error) { return []byte("{}"), nil }
func (s *strictNativeStubPlugin) Resident() bool                        { return true }
func (s *strictNativeStubPlugin) RestartRequired() bool                 { return false }
func (s *strictNativeStubPlugin) Close() error                          { return s.Deactivate() }

type singleStubNativeBackend struct {
	stub *strictNativeStubPlugin
}

func (b *singleStubNativeBackend) Track() plugin.RuntimeTrack { return plugin.TrackNativeExt }
func (b *singleStubNativeBackend) Discover([]string) ([]plugin.DiscoveredPlugin, error) {
	return []plugin.DiscoveredPlugin{{
		ID:    b.stub.meta.ID,
		Name:  b.stub.meta.Name,
		Track: plugin.TrackNativeExt,
	}}, nil
}
func (b *singleStubNativeBackend) Load(context.Context, plugin.DiscoveredPlugin, plugin.HostCallbacks) (plugin.PluginInstance, error) {
	return b.stub, nil
}

// Regression test for P0:
//  1. TrackNativeExt plugins MUST be activated BEFORE ApplyConfig (NSGo rejects Invoke before Active).
//  2. Failed ApplyConfig MUST NOT mark appliedConfig as applied, so retrying the same config still runs.
//  3. Real libside_chord.dylib MUST receive custom startup slots during DiscoverAndLoad (zero extra ApplyAppConfig).
func TestNativePluginStartupConfigAppliedAfterActivationAndRetryOnError(t *testing.T) {
	stub := &strictNativeStubPlugin{
		meta: plugin.PluginMeta{
			ID:    brand.SideChordPluginID,
			Name:  "StrictNativeSideChord",
			Track: plugin.TrackNativeExt,
		},
		state: plugin.StateLoaded,
	}
	mgr := plugin.NewManager(nil, plugin.HostCallbacks{}, &singleStubNativeBackend{stub: stub})
	cfg := config.DefaultAppConfig()
	sc := cfg.SideChord()
	sc.Slots.UpTap = "cmd+k"
	sc.UpHoldMs = 175
	cfg.SetSideChord(sc)

	// 1. DiscoverAndLoad must Activate first, then ApplyConfig once, with zero error.
	if err := mgr.DiscoverAndLoad(context.Background(), cfg); err != nil {
		t.Fatalf("DiscoverAndLoad failed: %v", err)
	}
	if stub.activateCalls != 1 || stub.applyCalls != 1 {
		t.Fatalf("expected activate=1 apply=1 on startup, got activate=%d apply=%d", stub.activateCalls, stub.applyCalls)
	}
	snaps := mgr.Snapshots()
	if len(snaps) != 1 || snaps[0].LastError != "" || snaps[0].State != plugin.StateActive {
		t.Fatalf("unexpected startup snapshot: %+v", snaps)
	}

	// 2. If ApplyConfig fails transiently, retrying the EXACT same config MUST NOT be skipped!
	sc2 := cfg.SideChord()
	sc2.Slots.UpTap = "cmd+l"
	cfg.SetSideChord(sc2)
	stub.failNextApply = true
	if err := mgr.ApplyAppConfig(cfg); err == nil {
		t.Fatalf("expected transient ApplyConfig error on first attempt")
	}
	applyAfterFail := stub.applyCalls
	if err := mgr.ApplyAppConfig(cfg); err != nil {
		t.Fatalf("retry of identical config after failed apply failed: %v", err)
	}
	if stub.applyCalls != applyAfterFail+1 {
		t.Fatalf("expected failed apply NOT to poison diff cache; applyCalls=%d, want %d", stub.applyCalls, applyAfterFail+1)
	}

	// 3. End-to-end check against real compiled libside_chord.dylib: startup custom slots work immediately!
	if !nativeext.Supported {
		return
	}
	pluginsDir := repoPluginsDir(t)
	var liveMgr *plugin.Manager
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		liveMgr = plugin.NewManager(
			[]string{pluginsDir},
			plugin.HostCallbacks{},
			plugin.NewNativeExtBackend(cx),
		)
		if err := liveMgr.DiscoverAndLoad(context.Background(), cfg); err != nil {
			t.Errorf("live DiscoverAndLoad: %v", err)
		}
		return core.Text{Content: "p0-live-check"}
	}, nsgotest.Size(320, 220))

	for _, s := range liveMgr.Snapshots() {
		if s.ID == brand.SideChordPluginID && (s.State != plugin.StateActive || s.LastError != "") {
			t.Fatalf("live side-chord startup unhealthy: %+v", s)
		}
	}
	// Invoke simulate_event immediately WITHOUT any post-startup ApplyAppConfig call!
	resp := invokeSim(t, app, liveMgr, map[string]any{"scenario": "up_tap"})
	if len(resp.Actions) != 1 || resp.Actions[0].Expr != "cmd+l" {
		t.Fatalf("custom startup slot UpTap=cmd+l did not take effect on real libside_chord.dylib: %+v", resp.Actions)
	}

	// 4. P1 #9 rapid deactivate/activate cycle stress test on live libside_chord.dylib.
	scRaw := cfg.Plugins[brand.SideChordPluginID].Config
	for i := 0; i < 6; i++ {
		app.PostTest(func() {
			if err := liveMgr.SetEnabled(brand.SideChordPluginID, false, scRaw); err != nil {
				t.Errorf("SetEnabled(false) cycle %d: %v", i, err)
			}
			if err := liveMgr.SetEnabled(brand.SideChordPluginID, true, scRaw); err != nil {
				t.Errorf("SetEnabled(true) cycle %d: %v", i, err)
			}
		})
		app.Settle()
	}
	respAfter := invokeSim(t, app, liveMgr, map[string]any{"scenario": "up_tap"})
	if len(respAfter.Actions) != 1 || respAfter.Actions[0].Expr != "cmd+l" {
		t.Fatalf("side-chord lost config or broke after rapid deactivate/activate cycles: %+v", respAfter.Actions)
	}
}

type autonomousKeepAwakeStub struct {
	mu              sync.Mutex
	meta            plugin.PluginMeta
	state           plugin.PluginState
	deactivateCalls int
}

func (s *autonomousKeepAwakeStub) ID() string                 { return s.meta.ID }
func (s *autonomousKeepAwakeStub) Track() plugin.RuntimeTrack { return plugin.TrackBuiltin }
func (s *autonomousKeepAwakeStub) Meta() plugin.PluginMeta    { return s.meta }
func (s *autonomousKeepAwakeStub) State() plugin.PluginState {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state
}
func (s *autonomousKeepAwakeStub) Activate() error {
	s.mu.Lock()
	s.state = plugin.StateActive
	s.mu.Unlock()
	return nil
}
func (s *autonomousKeepAwakeStub) Deactivate() error {
	s.mu.Lock()
	s.deactivateCalls++
	s.state = plugin.StateDeactivated
	s.mu.Unlock()
	return nil
}
func (s *autonomousKeepAwakeStub) ApplyConfig(json.RawMessage) error          { return nil }
func (s *autonomousKeepAwakeStub) Invoke(string, []byte) ([]byte, error)      { return []byte("{}"), nil }
func (s *autonomousKeepAwakeStub) Resident() bool                             { return false }
func (s *autonomousKeepAwakeStub) RestartRequired() bool                      { return false }
func (s *autonomousKeepAwakeStub) Close() error                               { return s.Deactivate() }

// Regression test for Final Audit P1 #4:
// If a plugin becomes StateActive outside Manager (e.g. direct UI StartKeepAwakeDuration or
// AC auto-enable), an external config reload reverting back to the initial disabled record
// MUST still call Deactivate() instead of being skipped by Manager's stale appliedEnabled cache.
func TestApplyAppConfigDeactivatesAutonomouslyActivatedPluginWhenRevertedToDisabled(t *testing.T) {
	cfg := config.DefaultAppConfig()
	kc := cfg.KeepAwake()
	kc.Enabled = false
	cfg.SetKeepAwake(kc)

	meta := plugin.PluginMeta{
		ID:    brand.KeepAwakePluginID,
		Name:  "KeepAwakeStub",
		Track: plugin.TrackBuiltin,
	}
	stub := &autonomousKeepAwakeStub{
		meta:  meta,
		state: plugin.StateLoaded,
	}
	builtin := plugin.NewBuiltinBackend()
	builtin.Register(meta, func(plugin.HostCallbacks) plugin.PluginInstance { return stub })
	mgr := plugin.NewManager(nil, plugin.HostCallbacks{}, builtin)
	defer func() { _ = mgr.Close() }()

	if err := mgr.DiscoverAndLoad(context.Background(), cfg); err != nil {
		t.Fatalf("DiscoverAndLoad: %v", err)
	}
	if stub.State() != plugin.StateLoaded {
		t.Fatalf("expected plugin initially inactive, got %s", stub.State())
	}

	// Simulate plugin becoming active directly (bypassing Manager.ApplyAppConfig).
	if err := stub.Activate(); err != nil {
		t.Fatalf("direct Activate: %v", err)
	}
	if stub.State() != plugin.StateActive {
		t.Fatalf("expected StateActive after direct activation, got %s", stub.State())
	}

	// External reload delivers the EXACT original disabled config record.
	if err := mgr.ApplyAppConfig(cfg); err != nil {
		t.Fatalf("ApplyAppConfig(disabled): %v", err)
	}
	if stub.State() != plugin.StateDeactivated || stub.deactivateCalls != 1 {
		t.Fatalf("Manager skipped Deactivate due to stale cache; state=%s deactivateCalls=%d, want %s/1",
			stub.State(), stub.deactivateCalls, plugin.StateDeactivated)
	}
}
