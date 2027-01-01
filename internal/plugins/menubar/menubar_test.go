package menubar_test

import (
	"encoding/json"
	"errors"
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

type fakeBackend struct {
	mu           sync.Mutex
	snap         menubar.LiveSnapshot
	probeErr     error
	axIdentities map[uint32]menubar.AXIdentity
	icons        map[uint32]menubar.CapturedIcon
	ctrlCalls    []menubar.ControllerState
	dragCalls    []dragCall
	clickCalls   []clickCall
	captureCalls [][]uint32
	clearCacheN  int
	onDrag       func(attempt int, call dragCall, snap *menubar.LiveSnapshot) error
	onProbe      func()
	mouseInBar   bool
	userIdleMs   int
	dragAttempt  int
	eventCh      chan menubar.NativeEvent
	wakeCh       chan struct{}
}

type dragCall struct {
	fromX, fromY, toX, toY, steps int
}

type clickCall struct {
	x, y int
}

func newFakeBackend(snap menubar.LiveSnapshot) *fakeBackend {
	return &fakeBackend{
		snap:         snap,
		axIdentities: make(map[uint32]menubar.AXIdentity),
		icons:        make(map[uint32]menubar.CapturedIcon),
		userIdleMs:   5000,
		eventCh:      make(chan menubar.NativeEvent, 32),
		wakeCh:       make(chan struct{}, 8),
	}
}

func (m *fakeBackend) SetController(state menubar.ControllerState) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.ctrlCalls = append(m.ctrlCalls, state)
	if !state.Enabled {
		m.snap.SeparatorFound = false
		m.snap.SpacerFound = false
		m.snap.AlwaysHiddenSepFound = false
		m.snap.AlwaysHiddenSpacerFound = false
		return nil
	}
	wasCollapsed := m.snap.SpacerWidth > 100
	if state.HiddenCollapsed {
		if !wasCollapsed && m.snap.SpacerFound {
			prevSpacerX := m.snap.SpacerX
			for i := range m.snap.Items {
				if m.snap.Items[i].X+m.snap.Items[i].Width/2 < prevSpacerX {
					m.snap.Items[i].X -= 5000
					m.snap.Items[i].OnScreen = false
				}
			}
			if m.snap.AlwaysHiddenSepFound && m.snap.AlwaysHiddenSepX <= prevSpacerX+2 {
				m.snap.AlwaysHiddenSepX -= 5000
			}
			if m.snap.AlwaysHiddenSpacerFound && m.snap.AlwaysHiddenSpacerX <= prevSpacerX+2 {
				m.snap.AlwaysHiddenSpacerX -= 5000
			}
		}
		m.snap.SpacerWidth = 5000
		if m.snap.SeparatorFound {
			m.snap.SpacerX = m.snap.SeparatorX - 5000
		}
	} else {
		if wasCollapsed && m.snap.SpacerFound {
			prevSpacerX := m.snap.SpacerX
			for i := range m.snap.Items {
				if m.snap.Items[i].X+m.snap.Items[i].Width/2 < prevSpacerX {
					m.snap.Items[i].X += 5000
					m.snap.Items[i].OnScreen = true
				}
			}
			if m.snap.AlwaysHiddenSepFound && m.snap.AlwaysHiddenSepX <= prevSpacerX+2 {
				m.snap.AlwaysHiddenSepX += 5000
			}
			if m.snap.AlwaysHiddenSpacerFound && m.snap.AlwaysHiddenSpacerX <= prevSpacerX+2 {
				m.snap.AlwaysHiddenSpacerX += 5000
			}
		}
		m.snap.SpacerWidth = 16
		if m.snap.SeparatorFound {
			m.snap.SpacerX = m.snap.SeparatorX - 16
		}
	}
	if m.snap.AlwaysHiddenSpacerFound {
		if state.AlwaysHiddenCollapsed {
			m.snap.AlwaysHiddenSpacerWidth = 5000
		} else {
			m.snap.AlwaysHiddenSpacerWidth = 16
		}
	}
	return nil
}

func (m *fakeBackend) ProbeGeometry() (menubar.LiveSnapshot, error) {
	m.mu.Lock()
	cb := m.onProbe
	m.mu.Unlock()
	if cb != nil {
		cb()
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.probeErr != nil {
		return menubar.LiveSnapshot{}, m.probeErr
	}
	cp := m.snap
	cp.Items = slices.Clone(m.snap.Items)
	cp.ConflictManagers = slices.Clone(m.snap.ConflictManagers)
	return cp, nil
}

func (m *fakeBackend) ResolveAXIdentities(_ int) (map[uint32]menubar.AXIdentity, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make(map[uint32]menubar.AXIdentity, len(m.axIdentities))
	for k, v := range m.axIdentities {
		out[k] = v
	}
	return out, nil
}

func (m *fakeBackend) CaptureIcons(windowIDs []uint32) (menubar.IconCaptureResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.captureCalls = append(m.captureCalls, slices.Clone(windowIDs))
	res := menubar.IconCaptureResult{
		ScreenCaptureAccess: m.snap.ScreenCaptureAccess,
		Icons:               make(map[uint32]menubar.CapturedIcon),
	}
	for _, wid := range windowIDs {
		if ic, ok := m.icons[wid]; ok {
			res.Icons[wid] = ic
		}
	}
	return res, nil
}

func (m *fakeBackend) ClearIconCache() {
	m.mu.Lock()
	m.clearCacheN++
	m.mu.Unlock()
}

func (m *fakeBackend) CmdDrag(fromX, fromY, toX, toY, steps int) error {
	m.mu.Lock()
	m.dragAttempt++
	attempt := m.dragAttempt
	call := dragCall{fromX, fromY, toX, toY, steps}
	m.dragCalls = append(m.dragCalls, call)
	cb := m.onDrag
	var err error
	if cb != nil {
		err = cb(attempt, call, &m.snap)
	}
	m.mu.Unlock()
	return err
}

func (m *fakeBackend) ClickAt(x, y int) error {
	m.mu.Lock()
	m.clickCalls = append(m.clickCalls, clickCall{x, y})
	m.mu.Unlock()
	return nil
}

func (m *fakeBackend) IsMouseInBar() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.mouseInBar
}

func (m *fakeBackend) UserIdleMs() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.userIdleMs
}

func (m *fakeBackend) WaitEvent(timeoutMs int) (menubar.NativeEvent, bool) {
	select {
	case ev := <-m.eventCh:
		return ev, true
	case <-m.wakeCh:
		return menubar.NativeEvent{}, false
	case <-time.After(time.Duration(max(5, timeoutMs)) * time.Millisecond):
		return menubar.NativeEvent{}, false
	}
}

func (m *fakeBackend) WakeEvents() {
	select {
	case m.wakeCh <- struct{}{}:
	default:
	}
}

func TestThreeZoneClassifyAndMoveIntentPlans(t *testing.T) {
	snap := menubar.LiveSnapshot{
		DisplayID:               1,
		SeparatorFound:          true,
		SeparatorX:              1000,
		SeparatorY:              0,
		SeparatorWidth:          26,
		SeparatorHeight:         33,
		SeparatorOnScreen:       true,
		SpacerFound:             true,
		SpacerX:                 984,
		SpacerWidth:             16,
		SpacerOrderValid:        true,
		AlwaysHiddenSepFound:    true,
		AlwaysHiddenSepX:        760,
		AlwaysHiddenSepWidth:    16,
		AlwaysHiddenSpacerFound: true,
		AlwaysHiddenSpacerX:     744,
		AlwaysHiddenSpacerWidth: 16,
		ScreenWidth:             1512,
		NotchLeftX:              650,
		NotchRightX:             830,
		Items: []menubar.LiveMenuItem{
			{ID: "ah1", IdentityKey: "com.a.tool::Item-0::#0", WindowID: 10, Owner: "DeepTool", X: 600, Y: 0, Width: 30, Height: 33, OnScreen: true},
			{ID: "h1", IdentityKey: "com.b.app::Item-0::#0", WindowID: 11, Owner: "Docker", X: 900, Y: 0, Width: 36, Height: 33, OnScreen: true},
			{ID: "v1", IdentityKey: "com.c.app::Item-0::#0", WindowID: 12, Owner: "Raycast", X: 1060, Y: 0, Width: 30, Height: 33, OnScreen: true},
			{ID: "v2", IdentityKey: "com.d.app::Item-0::#0", WindowID: 13, Owner: "Wi-Fi", X: 1120, Y: 0, Width: 30, Height: 33, OnScreen: true},
		},
	}

	if got := menubar.ClassifyZone(615, snap, true); got != string(menubar.SectionAlwaysHidden) {
		t.Fatalf("left of always-hidden spacer got %q, want always_hidden", got)
	}
	if got := menubar.ClassifyZone(918, snap, true); got != string(menubar.SectionHidden) {
		t.Fatalf("between always-hidden and hidden spacer got %q, want hidden", got)
	}
	if got := menubar.ClassifyZone(1075, snap, true); got != string(menubar.SectionVisible) {
		t.Fatalf("right of separator got %q, want visible", got)
	}

	// Intra-section reorder: move Wi-Fi (v2) BEFORE Raycast (v1).
	plan, err := menubar.ComputeMoveIntentPlan(snap.Items[3], menubar.MoveIntent{
		ItemKey:       snap.Items[3].IdentityKey,
		TargetSection: menubar.SectionVisible,
		AnchorKey:     snap.Items[2].IdentityKey,
		InsertBefore:  true,
	}, snap, false)
	if err != nil {
		t.Fatalf("intra-section ComputeMoveIntentPlan: %v", err)
	}
	if plan.ToX >= snap.Items[2].X {
		t.Fatalf("expected ToX (%d) strictly left of anchor X (%d)", plan.ToX, snap.Items[2].X)
	}

	// Notch exclusion: dropping into Hidden when NotchRightX=830 must NEVER land inside [650..830].
	toHiddenPlan, err := menubar.ComputeMoveIntentPlan(snap.Items[2], menubar.MoveIntent{
		ItemKey:       snap.Items[2].IdentityKey,
		TargetSection: menubar.SectionHidden,
	}, snap, false)
	if err != nil {
		t.Fatalf("toHidden ComputeMoveIntentPlan: %v", err)
	}
	if toHiddenPlan.ToX >= snap.NotchLeftX && toHiddenPlan.ToX <= snap.NotchRightX {
		t.Fatalf("ToX %d fell inside notch exclusion zone [%d..%d]", toHiddenPlan.ToX, snap.NotchLeftX, snap.NotchRightX)
	}
}

