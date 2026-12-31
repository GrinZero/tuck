package uiapp_test

import (
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nativeext"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"github.com/pocketlake/tuck/internal/brand"
	"github.com/pocketlake/tuck/internal/config"
	"github.com/pocketlake/tuck/internal/plugins/menubar"
	"github.com/pocketlake/tuck/internal/safety"
	"github.com/pocketlake/tuck/internal/uiapp"
)

func TestMain(m *testing.M) { nsgotest.Main(m) }

func TestTuckV3MultiPluginUIConsistencyAndAllFourTools(t *testing.T) {
	if !nativeext.Supported {
		t.Skip("desktop nativeext required")
	}

	pluginsDir, err := filepath.Abs(filepath.Join("..", "..", "plugins"))
	if err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(t.TempDir(), "config.json")

	fbMain := &uiFakeMenuBarBackend{
		snap: menubar.LiveSnapshot{
			DisplayID:               1,
			ScreenCaptureAccess:     true,
			AccessibilityTrusted:    true,
			SeparatorFound:          true,
			SeparatorX:              1020,
			SeparatorWidth:          26,
			SeparatorOnScreen:       true,
			SpacerFound:             true,
			SpacerX:                 1004,
			SpacerWidth:             16,
			SpacerOrderValid:        true,
			AlwaysHiddenSepFound:    true,
			AlwaysHiddenSepX:        760,
			AlwaysHiddenSepWidth:    16,
			AlwaysHiddenSpacerFound: true,
			AlwaysHiddenSpacerX:     744,
			AlwaysHiddenSpacerWidth: 16,
			Items: []menubar.LiveMenuItem{
				{ID: "ah1", IdentityKey: "com.bg.agent::Item-0::#0", WindowID: 10, Owner: "SyncAgent", X: 620, Width: 30, Height: 30, OnScreen: false},
				{ID: "h1", IdentityKey: "com.docker::Item-0::#0", WindowID: 11, Owner: "Docker", X: 860, Width: 34, Height: 30, OnScreen: false},
				{ID: "v1", IdentityKey: "com.apple.wifi::WiFi::#0", WindowID: 12, Owner: "Wi-Fi", X: 1120, Width: 30, Height: 30, OnScreen: true},
			},
		},
	}

	var ctrl *uiapp.Controller
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		ctrl = uiapp.NewController(cx, uiapp.LaunchOptions{
			ConfigPath:        cfgPath,
			PluginDirs:        []string{pluginsDir},
			SkipTray:          true,
			InitialAppearance: core.AppearanceDark,
			InitialPage:       uiapp.PageOverview,
			MenuBarBackend:    fbMain,
			ConflictStatus: safety.ConflictDaemonStatus{
				Detected: true,
			},
		})
		return uiapp.SettingsRootView(cx, ctrl)
	}, nsgotest.Size(1040, 660))

	// 1. Overview shell + QA Fix #3 state consistency:
	// Default: MenuBar=ON, Capture=ON, KeepAwake=OFF, SideChord=Preview(not live) => RunningPluginCount == 2!
	if got := app.Find("id:brand-title").Text; got != brand.AppName {
		t.Fatalf("brand title = %q, want %q", got, brand.AppName)
	}
	if got := app.Find("id:overview-filter-text-running").Text; got != "运行中 (2)" {
		t.Fatalf("running filter text = %q, want 运行中 (2) (strictly aligned with active switches & rail dots)", got)
	}
	if ctrl.IsPluginRunning(uiapp.PageSideChord) {
		t.Fatalf("side-chord in safe preview mode must not report running=true")
	}

	// Dark / Light live toggle
	if !ctrl.IsDark.Get() {
		t.Fatal("expected initial dark mode")
	}
	app.Press("id:btn-toggle-appearance")
	if ctrl.IsDark.Get() {
		t.Fatal("expected light mode after toggle")
	}
	app.Press("id:btn-toggle-appearance")
	if !ctrl.IsDark.Get() {
		t.Fatal("expected dark mode after second toggle")
	}

	// 2. MenuBar page: Three-Zone horizontal capsules + Tuck Bar toggle + refresh + live item move
	app.Press("id:rail-menubar")
	if got := app.Find("id:workspace-title").Text; got != "顶栏收纳" {
		t.Fatalf("menubar title = %q", got)
	}
	if app.Find("id:menubar-capsule-visible") == nil ||
		app.Find("id:menubar-capsule-hidden") == nil ||
		app.Find("id:menubar-capsule-always-hidden") == nil {
		t.Fatalf("expected three-zone visible, hidden, and always-hidden capsules")
	}
	app.Press("id:btn-menubar-refresh")
	app.Press("id:menubar-mode-expanded")
	// Default expand mode is tuck_bar, so pressing quick action opens Tuck Bar!
	if !ctrl.MenuBarStatus.Get().TuckBar.Open {
		t.Fatalf("expected Tuck Bar to open in default tuck_bar mode")
	}
	app.Press("id:menubar-expandmode-inline")
	app.Press("id:menubar-mode-expanded")
	if ctrl.MenuBarConfig.Get().Collapsed {
		t.Fatalf("expected menubar collapsed=false after toggling in inline mode")
	}
	// Move a movable live item between zones if any were discovered
	if items := ctrl.MenuBarStatus.Get().LiveItems; len(items) > 0 {
		for _, it := range items {
			if !it.Immovable {
				beforeZone := it.Zone
				app.PostTest(func() { ctrl.MoveLiveMenuBarItem(it.ID, beforeZone != "hidden") })
				app.Settle()
				break
			}
		}
	}

	// 3. Capture page: QA Fix #5 (no duplicate CTA in stage footer) + sample Pin creation
	app.Press("id:rail-capture")
	if got := app.Find("id:workspace-title").Text; got != "截图与贴图" {
		t.Fatalf("capture title = %q", got)
	}
	if got := app.Find("id:stage-guide-text").Text; strings.Contains(got, "立即区域截图") {
		t.Fatalf("stage footer should not duplicate primary CTA: %q", got)
	}
	app.Press("id:btn-demo-pin")
	if len(ctrl.CaptureStatus.Get().Pins) != 1 {
		t.Fatalf("expected 1 pin after clicking + 新建示例贴图, got %d", len(ctrl.CaptureStatus.Get().Pins))
	}

	// 4. KeepAwake page: QA Fix #1 LidClosePolicy present & safe assertion handling
	app.Press("id:rail-keepawake")
	if got := app.Find("id:workspace-title").Text; got != "防休眠" {
		t.Fatalf("keepawake title = %q", got)
	}
	if app.Find("id:keepawake-lid-policy") == nil {
		t.Fatalf("expected keepawake-lid-policy control (QA Fix #1)")
	}
	app.PostTest(func() {
		ctrl.UpdateKeepAwakeConfig(func(k *config.KeepAwakeConfig) {
			k.LidClosePolicy = "ac_only"
		}, "test lid policy")
	})
	app.Settle()
	if got := ctrl.KeepAwakeConfig.Get().LidClosePolicy; got != "ac_only" {
		t.Fatalf("lid close policy = %q, want ac_only", got)
	}

	// 5. SideChord page (QA Fix #2): preserved 3x2 rows, inline drawer, middle locked row, dry-run sim & hot reload
	app.Press("id:rail-sidechord")
	if got := app.Find("id:middle-locked-text").Text; got != "保留系统默认操作" {
		t.Fatalf("middle locked text = %q, want 保留系统默认操作", got)
	}
	if !strings.Contains(app.Find("id:workspace-subtitle").Text, "同类输入工具") {
		t.Fatalf("expected conflict avoidance subtitle, got %q", app.Find("id:workspace-subtitle").Text)
	}

	app.PostTest(func() { ctrl.RunSimulation("up_tap") })
	app.Settle()
	if got := app.Find("id:sim-output").Text; !strings.Contains(got, "上侧键轻点 → 回车") {
		t.Fatalf("sim-output for up_tap = %q", got)
	}
	app.PostTest(func() { ctrl.RunSimulation("middle_click") })
	app.Settle()
	if got := app.Find("id:sim-output").Text; !strings.Contains(got, "保留系统默认操作") {
		t.Fatalf("sim-output for middle_click = %q", got)
	}

	// Expand inline drawer -> fast preset -> custom cmd+c -> save -> verify persisted
	app.Press("id:gesture-row-up")
	if ctrl.ExpandedGroup.Get() != uiapp.GroupUp {
		t.Fatalf("expected GroupUp expanded, got %q", ctrl.ExpandedGroup.Get())
	}
	if got := app.Find("id:stage-guide-text").Text; got != "正在编辑上侧键" {
		t.Fatalf("stage guide text while editing = %q", got)
	}
	app.Press("id:preset-fast")
	app.PostTest(func() { ctrl.DraftTapKey.Set("cmd+c") })
	app.Settle()
	app.Press("id:btn-save-group")
	if ctrl.ExpandedGroup.Get() != uiapp.GroupNone {
		t.Fatalf("expected drawer to close after save")
	}

	persisted, err := config.EnsureAndLoad(cfgPath)
	if err != nil {
		t.Fatalf("reload saved config: %v", err)
	}
	if persisted.SideChord().Slots.UpTap != "cmd+c" || persisted.SideChord().UpHoldMs != 150 {
		t.Fatalf("persisted side-chord mismatch: %+v", persisted.SideChord())
	}

	// External config hot-reload
	sc := persisted.SideChord()
	sc.Slots.ChordTap = "f2"
	persisted.SetSideChord(sc)
	if err := config.SaveAtomic(cfgPath, persisted); err != nil {
		t.Fatalf("SaveAtomic external edit: %v", err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		app.Settle()
		if app.Find("id:row-tap-chord-cap").Text == "F2" {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if got := app.Find("id:row-tap-chord-cap").Text; got != "F2" {
		t.Fatalf("UI did not hot-reload external config: chord tap cap = %q, want F2", got)
	}

	// 6. Plugin Hub sheet ("+ 插件")
	app.Press("id:btn-open-plugin-hub")
	if app.Find("id:plugin-hub-modal") == nil {
		t.Fatalf("expected plugin-hub-modal to open")
	}
	app.Press("id:btn-close-plugin-hub")
}

func TestTrayPopoverAndCaptureHUDAndPinViews(t *testing.T) {
	if !nativeext.Supported {
		t.Skip("desktop nativeext required")
	}
	pluginsDir, err := filepath.Abs(filepath.Join("..", "..", "plugins"))
	if err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(t.TempDir(), "config.json")

	// Tray Popover (344x432)
	t.Run("TrayPopover", func(t *testing.T) {
		var ctrl *uiapp.Controller
		app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
			ctrl = uiapp.NewController(cx, uiapp.LaunchOptions{
				ConfigPath:        cfgPath,
				PluginDirs:        []string{pluginsDir},
				SkipTray:          true,
				InitialAppearance: core.AppearanceDark,
				ConflictStatus:    safety.ConflictDaemonStatus{Detected: true},
			})
			return uiapp.TrayPanelView(cx, ctrl, func() {}, func() {})
		}, nsgotest.Size(344, 432))

		if got := app.Find("id:tray-brand-title").Text; got != brand.AppName {
			t.Fatalf("tray brand = %q", got)
		}
		if got := app.Find("id:tray-capture-hotkey").Text; got != "F1" {
			t.Fatalf("tray capture hotkey = %q, want F1", got)
		}
		app.Press("id:tray-btn-theme")
		if ctrl.IsDark.Get() {
			t.Fatalf("expected tray theme toggle to switch to light mode")
		}
	})

	// Capture Overlay HUD + Floating Pin View
	t.Run("CaptureHUDAndPin", func(t *testing.T) {
		var ctrl *uiapp.Controller
		app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
			ctrl = uiapp.NewController(cx, uiapp.LaunchOptions{
				ConfigPath:        cfgPath,
				PluginDirs:        []string{pluginsDir},
				SkipTray:          true,
				InitialAppearance: core.AppearanceDark,
			})
			ctrl.OpenCaptureOverlayDemo()
			return uiapp.CaptureOverlayView(cx, ctrl)
		}, nsgotest.Size(960, 640))

		if got := app.Find("id:hud-size-pill").Text; !strings.Contains(got, "712 × 414") {
			t.Fatalf("unexpected hud size pill: %q", got)
		}
		app.Press("id:hud-btn-undo")
		app.Press("id:hud-btn-redo")
		app.Press("id:hud-btn-pin")
		if len(ctrl.CaptureStatus.Get().Pins) != 1 {
			t.Fatalf("expected 1 pin created from HUD, got %d", len(ctrl.CaptureStatus.Get().Pins))
		}
	})
}

