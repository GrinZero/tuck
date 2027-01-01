package menubar_test

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pocketlake/tuck/internal/config"
	"github.com/pocketlake/tuck/internal/plugin"
	"github.com/pocketlake/tuck/internal/plugins/menubar"
)

// smartMoveBackend simulates a full macOS WindowMoveBackend + MoveOverrideBackend with
// deterministic physical ordering, optional transient failures, and delayed AX resolution.
type smartMoveBackend struct {
	mu           sync.Mutex
	snap         menubar.LiveSnapshot
	axMap        map[uint32]menubar.AXIdentity
	userIdleFn   func() int
	onOverride   func(active, compactSep, anchorSpacer, anchorAHSpacer bool, s *menubar.LiveSnapshot)
	onMoveWindow func(attempt int, srcWID uint32, targetWID uint32, placeLeft bool, s *menubar.LiveSnapshot) error

	moveCalls     int
	dragCalls     int
	overrideCalls int
	probeCalls    int
	probeErr      error
	eventCh       chan menubar.NativeEvent
	wakeCh        chan struct{}
}

func newSmartMoveBackend(snap menubar.LiveSnapshot) *smartMoveBackend {
	return &smartMoveBackend{
		snap:    snap,
		axMap:   make(map[uint32]menubar.AXIdentity),
		eventCh: make(chan menubar.NativeEvent, 32),
		wakeCh:  make(chan struct{}, 16),
	}
}

func (b *smartMoveBackend) SetController(st menubar.ControllerState) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !st.Enabled {
		return nil
	}
	if b.snap.SpacerFound {
		if st.HiddenCollapsed && !st.ShowDragMarkers {
			b.snap.SpacerWidth = 5016
		} else if b.snap.SpacerWidth > 32 {
			b.snap.SpacerWidth = 16
		}
	}
	if b.snap.AlwaysHiddenSpacerFound {
		if st.AlwaysHiddenCollapsed && !st.ShowDragMarkers {
			b.snap.AlwaysHiddenSpacerWidth = 5016
		} else if b.snap.AlwaysHiddenSpacerWidth > 32 {
			b.snap.AlwaysHiddenSpacerWidth = 16
		}
	}
	return nil
}

func (b *smartMoveBackend) ProbeGeometry() (menubar.LiveSnapshot, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.probeCalls++
	if b.probeErr != nil {
		return menubar.LiveSnapshot{}, b.probeErr
	}
	cp := b.snap
	cp.Items = slices.Clone(b.snap.Items)
	slices.SortFunc(cp.Items, func(a, b menubar.LiveMenuItem) int {
		if c := cmp.Compare(a.X, b.X); c != 0 {
			return c
		}
		return cmp.Compare(a.WindowID, b.WindowID)
	})
	return cp, nil
}

func (b *smartMoveBackend) ResolveAXIdentities(int) (map[uint32]menubar.AXIdentity, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make(map[uint32]menubar.AXIdentity, len(b.axMap))
	for k, v := range b.axMap {
		out[k] = v
	}
	return out, nil
}

func (b *smartMoveBackend) CaptureIcons([]uint32) (menubar.IconCaptureResult, error) {
	return menubar.IconCaptureResult{ScreenCaptureAccess: true, Icons: map[uint32]menubar.CapturedIcon{}}, nil
}

func (b *smartMoveBackend) ClearIconCache() {}

func (b *smartMoveBackend) CmdDrag(fromX, fromY, toX, toY, steps int) error {
	b.mu.Lock()
	b.dragCalls++
	b.mu.Unlock()
	return fmt.Errorf("unexpected fallback CmdDrag")
}

func (b *smartMoveBackend) ClickAt(int, int) error { return nil }
func (b *smartMoveBackend) IsMouseInBar() bool     { return false }

func (b *smartMoveBackend) UserIdleMs() int {
	b.mu.Lock()
	fn := b.userIdleFn
	b.mu.Unlock()
	if fn != nil {
		return fn()
	}
	return 5000
}

func (b *smartMoveBackend) WaitEvent(timeoutMs int) (menubar.NativeEvent, bool) {
	select {
	case ev := <-b.eventCh:
		return ev, true
	case <-b.wakeCh:
		return menubar.NativeEvent{}, false
	case <-time.After(time.Duration(min(timeoutMs, 20)) * time.Millisecond):
		return menubar.NativeEvent{}, false
	}
}

func (b *smartMoveBackend) WakeEvents() {
	select {
	case b.wakeCh <- struct{}{}:
	default:
	}
}

func (b *smartMoveBackend) SetMoveOverride(active, compactSep, anchorSpacer, anchorAHSpacer bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.overrideCalls++
	if b.onOverride != nil {
		b.onOverride(active, compactSep, anchorSpacer, anchorAHSpacer, &b.snap)
		return
	}
	if active && anchorSpacer && b.snap.SpacerFound && b.snap.SpacerWidth <= 0 {
		b.snap.SpacerWidth = 12
		if b.snap.SpacerWindowID == 0 {
			b.snap.SpacerWindowID = 9002
		}
	}
	if active && anchorAHSpacer && b.snap.AlwaysHiddenSpacerFound && b.snap.AlwaysHiddenSpacerWidth <= 0 {
		b.snap.AlwaysHiddenSpacerWidth = 12
		if b.snap.AlwaysHiddenSpacerWindowID == 0 {
			b.snap.AlwaysHiddenSpacerWindowID = 9004
		}
	}
}

func (b *smartMoveBackend) MoveWindowAnchored(srcWID uint32, ownerPID int32, targetWID uint32, placeLeft bool) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.moveCalls++
	attempt := b.moveCalls
	if b.onMoveWindow != nil {
		return b.onMoveWindow(attempt, srcWID, targetWID, placeLeft, &b.snap)
	}
	return applyAnchoredPosition(&b.snap, srcWID, targetWID, placeLeft)
}

// applyAnchoredPosition simulates macOS placing srcWID strictly left or right of targetWID
// (including control anchors separator / spacer / always_hidden_spacer) and shifting neighbors
// cleanly so relative order is deterministic.
func applyAnchoredPosition(s *menubar.LiveSnapshot, srcWID, targetWID uint32, placeLeft bool) error {
	srcIdx := -1
	for i := range s.Items {
		if s.Items[i].WindowID == srcWID {
			srcIdx = i
			break
		}
	}
	if srcIdx < 0 {
		return fmt.Errorf("src window %d not found", srcWID)
	}

	var targetX, targetW int
	foundTarget := false
	switch targetWID {
	case s.SeparatorWindowID:
		targetX, targetW, foundTarget = s.SeparatorX, s.SeparatorWidth, true
	case s.SpacerWindowID:
		targetX, targetW, foundTarget = s.SpacerX, s.SpacerWidth, true
	case s.AlwaysHiddenSpacerWindowID:
		targetX, targetW, foundTarget = s.AlwaysHiddenSpacerX, s.AlwaysHiddenSpacerWidth, true
	case s.AlwaysHiddenSepWindowID:
		targetX, targetW, foundTarget = s.AlwaysHiddenSepX, s.AlwaysHiddenSepWidth, true
	default:
		for _, it := range s.Items {
			if it.WindowID == targetWID {
				targetX, targetW, foundTarget = it.X, it.Width, true
				break
			}
		}
	}
	if !foundTarget {
		return fmt.Errorf("target window %d not found", targetWID)
	}

	srcW := s.Items[srcIdx].Width
	if srcW <= 0 {
		srcW = 28
	}
	if placeLeft {
		newX := targetX - srcW - 6
		// Make room on the left if another item already sits at newX.
		for i := range s.Items {
			if i != srcIdx && s.Items[i].X <= newX && s.Items[i].X+s.Items[i].Width >= newX-2 {
				s.Items[i].X -= (srcW + 10)
			}
		}
		s.Items[srcIdx].X = newX
	} else {
		newX := targetX + targetW + 6
		for i := range s.Items {
			if i != srcIdx && s.Items[i].X >= newX-2 && s.Items[i].X <= newX+srcW+2 {
				s.Items[i].X += (srcW + 10)
			}
		}
		s.Items[srcIdx].X = newX
	}
	return nil
}

// TestDelayedAXResolveRecomputesIdentityKeyAndMatchesCompositePref verifies that when initial
// geometry reports unresolved macOS 26 Control Center positional keys ("Control Center::Item-0::#0"),
// delayed AX resolution synchronously recomputes stable composite IdentityKeys so saved composite
// config entries match on the very first pass without waiting for another native probe.
func TestDelayedAXResolveRecomputesIdentityKeyAndMatchesCompositePref(t *testing.T) {
	snap := menubar.LiveSnapshot{
		DisplayID:                  1,
		ScreenCaptureAccess:        true,
		AccessibilityTrusted:       true,
		SeparatorFound:             true,
		SeparatorWindowID:          9001,
		SeparatorX:                 1000,
		SeparatorY:                 0,
		SeparatorWidth:             26,
		SeparatorHeight:            33,
		SeparatorOnScreen:          true,
		SpacerFound:                true,
		SpacerWindowID:             9002,
		SpacerX:                    984,
		SpacerWidth:                16,
		SpacerOrderValid:           true,
		AlwaysHiddenSepFound:       true,
		AlwaysHiddenSepWindowID:    9003,
		AlwaysHiddenSepX:           820,
		AlwaysHiddenSepWidth:       14,
		AlwaysHiddenSpacerFound:    true,
		AlwaysHiddenSpacerWindowID: 9004,
		AlwaysHiddenSpacerX:        800,
		AlwaysHiddenSpacerWidth:    16,
		ScreenWidth:                1512,
		Items: []menubar.LiveMenuItem{
			{
				ID:            "Control Center::Item-0::w501",
				IdentityKey:   "Control Center::Item-0::#0",
				Disambiguator: "#0",
				WindowID:      501,
				OwnerPID:      100,
				Owner:         "Control Center",
				Title:         "Item-0",
				X:             1060,
				Y:             0,
				Width:         30,
				Height:        33,
				OnScreen:      true,
			},
			{
				ID:            "Control Center::Item-0::w502",
				IdentityKey:   "Control Center::Item-0::#1",
				Disambiguator: "#1",
				WindowID:      502,
				OwnerPID:      100,
				Owner:         "Control Center",
				Title:         "Item-0",
				X:             1110,
				Y:             0,
				Width:         30,
				Height:        33,
				OnScreen:      true,
			},
		},
	}

	fb := newSmartMoveBackend(snap)
	// Initially AX returns empty (not yet resolved), then resolves on demand.
	p := menubar.NewWithBackend(plugin.HostCallbacks{}, true, fb)
	p.SetTimingForTests(time.Millisecond, 20*time.Millisecond, time.Millisecond, time.Millisecond)
	defer func() { _ = p.Close() }()

	mc := config.DefaultMenuBarConfig()
	mc.AlwaysHiddenEnabled = true
	mc.HiddenItems = []string{"com.electron.lark::Item-0::#0"}
	mc.AlwaysHiddenItems = []string{"com.docker.docker::Item-0::#0"}
	raw, _ := json.Marshal(mc)
	if err := p.ApplyConfig(raw); err != nil {
		t.Fatalf("ApplyConfig: %v", err)
	}
	if err := p.Activate(); err != nil {
		t.Fatalf("Activate: %v", err)
	}

	// Before AX resolves, composite keys are reported as unmatched and 0 moves occur.
	stBefore := p.Status()
	if len(stBefore.UnmatchedConfigItems) != 2 {
		t.Fatalf("expected 2 unmatched composite items before AX resolve, got %+v", stBefore.UnmatchedConfigItems)
	}
	fb.mu.Lock()
	movesBeforeAX := fb.moveCalls
	// Now supply delayed AX identities for both Control Center hosted windows.
	fb.axMap[501] = menubar.AXIdentity{PID: 201, AppName: "飞书", BundleID: "com.electron.lark"}
	fb.axMap[502] = menubar.AXIdentity{PID: 202, AppName: "Docker Desktop", BundleID: "com.docker.docker"}
	fb.mu.Unlock()
	if movesBeforeAX != 0 {
		t.Fatalf("expected 0 moves before AX resolve, got %d", movesBeforeAX)
	}

	// Trigger AX refresh (simulating delayed AX completion without needing an extra native geometry probe).
	p.RefreshLiveItems()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		cur := p.Status()
		if len(cur.HiddenLiveItems()) == 1 && len(cur.AlwaysHiddenLiveItems()) == 1 && cur.PendingReconcileCount == 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	st := p.Status()
	if len(st.HiddenLiveItems()) != 1 || st.HiddenLiveItems()[0].IdentityKey != "com.electron.lark::Item-0::#0" {
		t.Fatalf("expected Lark recomputed to com.electron.lark::Item-0::#0 in Hidden, got hidden=%+v all=%+v diag=%v",
			st.HiddenLiveItems(), st.LiveItems, st.ReconcileDiagnostics)
	}
	if len(st.AlwaysHiddenLiveItems()) != 1 || st.AlwaysHiddenLiveItems()[0].IdentityKey != "com.docker.docker::Item-0::#0" {
		t.Fatalf("expected Docker recomputed to com.docker.docker::Item-0::#0 in AlwaysHidden, got ah=%+v all=%+v diag=%v",
			st.AlwaysHiddenLiveItems(), st.LiveItems, st.ReconcileDiagnostics)
	}
	if len(st.UnmatchedConfigItems) != 0 {
		t.Fatalf("expected 0 unmatched items after AX identity recomputation, got %+v", st.UnmatchedConfigItems)
	}
}

