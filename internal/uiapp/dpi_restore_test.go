package uiapp_test

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nativeext"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"github.com/pocketlake/tuck/internal/brand"
	"github.com/pocketlake/tuck/internal/config"
	"github.com/pocketlake/tuck/internal/plugin"
	"github.com/pocketlake/tuck/internal/uiapp"
)

func fastDPITiming() *uiapp.DPIRestoreTiming {
	return &uiapp.DPIRestoreTiming{
		ReconnectSettle: 15 * time.Millisecond,
		WakeSettle:      15 * time.Millisecond,
		RetryDelays:     []time.Duration{20 * time.Millisecond, 20 * time.Millisecond, 20 * time.Millisecond},
	}
}

func mockM575(curDPI int, supported bool) uiapp.DPIDevice {
	return uiapp.DPIDevice{
		DeviceKey:                "046D:B027:M575-UNIT",
		ModelKey:                 "046D:B027",
		Product:                  "ERGO M575",
		Manufacturer:             "Logitech",
		VendorIDHex:              "046D",
		ProductIDHex:             "B027",
		Transport:                "Bluetooth Low Energy",
		IsM575:                   true,
		HIDPPSupported:           supported,
		FeatureIndex:             8,
		OnboardProfilesSupported: false,
		CurrentDPI:               curDPI,
		DefaultDPI:               400,
		IsRange:                  true,
		MinDPI:                   100,
		MaxDPI:                   2000,
		Step:                     50,
	}
}

func mockPebble(curDPI int, supported bool) uiapp.DPIDevice {
	return uiapp.DPIDevice{
		DeviceKey:                "046D:B021:PEBBLE-UNIT",
		ModelKey:                 "046D:B021",
		Product:                  "Logitech Pebble",
		Manufacturer:             "Logitech",
		VendorIDHex:              "046D",
		ProductIDHex:             "B021",
		Transport:                "Bluetooth Low Energy",
		HIDPPSupported:           supported,
		FeatureIndex:             6,
		OnboardProfilesSupported: false,
		CurrentDPI:               curDPI,
		DefaultDPI:               1000,
		IsRange:                  true,
		MinDPI:                   400,
		MaxDPI:                   4000,
		Step:                     100,
	}
}