func TestDualManagerConflictReadOnlyProtection(t *testing.T) {
	// Simulate Ice running alongside Tuck with an external wide spacer.
	snap := menubar.LiveSnapshot{
		DisplayID:            1,
		ScreenCaptureAccess:  true,
		AccessibilityTrusted: true,
		ConflictLevel:        "confirmed",
		ConflictDetected:     true,
		ConflictManagers:     []string{"Ice"},
		ExternalSpacerCount:  1,
		SeparatorFound:       false,
		SeparatorOnScreen:    false,
		NotchRightX:          825,
		Items: []menubar.LiveMenuItem{
			{ID: "docker", IdentityKey: "com.docker::Item-0::#0", WindowID: 101, Owner: "Docker", X: 1080, Y: 0, Width: 36, Height: 33, OnScreen: true},
		},
	}
	fb := newFakeBackend(snap)
	p := menubar.NewWithBackend(plugin.HostCallbacks{}, true, fb)
	p.SetTimingForTests(time.Millisecond, 5*time.Millisecond, time.Millisecond, time.Millisecond)
	defer func() { _ = p.Close() }()

	if err := p.Activate(); err != nil {
		t.Fatalf("Activate: %v", err)
	}
	st := p.Status()
	if !st.ReadOnlyConflict || st.Health != menubar.HealthManagerConflict {
		t.Fatalf("expected ReadOnlyConflict + HealthManagerConflict, got readOnly=%v health=%q msg=%q", st.ReadOnlyConflict, st.Health, st.HealthMessage)
	}
	if strings.Contains(st.HealthMessage, "刘海") {
		t.Fatalf("must NOT falsely blame notch when external manager conflict is confirmed: %q", st.HealthMessage)
	}
	// Tuck must NOT have mounted an active spacer when Ice conflict is confirmed!
	for _, c := range fb.ctrlCalls {
		if c.Enabled {
			t.Fatalf("must NOT mount Tuck spacers during confirmed external manager conflict: %+v", c)
		}
	}
	// Move intents must fail closed with 0 drags.
	if _, err := p.ExecuteMoveIntent(menubar.MoveIntent{ItemKey: "com.docker::Item-0::#0", TargetSection: menubar.SectionHidden}); err == nil {
		t.Fatalf("expected move to be rejected in conflict read-only mode")
	}
	if len(fb.dragCalls) != 0 {
		t.Fatalf("expected 0 CmdDrag calls in read-only conflict mode, got %d", len(fb.dragCalls))
	}
}

func TestHealthStatesBridgeErrorEntryOffScreenNoData(t *testing.T) {
	// 1. Bridge load failure -> HealthBridgeError
	fbErr := newFakeBackend(menubar.LiveSnapshot{})
	fbErr.probeErr = errors.New("dlopen libtuck_sys.dylib failed")
	pErr := menubar.NewWithBackend(plugin.HostCallbacks{}, false, fbErr)
	defer func() { _ = pErr.Close() }()
	_ = pErr.Activate()
	if st := pErr.Status(); st.Health != menubar.HealthBridgeError || st.BridgeError == "" {
		t.Fatalf("expected HealthBridgeError, got %q err=%q", st.Health, st.BridgeError)
	}

	// 2. Entry off-screen (tray invisible, not fullscreen, not auto-hide) -> HealthEntryOffScreen
	fbOff := newFakeBackend(menubar.LiveSnapshot{
		AccessibilityTrusted: true,
		SeparatorFound:       true,
		SeparatorOnScreen:    false,
		NotchRightX:          820,
		Items:                []menubar.LiveMenuItem{{ID: "a", WindowID: 1, Owner: "A", X: 1000, Width: 30, OnScreen: true}},
	})
	pOff := menubar.NewWithBackend(plugin.HostCallbacks{}, false, fbOff)
	defer func() { _ = pOff.Close() }()
	_ = pOff.Activate()
	pOff.SetTrayVisibility(false, false)
	if st := pOff.Status(); st.Health != menubar.HealthEntryOffScreen {
		t.Fatalf("expected HealthEntryOffScreen, got %q", st.Health)
	}

	// 3. No data -> HealthNoData (and 0 fabricated fake items!)
	fbEmpty := newFakeBackend(menubar.LiveSnapshot{
		AccessibilityTrusted: true,
		SeparatorFound:       true,
		SeparatorOnScreen:    true,
		Items:                nil,
	})
	pEmpty := menubar.NewWithBackend(plugin.HostCallbacks{}, false, fbEmpty)
	defer func() { _ = pEmpty.Close() }()
	_ = pEmpty.Activate()
	if st := pEmpty.Status(); st.Health != menubar.HealthNoData || len(st.LiveItems) != 0 {
		t.Fatalf("expected HealthNoData with 0 real items, got health=%q items=%d", st.Health, len(st.LiveItems))
	}
}

func TestControlCenterAXCacheStaleSnapshotAndZeroBackgroundPixels(t *testing.T) {
	snap := menubar.LiveSnapshot{
		DisplayID:            1,
		ScreenCaptureAccess:  true,
		AccessibilityTrusted: true,
		SeparatorFound:       true,
		SeparatorX:           950,
		SeparatorWidth:       26,
		SeparatorOnScreen:    true,
		SpacerFound:          true,
		SpacerX:              934,
		SpacerWidth:          16,
		SpacerOrderValid:     true,
		Items: []menubar.LiveMenuItem{
			{ID: "cc::w201", IdentityKey: "Control Center::Item-0::#0", WindowID: 201, Owner: "Control Center", X: 1020, Width: 32, Height: 30, OnScreen: true},
		},
	}
	fb := newFakeBackend(snap)
	fb.axIdentities[201] = menubar.AXIdentity{PID: 555, AppName: "Raycast", BundleID: "com.raycast.macos", Title: "3"}
	fb.icons[201] = menubar.CapturedIcon{PNGData: []byte{0x89, 0x50, 0x4E, 0x47}, HasRealPixels: true, Source: "live"}

	p := menubar.NewWithBackend(plugin.HostCallbacks{}, false, fb)
	defer func() { _ = p.Close() }()

	// Preview hidden by default -> Activate must perform ZERO pixel captures!
	_ = p.Activate()
	time.Sleep(40 * time.Millisecond)

	fb.mu.Lock()
	capCountWhileHidden := len(fb.captureCalls)
	fb.mu.Unlock()
	if capCountWhileHidden != 0 {
		t.Fatalf("expected 0 background pixel captures while preview & Tuck Bar hidden, got %d", capCountWhileHidden)
	}

	// Async AX resolution should have resolved Control Center hosted item to Raycast + badge "3".
	st := p.Status()
	if len(st.LiveItems) != 1 || st.LiveItems[0].AppName != "Raycast" || st.LiveItems[0].BundleID != "com.raycast.macos" || st.LiveItems[0].Badge != "3" {
		t.Fatalf("expected async AX to resolve Control Center hosted item, got %+v", st.LiveItems)
	}

	// Late-arriving stale snapshot (older generation) MUST be rejected and never overwrite current layout.
	staleSnap := snap
	staleSnap.Items = []menubar.LiveMenuItem{{ID: "stale", WindowID: 999, Owner: "StaleOld", X: 800, Width: 20}}
	curGen := p.Status().Generation
	if applied := p.ApplyExternalSnapshotForTest(staleSnap, curGen-1); applied {
		t.Fatalf("expected stale snapshot (gen %d < cur %d) to be dropped", curGen-1, curGen)
	}
	if p.Status().LiveItems[0].WindowID != 201 || p.Status().Metrics.StaleSnapshotsDropped == 0 {
		t.Fatalf("stale snapshot corrupted live items or dropped counter not incremented: %+v", p.Status())
	}

	// Opening preview triggers on-demand pixel capture!
	p.SetPreviewVisible(true)
	time.Sleep(40 * time.Millisecond)
	fb.mu.Lock()
	capCountWhenVisible := len(fb.captureCalls)
	fb.mu.Unlock()
	if capCountWhenVisible == 0 {
		t.Fatalf("expected on-demand pixel capture once preview became visible")
	}
	if !p.Status().LiveItems[0].HasRealPixels || len(p.Status().LiveItems[0].PNGData) == 0 {
		t.Fatalf("expected captured icon pixels on live item: %+v", p.Status().LiveItems[0])
	}

	// Screen Recording revocation clears pixel cache immediately.
	fb.mu.Lock()
	fb.snap.ScreenCaptureAccess = false
	fb.mu.Unlock()
	p.RefreshGeometry(0)
	time.Sleep(25 * time.Millisecond)
	fb.mu.Lock()
	cleared := fb.clearCacheN
	fb.mu.Unlock()
	if cleared == 0 {
		t.Fatalf("expected ClearIconCache to be invoked when Screen Recording is revoked")
	}
}

func TestAmbiguousDuplicateRefusedAndStrictVerification(t *testing.T) {
	// Two identical duplicate items without distinct WindowID/IdentityKey must NOT be guessed.
	snap := menubar.LiveSnapshot{
		DisplayID:            1,
		ScreenCaptureAccess:  true,
		AccessibilityTrusted: true,
		SeparatorFound:       true,
		SeparatorX:           950,
		SeparatorY:           0,
		SeparatorWidth:       26,
		SeparatorHeight:      33,
		SeparatorOnScreen:    true,
		SpacerFound:          true,
		SpacerX:              934,
		SpacerWidth:          16,
		SpacerOrderValid:     true,
		ScreenWidth:          1470,
		Items: []menubar.LiveMenuItem{
			{ID: "dup", IdentityKey: "com.dup::Item-0", WindowID: 301, BundleID: "com.dup", Owner: "DupApp", X: 1020, Width: 30, Height: 33, OnScreen: true},
			{ID: "dup", IdentityKey: "com.dup::Item-0", WindowID: 302, BundleID: "com.dup", Owner: "DupApp", X: 1060, Width: 30, Height: 33, OnScreen: true},
		},
	}
	fb := newFakeBackend(snap)
	p := menubar.NewWithBackend(plugin.HostCallbacks{}, true, fb)
	p.SetTimingForTests(time.Millisecond, 5*time.Millisecond, time.Millisecond, time.Millisecond)
	defer func() { _ = p.Close() }()
	_ = p.Activate()

	if _, err := p.ExecuteMoveIntent(menubar.MoveIntent{ItemKey: "com.dup::Item-0", TargetSection: menubar.SectionHidden}); err == nil {
		t.Fatalf("expected ambiguous duplicate identity move to fail closed")
	}
	if len(fb.dragCalls) != 0 {
		t.Fatalf("expected 0 drag calls on ambiguous duplicate")
	}

	// VerifyMoveResult must refuse onScreen fallback when afterSnap loses separator!
	before := snap
	afterNoSep := snap
	afterNoSep.SeparatorFound = false
	afterNoSep.Items = []menubar.LiveMenuItem{
		{ID: "x", IdentityKey: "com.x::Item-0::#0", WindowID: 401, Owner: "X", X: -100, Width: 30, OnScreen: false},
	}
	if _, ok, _ := menubar.VerifyMoveResult(afterNoSep.Items[0], menubar.MoveIntent{
		ItemKey:       "com.x::Item-0::#0",
		TargetSection: menubar.SectionHidden,
	}, before, afterNoSep); ok {
		t.Fatalf("VerifyMoveResult must NEVER trust onScreen fallback when separator is missing")
	}
}

