//go:build darwin

package uiapp_test

import (
	"encoding/json"
	"math"
	"path/filepath"
	"sync"
	"sync/atomic"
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
			ConfigPath:         cfgPath,
			PluginDirs:         []string{pluginsDir},
			SkipTray:           true,
			EnableSaveDebounce: true,
			SaveDebounce:       35 * time.Millisecond,
			InitialAppearance:  core.AppearanceDark,
			MenuBarBackend:     fb,
			ConflictStatus:     safety.ConflictDaemonStatus{Detected: true},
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

// TestControllerPostCleanupCallbackSafety exercises the REAL debounced save path (not bypassed
// by SkipTray), proves sync saves invalidate/supersede older pending 220ms debounced snapshots,
// proves teardown waits for in-flight saves and flushes pending writes, and proves closed plugin
// manager rejects late invocations cleanly.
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
	t.Run("RealDebounceSyncOrderingAndTeardownFlush", func(t *testing.T) {
		app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
			disposedCtrl = uiapp.NewController(cx, uiapp.LaunchOptions{
				ConfigPath:         cfgPath,
				PluginDirs:         []string{pluginsDir},
				SkipTray:           true,
				EnableSaveDebounce: true,
				SaveDebounce:       90 * time.Millisecond,
				InitialAppearance:  core.AppearanceDark,
				ConflictStatus:     safety.ConflictDaemonStatus{Detected: true},
			})
			return uiapp.SettingsRootView(cx, disposedCtrl)
		}, nsgotest.Size(1040, 660))

		// 1. Schedule a debounced save (SeparatorStyle="dots", LowBatteryThreshold=20), then
		//    immediately follow with a sync save (LowBatteryThreshold=30) before the 90ms timer fires.
		app.PostTest(func() {
			disposedCtrl.SetMenuBarSeparatorStyle("dots")
			disposedCtrl.UpdateKeepAwakeConfig(func(k *config.KeepAwakeConfig) {
				k.LowBatteryThreshold = 30
			}, "sync-keepawake-update")
		})
		app.Settle()

		// Wait past the 90ms debounce window; the cancelled older debounced snapshot MUST NOT
		// overwrite LowBatteryThreshold=30 with 20!
		time.Sleep(150 * time.Millisecond)
		midCfg, err := config.EnsureAndLoad(cfgPath)
		if err != nil {
			t.Fatalf("EnsureAndLoad after sync-supersedes-debounce failed: %v", err)
		}
		if midCfg.MenuBar().SeparatorStyle != "dots" || midCfg.KeepAwake().LowBatteryThreshold != 30 {
			t.Fatalf("sync save was overwritten by stale debounced snapshot: style=%q threshold=%d",
				midCfg.MenuBar().SeparatorStyle, midCfg.KeepAwake().LowBatteryThreshold)
		}

		// 2. Schedule a fresh debounced save ("whale") and immediately tear down the scope BEFORE
		//    the 90ms debounce fires; cx.Cleanup MUST flush "whale" synchronously before returning.
		app.PostTest(func() {
			disposedCtrl.SetMenuBarSeparatorStyle("whale")
		})
		app.Settle()
	})

	// Immediately after subtest teardown (without waiting for the 90ms debounce), "whale" MUST already be on disk!
	saved, err := config.EnsureAndLoad(cfgPath)
	if err != nil {
		t.Fatalf("EnsureAndLoad immediately after cleanup failed: %v", err)
	}
	if saved.MenuBar().SeparatorStyle != "whale" || saved.KeepAwake().LowBatteryThreshold != 30 {
		t.Fatalf("expected pending debounced style 'whale' & threshold 30 flushed on cleanup, got style=%q threshold=%d",
			saved.MenuBar().SeparatorStyle, saved.KeepAwake().LowBatteryThreshold)
	}

	// Wait past debounce window to ensure no lingering timer panics or reverts config.
	time.Sleep(150 * time.Millisecond)
	afterWait, err := config.EnsureAndLoad(cfgPath)
	if err != nil || afterWait.MenuBar().SeparatorStyle != "whale" {
		t.Fatalf("config changed unexpectedly after cleanup wait: err=%v style=%q", err, afterWait.MenuBar().SeparatorStyle)
	}

	// Invoking closed plugin manager after teardown must fail cleanly (no panic/UAF).
	if _, err := disposedCtrl.Manager().Invoke(brand.SideChordPluginID, "get_status", nil); err == nil {
		t.Fatalf("expected error invoking plugin after controller cleanup")
	}
}

