package uiapp_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/nativeext"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"github.com/pocketlake/tuck/internal/config"
	"github.com/pocketlake/tuck/internal/plugins/menubar"
	"github.com/pocketlake/tuck/internal/uiapp"
)

func TestRescueHotkeyNormalizationAndRuntimeRebind(t *testing.T) {
	if !nativeext.Supported {
		t.Skip("desktop nativeext required")
	}
	pluginsDir, err := filepath.Abs(filepath.Join("..", "..", "plugins"))
	if err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(t.TempDir(), "config.json")

	// Seed legacy config containing "cmd+opt+t" to verify load-time normalization.
	rawLegacy := `{"schema_version":3,"launch_hidden":true,"show_tray_title":true,"rescue_hotkey":"cmd+opt+t","plugins":{}}`
	if err := config.SaveAtomic(cfgPath, config.DefaultAppConfig()); err != nil {
		t.Fatal(err)
	}
	if err := writeRawFile(cfgPath, rawLegacy); err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	var events []string
	observer := func(action, slot, key string) {
		if slot != "rescue" {
			return
		}
		mu.Lock()
		events = append(events, action+":"+key)
		mu.Unlock()
	}

	var ctrl *uiapp.Controller
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		ctrl = uiapp.NewController(cx, uiapp.LaunchOptions{
			ConfigPath:        cfgPath,
			PluginDirs:        []string{pluginsDir},
			SkipTray:          true,
			InitialAppearance: core.AppearanceDark,
			HotkeyObserver:    observer,
		})
		return uiapp.SettingsRootView(cx, ctrl)
	}, nsgotest.Size(1040, 660), nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}))

	if got := ctrl.RescueHotkey.Get(); got != "cmd+alt+t" {
		t.Fatalf("initial RescueHotkey = %q, want cmd+alt+t", got)
	}
	if got := ctrl.BoundRescueHotkey(); got != "cmd+alt+t" {
		t.Fatalf("initial BoundRescueHotkey = %q, want cmd+alt+t", got)
	}

	// Change rescue hotkey at runtime using legacy "ctrl+opt+t" spelling -> must unregister old and register normalized "ctrl+alt+t".
	app.PostTest(func() { ctrl.SetRescueHotkey("ctrl+opt+t") })
	app.Settle()

	if got := ctrl.RescueHotkey.Get(); got != "ctrl+alt+t" {
		t.Fatalf("RescueHotkey after SetRescueHotkey = %q, want ctrl+alt+t", got)
	}
	if got := ctrl.BoundRescueHotkey(); got != "ctrl+alt+t" {
		t.Fatalf("BoundRescueHotkey after SetRescueHotkey = %q, want ctrl+alt+t", got)
	}

	// Change again to cmd+shift+t -> must unregister ctrl+alt+t and register cmd+shift+t.
	app.PostTest(func() { ctrl.SetRescueHotkey("cmd+shift+t") })
	app.Settle()

	mu.Lock()
	gotEvents := slices.Clone(events)
	mu.Unlock()
	wantEvents := []string{
		"register:cmd+alt+t",
		"unregister:cmd+alt+t",
		"register:ctrl+alt+t",
		"unregister:ctrl+alt+t",
		"register:cmd+shift+t",
	}
	if !slices.Equal(gotEvents, wantEvents) {
		t.Fatalf("rescue hotkey lifecycle = %v, want %v", gotEvents, wantEvents)
	}

	// Verify persisted config contains normalized key.
	persisted, err := config.EnsureAndLoad(cfgPath)
	if err != nil {
		t.Fatalf("reload persisted config: %v", err)
	}
	if persisted.RescueHotkey != "cmd+shift+t" {
		t.Fatalf("persisted RescueHotkey = %q, want cmd+shift+t", persisted.RescueHotkey)
	}
}