// TestAnchorRemediationBeforeRejectAndWaitStableTimeoutNeverFalseSuccess verifies:
// 1. waitStableGeometry checks spacer order & width and strictly returns an error on timeout (never nil).
// 2. ExecuteMoveIntent & auto-reconcile materialize a valid non-zero spacer anchor BEFORE rejecting
//    transient anomalous divider geometry, allowing recovery to succeed cleanly.
func TestAnchorRemediationBeforeRejectAndWaitStableTimeoutNeverFalseSuccess(t *testing.T) {
	// Subtest 1: waitStableGeometry timeout MUST NOT return nil when spacer is out-of-order or collapsed.
	t.Run("WaitStableGeometryTimeoutFailsClosed", func(t *testing.T) {
		badSnap := menubar.LiveSnapshot{
			DisplayID:            1,
			AccessibilityTrusted: true,
			SeparatorFound:       true,
			SeparatorX:           1000,
			SpacerFound:          true,
			SpacerX:              1040, // anomalous: spacer right of separator!
			SpacerWidth:          5016,
			SpacerOrderValid:     false,
		}
		fb := newSmartMoveBackend(badSnap)
		p := menubar.NewWithBackend(plugin.HostCallbacks{}, true, fb)
		p.SetTimingForTests(time.Millisecond, 10*time.Millisecond, time.Millisecond, time.Millisecond)
		defer func() { _ = p.Close() }()

		_, err := p.WaitStableGeometryForTest(context.Background(), true, false)
		if err == nil {
			t.Fatal("expected WaitStableGeometry to return error on timeout with anomalous/collapsed spacer, got nil")
		}
	})

	// Subtest 2: anomalous/0-width spacer remediated by SetMoveOverride BEFORE rejecting move.
	t.Run("AnchorRemediationBeforeReject", func(t *testing.T) {
		snap := menubar.LiveSnapshot{
			DisplayID:            1,
			ScreenCaptureAccess:  true,
			AccessibilityTrusted: true,
			SeparatorFound:       true,
			SeparatorWindowID:    9001,
			SeparatorX:           1000,
			SeparatorY:           0,
			SeparatorWidth:       26,
			SeparatorHeight:      33,
			SeparatorOnScreen:    true,
			SpacerFound:          true,
			SpacerWindowID:       0,    // not yet materialized
			SpacerX:              1020, // transiently right of separator until materialized!
			SpacerWidth:          0,
			SpacerOrderValid:     false,
			ScreenWidth:          1512,
			Items: []menubar.LiveMenuItem{
				{ID: "docker", IdentityKey: "com.docker.docker::Item-0::#0", WindowID: 601, OwnerPID: 100, BundleID: "com.docker.docker", Owner: "Docker", X: 1080, Y: 0, Width: 30, Height: 33, OnScreen: true},
			},
		}
		fb := newSmartMoveBackend(snap)
		fb.onOverride = func(active, compactSep, anchorSpacer, anchorAHSpacer bool, s *menubar.LiveSnapshot) {
			if active && anchorSpacer {
				// Materializing a non-zero spacer anchor heals the transient divider order.
				s.SpacerWindowID = 9002
				s.SpacerX = 984
				s.SpacerWidth = 12
				s.SpacerOrderValid = true
			}
		}

		p := menubar.NewWithBackend(plugin.HostCallbacks{}, true, fb)
		p.SetTimingForTests(time.Millisecond, 20*time.Millisecond, time.Millisecond, time.Millisecond)
		defer func() { _ = p.Close() }()

		mc := config.DefaultMenuBarConfig()
		mc.HiddenItems = []string{"com.docker.docker::Item-0::#0"}
		raw, _ := json.Marshal(mc)
		_ = p.ApplyConfig(raw)
		_ = p.Activate()

		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			if len(p.Status().HiddenLiveItems()) == 1 && p.Status().PendingReconcileCount == 0 {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}

		st := p.Status()
		if len(st.HiddenLiveItems()) != 1 || st.HiddenLiveItems()[0].WindowID != 601 {
			t.Fatalf("expected anchor remediation to rescue and move Docker to Hidden, got hidden=%+v err=%q diag=%v",
				st.HiddenLiveItems(), st.LastError, st.ReconcileDiagnostics)
		}
		fb.mu.Lock()
		ovCalls := fb.overrideCalls
		fb.mu.Unlock()
		if ovCalls == 0 {
			t.Fatal("expected SetMoveOverride to be called to materialize anchor before rejecting")
		}
	})
}

