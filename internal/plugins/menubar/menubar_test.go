package menubar_test

import (
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pocketlake/tuck/internal/config"
	"github.com/pocketlake/tuck/internal/plugin"
	"github.com/pocketlake/tuck/internal/plugins/menubar"
)

type mockBackend struct {
	mu          sync.Mutex
	snap        menubar.LiveSnapshot
	ctrlCalls   []ctrlCall
	dragCalls   []dragCall
	onDrag      func(attempt int, call dragCall, snap *menubar.LiveSnapshot) error
	mouseInBar  bool
	toggleCB    func()
	dragAttempt int
}

type ctrlCall struct {
	enabled   bool
	collapsed bool
	style     string
	trigger   string
}

type dragCall struct {
	fromX, fromY, toX, toY, steps int
}

func (m *mockBackend) SetController(enabled, collapsed bool, style, trigger string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.ctrlCalls = append(m.ctrlCalls, ctrlCall{enabled, collapsed, style, trigger})
	if !enabled {
		m.snap.SeparatorFound = false
		m.snap.SpacerFound = false
		return
	}
	wasCollapsed := m.snap.SpacerWidth > 100
	if collapsed {
		if !wasCollapsed {
			prevSpacerX := m.snap.SpacerX
			for i := range m.snap.Items {
				if m.snap.Items[i].X+m.snap.Items[i].Width/2 < prevSpacerX {
					m.snap.Items[i].X -= 5000
					m.snap.Items[i].OnScreen = false
				}
			}
		}
		m.snap.SpacerWidth = 5000
		if m.snap.SeparatorFound {
			m.snap.SpacerX = m.snap.SeparatorX - 5000
		}
	} else {
		if wasCollapsed {
			prevSpacerX := m.snap.SpacerX
			for i := range m.snap.Items {
				if m.snap.Items[i].X+m.snap.Items[i].Width/2 < prevSpacerX {
					m.snap.Items[i].X += 5000
					m.snap.Items[i].OnScreen = true
				}
			}
		}
		m.snap.SpacerWidth = 16
		if m.snap.SeparatorFound {
			m.snap.SpacerX = m.snap.SeparatorX - 16
		}
	}
}

func (m *mockBackend) DiscoverSnapshot(includeIcons bool) menubar.LiveSnapshot {
	_ = includeIcons
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := m.snap
	cp.Items = slices.Clone(m.snap.Items)
	return cp
}

func (m *mockBackend) CmdDrag(fromX, fromY, toX, toY, steps int) error {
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

func (m *mockBackend) IsMouseInBar() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.mouseInBar
}

func (m *mockBackend) RegisterToggleCallback(fn func()) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.toggleCB = fn
}

func TestMenuBarClassifyZoneAndSeparatorTruth(t *testing.T) {
	snap := menubar.LiveSnapshot{
		SeparatorFound: true,
		SeparatorX:     900,
		SeparatorWidth: 26,
	}
	// Left of separator is ALWAYS hidden even when temporarily expanded on-screen.
	if got := menubar.ClassifyZone(850, snap, true); got != "hidden" {
		t.Fatalf("left of separator on-screen got %q, want hidden", got)
	}
	if got := menubar.ClassifyZone(-200, snap, false); got != "hidden" {
		t.Fatalf("off-screen left of separator got %q, want hidden", got)
	}
	// Right of separator is ALWAYS visible even if crowded behind a notch (onScreen=false).
	if got := menubar.ClassifyZone(950, snap, true); got != "visible" {
		t.Fatalf("right of separator on-screen got %q, want visible", got)
	}
	if got := menubar.ClassifyZone(940, snap, false); got != "visible" {
		t.Fatalf("right of separator notch-clipped got %q, want visible", got)
	}
	// When spacer is present and valid, ONLY items strictly left of SpacerX are truly hidden by spacer.
	snapWithSpacer := menubar.LiveSnapshot{
		SeparatorFound:   true,
		SeparatorX:       900,
		SeparatorWidth:   26,
		SpacerFound:      true,
		SpacerX:          884,
		SpacerWidth:      16,
		SpacerOrderValid: true,
	}
	if got := menubar.ClassifyZone(860, snapWithSpacer, true); got != "hidden" {
		t.Fatalf("left of spacer got %q, want hidden", got)
	}
	if got := menubar.ClassifyZone(892, snapWithSpacer, true); got != "visible" {
		t.Fatalf("wedged between spacer and separator got %q, want visible (truthful)", got)
	}

	// Without separator, falls back to onScreen.
	noSep := menubar.LiveSnapshot{SeparatorFound: false}
	if got := menubar.ClassifyZone(100, noSep, true); got != "visible" {
		t.Fatalf("no separator on-screen got %q, want visible", got)
	}
	if got := menubar.ClassifyZone(-100, noSep, false); got != "hidden" {
		t.Fatalf("no separator off-screen got %q, want hidden", got)
	}
}

