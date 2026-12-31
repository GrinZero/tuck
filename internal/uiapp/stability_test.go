//go:build darwin

package uiapp_test

import (
	"encoding/json"
	"math"
	"path/filepath"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nativeext"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"github.com/pocketlake/tuck/internal/brand"
	"github.com/pocketlake/tuck/internal/config"
	"github.com/pocketlake/tuck/internal/plugins/menubar"
	"github.com/pocketlake/tuck/internal/safety"
	"github.com/pocketlake/tuck/internal/sysbridge"
	"github.com/pocketlake/tuck/internal/uiapp"
)

// TestControllerConcurrentConfigSaveNoMapRace reproduces the exact historical production crash
// ("fatal error: concurrent map iteration and map write" on Controller.appCfg.Plugins) by rapidly
// firing overlapping UI config mutations, debounced async config saves, and external hot-reloads
// under the Go race detector.
func TestControllerConcurrentConfigSaveNoMapRace(t *testing.T) {
	if !nativeext.Supported {
		t.Skip("desktop nativeext required")
	}
	pluginsDir, err := filepath.Abs(filepath.Join("..", "..", "plugins"))
	if err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(t.TempDir(), "stress-config.json")

	fb := &uiFakeMenuBarBackend{
		snap: menubar.LiveSnapshot{
			DisplayID:            1,
			ScreenCaptureAccess:  false,
			AccessibilityTrusted: true,
			SeparatorFound:       true,
			SeparatorX:           1000,
			SeparatorWidth:       26,
			SeparatorHeight:      33,
			SeparatorOnScreen:    true,
			SpacerFound:          true,
			SpacerX:              984,
			SpacerWidth:          16,
			SpacerOrderValid:     true,
		},
	}

	var ctrl *uiapp.Controller
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		ctrl = uiapp.NewController(cx, uiapp.LaunchOptions{
			ConfigPath:        cfgPath,
			PluginDirs:        []string{pluginsDir},
			SkipTray:          true,
			InitialAppearance: core.AppearanceDark,
			MenuBarBackend:    fb,
			ConflictStatus:    safety.ConflictDaemonStatus{Detected: true},
		})
		return uiapp.SettingsRootView(cx, ctrl)
	}, nsgotest.Size(1040, 660))

	// Fire 40 rapid UI config mutations across all plugins while background save timers flush concurrently.
	for i := 0; i < 40; i++ {
		idx := i
		app.PostTest(func() {
			switch idx % 5 {
			case 0:
				ctrl.SetMenuBarSeparatorStyle("dots")
			case 1:
				ctrl.SetMenuBarExpandTrigger("hover")
			case 2:
				ctrl.UpdateKeepAwakeConfig(func(k *config.KeepAwakeConfig) {
					k.LowBatteryThreshold = 15 + (idx % 10)
				}, "stress-ka")
			case 3:
				ctrl.SetLaunchHidden((idx % 2) == 0)
			case 4:
				ctrl.SetShowTrayTitle((idx % 2) == 1)
			}
		})
		if idx%10 == 5 {
			// Interleave external atomic config saves so the watcher triggers reload mid-mutation.
			ext, err := config.EnsureAndLoad(cfgPath)
			if err == nil {
				sc := ext.SideChord()
				sc.UpHoldMs = 180 + (idx % 40)
				ext.SetSideChord(sc)
				_ = config.SaveAtomic(cfgPath, ext)
			}
		}
		time.Sleep(8 * time.Millisecond)
	}
	app.Settle()
	// Allow trailing debounced save timer (150ms) to flush completely.
	time.Sleep(220 * time.Millisecond)
	app.Settle()

	if _, err := config.EnsureAndLoad(cfgPath); err != nil {
		t.Fatalf("config corrupted after concurrent mutation/save stress: %v", err)
	}
}

