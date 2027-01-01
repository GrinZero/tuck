package uiapp_test

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nativeext"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"github.com/pocketlake/tuck/internal/plugin"
	"github.com/pocketlake/tuck/internal/plugins/menubar"
	"github.com/pocketlake/tuck/internal/uiapp"
)

func readMenuBarStatus(app *nsgotest.App, rootScope *core.Scope, ctrl *uiapp.Controller) menubar.Status {
	ch := make(chan menubar.Status, 1)
	rootScope.Post(func() {
		ch <- ctrl.MenuBarStatus.Get()
	})
	app.Settle()
	return <-ch
}

func TestMenuBarAlwaysHiddenToggleButtonWorksInBothModes(t *testing.T) {
	if !nativeext.Supported {
		t.Skip("desktop nativeext required")
	}
	pluginsDir, err := filepath.Abs(filepath.Join("..", "..", "plugins"))
	if err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(t.TempDir(), "config.json")

	snap := makeAcceptanceThreeZoneSnapshot(true)
	fb := &uiFakeMenuBarBackend{snap: snap}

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
			MenuBarBackend:    fb,
		})
		return uiapp.SettingsRootView(cx, ctrl)
	}, nsgotest.Size(1040, 660), nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}))
	app.Settle()

	if app.Find("id:menubar-always-hidden-sep") == nil {
		t.Fatal("expected clickable id:menubar-always-hidden-sep in Always-Hidden capsule")
	}

	// 1. Default Tuck Bar mode -> clicking Always-Hidden eye opens Tuck Bar directly on Always-Hidden tab.
	app.Press("id:menubar-always-hidden-sep")
	app.Settle()
	if st := readMenuBarStatus(app, rootScope, ctrl); !st.TuckBar.Open || !st.TuckBar.ShowAlwaysHidden {
		t.Fatalf("expected Tuck Bar open on Always-Hidden tab, got open=%v showAH=%v", st.TuckBar.Open, st.TuckBar.ShowAlwaysHidden)
	}
	app.Press("id:menubar-always-hidden-sep")
	app.Settle()
	if st := readMenuBarStatus(app, rootScope, ctrl); st.TuckBar.Open {
		t.Fatalf("expected second press to close Tuck Bar")
	}

	// 2. Switch to inline mode -> clicking Always-Hidden eye toggles AlwaysHiddenCollapsed.
	rootScope.Post(func() { ctrl.SetMenuBarExpandMode("inline") })
	app.Settle()
	app.Press("id:menubar-always-hidden-sep")
	app.Settle()
	if st := readMenuBarStatus(app, rootScope, ctrl); st.AlwaysHiddenCollapsed || st.Collapsed {
		t.Fatalf("expected inline Always-Hidden toggle to reveal both hidden zones, got ahCollapsed=%v collapsed=%v",
			st.AlwaysHiddenCollapsed, st.Collapsed)
	}
	app.Press("id:menubar-always-hidden-sep")
	app.Settle()
	if st := readMenuBarStatus(app, rootScope, ctrl); !st.AlwaysHiddenCollapsed {
		t.Fatalf("expected second inline toggle to re-collapse Always-Hidden")
	}
}

