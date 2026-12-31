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

type blockingOnceAcquireBackend struct {
	*mockPowerBackend
	mu      sync.Mutex
	block   bool
	entered chan struct{}
	release chan struct{}
}

func (b *blockingOnceAcquireBackend) Acquire(assertionType, reason string) (uint32, error) {
	b.mu.Lock()
	shouldBlock := b.block
	if shouldBlock {
		b.block = false
	}
	entered := b.entered
	release := b.release
	b.mu.Unlock()
	if shouldBlock {
		close(entered)
		<-release
	}
	return b.mockPowerBackend.Acquire(assertionType, reason)
}

// TestKeepAwakeSeparatedAssertionAndTimerGenerations verifies:
// 1. AddMinutes during an in-flight reacquireAssertion advances only timerGen (not assertionGen),
//    so the newly acquired IOKit assertion is committed instead of being dropped as an orphan.
// 2. Restarting a session when the old countdown has 1 second remaining freezes/clears the old
//    countdown immediately, so StepSecond() can never read the new gen and cancel the restart.
func TestKeepAwakeSeparatedAssertionAndTimerGenerations(t *testing.T) {
	t.Run("AddMinutesDuringReacquireKeepsNewAssertion", func(t *testing.T) {
		b := &blockingOnceAcquireBackend{
			mockPowerBackend: newMockPowerBackend(90, true),
			entered:          make(chan struct{}),
			release:          make(chan struct{}),
		}
		p := keepawake.New(plugin.HostCallbacks{}, b)
		defer func() { _ = p.Close() }()

		if err := p.StartDuration(15); err != nil {
			t.Fatalf("StartDuration(15): %v", err)
		}

		// Pause the reacquire Acquire() after oldID has been released.
		b.mu.Lock()
		b.block = true
		b.mu.Unlock()

		reacqDone := make(chan error, 1)
		go func() {
			cfg := config.DefaultKeepAwakeConfig()
			cfg.Enabled = true
			cfg.AllowDisplaySleep = true
			raw, _ := json.Marshal(cfg)
			reacqDone <- p.ApplyConfig(raw)
		}()

		select {
		case <-b.entered:
		case <-time.After(time.Second):
			t.Fatal("timed out waiting for reacquire Acquire to block")
		}

		// Extend timer while reacquire is in-flight; MUST NOT invalidate assertionGen!
		p.AddMinutes(10)
		close(b.release)

		select {
		case err := <-reacqDone:
			if err != nil {
				t.Fatalf("ApplyConfig reacquire error: %v", err)
			}
		case <-time.After(time.Second):
			t.Fatal("timed out waiting for ApplyConfig reacquire")
		}

		st := p.Status()
		if !st.Active || st.AssertionID == 0 || b.HeldCount() != 1 {
			t.Fatalf("REGRESSION: AddMinutes during reacquire caused orphan release (active=%v id=%d held=%d)",
				st.Active, st.AssertionID, b.HeldCount())
		}
		if st.RemainingSeconds < 24*60 {
			t.Fatalf("expected +10m extension preserved (~1500s), got %ds", st.RemainingSeconds)
		}
	})

	t.Run("OldOneSecondCountdownNeverCancelsRestartingSession", func(t *testing.T) {
		b := &blockingOnceAcquireBackend{
			mockPowerBackend: newMockPowerBackend(90, true),
			entered:          make(chan struct{}),
			release:          make(chan struct{}),
		}
		p := keepawake.New(plugin.HostCallbacks{}, b)
		defer func() { _ = p.Close() }()

		if err := p.StartDuration(1); err != nil {
			t.Fatalf("StartDuration(1): %v", err)
		}
		for i := 0; i < 59; i++ {
			p.StepSecond()
		}
		if got := p.Status().RemainingSeconds; got != 1 {
			t.Fatalf("expected 1s remaining before restart, got %ds", got)
		}

		// Pause the restarting StartDuration(30) inside Acquire().
		b.mu.Lock()
		b.block = true
		b.mu.Unlock()

		restartDone := make(chan error, 1)
		go func() {
			restartDone <- p.StartDuration(30)
		}()

		select {
		case <-b.entered:
		case <-time.After(time.Second):
			t.Fatal("timed out waiting for restarting StartDuration Acquire to block")
		}

		// Tick countdown repeatedly while restart Acquire is in-flight; MUST NOT cancel restart!
		p.StepSecond()
		p.StepSecond()
		close(b.release)

		select {
		case err := <-restartDone:
			if err != nil {
				t.Fatalf("restarting StartDuration(30) failed: %v", err)
			}
		case <-time.After(time.Second):
			t.Fatal("timed out waiting for restarting StartDuration(30)")
		}

		st := p.Status()
		if !st.Active || st.AssertionID == 0 || b.HeldCount() != 1 || st.RemainingSeconds != 30*60 {
			t.Fatalf("REGRESSION: old 1s countdown interfered with restarting session: active=%v id=%d held=%d rem=%ds msg=%q",
				st.Active, st.AssertionID, b.HeldCount(), st.RemainingSeconds, st.LastMessage)
		}
	})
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

type selectiveSlowAcquireBackend struct {
	mu          sync.Mutex
	nextID      uint32
	held        map[uint32]string
	power       keepawake.PowerInfo
	blockCallNo int // 1-based Acquire call index to block
	acquireCall int
	enteredCh   chan struct{}
	releaseCh   chan struct{}
	enteredOnce sync.Once
}

func (b *selectiveSlowAcquireBackend) Acquire(assertionType, _ string) (uint32, error) {
	b.mu.Lock()
	b.acquireCall++
	callNo := b.acquireCall
	blockNo := b.blockCallNo
	b.mu.Unlock()

	if callNo == blockNo {
		b.enteredOnce.Do(func() { close(b.enteredCh) })
		<-b.releaseCh
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	b.nextID++
	b.held[b.nextID] = assertionType
	return b.nextID, nil
}

func (b *selectiveSlowAcquireBackend) Release(id uint32) error {
	b.mu.Lock()
	delete(b.held, id)
	b.mu.Unlock()
	return nil
}

func (b *selectiveSlowAcquireBackend) ReadPowerInfo() keepawake.PowerInfo {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.power
}

func (b *selectiveSlowAcquireBackend) HeldCount() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.held)
}

