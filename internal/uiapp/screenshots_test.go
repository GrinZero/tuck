package uiapp_test

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"github.com/pocketlake/tuck/internal/plugins/menubar"
	"github.com/pocketlake/tuck/internal/uiapp"
)

// makeCrispMenuBarGlyphPNG renders a clean 2x Retina transparent-background menu bar icon PNG
// for deterministic visual acceptance screenshots (zero dependency on live desktop capture).
func makeCrispMenuBarGlyphPNG(kind string, col color.RGBA) []byte {
	const w, h = 56, 56
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	setPx := func(x, y int, c color.RGBA) {
		if x >= 0 && x < w && y >= 0 && y < h {
			img.SetNRGBA(x, y, color.NRGBA{R: c.R, G: c.G, B: c.B, A: c.A})
		}
	}
	fillCircle := func(cx, cy, r float64, c color.RGBA) {
		for y := int(cy - r - 1); y <= int(cy+r+1); y++ {
			for x := int(cx - r - 1); x <= int(cx+r+1); x++ {
				d := math.Hypot(float64(x)-cx, float64(y)-cy)
				if d <= r {
					setPx(x, y, c)
				}
			}
		}
	}
	fillRect := func(x0, y0, x1, y1 int, c color.RGBA) {
		for y := y0; y <= y1; y++ {
			for x := x0; x <= x1; x++ {
				setPx(x, y, c)
			}
		}
	}

	switch kind {
	case "wifi":
		// Concentric upper arcs + dot
		for y := 12; y <= 40; y++ {
			for x := 10; x <= 46; x++ {
				dx := float64(x) - 28.0
				dy := 40.0 - float64(y)
				if dy <= 0 || math.Abs(dx) > dy*1.15 {
					continue
				}
				dist := math.Hypot(dx, dy)
				if (dist >= 10 && dist <= 13.5) || (dist >= 18 && dist <= 21.5) || (dist >= 26 && dist <= 29.5) {
					setPx(x, y, col)
				}
			}
		}
		fillCircle(28, 41, 3.5, col)
	case "battery":
		fillRect(10, 20, 42, 23, col)
		fillRect(10, 33, 42, 36, col)
		fillRect(10, 20, 13, 36, col)
		fillRect(39, 20, 42, 36, col)
		fillRect(15, 25, 34, 31, col)
		fillRect(44, 24, 47, 32, col)
	case "cc":
		// Two macOS Control Center pill toggles
		fillRect(13, 17, 43, 25, col)
		fillRect(13, 31, 43, 39, col)
		clearC := color.RGBA{0, 0, 0, 0}
		fillCircle(21, 21, 3.2, clearC)
		fillCircle(35, 35, 3.2, clearC)
	case "clock":
		for y := 11; y <= 45; y++ {
			for x := 11; x <= 45; x++ {
				d := math.Hypot(float64(x)-28, float64(y)-28)
				if d >= 13.5 && d <= 16.5 {
					setPx(x, y, col)
				}
			}
		}
		fillRect(27, 18, 29, 29, col)
		fillRect(27, 27, 36, 29, col)
	case "docker":
		// Container blocks + whale hull
		fillRect(17, 17, 22, 22, col)
		fillRect(24, 17, 29, 22, col)
		fillRect(31, 17, 36, 22, col)
		fillRect(14, 24, 42, 34, col)
		fillRect(18, 34, 38, 38, col)
	case "raycast":
		// Crisp geometric diamond/spark
		for y := 12; y <= 44; y++ {
			for x := 12; x <= 44; x++ {
				man := math.Abs(float64(x)-28) + math.Abs(float64(y)-28)
				if man <= 15 && man >= 8 {
					setPx(x, y, col)
				}
			}
		}
		fillCircle(28, 28, 4.2, col)
	case "wechat":
		fillCircle(23, 25, 11, col)
		fillCircle(35, 33, 9, col)
	case "feishu":
		for y := 14; y <= 42; y++ {
			for x := 14; x <= 42; x++ {
				if x+y >= 46 && x+y <= 64 && x-y >= -8 && x-y <= 14 {
					setPx(x, y, col)
				}
			}
		}
	case "clash":
		// Shield / bolt silhouette
		fillRect(18, 14, 38, 20, col)
		fillRect(16, 20, 40, 31, col)
		fillRect(20, 31, 36, 37, col)
		fillRect(24, 37, 32, 42, col)
	case "sync":
		for y := 13; y <= 43; y++ {
			for x := 13; x <= 43; x++ {
				d := math.Hypot(float64(x)-28, float64(y)-28)
				if d >= 10 && d <= 13.5 && !(x > 34 && y < 22) && !(x < 22 && y > 34) {
					setPx(x, y, col)
				}
			}
		}
	default:
		fillCircle(28, 28, 12, col)
	}

	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	return buf.Bytes()
}