func TestTuckBarHideOnBlurSyncPreventsSwallowedClick(t *testing.T) {
	if !nativeext.Supported {
		t.Skip("desktop nativeext required")
	}
	pluginsDir, err := filepath.Abs(filepath.Join("..", "..", "plugins"))
	if err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(t.TempDir(), "config.json")

	fb := &uiFakeMenuBarBackend{
		snap: menubar.LiveSnapshot{
			DisplayID:            1,
			ScreenCaptureAccess:  true,
			AccessibilityTrusted: true,
			SeparatorFound:       true,
			SeparatorX:           1020,
			SeparatorWidth:       26,
			SeparatorOnScreen:    true,
			SpacerFound:          true,
			SpacerX:              1004,
			SpacerWidth:          16,
			SpacerOrderValid:     true,
			Items: []menubar.LiveMenuItem{
				{ID: "h1", IdentityKey: "com.docker::Item-0::#0", WindowID: 21, Owner: "Docker", X: 860, Width: 34, Height: 30, OnScreen: false},
			},
		},
	}

	var ctrl *uiapp.Controller
	var panel *core.Window
	app := nsgotest.StartApp(t, func(cx *core.Scope) {
		desktop.SetShutdownMode(cx, desktop.ShutdownOnExplicit)
		ctrl = uiapp.NewController(cx, uiapp.LaunchOptions{
			ConfigPath:        cfgPath,
			PluginDirs:        []string{pluginsDir},
			SkipTray:          true,
			InitialAppearance: core.AppearanceDark,
			MenuBarBackend:    fb,
		})
		ctrl.SetTuckBarBlurGuardForTests(0)
		cx.SetMainView(func(mcx *core.Scope) core.Node {
			return uiapp.SettingsRootView(mcx, ctrl)
		})
		panel = desktop.OpenPanel(cx, desktop.PanelOptions{
			Width:       520,
			Height:      64,
			FitContent:  true,
			Transparent: true,
			HideOnBlur:  true,
		}, func(pcx *core.Scope) core.Node {
			return uiapp.TuckBarView(pcx, ctrl)
		})
		ctrl.BindTuckBarPanel(cx, panel)
	}, nsgotest.Size(1040, 660), nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}))
	if panel == nil {
		t.Fatalf("expected non-nil HideOnBlur panel under nsgotest.StartApp")
	}

	// 1. First click on menu bar separator opens Tuck Bar & makes panel visible.
	app.Post(func() {
		ctrl.HandleMenuBarNativeEvent(menubar.NativeEvent{
			Type:    "toggle",
			Source:  "click",
			AnchorX: 1020,
			AnchorY: 32,
		})
	})
	app.Settle()
	if !ctrl.MenuBarStatus.Get().TuckBar.Open || !panel.Visible() {
		t.Fatalf("expected Tuck Bar open and panel visible, got open=%v visible=%v",
			ctrl.MenuBarStatus.Get().TuckBar.Open, panel.Visible())
	}

	// 2. Simulate HideOnBlur external click dismissing the panel directly (without calling CloseTuckBar).
	app.Post(func() {
		panel.Hide()
	})
	app.Settle()
	if panel.Visible() {
		t.Fatalf("expected panel hidden after blur")
	}
	if ctrl.MenuBarStatus.Get().TuckBar.Open {
		t.Fatalf("BUG REGRESSION: menuBarPlugin TuckBar.Open remained true after HideOnBlur hid the panel")
	}

	// 3. Next click on separator MUST immediately re-open Tuck Bar (must NOT swallow the click).
	app.Post(func() {
		ctrl.HandleMenuBarNativeEvent(menubar.NativeEvent{
			Type:    "toggle",
			Source:  "click",
			AnchorX: 1020,
			AnchorY: 32,
		})
	})
	app.Settle()
	if !ctrl.MenuBarStatus.Get().TuckBar.Open || !panel.Visible() {
		t.Fatalf("BUG REGRESSION: next click after HideOnBlur was swallowed (open=%v visible=%v)",
			ctrl.MenuBarStatus.Get().TuckBar.Open, panel.Visible())
	}
}