// TestReconcileBoundedRetryPreservesSavedConfigOrderAcrossThreeZones verifies:
// 1. Strict 3-zone (AlwaysHidden / Hidden / AlwaysVisible) restoration in saved left-to-right order.
// 2. Non-idle deferrals (>3 times, up to bounded cap) and single transient move failures retry cleanly
//    without marking unmoved items as permanently attempted.
// 3. Persistent stubborn failures stop after bounded max retries (never infinite loop/spam).
// 4. Auto-reconciliation NEVER rewrites or mutates user's saved config.json zones or ordering.
// 5. Unmatched items & per-item diagnostics are clearly reported.
func TestReconcileBoundedRetryPreservesSavedConfigOrderAcrossThreeZones(t *testing.T) {
	snap := menubar.LiveSnapshot{
		DisplayID:                  1,
		ScreenCaptureAccess:        true,
		AccessibilityTrusted:       true,
		SeparatorFound:             true,
		SeparatorWindowID:          9001,
		SeparatorX:                 1000,
		SeparatorY:                 0,
		SeparatorWidth:             26,
		SeparatorHeight:            33,
		SeparatorOnScreen:          true,
		SpacerFound:                true,
		SpacerWindowID:             9002,
		SpacerX:                    984,
		SpacerWidth:                16,
		SpacerOrderValid:           true,
		AlwaysHiddenSepFound:       true,
		AlwaysHiddenSepWindowID:    9003,
		AlwaysHiddenSepX:           720,
		AlwaysHiddenSepWidth:       14,
		AlwaysHiddenSpacerFound:    true,
		AlwaysHiddenSpacerWindowID: 9004,
		AlwaysHiddenSpacerX:        700,
		AlwaysHiddenSpacerWidth:    16,
		ScreenWidth:                1512,
		Items: []menubar.LiveMenuItem{
			// V1 erroneously sits in Hidden; V2 sits in Visible.
			{ID: "v1", IdentityKey: "com.test.v1::Item-0::#0", WindowID: 701, OwnerPID: 100, BundleID: "com.test.v1", Owner: "AppV1", X: 900, Y: 0, Width: 28, Height: 33, OnScreen: true},
			{ID: "v2", IdentityKey: "com.test.v2::Item-0::#0", WindowID: 702, OwnerPID: 100, BundleID: "com.test.v2", Owner: "AppV2", X: 1120, Y: 0, Width: 28, Height: 33, OnScreen: true},
			// H1, H2, AH1, AH2 all start in Visible in scrambled order.
			{ID: "h2", IdentityKey: "com.test.h2::Item-0::#0", WindowID: 704, OwnerPID: 100, BundleID: "com.test.h2", Owner: "AppH2", X: 1160, Y: 0, Width: 28, Height: 33, OnScreen: true},
			{ID: "h1", IdentityKey: "com.test.h1::Item-0::#0", WindowID: 703, OwnerPID: 100, BundleID: "com.test.h1", Owner: "AppH1", X: 1200, Y: 0, Width: 28, Height: 33, OnScreen: true},
			{ID: "ah2", IdentityKey: "com.test.ah2::Item-0::#0", WindowID: 706, OwnerPID: 100, BundleID: "com.test.ah2", Owner: "AppAH2", X: 1240, Y: 0, Width: 28, Height: 33, OnScreen: true},
			{ID: "ah1", IdentityKey: "com.test.ah1::Item-0::#0", WindowID: 705, OwnerPID: 100, BundleID: "com.test.ah1", Owner: "AppAH1", X: 1280, Y: 0, Width: 28, Height: 33, OnScreen: true},
			// Stubborn item always fails physical move to verify bounded retry cap.
			{ID: "stubborn", IdentityKey: "com.test.stubborn::Item-0::#0", WindowID: 707, OwnerPID: 100, BundleID: "com.test.stubborn", Owner: "StubbornApp", X: 1320, Y: 0, Width: 28, Height: 33, OnScreen: true},
		},
	}

	var idleChecks atomic.Int32
	var h2Failures atomic.Int32
	var stubbornAttempts atomic.Int32
	var configWrites atomic.Int32

	fb := newSmartMoveBackend(snap)
	fb.userIdleFn = func() int {
		// First 5 checks report busy (exceeding the legacy 3-defer limit), then idle.
		if idleChecks.Add(1) <= 5 {
			return 50
		}
		return 5000
	}
	fb.onMoveWindow = func(attempt int, srcWID uint32, targetWID uint32, placeLeft bool, s *menubar.LiveSnapshot) error {
		if srcWID == 707 {
			stubbornAttempts.Add(1)
			return fmt.Errorf("simulated macOS rejected drop")
		}
		if srcWID == 704 && h2Failures.Add(1) == 1 {
			// Single transient failure on H2 must be retried and succeed on retry!
			return fmt.Errorf("transient layout busy")
		}
		return applyAnchoredPosition(s, srcWID, targetWID, placeLeft)
	}

	var hostLogs []string
	var logMu sync.Mutex
	p := menubar.NewWithBackend(plugin.HostCallbacks{
		OnLog: func(_, _, msg string) {
			logMu.Lock()
			hostLogs = append(hostLogs, msg)
			logMu.Unlock()
		},
	}, true, fb)
	p.SetTimingForTests(time.Millisecond, 25*time.Millisecond, time.Millisecond, time.Millisecond)
	p.SetIdleTimingForTests(1200*time.Millisecond, 0, 5*time.Millisecond, 0, 10*time.Millisecond)
	p.SetConfigSyncListener(func(config.MenuBarConfig) {
		configWrites.Add(1)
	})
	defer func() { _ = p.Close() }()

	wantVisible := []string{"com.test.v1::Item-0::#0", "com.test.v2::Item-0::#0"}
	wantHidden := []string{"com.test.h1::Item-0::#0", "com.test.h2::Item-0::#0", "com.test.stubborn::Item-0::#0", "OfflineApp"}
	wantAH := []string{"com.test.ah1::Item-0::#0", "com.test.ah2::Item-0::#0"}

	mc := config.DefaultMenuBarConfig()
	mc.AlwaysHiddenEnabled = true
	mc.AlwaysVisible = slices.Clone(wantVisible)
	mc.HiddenItems = slices.Clone(wantHidden)
	mc.AlwaysHiddenItems = slices.Clone(wantAH)
	raw, _ := json.Marshal(mc)
	_ = p.ApplyConfig(raw)
	_ = p.Activate()

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		cur := p.Status()
		if len(cur.AlwaysHiddenLiveItems()) == 2 &&
			len(cur.HiddenLiveItems()) == 2 &&
			stubbornAttempts.Load() >= 3 {
			// Also confirm V1 moved back to Visible.
			v1Visible := false
			for _, it := range cur.VisibleLiveItems() {
				if it.WindowID == 701 {
					v1Visible = true
				}
			}
			if v1Visible {
				break
			}
		}
		time.Sleep(15 * time.Millisecond)
	}

	// Wait briefly to prove stubborn item does NOT keep retrying infinitely.
	time.Sleep(80 * time.Millisecond)
	if got := stubbornAttempts.Load(); got != 3 {
		t.Fatalf("expected stubborn item to stop after bounded 3 attempts, got %d", got)
	}

	st := p.Status()
	// Verify all 3 zones and their exact saved left-to-right ordering.
	ah := st.AlwaysHiddenLiveItems()
	if len(ah) != 2 || ah[0].WindowID != 705 || ah[1].WindowID != 706 || !(ah[0].X < ah[1].X) {
		t.Fatalf("AlwaysHidden order mismatch (want [AppAH1(705), AppAH2(706)] left-to-right), got %+v", ah)
	}
	hid := st.HiddenLiveItems()
	if len(hid) != 2 || hid[0].WindowID != 703 || hid[1].WindowID != 704 || !(hid[0].X < hid[1].X) {
		t.Fatalf("Hidden order mismatch (want [AppH1(703), AppH2(704)] left-to-right), got %+v", hid)
	}
	vis := st.VisibleLiveItems()
	var v1X, v2X int
	foundV1, foundV2 := false, false
	for _, it := range vis {
		if it.WindowID == 701 {
			v1X, foundV1 = it.X, true
		}
		if it.WindowID == 702 {
			v2X, foundV2 = it.X, true
		}
	}
	if !foundV1 || !foundV2 || !(v1X < v2X) {
		t.Fatalf("AlwaysVisible order mismatch (want AppV1(701) left of AppV2(702) in Visible), got %+v", vis)
	}

	// Auto-reconcile must NEVER overwrite/mutate user's saved config.json lists or ordering!
	if configWrites.Load() != 0 {
		t.Fatalf("auto-reconcile must NOT write back/mutate config, got %d config sync calls", configWrites.Load())
	}
	if !slices.Equal(st.AlwaysVisible, wantVisible) || !slices.Equal(st.HiddenItems, wantHidden) || !slices.Equal(st.AlwaysHiddenItems, wantAH) {
		t.Fatalf("saved config lists were mutated by reconcile: vis=%v hid=%v ah=%v", st.AlwaysVisible, st.HiddenItems, st.AlwaysHiddenItems)
	}

	// Unmatched item & per-item diagnostics must be visible.
	foundOffline := false
	for _, u := range st.UnmatchedConfigItems {
		if u.Key == "OfflineApp" && u.Section == menubar.SectionHidden && u.Reason == "not_running_or_not_found" {
			foundOffline = true
		}
	}
	if !foundOffline {
		t.Fatalf("expected OfflineApp in UnmatchedConfigItems, got %+v", st.UnmatchedConfigItems)
	}
	if len(st.ReconcileDiagnostics) == 0 {
		t.Fatal("expected per-item ReconcileDiagnostics to be populated")
	}
	logMu.Lock()
	joinedLogs := strings.Join(hostLogs, "\n")
	logMu.Unlock()
	if !strings.Contains(joinedLogs, "恢复成功") || !strings.Contains(joinedLogs, "OfflineApp") {
		t.Fatalf("expected host diagnostics to include per-item restore and unmatched OfflineApp, got:\n%s", joinedLogs)
	}
}

// TestSystemCmdDragPersistenceAndFullRestartReplayFlow verifies end-to-end:
// 1. Direct macOS top-bar Cmd+Drag persists stable-identity zone changes into config while
//    refusing to persist volatile Control Center positional placeholders.
// 2. Simulating a full same-signature process restart with the persisted config replays and
//    restores every saved icon back to its configured zone after delayed AX resolution.
func TestSystemCmdDragPersistenceAndFullRestartReplayFlow(t *testing.T) {
	baseSnap := menubar.LiveSnapshot{
		DisplayID:            1,
		ScreenCaptureAccess:  true,
		AccessibilityTrusted: true,
		SeparatorFound:       true,
		SeparatorWindowID:    9001,
		SeparatorX:           1000,
		SeparatorY:           0,
		SeparatorWidth:       26,
		SeparatorHeight:      33,
		SeparatorOnScreen:    true,
		SpacerFound:          true,
		SpacerWindowID:       9002,
		SpacerX:              984,
		SpacerWidth:          16,
		SpacerOrderValid:     true,
		ScreenWidth:          1512,
		Items: []menubar.LiveMenuItem{
			{ID: "wechat", IdentityKey: "com.tencent.xinWeChat::Item-0::#0", WindowID: 801, OwnerPID: 100, BundleID: "com.tencent.xinWeChat", Owner: "微信", X: 900, Y: 0, Width: 28, Height: 33, OnScreen: true},
			{ID: "docker", IdentityKey: "com.docker.docker::Item-0::#0", WindowID: 802, OwnerPID: 100, BundleID: "com.docker.docker", Owner: "Docker", X: 1080, Y: 0, Width: 28, Height: 33, OnScreen: true},
			{ID: "cc_volatile", IdentityKey: "Control Center::Item-0::#2", WindowID: 803, OwnerPID: 100, Owner: "Control Center", Title: "Item-0", X: 1130, Y: 0, Width: 28, Height: 33, OnScreen: true},
		},
	}

	// Session 1: User performs two separate single-target direct Cmd+Drag gestures:
	// (a) drags Docker(802) from Visible -> Hidden
	// (b) drags WeChat(801) from Hidden -> Visible
	// (c) drags volatile Control Center::Item-0::#2 (803) across -> MUST NOT persist!
	fb1 := newSmartMoveBackend(baseSnap)
	p1 := menubar.NewWithBackend(plugin.HostCallbacks{}, true, fb1)
	p1.SetTimingForTests(time.Millisecond, 20*time.Millisecond, time.Millisecond, time.Millisecond)

	var persistedCfg config.MenuBarConfig
	var persistedCh = make(chan config.MenuBarConfig, 8)
	p1.SetConfigSyncListener(func(c config.MenuBarConfig) {
		persistedCfg = c.Clone()
		select {
		case persistedCh <- c.Clone():
		default:
		}
	})

	initCfg := config.DefaultMenuBarConfig()
	initCfg.HiddenItems = []string{"com.tencent.xinWeChat::Item-0::#0"}
	rawInit, _ := json.Marshal(initCfg)
	_ = p1.ApplyConfig(rawInit)
	_ = p1.Activate()

	// Gesture (a): real Cmd+Drag of Docker (802) Visible -> Hidden.
	p1.HandleNativeEvent(menubar.NativeEvent{Type: "sys_drag_start", Source: "cmd_drag", DragSeq: 1, WindowID: 802})
	fb1.mu.Lock()
	fb1.snap.Items[1].X = 910
	fb1.mu.Unlock()
	p1.HandleNativeEvent(menubar.NativeEvent{Type: "sys_drag_end", Source: "cmd_drag", DragSeq: 1, WindowID: 802, DragMoved: true})
	select {
	case persistedCfg = <-persistedCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for Docker Cmd+Drag config persistence")
	}

	// Gesture (b): real Cmd+Drag of WeChat (801) Hidden -> Visible.
	p1.HandleNativeEvent(menubar.NativeEvent{Type: "sys_drag_start", Source: "cmd_drag", DragSeq: 2, WindowID: 801})
	fb1.mu.Lock()
	fb1.snap.Items[0].X = 1090
	fb1.mu.Unlock()
	p1.HandleNativeEvent(menubar.NativeEvent{Type: "sys_drag_end", Source: "cmd_drag", DragSeq: 2, WindowID: 801, DragMoved: true})
	select {
	case persistedCfg = <-persistedCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for WeChat Cmd+Drag config persistence")
	}

	// Gesture (c): real Cmd+Drag of volatile Control Center::Item-0::#2 (803) -> MUST NOT persist!
	p1.HandleNativeEvent(menubar.NativeEvent{Type: "sys_drag_start", Source: "cmd_drag", DragSeq: 3, WindowID: 803})
	fb1.mu.Lock()
	fb1.snap.Items[2].X = 870
	fb1.mu.Unlock()
	p1.HandleNativeEvent(menubar.NativeEvent{Type: "sys_drag_end", Source: "cmd_drag", DragSeq: 3, WindowID: 803, DragMoved: true})
	select {
	case bad := <-persistedCh:
		t.Fatalf("volatile Control Center placeholder drag must NOT persist config, got %+v", bad)
	case <-time.After(60 * time.Millisecond):
	}
	_ = p1.Close()

	if !slices.Contains(persistedCfg.HiddenItems, "com.docker.docker::Item-0::#0") {
		t.Fatalf("expected Docker persisted in HiddenItems after Cmd+Drag, got %+v", persistedCfg)
	}
	if slices.Contains(persistedCfg.HiddenItems, "com.tencent.xinWeChat::Item-0::#0") ||
		!slices.Contains(persistedCfg.AlwaysVisible, "com.tencent.xinWeChat::Item-0::#0") {
		t.Fatalf("expected WeChat moved to AlwaysVisible after Cmd+Drag, got %+v", persistedCfg)
	}
	for _, k := range append(slices.Clone(persistedCfg.AlwaysVisible), persistedCfg.HiddenItems...) {
		if menubar.IsUnstablePositionalKey(k) {
			t.Fatalf("must NOT persist unstable positional key %q after Cmd+Drag", k)
		}
	}

	// Session 2: Simulate same-signature restart!
	// Both icons temporarily appear on the wrong sides (Docker back in Visible, WeChat slipped into Hidden),
	// and Control Center initially hides their BundleIDs until delayed AX completes.
	restartSnap := baseSnap
	restartSnap.Items = []menubar.LiveMenuItem{
		{ID: "Control Center::Item-0::w901", IdentityKey: "Control Center::Item-0::#0", WindowID: 901, OwnerPID: 100, Owner: "Control Center", Title: "Item-0", X: 910, Y: 0, Width: 28, Height: 33, OnScreen: true},
		{ID: "Control Center::Item-0::w902", IdentityKey: "Control Center::Item-0::#1", WindowID: 902, OwnerPID: 100, Owner: "Control Center", Title: "Item-0", X: 1080, Y: 0, Width: 28, Height: 33, OnScreen: true},
	}
	fb2 := newSmartMoveBackend(restartSnap)
	fb2.axMap[901] = menubar.AXIdentity{PID: 301, AppName: "微信", BundleID: "com.tencent.xinWeChat"}
	fb2.axMap[902] = menubar.AXIdentity{PID: 302, AppName: "Docker", BundleID: "com.docker.docker"}

	var restartCfgWrites atomic.Int32
	p2 := menubar.NewWithBackend(plugin.HostCallbacks{}, true, fb2)
	p2.SetTimingForTests(time.Millisecond, 25*time.Millisecond, time.Millisecond, time.Millisecond)
	p2.SetConfigSyncListener(func(config.MenuBarConfig) {
		restartCfgWrites.Add(1)
	})
	defer func() { _ = p2.Close() }()

	rawPersisted, _ := json.Marshal(persistedCfg)
	_ = p2.ApplyConfig(rawPersisted)
	_ = p2.Activate()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		cur := p2.Status()
		if len(cur.HiddenLiveItems()) == 1 && cur.HiddenLiveItems()[0].WindowID == 902 &&
			len(cur.VisibleLiveItems()) == 1 && cur.VisibleLiveItems()[0].WindowID == 901 &&
			cur.PendingReconcileCount == 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	st2 := p2.Status()
	if len(st2.HiddenLiveItems()) != 1 || st2.HiddenLiveItems()[0].WindowID != 902 {
		t.Fatalf("after restart replay expected Docker(902) in Hidden, got hidden=%+v visible=%+v diag=%v",
			st2.HiddenLiveItems(), st2.VisibleLiveItems(), st2.ReconcileDiagnostics)
	}
	if len(st2.VisibleLiveItems()) != 1 || st2.VisibleLiveItems()[0].WindowID != 901 {
		t.Fatalf("after restart replay expected WeChat(901) restored to Visible, got hidden=%+v visible=%+v diag=%v",
			st2.HiddenLiveItems(), st2.VisibleLiveItems(), st2.ReconcileDiagnostics)
	}
	if restartCfgWrites.Load() != 0 {
		t.Fatalf("restart auto-replay must NOT overwrite persisted config, got %d writes", restartCfgWrites.Load())
	}
}

