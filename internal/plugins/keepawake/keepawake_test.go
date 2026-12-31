package keepawake_test

import (
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/pocketlake/tuck/internal/config"
	"github.com/pocketlake/tuck/internal/plugin"
	"github.com/pocketlake/tuck/internal/plugins/keepawake"
)

type mockPowerBackend struct {
	mu       sync.Mutex
	nextID   uint32
	held     map[uint32]string
	released []uint32
	power    keepawake.PowerInfo
}

func newMockPowerBackend(pct int, onAC bool) *mockPowerBackend {
	return &mockPowerBackend{
		nextID: 100,
		held:   make(map[uint32]string),
		power:  keepawake.PowerInfo{HasBattery: true, BatteryPercent: pct, OnACPower: onAC},
	}
}

func (m *mockPowerBackend) Acquire(assertionType string, _ string) (uint32, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.nextID++
	m.held[m.nextID] = assertionType
	return m.nextID, nil
}

func (m *mockPowerBackend) Release(id uint32) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.held, id)
	m.released = append(m.released, id)
	return nil
}

func (m *mockPowerBackend) ReadPowerInfo() keepawake.PowerInfo {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.power
}

func (m *mockPowerBackend) HeldCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.held)
}

func TestKeepAwakeLifecycleCountdownLowBatteryLidPolicyAndRelease(t *testing.T) {
	mock := newMockPowerBackend(80, false)
	p := keepawake.New(plugin.HostCallbacks{}, mock)
	defer func() { _ = p.Close() }()

	// 1. Starts inactive with 0 held assertions
	if st := p.Status(); st.Active || mock.HeldCount() != 0 {
		t.Fatalf("expected inactive initially, got %+v held=%d", st, mock.HeldCount())
	}

	// 2. Start 15-minute session -> holds 1 assertion
	if err := p.StartDuration(15); err != nil {
		t.Fatalf("StartDuration(15): %v", err)
	}
	st := p.Status()
	if !st.Active || st.RemainingSeconds != 900 || mock.HeldCount() != 1 {
		t.Fatalf("unexpected active state: %+v held=%d", st, mock.HeldCount())
	}

	// 3. Add 15 minutes -> 1800s
	p.AddMinutes(15)
	if got := p.Status().RemainingSeconds; got != 1800 {
		t.Fatalf("after AddMinutes(15), remaining=%d want 1800", got)
	}

	// 4. Switch AllowDisplaySleep + LidClosePolicy (QA Fix #1) -> reacquires system-only assertion without leaking old ID
	cfg := config.DefaultKeepAwakeConfig()
	cfg.Enabled = true
	cfg.AllowDisplaySleep = true
	cfg.LidClosePolicy = "keep_background"
	raw, _ := json.Marshal(cfg)
	if err := p.ApplyConfig(raw); err != nil {
		t.Fatalf("ApplyConfig: %v", err)
	}
	st = p.Status()
	if st.AssertionKind != "system_only" || st.LidClosePolicy != "keep_background" || mock.HeldCount() != 1 {
		t.Fatalf("expected system_only & keep_background with 1 held assertion, got %+v held=%d", st, mock.HeldCount())
	}

	// 5. Low battery (<20% on battery) auto-stops and strictly releases assertion
	mock.mu.Lock()
	mock.power.BatteryPercent = 15
	mock.power.OnACPower = false
	mock.mu.Unlock()
	p.EvaluatePowerGuards()
	st = p.Status()
	if st.Active || !st.LowBatteryTriggered || mock.HeldCount() != 0 {
		t.Fatalf("expected low-battery stop with 0 held assertions, got %+v held=%d", st, mock.HeldCount())
	}

	// 6. AutoEnableOnAC turns KeepAwake back on when plugging AC power
	cfg.AutoEnableOnAC = true
	raw, _ = json.Marshal(cfg)
	_ = p.ApplyConfig(raw)
	mock.mu.Lock()
	mock.power.BatteryPercent = 85
	mock.power.OnACPower = true
	mock.mu.Unlock()
	p.EvaluatePowerGuards()
	if !p.Status().Active || mock.HeldCount() != 1 {
		t.Fatalf("expected AC auto-enable to acquire assertion, got %+v held=%d", p.Status(), mock.HeldCount())
	}

	// 7. Countdown reaching zero strictly releases assertion
	if err := p.StartDuration(1); err != nil {
		t.Fatalf("StartDuration(1): %v", err)
	}
	for i := 0; i < 60; i++ {
		p.StepSecond()
	}
	if p.Status().Active || mock.HeldCount() != 0 {
		t.Fatalf("expected countdown zero to release assertion, got %+v held=%d", p.Status(), mock.HeldCount())
	}

	// 8. Global ReleaseAllAssertions() guarantees zero lingering assertions on SIGINT/SIGTERM
	if err := p.StartDuration(0); err != nil {
		t.Fatalf("StartDuration(0): %v", err)
	}
	if !p.Status().Indefinite || mock.HeldCount() != 1 {
		t.Fatalf("expected indefinite active with 1 held assertion")
	}
	keepawake.ReleaseAllAssertions()
	if p.Status().Active || mock.HeldCount() != 0 {
		t.Fatalf("expected ReleaseAllAssertions to leave 0 held assertions, got held=%d", mock.HeldCount())
	}
}

