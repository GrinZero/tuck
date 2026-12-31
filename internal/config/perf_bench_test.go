package config

import (
	"path/filepath"
	"testing"
	"time"
)

func BenchmarkWatcherHotReloadLatency(b *testing.B) {
	cfgPath := filepath.Join(b.TempDir(), "config.json")
	cfg, err := EnsureAndLoad(cfgPath)
	if err != nil {
		b.Fatal(err)
	}

	reloaded := make(chan AppConfig, 4)
	w := NewWatcher(cfgPath, 400*time.Millisecond, func(c AppConfig) {
		select {
		case reloaded <- c:
		default:
		}
	}, nil)
	w.Start()
	defer w.Stop()
	// Give watcher a moment to arm.
	time.Sleep(25 * time.Millisecond)

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		sc := cfg.SideChord()
		sc.UpHoldMs = 150 + (i % 100)
		cfg.SetSideChord(sc)
		if err := SaveAtomic(cfgPath, cfg); err != nil {
			b.Fatal(err)
		}
		select {
		case <-reloaded:
		case <-time.After(2 * time.Second):
			b.Fatal("timeout waiting for hot reload")
		}
	}
}
