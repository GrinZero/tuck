package uiapp_test

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nativeext"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"github.com/pocketlake/tuck/internal/plugins/menubar"
	"github.com/pocketlake/tuck/internal/uiapp"
)

type failingMoveBackend struct {
	snap menubar.LiveSnapshot
}

func (b *failingMoveBackend) SetController(menubar.ControllerState) error { return nil }
func (b *failingMoveBackend) ProbeGeometry() (menubar.LiveSnapshot, error) {
	return b.snap, nil
}
func (b *failingMoveBackend) ResolveAXIdentities(int) (map[uint32]menubar.AXIdentity, error) {
	return map[uint32]menubar.AXIdentity{}, nil
}
func (b *failingMoveBackend) CaptureIcons([]uint32) (menubar.IconCaptureResult, error) {
	return menubar.IconCaptureResult{Icons: map[uint32]menubar.CapturedIcon{}}, nil
}
func (b *failingMoveBackend) ClearIconCache() {}
func (b *failingMoveBackend) CmdDrag(int, int, int, int, int) error {
	return errors.New("cmd-drag failed")
}
func (b *failingMoveBackend) MoveWindowAnchored(uint32, int32, uint32, bool) error {
	return errors.New("event_tap_timeout")
}
func (b *failingMoveBackend) SetMoveOverride(bool, bool, bool, bool) {}
func (b *failingMoveBackend) ClickAt(int, int) error                 { return nil }
func (b *failingMoveBackend) IsMouseInBar() bool                     { return false }
func (b *failingMoveBackend) UserIdleMs() int                        { return 5000 }
func (b *failingMoveBackend) WaitEvent(timeoutMs int) (menubar.NativeEvent, bool) {
	time.Sleep(time.Duration(min(timeoutMs, 20)) * time.Millisecond)
	return menubar.NativeEvent{}, false
}
func (b *failingMoveBackend) WakeEvents() {}

func TestMenuBarHiddenHeaderNeverDuplicatesErrorOrOverflowsAndBannerDismissClearsState(t *testing.T) {
	if !nativeext.Supported {
		t.Skip("desktop nativeext required")
	}
	pluginsDir, err := filepath.Abs(filepath.Join("..", "..", "plugins"))
	if err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(t.TempDir(), "config.json")

	backend := &failingMoveBackend{
		snap: menubar.LiveSnapshot{
			AccessibilityTrusted: true,
			DisplayID:            1,
			SeparatorFound:       true,
			SeparatorWindowID:    14076,
			SeparatorX:           869,
			SeparatorWidth:       42,
			SeparatorOnScreen:    false,
			SpacerFound:          true,
			SpacerWindowID:       14077,
			SpacerX:              853,
			SpacerWidth:          16,
			SpacerOrderValid:     true,
			ScreenOriginX:        0,
			ScreenWidth:          1728,
			NotchLeftX:           771,
			NotchRightX:          956,
			Items: []menubar.LiveMenuItem{
				{
					ID:          "wechat",
					IdentityKey: "com.tencent.xinWeChat::Item-0::#0",
					WindowID:    13605,
					SourcePID:   4001,
					OwnerPID:    84362,
					Owner:       "WeChat",
					BundleID:    "com.tencent.xinWeChat",
					Title:       "Item-0",
					X:           1100,
					Width:       64,
					Height:      33,
					OnScreen:    true,
					Zone:        "visible",
				},
			},
		},
	}

	const winW = 1040
	var ctrl *uiapp.Controller
	var rootScope *core.Scope
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		rootScope = cx
		ctrl = uiapp.NewController(cx, uiapp.LaunchOptions{
			ConfigPath:        cfgPath,
			PluginDirs:        []string{pluginsDir},
			SkipTray:          true,
			InitialAppearance: core.AppearanceDark,
			InitialPage:       uiapp.PageMenuBar,
			MenuBarBackend:    backend,
		})
		return uiapp.SettingsRootView(cx, ctrl)
	}, nsgotest.Size(winW, 660), nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}))

	app.Settle()

	// Simulate real user clicking WeChat in Visible zone -> triggers move into Hidden while separator sits inside the notch.
	if app.Find("id:menubar-live-item-13605") == nil {
		t.Fatal("menubar-live-item-13605 missing")
	}
	app.Press("id:menubar-live-item-13605")
	app.Settle()

	// 1. Top banner MUST display the error with truthful inside-notch wording (never false "刘海区域左侧").
	bannerText := app.Find("id:banner-notice-text")
	if bannerText == nil || !strings.Contains(bannerText.Text, "WeChat") {
		t.Fatalf("expected top banner to display move error, got %v", bannerText)
	}
	if strings.Contains(bannerText.Text, "刘海区域左侧") {
		t.Fatalf("banner must not falsely blame 刘海区域左侧 when separator is inside notch: %q", bannerText.Text)
	}
	if b := bannerText.Frame; b.Origin.X+b.Size.Width > winW {
		t.Fatalf("banner-notice-text overflowed right window edge: frame=%+v winW=%d", b, winW)
	}

	// 2. Hidden section header MUST keep showing real count, NEVER the error text, and MUST stay inside window bounds.
	hiddenCount := app.Find("id:menubar-hidden-count")
	if hiddenCount == nil {
		t.Fatal("menubar-hidden-count element missing")
	}
	if hiddenCount.Text != "0 个真实图标 · 收纳隐藏" {
		t.Fatalf("menubar-hidden-count = %q, want real count '0 个真实图标 · 收纳隐藏'", hiddenCount.Text)
	}
	if b := hiddenCount.Frame; b.Origin.X+b.Size.Width > winW {
		t.Fatalf("menubar-hidden-count overflowed right window edge: frame=%+v winW=%d", b, winW)
	}

	// 3. Health banner MUST accurately describe inside-notch occlusion.
	healthBanner := app.Find("id:menubar-health-banner")
	if healthBanner == nil {
		t.Fatal("menubar-health-banner missing when separator is off-screen")
	}
	if !strings.Contains(healthBanner.Text, "被刘海遮挡") || strings.Contains(healthBanner.Text, "刘海左侧") {
		t.Fatalf("health banner = %q, want accurate inside-notch copy", healthBanner.Text)
	}

	// 4. Capture Dark & Light acceptance screenshots with error banner active, then dismiss.
	if app.Find("id:btn-dismiss-banner") == nil {
		t.Fatal("btn-dismiss-banner missing")
	}
	app.Screenshot("menubar-error-banner-fixed-dark")
	rootScope.Post(func() { ctrl.IsDark.Set(false) })
	app.Settle()
	app.Screenshot("menubar-error-banner-fixed-light")
	rootScope.Post(func() { ctrl.IsDark.Set(true) })
	app.Settle()

	app.Press("id:btn-dismiss-banner")
	app.Settle()

	type afterState struct {
		banner string
		status menubar.Status
	}
	done := make(chan afterState, 1)
	rootScope.Post(func() {
		done <- afterState{
			banner: ctrl.BannerNotice.Get(),
			status: ctrl.MenuBarStatus.Get(),
		}
	})
	app.Settle()
	got := <-done
	if got.banner != "" {
		t.Fatalf("BannerNotice not cleared after dismiss: %q", got.banner)
	}
	if got.status.LastError != "" || got.status.LastActionNote != "" {
		t.Fatalf("plugin LastError/LastActionNote not cleared on banner dismiss: err=%q note=%q", got.status.LastError, got.status.LastActionNote)
	}
}
