package uiapp_test

import (
	"bytes"
	"image/png"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nativeext"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"github.com/pocketlake/tuck/assets"
	"github.com/pocketlake/tuck/internal/config"
	"github.com/pocketlake/tuck/internal/plugins/menubar"
	"github.com/pocketlake/tuck/internal/safety"
	"github.com/pocketlake/tuck/internal/uiapp"
)

func BenchmarkAppIconPNGDecode(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		img, err := png.Decode(bytes.NewReader(assets.AppIconPNG))
		if err != nil || img.Bounds().Dx() == 0 {
			b.Fatalf("decode failed: %v", err)
		}
	}
}

func BenchmarkAppIconUIDecode(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		img, err := png.Decode(bytes.NewReader(assets.AppIconUI))
		if err != nil || img.Bounds().Dx() == 0 {
			b.Fatalf("decode failed: %v", err)
		}
	}
}

func BenchmarkControllerNoopSignalSetFanout(b *testing.B) {
	if !nativeext.Supported {
		b.Skip("desktop nativeext required")
	}
	pluginsDir, err := filepath.Abs(filepath.Join("..", "..", "plugins"))
	if err != nil {
		b.Fatal(err)
	}
	cfgPath := filepath.Join(b.TempDir(), "config.json")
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
				{ID: "h1", IdentityKey: "com.docker::Item-0::#0", WindowID: 11, Owner: "Docker", X: 860, Width: 34, Height: 30, OnScreen: false},
				{ID: "v1", IdentityKey: "com.apple.wifi::WiFi::#0", WindowID: 12, Owner: "Wi-Fi", X: 1120, Width: 30, Height: 30, OnScreen: true},
			},
		},
	}

	var ctrl *uiapp.Controller
	var mbEffectRuns atomic.Int64
	var pluginsEffectRuns atomic.Int64
	app := nsgotest.Start(b, func(cx *core.Scope) core.Node {
		ctrl = uiapp.NewController(cx, uiapp.LaunchOptions{
			ConfigPath:        cfgPath,
			PluginDirs:        []string{pluginsDir},
			SkipTray:          true,
			InitialAppearance: core.AppearanceDark,
			MenuBarBackend:    fb,
			ConflictStatus:    safety.ConflictDaemonStatus{Detected: true},
		})
		cx.Effect(func() {
			_ = ctrl.MenuBarStatus.Get()
			mbEffectRuns.Add(1)
		})
		cx.Effect(func() {
			_ = ctrl.Plugins.Get()
			pluginsEffectRuns.Add(1)
		})
		return core.Text{Content: "bench-ui"}
	}, nsgotest.Size(400, 300))

	mbStatus := ctrl.MenuBarStatus.Get()
	plugins := ctrl.Plugins.Get()
	mbBefore := mbEffectRuns.Load()
	plBefore := pluginsEffectRuns.Load()

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		app.PostTest(func() {
			ctrl.MenuBarStatus.Set(mbStatus)
			ctrl.Plugins.Set(plugins)
		})
		app.Settle()
	}
	b.StopTimer()
	b.ReportMetric(float64(mbEffectRuns.Load()-mbBefore)/float64(b.N), "mb-effects/op")
	b.ReportMetric(float64(pluginsEffectRuns.Load()-plBefore)/float64(b.N), "pl-effects/op")
}

func TestSignalComparatorsSuppressNoopFanoutAndDeliverRealChanges(t *testing.T) {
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
				{ID: "h1", IdentityKey: "com.docker::Item-0::#0", WindowID: 11, Owner: "Docker", X: 860, Width: 34, Height: 30, OnScreen: false},
			},
		},
	}

	var ctrl *uiapp.Controller
	var mbRuns atomic.Int64
	var plRuns atomic.Int64
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		ctrl = uiapp.NewController(cx, uiapp.LaunchOptions{
			ConfigPath:        cfgPath,
			PluginDirs:        []string{pluginsDir},
			SkipTray:          true,
			InitialAppearance: core.AppearanceDark,
			MenuBarBackend:    fb,
			ConflictStatus:    safety.ConflictDaemonStatus{Detected: true},
		})
		cx.Effect(func() {
			_ = ctrl.MenuBarStatus.Get()
			mbRuns.Add(1)
		})
		cx.Effect(func() {
			_ = ctrl.Plugins.Get()
			plRuns.Add(1)
		})
		return core.Text{Content: "signal-eq-test"}
	}, nsgotest.Size(400, 300))

	st := ctrl.MenuBarStatus.Get()
	pl := ctrl.Plugins.Get()
	mbBase := mbRuns.Load()
	plBase := plRuns.Load()

	// Identical writes must trigger 0 redundant effect executions.
	app.PostTest(func() {
		ctrl.MenuBarStatus.Set(st)
		ctrl.Plugins.Set(pl)
	})
	app.Settle()
	if mbRuns.Load() != mbBase || plRuns.Load() != plBase {
		t.Fatalf("expected 0 redundant effect runs on equal Set, got mb=%d->%d pl=%d->%d",
			mbBase, mbRuns.Load(), plBase, plRuns.Load())
	}

	// Genuine state change must still trigger immediately.
	stChanged := st
	stChanged.Collapsed = !st.Collapsed
	app.PostTest(func() {
		ctrl.MenuBarStatus.Set(stChanged)
	})
	app.Settle()
	if mbRuns.Load() != mbBase+1 {
		t.Fatalf("expected real MenuBarStatus change to trigger effect once, got %d->%d", mbBase, mbRuns.Load())
	}
}

