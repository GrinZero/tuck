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

func TestSettingsUIEndToEndAndHotReload(t *testing.T) {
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
			ConfigPath: cfgPath,
			PluginDirs: []string{pluginsDir},
			SkipTray:   true,
			ConflictStatus: safety.ConflictDaemonStatus{
				Detected: true,
			},
		})
		return uiapp.SettingsRootView(cx, ctrl)
	}, nsgotest.Size(980, 720))

	if got := app.Find("id:brand-title").Text; got != brand.AppName {
		t.Fatalf("brand title = %q, want %q", got, brand.AppName)
	}
	if got := app.Find("id:live-capture-label").Text; got != "实时侧键拦截（CGEventTap）" {
		t.Fatalf("live capture label = %q, want 实时侧键拦截（CGEventTap）", got)
	}
	if !strings.Contains(app.Find("id:sim-output").Text, "点击上方手势按钮") {
		t.Fatalf("expected Dry-Run hint to reference buttons above, got %q", app.Find("id:sim-output").Text)
	}
	if !strings.Contains(app.Find("id:conflict-daemon-notice").Text, "检测到已有同类输入守护运行") {
		t.Fatalf("expected generic conflict notice in banner, got %q", app.Find("id:conflict-daemon-notice").Text)
	}
	if got := app.Find("id:slot-preview-up_tap").Text; got != "return" {
		t.Fatalf("default up_tap preview = %q, want return", got)
	}

	// Trigger dry-run simulator buttons through real .dylib plugin.
	app.Press("id:sim-up-tap")
	if got := app.Find("id:sim-output").Text; !strings.Contains(got, "return[tap") {
		t.Fatalf("sim-up-tap output = %q, want return[tap", got)
	}

	app.Press("id:sim-middle")
	if got := app.Find("id:sim-output").Text; !strings.Contains(got, "100% 物理直通") {
		t.Fatalf("sim-middle output = %q, want middle passthrough confirmation", got)
	}

	// Modify slot binding in draft, save via UI button, and verify config.json persisted.
	app.PostTest(func() {
		ctrl.SlotKeySignals["up_tap"].Set("cmd+enter")
	})
	app.Settle()
	app.Press("id:btn-save-config")

	persisted, err := config.EnsureAndLoad(cfgPath)
	if err != nil {
		t.Fatalf("reload saved config: %v", err)
	}
	if persisted.SideChord().Slots.UpTap != "cmd+enter" {
		t.Fatalf("persisted up_tap = %q, want cmd+enter", persisted.SideChord().Slots.UpTap)
	}

	// Simulate external edit to config.json and verify watcher hot-reloads UI.
	sc := persisted.SideChord()
	sc.Slots.ChordTap = "f2"
	persisted.SetSideChord(sc)
	if err := config.SaveAtomic(cfgPath, persisted); err != nil {
		t.Fatalf("SaveAtomic external edit: %v", err)
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		app.Settle()
		if app.Find("id:slot-preview-chord_tap").Text == "f2" {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if got := app.Find("id:slot-preview-chord_tap").Text; got != "f2" {
		t.Fatalf("UI did not hot-reload external config change: chord_tap preview = %q, want f2", got)
	}
}