// =========================================================================
// Round 1 Blind Review Regression Tests (5 P1 + 3 P2)
// =========================================================================

// P1-1: Cmd+Click without real drag, divider rebuild/windowID change, bulk boundary shift,
// or failed probe on sys_drag_end MUST NEVER overwrite or wipe saved hidden items.
func TestP1_1_SysDragCmdClickAndBoundaryRebuildNeverWipeConfig(t *testing.T) {
	items := make([]menubar.LiveMenuItem, 0, 16)
	hiddenKeys := make([]string, 0, 16)
	for i := 0; i < 16; i++ {
		key := fmt.Sprintf("com.app.item%02d::Item-0::#0", i)
		hiddenKeys = append(hiddenKeys, key)
		items = append(items, menubar.LiveMenuItem{
			ID:          fmt.Sprintf("item%02d", i),
			IdentityKey: key,
			WindowID:    uint32(1000 + i),
			OwnerPID:    100,
			BundleID:    fmt.Sprintf("com.app.item%02d", i),
			Owner:       fmt.Sprintf("App%02d", i),
			X:           400 + i*30, // all left of SpacerX=984 (Hidden)
			Y:           0,
			Width:       26,
			Height:      33,
			OnScreen:    true,
		})
	}
	snap := menubar.LiveSnapshot{
		DisplayID:            1,
		ScreenCaptureAccess:  true,
		AccessibilityTrusted: true,
		SeparatorFound:       true,
		SeparatorWindowID:    9001,
		SeparatorX:           1000,
		SeparatorY:           0,
		SeparatorWidth:       26,
		SeparatorHeight:      33,
		SeparatorOnScreen:    true,
		SpacerFound:          true,
		SpacerWindowID:       9002,
		SpacerX:              984,
		SpacerWidth:          16,
		SpacerOrderValid:     true,
		ScreenWidth:          1512,
		Items:                items,
	}

	fb := newSmartMoveBackend(snap)
	p := menubar.NewWithBackend(plugin.HostCallbacks{}, true, fb)
	p.SetTimingForTests(time.Millisecond, 20*time.Millisecond, time.Millisecond, time.Millisecond)
	defer func() { _ = p.Close() }()

	var cfgWrites atomic.Int32
	p.SetConfigSyncListener(func(config.MenuBarConfig) {
		cfgWrites.Add(1)
	})

	mc := config.DefaultMenuBarConfig()
	mc.HiddenItems = slices.Clone(hiddenKeys)
	raw, _ := json.Marshal(mc)
	_ = p.ApplyConfig(raw)
	_ = p.Activate()

	// Case A: Divider rebuild moves spacer/sep from 984/1000 -> 300/316 (all 16 items now right of sep),
	// followed by a mere Cmd+Click (DragMoved=false, WindowID=0). Must write 0 config changes!
	p.HandleNativeEvent(menubar.NativeEvent{Type: "sys_drag_start", Source: "cmd_drag", DragSeq: 1, WindowID: 0})
	fb.mu.Lock()
	fb.snap.SeparatorWindowID = 9101
	fb.snap.SpacerWindowID = 9102
	fb.snap.SpacerX = 300
	fb.snap.SeparatorX = 316
	fb.mu.Unlock()
	p.HandleNativeEvent(menubar.NativeEvent{Type: "sys_drag_end", Source: "cmd_drag", DragSeq: 1, WindowID: 0, DragMoved: false})
	time.Sleep(50 * time.Millisecond)

	// Case B: Even with DragMoved=true & a target WindowID, a divider rebuild (window ID change
	// or >=2 unrelated items crossing sections) MUST be rejected with 0 config writes!
	fb.mu.Lock()
	fb.snap.SeparatorWindowID = 9201
	fb.snap.SpacerWindowID = 9202
	fb.snap.SpacerX = 984
	fb.snap.SeparatorX = 1000
	fb.mu.Unlock()
	p.HandleNativeEvent(menubar.NativeEvent{Type: "sys_drag_start", Source: "cmd_drag", DragSeq: 2, WindowID: 1000})
	fb.mu.Lock()
	fb.snap.SeparatorWindowID = 9301
	fb.snap.SpacerWindowID = 9302
	fb.snap.SpacerX = 300
	fb.snap.SeparatorX = 316
	fb.mu.Unlock()
	p.HandleNativeEvent(menubar.NativeEvent{Type: "sys_drag_end", Source: "cmd_drag", DragSeq: 2, WindowID: 1000, DragMoved: true})
	time.Sleep(50 * time.Millisecond)

	// Case C: ProbeGeometry failure on sys_drag_end MUST NOT write back config.
	fb.mu.Lock()
	fb.snap.SpacerX = 984
	fb.snap.SeparatorX = 1000
	fb.mu.Unlock()
	p.HandleNativeEvent(menubar.NativeEvent{Type: "sys_drag_start", Source: "cmd_drag", DragSeq: 3, WindowID: 1000})
	fb.mu.Lock()
	fb.probeErr = fmt.Errorf("transient probe failure")
	fb.mu.Unlock()
	p.HandleNativeEvent(menubar.NativeEvent{Type: "sys_drag_end", Source: "cmd_drag", DragSeq: 3, WindowID: 1000, DragMoved: true})
	time.Sleep(50 * time.Millisecond)
	fb.mu.Lock()
	fb.probeErr = nil
	fb.mu.Unlock()

	if cfgWrites.Load() != 0 {
		t.Fatalf("P1-1: Cmd+Click / divider rebuild / failed probe must NEVER overwrite config, got %d writes", cfgWrites.Load())
	}
	if len(p.Status().HiddenItems) != 16 {
		t.Fatalf("P1-1: expected all 16 saved HiddenItems intact, got %d", len(p.Status().HiddenItems))
	}
}

