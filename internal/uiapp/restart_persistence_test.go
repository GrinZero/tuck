package uiapp

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"github.com/pocketlake/tuck/internal/config"
	"github.com/pocketlake/tuck/internal/plugins/menubar"
)

type unmatchedTestBackend struct {
	snap menubar.LiveSnapshot
}

func (b *unmatchedTestBackend) SetController(menubar.ControllerState) error { return nil }
func (b *unmatchedTestBackend) ProbeGeometry() (menubar.LiveSnapshot, error) {
	return b.snap, nil
}
func (b *unmatchedTestBackend) ResolveAXIdentities(int) (map[uint32]menubar.AXIdentity, error) {
	return map[uint32]menubar.AXIdentity{}, nil
}
func (b *unmatchedTestBackend) CaptureIcons([]uint32) (menubar.IconCaptureResult, error) {
	return menubar.IconCaptureResult{ScreenCaptureAccess: true, Icons: map[uint32]menubar.CapturedIcon{}}, nil
}
func (b *unmatchedTestBackend) ClearIconCache()                           {}
func (b *unmatchedTestBackend) CmdDrag(int, int, int, int, int) error     { return nil }
func (b *unmatchedTestBackend) ClickAt(int, int) error                    { return nil }
func (b *unmatchedTestBackend) IsMouseInBar() bool                        { return false }
func (b *unmatchedTestBackend) UserIdleMs() int                           { return 5000 }
func (b *unmatchedTestBackend) WaitEvent(int) (menubar.NativeEvent, bool) { return menubar.NativeEvent{}, false }
func (b *unmatchedTestBackend) WakeEvents()                               {}

func TestMenuBarUnmatchedBannerAndExpandedActivityLogCapacity(t *testing.T) {
	dir := t.TempDir()
	cfg := config.DefaultAppConfig()
	mc := cfg.MenuBar()
	mc.HiddenItems = []string{"Docker", "OfflineUnmatchedApp", "Control Center::Item-0::#2"}
	cfg.SetMenuBar(mc)
	cfgPath := filepath.Join(dir, "config.json")
	if err := config.SaveAtomic(cfgPath, cfg); err != nil {
		t.Fatalf("save config: %v", err)
	}

	fb := &unmatchedTestBackend{
		snap: menubar.LiveSnapshot{
			DisplayID:            1,
			ScreenCaptureAccess:  true,
			AccessibilityTrusted: true,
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
				{
					ID:          "docker",
					IdentityKey: "com.docker.docker::Item-0::#0",
					WindowID:    501,
					BundleID:    "com.docker.docker",
					Owner:       "Docker",
					X:           900,
					Y:           0,
					Width:       30,
					Height:      33,
					OnScreen:    true,
				},
			},
		},
	}

	var ctrl *Controller
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		ctrl = NewController(cx, LaunchOptions{
			ConfigPath:        cfgPath,
			SkipTray:          true,
			InitialAppearance: core.AppearanceDark,
			InitialPage:       PageMenuBar,
			MenuBarBackend:    fb,
			PermissionProbe: func(p core.Permission) (core.PermissionStatus, bool) {
				return core.PermissionGranted, true
			},
			ScreenCaptureProbe: func() bool { return true },
		})
		return SettingsRootView(cx, ctrl)
	}, nsgotest.Size(1040, 660), nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}))

	app.WaitUntil(2*time.Second, func() bool {
		return len(ctrl.MenuBarStatus.Get().UnmatchedConfigItems) == 2
	})
	app.Settle()

	// Verify unmatched banner clearly surfaces missing apps & unstable positional keys.
	banner := app.Find("id:menubar-unmatched-banner")
	if banner == nil {
		t.Fatalf("expected menubar-unmatched-banner to render when unmatched config items exist; status=%+v",
			ctrl.MenuBarStatus.Get())
	}
	if !strings.Contains(banner.Text, "OfflineUnmatchedApp") || !strings.Contains(banner.Text, "应用启动后将自动恢复") {
		t.Fatalf("expected unmatched banner to mention OfflineUnmatchedApp auto-restore on launch, got %q", banner.Text)
	}
	if !strings.Contains(banner.Text, "Control Center::Item-0::#2") || !strings.Contains(banner.Text, "不会自动恢复") {
		t.Fatalf("expected unmatched banner to separately state unstable positional keys will NOT auto-restore, got %q", banner.Text)
	}

	// Verify ActivityLog retains > 14 entries (up to 60) so restart diagnostics are not immediately evicted.
	for i := 0; i < 30; i++ {
		ctrl.appendLog(fmt.Sprintf("重启恢复诊断 #%02d", i))
	}
	if got := len(ctrl.ActivityLog.Get()); got < 30 {
		t.Fatalf("expected ActivityLog capacity >= 30 (expanded from 14 to 60), got %d", got)
	}
	for i := 0; i < 50; i++ {
		ctrl.appendLog(fmt.Sprintf("扩容上限检查 #%02d", i))
	}
	if got := len(ctrl.ActivityLog.Get()); got != 60 {
		t.Fatalf("expected ActivityLog to cap cleanly at 60 entries, got %d", got)
	}
}