func TestMenuBarComputeDragPlanPrimaryNotchAndSecondary(t *testing.T) {
	primarySnap := menubar.LiveSnapshot{
		SeparatorFound:    true,
		SeparatorX:        960,
		SeparatorY:        0,
		SeparatorWidth:    26,
		SeparatorHeight:   33,
		SeparatorOnScreen: true,
		SpacerFound:       true,
		SpacerX:           944,
		SpacerWidth:       16,
		SpacerOrderValid:  true,
		ScreenWidth:       1470,
		NotchLeftX:        646,
		NotchRightX:       825,
	}
	docker := menubar.LiveMenuItem{
		ID:       "docker",
		Owner:    "Docker Desktop",
		X:        1075,
		Y:        0,
		Width:    44,
		Height:   33,
		OnScreen: true,
	}

	plan, err := menubar.ComputeDragPlan(docker, primarySnap, true, false)
	if err != nil {
		t.Fatalf("ComputeDragPlan toHidden: %v", err)
	}
	if plan.FromX != 1097 || plan.FromY != 16 || plan.ToY != 16 {
		t.Fatalf("unexpected drag start/y: %+v", plan)
	}
	if plan.ToX >= primarySnap.SpacerX || plan.ToX < primarySnap.NotchRightX {
		t.Fatalf("expected ToX strictly left of spacer (%d) and right of notch (%d), got %d",
			primarySnap.SpacerX, primarySnap.NotchRightX, plan.ToX)
	}

	// Negative-origin external monitor (placed to the left of primary display) must compute valid coordinates.
	negSnap := menubar.LiveSnapshot{
		SeparatorFound:    true,
		SeparatorX:        -1922,
		SeparatorY:        -1080,
		SeparatorWidth:    26,
		SeparatorHeight:   30,
		SeparatorOnScreen: true,
		SpacerFound:       true,
		SpacerX:           -1938,
		SpacerWidth:       16,
		SpacerOrderValid:  true,
		ScreenOriginX:     -3640,
		ScreenWidth:       2560,
	}
	negItem := menubar.LiveMenuItem{
		ID:       "wechat",
		Owner:    "WeChat",
		X:        -1759,
		Y:        -1080,
		Width:    38,
		Height:   30,
		OnScreen: true,
	}
	negPlan, err := menubar.ComputeDragPlan(negItem, negSnap, true, false)
	if err != nil {
		t.Fatalf("ComputeDragPlan negative-origin monitor: %v", err)
	}
	if negPlan.ToX >= negSnap.SpacerX || negPlan.ToX < negSnap.ScreenOriginX+8 {
		t.Fatalf("unexpected negative-origin ToX: %+v", negPlan)
	}

	// Notch-blocked separator with secondary display fallback must choose secondary coordinates.
	notchBlocked := menubar.LiveSnapshot{
		SeparatorFound:    true,
		SeparatorX:        564,
		SeparatorWidth:    26,
		SeparatorOnScreen: false,
		ScreenWidth:       1470,
		NotchLeftX:        646,
		NotchRightX:       825,
		AltDragAvailable:  true,
		AltSepX:           3170,
		AltSepY:           -1080,
		AltSepWidth:       26,
		AltSepHeight:      30,
	}
	dockerAlt := docker
	dockerAlt.AltOnScreen = true
	dockerAlt.AltX = 3655
	dockerAlt.AltY = -1065

	altPlan, err := menubar.ComputeDragPlan(dockerAlt, notchBlocked, true, false)
	if err != nil {
		t.Fatalf("ComputeDragPlan alt fallback: %v", err)
	}
	if !altPlan.UsingAlt || altPlan.FromX != 3655 || altPlan.FromY != -1065 || altPlan.ToY != -1065 || altPlan.ToX >= 3170 {
		t.Fatalf("unexpected secondary display drag plan: %+v", altPlan)
	}

	// Notch-blocked separator WITHOUT secondary display must fail closed with clear message.
	notchNoAlt := notchBlocked
	notchNoAlt.AltDragAvailable = false
	if _, err := menubar.ComputeDragPlan(docker, notchNoAlt, true, false); err == nil {
		t.Fatalf("expected error when separator is hidden behind notch with no secondary display")
	}
}