func TestDeactivateMidMovePreventsSpacerResurrectionAndUserCancelAborts(t *testing.T) {
	baseSnap := menubar.LiveSnapshot{
		DisplayID:            1,
		ScreenCaptureAccess:  true,
		AccessibilityTrusted: true,
		SeparatorFound:       true,
		SeparatorX:           950,
		SeparatorY:           0,
		SeparatorWidth:       26,
		SeparatorHeight:      33,
		SeparatorOnScreen:    true,
		SpacerFound:          true,
		SpacerX:              934,
		SpacerWidth:          16,
		SpacerOrderValid:     true,
		ScreenWidth:          1470,
		Items: []menubar.LiveMenuItem{
			{ID: "docker", IdentityKey: "com.docker::Item-0::#0", WindowID: 101, Owner: "Docker", X: 1050, Width: 40, Height: 33, OnScreen: true},
		},
	}

	// 1. User intervenes during drag -> immediately aborts without retry!
	fbUser := newFakeBackend(baseSnap)
	fbUser.onDrag = func(_ int, _ dragCall, _ *menubar.LiveSnapshot) error {
		return errors.New("user_intervened")
	}
	pUser := menubar.NewWithBackend(plugin.HostCallbacks{}, true, fbUser)
	pUser.SetTimingForTests(time.Millisecond, 5*time.Millisecond, time.Millisecond, time.Millisecond)
	defer func() { _ = pUser.Close() }()
	_ = pUser.Activate()

	if _, err := pUser.ExecuteMoveIntent(menubar.MoveIntent{ItemKey: "com.docker::Item-0::#0", TargetSection: menubar.SectionHidden}); err == nil {
		t.Fatalf("expected error on user intervention")
	}
	if len(fbUser.dragCalls) != 1 || pUser.Status().Metrics.MoveUserCancelled != 1 {
		t.Fatalf("expected exactly 1 drag attempt and MoveUserCancelled=1, calls=%d cancelled=%d",
			len(fbUser.dragCalls), pUser.Status().Metrics.MoveUserCancelled)
	}

	// 2. Deactivate mid-move -> must NEVER re-enable spacer after Deactivate!
	fbDeact := newFakeBackend(baseSnap)
	pDeact := menubar.NewWithBackend(plugin.HostCallbacks{}, true, fbDeact)
	pDeact.SetTimingForTests(time.Millisecond, 5*time.Millisecond, 30*time.Millisecond, time.Millisecond)
	defer func() { _ = pDeact.Close() }()
	_ = pDeact.Activate()

	fbDeact.onDrag = func(_ int, _ dragCall, _ *menubar.LiveSnapshot) error {
		// Simulate user disabling MenuBar module while drag is in flight!
		go func() { _ = pDeact.Deactivate() }()
		time.Sleep(10 * time.Millisecond)
		return nil
	}
	_, _ = pDeact.ExecuteMoveIntent(menubar.MoveIntent{ItemKey: "com.docker::Item-0::#0", TargetSection: menubar.SectionHidden})
	time.Sleep(20 * time.Millisecond)

	fbDeact.mu.Lock()
	calls := slices.Clone(fbDeact.ctrlCalls)
	fbDeact.mu.Unlock()
	if len(calls) == 0 || calls[len(calls)-1].Enabled {
		t.Fatalf("last SetController call after mid-move Deactivate MUST be Enabled=false, got calls=%+v", calls)
	}
}

func TestTuckBarTemporaryRevealClickAndSystemDragMarkers(t *testing.T) {
	snap := menubar.LiveSnapshot{
		DisplayID:            1,
		ScreenCaptureAccess:  false, // Also verifies graceful operation without Screen Recording!
		AccessibilityTrusted: true,
		SeparatorFound:       true,
		SeparatorX:           950,
		SeparatorY:           0,
		SeparatorWidth:       26,
		SeparatorHeight:      33,
		SeparatorOnScreen:    true,
		SpacerFound:          true,
		SpacerX:              -4050,
		SpacerWidth:          5000,
		SpacerOrderValid:     true,
		ScreenWidth:          1470,
		Items: []menubar.LiveMenuItem{
			{ID: "wechat", IdentityKey: "com.tencent.xinWeChat::Item-0::#0", WindowID: 501, Owner: "微信", X: -4120, Y: 0, Width: 32, Height: 33, OnScreen: false},
			{ID: "wifi", IdentityKey: "com.apple.wifi::WiFi::#0", WindowID: 502, Owner: "Wi-Fi", X: 1120, Y: 0, Width: 30, Height: 33, OnScreen: true},
		},
	}
	fb := newFakeBackend(snap)
	p := menubar.NewWithBackend(plugin.HostCallbacks{}, true, fb)
	p.SetTimingForTests(time.Millisecond, 5*time.Millisecond, time.Millisecond, time.Millisecond)
	defer func() { _ = p.Close() }()
	_ = p.Activate()

	// Toggle event in default tuck_bar mode opens Tuck Bar while keeping original bar collapsed!
	p.HandleNativeEvent(menubar.NativeEvent{Type: "toggle", AnchorX: 963, AnchorY: 33, DisplayID: 1})
	st := p.Status()
	if !st.TuckBar.Open || len(st.TuckBar.Items) != 1 || st.TuckBar.Items[0].Owner != "微信" {
		t.Fatalf("expected Tuck Bar open with hidden WeChat item, got %+v", st.TuckBar)
	}

	// Clicking item in Tuck Bar temporarily expands, clicks real coordinates, and closes Tuck Bar!
	if err := p.TriggerTuckBarItem("com.tencent.xinWeChat::Item-0::#0"); err != nil {
		t.Fatalf("TriggerTuckBarItem failed: %v", err)
	}
	fb.mu.Lock()
	clicks := slices.Clone(fb.clickCalls)
	fb.mu.Unlock()
	if len(clicks) != 1 || clicks[0].x <= 0 {
		t.Fatalf("expected 1 ClickAt on temporarily revealed on-screen item, got %+v", clicks)
	}
	if p.Status().TuckBar.Open {
		t.Fatalf("expected Tuck Bar closed after triggering item")
	}

	if !p.Status().TemporaryReveal {
		t.Fatal("the whale should stay expanded until the temporary reveal is restored")
	}

	// System Cmd+Drag start expands with drag markers, end clears markers.
	p.HandleNativeEvent(menubar.NativeEvent{Type: "sys_drag_start"})
	if !p.Status().SystemDragActive {
		t.Fatalf("expected SystemDragActive=true on sys_drag_start")
	}
	fb.mu.Lock()
	lastStart := fb.ctrlCalls[len(fb.ctrlCalls)-1]
	fb.mu.Unlock()
	if !lastStart.ShowDragMarkers || lastStart.HiddenCollapsed {
		t.Fatalf("expected ShowDragMarkers=true and HiddenCollapsed=false on sys_drag_start, got %+v", lastStart)
	}

	p.HandleNativeEvent(menubar.NativeEvent{Type: "sys_drag_end"})
	if p.Status().SystemDragActive || p.Status().TemporaryReveal {
		t.Fatal("drag markers and the temporary reveal should clear after sys_drag_end")
	}
}

func TestThreeZoneConfigMoveAndMigration(t *testing.T) {
	cfg := config.DefaultMenuBarConfig()
	if cfg.ExpandMode != "tuck_bar" || !cfg.AlwaysHiddenEnabled {
		t.Fatalf("unexpected defaults: expandMode=%q alwaysHidden=%v", cfg.ExpandMode, cfg.AlwaysHiddenEnabled)
	}
	if len(cfg.AlwaysVisible) != 0 || len(cfg.HiddenItems) != 0 || len(cfg.AlwaysHiddenItems) != 0 {
		t.Fatalf("default config must not contain fabricated fake sample items: %+v", cfg)
	}

	cfg = menubar.MoveItemToSection(cfg, "Raycast", menubar.SectionVisible, "", false)
	cfg = menubar.MoveItemToSection(cfg, "Docker", menubar.SectionHidden, "", false)
	cfg = menubar.MoveItemToSection(cfg, "LegacyAgent", menubar.SectionAlwaysHidden, "", false)
	if !slices.Contains(cfg.AlwaysVisible, "Raycast") ||
		!slices.Contains(cfg.HiddenItems, "Docker") ||
		!slices.Contains(cfg.AlwaysHiddenItems, "LegacyAgent") {
		t.Fatalf("three-zone MoveItemToSection mismatch: %+v", cfg)
	}

	// Moving LegacyAgent to Hidden before Docker preserves exact order.
	cfg = menubar.MoveItemToSection(cfg, "LegacyAgent", menubar.SectionHidden, "Docker", true)
	if len(cfg.AlwaysHiddenItems) != 0 || len(cfg.HiddenItems) != 2 || cfg.HiddenItems[0] != "LegacyAgent" || cfg.HiddenItems[1] != "Docker" {
		t.Fatalf("expected [LegacyAgent, Docker] in HiddenItems, got hid=%v ah=%v", cfg.HiddenItems, cfg.AlwaysHiddenItems)
	}
}

func TestSavedHiddenConfigAutoReconcileAndAccessibilityRecovery(t *testing.T) {
	snap := menubar.LiveSnapshot{
		DisplayID:            1,
		ScreenCaptureAccess:  false,
		AccessibilityTrusted: false,
		SeparatorFound:       true,
		SeparatorX:           1000,
		SeparatorY:           0,
		SeparatorWidth:       26,
		SeparatorHeight:      33,
		SeparatorOnScreen:    true,
		SpacerFound:          true,
		SpacerX:              984,
		SpacerWidth:          16,
		SpacerOrderValid:     true,
		ScreenWidth:          1512,
		Items: []menubar.LiveMenuItem{
			{ID: "docker", IdentityKey: "com.docker.docker::Item-0::#0", WindowID: 501, BundleID: "com.docker.docker", Owner: "Docker Desktop", X: 1060, Y: 0, Width: 34, Height: 33, OnScreen: true},
			{ID: "lark", IdentityKey: "com.electron.lark::Item-0::#0", WindowID: 502, BundleID: "com.electron.lark", Owner: "Lark", X: 1110, Y: 0, Width: 30, Height: 33, OnScreen: true},
			{ID: "wifi", IdentityKey: "com.apple.wifi::WiFi::#0", WindowID: 503, BundleID: "com.apple.wifi", Owner: "Wi-Fi", X: 1160, Y: 0, Width: 30, Height: 33, OnScreen: true, Immovable: true},
		},
	}
	fb := newFakeBackend(snap)
	fb.onDrag = func(_ int, call dragCall, s *menubar.LiveSnapshot) error {
		for i := range s.Items {
			cx := s.Items[i].X + s.Items[i].Width/2
			if cx >= call.fromX-20 && cx <= call.fromX+20 {
				s.Items[i].X = call.toX - s.Items[i].Width/2
				break
			}
		}
		return nil
	}

	p := menubar.NewWithBackend(plugin.HostCallbacks{}, true, fb)
	p.SetTimingForTests(time.Millisecond, 5*time.Millisecond, time.Millisecond, time.Millisecond)
	defer func() { _ = p.Close() }()

	mc := config.DefaultMenuBarConfig()
	mc.HiddenItems = []string{"Docker", "飞书"}
	raw, _ := json.Marshal(mc)
	if err := p.ApplyConfig(raw); err != nil {
		t.Fatalf("ApplyConfig: %v", err)
	}
	if err := p.Activate(); err != nil {
		t.Fatalf("Activate: %v", err)
	}

	// While Accessibility is denied, report clear pending reconciliation status and perform 0 drags.
	st := p.Status()
	if st.Health != menubar.HealthNoPermission {
		t.Fatalf("expected HealthNoPermission while Accessibility denied, got %q", st.Health)
	}
	if st.PendingReconcileCount != 2 {
		t.Fatalf("expected PendingReconcileCount == 2 (Docker + 飞书/Lark), got %d (%v)", st.PendingReconcileCount, st.PendingReconcileItems)
	}
	if !strings.Contains(st.HealthMessage, "2 个隐藏项") {
		t.Fatalf("expected HealthMessage to mention pending hidden items, got %q", st.HealthMessage)
	}
	fb.mu.Lock()
	dragsBefore := len(fb.dragCalls)
	fb.mu.Unlock()
	if dragsBefore != 0 {
		t.Fatalf("expected 0 drags before Accessibility is granted, got %d", dragsBefore)
	}

	// Grant Accessibility WITHOUT restarting process -> NotifyAccessibilityGranted reconciles both items into Hidden!
	fb.mu.Lock()
	fb.snap.AccessibilityTrusted = true
	fb.mu.Unlock()
	p.NotifyAccessibilityGranted()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		cur := p.Status()
		if cur.Health == menubar.HealthRunning && len(cur.HiddenLiveItems()) == 2 && cur.PendingReconcileCount == 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	st = p.Status()
	if st.Health != menubar.HealthRunning || len(st.HiddenLiveItems()) != 2 || st.PendingReconcileCount != 0 {
		fb.mu.Lock()
		drags := slices.Clone(fb.dragCalls)
		fb.mu.Unlock()
		t.Fatalf("expected both saved hidden items auto-reconciled after Accessibility grant, got health=%q hidden=%d pending=%d lastErr=%q note=%q drags=%+v items=%+v",
			st.Health, len(st.HiddenLiveItems()), st.PendingReconcileCount, st.LastError, st.LastActionNote, drags, st.LiveItems)
	}
	// Opening Tuck Bar must display the reconciled hidden items immediately.
	p.OpenTuckBar(1000, 32, 1)
	if len(p.Status().TuckBar.Items) != 2 {
		t.Fatalf("expected 2 reconciled items in Tuck Bar, got %d", len(p.Status().TuckBar.Items))
	}
}