// P1-2: Slow initial AppKit mount (>105ms) where SeparatorFound=false initially and only appears
// when native emits "applied" must still discover the anchor, refresh AX, and auto-restore all items.
func TestP1_2_SlowInitialMountRestoresAfterAppliedEvent(t *testing.T) {
	items := []menubar.LiveMenuItem{
		{ID: "a", IdentityKey: "com.test.a::Item-0::#0", WindowID: 2001, OwnerPID: 100, BundleID: "com.test.a", Owner: "AppA", X: 1060, Y: 0, Width: 28, Height: 33, OnScreen: true},
		{ID: "b", IdentityKey: "com.test.b::Item-0::#0", WindowID: 2002, OwnerPID: 100, BundleID: "com.test.b", Owner: "AppB", X: 1100, Y: 0, Width: 28, Height: 33, OnScreen: true},
	}
	// Initial snapshot has NO separator yet (AppKit slow mount).
	snap := menubar.LiveSnapshot{
		DisplayID:            1,
		ScreenCaptureAccess:  true,
		AccessibilityTrusted: true,
		SeparatorFound:       false,
		ScreenWidth:          1512,
		Items:                items,
	}
	fb := newSmartMoveBackend(snap)
	p := menubar.NewWithBackend(plugin.HostCallbacks{}, true, fb)
	p.SetDeferNativeStart(true)
	p.SetTimingForTests(5*time.Millisecond, 30*time.Millisecond, time.Millisecond, time.Millisecond)
	defer func() { _ = p.Close() }()

	mc := config.DefaultMenuBarConfig()
	mc.HiddenItems = []string{"com.test.a::Item-0::#0", "com.test.b::Item-0::#0"}
	raw, _ := json.Marshal(mc)
	_ = p.ApplyConfig(raw)
	_ = p.Activate()
	p.StartNativeController()

	// Wait beyond startup-refresh (settleInterval*3 = 15ms) while separator is still missing.
	time.Sleep(45 * time.Millisecond)
	if p.Status().SeparatorFound {
		t.Fatal("expected SeparatorFound=false before delayed native mount")
	}

	// Now simulate slow AppKit mount completing and emitting "applied" with enabled=true.
	fb.mu.Lock()
	fb.snap.SeparatorFound = true
	fb.snap.SeparatorWindowID = 9001
	fb.snap.SeparatorX = 1000
	fb.snap.SeparatorWidth = 26
	fb.snap.SeparatorHeight = 33
	fb.snap.SeparatorOnScreen = true
	fb.snap.SpacerFound = true
	fb.snap.SpacerWindowID = 9002
	fb.snap.SpacerX = 984
	fb.snap.SpacerWidth = 16
	fb.snap.SpacerOrderValid = true
	fb.mu.Unlock()
	fb.eventCh <- menubar.NativeEvent{Type: "applied", Enabled: true, Generation: 1}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		st := p.Status()
		if st.SeparatorFound && len(st.HiddenLiveItems()) == 2 && st.PendingReconcileCount == 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	st := p.Status()
	if !st.SeparatorFound || len(st.HiddenLiveItems()) != 2 || st.PendingReconcileCount != 0 {
		t.Fatalf("P1-2: slow mount failed to recover after applied event: sep=%v hidden=%d pending=%d diag=%v",
			st.SeparatorFound, len(st.HiddenLiveItems()), st.PendingReconcileCount, st.ReconcileDiagnostics)
	}
}

// P1-3: Using NON-ZERO debounce & cooldown, a sys_drag_start/end that cancels the startup reconcile
// timer must automatically reschedule and finish restoring remaining items once cooldown expires.
func TestP1_3_SystemDragCancelsReconcileAndResumesAfterNonZeroCooldown(t *testing.T) {
	snap := menubar.LiveSnapshot{
		DisplayID:            1,
		ScreenCaptureAccess:  true,
		AccessibilityTrusted: true,
		SeparatorFound:       true,
		SeparatorWindowID:    9001,
		SeparatorX:           1000,
		SeparatorY:           0,
		SeparatorWidth:       26,
		SeparatorHeight:      33,
		SeparatorOnScreen:    true,
		SpacerFound:          true,
		SpacerWindowID:       9002,
		SpacerX:              984,
		SpacerWidth:          16,
		SpacerOrderValid:     true,
		ScreenWidth:          1512,
		Items: []menubar.LiveMenuItem{
			{ID: "a", IdentityKey: "com.test.a::Item-0::#0", WindowID: 3001, OwnerPID: 100, BundleID: "com.test.a", Owner: "AppA", X: 1060, Y: 0, Width: 28, Height: 33, OnScreen: true},
			{ID: "b", IdentityKey: "com.test.b::Item-0::#0", WindowID: 3002, OwnerPID: 100, BundleID: "com.test.b", Owner: "AppB", X: 1100, Y: 0, Width: 28, Height: 33, OnScreen: true},
			{ID: "c", IdentityKey: "com.test.c::Item-0::#0", WindowID: 3003, OwnerPID: 100, BundleID: "com.test.c", Owner: "AppC", X: 1140, Y: 0, Width: 28, Height: 33, OnScreen: true},
		},
	}
	fb := newSmartMoveBackend(snap)
	p := menubar.NewWithBackend(plugin.HostCallbacks{}, true, fb)
	// Explicitly keep NON-ZERO debounce (80ms) and NON-ZERO userMoveCooldown (120ms)!
	p.SetTimingForTests(time.Millisecond, 25*time.Millisecond, time.Millisecond, time.Millisecond)
	p.SetIdleTimingForTests(100*time.Millisecond, 80*time.Millisecond, 20*time.Millisecond, 0, 10*time.Millisecond)
	p.SetUserMoveCooldownForTests(120 * time.Millisecond)
	defer func() { _ = p.Close() }()

	mc := config.DefaultMenuBarConfig()
	mc.HiddenItems = []string{"com.test.a::Item-0::#0", "com.test.b::Item-0::#0", "com.test.c::Item-0::#0"}
	raw, _ := json.Marshal(mc)
	_ = p.ApplyConfig(raw)
	_ = p.Activate()

	// Interrupt during the 80ms startup debounce window with a sys_drag_start/end!
	time.Sleep(20 * time.Millisecond)
	p.HandleNativeEvent(menubar.NativeEvent{Type: "sys_drag_start", Source: "cmd_drag", DragSeq: 1, WindowID: 0})
	p.HandleNativeEvent(menubar.NativeEvent{Type: "sys_drag_end", Source: "cmd_drag", DragSeq: 1, WindowID: 0, DragMoved: false})

	// During the 120ms cooldown, reconcile MUST stay paused (0 moves).
	time.Sleep(45 * time.Millisecond)
	fb.mu.Lock()
	movesDuringCooldown := fb.moveCalls
	fb.mu.Unlock()
	if movesDuringCooldown != 0 {
		t.Fatalf("P1-3: expected 0 reconcile moves during active cooldown, got %d", movesDuringCooldown)
	}

	// Once cooldown + debounce expire, cooldown resume callback MUST automatically restore all 3 items!
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		st := p.Status()
		if len(st.HiddenLiveItems()) == 3 && st.PendingReconcileCount == 0 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	st := p.Status()
	if len(st.HiddenLiveItems()) != 3 || st.PendingReconcileCount != 0 {
		t.Fatalf("P1-3: expected all 3 items restored after cooldown expiry without manual trigger, got hidden=%d pending=%d diag=%v",
			len(st.HiddenLiveItems()), st.PendingReconcileCount, st.ReconcileDiagnostics)
	}
}

// P1-4: A hosted app launching AFTER Tuck starts (registering its status item shortly after
// app_launch as Control Center::Item-0::#0) must be automatically resolved via AX and restored
// WITHOUT any manual RefreshLiveItems() call.
func TestP1_4_LateLaunchingHostedAppAutoResolvesAXAndRestores(t *testing.T) {
	snap := menubar.LiveSnapshot{
		DisplayID:            1,
		ScreenCaptureAccess:  true,
		AccessibilityTrusted: true,
		SeparatorFound:       true,
		SeparatorWindowID:    9001,
		SeparatorX:           1000,
		SeparatorY:           0,
		SeparatorWidth:       26,
		SeparatorHeight:      33,
		SeparatorOnScreen:    true,
		SpacerFound:          true,
		SpacerWindowID:       9002,
		SpacerX:              984,
		SpacerWidth:          16,
		SpacerOrderValid:     true,
		ScreenWidth:          1512,
		Items:                []menubar.LiveMenuItem{},
	}
	fb := newSmartMoveBackend(snap)
	p := menubar.NewWithBackend(plugin.HostCallbacks{}, true, fb)
	p.SetTimingForTests(time.Millisecond, 25*time.Millisecond, time.Millisecond, time.Millisecond)
	p.SetAppLaunchProbeDelaysForTests([]time.Duration{25 * time.Millisecond, 50 * time.Millisecond})
	defer func() { _ = p.Close() }()

	mc := config.DefaultMenuBarConfig()
	mc.HiddenItems = []string{"com.electron.lark::Item-0::#0"}
	raw, _ := json.Marshal(mc)
	_ = p.ApplyConfig(raw)
	_ = p.Activate()

	if len(p.Status().UnmatchedConfigItems) != 1 {
		t.Fatalf("expected 1 unmatched item before late app launches, got %+v", p.Status().UnmatchedConfigItems)
	}

	// App launches now, emitting layout_changed(app_launch); its menu bar item registers 12ms later
	// as a Control Center placeholder while AX already knows its BundleID.
	p.HandleNativeEvent(menubar.NativeEvent{Type: "layout_changed", Source: "app_launch"})
	time.Sleep(12 * time.Millisecond)
	fb.mu.Lock()
	fb.snap.Items = []menubar.LiveMenuItem{
		{
			ID:            "Control Center::Item-0::w4001",
			IdentityKey:   "Control Center::Item-0::#0",
			Disambiguator: "#0",
			WindowID:      4001,
			OwnerPID:      100,
			Owner:         "Control Center",
			Title:         "Item-0",
			X:             1080,
			Y:             0,
			Width:         30,
			Height:        33,
			OnScreen:      true,
		},
	}
	fb.axMap[4001] = menubar.AXIdentity{PID: 401, AppName: "飞书", BundleID: "com.electron.lark"}
	fb.mu.Unlock()

	// Do NOT call RefreshLiveItems()! Wait for automatic app_launch follow-up to resolve AX & restore.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		st := p.Status()
		if len(st.HiddenLiveItems()) == 1 && st.PendingReconcileCount == 0 && len(st.UnmatchedConfigItems) == 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	st := p.Status()
	if len(st.HiddenLiveItems()) != 1 || st.HiddenLiveItems()[0].IdentityKey != "com.electron.lark::Item-0::#0" {
		t.Fatalf("P1-4: late launching hosted app was not auto-resolved and restored without RefreshLiveItems: hidden=%+v all=%+v unmatched=%+v diag=%v",
			st.HiddenLiveItems(), st.LiveItems, st.UnmatchedConfigItems, st.ReconcileDiagnostics)
	}
}