func makeAcceptanceThreeZoneSnapshot(dark bool) menubar.LiveSnapshot {
	white := color.RGBA{255, 255, 255, 245}
	ahCol := white
	if !dark {
		ahCol = color.RGBA{28, 48, 82, 235}
	}
	return menubar.LiveSnapshot{
		DisplayID:               1,
		ScreenCaptureAccess:     true,
		AccessibilityTrusted:    true,
		SeparatorFound:          true,
		SeparatorX:              1040,
		SeparatorY:              0,
		SeparatorWidth:          26,
		SeparatorHeight:         33,
		SeparatorOnScreen:       true,
		SpacerFound:             true,
		SpacerX:                 1024,
		SpacerWidth:             16,
		SpacerOrderValid:        true,
		AlwaysHiddenSepFound:    true,
		AlwaysHiddenSepX:        760,
		AlwaysHiddenSepWidth:    16,
		AlwaysHiddenSpacerFound: true,
		AlwaysHiddenSpacerX:     744,
		AlwaysHiddenSpacerWidth: 16,
		ScreenWidth:             1512,
		Items: []menubar.LiveMenuItem{
			// Always-Hidden (3rd zone)
			{ID: "ah1", IdentityKey: "com.sync.agent::Item-0::#0", WindowID: 301, Owner: "SyncAgent", X: 560, Width: 32, Height: 33, OnScreen: false, HasRealPixels: true, PNGData: makeCrispMenuBarGlyphPNG("sync", ahCol)},
			{ID: "ah2", IdentityKey: "com.vpn.helper::Item-0::#0", WindowID: 302, Owner: "Clash Verge", X: 610, Width: 32, Height: 33, OnScreen: false, HasRealPixels: true, PNGData: makeCrispMenuBarGlyphPNG("clash", ahCol)},
			// Hidden zone
			{ID: "h1", IdentityKey: "com.docker.docker::Item-0::#0", WindowID: 201, Owner: "Docker Desktop", X: 810, Width: 34, Height: 33, OnScreen: false, HasRealPixels: true, PNGData: makeCrispMenuBarGlyphPNG("docker", white)},
			{ID: "h2", IdentityKey: "com.raycast.macos::Item-0::#0", WindowID: 202, Owner: "Raycast", X: 855, Width: 32, Height: 33, OnScreen: false, HasRealPixels: true, PNGData: makeCrispMenuBarGlyphPNG("raycast", white)},
			{ID: "h3", IdentityKey: "com.bytedance.feishu::Item-0::#0", WindowID: 203, Owner: "飞书", X: 895, Width: 32, Height: 33, OnScreen: false, HasRealPixels: true, PNGData: makeCrispMenuBarGlyphPNG("feishu", white)},
			{ID: "h4", IdentityKey: "com.tencent.xinWeChat::Item-0::#0", WindowID: 204, Owner: "微信", Badge: "2", X: 940, Width: 34, Height: 33, OnScreen: false, HasRealPixels: true, PNGData: makeCrispMenuBarGlyphPNG("wechat", white)},
			// Visible zone
			{ID: "v1", IdentityKey: "com.apple.wifi::WiFi::#0", WindowID: 101, Owner: "Wi-Fi", Title: "WiFi", X: 1100, Width: 32, Height: 33, OnScreen: true, HasRealPixels: true, PNGData: makeCrispMenuBarGlyphPNG("wifi", white)},
			{ID: "v2", IdentityKey: "com.apple.battery::Battery::#0", WindowID: 102, Owner: "电池", Title: "Battery", X: 1142, Width: 36, Height: 33, OnScreen: true, HasRealPixels: true, PNGData: makeCrispMenuBarGlyphPNG("battery", white)},
			{ID: "v3", IdentityKey: "com.apple.cc::BentoBox-0::#0", WindowID: 103, Owner: "控制中心", Title: "BentoBox-0", X: 1188, Width: 32, Height: 33, OnScreen: true, Immovable: true, HasRealPixels: true, PNGData: makeCrispMenuBarGlyphPNG("cc", white)},
			{ID: "v4", IdentityKey: "com.apple.clock::Clock::#0", WindowID: 104, Owner: "时钟", Title: "Clock", X: 1230, Width: 34, Height: 33, OnScreen: true, Immovable: true, HasRealPixels: true, PNGData: makeCrispMenuBarGlyphPNG("clock", white)},
		},
	}
}