func TestTCCBannerAndAutoRecoveryWithoutRestart(t *testing.T) {
	if !nativeext.Supported {
		t.Skip("desktop nativeext required")
	}
	pluginsDir, err := filepath.Abs(filepath.Join("..", "..", "plugins"))
	if err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(t.TempDir(), "config.json")

	// Pre-configure hidden_items (Docker) and preferred M575 DPI (1100).
	initCfg := config.DefaultAppConfig()
	mc := initCfg.MenuBar()
	mc.HiddenItems = []string{"Docker"}
	initCfg.SetMenuBar(mc)
	md := initCfg.MouseDPI()
	md.AutoApplyOnLaunch = true
	md.AutoRestoreOnReconnect = true
	md.SetPreferredDPI("046D:B027:M575-UNIT", "046D:B027", 1100)
	initCfg.SetMouseDPI(md)
	if err := config.SaveAtomic(cfgPath, initCfg); err != nil {
		t.Fatal(err)
	}

	var axGranted atomic.Bool
	var scGranted atomic.Bool
	var imGranted atomic.Bool

	var dpiMu sync.Mutex
	m575DPI := 400

	fb := &reconcileFakeMenuBarBackend{
		snap: menubar.LiveSnapshot{
			DisplayID:            1,
			ScreenCaptureAccess:  false,
			AccessibilityTrusted: false,
			SeparatorFound:       true,
			SeparatorX:           1000,
			SeparatorY:           0,
			SeparatorWidth:       26,
			SeparatorHeight:      33,
			SeparatorOnScreen:    true,
			SpacerFound:          true,
			SpacerX:              984,
			SpacerWidth:          16,
			SpacerOrderValid:     true,
			ScreenWidth:          1512,
			Items: []menubar.LiveMenuItem{
				{ID: "docker", IdentityKey: "com.docker::Item-0::#0", WindowID: 41, Owner: "Docker", X: 1080, Y: 0, Width: 34, Height: 33, OnScreen: true},
				{ID: "wifi", IdentityKey: "com.apple.wifi::WiFi::#0", WindowID: 42, Owner: "Wi-Fi", X: 1140, Y: 0, Width: 30, Height: 33, OnScreen: true},
			},
		},
	}

	dpiInvoker := func(method string, payload []byte) ([]byte, error) {
		if !imGranted.Load() {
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
		dpiMu.Lock()
		defer dpiMu.Unlock()
		switch method {
		case "list_devices":
			return json.Marshal(uiapp.DPIListResponse{
				Devices:               []uiapp.DPIDevice{mockM575(m575DPI, true)},
				InputMonitoringAccess: "granted",
			})
		case "set_dpi":
			var req struct {
				DeviceKey string `json:"device_key"`
				DPI       int    `json:"dpi"`
			}
			_ = json.Unmarshal(payload, &req)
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
			InitialPage:       uiapp.PageOverview,
			MenuBarBackend:    fb,
			DPIInvoker:        dpiInvoker,
			DPIRestoreTiming:  fastDPITiming(),
			PermissionProbe: func(p core.Permission) (core.PermissionStatus, bool) {
				switch p {
				case core.PermissionAccessibility:
					if axGranted.Load() {
						return core.PermissionGranted, true
					}
					return core.PermissionDenied, true
				case core.PermissionInputMonitoring:
					if imGranted.Load() {
						return core.PermissionGranted, true
					}
					return core.PermissionDenied, true
				default:
					return core.PermissionUnknown, false
				}
			},
			ScreenCaptureProbe: func() bool {
				return scGranted.Load()
			},
		})
		return uiapp.SettingsRootView(cx, ctrl)
	}, nsgotest.Size(1040, 660), nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}))

	app.WaitUntil(2*time.Second, func() bool {
		return ctrl.DPIPermissionDenied.Get() && !ctrl.DPIBusy.Get()
	})
	app.Settle()

	// 1. Before TCC grant: prominent banner with both one-click System Settings buttons must be visible!
	if app.Find("id:tcc-permission-banner") == nil {
		t.Fatalf("expected prominent tcc-permission-banner when Accessibility & Screen Recording are missing")
	}
	if app.Find("id:btn-banner-open-accessibility") == nil || app.Find("id:btn-banner-open-screen-capture") == nil {
		t.Fatalf("expected one-click Accessibility and Screen Recording buttons in main window banner")
	}
	if detail := app.Find("id:tcc-permission-banner-detail"); detail == nil || !strings.Contains(detail.Text, "1 个已配置隐藏项") {
		t.Fatalf("expected banner detail to report pending hidden reconciliation count, got %v", detail)
	}
	if fb.dragCount() != 0 {
		t.Fatalf("expected 0 CmdDrag attempts while Accessibility is denied, got %d", fb.dragCount())
	}

	// 2. Grant Accessibility, Screen Recording, and Input Monitoring WITHOUT restarting the app!
	axGranted.Store(true)
	scGranted.Store(true)
	imGranted.Store(true)
	fb.setPermissions(true, true)

	app.PostTest(func() { ctrl.RefreshPermissions() })

	// Verify banner disappears, Docker is automatically reconciled to Hidden, and M575 DPI auto-restores to 1100!
	app.WaitUntil(3*time.Second, func() bool {
		dpiMu.Lock()
		gotDPI := m575DPI
		dpiMu.Unlock()
		st := ctrl.MenuBarStatus.Get()
		return !ctrl.DPIPermissionDenied.Get() &&
			gotDPI == 1100 &&
			st.AccessibilityTrusted &&
			st.ScreenCaptureAccess &&
			len(st.HiddenLiveItems()) == 1 &&
			st.HiddenLiveItems()[0].Owner == "Docker"
	})
	app.Settle()

	if len(app.Query("id:tcc-permission-banner")) != 0 {
		t.Fatalf("expected tcc-permission-banner to auto-dismiss once Accessibility & Screen Recording are granted")
	}
	if got := ctrl.MenuBarStatus.Get().PendingReconcileCount; got != 0 {
		t.Fatalf("expected PendingReconcileCount == 0 after auto-reconcile, got %d", got)
	}
}