func TestTuckBarBlurHideSyncPreventsSwallowedClick(t *testing.T) {
	snap := menubar.LiveSnapshot{
		DisplayID:            1,
		AccessibilityTrusted: true,
		SeparatorFound:       true,
		SeparatorX:           1000,
		SeparatorOnScreen:    true,
		SpacerFound:          true,
		SpacerX:              984,
		SpacerWidth:          16,
		SpacerOrderValid:     true,
		Items: []menubar.LiveMenuItem{
			{ID: "docker", IdentityKey: "com.docker::Item-0::#0", WindowID: 601, Owner: "Docker", X: 860, Width: 30, Height: 30},
		},
	}
	fb := newFakeBackend(snap)
	p := menubar.NewWithBackend(plugin.HostCallbacks{}, true, fb)
	p.SetTimingForTests(time.Millisecond, 5*time.Millisecond, time.Millisecond, time.Millisecond)
	p.SetTuckBarBlurGuardForTests(60 * time.Millisecond)
	defer func() { _ = p.Close() }()
	_ = p.Activate()

	// 1. Open Tuck Bar via separator click.
	p.HandleNativeEvent(menubar.NativeEvent{Type: "toggle", Source: "click", AnchorX: 1000, AnchorY: 32})
	if !p.Status().TuckBar.Open {
		t.Fatalf("expected Tuck Bar open after initial click")
	}

	// 2. Blur hide (e.g. user clicked separator itself causing resignKey just before click event arrives):
	// immediate click within guard window stays closed (no flash-reopen).
	p.NotifyTuckBarHiddenByBlur()
	if p.Status().TuckBar.Open {
		t.Fatalf("expected Tuck Bar closed immediately after NotifyTuckBarHiddenByBlur")
	}
	p.HandleNativeEvent(menubar.NativeEvent{Type: "toggle", Source: "click", AnchorX: 1000, AnchorY: 32})
	if p.Status().TuckBar.Open {
		t.Fatalf("expected immediate post-blur click within guard window not to flash-reopen")
	}

	// 3. Open again, dismiss by clicking outside (blur hide), wait beyond guard, then click separator:
	// MUST open on the very first click (never swallowed).
	p.OpenTuckBar(1000, 32, 1)
	p.NotifyTuckBarHiddenByBlur()
	time.Sleep(75 * time.Millisecond)
	p.HandleNativeEvent(menubar.NativeEvent{Type: "toggle", Source: "click", AnchorX: 1000, AnchorY: 32})
	if !p.Status().TuckBar.Open {
		t.Fatalf("BUG REGRESSION: separator click after HideOnBlur was swallowed")
	}
}

func TestReconcileBlocksWhileUserActiveOrUIDraggingAndConvergesWithoutRepeat(t *testing.T) {
	snap := menubar.LiveSnapshot{
		DisplayID:            1,
		ScreenCaptureAccess:  true,
		AccessibilityTrusted: true,
		SeparatorFound:       true,
		SeparatorX:           1000,
		SeparatorY:           0,
		SeparatorWidth:       26,
		SeparatorHeight:      33,
		SeparatorOnScreen:    true,
		SpacerFound:          true,
		SpacerX:              984,
		SpacerWidth:          16,
		SpacerOrderValid:     true,
		ScreenWidth:          1512,
		Items: []menubar.LiveMenuItem{
			{ID: "docker", IdentityKey: "com.docker.docker::Item-0::#0", WindowID: 701, BundleID: "com.docker.docker", Owner: "Docker Desktop", X: 1080, Y: 0, Width: 34, Height: 33, OnScreen: true},
		},
	}
	fb := newFakeBackend(snap)
	fb.userIdleMs = 50 // User is actively moving mouse!
	fb.onDrag = func(_ int, call dragCall, s *menubar.LiveSnapshot) error {
		for i := range s.Items {
			cx := s.Items[i].X + s.Items[i].Width/2
			if cx >= call.fromX-20 && cx <= call.fromX+20 {
				s.Items[i].X = call.toX - s.Items[i].Width/2
				break
			}
		}
		return nil
	}

	p := menubar.NewWithBackend(plugin.HostCallbacks{}, true, fb)
	p.SetTimingForTests(time.Millisecond, 5*time.Millisecond, time.Millisecond, time.Millisecond)
	p.SetIdleTimingForTests(1200*time.Millisecond, 0, 0, 0, 10*time.Millisecond)
	defer func() { _ = p.Close() }()

	mc := config.DefaultMenuBarConfig()
	mc.HiddenItems = []string{"Docker"}
	raw, _ := json.Marshal(mc)
	_ = p.ApplyConfig(raw)
	_ = p.Activate()

	// 1. User actively moving mouse (idle=50ms < 1200ms) -> reconcile MUST perform 0 drags!
	if moved := p.ReconcileSavedZones("active_mouse"); moved != 0 {
		t.Fatalf("expected 0 moves while user is actively moving mouse, got %d", moved)
	}
	fb.mu.Lock()
	dragsWhileMoving := len(fb.dragCalls)
	fb.mu.Unlock()
	if dragsWhileMoving != 0 {
		t.Fatalf("expected 0 CmdDrag calls while user mouse idle < threshold, got %d", dragsWhileMoving)
	}

	// 2. User idle >= threshold BUT actively holding/dragging an icon inside Tuck UI -> MUST perform 0 drags!
	fb.mu.Lock()
	fb.userIdleMs = 5000
	fb.mu.Unlock()
	p.SetUIDragActive(true)
	if moved := p.ReconcileSavedZones("during_ui_drag"); moved != 0 {
		t.Fatalf("expected 0 moves during active UI drag, got %d", moved)
	}
	if _, err := p.ExecuteMoveIntent(menubar.MoveIntent{
		ItemKey:       "com.docker.docker::Item-0::#0",
		WindowID:      701,
		TargetSection: menubar.SectionHidden,
		Source:        "reconcile",
	}); err == nil {
		t.Fatalf("expected reconcile MoveIntent to abort during active UI drag")
	}
	fb.mu.Lock()
	dragsDuringUI := len(fb.dragCalls)
	fb.mu.Unlock()
	if dragsDuringUI != 0 {
		t.Fatalf("expected 0 CmdDrag calls during active UI drag, got %d", dragsDuringUI)
	}

	// 3. Once UI drag ends and user is idle -> single atomic reconcile move succeeds and converges!
	p.SetUIDragActive(false)
	if moved := p.ReconcileSavedZones("idle_now"); moved != 1 {
		t.Fatalf("expected 1 reconciled move once idle, got %d", moved)
	}
	fb.mu.Lock()
	dragsAfterConverge := len(fb.dragCalls)
	fb.mu.Unlock()
	if dragsAfterConverge != 1 {
		t.Fatalf("expected exactly 1 atomic CmdDrag call, got %d", dragsAfterConverge)
	}

	// 4. Subsequent reconcile calls after convergence MUST perform 0 extra drags!
	if moved := p.ReconcileSavedZones("repeat_check"); moved != 0 {
		t.Fatalf("expected 0 moves after convergence, got %d", moved)
	}
	fb.mu.Lock()
	dragsAfterRepeat := len(fb.dragCalls)
	fb.mu.Unlock()
	if dragsAfterRepeat != 1 {
		t.Fatalf("expected no repeated drags after convergence, got %d", dragsAfterRepeat)
	}
}

func TestMacOS26ControlCenterPositionalKeysNeverDriveReconcileOrBreakAnchorVerify(t *testing.T) {
	snap := menubar.LiveSnapshot{
		DisplayID:            1,
		ScreenCaptureAccess:  true,
		AccessibilityTrusted: true,
		SeparatorFound:       true,
		SeparatorX:           1200,
		SeparatorY:           0,
		SeparatorWidth:       26,
		SeparatorHeight:      33,
		SeparatorOnScreen:    true,
		SpacerFound:          true,
		SpacerX:              1184,
		SpacerWidth:          16,
		SpacerOrderValid:     true,
		ScreenWidth:          1728,
		Items: []menubar.LiveMenuItem{
			{ID: "Control Center::Item-0::w8549", IdentityKey: "Control Center::Item-0::#0", WindowID: 8549, Owner: "Control Center", Title: "Item-0", X: 1050, Y: 0, Width: 34, Height: 33, OnScreen: true},
			{ID: "Control Center::Item-0::w4300", IdentityKey: "Control Center::Item-0::#1", WindowID: 4300, Owner: "Control Center", Title: "Item-0", X: 1260, Y: 0, Width: 36, Height: 33, OnScreen: true},
			{ID: "Control Center::Item-0::w9075", IdentityKey: "Control Center::Item-0::#2", WindowID: 9075, Owner: "Control Center", Title: "Item-0", X: 1310, Y: 0, Width: 36, Height: 33, OnScreen: true},
		},
	}

	// Legacy config containing volatile macOS 26 positional keys MUST NOT trigger any reconcile!
	cfg := config.DefaultMenuBarConfig()
	cfg.HiddenItems = []string{"Control Center::Item-0::#1", "Control Center::Item-0::#2"}
	if intents := menubar.PlanConfigReconciliation(cfg, snap); len(intents) != 0 {
		t.Fatalf("volatile Control Center positional keys must produce 0 reconcile intents, got %+v", intents)
	}

	// Dragging w9075 (#2) BEFORE w4300 (#1) causes macOS 26 #N renumbering in afterSnap
	// (w9075 becomes #1, w4300 becomes #2). VerifyMoveResult MUST match anchor by WindowID
	// and succeed on 1 single atomic drag without persisting unstable #N keys to config!
	fb := newFakeBackend(snap)
	fb.onDrag = func(_ int, call dragCall, s *menubar.LiveSnapshot) error {
		// Move w9075 to the left of w4300 and simulate macOS 26 re-indexing their IdentityKeys!
		s.Items[2].X = 1240
		s.Items[2].IdentityKey = "Control Center::Item-0::#1"
		s.Items[1].X = 1280
		s.Items[1].IdentityKey = "Control Center::Item-0::#2"
		return nil
	}

	var savedCfg config.MenuBarConfig
	p := menubar.NewWithBackend(plugin.HostCallbacks{}, true, fb)
	p.SetTimingForTests(time.Millisecond, 5*time.Millisecond, time.Millisecond, time.Millisecond)
	p.SetConfigSyncListener(func(c config.MenuBarConfig) { savedCfg = c })
	defer func() { _ = p.Close() }()
	_ = p.Activate()

	if _, err := p.ExecuteMoveIntent(menubar.MoveIntent{
		ItemKey:        "Control Center::Item-0::#2",
		WindowID:       9075,
		TargetSection:  menubar.SectionVisible,
		AnchorKey:      "Control Center::Item-0::#1",
		AnchorWindowID: 4300,
		InsertBefore:   true,
		Source:         "drag",
	}); err != nil {
		t.Fatalf("expected single atomic move across renumbered Control Center anchor to succeed, got err=%v", err)
	}
	fb.mu.Lock()
	drags := len(fb.dragCalls)
	fb.mu.Unlock()
	if drags != 1 {
		t.Fatalf("expected strictly 1 atomic CmdDrag, got %d", drags)
	}
	for _, k := range append(slices.Clone(savedCfg.AlwaysVisible), savedCfg.HiddenItems...) {
		if menubar.IsUnstablePositionalKey(k) {
			t.Fatalf("must NOT persist unstable macOS 26 positional key %q in config", k)
		}
	}
}