func TestMouseDPIWorkspaceUIAndPresets(t *testing.T) {
	if !nativeext.Supported {
		t.Skip("desktop nativeext required")
	}

	// Unit-test DPI snapping and preset generation for ERGO M575 and Pebble profiles.
	m575 := uiapp.DPIDevice{
		DeviceKey:      "046D:B027:MOCK",
		ModelKey:       "046D:B027",
		Product:        "ERGO M575",
		Transport:      "Bluetooth Low Energy",
		IsM575:         true,
		HIDPPSupported: true,
		CurrentDPI:     400,
		DefaultDPI:     400,
		IsRange:        true,
		MinDPI:         100,
		MaxDPI:         2000,
		Step:           50,
	}
	pebble := uiapp.DPIDevice{
		DeviceKey:      "046D:B021:MOCK",
		ModelKey:       "046D:B021",
		Product:        "Logitech Pebble",
		Transport:      "Bluetooth Low Energy",
		HIDPPSupported: true,
		CurrentDPI:     1000,
		DefaultDPI:     1000,
		IsRange:        true,
		MinDPI:         400,
		MaxDPI:         4000,
		Step:           100,
	}

	if got := uiapp.SnapDPIFor(m575, 1120); got != 1100 {
		t.Fatalf("SnapDPIFor(m575, 1120) = %d, want 1100", got)
	}
	if got := uiapp.SnapDPIFor(pebble, 1140); got != 1100 {
		t.Fatalf("SnapDPIFor(pebble, 1140) = %d, want 1100", got)
	}
	presets := uiapp.DPIPresetsFor(m575)
	if len(presets) != 4 || presets[0] != 400 || presets[2] != 1100 {
		t.Fatalf("unexpected M575 presets: %v", presets)
	}

	pluginsDir, err := filepath.Abs(filepath.Join("..", "..", "plugins"))
	if err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(t.TempDir(), "config.json")

	var ctrl *uiapp.Controller
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		ctrl = uiapp.NewController(cx, uiapp.LaunchOptions{
			ConfigPath:        cfgPath,
			PluginDirs:        []string{pluginsDir},
			SkipTray:          true,
			InitialAppearance: core.AppearanceDark,
		})
		return uiapp.SettingsRootView(cx, ctrl)
	}, nsgotest.Size(1040, 660))

	// Navigate to Side-Buttons page, then switch to Mouse DPI tab via top-bar pill switcher.
	app.Press("id:rail-sidechord")
	app.Press("id:tab-mouse-dpi")
	if ctrl.ActiveTab.Get() != uiapp.TabMouseDPI || ctrl.ActivePage.Get() != uiapp.PageMouseDPI {
		t.Fatalf("expected ActiveTab=TabMouseDPI & PageMouseDPI, got tab=%q page=%q", ctrl.ActiveTab.Get(), ctrl.ActivePage.Get())
	}
	if got := app.Find("id:dpi-workspace-title").Text; got != "鼠标 DPI" {
		t.Fatalf("dpi-workspace-title = %q, want 鼠标 DPI", got)
	}

	// Wait for startup async HID++ 2.0 refresh to finish before injecting deterministic test state.
	app.WaitUntil(3*time.Second, func() bool {
		return !ctrl.DPIBusy.Get()
	})
	app.Settle()

	// Inject deterministic device state (no hardware writes during unit test) and verify device switching + Dark/Light rendering.
	app.PostTest(func() {
		ctrl.DPIDevices.Set([]uiapp.DPIDevice{m575, pebble})
		ctrl.SelectedDPIKey.Set(m575.DeviceKey)
		ctrl.DraftDPI.Set(1100)
		ctrl.DPIBusy.Set(false)
	})
	app.Settle()

	if got := app.Find("id:dpi-value-readout").Text; got != "1100" {
		t.Fatalf("dpi-value-readout = %q, want 1100", got)
	}
	if got := app.Find("id:dpi-sync-status").Text; !strings.Contains(got, "400 DPI") {
		t.Fatalf("dpi-sync-status = %q, want mention of current 400 DPI", got)
	}
	if got := app.Find("id:stage-title").Text; got != "ERGO M575" {
		t.Fatalf("stage-title = %q, want ERGO M575", got)
	}

	// Switch to second mouse (Logitech Pebble) via device pill.
	app.Press("id:dpi-device-pill-1")
	if got := app.Find("id:stage-title").Text; got != "Logitech Pebble" {
		t.Fatalf("stage-title after switching = %q, want Logitech Pebble", got)
	}
	if got := app.Find("id:dpi-value-readout").Text; got != "1000" {
		t.Fatalf("dpi-value-readout for Pebble = %q, want 1000", got)
	}

	// Toggle Light mode while on DPI workspace.
	app.Press("id:btn-toggle-appearance")
	if ctrl.IsDark.Get() {
		t.Fatalf("expected Light appearance on DPI workspace")
	}

	// Switch back to Side-Buttons tab cleanly.
	app.Press("id:tab-side-chord")
	if ctrl.ActiveTab.Get() != uiapp.TabSideChord || ctrl.ActivePage.Get() != uiapp.PageSideChord {
		t.Fatalf("expected ActiveTab=TabSideChord, got tab=%q page=%q", ctrl.ActiveTab.Get(), ctrl.ActivePage.Get())
	}
}