type reconcileFakeMenuBarBackend struct {
	mu    sync.Mutex
	snap  menubar.LiveSnapshot
	drags int
}

func (f *reconcileFakeMenuBarBackend) setPermissions(ax, sc bool) {
	f.mu.Lock()
	f.snap.AccessibilityTrusted = ax
	f.snap.ScreenCaptureAccess = sc
	f.mu.Unlock()
}

func (f *reconcileFakeMenuBarBackend) dragCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.drags
}

func (f *reconcileFakeMenuBarBackend) SetController(state menubar.ControllerState) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !state.Enabled {
		return nil
	}
	wasCollapsed := f.snap.SpacerWidth > 100
	if state.HiddenCollapsed {
		if !wasCollapsed && f.snap.SpacerFound {
			prevSpacerX := f.snap.SpacerX
			for i := range f.snap.Items {
				if f.snap.Items[i].X+f.snap.Items[i].Width/2 < prevSpacerX {
					f.snap.Items[i].X -= 5000
					f.snap.Items[i].OnScreen = false
				}
			}
		}
		f.snap.SpacerWidth = 5000
		f.snap.SpacerX = f.snap.SeparatorX - 5000
	} else {
		if wasCollapsed && f.snap.SpacerFound {
			prevSpacerX := f.snap.SpacerX
			for i := range f.snap.Items {
				if f.snap.Items[i].X+f.snap.Items[i].Width/2 < prevSpacerX {
					f.snap.Items[i].X += 5000
					f.snap.Items[i].OnScreen = true
				}
			}
		}
		f.snap.SpacerWidth = 16
		f.snap.SpacerX = f.snap.SeparatorX - 16
	}
	return nil
}

func (f *reconcileFakeMenuBarBackend) ProbeGeometry() (menubar.LiveSnapshot, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	cp := f.snap
	cp.Items = slices.Clone(f.snap.Items)
	return cp, nil
}

func (f *reconcileFakeMenuBarBackend) ResolveAXIdentities(int) (map[uint32]menubar.AXIdentity, error) {
	return nil, nil
}

func (f *reconcileFakeMenuBarBackend) CaptureIcons([]uint32) (menubar.IconCaptureResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return menubar.IconCaptureResult{ScreenCaptureAccess: f.snap.ScreenCaptureAccess, Icons: map[uint32]menubar.CapturedIcon{}}, nil
}

func (f *reconcileFakeMenuBarBackend) ClearIconCache() {}
func (f *reconcileFakeMenuBarBackend) CmdDrag(fromX, _, toX, _, _ int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.drags++
	for i := range f.snap.Items {
		cx := f.snap.Items[i].X + f.snap.Items[i].Width/2
		if cx >= fromX-20 && cx <= fromX+20 {
			f.snap.Items[i].X = toX - f.snap.Items[i].Width/2
			break
		}
	}
	return nil
}
func (f *reconcileFakeMenuBarBackend) ClickAt(int, int) error { return nil }
func (f *reconcileFakeMenuBarBackend) IsMouseInBar() bool     { return false }
func (f *reconcileFakeMenuBarBackend) UserIdleMs() int        { return 5000 }
func (f *reconcileFakeMenuBarBackend) WaitEvent(int) (menubar.NativeEvent, bool) {
	time.Sleep(15 * time.Millisecond)
	return menubar.NativeEvent{}, false
}
func (f *reconcileFakeMenuBarBackend) WakeEvents() {}

func writeRawFile(path, content string) error {
	return os.WriteFile(path, []byte(content), 0o600)
}
