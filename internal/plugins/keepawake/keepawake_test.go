package keepawake_test

import (
	"encoding/json"
	"errors"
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

type slowAcquireBackend struct {
	*mockPowerBackend
	acquireStarted chan struct{}
	releaseGate    chan struct{}
}

func (s *slowAcquireBackend) Acquire(assertionType, reason string) (uint32, error) {
	select {
	case s.acquireStarted <- struct{}{}:
	default:
	}
	<-s.releaseGate
	return s.mockPowerBackend.Acquire(assertionType, reason)
}

func TestKeepAwakeConcurrentLifecycleDoubleCloseAndOrphanRelease(t *testing.T) {
	// 1. Concurrent lifecycle stress + panicking status listener + concurrent Close() (no double-close panic).
	mock := newMockPowerBackend(90, true)
	p := keepawake.New(plugin.HostCallbacks{}, mock)
	p.SetStatusListener(func(keepawake.Status) {
		panic("simulated status listener panic")
	})

	var wg sync.WaitGroup
	for g := 0; g < 6; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 15; i++ {
				switch (id + i) % 5 {
				case 0:
					_ = p.StartDuration(15)
				case 1:
					p.AddMinutes(5)
				case 2:
					p.StepSecond()
				case 3:
					p.EvaluatePowerGuards()
				case 4:
					p.Stop("stress")
				}
				_ = p.Status()
			}
		}(g)
	}
	wg.Wait()

	// Concurrent repeated Close() must never panic and must release all held assertions.
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = p.Close()
		}()
	}
	wg.Wait()

	if mock.HeldCount() != 0 {
		t.Fatalf("expected 0 leaked assertions after concurrent stress + Close, got %d", mock.HeldCount())
	}

	// 2. Acquire racing with Close() must immediately release orphan assertion (zero power-assertion leak).
	slow := &slowAcquireBackend{
		mockPowerBackend: newMockPowerBackend(90, true),
		acquireStarted:   make(chan struct{}, 1),
		releaseGate:      make(chan struct{}),
	}
	p2 := keepawake.New(plugin.HostCallbacks{}, slow)
	doneStart := make(chan error, 1)
	go func() {
		doneStart <- p2.StartDuration(30)
	}()
	select {
	case <-slow.acquireStarted:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for slow Acquire to start")
	}

	// Close while Acquire is in-flight, then let Acquire return.
	_ = p2.Close()
	close(slow.releaseGate)

	select {
	case <-doneStart:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for StartDuration to return")
	}
	if slow.HeldCount() != 0 {
		t.Fatalf("orphan assertion leaked when Close raced with Acquire: held=%d", slow.HeldCount())
	}
}

type failingOnceAcquireBackend struct {
	*mockPowerBackend
	failMu        sync.Mutex
	failNext      bool
	failEntered   chan struct{}
	releaseFailed chan struct{}
}

func (f *failingOnceAcquireBackend) Acquire(assertionType, reason string) (uint32, error) {
	f.failMu.Lock()
	shouldFail := f.failNext
	if shouldFail {
		f.failNext = false
	}
	f.failMu.Unlock()
	if shouldFail {
		close(f.failEntered)
		<-f.releaseFailed
		return 0, errors.New("transient IOKit reacquire failure")
	}
	return f.mockPowerBackend.Acquire(assertionType, reason)
}

// TestKeepAwakeStaleReacquireFailureNeverStopsNewAssertion verifies P1 #4: if an older
// reacquireAssertion() fails after a newer StartDuration() already succeeded, the stale
// error MUST NOT call Stop() and kill the newer active assertion.
func TestKeepAwakeStaleReacquireFailureNeverStopsNewAssertion(t *testing.T) {
	b := &failingOnceAcquireBackend{
		mockPowerBackend: newMockPowerBackend(90, true),
		failEntered:      make(chan struct{}),
		releaseFailed:    make(chan struct{}),
	}
	p := keepawake.New(plugin.HostCallbacks{}, b)
	defer func() { _ = p.Close() }()

	if err := p.StartDuration(15); err != nil {
		t.Fatalf("initial StartDuration(15): %v", err)
	}

	// Arm next Acquire (triggered by ApplyConfig -> reacquireAssertion) to block and fail.
	b.failMu.Lock()
	b.failNext = true
	b.failMu.Unlock()

	reacqDone := make(chan error, 1)
	go func() {
		cfg := config.DefaultKeepAwakeConfig()
		cfg.Enabled = true
		cfg.AllowDisplaySleep = true
		raw, _ := json.Marshal(cfg)
		reacqDone <- p.ApplyConfig(raw)
	}()

	select {
	case <-b.failEntered:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for reacquireAssertion Acquire to start")
	}

	// Start a fresh session (advances opGen and acquires a new valid assertion) while old reacquire is in-flight!
	if err := p.StartDuration(30); err != nil {
		t.Fatalf("newer StartDuration(30): %v", err)
	}
	if !p.Status().Active || b.HeldCount() != 1 {
		t.Fatalf("expected newer session active with 1 held assertion, got %+v held=%d", p.Status(), b.HeldCount())
	}

	// Now let the stale reacquire fail; it MUST NOT stop the newer assertion!
	close(b.releaseFailed)
	select {
	case <-reacqDone:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for stale ApplyConfig to return")
	}

	st := p.Status()
	if !st.Active || b.HeldCount() != 1 {
		t.Fatalf("REGRESSION: stale reacquire failure stopped newer KeepAwake assertion: active=%v held=%d msg=%q",
			st.Active, b.HeldCount(), st.LastMessage)
	}
}