func TestNoOpDropAndManualMoveOutOfHiddenCleansAliasPreventingSnapback(t *testing.T) {
	snap := menubar.LiveSnapshot{
		DisplayID:            1,
		ScreenCaptureAccess:  true,
		AccessibilityTrusted: true,
		SeparatorFound:       true,
		SeparatorX:           1000,
		SeparatorY:           0,
		SeparatorWidth:       26,
		SeparatorHeight:      33,
		SeparatorOnScreen:    true,
		SpacerFound:          true,
		SpacerX:              984,
		SpacerWidth:          16,
		SpacerOrderValid:     true,
		ScreenWidth:          1512,
		Items: []menubar.LiveMenuItem{
			{ID: "docker", IdentityKey: "com.docker.docker::Item-0::#0", WindowID: 801, BundleID: "com.docker.docker", Owner: "Docker Desktop", X: 900, Y: 0, Width: 34, Height: 33, OnScreen: true},
			{ID: "raycast", IdentityKey: "com.raycast.macos::Item-0::#0", WindowID: 802, BundleID: "com.raycast.macos", Owner: "Raycast", X: 1060, Y: 0, Width: 30, Height: 33, OnScreen: true},
			{ID: "wifi", IdentityKey: "com.apple.wifi::WiFi::#0", WindowID: 803, BundleID: "com.apple.wifi", Owner: "Wi-Fi", X: 1120, Y: 0, Width: 30, Height: 33, OnScreen: true},
		},
	}
	fb := newFakeBackend(snap)
	fb.onDrag = func(_ int, call dragCall, s *menubar.LiveSnapshot) error {
		for i := range s.Items {
			cx := s.Items[i].X + s.Items[i].Width/2
			if cx >= call.fromX-20 && cx <= call.fromX+20 {
				s.Items[i].X = call.toX - s.Items[i].Width/2
				break
			}
		}
		return nil
	}

	p := menubar.NewWithBackend(plugin.HostCallbacks{}, true, fb)
	p.SetTimingForTests(time.Millisecond, 5*time.Millisecond, time.Millisecond, time.Millisecond)
	defer func() { _ = p.Close() }()

	mc := config.DefaultMenuBarConfig()
	mc.HiddenItems = []string{"Docker"} // legacy alias!
	raw, _ := json.Marshal(mc)
	_ = p.ApplyConfig(raw)
	_ = p.Activate()

	// 1. No-op intra-section drop: Raycast is ALREADY immediately before Wi-Fi -> 0 drags!
	if _, err := p.ExecuteMoveIntent(menubar.MoveIntent{
		ItemKey:        "com.raycast.macos::Item-0::#0",
		WindowID:       802,
		TargetSection:  menubar.SectionVisible,
		AnchorKey:      "com.apple.wifi::WiFi::#0",
		AnchorWindowID: 803,
		InsertBefore:   true,
		Source:         "drag",
	}); err != nil {
		t.Fatalf("no-op drop failed unexpectedly: %v", err)
	}
	fb.mu.Lock()
	noopDrags := len(fb.dragCalls)
	fb.mu.Unlock()
	if noopDrags != 0 {
		t.Fatalf("expected 0 CmdDrags on no-op adjacent drop, got %d", noopDrags)
	}

	// 2. Drag Docker from Hidden -> Visible. Must remove legacy alias "Docker" from HiddenItems
	// so background reconcile NEVER snaps Docker back into Hidden!
	if _, err := p.ExecuteMoveIntent(menubar.MoveIntent{
		ItemKey:       "com.docker.docker::Item-0::#0",
		WindowID:      801,
		TargetSection: menubar.SectionVisible,
		Source:        "drag",
	}); err != nil {
		t.Fatalf("move Docker to Visible failed: %v", err)
	}
	st := p.Status()
	if slices.Contains(st.HiddenItems, "Docker") {
		t.Fatalf("legacy alias 'Docker' remained in HiddenItems after moving to Visible: %v", st.HiddenItems)
	}
	if st.PendingReconcileCount != 0 {
		t.Fatalf("expected 0 pending reconciles after moving Docker to Visible, got %d (%v)", st.PendingReconcileCount, st.PendingReconcileItems)
	}
}

func TestEventPumpConflictReadOnlyNoSelfDeadlock(t *testing.T) {
	// Start cleanly in normal running mode so the eventPump goroutine is actively consuming WaitEvent.
	snap := menubar.LiveSnapshot{
		DisplayID:            1,
		ScreenCaptureAccess:  true,
		AccessibilityTrusted: true,
		SeparatorFound:       true,
		SeparatorX:           1000,
		SeparatorWidth:       26,
		SeparatorHeight:      33,
		SeparatorOnScreen:    true,
		SpacerFound:          true,
		SpacerX:              984,
		SpacerWidth:          16,
		SpacerOrderValid:     true,
		Items: []menubar.LiveMenuItem{
			{ID: "wifi", IdentityKey: "com.apple.wifi::WiFi::#0", WindowID: 901, Owner: "Wi-Fi", X: 1120, Width: 30, Height: 33, OnScreen: true},
		},
	}
	fb := newFakeBackend(snap)
	p := menubar.NewWithBackend(plugin.HostCallbacks{}, true, fb)
	p.SetTimingForTests(time.Millisecond, 5*time.Millisecond, time.Millisecond, time.Millisecond)

	if err := p.Activate(); err != nil {
		t.Fatalf("Activate: %v", err)
	}
	if p.Status().ReadOnlyConflict || p.ActiveEventPumpCount() != 1 {
		t.Fatalf("expected normal running state with 1 active event pump before conflict, readOnly=%v pumps=%d",
			p.Status().ReadOnlyConflict, p.ActiveEventPumpCount())
	}

	// Simulate Ice launching while Tuck is running -> native side pushes layout_changed on eventPump goroutine.
	// Previously enterReadOnlyConflictLocked called stopEventPump() which waited on <-eventPumpDone from INSIDE
	// the eventPump goroutine itself (guaranteed self-deadlock!).
	fb.mu.Lock()
	fb.snap.ConflictLevel = "confirmed"
	fb.snap.ConflictDetected = true
	fb.snap.ConflictManagers = []string{"Ice"}
	fb.snap.ExternalSpacerCount = 1
	fb.mu.Unlock()

	fb.eventCh <- menubar.NativeEvent{Type: "layout_changed", Source: "app_launch"}

	// Deterministically wait for BOTH ReadOnlyConflict AND actual event pump goroutine exit (ActiveEventPumpCount == 0)!
	// Under the old self-deadlock bug, ActiveEventPumpCount stayed 1 forever because the pump goroutine hung on <-doneCh.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if p.Status().ReadOnlyConflict && p.ActiveEventPumpCount() == 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if st := p.Status(); !st.ReadOnlyConflict || st.Health != menubar.HealthManagerConflict || p.ActiveEventPumpCount() != 0 {
		t.Fatalf("DEADLOCK REGRESSION: expected ReadOnlyConflict AND event pump exited (pumps=0), got readOnly=%v health=%q pumps=%d",
			st.ReadOnlyConflict, st.Health, p.ActiveEventPumpCount())
	}

	// Deactivate + Close MUST drain cleanly within 2s (no hang on old event pump goroutine).
	closedCh := make(chan struct{})
	go func() {
		_ = p.Close()
		close(closedCh)
	}()
	select {
	case <-closedCh:
	case <-time.After(2 * time.Second):
		t.Fatal("DEADLOCK REGRESSION: Close() hung after eventPump-triggered conflict read-only transition")
	}
}

func TestSlowProbeCloseNeverResurrectsEventPumpAndNoSliceRace(t *testing.T) {
	// 1. Slow ProbeGeometry in StartNativeController racing with Close() MUST NOT resurrect a zombie event pump.
	//    Complete Activate() FIRST so the ProbeGeometry barrier deterministically traps StartNativeController().
	snap := menubar.LiveSnapshot{
		DisplayID:            1,
		ScreenCaptureAccess:  true,
		AccessibilityTrusted: true,
		SeparatorFound:       true,
		SeparatorX:           1000,
		SeparatorWidth:       26,
		SeparatorHeight:      33,
		SeparatorOnScreen:    true,
		SpacerFound:          true,
		SpacerX:              984,
		SpacerWidth:          16,
		SpacerOrderValid:     true,
		Items: []menubar.LiveMenuItem{
			{ID: "docker", IdentityKey: "com.docker::Item-0::#0", WindowID: 921, Owner: "Docker", X: 1080, Width: 34, Height: 33, OnScreen: true},
		},
	}
	fb := newFakeBackend(snap)
	p := menubar.NewWithBackend(plugin.HostCallbacks{}, true, fb)
	p.SetDeferNativeStart(true)
	p.SetTimingForTests(time.Millisecond, 5*time.Millisecond, time.Millisecond, time.Millisecond)
	if err := p.Activate(); err != nil {
		t.Fatalf("Activate: %v", err)
	}

	probeEntered := make(chan struct{})
	releaseProbe := make(chan struct{})
	var probeBlocked atomic.Bool
	fb.mu.Lock()
	fb.onProbe = func() {
		if probeBlocked.CompareAndSwap(false, true) {
			close(probeEntered)
			<-releaseProbe
		}
	}
	fb.mu.Unlock()

	startDone := make(chan struct{})
	go func() {
		p.StartNativeController()
		close(startDone)
	}()

	select {
	case <-probeEntered:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for StartNativeController slow ProbeGeometry")
	}

	// Close while StartNativeController's ProbeGeometry is in-flight, then unblock the probe.
	_ = p.Close()
	close(releaseProbe)

	select {
	case <-startDone:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for StartNativeController to return")
	}
	if pumps := p.ActiveEventPumpCount(); pumps != 0 {
		t.Fatalf("RESURRECTION BUG: event pump resurrected after Close() during slow StartNativeController probe (pumps=%d)", pumps)
	}
	if p.Status().NativeSpacerOn {
		t.Fatalf("RESURRECTION BUG: NativeSpacerOn became true after Close() during slow StartNativeController probe")
	}

	// 2. Concurrent manual RefreshLiveItems / NotifyAccessibilityGranted during deferred StartNativeController's
	//    slow ProbeGeometry MUST NOT abort mounting the native controller or starting the event pump!
	fbRefresh := newFakeBackend(snap)
	pRefresh := menubar.NewWithBackend(plugin.HostCallbacks{}, true, fbRefresh)
	pRefresh.SetDeferNativeStart(true)
	pRefresh.SetTimingForTests(time.Millisecond, 5*time.Millisecond, time.Millisecond, time.Millisecond)
	defer func() { _ = pRefresh.Close() }()
	if err := pRefresh.Activate(); err != nil {
		t.Fatalf("pRefresh Activate: %v", err)
	}

	refreshProbeEntered := make(chan struct{})
	refreshReleaseProbe := make(chan struct{})
	var refreshProbeBlocked atomic.Bool
	fbRefresh.mu.Lock()
	fbRefresh.onProbe = func() {
		if refreshProbeBlocked.CompareAndSwap(false, true) {
			close(refreshProbeEntered)
			<-refreshReleaseProbe
		}
	}
	fbRefresh.mu.Unlock()

	refreshStartDone := make(chan struct{})
	go func() {
		pRefresh.StartNativeController()
		close(refreshStartDone)
	}()

	select {
	case <-refreshProbeEntered:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for deferred StartNativeController ProbeGeometry")
	}

	// Advance snapshot generation concurrently via manual refresh & TCC grant while StartNativeController is probing.
	beforeGen := pRefresh.Status().Generation
	_ = pRefresh.RefreshLiveItems()
	pRefresh.NotifyAccessibilityGranted()
	afterGen := pRefresh.Status().Generation
	if afterGen <= beforeGen {
		t.Fatalf("expected RefreshLiveItems/NotifyAccessibilityGranted to advance snapshot generation: before=%d after=%d", beforeGen, afterGen)
	}

	close(refreshReleaseProbe)
	select {
	case <-refreshStartDone:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for StartNativeController after concurrent refresh")
	}

	if pumps := pRefresh.ActiveEventPumpCount(); pumps != 1 {
		t.Fatalf("REGRESSION: concurrent refresh aborted StartNativeController event pump (pumps=%d)", pumps)
	}
	if !pRefresh.Status().NativeSpacerOn {
		t.Fatalf("REGRESSION: concurrent refresh aborted StartNativeController native controller mount")
	}
	fbRefresh.mu.Lock()
	mounted := false
	for _, c := range fbRefresh.ctrlCalls {
		if c.Enabled {
			mounted = true
			break
		}
	}
	fbRefresh.mu.Unlock()
	if !mounted {
		t.Fatalf("REGRESSION: SetController(Enabled=true) was never called after concurrent refresh during StartNativeController")
	}

	// 3. Concurrent ExecuteMoveIntent + AX resolution + icon capture + Status() under -race (no aliased slice race).
	fb2 := newFakeBackend(snap)
	fb2.axIdentities[921] = menubar.AXIdentity{PID: 123, AppName: "Docker Desktop", BundleID: "com.docker.docker", Title: "2"}
	fb2.icons[921] = menubar.CapturedIcon{PNGData: []byte{0x89, 0x50, 0x4E, 0x47}, HasRealPixels: true, Source: "live"}
	p2 := menubar.NewWithBackend(plugin.HostCallbacks{}, true, fb2)
	p2.SetTimingForTests(time.Millisecond, 5*time.Millisecond, time.Millisecond, time.Millisecond)
	defer func() { _ = p2.Close() }()
	_ = p2.Activate()
	p2.SetPreviewVisible(true)

	var wg sync.WaitGroup
	for g := 0; g < 4; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 15; i++ {
				if (id+i)%2 == 0 {
					_ = p2.RefreshLiveItems()
				} else {
					_, _ = p2.ExecuteMoveIntent(menubar.MoveIntent{
						ItemKey:       "com.docker::Item-0::#0",
						WindowID:      921,
						TargetSection: menubar.SectionHidden,
					})
				}
				_ = p2.Status()
			}
		}(g)
	}
	wg.Wait()
}