// TestControllerPostCleanupCallbackSafety ensures scope teardown cleanly cancels all timers,
// flushes pending debounced config writes, closes the plugin manager, and leaves zero panicking
// background callbacks or UAF invocations after disposal.
func TestControllerPostCleanupCallbackSafety(t *testing.T) {
	if !nativeext.Supported {
		t.Skip("desktop nativeext required")
	}
	pluginsDir, err := filepath.Abs(filepath.Join("..", "..", "plugins"))
	if err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(t.TempDir(), "cleanup-config.json")

	var disposedCtrl *uiapp.Controller
	t.Run("ActiveThenDispose", func(t *testing.T) {
		app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
			disposedCtrl = uiapp.NewController(cx, uiapp.LaunchOptions{
				ConfigPath:        cfgPath,
				PluginDirs:        []string{pluginsDir},
				SkipTray:          true,
				InitialAppearance: core.AppearanceDark,
				ConflictStatus:    safety.ConflictDaemonStatus{Detected: true},
			})
			return uiapp.SettingsRootView(cx, disposedCtrl)
		}, nsgotest.Size(1040, 660))

		app.PostTest(func() {
			// Schedule a pending debounced save right before scope disposal.
			disposedCtrl.SetMenuBarSeparatorStyle("whale")
		})
		app.Settle()
	})

	// Wait past the 150ms save debounce & poll intervals to ensure no late timer panics on disposed scope.
	time.Sleep(220 * time.Millisecond)

	// Verify pending debounced config was flushed cleanly on teardown.
	saved, err := config.EnsureAndLoad(cfgPath)
	if err != nil {
		t.Fatalf("EnsureAndLoad after cleanup failed: %v", err)
	}
	if saved.MenuBar().SeparatorStyle != "whale" {
		t.Fatalf("expected pending debounced separator style 'whale' flushed on cleanup, got %q", saved.MenuBar().SeparatorStyle)
	}

	// Invoking closed plugin manager after teardown must fail cleanly (no panic/UAF).
	if _, err := disposedCtrl.Manager().Invoke(brand.SideChordPluginID, "get_status", nil); err == nil {
		t.Fatalf("expected error invoking plugin after controller cleanup")
	}
}