func TestDPITCCPermissionDeniedUIAndRecovery(t *testing.T) {
	if !nativeext.Supported {
		t.Skip("desktop nativeext required")
	}

	pluginsDir, err := filepath.Abs(filepath.Join("..", "..", "plugins"))
	if err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(t.TempDir(), "config.json")

	var granted atomic.Bool
	invoker := func(method string, _ []byte) ([]byte, error) {
		switch method {
		case "list_devices":
			if !granted.Load() {
				blocked := mockM575(0, false)
				blocked.PermissionDenied = true
				blocked.IOReturnHex = "0xe00002e2"
				blocked.ReadOnlyFallback = true
				blocked.Error = "IOHIDManagerOpen denied by macOS Input Monitoring TCC (0xe00002e2)"
				return json.Marshal(uiapp.DPIListResponse{
					Devices:               []uiapp.DPIDevice{blocked},
					PermissionDenied:      true,
					PermissionKind:        "input_monitoring",
					InputMonitoringAccess: "denied",
					IOReturnHex:           "0xe00002e2",
					Error:                 blocked.Error,
					AppIdentity: uiapp.AppIdentity{
						BundleID:     brand.BundleID,
						BundleName:   brand.AppName,
						BundlePath:   "/Applications/Tuck.app",
						IsBundledApp: true,
						SigningMode:  "adhoc",
					},
				})
			}
			return json.Marshal(uiapp.DPIListResponse{
				Devices:               []uiapp.DPIDevice{mockM575(1100, true)},
				PermissionDenied:      false,
				InputMonitoringAccess: "granted",
			})
		default:
			return []byte(`{"ok":true}`), nil
		}
	}

	var ctrl *uiapp.Controller
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		ctrl = uiapp.NewController(cx, uiapp.LaunchOptions{
			ConfigPath:        cfgPath,
			PluginDirs:        []string{pluginsDir},
			SkipTray:          true,
			InitialAppearance: core.AppearanceDark,
			InitialPage:       uiapp.PageMouseDPI,
			InitialTab:        uiapp.TabMouseDPI,
			DPIInvoker:        invoker,
			DPIRestoreTiming:  fastDPITiming(),
		})
		return uiapp.SettingsRootView(cx, ctrl)
	}, nsgotest.Size(1040, 660))

	app.WaitUntil(2*time.Second, func() bool {
		return ctrl.DPIPermissionDenied.Get() && !ctrl.DPIBusy.Get()
	})
	app.Settle()

	if got := app.Find("id:dpi-permission-title").Text; got != "需要「输入监控」权限" {
		t.Fatalf("dpi-permission-title = %q, want 需要「输入监控」权限", got)
	}
	if got := app.Find("id:dpi-permission-code").Text; !strings.Contains(got, "0xe00002e2") {
		t.Fatalf("dpi-permission-code = %q, want 0xe00002e2", got)
	}
	if got := app.Find("id:dpi-app-bundle-id").Text; got != brand.BundleID {
		t.Fatalf("dpi-app-bundle-id = %q, want %q", got, brand.BundleID)
	}
	if app.Find("id:btn-dpi-open-input-monitoring") == nil || app.Find("id:btn-dpi-recheck") == nil {
		t.Fatalf("expected both Open Input Monitoring Settings and Recheck buttons")
	}
	if got := app.Find("id:stage-subtitle").Text; got != "缺少输入监控权限" {
		t.Fatalf("stage-subtitle = %q, want 缺少输入监控权限", got)
	}

	// Verify Light mode renders permission card cleanly too.
	app.Press("id:btn-toggle-appearance")
	if ctrl.IsDark.Get() {
		t.Fatalf("expected Light mode after toggle")
	}
	if got := app.Find("id:dpi-permission-title").Text; got != "需要「输入监控」权限" {
		t.Fatalf("permission card lost after theme switch: %q", got)
	}

	// Now grant Input Monitoring and click Recheck -> transitions cleanly to DPI controls!
	granted.Store(true)
	app.Press("id:btn-dpi-recheck")
	app.WaitUntil(2*time.Second, func() bool {
		return !ctrl.DPIPermissionDenied.Get() && !ctrl.DPIBusy.Get() && len(ctrl.DPIDevices.Get()) == 1
	})
	app.Settle()

	if got := app.Find("id:dpi-value-readout").Text; got != "1100" {
		t.Fatalf("dpi-value-readout after recovery = %q, want 1100", got)
	}
}