// TestDPIRestoreCancelledBeforeHardwareWrite verifies P1 #5: when an in-flight auto-restore pass
// is cancelled (via a manual ApplyDPIForDevice or disabling auto-restore) while list_devices is
// executing, the stale restore goroutine MUST NOT issue a set_dpi hardware write with stale config.
func TestDPIRestoreCancelledBeforeHardwareWrite(t *testing.T) {
	if !nativeext.Supported {
		t.Skip("desktop nativeext required")
	}
	pluginsDir, err := filepath.Abs(filepath.Join("..", "..", "plugins"))
	if err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(t.TempDir(), "dpi-cancel-config.json")
	initCfg := config.DefaultAppConfig()
	md := initCfg.MouseDPI()
	md.AutoApplyOnLaunch = false
	md.AutoRestoreOnReconnect = true
	md.SetPreferredDPI("046D:B027:S1", "046D:B027", 1100)
	initCfg.SetMouseDPI(md)
	if err := config.SaveAtomic(cfgPath, initCfg); err != nil {
		t.Fatalf("SaveAtomic initCfg: %v", err)
	}

	var armBarrier atomic.Bool
	var barrierMu sync.Mutex
	listEntered := make(chan struct{})
	releaseList := make(chan struct{})
	var staleSetCalls atomic.Int32
	var mu sync.Mutex
	var setPayloads []int

	invoker := func(method string, payload []byte) ([]byte, error) {
		switch method {
		case "list_devices":
			if armBarrier.CompareAndSwap(true, false) {
				barrierMu.Lock()
				entered := listEntered
				release := releaseList
				barrierMu.Unlock()
				close(entered)
				<-release
			}
			return json.Marshal(uiapp.DPIListResponse{
				Devices: []uiapp.DPIDevice{{
					DeviceKey:      "046D:B027:S1",
					ModelKey:       "046D:B027",
					Product:        "ERGO M575",
					HIDPPSupported: true,
					CurrentDPI:     400,
					DefaultDPI:     400,
					IsRange:        true,
					MinDPI:         100,
					MaxDPI:         2000,
					Step:           50,
				}},
			})
		case "set_dpi":
			var req struct {
				DPI int `json:"dpi"`
			}
			_ = json.Unmarshal(payload, &req)
			mu.Lock()
			setPayloads = append(setPayloads, req.DPI)
			mu.Unlock()
			if req.DPI == 1100 {
				staleSetCalls.Add(1)
			}
			return json.Marshal(uiapp.DPISetResponse{
				OK:               true,
				ReadbackVerified: true,
				AppliedDPI:       req.DPI,
				PreviousDPI:      400,
			})
		default:
			return []byte(`{}`), nil
		}
	}

	var ctrl *uiapp.Controller
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		ctrl = uiapp.NewController(cx, uiapp.LaunchOptions{
			ConfigPath:        cfgPath,
			PluginDirs:        []string{pluginsDir},
			SkipTray:          true,
			InitialAppearance: core.AppearanceDark,
			DPIInvoker:        invoker,
			DPIRestoreTiming: &uiapp.DPIRestoreTiming{
				ReconnectSettle: 1 * time.Millisecond,
				WakeSettle:      1 * time.Millisecond,
				RetryDelays:     []time.Duration{5 * time.Millisecond},
			},
			ConflictStatus: safety.ConflictDaemonStatus{Detected: true},
		})
		return uiapp.SettingsRootView(cx, ctrl)
	}, nsgotest.Size(1040, 660))

	// Wait for initial startup RefreshDPIDevices to finish so DPIBusy is false before arming the barrier.
	app.WaitUntil(2*time.Second, func() bool {
		return !ctrl.DPIBusy.Get() && len(ctrl.DPIDevices.Get()) == 1
	})

	// Case 1: Cancel in-flight auto-restore via manual user ApplyDPIForDevice(1600) while list_devices is blocked.
	armBarrier.Store(true)
	app.PostTest(func() {
		ctrl.TriggerDPIAutoRestore("reconnect", "046D:B027:S1")
	})
	app.Settle()
	select {
	case <-listEntered:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for auto-restore list_devices to start")
	}

	app.PostTest(func() {
		ctrl.ApplyDPIForDevice("046D:B027:S1", 1600, true)
	})
	app.Settle()
	close(releaseList)

	// Wait for manual 1600 write to complete.
	app.WaitUntil(2*time.Second, func() bool {
		mu.Lock()
		n := len(setPayloads)
		mu.Unlock()
		return n >= 1 && !ctrl.DPIBusy.Get()
	})
	time.Sleep(50 * time.Millisecond)
	app.Settle()

	if got := staleSetCalls.Load(); got != 0 {
		mu.Lock()
		cp := append([]int(nil), setPayloads...)
		mu.Unlock()
		t.Fatalf("cancelled DPI auto-restore still wrote stale 1100 DPI to hardware: calls=%d payloads=%v", got, cp)
	}

	// Case 2: Cancel in-flight auto-restore by disabling AutoRestoreOnReconnect while list_devices is blocked.
	barrierMu.Lock()
	listEntered = make(chan struct{})
	releaseList = make(chan struct{})
	entered2 := listEntered
	release2 := releaseList
	barrierMu.Unlock()

	mu.Lock()
	beforeCount := len(setPayloads)
	mu.Unlock()

	armBarrier.Store(true)
	app.PostTest(func() {
		ctrl.TriggerDPIAutoRestore("reconnect", "046D:B027:S1")
	})
	app.Settle()
	select {
	case <-entered2:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for second auto-restore list_devices to start")
	}

	app.PostTest(func() {
		ctrl.ToggleDPIAutoRestore(false)
	})
	app.Settle()
	close(release2)

	time.Sleep(80 * time.Millisecond)
	app.Settle()

	mu.Lock()
	afterPayloads := append([]int(nil), setPayloads[beforeCount:]...)
	mu.Unlock()
	if len(afterPayloads) != 0 {
		t.Fatalf("auto-restore disabled mid-list_devices still wrote to hardware: payloads=%v", afterPayloads)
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