// Regression test for Final Audit P1 #1:
// While an active timed session is restarting via a slow StartDuration Acquire, a concurrent
// AllowDisplaySleep toggle steals assertionGen via reacquireAssertion(). That reacquire MUST
// unfreeze timerFrozen and arm the pending timed countdown so the assertion expires normally.
func TestKeepAwakeRestartSlowAcquireWithConcurrentAllowDisplaySleepUnfreezesTimer(t *testing.T) {
	backend := &selectiveSlowAcquireBackend{
		nextID:      300,
		held:        make(map[uint32]string),
		power:       keepawake.PowerInfo{HasBattery: true, BatteryPercent: 90, OnACPower: true},
		blockCallNo: 2, // 1st = initial StartDuration(1), 2nd = restarting StartDuration(2), 3rd = concurrent reacquire
		enteredCh:   make(chan struct{}),
		releaseCh:   make(chan struct{}),
	}
	p := keepawake.NewWithIntervals(plugin.HostCallbacks{}, backend, time.Hour, time.Hour)
	defer func() { _ = p.Close() }()

	if err := p.StartDuration(1); err != nil {
		t.Fatalf("initial StartDuration(1): %v", err)
	}

	restartDone := make(chan error, 1)
	go func() {
		restartDone <- p.StartDuration(2)
	}()

	select {
	case <-backend.enteredCh:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for restarting StartDuration(2) to block in Acquire")
	}

	// Concurrent AllowDisplaySleep toggle steals assertionGen via fast 3rd Acquire().
	cfg := config.DefaultKeepAwakeConfig()
	cfg.Enabled = true
	cfg.AllowDisplaySleep = true
	raw, _ := json.Marshal(cfg)
	if err := p.ApplyConfig(raw); err != nil {
		t.Fatalf("concurrent ApplyConfig(AllowDisplaySleep=true): %v", err)
	}

	// Release the stale 2nd Acquire; it must release its orphan assertion and not re-freeze timer.
	close(backend.releaseCh)
	if err := <-restartDone; err != nil {
		t.Fatalf("restarting StartDuration(2) returned error: %v", err)
	}

	st := p.Status()
	if !st.Active || st.Indefinite || st.AssertionKind != "system_only" {
		t.Fatalf("expected active timed system_only session after takeover, got %+v", st)
	}
	if st.RemainingSeconds != 120 {
		t.Fatalf("expected unfrozen 120s countdown, got RemainingSeconds=%d (%+v)", st.RemainingSeconds, st)
	}
	if held := backend.HeldCount(); held != 1 {
		t.Fatalf("expected exactly 1 held assertion (orphan released), got %d", held)
	}

	// Prove timerFrozen is false: StepSecond must tick down and expire cleanly to inactive + 0 held.
	p.StepSecond()
	if got := p.Status().RemainingSeconds; got != 119 {
		t.Fatalf("timer remained frozen after reacquire takeover: RemainingSeconds=%d, want 119", got)
	}
	for i := 0; i < 119; i++ {
		p.StepSecond()
	}
	if st := p.Status(); st.Active || backend.HeldCount() != 0 {
		t.Fatalf("timed session failed to expire cleanly after takeover: active=%v held=%d", st.Active, backend.HeldCount())
	}
}