type uiFakeMenuBarBackend struct {
	mu   sync.Mutex
	snap menubar.LiveSnapshot
}

func (f *uiFakeMenuBarBackend) SetController(menubar.ControllerState) error { return nil }
func (f *uiFakeMenuBarBackend) ProbeGeometry() (menubar.LiveSnapshot, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	cp := f.snap
	cp.Items = slices.Clone(f.snap.Items)
	cp.ConflictManagers = slices.Clone(f.snap.ConflictManagers)
	return cp, nil
}
func (f *uiFakeMenuBarBackend) ResolveAXIdentities(int) (map[uint32]menubar.AXIdentity, error) {
	return nil, nil
}
func (f *uiFakeMenuBarBackend) CaptureIcons([]uint32) (menubar.IconCaptureResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return menubar.IconCaptureResult{ScreenCaptureAccess: f.snap.ScreenCaptureAccess, Icons: map[uint32]menubar.CapturedIcon{}}, nil
}
func (f *uiFakeMenuBarBackend) ClearIconCache()                    {}
func (f *uiFakeMenuBarBackend) CmdDrag(int, int, int, int, int) error { return nil }
func (f *uiFakeMenuBarBackend) ClickAt(int, int) error             { return nil }
func (f *uiFakeMenuBarBackend) IsMouseInBar() bool                 { return false }
func (f *uiFakeMenuBarBackend) UserIdleMs() int                    { return 5000 }
func (f *uiFakeMenuBarBackend) WaitEvent(int) (menubar.NativeEvent, bool) {
	time.Sleep(15 * time.Millisecond)
	return menubar.NativeEvent{}, false
}
func (f *uiFakeMenuBarBackend) WakeEvents() {}