// TestNativeDylibBoundaryAndInvalidUTF8Safety exercises the real compiled libtuck_sys.dylib,
// libside_chord.dylib, and libmouse_dpi.dylib against malformed UTF-8, NaN/Inf floats, empty
// buffers, and invalid JSON payloads in a strictly read-only, non-invasive way.
func TestNativeDylibBoundaryAndInvalidUTF8Safety(t *testing.T) {
	if !nativeext.Supported {
		t.Skip("desktop nativeext required")
	}
	pluginsDir, err := filepath.Abs(filepath.Join("..", "..", "plugins"))
	if err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(t.TempDir(), "native-boundary.json")

	var ctrl *uiapp.Controller
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		ctrl = uiapp.NewController(cx, uiapp.LaunchOptions{
			ConfigPath:        cfgPath,
			PluginDirs:        []string{pluginsDir},
			SkipTray:          true,
			InitialAppearance: core.AppearanceDark,
			ConflictStatus:    safety.ConflictDaemonStatus{Detected: true},
		})
		return uiapp.SettingsRootView(cx, ctrl)
	}, nsgotest.Size(1040, 660))

	invalidUTF8 := string([]byte{0xff, 0xfe, 0x80, 0x81})

	// 1. libtuck_sys.dylib boundary safety (read-only / error-return paths, zero windows or hardware mutations).
	for _, p := range []string{"", invalidUTF8} {
		raw, err := sysbridge.ProbeFileURLPasteboardJSON(p)
		if err != nil {
			t.Fatalf("ProbeFileURLPasteboardJSON(%x) returned bridge error: %v", p, err)
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(raw), &m); err != nil {
			t.Fatalf("ProbeFileURLPasteboardJSON(%x) invalid JSON: %v raw=%q", p, err, raw)
		}
		if ok, _ := m["ok"].(bool); ok {
			t.Fatalf("expected ok=false for invalid path %x", p)
		}
	}

	rawCap, err := sysbridge.MenuBarCaptureIconsJSON(invalidUTF8 + ",abc,-1,999999999999999")
	if err != nil {
		t.Fatalf("MenuBarCaptureIconsJSON with malformed CSV failed: %v", err)
	}
	var capObj map[string]any
	if err := json.Unmarshal([]byte(rawCap), &capObj); err != nil {
		t.Fatalf("MenuBarCaptureIconsJSON malformed CSV returned invalid JSON: %v raw=%q", err, rawCap)
	}

	// SanitizePositions must never crash or deadlock off main thread.
	sysbridge.MenuBarSanitizePositions()

	// PinShow with empty bytes or invalid UTF-8 pin ID + NaN/Inf coords must fail cleanly without creating a window.
	if err := sysbridge.PinShow("p1", "title", nil, 100, 100, math.NaN(), math.Inf(1), true, 100, 100, true); err == nil {
		t.Fatalf("expected PinShow with empty bytes to return error")
	}
	if err := sysbridge.PinShow(invalidUTF8, invalidUTF8, []byte{0x89, 0x50}, 100, 100, math.NaN(), math.Inf(-1), true, 100, 100, true); err == nil {
		t.Fatalf("expected PinShow with invalid UTF-8 pin ID to return error")
	}
	sysbridge.PinUpdate(invalidUTF8, false, 100, 100, true)
	sysbridge.PinClose(invalidUTF8)

	// VerifyLiveCapsuleDragJSON with invalid UTF-8 / NaN / Inf must reject cleanly without NSInvalidArgumentException.
	rawDrag, err := sysbridge.VerifyLiveCapsuleDragJSON(invalidUTF8, math.NaN(), math.Inf(1))
	if err != nil {
		t.Fatalf("VerifyLiveCapsuleDragJSON bridge error: %v", err)
	}
	var dragObj map[string]any
	if err := json.Unmarshal([]byte(rawDrag), &dragObj); err != nil {
		t.Fatalf("VerifyLiveCapsuleDragJSON invalid JSON: %v raw=%q", err, rawDrag)
	}

	// 2. libside_chord.dylib malformed inputs (strictly dry-run / unknown method / bad JSON).
	app.PostTest(func() {
		_, _ = ctrl.Manager().Invoke(brand.SideChordPluginID, "nonexistent_method", []byte(`{}`))
		_, _ = ctrl.Manager().Invoke(brand.SideChordPluginID, invalidUTF8, []byte{0xff, 0xfe})
		_, _ = ctrl.Manager().Invoke(brand.SideChordPluginID, "simulate_event", []byte(`{bad json`))
		_, _ = ctrl.Manager().Invoke(brand.SideChordPluginID, "apply_config", []byte(`not-json`))

		// 3. libmouse_dpi.dylib malformed inputs (strictly rejected before any HID write).
		_, _ = ctrl.Manager().Invoke(brand.MouseDPIPluginID, "nonexistent_method", []byte(`{}`))
		_, _ = ctrl.Manager().Invoke(brand.MouseDPIPluginID, invalidUTF8, []byte{0xff, 0xfe})
		_, _ = ctrl.Manager().Invoke(brand.MouseDPIPluginID, "apply_config", []byte(`{bad json`))
		_, _ = ctrl.Manager().Invoke(brand.MouseDPIPluginID, "set_dpi", []byte(`{"device_key":"","dpi":-1}`))
	})
	app.Settle()

	// Both native plugins must still be alive and responsive after malformed input bombardment!
	if _, err := ctrl.Manager().Invoke(brand.SideChordPluginID, "get_status", nil); err != nil {
		t.Fatalf("side-chord unhealthy after malformed input tests: %v", err)
	}
	if _, err := ctrl.Manager().Invoke(brand.MouseDPIPluginID, "get_status", nil); err != nil {
		t.Fatalf("mouse-dpi unhealthy after malformed input tests: %v", err)
	}
}