type blockingACPowerBackend struct {
	mu           sync.Mutex
	nextID       uint32
	held         map[uint32]string
	power        keepawake.PowerInfo
	readBlock    bool
	readEntered  chan struct{}
	readRelease  chan struct{}
	readOnce     sync.Once
	acqBlock     bool
	acqEntered   chan struct{}
	acqRelease   chan struct{}
	acqOnce      sync.Once
}

func (b *blockingACPowerBackend) Acquire(assertionType, _ string) (uint32, error) {
	b.mu.Lock()
	doBlock := b.acqBlock
	b.mu.Unlock()
	if doBlock {
		b.acqOnce.Do(func() { close(b.acqEntered) })
		<-b.acqRelease
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.nextID++
	b.held[b.nextID] = assertionType
	return b.nextID, nil
}

func (b *blockingACPowerBackend) Release(id uint32) error {
	b.mu.Lock()
	delete(b.held, id)
	b.mu.Unlock()
	return nil
}

func (b *blockingACPowerBackend) ReadPowerInfo() keepawake.PowerInfo {
	b.mu.Lock()
	doBlock := b.readBlock
	b.mu.Unlock()
	if doBlock {
		b.readOnce.Do(func() { close(b.readEntered) })
		<-b.readRelease
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.power
}

func (b *blockingACPowerBackend) HeldCount() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.held)
}