func TestThreeZoneConflictReadOnlyTuckBarAndSettingsUI(t *testing.T) {
	if !nativeext.Supported {
		t.Skip("desktop nativeext required")
	}
	pluginsDir, err := filepath.Abs(filepath.Join("..", "..", "plugins"))
	if err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(t.TempDir(), "config.json")

	// 1. Confirmed Ice conflict -> read-only banner shown, NOT notch warning, overview shows not running.
	t.Run("ConflictReadOnlyBannerAndLoginSetting", func(t *testing.T) {
		fb := &uiFakeMenuBarBackend{
			snap: menubar.LiveSnapshot{
				DisplayID:            1,
				ScreenCaptureAccess:  true,
				AccessibilityTrusted: true,
				ConflictLevel:        "confirmed",
				ConflictDetected:     true,
				ConflictManagers:     []string{"Ice"},
				ExternalSpacerCount:  1,
				NotchRightX:          825,
				Items: []menubar.LiveMenuItem{
					{ID: "wifi", IdentityKey: "com.apple.wifi::WiFi::#0", WindowID: 10, Owner: "Wi-Fi", X: 1120, Width: 30, Height: 30, OnScreen: true},
				},
			},
		}
		var ctrl *uiapp.Controller
		app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
			ctrl = uiapp.NewController(cx, uiapp.LaunchOptions{
				ConfigPath:        cfgPath,
				PluginDirs:        []string{pluginsDir},
				SkipTray:          true,
				InitialAppearance: core.AppearanceDark,
				InitialPage:       uiapp.PageMenuBar,
				MenuBarBackend:    fb,
			})
			return uiapp.SettingsRootView(cx, ctrl)
		}, nsgotest.Size(1040, 660))

		banner := app.Find("id:menubar-health-banner")
		if banner == nil || !strings.Contains(banner.Text, "外部菜单栏管理器冲突") || !strings.Contains(banner.Text, "Ice") {
			t.Fatalf("expected honest Ice conflict read-only banner, got %v", banner)
		}
		if strings.Contains(banner.Text, "刘海") {
			t.Fatalf("must not misdiagnose Ice conflict as notch crowding: %q", banner.Text)
		}

		// Open Global Settings sheet -> verify Launch at Login (SMAppService), LaunchHidden, ShowTrayTitle, RescueHotkey.
		app.Press("id:btn-open-advanced-settings")
		if app.Find("id:settings-launch-at-login") == nil ||
			app.Find("id:settings-launch-hidden") == nil ||
			app.Find("id:settings-show-tray-title") == nil ||
			app.Find("id:settings-rescue-hotkey") == nil {
			t.Fatalf("expected P0 global settings controls in advanced-settings-sheet")
		}
		if st := app.Find("id:settings-login-status"); st == nil || !strings.Contains(st.Text, "/Applications/Tuck.app") {
			t.Fatalf("expected honest Applications install status in login readback, got %v", st)
		}
	})

	// 2. Tuck Bar View (Dark & Light + No Screen Recording graceful fallback + 3rd zone toggle)
	t.Run("TuckBarGracefulFallbackAndThirdZone", func(t *testing.T) {
		fb := &uiFakeMenuBarBackend{
			snap: menubar.LiveSnapshot{
				DisplayID:               1,
				ScreenCaptureAccess:     false,
				AccessibilityTrusted:    true,
				SeparatorFound:          true,
				SeparatorX:              1020,
				SeparatorWidth:          26,
				SeparatorOnScreen:       true,
				SpacerFound:             true,
				SpacerX:                 1004,
				SpacerWidth:             16,
				SpacerOrderValid:        true,
				AlwaysHiddenSepFound:    true,
				AlwaysHiddenSepX:        760,
				AlwaysHiddenSepWidth:    16,
				AlwaysHiddenSpacerFound: true,
				AlwaysHiddenSpacerX:     744,
				AlwaysHiddenSpacerWidth: 16,
				Items: []menubar.LiveMenuItem{
					{ID: "ah1", IdentityKey: "com.bg.agent::Item-0::#0", WindowID: 20, Owner: "SyncAgent", X: 620, Width: 30, Height: 30, OnScreen: false},
					{ID: "h1", IdentityKey: "com.docker::Item-0::#0", WindowID: 21, Owner: "Docker", X: 860, Width: 34, Height: 30, OnScreen: false},
					{ID: "h2", IdentityKey: "com.raycast::Item-0::#0", WindowID: 22, Owner: "Raycast", X: 910, Width: 30, Height: 30, OnScreen: false},
					{ID: "v1", IdentityKey: "com.apple.wifi::WiFi::#0", WindowID: 23, Owner: "Wi-Fi", X: 1120, Width: 30, Height: 30, OnScreen: true},
				},
			},
		}
		var ctrl *uiapp.Controller
		app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
			ctrl = uiapp.NewController(cx, uiapp.LaunchOptions{
				ConfigPath:        filepath.Join(t.TempDir(), "tuckbar-cfg.json"),
				PluginDirs:        []string{pluginsDir},
				SkipTray:          true,
				InitialAppearance: core.AppearanceDark,
				InitialPage:       uiapp.PageMenuBar,
				MenuBarBackend:    fb,
			})
			ctrl.OpenTuckBar()
			return uiapp.TuckBarView(cx, ctrl)
		}, nsgotest.Size(520, 64))

		if app.Find("id:tuck-bar-root") == nil {
			t.Fatalf("expected tuck-bar-root")
		}
		if app.Find("id:tuckbar-fallback-badge") == nil {
			t.Fatalf("expected graceful fallback badge when ScreenCaptureAccess=false")
		}
		if app.Find("id:tuckbar-item-com.docker::Item-0::#0") == nil {
			t.Fatalf("expected hidden Docker item rendered in Tuck Bar")
		}
		// Switch Tuck Bar tab to Always-Hidden 3rd section!
		app.Press("id:tuckbar-tab-always-hidden")
		if app.Find("id:tuckbar-item-com.bg.agent::Item-0::#0") == nil {
			t.Fatalf("expected SyncAgent item rendered when switching Tuck Bar to Always-Hidden tab")
		}
	})

	// 3. KeepAwake countdown expiry MUST NOT be restarted when MenuBar settings are saved!
	t.Run("KeepAwakeExpiryNotRestartedByMenuBarSave", func(t *testing.T) {
		var ctrl *uiapp.Controller
		app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
			ctrl = uiapp.NewController(cx, uiapp.LaunchOptions{
				ConfigPath:        filepath.Join(t.TempDir(), "ka-expire.json"),
				PluginDirs:        []string{pluginsDir},
				SkipTray:          true,
				InitialAppearance: core.AppearanceDark,
			})
			return uiapp.SettingsRootView(cx, ctrl)
		}, nsgotest.Size(1040, 660))

		app.PostTest(func() {
			ctrl.StartKeepAwakeDuration(15)
		})
		app.Settle()
		if !ctrl.KeepAwakeStatus.Get().Active {
			t.Fatalf("expected KeepAwake active after StartKeepAwakeDuration")
		}

		// Simulate KeepAwake stopping autonomously on expiry (not via StopKeepAwake UI button).
		app.PostTest(func() {
			_ = ctrl.Manager().SetEnabled(brand.KeepAwakePluginID, false, nil)
		})
		app.Settle()
		if ctrl.KeepAwakeStatus.Get().Active {
			t.Fatalf("expected KeepAwake inactive after expiry")
		}

		// Now mutate MenuBar settings (persisting config) -> KeepAwake MUST remain inactive!
		app.PostTest(func() {
			ctrl.SetMenuBarSeparatorStyle("dots")
			ctrl.SetMenuBarExpandTrigger("hover")
		})
		app.Settle()
		if ctrl.KeepAwakeStatus.Get().Active {
			t.Fatalf("BUG REGRESSION: KeepAwake was falsely restarted after saving MenuBar settings!")
		}
	})
}