// TestLiveMacOS26MenuBarUISnapshotCapture renders Tuck's real PageMenuBar using a LIVE
// read-only macOS geometry/AX/icon probe when TUCK_LIVE_UI_CAPTURE_DIR is set.
func TestLiveMacOS26MenuBarUISnapshotCapture(t *testing.T) {
	outDir := os.Getenv("TUCK_LIVE_UI_CAPTURE_DIR")
	if outDir == "" {
		t.Skip("set TUCK_LIVE_UI_CAPTURE_DIR to capture live macOS 3-zone UI verification screenshot")
	}
	if !nativeext.Supported {
		t.Skip("desktop nativeext required")
	}
	pluginsDir, err := filepath.Abs(filepath.Join("..", "..", "plugins"))
	if err != nil {
		t.Fatal(err)
	}

	var liveSnap menubar.LiveSnapshot
	if snapPath := os.Getenv("TUCK_LIVE_UI_SNAPSHOT_JSON"); snapPath != "" {
		raw, rErr := os.ReadFile(snapPath)
		if rErr != nil {
			t.Fatalf("read snapshot json: %v", rErr)
		}
		if uErr := json.Unmarshal(raw, &liveSnap); uErr != nil {
			t.Fatalf("unmarshal snapshot json: %v", uErr)
		}
		for i := range liveSnap.Items {
			if len(liveSnap.Items[i].PNGData) == 0 && liveSnap.Items[i].IconPNGB64 != "" {
				if dec, dErr := base64.StdEncoding.DecodeString(liveSnap.Items[i].IconPNGB64); dErr == nil {
					liveSnap.Items[i].PNGData = dec
				}
			}
		}
	} else {
		// Use real read-only native probe (never mutates NSStatusBar) so the rendered UI reflects
		// the live macOS 26.6.2 menu bar 1:1 with real captured 2x pixels.
		realPlugin := menubar.New(plugin.HostCallbacks{}, false)
		_ = realPlugin.Activate()
		realPlugin.SetPreviewVisible(true)
		realPlugin.RefreshLiveItems()
		time.Sleep(500 * time.Millisecond)
		liveSt := realPlugin.Status()
		_ = realPlugin.Close()

		liveSnap = menubar.LiveSnapshot{
			ScreenCaptureAccess:  liveSt.ScreenCaptureAccess,
			AccessibilityTrusted: liveSt.AccessibilityTrusted,
			SeparatorFound:       liveSt.SeparatorFound,
			SeparatorX:           liveSt.SeparatorX,
			SeparatorWidth:       liveSt.SeparatorWidth,
			SeparatorOnScreen:    liveSt.SeparatorOnScreen,
			SpacerFound:          true,
			SpacerX:              liveSt.SeparatorX - 5016,
			SpacerWidth:          5016,
			SpacerOrderValid:     liveSt.SpacerOrderValid,
			NotchLeftX:           liveSt.NotchLeftX,
			NotchRightX:          liveSt.NotchRightX,
			Items:                liveSt.LiveItems,
		}
		for _, it := range liveSnap.Items {
			if it.Zone == string(menubar.SectionAlwaysHidden) {
				liveSnap.AlwaysHiddenSpacerFound = true
				if liveSnap.AlwaysHiddenSpacerX == 0 || it.X+it.Width > liveSnap.AlwaysHiddenSpacerX {
					liveSnap.AlwaysHiddenSpacerX = it.X + it.Width + 2
				}
			}
		}
	}

	fb := &uiFakeMenuBarBackend{snap: liveSnap}
	var ctrl *uiapp.Controller
	var rootScope *core.Scope
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		rootScope = cx
		ctrl = uiapp.NewController(cx, uiapp.LaunchOptions{
			ConfigPath:        filepath.Join(t.TempDir(), "config.json"),
			PluginDirs:        []string{pluginsDir},
			SkipTray:          true,
			InitialAppearance: core.AppearanceDark,
			InitialPage:       uiapp.PageMenuBar,
			MenuBarBackend:    fb,
		})
		return uiapp.SettingsRootView(cx, ctrl)
	}, nsgotest.Size(1040, 660), nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}))
	app.Settle()

	st := readMenuBarStatus(app, rootScope, ctrl)
	t.Logf("LIVE_UI_COUNTS: visible=%d hidden=%d always_hidden=%d health=%s err=%q",
		len(st.VisibleLiveItems()), len(st.HiddenLiveItems()), len(st.AlwaysHiddenLiveItems()), st.Health, st.LastError)
	if st.LastError != "" {
		t.Fatalf("unexpected error banner on live UI: %q", st.LastError)
	}
	app.Screenshot("live-menubar-three-zone")
}