func TestMenuBarConcurrentStateAndPanickingCallbacksRace(t *testing.T) {
	snap := menubar.LiveSnapshot{
		DisplayID:            1,
		ScreenCaptureAccess:  false,
		AccessibilityTrusted: true,
		SeparatorFound:       true,
		SeparatorX:           1000,
		SeparatorWidth:       26,
		SeparatorHeight:      33,
		SeparatorOnScreen:    true,
		SpacerFound:          true,
		SpacerX:              984,
		SpacerWidth:          16,
		SpacerOrderValid:     true,
		Items: []menubar.LiveMenuItem{
			{ID: "docker", IdentityKey: "com.docker::Item-0::#0", WindowID: 911, Owner: "Docker", X: 860, Width: 30, Height: 33, OnScreen: false},
			{ID: "wifi", IdentityKey: "com.apple.wifi::WiFi::#0", WindowID: 912, Owner: "Wi-Fi", X: 1120, Width: 30, Height: 33, OnScreen: true},
		},
	}
	fb := newFakeBackend(snap)
	p := menubar.NewWithBackend(plugin.HostCallbacks{}, true, fb)
	p.SetTimingForTests(time.Millisecond, 5*time.Millisecond, time.Millisecond, time.Millisecond)
	p.SetStatusListener(func(menubar.Status) {
		panic("simulated status listener panic")
	})
	p.SetConfigSyncListener(func(config.MenuBarConfig) {
		panic("simulated config sync listener panic")
	})
	defer func() { _ = p.Close() }()

	if err := p.Activate(); err != nil {
		t.Fatalf("Activate: %v", err)
	}

	var wg sync.WaitGroup
	for g := 0; g < 6; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 12; i++ {
				switch (id + i) % 7 {
				case 0:
					_ = p.SetCollapsed((i % 2) == 0)
				case 1:
					mc := config.DefaultMenuBarConfig()
					mc.AutoCollapseSec = 5 + (i % 4)
					raw, _ := json.Marshal(mc)
					_ = p.ApplyConfig(raw)
				case 2:
					p.SetTimingForTests(time.Millisecond, 5*time.Millisecond, time.Millisecond, time.Millisecond)
				case 3:
					p.SetPreviewVisible((i % 2) == 0)
				case 4:
					p.OpenTuckBar(1000, 32, 1)
				case 5:
					p.CloseTuckBar()
				case 6:
					_ = p.TriggerTuckBarItem("com.docker::Item-0::#0")
				}
				_ = p.Status()
			}
		}(g)
	}
	wg.Wait()
}

// Regression test for P1 #1:
// Starting up with Collapsed=false, ExpandMode="inline", AutoCollapse=true via the
// Manager startup sequence (ApplyConfig before Activate) MUST still arm the inline
// auto-collapse timer upon Activate().
func TestStartupExpandedInlineArmsAutoCollapseTimer(t *testing.T) {
	snap := menubar.LiveSnapshot{
		DisplayID:            1,
		ScreenCaptureAccess:  true,
		AccessibilityTrusted: true,
		SeparatorFound:       true,
		SeparatorX:           1000,
		SeparatorWidth:       26,
		SeparatorHeight:      33,
		SeparatorOnScreen:    true,
		SpacerFound:          true,
		SpacerX:              984,
		SpacerWidth:          16,
		SpacerOrderValid:     true,
		ScreenWidth:          1512,
		Items: []menubar.LiveMenuItem{
			{ID: "docker", IdentityKey: "com.docker.docker::Item-0::#0", WindowID: 801, BundleID: "com.docker.docker", Owner: "Docker Desktop", X: 900, Y: 0, Width: 34, Height: 33, OnScreen: true},
			{ID: "wifi", IdentityKey: "com.apple.wifi::WiFi::#0", WindowID: 803, BundleID: "com.apple.wifi", Owner: "Wi-Fi", X: 1120, Y: 0, Width: 30, Height: 33, OnScreen: true},
		},
	}
	fb := newFakeBackend(snap)
	fb.mouseInBar = false

	p := menubar.NewWithBackend(plugin.HostCallbacks{}, false, fb)
	p.SetTimingForTests(time.Millisecond, 5*time.Millisecond, time.Millisecond, time.Millisecond)
	defer func() { _ = p.Close() }()

	mc := config.DefaultMenuBarConfig()
	mc.Enabled = true
	mc.Collapsed = false
	mc.ExpandMode = "inline"
	mc.AutoCollapse = true
	mc.AutoCollapseSec = 2 // minimum normalized auto-collapse interval
	raw, _ := json.Marshal(mc)

	// Exact Manager TrackBuiltin startup sequence: ApplyConfig FIRST, then Activate (NO second ApplyConfig).
	if err := p.ApplyConfig(raw); err != nil {
		t.Fatalf("ApplyConfig failed: %v", err)
	}
	if err := p.Activate(); err != nil {
		t.Fatalf("Activate failed: %v", err)
	}
	if p.Status().Collapsed {
		t.Fatalf("expected menu bar to start expanded before auto-collapse timer fires")
	}

	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		if p.Status().Collapsed {
			return
		}
		time.Sleep(40 * time.Millisecond)
	}
	t.Fatalf("startup expanded inline menu bar did not auto-collapse within 4s (AutoCollapseSec=2)")
}

type blockingEnableControllerBackend struct {
	*fakeBackend
	enableEntered chan menubar.ControllerState
	releaseEnable chan struct{}
	enterOnce     sync.Once

	stateMu        sync.Mutex
	maxAcceptedGen uint64
	nativeEnabled  bool
	naiveEnabled   bool
	observed       []menubar.ControllerState
}

func (b *blockingEnableControllerBackend) SetController(state menubar.ControllerState) error {
	if state.Enabled {
		b.enterOnce.Do(func() {
			b.enableEntered <- state
			<-b.releaseEnable
		})
	}
	b.stateMu.Lock()
	b.observed = append(b.observed, state)
	b.naiveEnabled = state.Enabled
	// Mirror native tuck_menubar_set_controller_v2 monotonic gTuckControllerGen gate:
	if state.Generation == 0 || state.Generation >= b.maxAcceptedGen {
		if state.Generation > b.maxAcceptedGen {
			b.maxAcceptedGen = state.Generation
		}
		b.nativeEnabled = state.Enabled
	}
	b.stateMu.Unlock()
	return b.fakeBackend.SetController(state)
}