// Regression test for P1 #4:
// When LowBatteryDisable=false and AutoEnableOnAC=true, plugging AC power while KeepAwake
// is already active MUST record the AC state transition so manually stopping (or expiring)
// KeepAwake NEVER spuriously restarts it; unplugging and re-plugging AC later still auto-enables.
func TestKeepAwakeACPluggedWhileActiveDoesNotSpuriouslyRestartAfterStop(t *testing.T) {
	mock := newMockPowerBackend(80, false)
	p := keepawake.NewWithIntervals(plugin.HostCallbacks{}, mock, 15*time.Millisecond, 20*time.Millisecond)
	defer func() { _ = p.Close() }()

	cfg := config.DefaultKeepAwakeConfig()
	cfg.LowBatteryDisable = false
	cfg.AutoEnableOnAC = true
	raw, _ := json.Marshal(cfg)
	if err := p.ApplyConfig(raw); err != nil {
		t.Fatalf("ApplyConfig: %v", err)
	}

	// Case A: Active on battery -> plug AC while active -> background power tick observes AC -> Stop -> must stay inactive!
	if err := p.StartDuration(15); err != nil {
		t.Fatalf("StartDuration: %v", err)
	}
	mock.mu.Lock()
	mock.power.OnACPower = true
	mock.mu.Unlock()
	time.Sleep(65 * time.Millisecond) // let power guard tick at 20ms while active

	p.Stop("manual")
	time.Sleep(85 * time.Millisecond)
	p.EvaluatePowerGuards()
	if p.Status().Active || mock.HeldCount() != 0 {
		t.Fatalf("Case A: KeepAwake spuriously restarted on AC after manual Stop: %+v held=%d", p.Status(), mock.HeldCount())
	}

	// Case B: Active on battery -> plug AC -> IMMEDIATELY Stop before any background tick -> must STILL stay inactive!
	mock.mu.Lock()
	mock.power.OnACPower = false
	mock.mu.Unlock()
	p.EvaluatePowerGuards() // record battery state
	if err := p.StartDuration(15); err != nil {
		t.Fatalf("StartDuration case B: %v", err)
	}
	mock.mu.Lock()
	mock.power.OnACPower = true
	mock.mu.Unlock()
	p.Stop("manual-immediate")
	time.Sleep(85 * time.Millisecond)
	p.EvaluatePowerGuards()
	if p.Status().Active || mock.HeldCount() != 0 {
		t.Fatalf("Case B: KeepAwake spuriously restarted when AC plugged right before Stop: %+v held=%d", p.Status(), mock.HeldCount())
	}

	// Case C: Genuine battery -> AC transition while inactive MUST still auto-enable KeepAwake.
	mock.mu.Lock()
	mock.power.OnACPower = false
	mock.mu.Unlock()
	p.EvaluatePowerGuards()
	mock.mu.Lock()
	mock.power.OnACPower = true
	mock.mu.Unlock()
	p.EvaluatePowerGuards()
	if !p.Status().Active || mock.HeldCount() != 1 {
		t.Fatalf("Case C: genuine battery->AC transition while inactive failed to auto-enable: %+v held=%d", p.Status(), mock.HeldCount())
	}
}