func TestDPIWriteReadbackVerificationPersistenceAndStep(t *testing.T) {
	if !nativeext.Supported {
		t.Skip("desktop nativeext required")
	}

	pluginsDir, err := filepath.Abs(filepath.Join("..", "..", "plugins"))
	if err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(t.TempDir(), "config.json")

	var mu sync.Mutex
	curDPI := 400
	failNextReadback := true

	invoker := func(method string, payload []byte) ([]byte, error) {
		mu.Lock()
		defer mu.Unlock()
		switch method {
		case "list_devices":
			return json.Marshal(uiapp.DPIListResponse{
				Devices:               []uiapp.DPIDevice{mockM575(curDPI, true)},
				InputMonitoringAccess: "granted",
			})
		case "set_dpi":
			var req struct {
				DeviceKey string `json:"device_key"`
				DPI       int    `json:"dpi"`
			}
			_ = json.Unmarshal(payload, &req)
			if failNextReadback {
				failNextReadback = false
				d := mockM575(curDPI, true)
				return json.Marshal(uiapp.DPISetResponse{
					OK:               false,
					ReadbackVerified: false,
					RequestedDPI:     req.DPI,
					SnappedDPI:       req.DPI,
					AppliedDPI:       curDPI,
					PreviousDPI:      curDPI,
					Device:           &d,
					Error:            "Hardware DPI readback mismatch (expected 1100, got 400)",
				})
			}
			prev := curDPI
			curDPI = req.DPI
			d := mockM575(curDPI, true)
			return json.Marshal(uiapp.DPISetResponse{
				OK:               true,
				ReadbackVerified: true,
				RequestedDPI:     req.DPI,
				SnappedDPI:       req.DPI,
				AppliedDPI:       curDPI,
				PreviousDPI:      prev,
				Device:           &d,
			})
		default:
			return []byte(`{"ok":true}`), nil
		}
	}

	var ctrl *uiapp.Controller
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		ctrl = uiapp.NewController(cx, uiapp.LaunchOptions{
			ConfigPath:        cfgPath,
			PluginDirs:        []string{pluginsDir},
			SkipTray:          true,
			InitialAppearance: core.AppearanceDark,
			InitialPage:       uiapp.PageMouseDPI,
			InitialTab:        uiapp.TabMouseDPI,
			DPIInvoker:        invoker,
			DPIRestoreTiming:  fastDPITiming(),
		})
		return uiapp.SettingsRootView(cx, ctrl)
	}, nsgotest.Size(1040, 660))

	app.WaitUntil(2*time.Second, func() bool {
		return !ctrl.DPIBusy.Get() && len(ctrl.DPIDevices.Get()) == 1
	})
	app.Settle()

	// 1. First write fails readback -> must NOT persist to config.json!
	app.Press("id:dpi-preset-1100")
	app.WaitUntil(2*time.Second, func() bool {
		return !ctrl.DPIBusy.Get() && strings.Contains(ctrl.DPIErrorNote.Get(), "readback mismatch")
	})
	persisted, err := config.EnsureAndLoad(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := persisted.MouseDPI().PreferredDPIFor("046D:B027:M575-UNIT", "046D:B027"); ok {
		t.Fatalf("unverified DPI write must never be persisted to config.json")
	}

	// 2. Second write succeeds with readback verification -> persists reliably!
	app.Press("id:dpi-preset-1100")
	app.WaitUntil(2*time.Second, func() bool {
		return !ctrl.DPIBusy.Get() && ctrl.DPIDevices.Get()[0].CurrentDPI == 1100
	})
	app.Settle()

	persisted, err = config.EnsureAndLoad(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if v, ok := persisted.MouseDPI().PreferredDPIFor("046D:B027:M575-UNIT", "046D:B027"); !ok || v != 1100 {
		t.Fatalf("persisted PreferredDPI = (%d, %v), want (1100, true)", v, ok)
	}
	if got := app.Find("id:dpi-saved-target-badge").Text; got != "目标 1100 DPI" {
		t.Fatalf("dpi-saved-target-badge = %q, want 目标 1100 DPI", got)
	}

	// 3. Tray/step adjustment (+1 step = +50 DPI -> 1150 DPI) also verifies & persists!
	app.PostTest(func() { ctrl.StepSelectedDPI(1) })
	app.WaitUntil(2*time.Second, func() bool {
		return !ctrl.DPIBusy.Get() && ctrl.DPIDevices.Get()[0].CurrentDPI == 1150
	})
	persisted, err = config.EnsureAndLoad(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if v, ok := persisted.MouseDPI().PreferredDPIFor("046D:B027:M575-UNIT", "046D:B027"); !ok || v != 1150 {
		t.Fatalf("persisted PreferredDPI after step = (%d, %v), want (1150, true)", v, ok)
	}
}

func TestDPIReconnectAndWakeAutoRestoreWithBackoff(t *testing.T) {
	if !nativeext.Supported {
		t.Skip("desktop nativeext required")
	}

	pluginsDir, err := filepath.Abs(filepath.Join("..", "..", "plugins"))
	if err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(t.TempDir(), "config.json")

	// Pre-populate saved target DPIs for two mice (M575 -> 1100, Pebble -> 1200).
	initCfg := config.DefaultAppConfig()
	md := initCfg.MouseDPI()
	md.AutoApplyOnLaunch = false
	md.AutoRestoreOnReconnect = true
	md.SetPreferredDPI("046D:B027:M575-UNIT", "046D:B027", 1100)
	md.SetPreferredDPI("046D:B021:PEBBLE-UNIT", "046D:B021", 1200)
	initCfg.SetMouseDPI(md)
	if err := config.SaveAtomic(cfgPath, initCfg); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	m575DPI := 1100
	pebbleDPI := 1200
	m575Ready := true
	failFirstSet := false
	setCalls := 0

	invoker := func(method string, payload []byte) ([]byte, error) {
		mu.Lock()
		defer mu.Unlock()
		switch method {
		case "list_devices":
			devs := []uiapp.DPIDevice{
				mockM575(m575DPI, m575Ready),
				mockPebble(pebbleDPI, true),
			}
			// Simulate BLE GATT becoming ready after the first unready poll.
			if !m575Ready {
				m575Ready = true
			}
			return json.Marshal(uiapp.DPIListResponse{
				Devices:               devs,
				InputMonitoringAccess: "granted",
			})
		case "set_dpi":
			setCalls++
			var req struct {
				DeviceKey string `json:"device_key"`
				DPI       int    `json:"dpi"`
			}
			_ = json.Unmarshal(payload, &req)
			if failFirstSet {
				failFirstSet = false
				return json.Marshal(uiapp.DPISetResponse{
					OK:               false,
					ReadbackVerified: false,
					Error:            "HID++ 2.0 response timeout (mouse may be sleeping)",
				})
			}
			if req.DeviceKey == "046D:B027:M575-UNIT" {
				prev := m575DPI
				m575DPI = req.DPI
				d := mockM575(m575DPI, true)
				return json.Marshal(uiapp.DPISetResponse{
					OK:               true,
					ReadbackVerified: true,
					RequestedDPI:     req.DPI,
					SnappedDPI:       req.DPI,
					AppliedDPI:       m575DPI,
					PreviousDPI:      prev,
					Device:           &d,
				})
			}
			prev := pebbleDPI
			pebbleDPI = req.DPI
			d := mockPebble(pebbleDPI, true)
			return json.Marshal(uiapp.DPISetResponse{
				OK:               true,
				ReadbackVerified: true,
				RequestedDPI:     req.DPI,
				SnappedDPI:       req.DPI,
				AppliedDPI:       pebbleDPI,
				PreviousDPI:      prev,
				Device:           &d,
			})
		default:
			return []byte(`{"ok":true}`), nil
		}
	}

	var ctrl *uiapp.Controller
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		ctrl = uiapp.NewController(cx, uiapp.LaunchOptions{
			ConfigPath:        cfgPath,
			PluginDirs:        []string{pluginsDir},
			SkipTray:          true,
			InitialAppearance: core.AppearanceDark,
			InitialPage:       uiapp.PageMouseDPI,
			InitialTab:        uiapp.TabMouseDPI,
			DPIInvoker:        invoker,
			DPIRestoreTiming:  fastDPITiming(),
		})
		return uiapp.SettingsRootView(cx, ctrl)
	}, nsgotest.Size(1040, 660))

	app.WaitUntil(2*time.Second, func() bool {
		return !ctrl.DPIBusy.Get() && len(ctrl.DPIDevices.Get()) == 2
	})

	// 1. Simulate Bluetooth reconnect where M575 dropped to 400 DPI, is initially not ready, and fails first set_dpi once.
	mu.Lock()
	m575DPI = 400
	m575Ready = false
	failFirstSet = true
	mu.Unlock()

	app.PostTest(func() {
		ctrl.HandleMouseDPIPluginEvent(plugin.PluginEvent{
			PluginID: brand.MouseDPIPluginID,
			Kind:     "dpi_device_connected",
			Message:  "ERGO M575 (Bluetooth Low Energy)",
			Payload:  `{"device_key":"046D:B027:M575-UNIT","model_key":"046D:B027","product":"ERGO M575"}`,
		})
	})

	app.WaitUntil(3*time.Second, func() bool {
		mu.Lock()
		got := m575DPI
		mu.Unlock()
		return got == 1100 && strings.Contains(ctrl.DPIStatusNote.Get(), "1100 DPI")
	})

	// 2. Simulate macOS system wake where BOTH M575 (400) and Pebble (1000) reset -> both must be restored!
	mu.Lock()
	m575DPI = 400
	pebbleDPI = 1000
	mu.Unlock()

	app.PostTest(func() {
		ctrl.HandleMouseDPIPluginEvent(plugin.PluginEvent{
			PluginID: brand.MouseDPIPluginID,
			Kind:     "dpi_system_wake",
			Message:  "macOS system wake detected",
			Payload:  `{}`,
		})
	})

	app.WaitUntil(3*time.Second, func() bool {
		mu.Lock()
		ok := m575DPI == 1100 && pebbleDPI == 1200
		mu.Unlock()
		return ok
	})

	// 3. Turn OFF auto-restore switch -> reconnect must NOT call set_dpi!
	app.PostTest(func() { ctrl.ToggleDPIAutoRestore(false) })
	app.Settle()

	mu.Lock()
	m575DPI = 400
	callsBefore := setCalls
	mu.Unlock()

	app.PostTest(func() {
		ctrl.HandleMouseDPIPluginEvent(plugin.PluginEvent{
			PluginID: brand.MouseDPIPluginID,
			Kind:     "dpi_device_connected",
			Message:  "ERGO M575",
			Payload:  `{"device_key":"046D:B027:M575-UNIT","model_key":"046D:B027","product":"ERGO M575"}`,
		})
	})
	time.Sleep(120 * time.Millisecond)
	app.Settle()

	mu.Lock()
	callsAfter := setCalls
	gotDPI := m575DPI
	mu.Unlock()
	if callsAfter != callsBefore || gotDPI != 400 {
		t.Fatalf("auto-restore fired even when AutoRestoreOnReconnect=false (calls %d -> %d, dpi=%d)", callsBefore, callsAfter, gotDPI)
	}
}