func TestMenuBarMoveLiveItemFailClosedNoFakeSuccess(t *testing.T) {
	baseSnap := menubar.LiveSnapshot{
		ScreenCaptureAccess:  true,
		AccessibilityTrusted: false,
		SeparatorFound:       true,
		SeparatorX:           950,
		SeparatorY:           0,
		SeparatorWidth:       26,
		SeparatorHeight:      33,
		SeparatorOnScreen:    true,
		SpacerFound:          true,
		SpacerX:              948,
		SpacerWidth:          0,
		SpacerOrderValid:     true,
		ScreenWidth:          1470,
		Items: []menubar.LiveMenuItem{
			{ID: "docker", WindowID: 101, Owner: "Docker Desktop", X: 1050, Y: 0, Width: 44, Height: 33, OnScreen: true},
			{ID: "clock", WindowID: 102, Owner: "时钟", Title: "Clock", X: 1320, Y: 0, Width: 150, Height: 33, OnScreen: true, Immovable: true},
		},
	}

	// 1. Accessibility denied -> fail closed, 0 drags, zone unchanged.
	mb := &mockBackend{snap: baseSnap}
	p := menubar.NewWithBackend(plugin.HostCallbacks{}, true, mb)
	p.SetTimingForTests(time.Millisecond, 5*time.Millisecond, time.Millisecond, time.Millisecond)
	defer func() { _ = p.Close() }()
	_ = p.Activate()

	if _, err := p.MoveLiveItem("docker", true); err == nil {
		t.Fatalf("expected MoveLiveItem to fail when Accessibility is not granted")
	}
	if len(mb.dragCalls) != 0 {
		t.Fatalf("expected 0 CmdDrag calls without Accessibility, got %d", len(mb.dragCalls))
	}
	if got := p.Status().LiveItems[0].Zone; got != "visible" {
		t.Fatalf("expected docker zone to remain visible on failure, got %q", got)
	}

	// 2. Immovable system item -> fail closed.
	mb.snap.AccessibilityTrusted = true
	p.RefreshLiveItems()
	if _, err := p.MoveLiveItem("clock", true); err == nil {
		t.Fatalf("expected MoveLiveItem to refuse immovable Clock item")
	}

	// 3. CmdDrag returns nil but macOS bounces icon back (coordinate doesn't cross separator) -> retries once, then fails closed!
	cfgSynced := false
	p.SetConfigSyncListener(func(config.MenuBarConfig) { cfgSynced = true })
	if _, err := p.MoveLiveItem("docker", true); err == nil {
		t.Fatalf("expected MoveLiveItem to fail closed when post-drag coordinates did not cross separator")
	}
	if len(mb.dragCalls) != 2 {
		t.Fatalf("expected 2 CmdDrag attempts (initial + 1 retry), got %d", len(mb.dragCalls))
	}
	if cfgSynced {
		t.Fatalf("must not persist config when physical drag verification failed")
	}
	if got := p.Status().LiveItems[0].Zone; got != "visible" {
		t.Fatalf("must not fake hidden zone after failed verification; got %q", got)
	}
	if p.Status().LastError == "" {
		t.Fatalf("expected Status.LastError to describe failure")
	}
}

func TestMenuBarMoveLiveItemExpandVerifyRetryAndPersist(t *testing.T) {
	mb := &mockBackend{
		snap: menubar.LiveSnapshot{
			ScreenCaptureAccess:  true,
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
				{ID: "docker", WindowID: 101, Owner: "Docker Desktop", X: 1050, Y: 0, Width: 44, Height: 33, OnScreen: true},
			},
		},
		onDrag: func(attempt int, call dragCall, snap *menubar.LiveSnapshot) error {
			// Simulate attempt 1 bouncing back, attempt 2 succeeding strictly left of spacer!
			if attempt == 2 && call.toX < snap.SpacerX {
				snap.Items[0].X = snap.SpacerX - 60
			}
			return nil
		},
	}

	p := menubar.NewWithBackend(plugin.HostCallbacks{}, true, mb)
	p.SetTimingForTests(time.Millisecond, 5*time.Millisecond, time.Millisecond, time.Millisecond)
	defer func() { _ = p.Close() }()

	var syncedCfg config.MenuBarConfig
	synced := false
	p.SetConfigSyncListener(func(c config.MenuBarConfig) {
		syncedCfg = c
		synced = true
	})

	if err := p.Activate(); err != nil {
		t.Fatalf("Activate: %v", err)
	}
	if !p.Status().Collapsed {
		t.Fatalf("expected initial collapsed=true")
	}

	note, err := p.MoveLiveItem("docker", true)
	if err != nil {
		t.Fatalf("MoveLiveItem expected success on retry, got error: %v", err)
	}
	if !strings.Contains(note, "隐藏区") {
		t.Fatalf("unexpected success note: %q", note)
	}
	if len(mb.dragCalls) != 2 {
		t.Fatalf("expected 2 drag attempts, got %d", len(mb.dragCalls))
	}
	// Verify temporary expand happened before drag, and re-collapse happened after drag!
	var sawExpand, sawReCollapse bool
	for _, c := range mb.ctrlCalls[1:] { // skip initial Activate call
		if !c.collapsed {
			sawExpand = true
		} else if sawExpand && c.collapsed {
			sawReCollapse = true
		}
	}
	if !sawExpand || !sawReCollapse {
		t.Fatalf("expected temporary expand before drag and re-collapse after, calls=%+v", mb.ctrlCalls)
	}
	if !synced || !slices.Contains(syncedCfg.HiddenItems, "Docker Desktop") {
		t.Fatalf("expected Docker Desktop persisted to HiddenItems, synced=%v hidden=%v", synced, syncedCfg.HiddenItems)
	}
	if got := p.Status().LiveItems[0].Zone; got != "hidden" {
		t.Fatalf("expected verified hidden zone, got %q", got)
	}
}

