package keepawake_test

import (
	"sync/atomic"
	"testing"
	"time"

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

// TestKeepAwakeIdleZeroPowerPolling verifies inactive KeepAwake (default AutoEnableOnAC=false)
// performs zero background power queries while idle.
func TestKeepAwakeIdleZeroPowerPolling(t *testing.T) {
	cb := &countingPowerBackend{}
	p := keepawake.New(plugin.HostCallbacks{}, cb)
	defer func() { _ = p.Close() }()
	initial := cb.reads.Load()
	time.Sleep(80 * time.Millisecond)
	after := cb.reads.Load()
	if after != initial {
		t.Fatalf("expected 0 idle power reads after init, got %d -> %d", initial, after)
	}
}