func TestDPINoWritesWhenPreferredDPIEmpty(t *testing.T) {
	if !nativeext.Supported {
		t.Skip("desktop nativeext required")
	}

	pluginsDir, err := filepath.Abs(filepath.Join("..", "..", "plugins"))
	if err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(t.TempDir(), "config.json")

	var setCalls atomic.Int32
	invoker := func(method string, _ []byte) ([]byte, error) {
		switch method {
		case "list_devices":
			return json.Marshal(uiapp.DPIListResponse{
				Devices:               []uiapp.DPIDevice{mockM575(400, true)},
				InputMonitoringAccess: "granted",
			})
		case "set_dpi":
			setCalls.Add(1)
			return []byte(`{"ok":true,"readback_verified":true}`), nil
		default:
			return []byte(`{"ok":true}`), nil
		}
	}

	var ctrl *uiapp.Controller
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		ctrl = uiapp.NewController(cx, uiapp.LaunchOptions{
			ConfigPath:        cfgPath,
			PluginDirs:        []string{pluginsDir},
			SkipTray:          true,
			InitialAppearance: core.AppearanceDark,
			InitialPage:       uiapp.PageMouseDPI,
			InitialTab:        uiapp.TabMouseDPI,
			DPIInvoker:        invoker,
			DPIRestoreTiming:  fastDPITiming(),
		})
		return uiapp.SettingsRootView(cx, ctrl)
	}, nsgotest.Size(1040, 660))

	app.WaitUntil(2*time.Second, func() bool {
		return !ctrl.DPIBusy.Get() && len(ctrl.DPIDevices.Get()) == 1
	})
	app.PostTest(func() {
		ctrl.HandleMouseDPIPluginEvent(plugin.PluginEvent{
			PluginID: brand.MouseDPIPluginID,
			Kind:     "dpi_device_connected",
			Payload:  `{"device_key":"046D:B027:M575-UNIT"}`,
		})
		ctrl.HandleMouseDPIPluginEvent(plugin.PluginEvent{
			PluginID: brand.MouseDPIPluginID,
			Kind:     "dpi_system_wake",
			Payload:  `{}`,
		})
	})
	time.Sleep(120 * time.Millisecond)
	app.Settle()

	if got := setCalls.Load(); got != 0 {
		t.Fatalf("expected 0 hardware set_dpi calls when PreferredDPI is empty, got %d", got)
	}
}