// Regression test for Final Audit P1 #5:
// If StartNativeController() passes Go's lifecycleGen check and unlocks p.mu right as Close()
// tears down the event pump and disables the native controller, the stale enable MUST carry a
// strictly older Generation rejected by native gTuckControllerGen AND Go's post-check MUST
// re-enforce disable so neither native nor mock backends retain a ghost status bar item.
func TestMenuBarUnlockWindowCloseVsStaleEnableNeverRebuildsGhostController(t *testing.T) {
	snap := menubar.LiveSnapshot{
		DisplayID:            1,
		ScreenCaptureAccess:  false,
		AccessibilityTrusted: true,
		SeparatorFound:       true,
		SeparatorX:           1000,
		SeparatorWidth:       26,
		SeparatorOnScreen:    true,
		SpacerFound:          true,
		SpacerX:              984,
		SpacerWidth:          16,
		SpacerOrderValid:     true,
		ScreenWidth:          1512,
	}
	fb := &blockingEnableControllerBackend{
		fakeBackend:   newFakeBackend(snap),
		enableEntered: make(chan menubar.ControllerState, 1),
		releaseEnable: make(chan struct{}),
	}
	p1 := menubar.NewWithBackend(plugin.HostCallbacks{}, true, fb)
	p1.SetTimingForTests(time.Millisecond, 5*time.Millisecond, time.Millisecond, time.Millisecond)

	startDone := make(chan error, 1)
	go func() {
		startDone <- p1.Activate()
	}()

	var staleEnable menubar.ControllerState
	select {
	case staleEnable = <-fb.enableEntered:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for Activate to reach SetController(Enabled=true)")
	}
	if staleEnable.Generation == 0 {
		t.Fatalf("expected non-zero monotonic controller generation on enable, got 0")
	}

	// While stale enable is paused right after unlocking p.mu, Close() completes cleanly!
	closeDone := make(chan error, 1)
	go func() {
		closeDone <- p1.Close()
	}()
	select {
	case err := <-closeDone:
		if err != nil {
			t.Fatalf("Close returned error: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Close() deadlocked while stale enable was paused in SetController")
	}

	// Now let the stale enable finish landing on the backend.
	close(fb.releaseEnable)
	if err := <-startDone; err != nil {
		t.Fatalf("Activate returned error: %v", err)
	}

	if pumps := p1.ActiveEventPumpCount(); pumps != 0 {
		t.Fatalf("event pump leaked after Close(): activePumps=%d", pumps)
	}

	fb.stateMu.Lock()
	nativeOn := fb.nativeEnabled
	naiveOn := fb.naiveEnabled
	maxGen := fb.maxAcceptedGen
	calls := slices.Clone(fb.observed)
	fb.stateMu.Unlock()

	if maxGen <= staleEnable.Generation {
		t.Fatalf("expected Close() disable generation (%d) > stale enable generation (%d); calls=%+v", maxGen, staleEnable.Generation, calls)
	}
	if nativeOn {
		t.Fatalf("native generation-gated controller remained enabled after Close(): calls=%+v", calls)
	}
	if naiveOn {
		t.Fatalf("Go post-check failed to re-assert disable on non-generation-aware backend: calls=%+v", calls)
	}

	// Verify a fresh Plugin instance created later in the same process receives a strictly
	// higher process-wide controller generation so native gTuckControllerGen never rejects it.
	fb2 := newFakeBackend(snap)
	p2 := menubar.NewWithBackend(plugin.HostCallbacks{}, true, fb2)
	p2.SetTimingForTests(time.Millisecond, 5*time.Millisecond, time.Millisecond, time.Millisecond)
	defer func() { _ = p2.Close() }()
	if err := p2.Activate(); err != nil {
		t.Fatalf("p2.Activate: %v", err)
	}
	fb2.mu.Lock()
	var p2EnableGen uint64
	for _, c := range fb2.ctrlCalls {
		if c.Enabled {
			p2EnableGen = c.Generation
		}
	}
	fb2.mu.Unlock()
	if p2EnableGen <= maxGen {
		t.Fatalf("new Plugin instance controller generation (%d) must exceed prior closed Plugin max generation (%d)", p2EnableGen, maxGen)
	}
}

func TestFilterPhantomMenuItemsDropsHelpersGhostsVisibleOffscreenAndDuplicates(t *testing.T) {
	snap := menubar.LiveSnapshot{
		DisplayID:            1,
		ScreenCaptureAccess:  true,
		AccessibilityTrusted: true,
		MenuBarAutoHide:      false,
		SeparatorFound:       true,
		SeparatorX:           1200,
		SeparatorWidth:       26,
		SeparatorOnScreen:    true,
		SpacerFound:          true,
		SpacerX:              -3800,
		SpacerWidth:          5000,
		SpacerOrderValid:     true,
		ScreenOriginX:        0,
		ScreenWidth:          1728,
	}

	items := []menubar.LiveMenuItem{
		// Legitimate hidden-zone items pushed off-left by spacer (OnScreen=false is expected here!)
		{ID: "ts", IdentityKey: "io.tailscale.ipn.macsys::Item-0::#0", WindowID: 174, Owner: "Tailscale", AppName: "Tailscale", BundleID: "io.tailscale.ipn.macsys", Title: "Item-0", Zone: "hidden", X: -3989, Width: 38, Height: 33, OnScreen: false},
		// Legitimate VPN companion ending in ".helper" MUST be preserved even without pixels or localized AppName!
		{ID: "vpnCompanion", IdentityKey: "com.vpn.helper::Item-0::#0", WindowID: 302, Owner: "com.vpn.helper", BundleID: "com.vpn.helper", Title: "com.vpn.helper", Zone: "hidden", X: -3940, Width: 34, Height: 33, OnScreen: false, HasRealPixels: false},

		// Phantom Electron/Chromium/XPC helper subprocesses (must ALWAYS be dropped)
		{ID: "lark1", IdentityKey: "Control Center::com.electron.lark.helper::#0", WindowID: 501, Owner: "com.electron.lark.helper", Title: "com.electron.lark.helper", Zone: "visible", X: 1230, Width: 40, Height: 33, OnScreen: true},
		{ID: "lark2", IdentityKey: "com.electron.lark.helper.renderer::Item-0::#0", WindowID: 502, Owner: "Lark Helper (Renderer)", AppName: "Lark Helper (Renderer)", BundleID: "com.electron.lark.helper.renderer", Title: "Item-0", Zone: "visible", X: 1272, Width: 36, Height: 33, OnScreen: true},
		{ID: "netHelper", IdentityKey: "com.vendor.app.helper.network::Item-0::#0", WindowID: 503, Owner: "Vendor Helper (Network)", BundleID: "com.vendor.app.helper.network", Title: "Item-0", Zone: "visible", X: 1310, Width: 36, Height: 33, OnScreen: true},
		{ID: "xpc1", IdentityKey: "com.apple.SafariPlatformSupport.Helper::Item-0::#0", WindowID: 504, Owner: "AutoFill", BundleID: "com.apple.SafariPlatformSupport.Helper", Title: "Item-0", Zone: "visible", X: 1348, Width: 32, Height: 33, OnScreen: true},

		// Tuck's own status item (must be dropped)
		{ID: "tuckSelf", IdentityKey: "dev.pocketlake.tuck::Item-0::#0", WindowID: 505, Owner: "Tuck", AppName: "Tuck", BundleID: "dev.pocketlake.tuck", Title: "Item-0", Zone: "visible", X: 1382, Width: 68, Height: 33, OnScreen: true},

		// Ordered-out / hidden window sitting on the visible side of an on-screen separator
		{ID: "visOff", IdentityKey: "Control Center::Item-0::#9", WindowID: 506, Owner: "Control Center", Title: "Item-0", Zone: "visible", X: 1450, Width: 36, Height: 33, OnScreen: false},

		// On-screen blank / zero-pixel Control Center phantom window (marked in emptyOnScreenWIDs)
		{ID: "blankGhost", IdentityKey: "Control Center::Item-0::#10", WindowID: 507, Owner: "Control Center", Title: "Item-0", Zone: "visible", X: 1490, Width: 36, Height: 33, OnScreen: true, HasRealPixels: false},

		// Duplicate overlapping shadow window at the exact same X/Width as Wi-Fi (must keep real Wi-Fi)
		{ID: "wifiShadow", IdentityKey: "Control Center::Item-0::#11", WindowID: 508, Owner: "Control Center", Title: "Item-0", Zone: "visible", X: 1530, Width: 38, Height: 33, OnScreen: true, HasRealPixels: false},
		{ID: "wifiReal", IdentityKey: "com.apple.controlcenter::WiFi::#0", WindowID: 25, Owner: "Wi-Fi", AppName: "Control Center", BundleID: "com.apple.controlcenter", Title: "WiFi", Zone: "visible", X: 1530, Width: 38, Height: 33, OnScreen: true, HasRealPixels: true},

		// Legitimate system widget (must survive even if emptyOnScreenWIDs transiently flagged it)
		{ID: "bento", IdentityKey: "com.apple.controlcenter::BentoBox-0::#0", WindowID: 26, Owner: "控制中心", AppName: "Control Center", BundleID: "com.apple.controlcenter", Title: "BentoBox-0", Zone: "visible", X: 1570, Width: 42, Height: 33, OnScreen: true, HasRealPixels: false},
		{ID: "clock", IdentityKey: "com.apple.controlcenter::Clock::#0", WindowID: 24, Owner: "时钟", AppName: "Control Center", BundleID: "com.apple.controlcenter", Title: "Clock", Zone: "visible", X: 1612, Width: 116, Height: 33, OnScreen: true, HasRealPixels: true},
	}

	emptyWIDs := map[uint32]bool{
		507: true,
		26:  true, // known system widget must still be preserved
	}

	got := menubar.FilterPhantomMenuItems(items, snap, emptyWIDs)
	gotWIDs := make([]uint32, 0, len(got))
	for _, it := range got {
		gotWIDs = append(gotWIDs, it.WindowID)
	}
	wantWIDs := []uint32{174, 302, 25, 26, 24}
	if !slices.Equal(gotWIDs, wantWIDs) {
		t.Fatalf("FilterPhantomMenuItems kept WIDs %v, want %v (items=%+v)", gotWIDs, wantWIDs, got)
	}

	// Verify auto-hide mode does NOT falsely drop OnScreen=false items in visible zone.
	autoHideSnap := snap
	autoHideSnap.MenuBarAutoHide = true
	autoHideItems := []menubar.LiveMenuItem{
		{ID: "wifiAuto", IdentityKey: "com.apple.controlcenter::WiFi::#0", WindowID: 25, Owner: "Wi-Fi", Title: "WiFi", Zone: "visible", X: 1530, Width: 38, Height: 33, OnScreen: false},
	}
	if kept := menubar.FilterPhantomMenuItems(autoHideItems, autoHideSnap, nil); len(kept) != 1 {
		t.Fatalf("MenuBarAutoHide=true must preserve OnScreen=false visible items, got %+v", kept)
	}
}

func TestPluginPrunesEightOnScreenEmptyPhantomsAndRefreshesIconAfterAXResolve(t *testing.T) {
	items := []menubar.LiveMenuItem{
		// Hidden third-party app initially anonymous ("Control Center::Item-0") before AX resolves
		{ID: "cc::w174", IdentityKey: "Control Center::Item-0::#0", WindowID: 174, Owner: "Control Center", Title: "Item-0", X: -3989, Width: 38, Height: 33, OnScreen: false},
		// Tuck's own tray icon initially anonymous before AX resolves (must be pruned once AX identifies Tuck!)
		{ID: "cc::w9494", IdentityKey: "Control Center::Item-0::#1", WindowID: 9494, Owner: "Control Center", Title: "Item-0", X: 1279, Width: 69, Height: 33, OnScreen: true},
	}
	// 8 on-screen blank phantom windows simulating the screenshot's 8 bogus Control Center slots.
	for i := 0; i < 8; i++ {
		wid := uint32(700 + i)
		items = append(items, menubar.LiveMenuItem{
			ID:          "cc::ghost",
			IdentityKey: "Control Center::Item-0::#ghost",
			WindowID:    wid,
			Owner:       "Control Center",
			Title:       "Item-0",
			X:           1360 + i*34,
			Width:       32,
			Height:      33,
			OnScreen:    true,
		})
	}
	// Real on-screen Wi-Fi item with real pixels.
	items = append(items, menubar.LiveMenuItem{
		ID:          "cc::w25",
		IdentityKey: "com.apple.controlcenter::WiFi::#0",
		WindowID:    25,
		Owner:       "Wi-Fi",
		BundleID:    "com.apple.controlcenter",
		Title:       "WiFi",
		X:           1650,
		Width:       38,
		Height:      33,
		OnScreen:    true,
	})

	snap := menubar.LiveSnapshot{
		DisplayID:            1,
		ScreenCaptureAccess:  true,
		AccessibilityTrusted: true,
		SeparatorFound:       true,
		SeparatorX:           1253,
		SeparatorWidth:       26,
		SeparatorOnScreen:    true,
		SpacerFound:          true,
		SpacerX:              -3763,
		SpacerWidth:          5016,
		SpacerOrderValid:     true,
		ScreenOriginX:        0,
		ScreenWidth:          1728,
		Items:                items,
	}

	fb := newFakeBackend(snap)
	fb.axIdentities[174] = menubar.AXIdentity{PID: 87862, AppName: "Tailscale", BundleID: "io.tailscale.ipn.macsys"}
	fb.axIdentities[9494] = menubar.AXIdentity{PID: 81689, AppName: "Tuck", BundleID: "dev.pocketlake.tuck"}
	fb.icons[174] = menubar.CapturedIcon{PNGData: []byte{0x89, 0x50, 0x4E, 0x47, 0x01}, HasRealPixels: false, Source: "fallback"}
	fb.icons[25] = menubar.CapturedIcon{PNGData: []byte{0x89, 0x50, 0x4E, 0x47, 0x02}, HasRealPixels: true, Source: "live"}
	for i := 0; i < 8; i++ {
		fb.icons[uint32(700+i)] = menubar.CapturedIcon{
			PNGData:       nil,
			HasRealPixels: false,
			EmptyOnScreen: true,
			Source:        "empty_on_screen",
		}
	}

	p := menubar.NewWithBackend(plugin.HostCallbacks{}, false, fb)
	defer func() { _ = p.Close() }()

	if err := p.Activate(); err != nil {
		t.Fatalf("Activate: %v", err)
	}
	// Preview is hidden -> wait briefly for async AX, and verify 0 pixel captures occurred in background.
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		st := p.Status()
		tuckGone := true
		tsResolved := false
		for _, it := range st.LiveItems {
			if it.WindowID == 9494 {
				tuckGone = false
			}
			if it.WindowID == 174 && it.AppName == "Tailscale" {
				tsResolved = true
			}
		}
		if tuckGone && tsResolved {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	fb.mu.Lock()
	bgCaps := len(fb.captureCalls)
	fb.mu.Unlock()
	if bgCaps != 0 {
		t.Fatalf("expected 0 background pixel captures before preview opens, got %d", bgCaps)
	}

	// Now open preview -> triggers on-demand icon capture which verifies and prunes all 8 empty on-screen ghosts!
	p.SetPreviewVisible(true)
	deadline = time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		st := p.Status()
		if len(st.LiveItems) == 2 && len(st.LiveItems[0].PNGData) > 0 && len(st.LiveItems[1].PNGData) > 0 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}

	st := p.Status()
	if len(st.LiveItems) != 2 {
		t.Fatalf("expected exactly 2 real items (Tailscale + Wi-Fi) after pruning Tuck self + 8 empty ghosts, got %d: %+v", len(st.LiveItems), st.LiveItems)
	}
	if st.LiveItems[0].WindowID != 174 || st.LiveItems[0].Owner != "Tailscale" || st.LiveItems[0].Zone != "hidden" {
		t.Fatalf("unexpected hidden item: %+v", st.LiveItems[0])
	}
	if st.LiveItems[1].WindowID != 25 || st.LiveItems[1].Owner != "Wi-Fi" || st.LiveItems[1].Zone != "visible" {
		t.Fatalf("unexpected visible item: %+v", st.LiveItems[1])
	}
}

type gatedAXBackend struct {
	*fakeBackend
	axStarted chan struct{}
	releaseAX chan struct{}
	axOnce    sync.Once
}

func (g *gatedAXBackend) ResolveAXIdentities(timeoutMs int) (map[uint32]menubar.AXIdentity, error) {
	g.axOnce.Do(func() {
		close(g.axStarted)
		<-g.releaseAX
	})
	return g.fakeBackend.ResolveAXIdentities(timeoutMs)
}

func TestAXResolveLatePrunesHelperAndRefreshesStaleFallbackIcon(t *testing.T) {
	snap := menubar.LiveSnapshot{
		DisplayID:            1,
		ScreenCaptureAccess:  true,
		AccessibilityTrusted: true,
		SeparatorFound:       true,
		SeparatorX:           1253,
		SeparatorWidth:       26,
		SeparatorOnScreen:    true,
		SpacerFound:          true,
		SpacerX:              -3763,
		SpacerWidth:          5016,
		SpacerOrderValid:     true,
		ScreenOriginX:        0,
		ScreenWidth:          1728,
		Items: []menubar.LiveMenuItem{
			{ID: "cc::w174", IdentityKey: "Control Center::Item-0::#0", WindowID: 174, Owner: "Control Center", Title: "Item-0", X: -3989, Width: 38, Height: 33, OnScreen: false},
			{ID: "cc::w601", IdentityKey: "Control Center::Item-0::#1", WindowID: 601, Owner: "Control Center", Title: "Item-0", X: 1320, Width: 38, Height: 33, OnScreen: true},
		},
	}
	fb := newFakeBackend(snap)
	// Initially (before AX resolves), 174 only gets a placeholder fallback and 601 resolves later as Lark Helper.
	fb.icons[174] = menubar.CapturedIcon{PNGData: []byte{0x01, 0x02}, HasRealPixels: false, Source: "fallback"}
	fb.icons[601] = menubar.CapturedIcon{PNGData: []byte{0x03, 0x04}, HasRealPixels: false, Source: "fallback"}
	fb.axIdentities[174] = menubar.AXIdentity{PID: 87862, AppName: "Tailscale", BundleID: "io.tailscale.ipn.macsys"}
	fb.axIdentities[601] = menubar.AXIdentity{PID: 99100, AppName: "Lark Helper (Renderer)", BundleID: "com.electron.lark.helper"}

	gb := &gatedAXBackend{
		fakeBackend: fb,
		axStarted:   make(chan struct{}),
		releaseAX:   make(chan struct{}),
	}
	p := menubar.NewWithBackend(plugin.HostCallbacks{}, false, gb)
	defer func() { _ = p.Close() }()

	if err := p.Activate(); err != nil {
		t.Fatalf("Activate: %v", err)
	}
	<-gb.axStarted

	// Preview opens BEFORE AX completes -> captures initial fallback icon for 174.
	p.SetPreviewVisible(true)
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		fb.mu.Lock()
		n := len(fb.captureCalls)
		fb.mu.Unlock()
		if n >= 1 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}

	// Now swap backend icon for 174 to the resolved Tailscale icon and unblock AX.
	fb.mu.Lock()
	fb.icons[174] = menubar.CapturedIcon{PNGData: []byte{0x89, 0x50, 0x4E, 0x47, 0xAA}, HasRealPixels: false, Source: "fallback"}
	fb.mu.Unlock()
	close(gb.releaseAX)

	deadline = time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		st := p.Status()
		if len(st.LiveItems) == 1 &&
			st.LiveItems[0].WindowID == 174 &&
			st.LiveItems[0].Owner == "Tailscale" &&
			slices.Equal(st.LiveItems[0].PNGData, []byte{0x89, 0x50, 0x4E, 0x47, 0xAA}) {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("expected Lark Helper (601) pruned and Tailscale (174) icon refreshed after late AX resolve, got %+v", p.Status().LiveItems)
}

func TestCaptureFailureNeverDropsNormalIconAndTransientEmptyRecoversOnRefresh(t *testing.T) {
	snap := menubar.LiveSnapshot{
		DisplayID:            1,
		ScreenCaptureAccess:  true,
		AccessibilityTrusted: true,
		SeparatorFound:       true,
		SeparatorX:           1253,
		SeparatorWidth:       26,
		SeparatorOnScreen:    true,
		ScreenOriginX:        0,
		ScreenWidth:          1728,
		Items: []menubar.LiveMenuItem{
			{ID: "app1", IdentityKey: "com.example.tool::Item-0::#0", WindowID: 801, Owner: "ExampleTool", AppName: "ExampleTool", BundleID: "com.example.tool", Title: "Item-0", X: 1320, Width: 34, Height: 33, OnScreen: true},
			{ID: "blink1", IdentityKey: "com.example.blink::Item-0::#0", WindowID: 802, Owner: "BlinkTool", AppName: "BlinkTool", BundleID: "com.example.blink", Title: "Item-0", X: 1360, Width: 34, Height: 33, OnScreen: true},
		},
	}
	fb := newFakeBackend(snap)
	// 801 suffers a transient capture failure (EmptyOnScreen=false, Source="capture_failed"): MUST NOT be dropped!
	fb.icons[801] = menubar.CapturedIcon{PNGData: nil, HasRealPixels: false, EmptyOnScreen: false, Source: "capture_failed"}
	// 802 momentarily renders fully transparent (EmptyOnScreen=true): hidden temporarily, must recover on RefreshLiveItems!
	fb.icons[802] = menubar.CapturedIcon{PNGData: nil, HasRealPixels: false, EmptyOnScreen: true, Source: "empty_on_screen"}

	p := menubar.NewWithBackend(plugin.HostCallbacks{}, false, fb)
	defer func() { _ = p.Close() }()

	if err := p.Activate(); err != nil {
		t.Fatalf("Activate: %v", err)
	}
	p.SetPreviewVisible(true)

	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		fb.mu.Lock()
		n := len(fb.captureCalls)
		fb.mu.Unlock()
		st := p.Status()
		if n >= 1 && len(st.LiveItems) == 1 && st.LiveItems[0].WindowID == 801 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	st := p.Status()
	if len(st.LiveItems) != 1 || st.LiveItems[0].WindowID != 801 {
		t.Fatalf("capture_failed item 801 must stay visible while verified transparent 802 is hidden; got %+v", st.LiveItems)
	}

	// Now both 801 and 802 draw real pixels; RefreshLiveItems MUST re-verify and restore 802!
	fb.mu.Lock()
	fb.icons[801] = menubar.CapturedIcon{PNGData: []byte{0x89, 0x50, 0x4E, 0x47, 0x11}, HasRealPixels: true, EmptyOnScreen: false, Source: "live"}
	fb.icons[802] = menubar.CapturedIcon{PNGData: []byte{0x89, 0x50, 0x4E, 0x47, 0x22}, HasRealPixels: true, EmptyOnScreen: false, Source: "live"}
	fb.mu.Unlock()

	p.RefreshLiveItems()
	deadline = time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		st = p.Status()
		if len(st.LiveItems) == 2 && st.LiveItems[0].HasRealPixels && st.LiveItems[1].HasRealPixels {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("expected both 801 and recovered 802 with real pixels after RefreshLiveItems, got %+v", p.Status().LiveItems)
}

func TestSameSlotEmptyShellNeverEvictsRealIconRegardlessOfWIDOrder(t *testing.T) {
	for _, tc := range []struct {
		name     string
		shellWID uint32
		realWID  uint32
	}{
		{"low_wid_shell_vs_high_wid_real", 100, 500},
		{"high_wid_shell_vs_low_wid_real", 500, 100},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Native geometry preserves BOTH same-slot on-screen candidates before pixel/AX evidence.
			snap := menubar.LiveSnapshot{
				DisplayID:            1,
				ScreenCaptureAccess:  true,
				AccessibilityTrusted: true,
				SeparatorFound:       true,
				SeparatorX:           1253,
				SeparatorWidth:       26,
				SeparatorOnScreen:    true,
				ScreenOriginX:        0,
				ScreenWidth:          1728,
				Items: []menubar.LiveMenuItem{
					{ID: "slot-low", IdentityKey: "Control Center::Item-0::#0", WindowID: 100, Owner: "Control Center", Title: "Item-0", X: 1348, Width: 38, Height: 33, OnScreen: true},
					{ID: "slot-high", IdentityKey: "Control Center::Item-0::#1", WindowID: 500, Owner: "Control Center", Title: "Item-0", X: 1348, Width: 38, Height: 33, OnScreen: true},
				},
			}
			fb := newFakeBackend(snap)
			fb.icons[tc.shellWID] = menubar.CapturedIcon{PNGData: nil, HasRealPixels: false, EmptyOnScreen: true, Source: "empty_on_screen"}
			fb.icons[tc.realWID] = menubar.CapturedIcon{PNGData: []byte{0x89, 0x50, 0x4E, 0x47, 0x77}, HasRealPixels: true, EmptyOnScreen: false, Source: "live"}

			p := menubar.NewWithBackend(plugin.HostCallbacks{}, false, fb)
			defer func() { _ = p.Close() }()

			if err := p.Activate(); err != nil {
				t.Fatalf("Activate: %v", err)
			}
			p.SetPreviewVisible(true)

			deadline := time.Now().Add(time.Second)
			for time.Now().Before(deadline) {
				st := p.Status()
				if len(st.LiveItems) == 1 && st.LiveItems[0].WindowID == tc.realWID && st.LiveItems[0].HasRealPixels {
					return
				}
				time.Sleep(5 * time.Millisecond)
			}
			t.Fatalf("expected real icon wid=%d to survive same-slot shell wid=%d, got %+v", tc.realWID, tc.shellWID, p.Status().LiveItems)
		})
	}
}