// P1-5: Inverted third-section boundary (SpacerX=984, SepX=1000, AlwaysHiddenSpacerX=1040) must
// fail closed across the ENTIRE ExecuteMoveIntent & ReconcileSavedZones path with ZERO physical input.
func TestP1_5_InvertedThirdSectionOrderFailsClosedWithZeroPhysicalInput(t *testing.T) {
	snap := menubar.LiveSnapshot{
		DisplayID:                  1,
		ScreenCaptureAccess:        true,
		AccessibilityTrusted:       true,
		SeparatorFound:             true,
		SeparatorWindowID:          9001,
		SeparatorX:                 1000,
		SeparatorY:                 0,
		SeparatorWidth:             26,
		SeparatorHeight:            33,
		SeparatorOnScreen:          true,
		SpacerFound:                true,
		SpacerWindowID:             9002,
		SpacerX:                    984,
		SpacerWidth:                16,
		SpacerOrderValid:           true,
		AlwaysHiddenSepFound:       true,
		AlwaysHiddenSepWindowID:    9003,
		AlwaysHiddenSepX:           1030, // ILLEGAL: right of main separator!
		AlwaysHiddenSepWidth:       14,
		AlwaysHiddenSpacerFound:    true,
		AlwaysHiddenSpacerWindowID: 9004,
		AlwaysHiddenSpacerX:        1040, // ILLEGAL: right of main separator!
		AlwaysHiddenSpacerWidth:    16,
		ScreenWidth:                1512,
		Items: []menubar.LiveMenuItem{
			{ID: "docker", IdentityKey: "com.docker.docker::Item-0::#0", WindowID: 5001, OwnerPID: 100, BundleID: "com.docker.docker", Owner: "Docker", X: 1090, Y: 0, Width: 30, Height: 33, OnScreen: true},
		},
	}
	fb := newSmartMoveBackend(snap)
	// Remediation override does NOT heal the inverted 3rd section in this failure test.
	fb.onOverride = func(bool, bool, bool, bool, *menubar.LiveSnapshot) {}

	p := menubar.NewWithBackend(plugin.HostCallbacks{}, true, fb)
	p.SetTimingForTests(time.Millisecond, 15*time.Millisecond, time.Millisecond, time.Millisecond)
	defer func() { _ = p.Close() }()

	mc := config.DefaultMenuBarConfig()
	mc.AlwaysHiddenEnabled = true
	mc.HiddenItems = []string{"com.docker.docker::Item-0::#0"}
	raw, _ := json.Marshal(mc)
	_ = p.ApplyConfig(raw)
	_ = p.Activate()

	_, err := p.ExecuteMoveIntent(menubar.MoveIntent{
		ItemKey:       "com.docker.docker::Item-0::#0",
		WindowID:      5001,
		TargetSection: menubar.SectionHidden,
		Source:        "drag",
	})
	if err == nil {
		t.Fatal("P1-5: expected ExecuteMoveIntent to reject inverted 3rd-section boundary, got nil")
	}
	time.Sleep(60 * time.Millisecond)

	fb.mu.Lock()
	moves := fb.moveCalls
	drags := fb.dragCalls
	curX := fb.snap.Items[0].X
	fb.mu.Unlock()
	if moves != 0 || drags != 0 {
		t.Fatalf("P1-5: MUST emit ZERO physical input when 3rd-section order is inverted, got moveCalls=%d dragCalls=%d", moves, drags)
	}
	if curX != 1090 {
		t.Fatalf("P1-5: target item X should remain untouched at 1090, got %d", curX)
	}
}