type blockingReleasePowerBackend struct {
	mu             sync.Mutex
	nextID         uint32
	held           map[uint32]string
	acquireCount   int
	power          keepawake.PowerInfo
	releaseStarted chan struct{}
	allowRelease   chan struct{}
	releaseOnce    sync.Once
}

func (b *blockingReleasePowerBackend) Acquire(assertionType, _ string) (uint32, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.nextID++
	b.acquireCount++
	b.held[b.nextID] = assertionType
	return b.nextID, nil
}

func (b *blockingReleasePowerBackend) Release(id uint32) error {
	b.releaseOnce.Do(func() {
		close(b.releaseStarted)
		<-b.allowRelease
	})
	b.mu.Lock()
	delete(b.held, id)
	b.mu.Unlock()
	return nil
}

func (b *blockingReleasePowerBackend) ReadPowerInfo() keepawake.PowerInfo {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.power
}

func (b *blockingReleasePowerBackend) SnapshotCounts() (held int, acquires int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.held), b.acquireCount
}

// Regression test for Round-2 P1 #3:
// While manual Stop() is blocked inside backend.Release(), concurrent EvaluatePowerGuards()
// ticks seeing AC plugged in MUST NOT observe !active with stale prevAC=false and restart KeepAwake.
func TestKeepAwakeManualStopReleaseWindowNeverRestartsOnConcurrentACCheck(t *testing.T) {
	backend := &blockingReleasePowerBackend{
		nextID:         200,
		held:           make(map[uint32]string),
		power:          keepawake.PowerInfo{HasBattery: true, BatteryPercent: 85, OnACPower: false},
		releaseStarted: make(chan struct{}),
		allowRelease:   make(chan struct{}),
	}
	p := keepawake.NewWithIntervals(plugin.HostCallbacks{}, backend, 15*time.Millisecond, 10*time.Millisecond)
	defer func() { _ = p.Close() }()

	cfg := config.DefaultKeepAwakeConfig()
	cfg.LowBatteryDisable = false
	cfg.AutoEnableOnAC = true
	raw, _ := json.Marshal(cfg)
	if err := p.ApplyConfig(raw); err != nil {
		t.Fatalf("ApplyConfig: %v", err)
	}
	if err := p.StartDuration(15); err != nil {
		t.Fatalf("StartDuration: %v", err)
	}

	// Plug in AC power, then immediately initiate manual Stop() which pauses inside Release().
	backend.mu.Lock()
	backend.power.OnACPower = true
	backend.mu.Unlock()

	stopDone := make(chan struct{})
	go func() {
		p.Stop("manual-during-ac-race")
		close(stopDone)
	}()

	select {
	case <-backend.releaseStarted:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for Stop() to enter backend.Release()")
	}

	// Hammer concurrent EvaluatePowerGuards() calls (plus fast 10ms ticker ticks) while Stop() is mid-Release.
	var evalWG sync.WaitGroup
	for i := 0; i < 3; i++ {
		evalWG.Add(1)
		go func() {
			defer evalWG.Done()
			p.EvaluatePowerGuards()
		}()
	}
	time.Sleep(45 * time.Millisecond)

	// Allow Release() to complete and wait for Stop + concurrent checks to drain.
	close(backend.allowRelease)
	<-stopDone
	evalWG.Wait()
	time.Sleep(60 * time.Millisecond)

	held, acquires := backend.SnapshotCounts()
	if p.Status().Active || held != 0 || acquires != 1 {
		t.Fatalf("manual Stop() was preempted by AC power guard: active=%v held=%d acquires=%d (want false, 0, 1)",
			p.Status().Active, held, acquires)
	}
}