func TestMenuBarSeparatorUIUsesWhaleDefaultAndTwoChoices(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	var ctrl *uiapp.Controller

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		ctrl = uiapp.NewController(cx, uiapp.LaunchOptions{
			ConfigPath:        cfgPath,
			SkipTray:          true,
			InitialAppearance: core.AppearanceDark,
			InitialPage:       uiapp.PageMenuBar,
		})
		return uiapp.SettingsRootView(cx, ctrl)
	}, nsgotest.Size(1040, 660))
	app.Settle()

	if got := ctrl.MenuBarConfig.Get().SeparatorStyle; got != "whale" {
		t.Fatalf("default MenuBar SeparatorStyle = %q, want whale", got)
	}
	if app.Find("id:menubar-sep-whale") == nil {
		t.Fatalf("expected menubar-sep-whale button to exist on PageMenuBar")
	}
	if app.Find("id:menubar-sep-chevron") == nil {
		t.Fatalf("expected menubar-sep-chevron button to exist on PageMenuBar")
	}
	app.WaitForGone("id:menubar-sep-dots", 50*time.Millisecond)

	// Switching to chevron and back to whale works cleanly.
	app.Press("id:menubar-sep-chevron")
	app.Settle()
	if got := ctrl.MenuBarConfig.Get().SeparatorStyle; got != "chevron" {
		t.Fatalf("after clicking chevron, SeparatorStyle = %q, want chevron", got)
	}
	app.Press("id:menubar-sep-whale")
	app.Settle()
	if got := ctrl.MenuBarConfig.Get().SeparatorStyle; got != "whale" {
		t.Fatalf("after clicking whale, SeparatorStyle = %q, want whale", got)
	}
}
