package uiapp

import (
	"bytes"
	"image/png"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"github.com/pocketlake/tuck/assets"
	"github.com/pocketlake/tuck/internal/brand"
	"github.com/pocketlake/tuck/internal/plugins/menubar"
)

func TestWhaleTrayFollowsSeparator(t *testing.T) {
	if nsgotest.Target() != "" {
		t.Skip("headless tray model only")
	}
	st := menubar.Status{Enabled: true, Collapsed: true, ExpandMode: "tuck_bar", SeparatorStyle: "whale"}
	var c Controller
	app := nsgotest.StartApp(t, func(cx *core.Scope) {
		c.MenuBarStatus = core.NewSignalFunc(cx, st, menuBarStatusEqual)
		c.ShowTrayTitle = core.NewSignal(cx, true)
		c.mountTray(cx, nil)
	}, nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}))

	check := func(want []byte, title string) {
		t.Helper()
		c.MenuBarStatus.Set(st)
		app.Settle()
		got := app.Tray("index:0")
		if !got.Template || !bytes.Equal(got.Icon, want) || got.Title != title || got.Tooltip != brand.AppName {
			t.Fatalf("unexpected tray image or text for %s (open=%v, collapsed=%v), title %q", st.ExpandMode, st.TuckBar.Open, st.Collapsed, got.Title)
		}
		if size, err := png.DecodeConfig(bytes.NewReader(got.Icon)); err != nil || size.Width != 36 || size.Height != 36 {
			t.Fatalf("expected 18pt @2x template, got %+v, %v", size, err)
		}
	}
	check(assets.WhalePeekPNG, "")
	st.TuckBar.Open = true
	check(assets.WhaleSwimPNG, "")
	st.TuckBar.Open = false
	st.TemporaryReveal = true
	check(assets.WhaleSwimPNG, "")
	st.TemporaryReveal = false
	check(assets.WhalePeekPNG, "")
	st.Collapsed = false // A saved inline preference must not open the floating bar.
	check(assets.WhalePeekPNG, "")
	st.ExpandMode = "inline"
	check(assets.WhaleSwimPNG, "")
	st.Collapsed = true
	check(assets.WhalePeekPNG, "")
	st.ReadOnlyConflict = true
	check(assets.TrayTemplatePNG, brand.AppName)
	st.ReadOnlyConflict = false
	st.SeparatorStyle = "dots"
	check(assets.TrayTemplatePNG, brand.AppName)
	c.trayCompact.Set(true)
	check(assets.TrayTemplatePNG, "")
	c.trayCompact.Set(false)
	check(assets.TrayTemplatePNG, brand.AppName)
	c.ShowTrayTitle.Set(false)
	check(assets.TrayTemplatePNG, "")
}
