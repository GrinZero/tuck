package uiapp_test

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/nativeext"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"github.com/pocketlake/tuck/internal/brand"
	"github.com/pocketlake/tuck/internal/plugins/menubar"
	"github.com/pocketlake/tuck/internal/uiapp"
)

func TestPermissionButtonsInvokeNativeRequestThenGuideWithAppPath(t *testing.T) {
	if !nativeext.Supported {
		t.Skip("desktop nativeext required")
	}
	pluginsDir, err := filepath.Abs(filepath.Join("..", "..", "plugins"))
	if err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	appBundle := "/Applications/Tuck.app"

	var (
		mu         sync.Mutex
		trace      []string
		guideDones = map[core.Permission]func(core.PermissionStatus){}
		revealed   []string
		imGranted  bool
	)
	record := func(entry string) {
		mu.Lock()
		trace = append(trace, entry)
		mu.Unlock()
	}

	fb := &reconcileFakeMenuBarBackend{
		snap: menubar.LiveSnapshot{
			DisplayID:            1,
			ScreenCaptureAccess:  false,
			AccessibilityTrusted: false,
			SeparatorFound:       true,
			SeparatorX:           1000,
			SeparatorWidth:       26,
			SeparatorOnScreen:    true,
			SpacerFound:          true,
			SpacerX:              984,
			SpacerWidth:          16,
			SpacerOrderValid:     true,
			ScreenWidth:          1512,
			Items: []menubar.LiveMenuItem{
				{ID: "wifi", IdentityKey: "com.apple.wifi::WiFi::#0", WindowID: 42, Owner: "Wi-Fi", X: 1140, Y: 0, Width: 30, Height: 33, OnScreen: true},
			},
		},
	}

	dpiInvoker := func(method string, _ []byte) ([]byte, error) {
		mu.Lock()
		grantedNow := imGranted
		mu.Unlock()
		if grantedNow {
			return json.Marshal(uiapp.DPIListResponse{
				Devices:               []uiapp.DPIDevice{mockM575(1100, true)},
				PermissionDenied:      false,
				InputMonitoringAccess: "granted",
			})
		}
		blocked := mockM575(0, false)
		blocked.PermissionDenied = true
		blocked.IOReturnHex = "0xe00002e2"
		return json.Marshal(uiapp.DPIListResponse{
			Devices:               []uiapp.DPIDevice{blocked},
			PermissionDenied:      true,
			PermissionKind:        "input_monitoring",
			InputMonitoringAccess: "denied",
			IOReturnHex:           "0xe00002e2",
			Error:                 "IOHIDManagerOpen denied (0xe00002e2)",
		})
	}

	var ctrl *uiapp.Controller
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		ctrl = uiapp.NewController(cx, uiapp.LaunchOptions{
			ConfigPath:        cfgPath,
			PluginDirs:        []string{pluginsDir},
			SkipTray:          true,
			InitialAppearance: core.AppearanceDark,
			InitialPage:       uiapp.PageOverview,
			MenuBarBackend:    fb,
			DPIInvoker:        dpiInvoker,
			DPIRestoreTiming:  fastDPITiming(),
			AppBundlePath:     appBundle,
			PermissionProbe: func(p core.Permission) (core.PermissionStatus, bool) {
				if p == core.PermissionAccessibility || p == core.PermissionInputMonitoring {
					return core.PermissionDenied, true
				}
				return core.PermissionUnknown, false
			},
			ScreenCaptureProbe: func() bool { return false },
			PermissionRequester: func(p core.Permission) (bool, bool) {
				record("request:" + string(p))
				return false, true
			},
			PermissionGuider: func(p core.Permission, opts desktop.GuideOptions, done func(core.PermissionStatus)) (func(), bool) {
				record("guide:" + string(p) + ":" + opts.App + ":" + opts.Name)
				mu.Lock()
				guideDones[p] = done
				mu.Unlock()
				return func() {}, true
			},
			AppRevealer: func(path string) {
				mu.Lock()
				revealed = append(revealed, path)
				mu.Unlock()
			},
		})
		return uiapp.SettingsRootView(cx, ctrl)
	}, nsgotest.Size(1040, 660), nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}))

	app.WaitUntil(2*time.Second, func() bool {
		return ctrl.DPIPermissionDenied.Get() && !ctrl.DPIBusy.Get()
	})
	app.Settle()

	// 1. All 3 permission buttons + draggable Tuck.app capsule must appear in top TCC banner.
	for _, id := range []string{
		"tcc-permission-banner",
		"tcc-drag-app-capsule",
		"btn-banner-open-accessibility",
		"btn-banner-open-screen-capture",
		"btn-banner-open-input-monitoring",
	} {
		if app.Find("id:"+id) == nil {
			t.Fatalf("expected element id:%s in top TCC banner", id)
		}
	}

	// Click each banner CTA -> must call native Request BEFORE GuidePermission with Tuck.app path.
	app.Press("id:btn-banner-open-accessibility")
	app.Press("id:btn-banner-open-screen-capture")
	app.Press("id:btn-banner-open-input-monitoring")

	// Click draggable capsule -> accessible Reveal-in-Finder fallback receives /Applications/Tuck.app.
	app.Press("id:tcc-drag-app-capsule")

	wantPrefix := []string{
		"request:accessibility",
		"guide:accessibility:" + appBundle + ":" + brand.AppName,
		"request:screen-recording",
		"guide:screen-recording:" + appBundle + ":" + brand.AppName,
		"request:input-monitoring",
		"guide:input-monitoring:" + appBundle + ":" + brand.AppName,
	}
	mu.Lock()
	gotTrace := slices.Clone(trace)
	mu.Unlock()
	if !slices.Equal(gotTrace, wantPrefix) {
		t.Fatalf("banner request/guide order mismatch:\n got: %v\nwant: %v", gotTrace, wantPrefix)
	}

	// 2. Navigate to Mouse DPI page -> DPI permission card must show draggable capsule & trigger request->guide.
	app.PostTest(func() { ctrl.Navigate(uiapp.PageMouseDPI) })
	app.Settle()
	if app.Find("id:dpi-drag-app-capsule") == nil {
		t.Fatalf("expected id:dpi-drag-app-capsule in Mouse DPI permission card")
	}
	app.Press("id:btn-dpi-open-input-monitoring")
	app.Press("id:dpi-drag-app-capsule")

	// 3. Open Global Settings sheet -> all 3 permission buttons + draggable capsule must be present.
	app.Press("id:btn-open-advanced-settings")
	for _, id := range []string{
		"btn-adv-accessibility",
		"btn-adv-screen-capture",
		"btn-adv-input-monitoring",
		"settings-drag-app-capsule",
	} {
		if app.Find("id:"+id) == nil {
			t.Fatalf("expected id:%s in Global Settings sheet", id)
		}
	}
	app.Press("id:btn-adv-accessibility")
	app.Press("id:settings-drag-app-capsule")

	// Toggle Light mode and confirm capsules remain mounted cleanly.
	app.Press("id:btn-toggle-appearance")
	if ctrl.IsDark.Get() {
		t.Fatalf("expected Light mode")
	}
	if app.Find("id:settings-drag-app-capsule") == nil {
		t.Fatalf("settings-drag-app-capsule missing in Light mode")
	}

	mu.Lock()
	gotReveals := slices.Clone(revealed)
	gotTraceAll := slices.Clone(trace)
	axDone := guideDones[core.PermissionAccessibility]
	scDone := guideDones[core.PermissionScreenRecording]
	imDone := guideDones[core.PermissionInputMonitoring]
	mu.Unlock()

	if len(gotReveals) != 3 {
		t.Fatalf("expected 3 accessible reveal-in-Finder clicks across capsules, got %v", gotReveals)
	}
	for _, p := range gotReveals {
		if p != appBundle {
			t.Fatalf("revealed path = %q, want %q", p, appBundle)
		}
	}
	wantAll := append(slices.Clone(wantPrefix),
		"request:input-monitoring",
		"guide:input-monitoring:"+appBundle+":"+brand.AppName,
		"request:accessibility",
		"guide:accessibility:"+appBundle+":"+brand.AppName,
	)
	if !slices.Equal(gotTraceAll, wantAll) {
		t.Fatalf("full request/guide order mismatch:\n got: %v\nwant: %v", gotTraceAll, wantAll)
	}

	// 4. Simulate GuidePermission completion callbacks -> banner auto-dismisses without restart.
	if axDone == nil || scDone == nil || imDone == nil {
		t.Fatalf("expected guide completion callbacks for all 3 permissions")
	}
	mu.Lock()
	imGranted = true
	mu.Unlock()
	app.PostTest(func() {
		ctrl.ShowSettings.Set(false)
		ctrl.Navigate(uiapp.PageOverview)
		fb.setPermissions(true, true)
		axDone(core.PermissionGranted)
		scDone(core.PermissionGranted)
		imDone(core.PermissionGranted)
	})
	app.WaitUntil(2*time.Second, func() bool {
		st := ctrl.MenuBarStatus.Get()
		return st.AccessibilityTrusted && st.ScreenCaptureAccess && !ctrl.DPIPermissionDenied.Get()
	})
	app.Settle()

	if len(app.Query("id:tcc-permission-banner")) != 0 {
		t.Fatalf("expected tcc-permission-banner to auto-dismiss once all 3 guides report granted")
	}
}