func TestMenuBarZoneMovesToggleAndLiveExclusion(t *testing.T) {
	cfg := config.DefaultMenuBarConfig()
	if !cfg.Enabled || !cfg.Collapsed || len(cfg.AlwaysVisible) == 0 || len(cfg.HiddenItems) == 0 {
		t.Fatalf("unexpected default MenuBarConfig: %+v", cfg)
	}

	moved := menubar.MoveItemBetweenZones(cfg, "Docker", false)
	if !slices.Contains(moved.AlwaysVisible, "Docker") || slices.Contains(moved.HiddenItems, "Docker") {
		t.Fatalf("expected Docker in AlwaysVisible only: vis=%v hid=%v", moved.AlwaysVisible, moved.HiddenItems)
	}

	moved = menubar.MoveItemBetweenZones(moved, "Wi-Fi", true)
	if slices.Contains(moved.AlwaysVisible, "Wi-Fi") || !slices.Contains(moved.HiddenItems, "Wi-Fi") {
		t.Fatalf("expected Wi-Fi in HiddenItems only: vis=%v hid=%v", moved.AlwaysVisible, moved.HiddenItems)
	}

	// Live read-only discovery check: verify Tuck's own separator/spacer/tray items are strictly excluded.
	p := menubar.New(plugin.HostCallbacks{}, false)
	defer func() { _ = p.Close() }()
	if err := p.Activate(); err != nil {
		t.Fatalf("Activate: %v", err)
	}
	st := p.Status()
	vis := st.VisibleLiveItems()
	hid := st.HiddenLiveItems()
	t.Logf("live macOS menu bar items: total=%d visible=%d hidden=%d sepFound=%v sepX=%d sepOnScreen=%v screenCap=%v ax=%v",
		len(st.LiveItems), len(vis), len(hid), st.SeparatorFound, st.SeparatorX, st.SeparatorOnScreen, st.ScreenCaptureAccess, st.AccessibilityTrusted)
	for _, it := range st.LiveItems {
		if it.BundleID == "dev.pocketlake.tuck" || it.AppName == "Tuck" ||
			strings.Contains(it.Title, ".tuck.menubar.") {
			t.Fatalf("Tuck own status item leaked into managed LiveItems: %+v", it)
		}
	}

	// Headless enableNativeItems=false MUST fail closed on MoveLiveItem (no fake zone mutation).
	for _, it := range st.LiveItems {
		if !it.Immovable {
			beforeZone := it.Zone
			if _, err := p.MoveLiveItem(it.ID, beforeZone != "hidden"); err == nil {
				t.Fatalf("expected MoveLiveItem to fail closed when enableNativeItems=false")
			}
			for _, after := range p.Status().LiveItems {
				if after.ID == it.ID && after.Zone != beforeZone {
					t.Fatalf("zone mutated despite failure: before=%s after=%s", beforeZone, after.Zone)
				}
			}
			break
		}
	}

	if !p.Status().Collapsed {
		t.Fatalf("expected initial collapsed=true")
	}
	if collapsed := p.ToggleCollapsed(); collapsed {
		t.Fatalf("expected collapsed=false after toggle")
	}
	if collapsed := p.ToggleCollapsed(); !collapsed {
		t.Fatalf("expected collapsed=true after second toggle")
	}
}
