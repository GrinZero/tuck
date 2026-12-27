package uiapp_test

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nativeext"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"github.com/GrinZero/tuck/internal/brand"
	"github.com/GrinZero/tuck/internal/config"
	"github.com/GrinZero/tuck/internal/safety"
	"github.com/GrinZero/tuck/internal/uiapp"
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

	var ctrl *uiapp.Controller
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		ctrl = uiapp.NewController(cx, uiapp.LaunchOptions{
			ConfigPath:        cfgPath,
			PluginDirs:        []string{pluginsDir},
			SkipTray:          true,
			InitialAppearance: core.AppearanceDark,
			InitialPage:       uiapp.PageOverview,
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

	// 2. MenuBar page: Ice-style real horizontal capsules + toggle expanded + refresh + live item move
	app.Press("id:rail-menubar")
	if got := app.Find("id:workspace-title").Text; got != "顶栏收纳" {
		t.Fatalf("menubar title = %q", got)
	}
	if app.Find("id:menubar-capsule-visible") == nil || app.Find("id:menubar-capsule-hidden") == nil {
		t.Fatalf("expected Ice-style visible and hidden horizontal capsules")
	}
	app.Press("id:btn-menubar-refresh")
	app.Press("id:menubar-mode-expanded")
	if ctrl.MenuBarConfig.Get().Collapsed {
		t.Fatalf("expected menubar collapsed=false after clicking 全部展开")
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
