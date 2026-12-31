package plugin_test

import (
	"context"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nativeext"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"github.com/pocketlake/tuck/internal/brand"
	"github.com/pocketlake/tuck/internal/config"
	"github.com/pocketlake/tuck/internal/plugin"
)

func BenchmarkNativeExtHotCalls(b *testing.B) {
	if !nativeext.Supported {
		b.Skip("desktop nativeext required")
	}
	pluginsDir := repoPluginsDir(&testing.T{})
	cfg := config.DefaultAppConfig()
	var mgr *plugin.Manager

	app := nsgotest.Start(b, func(cx *core.Scope) core.Node {
		backend := plugin.NewNativeExtBackend(cx)
		mgr = plugin.NewManager(
			[]string{pluginsDir},
			plugin.HostCallbacks{},
			plugin.NewBuiltinBackend(),
			backend,
		)
		if err := mgr.DiscoverAndLoad(context.Background(), cfg); err != nil {
			b.Errorf("DiscoverAndLoad: %v", err)
		}
		return core.Text{Content: "bench"}
	}, nsgotest.Size(320, 200))
	defer func() {
		app.PostTest(func() { _ = mgr.Close() })
		app.Settle()
	}()

	b.Run("SideChord_SimulateEvent", func(b *testing.B) {
		payload := []byte(`{"scenario":"down_hold"}`)
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			if _, err := mgr.Invoke(brand.SideChordPluginID, "simulate_event", payload); err != nil {
				b.Fatal(err)
			}
		}
	})

	b.Run("SideChord_ProbeDevices", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			if _, err := mgr.Invoke(brand.SideChordPluginID, "probe_devices", nil); err != nil {
				b.Fatal(err)
			}
		}
	})

	b.Run("MouseDPI_GetStatus", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			if _, err := mgr.Invoke(brand.MouseDPIPluginID, "get_status", nil); err != nil {
				b.Fatal(err)
			}
		}
	})
}