// Regression test for Round-2 P1 #1:
// A pending debounced snapshot queued before an immediate save (e.g. StopKeepAwake)
// MUST be cancelled/superseded so it can NEVER flush later and overwrite newer disk state.
func TestImmediateSaveSupersedesPendingDebouncedSnapshot(t *testing.T) {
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
		},
	}

	var ctrl *uiapp.Controller
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		ctrl = uiapp.NewController(cx, uiapp.LaunchOptions{
			ConfigPath:        cfgPath,
			PluginDirs:        []string{pluginsDir},
			SkipTray:          true,
			SaveDebounce:      80 * time.Millisecond,
			InitialAppearance: core.AppearanceDark,
			MenuBarBackend:    fb,
			ConflictStatus:    safety.ConflictDaemonStatus{Detected: true},
		})
		return core.Text{Content: "debounce-order-test"}
	}, nsgotest.Size(400, 300))

	// 1. Start KeepAwake (immediate save: KeepAwake.Enabled = true).
	app.PostTest(func() {
		ctrl.StartKeepAwakeDuration(15)
	})
	app.Settle()

	// 2. Queue a debounced MenuBar update capturing KeepAwake.Enabled = true (flushes in 80ms),
	// then immediately StopKeepAwake (immediate save: KeepAwake.Enabled = false).
	app.PostTest(func() {
		ctrl.SetMenuBarSeparatorStyle("dots")
		ctrl.StopKeepAwake()
	})
	app.Settle()

	// 3. Wait well beyond the 80ms debounce window; stale snapshot MUST NOT overwrite KeepAwake.Enabled=false.
	time.Sleep(180 * time.Millisecond)

	loaded, err := config.EnsureAndLoad(cfgPath)
	if err != nil {
		t.Fatalf("EnsureAndLoad(%s): %v", cfgPath, err)
	}
	if loaded.KeepAwake().Enabled {
		t.Fatalf("stale debounced snapshot overwrote StopKeepAwake: persisted KeepAwake.Enabled=true, want false")
	}
	if loaded.MenuBar().SeparatorStyle != "dots" {
		t.Fatalf("immediate save lost prior MenuBar update: SeparatorStyle=%q, want dots", loaded.MenuBar().SeparatorStyle)
	}
}

// Regression test for Final Audit P1 #4:
// When UI starts indefinite KeepAwake directly (StartKeepAwakeDuration(0)) and an external edit
// later reverts config.json back to the startup disabled state, hot reload MUST deactivate
// KeepAwake and release its IOKit power assertion (never skipped by stale Manager diff cache).
func TestExternalConfigRevertDisablesIndefiniteKeepAwakeStartedFromUI(t *testing.T) {
	if !nativeext.Supported {
		t.Skip("desktop nativeext required")
	}
	pluginsDir, err := filepath.Abs(filepath.Join("..", "..", "plugins"))
	if err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	startupCfg, err := config.EnsureAndLoad(cfgPath)
	if err != nil {
		t.Fatalf("EnsureAndLoad: %v", err)
	}
	if startupCfg.KeepAwake().Enabled {
		t.Fatalf("expected startup KeepAwake.Enabled=false")
	}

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
		},
	}

	var ctrl *uiapp.Controller
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		ctrl = uiapp.NewController(cx, uiapp.LaunchOptions{
			ConfigPath:        cfgPath,
			PluginDirs:        []string{pluginsDir},
			SkipTray:          true,
			InitialAppearance: core.AppearanceDark,
			MenuBarBackend:    fb,
			ConflictStatus:    safety.ConflictDaemonStatus{Detected: true},
		})
		return core.Text{Content: "keepawake-revert-test"}
	}, nsgotest.Size(400, 300))

	// 1. UI starts indefinite KeepAwake (minutes = 0).
	app.PostTest(func() {
		ctrl.StartKeepAwakeDuration(0)
	})
	app.Settle()

	st := ctrl.KeepAwakeStatus.Get()
	if !st.Active || !st.Indefinite {
		t.Fatalf("expected active indefinite KeepAwake after UI start, got %+v", st)
	}

	// 2. External editor restores the exact initial disabled config.json.
	if err := config.SaveAtomic(cfgPath, startupCfg); err != nil {
		t.Fatalf("external SaveAtomic(startupCfg): %v", err)
	}

	// 3. Hot reload MUST deactivate KeepAwake and release its assertion.
	app.WaitUntil(2*time.Second, func() bool {
		cur := ctrl.KeepAwakeStatus.Get()
		return !cur.Active && cur.AssertionID == 0 && !ctrl.KeepAwakeConfig.Get().Enabled
	})
	app.Settle()

	finalSt := ctrl.KeepAwakeStatus.Get()
	if finalSt.Active || finalSt.AssertionID != 0 {
		t.Fatalf("KeepAwake remained active after external config reverted to disabled: %+v", finalSt)
	}
}