func TestRenderAcceptanceScreenshots(t *testing.T) {
	if os.Getenv("TUCK_CAPTURE_ACCEPTANCE") != "1" {
		t.Skip("set TUCK_CAPTURE_ACCEPTANCE=1 with nsgo test -target macos -offscreen to render visual acceptance screenshots")
	}

	pluginsDir, err := filepath.Abs(filepath.Join("..", "..", "plugins"))
	if err != nil {
		t.Fatal(err)
	}

	// 1 & 2: Three-Zone MenuBar Organizer (Dark & Light)
	for _, tc := range []struct {
		name string
		app  core.Appearance
		dark bool
	}{
		{"menubar-threezone-dark", core.AppearanceDark, true},
		{"menubar-threezone-light", core.AppearanceLight, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fb := &uiFakeMenuBarBackend{snap: makeAcceptanceThreeZoneSnapshot(tc.dark)}
			app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
				ctrl := uiapp.NewController(cx, uiapp.LaunchOptions{
					ConfigPath:        filepath.Join(t.TempDir(), "cfg.json"),
					PluginDirs:        []string{pluginsDir},
					SkipTray:          true,
					InitialAppearance: tc.app,
					InitialPage:       uiapp.PageMenuBar,
					MenuBarBackend:    fb,
				})
				return uiapp.SettingsRootView(cx, ctrl)
			}, nsgotest.Size(1040, 660))
			app.Settle()
			app.Screenshot(tc.name)
		})
	}

	// 3 & 4: Independent Floating Tuck Bar (Dark & Light)
	for _, tc := range []struct {
		name string
		app  core.Appearance
		dark bool
	}{
		{"tuckbar-dark", core.AppearanceDark, true},
		{"tuckbar-light", core.AppearanceLight, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fb := &uiFakeMenuBarBackend{snap: makeAcceptanceThreeZoneSnapshot(tc.dark)}
			app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
				ctrl := uiapp.NewController(cx, uiapp.LaunchOptions{
					ConfigPath:        filepath.Join(t.TempDir(), "cfg.json"),
					PluginDirs:        []string{pluginsDir},
					SkipTray:          true,
					InitialAppearance: tc.app,
					InitialPage:       uiapp.PageMenuBar,
					MenuBarBackend:    fb,
				})
				ctrl.OpenTuckBar()
				bg := core.RGB(0x0B101C)
				if !tc.dark {
					bg = core.RGB(0xE8EFF8)
				}
				return core.View{
					Style: core.Style{
						Width:          core.Pct(100),
						Height:         core.Pct(100),
						Background:     bg,
						Padding:        core.All(18),
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifyCenter,
					},
					Children: []core.Node{uiapp.TuckBarView(cx, ctrl)},
				}
			}, nsgotest.Size(560, 108))
			app.Settle()
			app.Screenshot(tc.name)
		})
	}

	// 5 & 6: Dual-Manager Conflict Read-Only Protection Banner (Unobstructed Dark & Light)
	for _, tc := range []struct {
		name string
		app  core.Appearance
		dark bool
	}{
		{"conflict-readonly-dark", core.AppearanceDark, true},
		{"conflict-readonly-light", core.AppearanceLight, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			conflictSnap := makeAcceptanceThreeZoneSnapshot(tc.dark)
			conflictSnap.ConflictLevel = "confirmed"
			conflictSnap.ConflictDetected = true
			conflictSnap.ConflictManagers = []string{"Ice"}
			conflictSnap.ExternalSpacerCount = 1
			conflictSnap.SeparatorFound = false
			conflictSnap.SeparatorOnScreen = false

			fb := &uiFakeMenuBarBackend{snap: conflictSnap}
			app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
				ctrl := uiapp.NewController(cx, uiapp.LaunchOptions{
					ConfigPath:        filepath.Join(t.TempDir(), "cfg.json"),
					PluginDirs:        []string{pluginsDir},
					SkipTray:          true,
					InitialAppearance: tc.app,
					InitialPage:       uiapp.PageMenuBar,
					MenuBarBackend:    fb,
				})
				return uiapp.SettingsRootView(cx, ctrl)
			}, nsgotest.Size(1040, 660))
			app.Settle()
			app.Screenshot(tc.name)
		})
	}

	// 7 & 8: Global Settings Sheet with SMAppService Login-at-Startup & Permission Drag Capsule (Dark & Light)
	for _, tc := range []struct {
		name string
		app  core.Appearance
		dark bool
	}{
		{"settings-login-dark", core.AppearanceDark, true},
		{"settings-login-light", core.AppearanceLight, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fb := &uiFakeMenuBarBackend{snap: makeAcceptanceThreeZoneSnapshot(tc.dark)}
			app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
				ctrl := uiapp.NewController(cx, uiapp.LaunchOptions{
					ConfigPath:        filepath.Join(t.TempDir(), "cfg.json"),
					PluginDirs:        []string{pluginsDir},
					SkipTray:          true,
					InitialAppearance: tc.app,
					InitialPage:       uiapp.PageMenuBar,
					MenuBarBackend:    fb,
					AppBundlePath:     "/Applications/Tuck.app",
					PermissionProbe: func(p core.Permission) (core.PermissionStatus, bool) {
						if p == core.PermissionAccessibility {
							return core.PermissionGranted, true
						}
						if p == core.PermissionInputMonitoring {
							return core.PermissionDenied, true
						}
						return core.PermissionUnknown, false
					},
					ScreenCaptureProbe: func() bool { return true },
				})
				ctrl.ShowSettings.Set(true)
				return uiapp.SettingsRootView(cx, ctrl)
			}, nsgotest.Size(1040, 660))
			app.Settle()
			app.Screenshot(tc.name)
		})
	}

	// 9 & 10: Unified TCC Permission Guidance Banner + Draggable Tuck.app Capsule (Dark & Light)
	for _, tc := range []struct {
		name string
		app  core.Appearance
		dark bool
	}{
		{"permission-banner-dark", core.AppearanceDark, true},
		{"permission-banner-light", core.AppearanceLight, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			snap := makeAcceptanceThreeZoneSnapshot(tc.dark)
			snap.AccessibilityTrusted = false
			snap.ScreenCaptureAccess = false
			fb := &uiFakeMenuBarBackend{snap: snap}
			app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
				ctrl := uiapp.NewController(cx, uiapp.LaunchOptions{
					ConfigPath:        filepath.Join(t.TempDir(), "cfg.json"),
					PluginDirs:        []string{pluginsDir},
					SkipTray:          true,
					InitialAppearance: tc.app,
					InitialPage:       uiapp.PageOverview,
					MenuBarBackend:    fb,
					AppBundlePath:     "/Applications/Tuck.app",
					PermissionProbe: func(p core.Permission) (core.PermissionStatus, bool) {
						if p == core.PermissionAccessibility || p == core.PermissionInputMonitoring {
							return core.PermissionDenied, true
						}
						return core.PermissionUnknown, false
					},
					ScreenCaptureProbe: func() bool { return false },
				})
				return uiapp.SettingsRootView(cx, ctrl)
			}, nsgotest.Size(1040, 660))
			app.Settle()
			app.Screenshot(tc.name)
		})
	}

	// 11 & 12: Mouse DPI Input Monitoring Permission Card + Draggable Tuck.app Capsule (Dark & Light)
	for _, tc := range []struct {
		name string
		app  core.Appearance
		dark bool
	}{
		{"dpi-permission-dark", core.AppearanceDark, true},
		{"dpi-permission-light", core.AppearanceLight, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
				ctrl := uiapp.NewController(cx, uiapp.LaunchOptions{
					ConfigPath:        filepath.Join(t.TempDir(), "cfg.json"),
					PluginDirs:        []string{pluginsDir},
					SkipTray:          true,
					InitialAppearance: tc.app,
					InitialPage:       uiapp.PageMouseDPI,
					InitialTab:        uiapp.TabMouseDPI,
					DemoDPIState:      "tcc-denied",
					AppBundlePath:     "/Applications/Tuck.app",
					PermissionProbe: func(p core.Permission) (core.PermissionStatus, bool) {
						if p == core.PermissionAccessibility {
							return core.PermissionGranted, true
						}
						if p == core.PermissionInputMonitoring {
							return core.PermissionDenied, true
						}
						return core.PermissionUnknown, false
					},
					ScreenCaptureProbe: func() bool { return true },
				})
				return uiapp.SettingsRootView(cx, ctrl)
			}, nsgotest.Size(1040, 660))
			app.Settle()
			app.Screenshot(tc.name)
		})
	}
}
