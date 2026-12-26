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

func TestTuckV2SpatialUIAppearanceDrawerAndHotReload(t *testing.T) {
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
			ConflictStatus: safety.ConflictDaemonStatus{
				Detected: true,
			},
		})
		return uiapp.SettingsRootView(cx, ctrl)
	}, nsgotest.Size(980, 650))

	if got := app.Find("id:brand-title").Text; got != brand.AppName {
		t.Fatalf("brand title = %q, want %q", got, brand.AppName)
	}
	if got := app.Find("id:middle-locked-text").Text; got != "保留系统默认操作" {
		t.Fatalf("middle locked text = %q, want 保留系统默认操作", got)
	}
	if !strings.Contains(app.Find("id:workspace-subtitle").Text, "同类输入工具") {
		t.Fatalf("expected generic conflict avoidance subtitle, got %q", app.Find("id:workspace-subtitle").Text)
	}

	// Dark / Light appearance toggle must update reactive state immediately.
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

	// Trigger dry-run simulation through real .dylib plugin.
	app.PostTest(func() { ctrl.RunSimulation("up_tap") })
	app.Settle()
	if got := app.Find("id:sim-output").Text; !strings.Contains(got, "上侧键轻点 → 回车") {
		t.Fatalf("sim-output for up_tap = %q, want 上侧键轻点 → 回车", got)
	}

	app.PostTest(func() { ctrl.RunSimulation("middle_click") })
	app.Settle()
	if got := app.Find("id:sim-output").Text; !strings.Contains(got, "保留系统默认操作") {
		t.Fatalf("sim-output for middle_click = %q, want middle passthrough", got)
	}

	// Click Up side-button row -> expands inline spatial drawer, selects Fast preset (150ms), saves.
	app.Press("id:gesture-row-up")
	if ctrl.ExpandedGroup.Get() != uiapp.GroupUp {
		t.Fatalf("expected GroupUp expanded, got %q", ctrl.ExpandedGroup.Get())
	}
	if got := app.Find("id:stage-guide-text").Text; got != "正在编辑上侧键" {
		t.Fatalf("stage guide text while editing = %q, want 正在编辑上侧键", got)
	}
	app.Press("id:preset-fast")
	app.PostTest(func() {
		ctrl.DraftTapKey.Set("cmd+c")
	})
	app.Settle()
	app.Press("id:btn-save-group")

	if ctrl.ExpandedGroup.Get() != uiapp.GroupNone {
		t.Fatalf("expected drawer to close after save, got %q", ctrl.ExpandedGroup.Get())
	}
	persisted, err := config.EnsureAndLoad(cfgPath)
	if err != nil {
		t.Fatalf("reload saved config: %v", err)
	}
	if persisted.SideChord().Slots.UpTap != "cmd+c" || persisted.SideChord().UpHoldMs != 150 {
		t.Fatalf("persisted config mismatch: %+v", persisted.SideChord())
	}

	// External edit to config.json hot-reloads UI cleanly.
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
		t.Fatalf("UI did not hot-reload external config change: chord tap cap = %q, want F2", got)
	}
}
