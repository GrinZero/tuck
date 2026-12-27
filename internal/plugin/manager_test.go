package plugin_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nativeext"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"github.com/GrinZero/tuck/internal/brand"
	"github.com/GrinZero/tuck/internal/config"
	"github.com/GrinZero/tuck/internal/plugin"
	"github.com/GrinZero/tuck/internal/plugins/capture"
	"github.com/GrinZero/tuck/internal/plugins/keepawake"
	"github.com/GrinZero/tuck/internal/plugins/menubar"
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
	if len(snaps) != 4 {
		t.Fatalf("expected 4 unified native plugins (3 builtin + 1 nativeext), got %d: %+v", len(snaps), snaps)
	}
	if snaps[0].ID != brand.MenuBarPluginID || snaps[0].Track != plugin.TrackBuiltin || snaps[0].State != plugin.StateActive {
		t.Fatalf("unexpected menubar snapshot: %+v", snaps[0])
	}
	if snaps[1].ID != brand.CapturePluginID || snaps[1].Track != plugin.TrackBuiltin || snaps[1].State != plugin.StateActive {
		t.Fatalf("unexpected capture snapshot: %+v", snaps[1])
	}
	if snaps[2].ID != brand.KeepAwakePluginID || snaps[2].Track != plugin.TrackBuiltin || snaps[2].State != plugin.StateLoaded {
		t.Fatalf("unexpected keepawake snapshot (should start safely inactive): %+v", snaps[2])
	}
	if snaps[3].ID != brand.SideChordPluginID || snaps[3].Track != plugin.TrackNativeExt || snaps[3].State != plugin.StateActive {
		t.Fatalf("unexpected side-chord nativeext snapshot: %+v", snaps[3])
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

	// 12. Deactivate -> Reactivate -> Close lifecycle
	t.Run("PluginLifecycle", func(t *testing.T) {
		var err error
		app.PostTest(func() { err = mgr.SetEnabled(brand.SideChordPluginID, false, nil) })
		app.Settle()
		if err != nil {
			t.Fatalf("deactivate failed: %v", err)
		}
		if got := mgr.Snapshots()[3].State; got != plugin.StateDeactivated {
			t.Fatalf("state after deactivate = %s, want deactivated", got)
		}

		app.PostTest(func() { err = mgr.SetEnabled(brand.SideChordPluginID, true, nil) })
		app.Settle()
		if err != nil {
			t.Fatalf("reactivate failed: %v", err)
		}
		if got := mgr.Snapshots()[3].State; got != plugin.StateActive {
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