// P2-1: Direct macOS same-section Cmd+Drag reorder (Hidden [A, B] -> [B, A]) must persist the new
// order so the next reconciliation pass produces 0 reverse intents.
func TestP2_1_SameSectionSystemCmdDragPersistsOrderWithoutRevert(t *testing.T) {
	snap := menubar.LiveSnapshot{
		DisplayID:            1,
		ScreenCaptureAccess:  true,
		AccessibilityTrusted: true,
		SeparatorFound:       true,
		SeparatorWindowID:    9001,
		SeparatorX:           1000,
		SeparatorY:           0,
		SeparatorWidth:       26,
		SeparatorHeight:      33,
		SeparatorOnScreen:    true,
		SpacerFound:          true,
		SpacerWindowID:       9002,
		SpacerX:              984,
		SpacerWidth:          16,
		SpacerOrderValid:     true,
		ScreenWidth:          1512,
		Items: []menubar.LiveMenuItem{
			{ID: "a", IdentityKey: "com.test.a::Item-0::#0", WindowID: 6001, OwnerPID: 100, BundleID: "com.test.a", Owner: "AppA", X: 860, Y: 0, Width: 28, Height: 33, OnScreen: true},
			{ID: "b", IdentityKey: "com.test.b::Item-0::#0", WindowID: 6002, OwnerPID: 100, BundleID: "com.test.b", Owner: "AppB", X: 920, Y: 0, Width: 28, Height: 33, OnScreen: true},
		},
	}
	fb := newSmartMoveBackend(snap)
	p := menubar.NewWithBackend(plugin.HostCallbacks{}, true, fb)
	p.SetTimingForTests(time.Millisecond, 25*time.Millisecond, time.Millisecond, time.Millisecond)
	defer func() { _ = p.Close() }()

	persistedCh := make(chan config.MenuBarConfig, 4)
	p.SetConfigSyncListener(func(c config.MenuBarConfig) {
		persistedCh <- c.Clone()
	})

	mc := config.DefaultMenuBarConfig()
	mc.HiddenItems = []string{"com.test.a::Item-0::#0", "com.test.b::Item-0::#0"}
	raw, _ := json.Marshal(mc)
	_ = p.ApplyConfig(raw)
	_ = p.Activate()

	// User Cmd-drags AppB (6002) to the LEFT of AppA (6001) within Hidden section.
	p.HandleNativeEvent(menubar.NativeEvent{Type: "sys_drag_start", Source: "cmd_drag", DragSeq: 1, WindowID: 6002})
	fb.mu.Lock()
	fb.snap.Items[1].X = 820 // AppB now left of AppA(860)
	fb.mu.Unlock()
	p.HandleNativeEvent(menubar.NativeEvent{Type: "sys_drag_end", Source: "cmd_drag", DragSeq: 1, WindowID: 6002, DragMoved: true})

	select {
	case gotCfg := <-persistedCh:
		want := []string{"com.test.b::Item-0::#0", "com.test.a::Item-0::#0"}
		if !slices.Equal(gotCfg.HiddenItems, want) {
			t.Fatalf("P2-1: expected HiddenItems reordered to %v, got %v", want, gotCfg.HiddenItems)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("P2-1: timed out waiting for same-section Cmd+Drag reorder persistence")
	}

	if pending := p.Status().PendingReconcileCount; pending != 0 {
		t.Fatalf("P2-1: expected 0 pending reconciles after persisting same-section reorder (must not revert), got %d (%v)",
			pending, p.Status().PendingReconcileItems)
	}
}

// P2-2: Localized Control Center ("控制中心" + com.apple.controlcenter + Item-0) is rejected as
// unstable placeholder, and late AX resolution recomputes the ENTIRE same-(bundle+title) group
// left-to-right (#0, #1) matching native tuck_menubar.m while skipping indistinguishable duplicates on drag.
func TestP2_2_LocalizedControlCenterAndWholeGroupAXRecompute(t *testing.T) {
	localizedPlaceholder := menubar.LiveMenuItem{
		ID:          "控制中心::Item-0::w7001",
		IdentityKey: "控制中心::Item-0::#0",
		WindowID:    7001,
		BundleID:    "com.apple.controlcenter",
		AppName:     "控制中心",
		Owner:       "控制中心",
		Title:       "Item-0",
		X:           1060,
		Width:       28,
		Height:      33,
		OnScreen:    true,
	}
	if menubar.HasStableConfigIdentity(localizedPlaceholder) {
		t.Fatal("P2-2: localized Control Center (控制中心 + com.apple.controlcenter + Item-0) must NOT be treated as stable identity")
	}
	if !menubar.IsUnstablePositionalKey("控制中心::Item-0::#0") {
		t.Fatal("P2-2: IsUnstablePositionalKey must reject localized 控制中心::Item-0::#0")
	}

	// Same bundle+title group: right item already had #0, left item resolves AX later ->
	// whole group must be renumbered left-to-right: left=#0, right=#1!
	items := []menubar.LiveMenuItem{
		{ID: "Control Center::Item-0::w7101", IdentityKey: "Control Center::Item-0::#0", WindowID: 7101, BundleID: "com.foo.multi", AppName: "MultiApp", Owner: "MultiApp", Title: "Item-0", X: 1060, Width: 28, Height: 33, OnScreen: true},
		{ID: "com.foo.multi::Item-0::w7102", IdentityKey: "com.foo.multi::Item-0::#0", Disambiguator: "#0", WindowID: 7102, BundleID: "com.foo.multi", AppName: "MultiApp", Owner: "MultiApp", Title: "Item-0", X: 1120, Width: 28, Height: 33, OnScreen: true},
	}
	menubar.RecomputeIdentityKeysAfterAX(items, []int{0})
	if items[0].IdentityKey != "com.foo.multi::Item-0::#0" || items[1].IdentityKey != "com.foo.multi::Item-0::#1" {
		t.Fatalf("P2-2: expected whole group renumbered left-to-right [#0, #1], got [%s, %s]",
			items[0].IdentityKey, items[1].IdentityKey)
	}

	// Indistinguishable duplicate items (two com.foo.multi::Item-0 windows) must skip persistence on Cmd+Drag.
	beforeSnap := menubar.LiveSnapshot{
		DisplayID: 1, SeparatorFound: true, SeparatorWindowID: 9001, SeparatorX: 1000,
		SpacerFound: true, SpacerWindowID: 9002, SpacerX: 984, SpacerWidth: 16, SpacerOrderValid: true,
		Items: items,
	}
	afterItems := slices.Clone(items)
	afterItems[0].X = 900 // dragged across into Hidden
	afterSnap := beforeSnap
	afterSnap.Items = afterItems

	cfg := config.DefaultMenuBarConfig()
	nextCfg, changes, skipped := menubar.SyncSystemDragTargetToConfig(cfg, beforeSnap, afterSnap, 7101)
	if len(changes) != 0 || len(nextCfg.HiddenItems) != 0 || len(skipped) == 0 {
		t.Fatalf("P2-2: indistinguishable duplicate group must skip Cmd+Drag persistence, got changes=%+v hidden=%v skipped=%v",
			changes, nextCfg.HiddenItems, skipped)
	}
}

// =========================================================================
// Round 2 Blind Review Regression Tests (4 P1s with Non-Zero Timings)
// =========================================================================

// Round 2 P1-1: Even when the first valid "applied" (enabled=true) arrives AFTER the initial
// 8-attempt mount probe budget is completely exhausted, the independent per-controller-generation
// applied probe opportunity still discovers the anchor, refreshes AX, and restores all 16 items.
func TestRound2P1_1_AppliedAfterInitialMountProbeExhaustedStillRestores(t *testing.T) {
	items := make([]menubar.LiveMenuItem, 0, 16)
	hiddenKeys := make([]string, 0, 16)
	for i := 0; i < 16; i++ {
		key := fmt.Sprintf("com.r2.item%02d::Item-0::#0", i)
		hiddenKeys = append(hiddenKeys, key)
		items = append(items, menubar.LiveMenuItem{
			ID:          fmt.Sprintf("r2_%02d", i),
			IdentityKey: key,
			WindowID:    uint32(8100 + i),
			OwnerPID:    100,
			BundleID:    fmt.Sprintf("com.r2.item%02d", i),
			Owner:       fmt.Sprintf("R2App%02d", i),
			X:           1050 + i*26, // all initially right of separator
			Y:           0,
			Width:       24,
			Height:      33,
			OnScreen:    true,
		})
	}

	snap := menubar.LiveSnapshot{
		DisplayID:            1,
		ScreenCaptureAccess:  true,
		AccessibilityTrusted: true,
		SeparatorFound:       false, // slow AppKit mount
		ScreenWidth:          1728,
		Items:                items,
	}
	fb := newSmartMoveBackend(snap)
	p := menubar.NewWithBackend(plugin.HostCallbacks{}, true, fb)
	p.SetDeferNativeStart(true)
	// settleInterval=5ms => 8 initial mount probes exhaust in ~220ms.
	p.SetTimingForTests(5*time.Millisecond, 30*time.Millisecond, time.Millisecond, time.Millisecond)
	defer func() { _ = p.Close() }()

	var cfgWrites atomic.Int32
	p.SetConfigSyncListener(func(config.MenuBarConfig) { cfgWrites.Add(1) })

	mc := config.DefaultMenuBarConfig()
	mc.HiddenItems = slices.Clone(hiddenKeys)
	raw, _ := json.Marshal(mc)
	_ = p.ApplyConfig(raw)
	_ = p.Activate()
	p.StartNativeController()

	// Wait until the entire initial 8-attempt mount probe budget has exhausted.
	deadlineExhaust := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadlineExhaust) {
		fb.mu.Lock()
		probes := fb.probeCalls
		fb.mu.Unlock()
		if probes >= 10 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	time.Sleep(60 * time.Millisecond)
	if p.Status().SeparatorFound {
		t.Fatal("expected SeparatorFound=false before delayed native applied event")
	}

	// Mount finally completes AFTER the initial probe window has already expired!
	fb.mu.Lock()
	fb.snap.SeparatorFound = true
	fb.snap.SeparatorWindowID = 9001
	fb.snap.SeparatorX = 1000
	fb.snap.SeparatorWidth = 26
	fb.snap.SeparatorHeight = 33
	fb.snap.SeparatorOnScreen = true
	fb.snap.SpacerFound = true
	fb.snap.SpacerWindowID = 9002
	fb.snap.SpacerX = 984
	fb.snap.SpacerWidth = 16
	fb.snap.SpacerOrderValid = true
	fb.mu.Unlock()

	fb.eventCh <- menubar.NativeEvent{Type: "applied", Enabled: true, Generation: 1}

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		st := p.Status()
		if st.SeparatorFound && len(st.HiddenLiveItems()) == 16 && st.PendingReconcileCount == 0 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	st := p.Status()
	if !st.SeparatorFound || len(st.HiddenLiveItems()) != 16 || st.PendingReconcileCount != 0 {
		t.Fatalf("Round 2 P1-1: late applied after mount probe exhaustion failed to restore all 16 items: sep=%v hidden=%d pending=%d diag=%v",
			st.SeparatorFound, len(st.HiddenLiveItems()), st.PendingReconcileCount, st.ReconcileDiagnostics)
	}
	if cfgWrites.Load() != 0 {
		t.Fatalf("Round 2 P1-1: auto-restore must not write config, got %d writes", cfgWrites.Load())
	}

	// Subsequent applied events after mountAnchorReady=true must NOT re-trigger probe loops.
	fb.mu.Lock()
	probesBeforeDup := fb.probeCalls
	fb.mu.Unlock()
	fb.eventCh <- menubar.NativeEvent{Type: "applied", Enabled: true, Generation: 1}
	fb.eventCh <- menubar.NativeEvent{Type: "applied", Enabled: true, Generation: 2}
	time.Sleep(60 * time.Millisecond)
	fb.mu.Lock()
	probesAfterDup := fb.probeCalls
	fb.mu.Unlock()
	if probesAfterDup != probesBeforeDup {
		t.Fatalf("Round 2 P1-1: applied after anchor ready must not trigger extra probes, before=%d after=%d",
			probesBeforeDup, probesAfterDup)
	}
}

// Round 2 P1-2: Icons whose AX identities resolve OR apps that launch for the first time DURING
// post-drag cooldown must NOT be stranded; cooldown expiry must re-evaluate and restore them all.
func TestRound2P1_2_AXAndLateAppInCooldownStillRestoreAfterCooldownExpiry(t *testing.T) {
	t.Run("AllAXResolvedDuringCooldown", func(t *testing.T) {
		items := make([]menubar.LiveMenuItem, 0, 16)
		hiddenKeys := make([]string, 0, 16)
		axResolved := make(map[uint32]menubar.AXIdentity, 16)
		for i := 0; i < 16; i++ {
			wid := uint32(8200 + i)
			bundle := fmt.Sprintf("com.r2ax.app%02d", i)
			hiddenKeys = append(hiddenKeys, bundle+"::Item-0::#0")
			items = append(items, menubar.LiveMenuItem{
				ID:            fmt.Sprintf("Control Center::Item-0::w%d", wid),
				IdentityKey:   fmt.Sprintf("Control Center::Item-0::#%d", i),
				Disambiguator: fmt.Sprintf("#%d", i),
				WindowID:      wid,
				OwnerPID:      100,
				Owner:         "Control Center",
				Title:         "Item-0",
				X:             1050 + i*26,
				Y:             0,
				Width:         24,
				Height:        33,
				OnScreen:      true,
			})
			axResolved[wid] = menubar.AXIdentity{PID: int32(500 + i), AppName: fmt.Sprintf("AXApp%02d", i), BundleID: bundle}
		}

		snap := menubar.LiveSnapshot{
			DisplayID: 1, ScreenCaptureAccess: true, AccessibilityTrusted: true,
			SeparatorFound: true, SeparatorWindowID: 9001, SeparatorX: 1000, SeparatorWidth: 26, SeparatorHeight: 33, SeparatorOnScreen: true,
			SpacerFound: true, SpacerWindowID: 9002, SpacerX: 984, SpacerWidth: 16, SpacerOrderValid: true,
			ScreenWidth: 1728, Items: items,
		}
		fb := newSmartMoveBackend(snap)
		p := menubar.NewWithBackend(plugin.HostCallbacks{}, true, fb)
		p.SetTimingForTests(time.Millisecond, 25*time.Millisecond, time.Millisecond, time.Millisecond)
		p.SetIdleTimingForTests(50*time.Millisecond, 40*time.Millisecond, 20*time.Millisecond, 0, 10*time.Millisecond)
		p.SetUserMoveCooldownForTests(160 * time.Millisecond)
		p.SetAppLaunchProbeDelaysForTests([]time.Duration{25 * time.Millisecond, 50 * time.Millisecond})
		defer func() { _ = p.Close() }()

		mc := config.DefaultMenuBarConfig()
		mc.HiddenItems = slices.Clone(hiddenKeys)
		raw, _ := json.Marshal(mc)
		_ = p.ApplyConfig(raw)
		_ = p.Activate()

		// Enter cooldown while ALL 16 items are still unresolved placeholders (0 pending intents!).
		p.HandleNativeEvent(menubar.NativeEvent{Type: "sys_drag_start", Source: "cmd_drag", DragSeq: 1, WindowID: 0})
		p.HandleNativeEvent(menubar.NativeEvent{Type: "sys_drag_end", Source: "cmd_drag", DragSeq: 1, WindowID: 0, DragMoved: false})

		// 30ms into cooldown, app_launch arrives and AX resolves all 16 items.
		time.Sleep(30 * time.Millisecond)
		fb.mu.Lock()
		fb.axMap = axResolved
		fb.mu.Unlock()
		p.HandleNativeEvent(menubar.NativeEvent{Type: "layout_changed", Source: "app_launch"})

		// Still inside 160ms cooldown: 0 moves allowed yet.
		time.Sleep(40 * time.Millisecond)
		fb.mu.Lock()
		movesInCooldown := fb.moveCalls
		fb.mu.Unlock()
		if movesInCooldown != 0 {
			t.Fatalf("Round 2 P1-2: expected 0 moves during cooldown, got %d", movesInCooldown)
		}

		// After cooldown expires, all 16 newly-matched items MUST automatically restore!
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			st := p.Status()
			if len(st.HiddenLiveItems()) == 16 && st.PendingReconcileCount == 0 {
				break
			}
			time.Sleep(15 * time.Millisecond)
		}
		st := p.Status()
		if len(st.HiddenLiveItems()) != 16 || st.PendingReconcileCount != 0 {
			t.Fatalf("Round 2 P1-2: items AX-resolved during cooldown were stranded: hidden=%d pending=%d unmatched=%d diag=%v",
				len(st.HiddenLiveItems()), st.PendingReconcileCount, len(st.UnmatchedConfigItems), st.ReconcileDiagnostics)
		}
	})

	t.Run("LateAppAppearsDuringCooldown", func(t *testing.T) {
		snap := menubar.LiveSnapshot{
			DisplayID: 1, ScreenCaptureAccess: true, AccessibilityTrusted: true,
			SeparatorFound: true, SeparatorWindowID: 9001, SeparatorX: 1000, SeparatorWidth: 26, SeparatorHeight: 33, SeparatorOnScreen: true,
			SpacerFound: true, SpacerWindowID: 9002, SpacerX: 984, SpacerWidth: 16, SpacerOrderValid: true,
			ScreenWidth: 1512, Items: []menubar.LiveMenuItem{},
		}
		fb := newSmartMoveBackend(snap)
		p := menubar.NewWithBackend(plugin.HostCallbacks{}, true, fb)
		p.SetTimingForTests(time.Millisecond, 25*time.Millisecond, time.Millisecond, time.Millisecond)
		p.SetIdleTimingForTests(50*time.Millisecond, 30*time.Millisecond, 20*time.Millisecond, 0, 10*time.Millisecond)
		p.SetUserMoveCooldownForTests(140 * time.Millisecond)
		p.SetAppLaunchProbeDelaysForTests([]time.Duration{20 * time.Millisecond})
		defer func() { _ = p.Close() }()

		mc := config.DefaultMenuBarConfig()
		mc.HiddenItems = []string{"com.r2.late::Item-0::#0"}
		raw, _ := json.Marshal(mc)
		_ = p.ApplyConfig(raw)
		_ = p.Activate()

		// Enter cooldown while app is not yet running (0 pending intents).
		p.HandleNativeEvent(menubar.NativeEvent{Type: "sys_drag_start", Source: "cmd_drag", DragSeq: 1, WindowID: 0})
		p.HandleNativeEvent(menubar.NativeEvent{Type: "sys_drag_end", Source: "cmd_drag", DragSeq: 1, WindowID: 0, DragMoved: false})

		// 25ms into cooldown, late app launches and registers its icon.
		time.Sleep(25 * time.Millisecond)
		fb.mu.Lock()
		fb.snap.Items = []menubar.LiveMenuItem{
			{ID: "late", IdentityKey: "com.r2.late::Item-0::#0", WindowID: 8301, OwnerPID: 100, BundleID: "com.r2.late", Owner: "LateApp", X: 1080, Y: 0, Width: 28, Height: 33, OnScreen: true},
		}
		fb.mu.Unlock()
		p.HandleNativeEvent(menubar.NativeEvent{Type: "layout_changed", Source: "app_launch"})

		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			st := p.Status()
			if len(st.HiddenLiveItems()) == 1 && st.PendingReconcileCount == 0 {
				break
			}
			time.Sleep(15 * time.Millisecond)
		}
		st := p.Status()
		if len(st.HiddenLiveItems()) != 1 || st.PendingReconcileCount != 0 {
			t.Fatalf("Round 2 P1-2: late app appearing during cooldown was stranded: hidden=%d pending=%d diag=%v",
				len(st.HiddenLiveItems()), st.PendingReconcileCount, st.ReconcileDiagnostics)
		}
	})
}

