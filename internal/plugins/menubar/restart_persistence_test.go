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
	overrideCalls int
	wakeCh        chan struct{}
}

func newSmartMoveBackend(snap menubar.LiveSnapshot) *smartMoveBackend {
	return &smartMoveBackend{
		snap:   snap,
		axMap:  make(map[uint32]menubar.AXIdentity),
		wakeCh: make(chan struct{}, 16),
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

	// Session 1: User directly Cmd-drags Docker into Hidden and WeChat back to Visible,
	// while an unresolved Control Center::Item-0::#2 also shifts across the boundary.
	fb1 := newSmartMoveBackend(baseSnap)
	p1 := menubar.NewWithBackend(plugin.HostCallbacks{}, true, fb1)
	p1.SetTimingForTests(time.Millisecond, 20*time.Millisecond, time.Millisecond, time.Millisecond)

	var persistedCfg config.MenuBarConfig
	var persistedCh = make(chan config.MenuBarConfig, 4)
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

	p1.HandleNativeEvent(menubar.NativeEvent{Type: "sys_drag_start", Source: "cmd_drag"})
	// Simulate physical positions after direct macOS Cmd+Drag.
	fb1.mu.Lock()
	fb1.snap.Items[0].X = 1090 // WeChat dragged Hidden -> Visible
	fb1.snap.Items[1].X = 910  // Docker dragged Visible -> Hidden
	fb1.snap.Items[2].X = 870  // Unstable Control Center::Item-0::#2 crossed -> MUST NOT persist!
	fb1.mu.Unlock()
	p1.HandleNativeEvent(menubar.NativeEvent{Type: "sys_drag_end", Source: "cmd_drag"})

	select {
	case persistedCfg = <-persistedCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for direct Cmd+Drag config persistence")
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
