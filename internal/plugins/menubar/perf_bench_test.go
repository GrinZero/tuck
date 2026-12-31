package menubar_test

import (
	"fmt"
	"testing"

	"github.com/pocketlake/tuck/internal/config"
	"github.com/pocketlake/tuck/internal/plugin"
	"github.com/pocketlake/tuck/internal/plugins/menubar"
)

type benchMenuBarBackend struct {
	snap menubar.LiveSnapshot
}

func (b *benchMenuBarBackend) SetController(menubar.ControllerState) error { return nil }
func (b *benchMenuBarBackend) ProbeGeometry() (menubar.LiveSnapshot, error) {
	return b.snap, nil
}
func (b *benchMenuBarBackend) ResolveAXIdentities(int) (map[uint32]menubar.AXIdentity, error) {
	return nil, nil
}
func (b *benchMenuBarBackend) CaptureIcons([]uint32) (menubar.IconCaptureResult, error) {
	return menubar.IconCaptureResult{ScreenCaptureAccess: true}, nil
}
func (b *benchMenuBarBackend) ClearIconCache()                   {}
func (b *benchMenuBarBackend) CmdDrag(int, int, int, int, int) error { return nil }
func (b *benchMenuBarBackend) ClickAt(int, int) error            { return nil }
func (b *benchMenuBarBackend) IsMouseInBar() bool                { return false }
func (b *benchMenuBarBackend) UserIdleMs() int                   { return 5000 }
func (b *benchMenuBarBackend) WaitEvent(int) (menubar.NativeEvent, bool) {
	return menubar.NativeEvent{}, false
}
func (b *benchMenuBarBackend) WakeEvents() {}

func makeBenchSnapshot(n int) menubar.LiveSnapshot {
	items := make([]menubar.LiveMenuItem, n)
	for i := 0; i < n; i++ {
		x := 700 + i*28
		zone := "visible"
		if x < 1000 {
			zone = "hidden"
		}
		items[i] = menubar.LiveMenuItem{
			ID:          fmt.Sprintf("item-%d", i),
			IdentityKey: fmt.Sprintf("com.app.item%d::Item-0::#0", i),
			WindowID:    uint32(100 + i),
			Owner:       fmt.Sprintf("App%d", i),
			X:           x,
			Y:           0,
			Width:       26,
			Height:      30,
			OnScreen:    zone == "visible",
			Zone:        zone,
		}
	}
	return menubar.LiveSnapshot{
		DisplayID:            1,
		ScreenCaptureAccess:  true,
		AccessibilityTrusted: true,
		SeparatorFound:       true,
		SeparatorX:           1016,
		SeparatorWidth:       24,
		SeparatorOnScreen:    true,
		SpacerFound:          true,
		SpacerX:              1000,
		SpacerWidth:          16,
		SpacerOrderValid:     true,
		ScreenWidth:          1728,
		Items:                items,
	}
}

func BenchmarkMenuBarStatus(b *testing.B) {
	fb := &benchMenuBarBackend{snap: makeBenchSnapshot(32)}
	p := menubar.NewWithBackend(plugin.HostCallbacks{}, false, fb)
	defer func() { _ = p.Close() }()
	_ = p.RefreshLiveItems()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		st := p.Status()
		if len(st.LiveItems) != 32 {
			b.Fatalf("items=%d", len(st.LiveItems))
		}
	}
}

func BenchmarkPlanConfigReconciliation(b *testing.B) {
	snap := makeBenchSnapshot(32)
	cfg := config.DefaultMenuBarConfig()
	cfg.HiddenItems = []string{"App0", "App1", "App2", "App3", "App14", "App15", "App16"}
	cfg.AlwaysHiddenItems = []string{"App20", "App21"}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = menubar.PlanConfigReconciliation(cfg, snap)
	}
}