// Regression test for Final Audit P1 #2:
// If Stop() interleaves after EvaluatePowerGuards() decides to auto-start on AC (both while
// EvaluatePowerGuards is inside ReadPowerInfo and while finishAcquire is blocked in slow Acquire),
// Stop() must NEVER deadlock AND the stale AC decision must NEVER restart KeepAwake.
func TestKeepAwakeACAutoStartStopInterleaveNeverSpuriouslyRestarts(t *testing.T) {
	// Subcase A: Stop() arrives while EvaluatePowerGuards() is in finishAcquire (after opMu.Unlock).
	t.Run("StopDuringACAcquire", func(t *testing.T) {
		backend := &blockingACPowerBackend{
			nextID:     400,
			held:       make(map[uint32]string),
			power:      keepawake.PowerInfo{HasBattery: true, BatteryPercent: 80, OnACPower: false},
			acqBlock:   true,
			acqEntered: make(chan struct{}),
			acqRelease: make(chan struct{}),
		}
		p := keepawake.NewWithIntervals(plugin.HostCallbacks{}, backend, time.Hour, time.Hour)
		defer func() { _ = p.Close() }()

		cfg := config.DefaultKeepAwakeConfig()
		cfg.LowBatteryDisable = false
		cfg.AutoEnableOnAC = true
		raw, _ := json.Marshal(cfg)
		if err := p.ApplyConfig(raw); err != nil {
			t.Fatalf("ApplyConfig: %v", err)
		}

		// Plug AC -> EvaluatePowerGuards decides auto-start and blocks in Acquire outside opMu.
		backend.mu.Lock()
		backend.power.OnACPower = true
		backend.mu.Unlock()

		evalDone := make(chan struct{})
		go func() {
			p.EvaluatePowerGuards()
			close(evalDone)
		}()

		select {
		case <-backend.acqEntered:
		case <-time.After(time.Second):
			t.Fatal("timed out waiting for AC auto-start to enter Acquire")
		}

		// Stop() MUST return promptly without deadlocking on opMu!
		stopDone := make(chan struct{})
		go func() {
			p.Stop("manual-stop-during-ac-acquire")
			close(stopDone)
		}()
		select {
		case <-stopDone:
		case <-time.After(time.Second):
			t.Fatal("Stop() deadlocked while AC auto-start was blocked in backend.Acquire()")
		}

		// Unblock the stale AC Acquire; it must release its orphan and stay inactive.
		close(backend.acqRelease)
		<-evalDone

		if p.Status().Active || backend.HeldCount() != 0 {
			t.Fatalf("stale AC auto-start restarted KeepAwake after Stop(): active=%v held=%d", p.Status().Active, backend.HeldCount())
		}
	})

	// Subcase B: Stop() arrives while EvaluatePowerGuards() is mid-ReadPowerInfo() holding opMu.
	t.Run("StopDuringACReadPowerInfo", func(t *testing.T) {
		backend := &blockingACPowerBackend{
			nextID:      500,
			held:        make(map[uint32]string),
			power:       keepawake.PowerInfo{HasBattery: true, BatteryPercent: 80, OnACPower: false},
			readEntered: make(chan struct{}),
			readRelease: make(chan struct{}),
			acqEntered:  make(chan struct{}),
			acqRelease:  make(chan struct{}),
		}
		p := keepawake.NewWithIntervals(plugin.HostCallbacks{}, backend, time.Hour, time.Hour)
		defer func() { _ = p.Close() }()

		cfg := config.DefaultKeepAwakeConfig()
		cfg.LowBatteryDisable = false
		cfg.AutoEnableOnAC = true
		raw, _ := json.Marshal(cfg)
		if err := p.ApplyConfig(raw); err != nil {
			t.Fatalf("ApplyConfig: %v", err)
		}

		backend.mu.Lock()
		backend.power.OnACPower = true
		backend.readBlock = true
		backend.acqBlock = true
		backend.mu.Unlock()

		evalDone := make(chan struct{})
		go func() {
			p.EvaluatePowerGuards()
			close(evalDone)
		}()

		select {
		case <-backend.readEntered:
		case <-time.After(time.Second):
			t.Fatal("timed out waiting for EvaluatePowerGuards to enter ReadPowerInfo")
		}

		// Issue concurrent Stop() while EvaluatePowerGuards is paused inside ReadPowerInfo.
		stopDone := make(chan struct{})
		go func() {
			p.Stop("manual-stop-during-ac-read")
			close(stopDone)
		}()
		time.Sleep(25 * time.Millisecond)

		// Unblock ReadPowerInfo: EvaluatePowerGuards reserves assertionGen, releases opMu,
		// enters Acquire -> Stop() immediately acquires opMu, advances assertionGen, returns!
		backend.mu.Lock()
		backend.readBlock = false
		backend.mu.Unlock()
		close(backend.readRelease)

		select {
		case <-stopDone:
		case <-time.After(time.Second):
			t.Fatal("Stop() failed to complete promptly once EvaluatePowerGuards released opMu")
		}
		close(backend.acqRelease)
		<-evalDone

		if p.Status().Active || backend.HeldCount() != 0 {
			t.Fatalf("stale AC ReadPowerInfo decision restarted KeepAwake after Stop(): active=%v held=%d", p.Status().Active, backend.HeldCount())
		}
	})
}