// Round 2 P1-3: A background app_launch follow-up firing during a direct Cmd+Drag save window
// MUST NOT bump/invalidate the drag persistence transaction or let post-cooldown reconcile pull
// the user's moved icon back to its old section.
func TestRound2P1_3_AppLaunchFollowupDuringDragSaveNeverCancelsValidDrag(t *testing.T) {
	snap := menubar.LiveSnapshot{
		DisplayID: 1, ScreenCaptureAccess: true, AccessibilityTrusted: true,
		SeparatorFound: true, SeparatorWindowID: 9001, SeparatorX: 1000, SeparatorWidth: 26, SeparatorHeight: 33, SeparatorOnScreen: true,
		SpacerFound: true, SpacerWindowID: 9002, SpacerX: 984, SpacerWidth: 16, SpacerOrderValid: true,
		ScreenWidth: 1512,
		Items: []menubar.LiveMenuItem{
			{ID: "appA", IdentityKey: "com.r2.appA::Item-0::#0", WindowID: 8401, OwnerPID: 100, BundleID: "com.r2.appA", Owner: "AppA", X: 1080, Y: 0, Width: 28, Height: 33, OnScreen: true},
		},
	}
	fb := newSmartMoveBackend(snap)
	p := menubar.NewWithBackend(plugin.HostCallbacks{}, true, fb)
	// Non-zero settle (15ms => 30ms post-release save window), non-zero debounce & cooldown.
	p.SetTimingForTests(15*time.Millisecond, 120*time.Millisecond, time.Millisecond, time.Millisecond)
	p.SetIdleTimingForTests(50*time.Millisecond, 40*time.Millisecond, 20*time.Millisecond, 0, 10*time.Millisecond)
	p.SetUserMoveCooldownForTests(120 * time.Millisecond)
	// Schedule app_launch follow-up to collide right in the middle of the sys_drag_end save window!
	p.SetAppLaunchProbeDelaysForTests([]time.Duration{45 * time.Millisecond, 90 * time.Millisecond})
	defer func() { _ = p.Close() }()

	var cfgWrites atomic.Int32
	persistedCh := make(chan config.MenuBarConfig, 4)
	p.SetConfigSyncListener(func(c config.MenuBarConfig) {
		cfgWrites.Add(1)
		select {
		case persistedCh <- c.Clone():
		default:
		}
	})

	mc := config.DefaultMenuBarConfig()
	mc.AlwaysVisible = []string{"com.r2.appA::Item-0::#0"}
	raw, _ := json.Marshal(mc)
	_ = p.ApplyConfig(raw)
	_ = p.Activate()

	// Fire app_launch first so its 45ms follow-up timer lands right inside sys_drag_end save.
	p.HandleNativeEvent(menubar.NativeEvent{Type: "layout_changed", Source: "app_launch"})
	time.Sleep(10 * time.Millisecond)

	// User Cmd-drags AppA (8401) from Visible -> Hidden.
	p.HandleNativeEvent(menubar.NativeEvent{Type: "sys_drag_start", Source: "cmd_drag", DragSeq: 1, WindowID: 8401})
	time.Sleep(20 * time.Millisecond)
	fb.mu.Lock()
	fb.snap.Items[0].X = 910 // moved into Hidden
	fb.mu.Unlock()
	p.HandleNativeEvent(menubar.NativeEvent{Type: "sys_drag_end", Source: "cmd_drag", DragSeq: 1, WindowID: 8401, DragMoved: true})

	select {
	case gotCfg := <-persistedCh:
		if !slices.Contains(gotCfg.HiddenItems, "com.r2.appA::Item-0::#0") ||
			slices.Contains(gotCfg.AlwaysVisible, "com.r2.appA::Item-0::#0") {
			t.Fatalf("Round 2 P1-3: expected AppA persisted into HiddenItems, got %+v", gotCfg)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("Round 2 P1-3: app_launch follow-up cancelled valid Cmd+Drag save (writes=%d diag=%v)",
			cfgWrites.Load(), p.Status().ReconcileDiagnostics)
	}

	// Wait past cooldown + debounce and confirm reconcile performs 0 reverse moves!
	time.Sleep(220 * time.Millisecond)
	fb.mu.Lock()
	reverseMoves := fb.moveCalls
	fb.mu.Unlock()
	if reverseMoves != 0 {
		t.Fatalf("Round 2 P1-3: expected 0 reverse reconcile moves after valid drag save, got %d", reverseMoves)
	}
	if len(p.Status().HiddenLiveItems()) != 1 || p.Status().PendingReconcileCount != 0 {
		t.Fatalf("Round 2 P1-3: AppA should stay in Hidden with 0 pending, got hidden=%d pending=%d",
			len(p.Status().HiddenLiveItems()), p.Status().PendingReconcileCount)
	}
}

// Round 2 P1-4: After ANY geometry-mutating SetMoveOverride (off-screen relief OR secondary
// anchor materialization), stability wait timeout / third-section inversion / probe error MUST
// abort fail-closed with ZERO physical move input (never falling back to stale pre-override snapshot).
func TestRound2P1_4_OverrideWaitFailureFailsClosedWithZeroPhysicalInput(t *testing.T) {
	t.Run("OffscreenReliefInvertsThirdSection", func(t *testing.T) {
		snap := menubar.LiveSnapshot{
			DisplayID: 1, ScreenCaptureAccess: true, AccessibilityTrusted: true,
			SeparatorFound: true, SeparatorWindowID: 9001, SeparatorX: 1000, SeparatorWidth: 26, SeparatorHeight: 33, SeparatorOnScreen: true,
			SpacerFound: true, SpacerWindowID: 9002, SpacerX: 984, SpacerWidth: 16, SpacerOnScreen: false, SpacerOrderValid: true, // off-screen spacer triggers off-screen relief!
			AlwaysHiddenSepFound: true, AlwaysHiddenSepWindowID: 9003, AlwaysHiddenSepX: 820, AlwaysHiddenSepWidth: 14,
			AlwaysHiddenSpacerFound: true, AlwaysHiddenSpacerWindowID: 9004, AlwaysHiddenSpacerX: 800, AlwaysHiddenSpacerWidth: 16,
			ScreenWidth: 1512,
			Items: []menubar.LiveMenuItem{
				{ID: "docker", IdentityKey: "com.docker.docker::Item-0::#0", WindowID: 8501, OwnerPID: 100, BundleID: "com.docker.docker", Owner: "Docker", X: 1100, Y: 0, Width: 30, Height: 33, OnScreen: true},
			},
		}
		fb := newSmartMoveBackend(snap)
		fb.onOverride = func(active, compactSep, anchorSpacer, anchorAHSpacer bool, s *menubar.LiveSnapshot) {
			if active && compactSep {
				// Simulate width change inverting 3rd-section anchor right of main separator!
				s.AlwaysHiddenSpacerX = 1040
			}
		}

		p := menubar.NewWithBackend(plugin.HostCallbacks{}, true, fb)
		p.SetTimingForTests(time.Millisecond, 15*time.Millisecond, time.Millisecond, time.Millisecond)
		defer func() { _ = p.Close() }()

		mc := config.DefaultMenuBarConfig()
		mc.AlwaysHiddenEnabled = true
		raw, _ := json.Marshal(mc)
		_ = p.ApplyConfig(raw)
		_ = p.Activate()

		_, err := p.ExecuteMoveIntent(menubar.MoveIntent{
			ItemKey:       "com.docker.docker::Item-0::#0",
			WindowID:      8501,
			TargetSection: menubar.SectionHidden,
			Source:        "drag",
		})
		if err == nil {
			t.Fatal("Round 2 P1-4: expected ExecuteMoveIntent to fail closed after off-screen override inverted 3rd anchor")
		}
		fb.mu.Lock()
		moves, drags, curX := fb.moveCalls, fb.dragCalls, fb.snap.Items[0].X
		fb.mu.Unlock()
		if moves != 0 || drags != 0 || curX != 1100 {
			t.Fatalf("Round 2 P1-4: MUST emit ZERO physical input after off-screen override wait failure, got moveCalls=%d dragCalls=%d curX=%d",
				moves, drags, curX)
		}
	})

	t.Run("SecondaryAnchorMaterializeInvertsThirdSection", func(t *testing.T) {
		snap := menubar.LiveSnapshot{
			DisplayID: 1, ScreenCaptureAccess: true, AccessibilityTrusted: true,
			SeparatorFound: true, SeparatorWindowID: 9001, SeparatorX: 1000, SeparatorWidth: 26, SeparatorHeight: 33, SeparatorOnScreen: true,
			SpacerFound: true, SpacerWindowID: 0, SpacerX: 984, SpacerWidth: 0, SpacerOnScreen: true, SpacerOrderValid: true, // triggers NeedsSpacerAnchor materialization
			AlwaysHiddenSepFound: true, AlwaysHiddenSepWindowID: 9003, AlwaysHiddenSepX: 820, AlwaysHiddenSepWidth: 14,
			AlwaysHiddenSpacerFound: true, AlwaysHiddenSpacerWindowID: 9004, AlwaysHiddenSpacerX: 800, AlwaysHiddenSpacerWidth: 16,
			ScreenWidth: 1512,
			Items: []menubar.LiveMenuItem{
				{ID: "docker", IdentityKey: "com.docker.docker::Item-0::#0", WindowID: 8502, OwnerPID: 100, BundleID: "com.docker.docker", Owner: "Docker", X: 1100, Y: 0, Width: 30, Height: 33, OnScreen: true},
			},
		}
		fb := newSmartMoveBackend(snap)
		fb.onOverride = func(active, compactSep, anchorSpacer, anchorAHSpacer bool, s *menubar.LiveSnapshot) {
			if active && anchorSpacer {
				s.SpacerWindowID = 9002
				s.SpacerWidth = 12
				// Materializing anchor causes 3rd-section spacer to invert right of main separator!
				s.AlwaysHiddenSpacerX = 1040
			}
		}

		p := menubar.NewWithBackend(plugin.HostCallbacks{}, true, fb)
		p.SetTimingForTests(time.Millisecond, 15*time.Millisecond, time.Millisecond, time.Millisecond)
		defer func() { _ = p.Close() }()

		mc := config.DefaultMenuBarConfig()
		mc.AlwaysHiddenEnabled = true
		raw, _ := json.Marshal(mc)
		_ = p.ApplyConfig(raw)
		_ = p.Activate()

		_, err := p.ExecuteMoveIntent(menubar.MoveIntent{
			ItemKey:       "com.docker.docker::Item-0::#0",
			WindowID:      8502,
			TargetSection: menubar.SectionHidden,
			Source:        "drag",
		})
		if err == nil {
			t.Fatal("Round 2 P1-4: expected ExecuteMoveIntent to fail closed after anchor materialization inverted 3rd anchor")
		}
		fb.mu.Lock()
		moves, drags, curX := fb.moveCalls, fb.dragCalls, fb.snap.Items[0].X
		fb.mu.Unlock()
		if moves != 0 || drags != 0 || curX != 1100 {
			t.Fatalf("Round 2 P1-4: MUST emit ZERO physical input after anchor materialization wait failure, got moveCalls=%d dragCalls=%d curX=%d",
				moves, drags, curX)
		}
	})
}