// Regression test for P1 #5:
// When initial TCC permissions are all granted, the background permission watcher parks
// (PermissionWatchActive() == false). If an async DPI HID probe later reports PermissionDenied
// (0xe00002e2), DPIPermissionDenied flips true AND MUST immediately wake the parked watcher.
func TestAsyncDPIPermissionDeniedWakesParkedPermissionWatcher(t *testing.T) {
	if !nativeext.Supported {
		t.Skip("desktop nativeext required")
	}

	pluginsDir, err := filepath.Abs(filepath.Join("..", "..", "plugins"))
	if err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(t.TempDir(), "config.json")

	var denyDPI atomic.Bool
	invoker := func(method string, _ []byte) ([]byte, error) {
		switch method {
		case "list_devices":
			if denyDPI.Load() {
				return json.Marshal(uiapp.DPIListResponse{
					Devices:               []uiapp.DPIDevice{mockM575(400, false)},
					PermissionDenied:      true,
					InputMonitoringAccess: "denied",
					Error:                 "IOHIDDeviceOpen denied (0xe00002e2)",
				})
			}
			return json.Marshal(uiapp.DPIListResponse{
				Devices:               []uiapp.DPIDevice{mockM575(800, true)},
				InputMonitoringAccess: "granted",
			})
		default:
			return []byte(`{"ok":true}`), nil
		}
	}

	var ctrl *uiapp.Controller
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		ctrl = uiapp.NewController(cx, uiapp.LaunchOptions{
			ConfigPath:        cfgPath,
			PluginDirs:        []string{pluginsDir},
			SkipTray:          true,
			InitialAppearance: core.AppearanceDark,
			InitialPage:       uiapp.PageMouseDPI,
			InitialTab:        uiapp.TabMouseDPI,
			DPIInvoker:        invoker,
			DPIRestoreTiming:  fastDPITiming(),
			PermissionProbe: func(core.Permission) (core.PermissionStatus, bool) {
				return core.PermissionGranted, true
			},
			ScreenCaptureProbe: func() bool { return true },
		})
		return uiapp.SettingsRootView(cx, ctrl)
	}, nsgotest.Size(1040, 660))

	app.WaitUntil(2*time.Second, func() bool {
		return !ctrl.DPIBusy.Get() && len(ctrl.DPIDevices.Get()) == 1
	})
	if ctrl.DPIPermissionDenied.Get() {
		t.Fatalf("expected initial DPIPermissionDenied=false")
	}
	if ctrl.PermissionWatchActive() {
		t.Fatalf("expected permission watcher to be parked when all permissions are granted")
	}

	// Simulate async HID++ TCC denial on refresh -> watcher MUST wake up!
	denyDPI.Store(true)
	app.PostTest(func() {
		ctrl.RefreshDPIDevices()
	})
	app.WaitUntil(2*time.Second, func() bool {
		return ctrl.DPIPermissionDenied.Get() && ctrl.PermissionWatchActive()
	})
}
