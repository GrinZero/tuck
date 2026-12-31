package keepawake_test

import (
	"encoding/json"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pocketlake/tuck/internal/config"
	"github.com/pocketlake/tuck/internal/plugin"
	"github.com/pocketlake/tuck/internal/plugins/keepawake"
)

type countingPowerBackend struct {
	reads atomic.Int64
}

func (c *countingPowerBackend) Acquire(_, _ string) (uint32, error) { return 1, nil }
func (c *countingPowerBackend) Release(uint32) error                { return nil }
func (c *countingPowerBackend) ReadPowerInfo() keepawake.PowerInfo {
	c.reads.Add(1)
	return keepawake.PowerInfo{HasBattery: true, BatteryPercent: 85, OnACPower: true}
}

func BenchmarkKeepAwakeStatus(b *testing.B) {
	cb := &countingPowerBackend{}
	p := keepawake.New(plugin.HostCallbacks{}, cb)
	defer func() { _ = p.Close() }()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = p.Status()
	}
}

// TestKeepAwakeIdleZeroPowerPolling uses accelerated observable timer intervals (15ms/25ms)
// so any active ticker would trigger >=5 times within 140ms:
//   - While idle with default AutoEnableOnAC=false, background power reads must be strictly 0.
//   - Once AutoEnableOnAC=true is enabled, the same clock MUST fire observable power reads,
//     proving the zero-wakeup assertion is not masked by a slow default 10s interval.
func TestKeepAwakeIdleZeroPowerPolling(t *testing.T) {
	cb := &countingPowerBackend{}
	p := keepawake.NewWithIntervals(plugin.HostCallbacks{}, cb, 15*time.Millisecond, 25*time.Millisecond)
	defer func() { _ = p.Close() }()

	// Phase 1: Idle default (active=false, AutoEnableOnAC=false) -> strictly 0 background wakeups over >5x pwrInterval.
	initial := cb.reads.Load()
	time.Sleep(140 * time.Millisecond)
	afterIdle := cb.reads.Load()
	if afterIdle != initial {
		t.Fatalf("expected strictly 0 background power reads while idle over >5x pwrInterval, got %d -> %d", initial, afterIdle)
	}

	// Phase 2: Enabling AutoEnableOnAC=true arms the power ticker; verify observable reads occur on the same fast clock.
	cfg := config.DefaultKeepAwakeConfig()
	cfg.AutoEnableOnAC = true
	raw, _ := json.Marshal(cfg)
	if err := p.ApplyConfig(raw); err != nil {
		t.Fatalf("ApplyConfig(AutoEnableOnAC=true): %v", err)
	}
	beforeAC := cb.reads.Load()
	time.Sleep(140 * time.Millisecond)
	afterAC := cb.reads.Load()
	if afterAC-beforeAC < 2 {
		t.Fatalf("expected observable power polling (>=2 reads in 140ms at 25ms interval) when AutoEnableOnAC=true, got %d", afterAC-beforeAC)
	}

	// Phase 3: Disabling AutoEnableOnAC again disarms timers back to strictly 0 wakeups.
	cfg.AutoEnableOnAC = false
	raw, _ = json.Marshal(cfg)
	if err := p.ApplyConfig(raw); err != nil {
		t.Fatalf("ApplyConfig(AutoEnableOnAC=false): %v", err)
	}
	time.Sleep(35 * time.Millisecond) // allow any in-flight tick to settle
	beforeStop := cb.reads.Load()
	time.Sleep(140 * time.Millisecond)
	afterStop := cb.reads.Load()
	if afterStop != beforeStop {
		t.Fatalf("expected 0 power reads after disarming AutoEnableOnAC, got %d -> %d", beforeStop, afterStop)
	}
}
