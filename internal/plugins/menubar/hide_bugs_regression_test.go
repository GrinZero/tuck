package menubar_test

import (
	"encoding/json"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pocketlake/tuck/internal/config"
	"github.com/pocketlake/tuck/internal/plugin"
	"github.com/pocketlake/tuck/internal/plugins/menubar"
)

func TestAutoRepairInvertedSpacerOrderBeforeMove(t *testing.T) {
	// Real macOS 26 failure scenario: Control Center placed spacer (x=1030) to the RIGHT
	// of separator (x=994), causing SpacerOrderValid=false. Tuck must auto-repair via
	// MoveWindowAnchored(spacer -> leftOf(separator)) and then complete the user's hide move.
	snap := menubar.LiveSnapshot{
		AccessibilityTrusted: true,
		DisplayID:            1,
		SeparatorFound:       true,
		SeparatorWindowID:    15246,
		SeparatorOwnerPID:    84362,
		SeparatorX:           994,
		SeparatorY:           0,
		SeparatorWidth:       34,
		SeparatorHeight:      33,
		SeparatorOnScreen:    true,
		SpacerFound:          true,
		SpacerWindowID:       15247,
		SpacerOwnerPID:       84362,
		SpacerX:              1030, // INVERTED: strictly right of separator!
		SpacerY:              0,
		SpacerWidth:          16,
		SpacerHeight:         33,
		SpacerOnScreen:       true,
		SpacerOrderValid:     false,
		ScreenOriginX:        0,
		ScreenWidth:          1728,
		Items: []menubar.LiveMenuItem{
			{
				ID:          "wechat",
				IdentityKey: "com.tencent.xinWeChat::Item-0::#0",
				WindowID:    13605,
				SourcePID:   50425,
				OwnerPID:    84362,
				Owner:       "WeChat",
				BundleID:    "com.tencent.xinWeChat",
				Title:       "Item-0",
				X:           1132,
				Y:           0,
				Width:       56,
				Height:      33,
				OnScreen:    true,
				Zone:        "visible",
			},
		},
	}

	b := newIceFakeBackend(snap)
	b.onWinMove = func(call iceMoveCall, s *menubar.LiveSnapshot) error {
		// Step 1: auto-repair moves spacer left of separator.
		if call.srcWID == s.SpacerWindowID && call.targetWID == s.SeparatorWindowID && call.placeLeft {
			s.SpacerX = s.SeparatorX - 16
			s.SpacerWidth = 16
			s.SpacerOrderValid = true
			return nil
		}
		// Step 2: move WeChat left of spacer.
		if call.srcWID == 13605 && call.targetWID == s.SpacerWindowID && call.placeLeft {
			s.Items[0].X = s.SpacerX - s.Items[0].Width
			s.Items[0].Zone = "hidden"
			return nil
		}
		return errors.New("unexpected move call")
	}

	p := menubar.NewWithBackend(plugin.HostCallbacks{}, true, b)
	p.SetTimingForTests(time.Millisecond, 15*time.Millisecond, time.Millisecond, time.Millisecond)
	var savedCfg config.MenuBarConfig
	p.SetConfigSyncListener(func(cfg config.MenuBarConfig) {
		savedCfg = cfg
	})
	if err := p.Activate(); err != nil {
		t.Fatalf("Activate failed: %v", err)
	}
	defer p.Close()

	// Wait briefly for any async startup repair or execute move directly.
	_, err := p.ExecuteMoveIntent(menubar.MoveIntent{
		ItemKey:       "com.tencent.xinWeChat::Item-0::#0",
		WindowID:      13605,
		TargetSection: menubar.SectionHidden,
		Source:        "click",
	})
	if err != nil {
		t.Fatalf("ExecuteMoveIntent should auto-repair inverted spacer order and succeed, got err: %v", err)
	}

	b.mu.Lock()
	calls := append([]iceMoveCall(nil), b.winMoveCalls...)
	b.mu.Unlock()
	if len(calls) < 2 {
		t.Fatalf("expected at least 2 window moves (repair spacer + hide WeChat), got %+v", calls)
	}
	if calls[0].srcWID != 15247 || calls[0].targetWID != 15246 || !calls[0].placeLeft || calls[0].ownerPID != 84362 {
		t.Fatalf("first call must repair spacer leftOf(separator), got %+v", calls[0])
	}
	last := calls[len(calls)-1]
	if last.srcWID != 13605 || last.targetWID != 15247 || !last.placeLeft {
		t.Fatalf("last call must move WeChat leftOf(spacer), got %+v", last)
	}
	if len(savedCfg.HiddenItems) != 1 {
		t.Fatalf("expected WeChat persisted in HiddenItems, got %v", savedCfg.HiddenItems)
	}
}

func TestOutOfOrderAlwaysHiddenDoesNotMisclassifyVisibleOrHidden(t *testing.T) {
	// If always_hidden_spacer accidentally sits to the RIGHT of separator (x=1200 > sepX=994),
	// ClassifyZone MUST NOT falsely classify every Visible/Hidden item as always_hidden.
	snap := menubar.LiveSnapshot{
		SeparatorFound:          true,
		SeparatorX:              994,
		SpacerFound:             true,
		SpacerX:                 978,
		SpacerOrderValid:        true,
		AlwaysHiddenSepFound:    true,
		AlwaysHiddenSepX:        1184,
		AlwaysHiddenSpacerFound: true,
		AlwaysHiddenSpacerX:     1200,
	}
	if menubar.IsAlwaysHiddenOrderValid(snap) {
		t.Fatal("expected IsAlwaysHiddenOrderValid == false when ahSpacer sits right of separator")
	}
	if got := menubar.ClassifyZone(1100, snap, true); got != string(menubar.SectionVisible) {
		t.Fatalf("visible item at x=1100 got %q, want visible", got)
	}
	if got := menubar.ClassifyZone(900, snap, true); got != string(menubar.SectionHidden) {
		t.Fatalf("hidden item at x=900 got %q, want hidden", got)
	}
}

func TestReconcileTransientFailureDoesNotPoisonRemainingItems(t *testing.T) {
	snap := menubar.LiveSnapshot{
		AccessibilityTrusted: true,
		DisplayID:            1,
		SeparatorFound:       true,
		SeparatorWindowID:    15246,
		SeparatorOwnerPID:    84362,
		SeparatorX:           994,
		SeparatorWidth:       34,
		SeparatorOnScreen:    true,
		SpacerFound:          true,
		SpacerWindowID:       15247,
		SpacerOwnerPID:       84362,
		SpacerX:              978,
		SpacerWidth:          16,
		SpacerOrderValid:     true,
		ScreenOriginX:        0,
		ScreenWidth:          1728,
		Items: []menubar.LiveMenuItem{
			{ID: "wechat", IdentityKey: "com.tencent.xinWeChat::Item-0::#0", WindowID: 101, OwnerPID: 84362, Owner: "WeChat", BundleID: "com.tencent.xinWeChat", Title: "Item-0", X: 1100, Width: 40, OnScreen: true, Zone: "visible"},
			{ID: "feishu", IdentityKey: "com.electron.lark::Item-0::#0", WindowID: 102, OwnerPID: 84362, Owner: "Feishu", BundleID: "com.electron.lark", Title: "Item-0", X: 1150, Width: 40, OnScreen: true, Zone: "visible"},
		},
	}

	b := newIceFakeBackend(snap)
	failFirst := true
	b.onWinMove = func(call iceMoveCall, s *menubar.LiveSnapshot) error {
		if failFirst {
			failFirst = false
			return errors.New("user_intervened")
		}
		for i := range s.Items {
			if s.Items[i].WindowID == call.srcWID {
				s.Items[i].X = s.SpacerX - 120 + i*44
				s.Items[i].Zone = "hidden"
				return nil
			}
		}
		return errors.New("not found")
	}

	p := menubar.NewWithBackend(plugin.HostCallbacks{}, true, b)
	p.SetTimingForTests(time.Millisecond, 10*time.Millisecond, time.Millisecond, time.Millisecond)
	p.SetIdleTimingForTests(0, 10*time.Second, 10*time.Second, 0, 50*time.Millisecond)
	if err := p.Activate(); err != nil {
		t.Fatalf("Activate failed: %v", err)
	}
	defer p.Close()

	cfg := config.DefaultMenuBarConfig()
	cfg.HiddenItems = []string{"com.tencent.xinWeChat::Item-0::#0", "com.electron.lark::Item-0::#0"}
	raw, _ := json.Marshal(cfg)
	if err := p.ApplyConfig(raw); err != nil {
		t.Fatalf("ApplyConfig failed: %v", err)
	}

	// Pass 1 hits transient user_intervened on WeChat and aborts cleanly.
	if moved := p.ReconcileSavedZones("pass1"); moved != 0 {
		t.Fatalf("pass1 moved = %d, want 0 after transient user_intervened", moved)
	}
	// Pass 2 must retry BOTH WeChat and Feishu (neither may be poisoned in reconcileAttempted!).
	if moved := p.ReconcileSavedZones("pass2"); moved != 2 {
		t.Fatalf("pass2 moved = %d, want 2 (transient failure must not poison remaining items)", moved)
	}
}

func TestManualSysDragZoneChangeSyncsConfigWithoutRevert(t *testing.T) {
	snap := menubar.LiveSnapshot{
		AccessibilityTrusted: true,
		DisplayID:            1,
		SeparatorFound:       true,
		SeparatorWindowID:    15246,
		SeparatorX:           994,
		SeparatorWidth:       34,
		SeparatorOnScreen:    true,
		SpacerFound:             true,
		SpacerWindowID:          15247,
		SpacerX:                 978,
		SpacerWidth:             16,
		SpacerOrderValid:        true,
		AlwaysHiddenSepFound:    true,
		AlwaysHiddenSepX:        860,
		AlwaysHiddenSpacerFound: true,
		AlwaysHiddenSpacerX:     840,
		ScreenOriginX:           0,
		ScreenWidth:             1728,
		Items: []menubar.LiveMenuItem{
			{ID: "wechat", IdentityKey: "com.tencent.xinWeChat::Item-0::#0", WindowID: 101, OwnerPID: 84362, Owner: "WeChat", BundleID: "com.tencent.xinWeChat", Title: "Item-0", X: 900, Width: 40, OnScreen: true, Zone: "hidden"},
		},
	}

	b := newIceFakeBackend(snap)
	p := menubar.NewWithBackend(plugin.HostCallbacks{}, true, b)
	p.SetTimingForTests(time.Millisecond, 10*time.Millisecond, time.Millisecond, time.Millisecond)

	syncedCh := make(chan config.MenuBarConfig, 2)
	p.SetConfigSyncListener(func(cfg config.MenuBarConfig) {
		syncedCh <- cfg
	})
	if err := p.Activate(); err != nil {
		t.Fatalf("Activate failed: %v", err)
	}
	defer p.Close()

	cfg := config.DefaultMenuBarConfig()
	cfg.HiddenItems = []string{"com.tencent.xinWeChat::Item-0::#0"}
	raw, _ := json.Marshal(cfg)
	_ = p.ApplyConfig(raw)

	// User starts manual macOS Cmd+Drag and moves WeChat back into Visible.
	p.HandleNativeEvent(menubar.NativeEvent{Type: "sys_drag_start", Source: "cmd_drag"})
	b.mu.Lock()
	b.snap.Items[0].X = 1120
	b.snap.Items[0].Zone = "visible"
	b.mu.Unlock()
	p.HandleNativeEvent(menubar.NativeEvent{Type: "sys_drag_end", Source: "cmd_drag"})

	select {
	case updated := <-syncedCh:
		if len(updated.HiddenItems) != 0 {
			t.Fatalf("expected WeChat removed from HiddenItems after manual Cmd+Drag to Visible, got %v", updated.HiddenItems)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for manual Cmd+Drag zone sync to persist config")
	}
}

func TestToggleAlwaysHiddenCollapsedAndOptionClickEvent(t *testing.T) {
	snap := menubar.LiveSnapshot{
		AccessibilityTrusted:    true,
		SeparatorFound:          true,
		SeparatorX:              994,
		SeparatorOnScreen:       true,
		SpacerFound:             true,
		SpacerX:                 978,
		SpacerOrderValid:        true,
		AlwaysHiddenSepFound:    true,
		AlwaysHiddenSepX:        962,
		AlwaysHiddenSpacerFound: true,
		AlwaysHiddenSpacerX:     946,
	}
	b := newIceFakeBackend(snap)
	p := menubar.NewWithBackend(plugin.HostCallbacks{}, true, b)
	p.SetTimingForTests(time.Millisecond, 10*time.Millisecond, time.Millisecond, time.Millisecond)
	if err := p.Activate(); err != nil {
		t.Fatalf("Activate failed: %v", err)
	}
	defer p.Close()

	// 1. Inline mode: Option-click toggles AlwaysHiddenCollapsed & expands Hidden too.
	cfg := config.DefaultMenuBarConfig()
	cfg.ExpandMode = "inline"
	cfg.AlwaysHiddenEnabled = true
	cfg.Collapsed = true
	raw, _ := json.Marshal(cfg)
	_ = p.ApplyConfig(raw)

	p.HandleNativeEvent(menubar.NativeEvent{Type: "toggle_always_hidden", Source: "option_click"})
	st := p.Status()
	if st.AlwaysHiddenCollapsed || st.Collapsed {
		t.Fatalf("expected inline option-click to reveal Always-Hidden and Hidden, got ahCollapsed=%v collapsed=%v",
			st.AlwaysHiddenCollapsed, st.Collapsed)
	}
	p.HandleNativeEvent(menubar.NativeEvent{Type: "toggle_always_hidden", Source: "option_click"})
	if !p.Status().AlwaysHiddenCollapsed {
		t.Fatal("expected second option-click to re-collapse Always-Hidden")
	}

	// 2. Tuck Bar mode: Option-click opens Tuck Bar directly on Always-Hidden tab.
	cfg.ExpandMode = "tuck_bar"
	raw, _ = json.Marshal(cfg)
	_ = p.ApplyConfig(raw)

	p.HandleNativeEvent(menubar.NativeEvent{Type: "toggle_always_hidden", Source: "option_click", AnchorX: 994, AnchorY: 32})
	st = p.Status()
	if !st.TuckBar.Open || !st.TuckBar.ShowAlwaysHidden {
		t.Fatalf("expected Tuck Bar open on Always-Hidden tab, got open=%v showAH=%v", st.TuckBar.Open, st.TuckBar.ShowAlwaysHidden)
	}
	p.HandleNativeEvent(menubar.NativeEvent{Type: "toggle_always_hidden", Source: "option_click", AnchorX: 994, AnchorY: 32})
	if p.Status().TuckBar.Open {
		t.Fatal("expected second option-click in Tuck Bar mode to close Tuck Bar")
	}
}

func TestTriggerTuckBarItemKeepsMenuOpenWhenAutoCollapseOffAndRelievesNotch(t *testing.T) {
	snap := menubar.LiveSnapshot{
		AccessibilityTrusted: true,
		DisplayID:            1,
		SeparatorFound:       true,
		SeparatorWindowID:    15246,
		SeparatorX:           950,
		SeparatorWidth:       34,
		SeparatorOnScreen:    false,
		SpacerFound:          true,
		SpacerWindowID:       15247,
		SpacerX:              -4050,
		SpacerWidth:          5000,
		SpacerOrderValid:     true,
		ScreenOriginX:        0,
		ScreenWidth:          1728,
		NotchLeftX:           771,
		NotchRightX:          956,
		Items: []menubar.LiveMenuItem{
			{ID: "tailscale", IdentityKey: "io.tailscale.ipn.macsys::Item-0::#0", WindowID: 174, OwnerPID: 84362, Owner: "Tailscale", X: -4100, Width: 38, Height: 33, OnScreen: false, Zone: "hidden"},
		},
	}

	b := newIceFakeBackend(snap)
	// Simulate crowded notch: expanding spacer alone leaves item off-screen until compact relief runs.
	b.onOverride = func(call moveOverrideCall, s *menubar.LiveSnapshot) {
		if call.active && call.compactSep {
			s.Items[0].X = 960
			s.Items[0].OnScreen = true
		}
	}

	p := menubar.NewWithBackend(plugin.HostCallbacks{}, true, b)
	p.SetTimingForTests(time.Millisecond, 10*time.Millisecond, time.Millisecond, time.Millisecond)
	var compactCalls []bool
	p.SetTrayCompactor(func(compact bool) {
		compactCalls = append(compactCalls, compact)
	})
	if err := p.Activate(); err != nil {
		t.Fatalf("Activate failed: %v", err)
	}
	defer p.Close()

	// Disable AutoCollapse to verify TriggerTuckBarItem does NOT immediately re-collapse at 0ms.
	cfg := config.DefaultMenuBarConfig()
	cfg.ExpandMode = "tuck_bar"
	cfg.AutoCollapse = false
	raw, _ := json.Marshal(cfg)
	_ = p.ApplyConfig(raw)

	// Make SetController expand spacer without making item OnScreen (notch still crowded).
	b.mu.Lock()
	b.ctrlCalls = nil
	b.mu.Unlock()
	// Override normal SetController's OnScreen flip by placing item inside notch when expanded.
	origOnProbe := b.onProbe
	b.onProbe = func() {
		if origOnProbe != nil {
			origOnProbe()
		}
		b.mu.Lock()
		if b.snap.SpacerWidth <= 32 && len(b.overrideCalls) == 0 {
			b.snap.Items[0].OnScreen = false
		}
		b.mu.Unlock()
	}

	if err := p.TriggerTuckBarItem("io.tailscale.ipn.macsys::Item-0::#0"); err != nil {
		t.Fatalf("TriggerTuckBarItem failed: %v", err)
	}

	b.mu.Lock()
	clicks := len(b.clickCalls)
	ctrls := append([]menubar.ControllerState(nil), b.ctrlCalls...)
	ovrs := append([]moveOverrideCall(nil), b.overrideCalls...)
	b.mu.Unlock()

	if clicks != 1 {
		t.Fatalf("expected 1 ClickAt call, got %d", clicks)
	}
	if len(compactCalls) < 2 || !compactCalls[0] || compactCalls[len(compactCalls)-1] {
		t.Fatalf("expected tray compaction relief [true, false], got %v", compactCalls)
	}
	if len(ovrs) == 0 || ovrs[len(ovrs)-1].active {
		t.Fatalf("expected move override restored to active=false, got %+v", ovrs)
	}
	// The last SetController call immediately after TriggerTuckBarItem must still be expanded
	// (NOT instantly collapsed at 0ms, which would dismiss the user's popup menu!).
	if len(ctrls) == 0 || ctrls[len(ctrls)-1].HiddenCollapsed {
		t.Fatalf("TriggerTuckBarItem must not instantly re-collapse at 0ms while menu opens; ctrlCalls=%+v", ctrls)
	}
}

// =========================================================================
// Round 1 Blind Review Regression Tests (P1-1 through P1-8)
// =========================================================================

// P1-1: Background control-order repair must ALWAYS restore native spacer widths on every exit
// path (user_intervened, move error, already-ordered after expand with repaired=false, or success)
// and must re-probe settled geometry instead of writing back the expanded repair snapshot.
func TestBackgroundControlOrderRepairRestoresNativeWidthsOnAllExitPaths(t *testing.T) {
	baseInvertedSnap := func() menubar.LiveSnapshot {
		return menubar.LiveSnapshot{
			AccessibilityTrusted:    true,
			DisplayID:               1,
			SeparatorFound:          true,
			SeparatorWindowID:       15246,
			SeparatorOwnerPID:       84362,
			SeparatorX:              994,
			SeparatorWidth:          34,
			SeparatorOnScreen:       true,
			SpacerFound:             true,
			SpacerWindowID:          15247,
			SpacerOwnerPID:          84362,
			SpacerX:                 1030, // INVERTED
			SpacerWidth:             5000,
			SpacerOrderValid:        false,
			AlwaysHiddenSepFound:    true,
			AlwaysHiddenSepX:        960,
			AlwaysHiddenSpacerFound: true,
			AlwaysHiddenSpacerX:     944,
			AlwaysHiddenSpacerWidth: 5000,
			ScreenOriginX:           0,
			ScreenWidth:             1728,
		}
	}

	t.Run("user_intervened_restores_collapsed_widths", func(t *testing.T) {
		b := newIceFakeBackend(baseInvertedSnap())
		moveHit := make(chan struct{}, 1)
		b.onWinMove = func(call iceMoveCall, s *menubar.LiveSnapshot) error {
			select {
			case moveHit <- struct{}{}:
			default:
			}
			return errors.New("user_intervened")
		}
		p := menubar.NewWithBackend(plugin.HostCallbacks{}, true, b)
		p.SetTimingForTests(time.Millisecond, 10*time.Millisecond, time.Millisecond, time.Millisecond)
		if err := p.Activate(); err != nil {
			t.Fatalf("Activate failed: %v", err)
		}
		defer p.Close()

		// Trigger snapshot with inverted spacer so async background repair runs.
		p.RefreshLiveItems()
		select {
		case <-moveHit:
		case <-time.After(time.Second):
			t.Fatal("timed out waiting for background repair MoveWindowAnchored")
		}
		// Wait for defer cleanup to restore native widths and clear override.
		deadline := time.Now().Add(time.Second)
		for time.Now().Before(deadline) {
			b.mu.Lock()
			var lastCtrl menubar.ControllerState
			if len(b.ctrlCalls) > 0 {
				lastCtrl = b.ctrlCalls[len(b.ctrlCalls)-1]
			}
			var lastOvr moveOverrideCall
			if len(b.overrideCalls) > 0 {
				lastOvr = b.overrideCalls[len(b.overrideCalls)-1]
			}
			b.mu.Unlock()
			if lastCtrl.Enabled && lastCtrl.HiddenCollapsed && lastCtrl.AlwaysHiddenCollapsed && !lastOvr.active {
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
		b.mu.Lock()
		defer b.mu.Unlock()
		t.Fatalf("background repair failed to restore collapsed widths after user_intervened; ctrlCalls=%+v ovr=%+v", b.ctrlCalls, b.overrideCalls)
	})

	t.Run("order_recovers_after_expand_repaired_false_still_restores_widths", func(t *testing.T) {
		b := newIceFakeBackend(baseInvertedSnap())
		expandedSeen := atomic.Bool{}
		b.onProbe = func() {
			b.mu.Lock()
			// Once expanded (SpacerWidth <= 32), simulate macOS self-healing order so repaired=false.
			if b.snap.SpacerWidth <= 32 {
				expandedSeen.Store(true)
				b.snap.SpacerX = 978
				b.snap.SpacerOrderValid = true
			}
			b.mu.Unlock()
		}
		p := menubar.NewWithBackend(plugin.HostCallbacks{}, true, b)
		p.SetTimingForTests(time.Millisecond, 10*time.Millisecond, time.Millisecond, time.Millisecond)
		if err := p.Activate(); err != nil {
			t.Fatalf("Activate failed: %v", err)
		}
		defer p.Close()

		p.RefreshLiveItems()
		deadline := time.Now().Add(time.Second)
		for time.Now().Before(deadline) {
			b.mu.Lock()
			var lastCtrl menubar.ControllerState
			if len(b.ctrlCalls) > 0 {
				lastCtrl = b.ctrlCalls[len(b.ctrlCalls)-1]
			}
			winMoves := len(b.winMoveCalls)
			b.mu.Unlock()
			if expandedSeen.Load() && winMoves == 0 && lastCtrl.Enabled && lastCtrl.HiddenCollapsed && lastCtrl.AlwaysHiddenCollapsed {
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
		b.mu.Lock()
		defer b.mu.Unlock()
		t.Fatalf("expected repaired=false exit path to restore collapsed widths; expandedSeen=%v winMoves=%d ctrlCalls=%+v",
			expandedSeen.Load(), len(b.winMoveCalls), b.ctrlCalls)
	})

	t.Run("repair_success_reprobes_collapsed_steady_snapshot", func(t *testing.T) {
		snap := baseInvertedSnap()
		snap.Items = []menubar.LiveMenuItem{
			{ID: "wechat", IdentityKey: "com.tencent.xinWeChat::Item-0::#0", WindowID: 101, OwnerPID: 84362, Owner: "WeChat", X: -4100, Width: 40, OnScreen: false, Zone: "hidden"},
		}
		b := newIceFakeBackend(snap)
		b.onWinMove = func(call iceMoveCall, s *menubar.LiveSnapshot) error {
			if call.srcWID == s.SpacerWindowID && call.targetWID == s.SeparatorWindowID && call.placeLeft {
				s.SpacerX = s.SeparatorX - 16
				s.SpacerOrderValid = true
				return nil
			}
			return errors.New("unexpected move")
		}
		p := menubar.NewWithBackend(plugin.HostCallbacks{}, true, b)
		p.SetTimingForTests(time.Millisecond, 10*time.Millisecond, time.Millisecond, time.Millisecond)
		if err := p.Activate(); err != nil {
			t.Fatalf("Activate failed: %v", err)
		}
		defer p.Close()

		p.RefreshLiveItems()
		deadline := time.Now().Add(time.Second)
		for time.Now().Before(deadline) {
			st := p.Status()
			b.mu.Lock()
			spacerW := b.snap.SpacerWidth
			b.mu.Unlock()
			if st.SpacerOrderValid && spacerW > 100 && len(st.LiveItems) == 1 && !st.LiveItems[0].OnScreen {
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
		st := p.Status()
		t.Fatalf("expected post-repair steady snapshot to reflect collapsed state (not expanded repair snapshot); valid=%v items=%+v",
			st.SpacerOrderValid, st.LiveItems)
	})
}

// P1-2: Deactivating during async probe inside background repair must cancel repair and NEVER
// re-enable native status items or perform any window moves after Deactivate.
func TestDeactivateDuringAsyncRepairProbeNeverReenablesController(t *testing.T) {
	snap := menubar.LiveSnapshot{
		AccessibilityTrusted: true,
		DisplayID:            1,
		SeparatorFound:       true,
		SeparatorWindowID:    15246,
		SeparatorOwnerPID:    84362,
		SeparatorX:           994,
		SeparatorWidth:       34,
		SeparatorOnScreen:    true,
		SpacerFound:          true,
		SpacerWindowID:       15247,
		SpacerOwnerPID:       84362,
		SpacerX:              1030, // inverted
		SpacerWidth:          5000,
		SpacerOrderValid:     false,
		ScreenOriginX:        0,
		ScreenWidth:          1728,
	}
	b := newIceFakeBackend(snap)
	p := menubar.NewWithBackend(plugin.HostCallbacks{}, true, b)
	p.SetTimingForTests(time.Millisecond, 10*time.Millisecond, time.Millisecond, time.Millisecond)
	if err := p.Activate(); err != nil {
		t.Fatalf("Activate failed: %v", err)
	}

	// Block the repair goroutine's probe until we Deactivate().
	probeEntered := make(chan struct{}, 1)
	probeRelease := make(chan struct{})
	var blockOnce sync.Once
	b.mu.Lock()
	b.onProbe = func() {
		// Only block on the repair probe (after RefreshLiveItems's initial probe).
		// Triggered right after RefreshLiveItems returns by blocking the 2nd probe from now.
		blockOnce.Do(func() {
			select {
			case probeEntered <- struct{}{}:
			default:
			}
			<-probeRelease
		})
	}
	b.mu.Unlock()

	// Trigger background repair via ApplyExternalSnapshotForTest so our probe block hits the repair goroutine's ProbeGeometry.
	p.ApplyExternalSnapshotForTest(snap, 999)

	select {
	case <-probeEntered:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for background repair to enter ProbeGeometry")
	}

	// Deactivate while repair goroutine is paused inside ProbeGeometry.
	if err := p.Deactivate(); err != nil {
		t.Fatalf("Deactivate failed: %v", err)
	}
	b.mu.Lock()
	ctrlCountAtDeactivate := len(b.ctrlCalls)
	b.mu.Unlock()

	// Release the in-flight probe returning an inverted snapshot.
	close(probeRelease)
	time.Sleep(60 * time.Millisecond)

	b.mu.Lock()
	defer b.mu.Unlock()
	for i := ctrlCountAtDeactivate; i < len(b.ctrlCalls); i++ {
		if b.ctrlCalls[i].Enabled {
			t.Fatalf("BUG REGRESSION (P1-2): background repair re-enabled native controller after Deactivate: %+v", b.ctrlCalls[i])
		}
	}
	if len(b.winMoveCalls) != 0 {
		t.Fatalf("BUG REGRESSION (P1-2): background repair executed MoveWindowAnchored after Deactivate: %+v", b.winMoveCalls)
	}
}

// P1-3: Persistent first-item failure (frame_unchanged + notch-blocked fallback) must NOT reset
// retry counters or starve remaining items, and must stop retrying the stuck item after cap.
func TestReconcilePersistentFirstItemFailureDoesNotStarveOrLoopForever(t *testing.T) {
	snap := menubar.LiveSnapshot{
		AccessibilityTrusted: true,
		DisplayID:            1,
		SeparatorFound:       true,
		SeparatorWindowID:    15246,
		SeparatorOwnerPID:    84362,
		SeparatorX:           950,
		SeparatorWidth:       34,
		SeparatorOnScreen:    false, // inside notch -> CmdDrag fallback fails with notch error
		SpacerFound:          true,
		SpacerWindowID:       15247,
		SpacerOwnerPID:       84362,
		SpacerX:              930,
		SpacerWidth:          16,
		SpacerOrderValid:     true,
		ScreenOriginX:        0,
		ScreenWidth:          1728,
		NotchLeftX:           771,
		NotchRightX:          956,
		Items: []menubar.LiveMenuItem{
			{ID: "stuck", IdentityKey: "com.example.stuck::Item-0::#0", WindowID: 201, OwnerPID: 84362, Owner: "StuckApp", BundleID: "com.example.stuck", Title: "Item-0", X: 1100, Width: 40, OnScreen: true, Zone: "visible"},
			{ID: "feishu", IdentityKey: "com.electron.lark::Item-0::#0", WindowID: 202, OwnerPID: 84362, Owner: "Feishu", BundleID: "com.electron.lark", Title: "Item-0", X: 1150, Width: 40, OnScreen: true, Zone: "visible"},
		},
	}

	b := newIceFakeBackend(snap)
	var stuckAttempts atomic.Int32
	var feishuAttempts atomic.Int32
	b.onWinMove = func(call iceMoveCall, s *menubar.LiveSnapshot) error {
		if call.srcWID == 201 {
			stuckAttempts.Add(1)
			return errors.New("frame_unchanged")
		}
		if call.srcWID == 202 {
			feishuAttempts.Add(1)
			for i := range s.Items {
				if s.Items[i].WindowID == 202 {
					s.Items[i].X = s.SpacerX - 40
					s.Items[i].Zone = "hidden"
					return nil
				}
			}
		}
		return errors.New("unexpected")
	}

	p := menubar.NewWithBackend(plugin.HostCallbacks{}, true, b)
	p.SetTimingForTests(time.Millisecond, 10*time.Millisecond, time.Millisecond, time.Millisecond)
	p.SetIdleTimingForTests(0, 10*time.Second, 15*time.Millisecond, 0, 50*time.Millisecond)
	if err := p.Activate(); err != nil {
		t.Fatalf("Activate failed: %v", err)
	}
	defer p.Close()

	cfg := config.DefaultMenuBarConfig()
	cfg.HiddenItems = []string{"com.example.stuck::Item-0::#0", "com.electron.lark::Item-0::#0"}
	raw, _ := json.Marshal(cfg)
	if err := p.ApplyConfig(raw); err != nil {
		t.Fatalf("ApplyConfig failed: %v", err)
	}

	// Pass 1: StuckApp fails with frame_unchanged, Feishu MUST NOT be starved and must move immediately!
	moved := p.ReconcileSavedZones("pass1")
	if moved != 1 || feishuAttempts.Load() != 1 {
		t.Fatalf("BUG REGRESSION (P1-3): pass1 moved=%d feishuAttempts=%d, want 1 (second item must not be starved)", moved, feishuAttempts.Load())
	}

	// Wait for deferred retries of StuckApp to hit the per-item cap (3) and stop permanently.
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if stuckAttempts.Load() >= 3 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(80 * time.Millisecond)
	if got := stuckAttempts.Load(); got != 3 {
		t.Fatalf("BUG REGRESSION (P1-3): stuck item attempts = %d, want exactly 3 (bounded per-item retries)", got)
	}
	// Further ReconcileSavedZones calls must skip StuckApp cleanly.
	if extra := p.ReconcileSavedZones("after_cap"); extra != 0 || stuckAttempts.Load() != 3 {
		t.Fatalf("expected stuck item skipped after cap; extra=%d attempts=%d", extra, stuckAttempts.Load())
	}
}

// P1-4: sys_drag_end must NEVER corrupt AlwaysHiddenItems when Always-Hidden boundaries are
// inverted or on display mismatch, and must repair order + re-probe before persisting.
func TestSysDragEndRefusesStaleOrInvertedAlwaysHiddenSyncAndRepairsFirst(t *testing.T) {
	makeSnap := func() menubar.LiveSnapshot {
		return menubar.LiveSnapshot{
			AccessibilityTrusted:       true,
			DisplayID:                  1,
			SeparatorFound:             true,
			SeparatorWindowID:          15246,
			SeparatorOwnerPID:          84362,
			SeparatorX:                 994,
			SeparatorWidth:             34,
			SeparatorOnScreen:          true,
			SpacerFound:                true,
			SpacerWindowID:             15247,
			SpacerOwnerPID:             84362,
			SpacerX:                    978,
			SpacerWidth:                16,
			SpacerOrderValid:           true,
			AlwaysHiddenSepFound:       true,
			AlwaysHiddenSepWindowID:    15248,
			AlwaysHiddenSepOwnerPID:    84362,
			AlwaysHiddenSepX:           860,
			AlwaysHiddenSpacerFound:    true,
			AlwaysHiddenSpacerWindowID: 15249,
			AlwaysHiddenSpacerOwnerPID: 84362,
			AlwaysHiddenSpacerX:        840,
			AlwaysHiddenSpacerWidth:    16,
			AlwaysHiddenOrderValid:     true,
			ScreenOriginX:              0,
			ScreenWidth:                1728,
			Items: []menubar.LiveMenuItem{
				{ID: "tailscale", IdentityKey: "io.tailscale.ipn.macsys::Item-0::#0", WindowID: 301, OwnerPID: 84362, Owner: "Tailscale", BundleID: "io.tailscale.ipn.macsys", Title: "Item-0", X: 780, Width: 36, OnScreen: true, Zone: "always_hidden"},
				{ID: "wechat", IdentityKey: "com.tencent.xinWeChat::Item-0::#0", WindowID: 302, OwnerPID: 84362, Owner: "WeChat", BundleID: "com.tencent.xinWeChat", Title: "Item-0", X: 900, Width: 36, OnScreen: true, Zone: "hidden"},
			},
		}
	}

	t.Run("inverted_ah_without_repair_never_corrupts_always_hidden", func(t *testing.T) {
		b := newIceFakeBackend(makeSnap())
		b.onWinMove = func(call iceMoveCall, s *menubar.LiveSnapshot) error {
			return errors.New("user_intervened")
		}
		p := menubar.NewWithBackend(plugin.HostCallbacks{}, true, b)
		p.SetTimingForTests(time.Millisecond, 10*time.Millisecond, time.Millisecond, time.Millisecond)

		var syncCalled atomic.Int32
		p.SetConfigSyncListener(func(cfg config.MenuBarConfig) {
			syncCalled.Add(1)
		})
		if err := p.Activate(); err != nil {
			t.Fatalf("Activate failed: %v", err)
		}
		defer p.Close()

		cfg := config.DefaultMenuBarConfig()
		cfg.AlwaysHiddenEnabled = true
		cfg.AlwaysHiddenItems = []string{"io.tailscale.ipn.macsys::Item-0::#0"}
		cfg.HiddenItems = []string{"com.tencent.xinWeChat::Item-0::#0"}
		raw, _ := json.Marshal(cfg)
		_ = p.ApplyConfig(raw)

		p.HandleNativeEvent(menubar.NativeEvent{Type: "sys_drag_start", Source: "cmd_drag"})
		// Simulate Cmd+Drag inverting ahSpacer to the RIGHT of separator, which causes ClassifyZone
		// to temporarily degrade Tailscale (x=900) into "hidden"!
		b.mu.Lock()
		b.snap.AlwaysHiddenSpacerX = 1200
		b.snap.AlwaysHiddenOrderValid = false
		b.mu.Unlock()
		p.HandleNativeEvent(menubar.NativeEvent{Type: "sys_drag_end", Source: "cmd_drag"})

		time.Sleep(80 * time.Millisecond)
		if syncCalled.Load() != 0 {
			t.Fatalf("BUG REGRESSION (P1-4): inverted Always-Hidden boundary must NEVER persist degraded config (syncCalled=%d)", syncCalled.Load())
		}
		if ah := p.Status().AlwaysHiddenItems; len(ah) != 1 || ah[0] != "io.tailscale.ipn.macsys::Item-0::#0" {
			t.Fatalf("BUG REGRESSION (P1-4): AlwaysHiddenItems corrupted: %v", ah)
		}
	})

	t.Run("inverted_ah_repairs_then_syncs_cleanly", func(t *testing.T) {
		b := newIceFakeBackend(makeSnap())
		b.onWinMove = func(call iceMoveCall, s *menubar.LiveSnapshot) error {
			if call.srcWID == s.AlwaysHiddenSpacerWindowID && call.placeLeft {
				s.AlwaysHiddenSpacerX = s.AlwaysHiddenSepX - 20
				s.AlwaysHiddenOrderValid = true
				return nil
			}
			return errors.New("unexpected move")
		}
		p := menubar.NewWithBackend(plugin.HostCallbacks{}, true, b)
		p.SetTimingForTests(time.Millisecond, 10*time.Millisecond, time.Millisecond, time.Millisecond)

		syncedCh := make(chan config.MenuBarConfig, 2)
		p.SetConfigSyncListener(func(cfg config.MenuBarConfig) {
			syncedCh <- cfg
		})
		if err := p.Activate(); err != nil {
			t.Fatalf("Activate failed: %v", err)
		}
		defer p.Close()

		cfg := config.DefaultMenuBarConfig()
		cfg.AlwaysHiddenEnabled = true
		cfg.AlwaysHiddenItems = []string{"io.tailscale.ipn.macsys::Item-0::#0"}
		cfg.HiddenItems = []string{"com.tencent.xinWeChat::Item-0::#0"}
		raw, _ := json.Marshal(cfg)
		_ = p.ApplyConfig(raw)

		p.HandleNativeEvent(menubar.NativeEvent{Type: "sys_drag_start", Source: "cmd_drag"})
		b.mu.Lock()
		// ahSpacer temporarily inverted AND user dragged WeChat to Visible.
		b.snap.AlwaysHiddenSpacerX = 1200
		b.snap.AlwaysHiddenOrderValid = false
		b.snap.Items[1].X = 1120
		b.snap.Items[1].Zone = "visible"
		b.mu.Unlock()
		p.HandleNativeEvent(menubar.NativeEvent{Type: "sys_drag_end", Source: "cmd_drag"})

		select {
		case updated := <-syncedCh:
			if len(updated.AlwaysHiddenItems) != 1 || updated.AlwaysHiddenItems[0] != "io.tailscale.ipn.macsys::Item-0::#0" {
				t.Fatalf("Tailscale must remain in AlwaysHiddenItems after repair+reprobe, got %v", updated.AlwaysHiddenItems)
			}
			if len(updated.HiddenItems) != 0 {
				t.Fatalf("WeChat should be removed from HiddenItems after manual move to Visible, got %v", updated.HiddenItems)
			}
		case <-time.After(time.Second):
			t.Fatal("timed out waiting for post-repair manual Cmd+Drag sync")
		}
	})

	t.Run("display_change_refuses_sync", func(t *testing.T) {
		b := newIceFakeBackend(makeSnap())
		p := menubar.NewWithBackend(plugin.HostCallbacks{}, true, b)
		p.SetTimingForTests(time.Millisecond, 10*time.Millisecond, time.Millisecond, time.Millisecond)

		var syncCalled atomic.Int32
		p.SetConfigSyncListener(func(cfg config.MenuBarConfig) {
			syncCalled.Add(1)
		})
		if err := p.Activate(); err != nil {
			t.Fatalf("Activate failed: %v", err)
		}
		defer p.Close()

		cfg := config.DefaultMenuBarConfig()
		cfg.AlwaysHiddenEnabled = true
		cfg.HiddenItems = []string{"com.tencent.xinWeChat::Item-0::#0"}
		raw, _ := json.Marshal(cfg)
		_ = p.ApplyConfig(raw)

		p.HandleNativeEvent(menubar.NativeEvent{Type: "sys_drag_start", Source: "cmd_drag"})
		b.mu.Lock()
		b.snap.DisplayID = 2 // Switched display!
		b.snap.Items[1].X = 1120
		b.mu.Unlock()
		p.HandleNativeEvent(menubar.NativeEvent{Type: "sys_drag_end", Source: "cmd_drag"})

		time.Sleep(60 * time.Millisecond)
		if syncCalled.Load() != 0 {
			t.Fatalf("BUG REGRESSION (P1-4): cross-display snapshot must not persist manual drag config")
		}
	})
}

// P1-5: Pending reconcile timer firing during manual Cmd+Drag or within a REAL non-zero cooldown
// must NOT be swallowed; item A must automatically reconcile right after cooldown expires.
func TestPendingReconcileSurvivesManualDragAndRealCooldown(t *testing.T) {
	snap := menubar.LiveSnapshot{
		AccessibilityTrusted:    true,
		DisplayID:               1,
		SeparatorFound:          true,
		SeparatorWindowID:       15246,
		SeparatorOwnerPID:       84362,
		SeparatorX:              994,
		SeparatorWidth:          34,
		SeparatorOnScreen:       true,
		SpacerFound:             true,
		SpacerWindowID:          15247,
		SpacerOwnerPID:          84362,
		SpacerX:                 978,
		SpacerWidth:             16,
		SpacerOrderValid:        true,
		AlwaysHiddenSepFound:    true,
		AlwaysHiddenSepX:        962,
		AlwaysHiddenSpacerFound: true,
		AlwaysHiddenSpacerX:     946,
		AlwaysHiddenOrderValid:  true,
		ScreenOriginX:           0,
		ScreenWidth:             1728,
		Items: []menubar.LiveMenuItem{
			{ID: "itemA", IdentityKey: "com.example.itemA::Item-0::#0", WindowID: 401, OwnerPID: 84362, Owner: "ItemA", BundleID: "com.example.itemA", Title: "Item-0", X: 1100, Width: 40, OnScreen: true, Zone: "visible"},
			{ID: "itemB", IdentityKey: "com.example.itemB::Item-0::#0", WindowID: 402, OwnerPID: 84362, Owner: "ItemB", BundleID: "com.example.itemB", Title: "Item-0", X: 1160, Width: 40, OnScreen: true, Zone: "visible"},
		},
	}

	b := newIceFakeBackend(snap)
	movedATime := make(chan time.Time, 1)
	b.onWinMove = func(call iceMoveCall, s *menubar.LiveSnapshot) error {
		for i := range s.Items {
			if s.Items[i].WindowID == call.srcWID {
				s.Items[i].X = s.SpacerX - 40
				s.Items[i].Zone = "hidden"
				if call.srcWID == 401 {
					select {
					case movedATime <- time.Now():
					default:
					}
				}
				return nil
			}
		}
		return errors.New("not found")
	}

	p := menubar.NewWithBackend(plugin.HostCallbacks{}, true, b)
	p.SetTimingForTests(time.Millisecond, 10*time.Millisecond, time.Millisecond, time.Millisecond)
	// CRITICAL: Use a REAL non-zero cooldown (120ms) — do NOT zero out cooldown!
	const realCooldown = 120 * time.Millisecond
	p.SetUserMoveCooldownForTests(realCooldown)
	p.SetIdleTimingForTests(0, 25*time.Millisecond, 25*time.Millisecond, 0, 50*time.Millisecond)
	if err := p.Activate(); err != nil {
		t.Fatalf("Activate failed: %v", err)
	}
	defer p.Close()

	// Configure item A to be Hidden -> schedules 25ms reconcile debounce timer.
	cfg := config.DefaultMenuBarConfig()
	cfg.HiddenItems = []string{"com.example.itemA::Item-0::#0"}
	raw, _ := json.Marshal(cfg)
	if err := p.ApplyConfig(raw); err != nil {
		t.Fatalf("ApplyConfig failed: %v", err)
	}

	// Start manual Cmd+Drag of item B BEFORE item A's 25ms timer fires, and hold past 25ms
	// so item A's original timer fires during systemDragActive!
	time.Sleep(5 * time.Millisecond)
	p.HandleNativeEvent(menubar.NativeEvent{Type: "sys_drag_start", Source: "cmd_drag"})
	time.Sleep(35 * time.Millisecond)
	dragEndAt := time.Now()
	p.HandleNativeEvent(menubar.NativeEvent{Type: "sys_drag_end", Source: "cmd_drag"})

	// Wait WITHOUT sending any extra events: item A must NOT move before cooldown expires,
	// and MUST automatically move shortly after the 120ms cooldown expires!
	select {
	case at := <-movedATime:
		elapsed := at.Sub(dragEndAt)
		if elapsed < realCooldown-15*time.Millisecond {
			t.Fatalf("itemA moved too early during cooldown: elapsed=%v < cooldown=%v", elapsed, realCooldown)
		}
	case <-time.After(time.Second):
		t.Fatal("BUG REGRESSION (P1-5): pending reconcile for itemA was swallowed by manual drag / real cooldown")
	}
}

// P1-6: Inline mode Option-click reveal -> normal-click collapse must reset alwaysHiddenCollapsed,
// and leaving inline mode must also reset alwaysHiddenCollapsed.
func TestInlineOptionClickThenNormalCollapseResetsAlwaysHidden(t *testing.T) {
	snap := menubar.LiveSnapshot{
		AccessibilityTrusted:    true,
		SeparatorFound:          true,
		SeparatorX:              994,
		SeparatorOnScreen:       true,
		SpacerFound:             true,
		SpacerX:                 978,
		SpacerOrderValid:        true,
		AlwaysHiddenSepFound:    true,
		AlwaysHiddenSepX:        962,
		AlwaysHiddenSpacerFound: true,
		AlwaysHiddenSpacerX:     946,
	}
	b := newIceFakeBackend(snap)
	p := menubar.NewWithBackend(plugin.HostCallbacks{}, true, b)
	p.SetTimingForTests(time.Millisecond, 10*time.Millisecond, time.Millisecond, time.Millisecond)
	if err := p.Activate(); err != nil {
		t.Fatalf("Activate failed: %v", err)
	}
	defer p.Close()

	cfg := config.DefaultMenuBarConfig()
	cfg.ExpandMode = "inline"
	cfg.AlwaysHiddenEnabled = true
	cfg.Collapsed = true
	raw, _ := json.Marshal(cfg)
	_ = p.ApplyConfig(raw)

	// 1. Option-click expands both Hidden and Always-Hidden.
	p.HandleNativeEvent(menubar.NativeEvent{Type: "toggle_always_hidden", Source: "option_click"})
	st := p.Status()
	if st.Collapsed || st.AlwaysHiddenCollapsed {
		t.Fatalf("expected both expanded after option-click, got collapsed=%v ahCollapsed=%v", st.Collapsed, st.AlwaysHiddenCollapsed)
	}

	// 2. Normal click collapses main zone -> MUST ALSO reset AlwaysHiddenCollapsed=true!
	p.HandleNativeEvent(menubar.NativeEvent{Type: "toggle", Source: "click"})
	st = p.Status()
	if !st.Collapsed || !st.AlwaysHiddenCollapsed {
		t.Fatalf("BUG REGRESSION (P1-6): normal collapse must reset AlwaysHiddenCollapsed=true, got collapsed=%v ahCollapsed=%v", st.Collapsed, st.AlwaysHiddenCollapsed)
	}

	// 3. Next normal click must expand ONLY Hidden (AlwaysHiddenCollapsed must stay true!).
	b.mu.Lock()
	b.ctrlCalls = nil
	b.mu.Unlock()
	p.HandleNativeEvent(menubar.NativeEvent{Type: "toggle", Source: "click"})
	st = p.Status()
	if st.Collapsed || !st.AlwaysHiddenCollapsed {
		t.Fatalf("BUG REGRESSION (P1-6): normal expand exposed Always-Hidden; collapsed=%v ahCollapsed=%v", st.Collapsed, st.AlwaysHiddenCollapsed)
	}
	b.mu.Lock()
	lastCtrl := b.ctrlCalls[len(b.ctrlCalls)-1]
	b.mu.Unlock()
	if lastCtrl.HiddenCollapsed || !lastCtrl.AlwaysHiddenCollapsed {
		t.Fatalf("BUG REGRESSION (P1-6): native controller exposed Always-Hidden on normal click: %+v", lastCtrl)
	}

	// 4. Collapse again, then FIRST Option-click must immediately expand Always-Hidden!
	p.HandleNativeEvent(menubar.NativeEvent{Type: "toggle", Source: "click"})
	p.HandleNativeEvent(menubar.NativeEvent{Type: "toggle_always_hidden", Source: "option_click"})
	if p.Status().AlwaysHiddenCollapsed {
		t.Fatal("BUG REGRESSION (P1-6): first Option-click after normal collapse failed to expand Always-Hidden")
	}

	// 5. Switching away from inline mode (inline -> tuck_bar) must also reset AlwaysHiddenCollapsed=true.
	cfg.ExpandMode = "tuck_bar"
	raw, _ = json.Marshal(cfg)
	_ = p.ApplyConfig(raw)
	if !p.Status().AlwaysHiddenCollapsed {
		t.Fatal("BUG REGRESSION (P1-6): switching away from inline mode must reset AlwaysHiddenCollapsed=true")
	}
}

// P1-7: Both native Option-click and UI eye click share the same-section HideOnBlur debounce guard,
// while cross-section clicks (Hidden -> Always-Hidden) still open cleanly.
func TestTuckBarAlwaysHiddenBlurGuardSharesSectionAcrossOptionClickAndUI(t *testing.T) {
	snap := menubar.LiveSnapshot{
		AccessibilityTrusted:    true,
		SeparatorFound:          true,
		SeparatorX:              994,
		SeparatorOnScreen:       true,
		SpacerFound:             true,
		SpacerX:                 978,
		SpacerOrderValid:        true,
		AlwaysHiddenSepFound:    true,
		AlwaysHiddenSepX:        962,
		AlwaysHiddenSpacerFound: true,
		AlwaysHiddenSpacerX:     946,
	}
	b := newIceFakeBackend(snap)
	p := menubar.NewWithBackend(plugin.HostCallbacks{}, true, b)
	p.SetTimingForTests(time.Millisecond, 10*time.Millisecond, time.Millisecond, time.Millisecond)
	p.SetTuckBarBlurGuardForTests(80 * time.Millisecond)
	if err := p.Activate(); err != nil {
		t.Fatalf("Activate failed: %v", err)
	}
	defer p.Close()

	// 1. Open Always-Hidden via Option-click -> HideOnBlur fires -> immediate Option-click stays closed.
	p.HandleNativeEvent(menubar.NativeEvent{Type: "toggle_always_hidden", Source: "option_click", AnchorX: 994, AnchorY: 32})
	if !p.Status().TuckBar.Open || !p.Status().TuckBar.ShowAlwaysHidden {
		t.Fatal("expected Always-Hidden Tuck Bar open")
	}
	p.NotifyTuckBarHiddenByBlur()
	p.HandleNativeEvent(menubar.NativeEvent{Type: "toggle_always_hidden", Source: "option_click", AnchorX: 994, AnchorY: 32})
	if p.Status().TuckBar.Open {
		t.Fatal("BUG REGRESSION (P1-7): second Option-click immediately after HideOnBlur reopened Always-Hidden panel")
	}

	// 2. Open Always-Hidden via UI eye -> HideOnBlur fires -> immediate UI eye click stays closed.
	p.ToggleTuckBarSection(994, 32, 0, true, true)
	if !p.Status().TuckBar.Open || !p.Status().TuckBar.ShowAlwaysHidden {
		t.Fatal("expected Always-Hidden Tuck Bar open via UI eye")
	}
	p.NotifyTuckBarHiddenByBlur()
	p.ToggleTuckBarSection(994, 32, 0, true, true)
	if p.Status().TuckBar.Open {
		t.Fatal("BUG REGRESSION (P1-7): UI eye click immediately after HideOnBlur reopened Always-Hidden panel")
	}

	// 3. Open normal Hidden -> HideOnBlur fires -> immediate Option-click (DIFFERENT section) MUST open Always-Hidden!
	p.OpenTuckBar(994, 32, 0)
	p.NotifyTuckBarHiddenByBlur()
	p.HandleNativeEvent(menubar.NativeEvent{Type: "toggle_always_hidden", Source: "option_click", AnchorX: 994, AnchorY: 32})
	if st := p.Status().TuckBar; !st.Open || !st.ShowAlwaysHidden {
		t.Fatalf("expected cross-section Option-click after Hidden blur to open Always-Hidden, got open=%v showAH=%v", st.Open, st.ShowAlwaysHidden)
	}
}

// P1-8: TriggerTuckBarItem must abort and NOT send ClickAt when waitForUserIdle times out.
func TestTriggerTuckBarItemAbortsClickWhenUserIdleTimesOut(t *testing.T) {
	snap := menubar.LiveSnapshot{
		AccessibilityTrusted: true,
		DisplayID:            1,
		SeparatorFound:       true,
		SeparatorWindowID:    15246,
		SeparatorX:           994,
		SeparatorWidth:       34,
		SeparatorOnScreen:    true,
		SpacerFound:          true,
		SpacerWindowID:       15247,
		SpacerX:              -4000,
		SpacerWidth:          5000,
		SpacerOrderValid:     true,
		ScreenOriginX:        0,
		ScreenWidth:          1728,
		Items: []menubar.LiveMenuItem{
			{ID: "tailscale", IdentityKey: "io.tailscale.ipn.macsys::Item-0::#0", WindowID: 174, OwnerPID: 84362, Owner: "Tailscale", X: -4100, Width: 38, Height: 33, OnScreen: false, Zone: "hidden"},
		},
	}

	b := newIceFakeBackend(snap)
	b.userIdleMs = 0 // User continuously active (never idle!)
	p := menubar.NewWithBackend(plugin.HostCallbacks{}, true, b)
	p.SetTimingForTests(time.Millisecond, 10*time.Millisecond, time.Millisecond, time.Millisecond)
	p.SetIdleTimingForTests(0, 0, 0, 50*time.Millisecond, 60*time.Millisecond)
	if err := p.Activate(); err != nil {
		t.Fatalf("Activate failed: %v", err)
	}
	defer p.Close()

	err := p.TriggerTuckBarItem("io.tailscale.ipn.macsys::Item-0::#0")
	if err == nil {
		t.Fatal("BUG REGRESSION (P1-8): TriggerTuckBarItem must return error when waitForUserIdle times out")
	}
	b.mu.Lock()
	clicks := len(b.clickCalls)
	b.mu.Unlock()
	if clicks != 0 {
		t.Fatalf("BUG REGRESSION (P1-8): ClickAt must NOT be called after waitForUserIdle timeout, got %d clicks", clicks)
	}
}

// =========================================================================
// Round 2 Surgical Closure Regression Tests (P1-1, P1-2, P1-4, P1-5)
// =========================================================================

// delayedCollapseBackend wraps iceFakeBackend to simulate a slow macOS native collapse (~540ms)
// that exceeds waitStableGeometry's settleMaxWait budget.
type delayedCollapseBackend struct {
	*iceFakeBackend
	collapseLag time.Duration
}

func (d *delayedCollapseBackend) SetController(state menubar.ControllerState) error {
	d.mu.Lock()
	wasCollapsed := d.snap.SpacerWidth > 100
	d.mu.Unlock()
	if state.Enabled && state.HiddenCollapsed && !wasCollapsed && d.collapseLag > 0 {
		d.mu.Lock()
		d.ctrlCalls = append(d.ctrlCalls, state)
		d.mu.Unlock()
		time.AfterFunc(d.collapseLag, func() {
			_ = d.iceFakeBackend.SetController(state)
		})
		return nil
	}
	return d.iceFakeBackend.SetController(state)
}

// P1-1 (Round 2): When native collapse takes ~540ms (exceeding waitStableGeometry timeout),
// background repair MUST NOT publish the still-expanded snapshot into lastSnap, and MUST
// asynchronously refresh lastSnap once the collapse settles.
func TestBackgroundRepairSlowCollapseTimeoutNeverPublishesExpandedSnapshot(t *testing.T) {
	snap := menubar.LiveSnapshot{
		AccessibilityTrusted:    true,
		DisplayID:               1,
		SeparatorFound:          true,
		SeparatorWindowID:       15246,
		SeparatorOwnerPID:       84362,
		SeparatorX:              994,
		SeparatorWidth:          34,
		SeparatorOnScreen:       true,
		SpacerFound:             true,
		SpacerWindowID:          15247,
		SpacerOwnerPID:          84362,
		SpacerX:                 1030, // INVERTED
		SpacerWidth:             5000,
		SpacerOrderValid:        false,
		AlwaysHiddenSepFound:    true,
		AlwaysHiddenSepX:        860,
		AlwaysHiddenSpacerFound: true,
		AlwaysHiddenSpacerX:     840,
		AlwaysHiddenSpacerWidth: 5000,
		ScreenOriginX:           0,
		ScreenWidth:             1728,
		Items: []menubar.LiveMenuItem{
			{ID: "wechat", IdentityKey: "com.tencent.xinWeChat::Item-0::#0", WindowID: 101, OwnerPID: 84362, Owner: "WeChat", X: -4100, Width: 40, OnScreen: false, Zone: "hidden"},
		},
	}

	base := newIceFakeBackend(snap)
	repairedCh := make(chan struct{}, 1)
	base.onWinMove = func(call iceMoveCall, s *menubar.LiveSnapshot) error {
		if call.srcWID == s.SpacerWindowID && call.targetWID == s.SeparatorWindowID && call.placeLeft {
			s.SpacerX = s.SeparatorX - 16
			s.SpacerOrderValid = true
			select {
			case repairedCh <- struct{}{}:
			default:
			}
			return nil
		}
		return errors.New("unexpected move")
	}
	b := &delayedCollapseBackend{
		iceFakeBackend: base,
		collapseLag:    540 * time.Millisecond,
	}

	p := menubar.NewWithBackend(plugin.HostCallbacks{}, true, b)
	// settleMaxWait=30ms is intentionally much shorter than the 540ms slow collapse.
	p.SetTimingForTests(5*time.Millisecond, 30*time.Millisecond, 2*time.Millisecond, 5*time.Millisecond)
	if err := p.Activate(); err != nil {
		t.Fatalf("Activate failed: %v", err)
	}
	defer p.Close()

	p.RefreshLiveItems()
	select {
	case <-repairedCh:
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for background repair move")
	}

	// Wait past settleMaxWait (30ms) while native collapse (540ms) is STILL in flight (~120ms):
	// lastSnap MUST NOT be polluted with the expanded OnScreen=true snapshot!
	time.Sleep(120 * time.Millisecond)
	midSt := p.Status()
	if len(midSt.LiveItems) == 1 && midSt.LiveItems[0].OnScreen {
		t.Fatalf("BUG REGRESSION (P1-1): timed-out repair published expanded snapshot (OnScreen=true) while collapse was still pending")
	}

	// Wait for the 540ms slow collapse + delayed reprobe to settle: lastSnap must converge to
	// SpacerOrderValid=true and OnScreen=false (collapsed steady state).
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		st := p.Status()
		if st.SpacerOrderValid && len(st.LiveItems) == 1 && !st.LiveItems[0].OnScreen {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	st := p.Status()
	t.Fatalf("BUG REGRESSION (P1-1): delayed reprobe failed to converge to collapsed steady snapshot; valid=%v items=%+v",
		st.SpacerOrderValid, st.LiveItems)
}

// P1-2 (Round 2): Deactivating or disabling right after post-expand reprobe completes MUST
// perform 0 MoveWindowAnchored calls and leave the native controller disabled.
func TestDeactivateAfterExpandReprobeDoesZeroMovesAndStaysDisabled(t *testing.T) {
	runCase := func(t *testing.T, disableFn func(p *menubar.Plugin)) {
		snap := menubar.LiveSnapshot{
			AccessibilityTrusted: true,
			DisplayID:            1,
			SeparatorFound:       true,
			SeparatorWindowID:    15246,
			SeparatorOwnerPID:    84362,
			SeparatorX:           994,
			SeparatorWidth:       34,
			SeparatorOnScreen:    true,
			SpacerFound:          true,
			SpacerWindowID:       15247,
			SpacerOwnerPID:       84362,
			SpacerX:              1030, // inverted
			SpacerWidth:          5000,
			SpacerOrderValid:     false,
			ScreenOriginX:        0,
			ScreenWidth:          1728,
		}
		b := newIceFakeBackend(snap)
		p := menubar.NewWithBackend(plugin.HostCallbacks{}, true, b)
		p.SetTimingForTests(time.Millisecond, 10*time.Millisecond, time.Millisecond, time.Millisecond)
		if err := p.Activate(); err != nil {
			t.Fatalf("Activate failed: %v", err)
		}
		defer p.Close()

		// Trigger disable right on the post-expand reprobe (after waitStableGeometry has seen
		// 2 expanded probes, the 3rd expanded probe is the post-expand reprobe before step 1 move).
		var expandedProbes atomic.Int32
		disabledDone := make(chan struct{}, 1)
		b.mu.Lock()
		b.onProbe = func() {
			b.mu.Lock()
			isExpanded := b.snap.SpacerFound && b.snap.SpacerWidth <= 32
			b.mu.Unlock()
			if isExpanded {
				n := expandedProbes.Add(1)
				if n == 3 {
					// Synchronously disable before ProbeGeometry returns so repair hits the exact
					// post-expand reprobe -> step 1 window!
					disableFn(p)
					select {
					case disabledDone <- struct{}{}:
					default:
					}
				}
			}
		}
		b.mu.Unlock()

		p.ApplyExternalSnapshotForTest(snap, 999)
		select {
		case <-disabledDone:
		case <-time.After(time.Second):
			t.Fatal("timed out waiting for post-expand reprobe hook")
		}
		time.Sleep(60 * time.Millisecond)

		b.mu.Lock()
		defer b.mu.Unlock()
		if len(b.winMoveCalls) != 0 {
			t.Fatalf("BUG REGRESSION (P1-2): executed %d MoveWindowAnchored calls after disable at post-expand reprobe", len(b.winMoveCalls))
		}
		if len(b.ctrlCalls) == 0 || b.ctrlCalls[len(b.ctrlCalls)-1].Enabled {
			t.Fatalf("BUG REGRESSION (P1-2): native controller did not remain disabled after repair exit; ctrlCalls=%+v", b.ctrlCalls)
		}
	}

	t.Run("deactivate_after_expand_reprobe", func(t *testing.T) {
		runCase(t, func(p *menubar.Plugin) {
			_ = p.Deactivate()
		})
	})

	t.Run("apply_config_disable_after_expand_reprobe", func(t *testing.T) {
		runCase(t, func(p *menubar.Plugin) {
			cfg := config.DefaultMenuBarConfig()
			cfg.Enabled = false
			raw, _ := json.Marshal(cfg)
			_ = p.ApplyConfig(raw)
		})
	})
}

// P1-4 (Round 2): Display switch (1->2) or missing display ID (1->0) during Cmd+Drag MUST skip
// cross-display repair AND never persist config changes (including if display drops after repair).
func TestSysDragEndDisplaySwitchOrMissingIDSkipsRepairAndSync(t *testing.T) {
	makeSnap := func() menubar.LiveSnapshot {
		return menubar.LiveSnapshot{
			AccessibilityTrusted:       true,
			DisplayID:                  1,
			SeparatorFound:             true,
			SeparatorWindowID:          15246,
			SeparatorOwnerPID:          84362,
			SeparatorX:                 994,
			SeparatorWidth:             34,
			SeparatorOnScreen:          true,
			SpacerFound:                true,
			SpacerWindowID:             15247,
			SpacerOwnerPID:             84362,
			SpacerX:                    978,
			SpacerWidth:                16,
			SpacerOrderValid:           true,
			AlwaysHiddenSepFound:       true,
			AlwaysHiddenSepWindowID:    15248,
			AlwaysHiddenSepOwnerPID:    84362,
			AlwaysHiddenSepX:           860,
			AlwaysHiddenSpacerFound:    true,
			AlwaysHiddenSpacerWindowID: 15249,
			AlwaysHiddenSpacerOwnerPID: 84362,
			AlwaysHiddenSpacerX:        840,
			AlwaysHiddenSpacerWidth:    16,
			AlwaysHiddenOrderValid:     true,
			ScreenOriginX:              0,
			ScreenWidth:                1728,
			Items: []menubar.LiveMenuItem{
				{ID: "tailscale", IdentityKey: "io.tailscale.ipn.macsys::Item-0::#0", WindowID: 301, OwnerPID: 84362, Owner: "Tailscale", BundleID: "io.tailscale.ipn.macsys", Title: "Item-0", X: 780, Width: 36, OnScreen: true, Zone: "always_hidden"},
				{ID: "wechat", IdentityKey: "com.tencent.xinWeChat::Item-0::#0", WindowID: 302, OwnerPID: 84362, Owner: "WeChat", BundleID: "com.tencent.xinWeChat", Title: "Item-0", X: 900, Width: 36, OnScreen: true, Zone: "hidden"},
			},
		}
	}

	for _, tc := range []struct {
		name      string
		nextDisp  uint32
		invertAH  bool
	}{
		{name: "display_1_to_2_inverted_no_repair_no_sync", nextDisp: 2, invertAH: true},
		{name: "display_1_to_0_inverted_no_repair_no_sync", nextDisp: 0, invertAH: true},
		{name: "display_1_to_0_ordered_no_sync", nextDisp: 0, invertAH: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := newIceFakeBackend(makeSnap())
			p := menubar.NewWithBackend(plugin.HostCallbacks{}, true, b)
			p.SetTimingForTests(time.Millisecond, 10*time.Millisecond, time.Millisecond, time.Millisecond)

			var syncCalled atomic.Int32
			p.SetConfigSyncListener(func(cfg config.MenuBarConfig) {
				syncCalled.Add(1)
			})
			if err := p.Activate(); err != nil {
				t.Fatalf("Activate failed: %v", err)
			}
			defer p.Close()

			cfg := config.DefaultMenuBarConfig()
			cfg.AlwaysHiddenEnabled = true
			cfg.AlwaysHiddenItems = []string{"io.tailscale.ipn.macsys::Item-0::#0"}
			cfg.HiddenItems = []string{"com.tencent.xinWeChat::Item-0::#0"}
			raw, _ := json.Marshal(cfg)
			_ = p.ApplyConfig(raw)

			p.HandleNativeEvent(menubar.NativeEvent{Type: "sys_drag_start", Source: "cmd_drag"})
			b.mu.Lock()
			b.snap.DisplayID = tc.nextDisp
			if tc.invertAH {
				b.snap.AlwaysHiddenSpacerX = 1200
				b.snap.AlwaysHiddenOrderValid = false
			}
			b.snap.Items[1].X = 1120
			b.snap.Items[1].Zone = "visible"
			b.mu.Unlock()
			p.HandleNativeEvent(menubar.NativeEvent{Type: "sys_drag_end", Source: "cmd_drag"})

			time.Sleep(80 * time.Millisecond)
			b.mu.Lock()
			moves := len(b.winMoveCalls)
			b.mu.Unlock()
			if moves != 0 {
				t.Fatalf("BUG REGRESSION (P1-4): expected 0 cross-display repair moves on display 1->%d, got %d", tc.nextDisp, moves)
			}
			if syncCalled.Load() != 0 {
				t.Fatalf("BUG REGRESSION (P1-4): expected 0 config sync writes on display 1->%d, got %d", tc.nextDisp, syncCalled.Load())
			}
		})
	}
}

// P1-5 (Round 2): If UI drag of item B calls ExecuteMoveIntent and returns early on waitForUserIdle
// timeout (after cancelReconcileTimerLocked ran), pending reconcile for item A MUST still be
// re-scheduled and execute once the user becomes idle.
func TestUIDragIdleTimeoutStillReconcilesPendingItemA(t *testing.T) {
	snap := menubar.LiveSnapshot{
		AccessibilityTrusted:    true,
		DisplayID:               1,
		SeparatorFound:          true,
		SeparatorWindowID:       15246,
		SeparatorOwnerPID:       84362,
		SeparatorX:              994,
		SeparatorWidth:          34,
		SeparatorOnScreen:       true,
		SpacerFound:             true,
		SpacerWindowID:          15247,
		SpacerOwnerPID:          84362,
		SpacerX:                 978,
		SpacerWidth:             16,
		SpacerOrderValid:        true,
		AlwaysHiddenSepFound:    true,
		AlwaysHiddenSepX:        860,
		AlwaysHiddenSpacerFound: true,
		AlwaysHiddenSpacerX:     840,
		AlwaysHiddenOrderValid:  true,
		ScreenOriginX:           0,
		ScreenWidth:             1728,
		Items: []menubar.LiveMenuItem{
			{ID: "itemA", IdentityKey: "com.example.itemA::Item-0::#0", WindowID: 501, OwnerPID: 84362, Owner: "ItemA", BundleID: "com.example.itemA", Title: "Item-0", X: 1100, Width: 40, OnScreen: true, Zone: "visible"},
			{ID: "itemB", IdentityKey: "com.example.itemB::Item-0::#0", WindowID: 502, OwnerPID: 84362, Owner: "ItemB", BundleID: "com.example.itemB", Title: "Item-0", X: 1160, Width: 40, OnScreen: true, Zone: "visible"},
		},
	}

	b := newIceFakeBackend(snap)
	movedA := make(chan struct{}, 1)
	b.onWinMove = func(call iceMoveCall, s *menubar.LiveSnapshot) error {
		for i := range s.Items {
			if s.Items[i].WindowID == call.srcWID {
				s.Items[i].X = s.SpacerX - 40
				s.Items[i].Zone = "hidden"
				if call.srcWID == 501 {
					select {
					case movedA <- struct{}{}:
					default:
					}
				}
				return nil
			}
		}
		return errors.New("not found")
	}

	p := menubar.NewWithBackend(plugin.HostCallbacks{}, true, b)
	p.SetTimingForTests(time.Millisecond, 10*time.Millisecond, time.Millisecond, time.Millisecond)
	p.SetIdleTimingForTests(20*time.Millisecond, 60*time.Millisecond, 25*time.Millisecond, 40*time.Millisecond, 45*time.Millisecond)
	if err := p.Activate(); err != nil {
		t.Fatalf("Activate failed: %v", err)
	}
	defer p.Close()

	// Keep user active so item A's reconcile timer is pending and item B's UI move times out waiting for idle.
	b.mu.Lock()
	b.userIdleMs = 0
	b.mu.Unlock()

	cfg := config.DefaultMenuBarConfig()
	cfg.HiddenItems = []string{"com.example.itemA::Item-0::#0"}
	raw, _ := json.Marshal(cfg)
	if err := p.ApplyConfig(raw); err != nil {
		t.Fatalf("ApplyConfig failed: %v", err)
	}

	// Execute UI drag move for item B while userIdleMs == 0 -> cancels pending reconcile timer
	// and hits early return on waitForUserIdle timeout!
	_, err := p.ExecuteMoveIntent(menubar.MoveIntent{
		ItemKey:       "com.example.itemB::Item-0::#0",
		WindowID:      502,
		TargetSection: menubar.SectionHidden,
		Source:        "ui_drag",
	})
	if err == nil {
		t.Fatal("expected ExecuteMoveIntent for itemB to time out waiting for user idle")
	}

	// User now becomes idle — with ZERO additional events, item A MUST still be reconciled!
	b.mu.Lock()
	b.userIdleMs = 5000
	b.mu.Unlock()

	select {
	case <-movedA:
	case <-time.After(time.Second):
		t.Fatal("BUG REGRESSION (P1-5): itemA reconcile timer was lost after itemB ExecuteMoveIntent idle timeout")
	}
}

// Self-Tray Rescue Regression: When Tuck's own whale-head tray status item lands left of
// the separator/always_hidden_spacer (e.g. x=-9076 after hot-swap/restart), Tuck MUST:
//  1. Never misreport "被刘海遮挡" while the tray is sitting behind Tuck's own spacers;
//  2. Automatically move OwnTray strictly to the RIGHT of Separator (placeLeft=false);
//  3. Clear HealthEntryOffScreen once OwnTray is visibly on-screen right of Separator;
//  4. Filter out AX-identified Tuck tray items from Always-Hidden so it never leaks as Control...
func TestOwnTrayLeftOfSeparatorAutoRepairsRightAndClearsOffScreenAlert(t *testing.T) {
	t.Run("geometry_detected_own_tray_repairs_right_of_separator", func(t *testing.T) {
		snap := menubar.LiveSnapshot{
			AccessibilityTrusted:       true,
			DisplayID:                  1,
			SeparatorFound:             true,
			SeparatorWindowID:          15709,
			SeparatorOwnerPID:          84362,
			SeparatorX:                 1276,
			SeparatorWidth:             42,
			SeparatorOnScreen:          true,
			SpacerFound:                true,
			SpacerWindowID:             15710,
			SpacerOwnerPID:             84362,
			SpacerX:                    -3740,
			SpacerWidth:                5016,
			SpacerOrderValid:           true,
			AlwaysHiddenSepFound:       true,
			AlwaysHiddenSepWindowID:    15711,
			AlwaysHiddenSepOwnerPID:    84362,
			AlwaysHiddenSepX:           -3756,
			AlwaysHiddenSpacerFound:    true,
			AlwaysHiddenSpacerWindowID: 15712,
			AlwaysHiddenSpacerOwnerPID: 84362,
			AlwaysHiddenSpacerX:        -9010,
			AlwaysHiddenSpacerWidth:    5016,
			AlwaysHiddenOrderValid:     true,
			OwnTrayFound:               true,
			OwnTrayWindowID:            15708,
			OwnTrayOwnerPID:            84362,
			OwnTrayX:                   -9076, // BUG: parked far left behind always_hidden_spacer!
			OwnTrayWidth:               34,
			OwnTrayOnScreen:            false,
			ScreenOriginX:              0,
			ScreenWidth:                1728,
			NotchLeftX:                 771,
			NotchRightX:                956,
			Items: []menubar.LiveMenuItem{
				{ID: "mosmos", IdentityKey: "com.mosi.mossec::Item-0::#0", WindowID: 14394, OwnerPID: 84362, Owner: "MosMos", X: 1318, Width: 38, OnScreen: true, Zone: "visible"},
			},
		}

		// Health copy must truthfully report tray left of separator rather than blaming the notch.
		if msg := menubar.DescribeEntryOffScreenHealth(snap, false); msg == "" || msg == "Tuck 顶栏托盘当前被刘海遮挡，可关闭托盘文字或将图标拖入隐藏区腾出空间" {
			t.Fatalf("DescribeEntryOffScreenHealth must not blame notch when own tray is left of separator, got %q", msg)
		}

		b := newIceFakeBackend(snap)
		repairedCh := make(chan iceMoveCall, 1)
		b.onWinMove = func(call iceMoveCall, s *menubar.LiveSnapshot) error {
			if call.srcWID == 15708 && call.targetWID == 15709 && !call.placeLeft && call.ownerPID == 84362 {
				s.OwnTrayX = s.SeparatorX + s.SeparatorWidth
				s.OwnTrayOnScreen = true
				select {
				case repairedCh <- call:
				default:
				}
				return nil
			}
			return errors.New("unexpected move")
		}

		p := menubar.NewWithBackend(plugin.HostCallbacks{}, true, b)
		p.SetTimingForTests(time.Millisecond, 10*time.Millisecond, time.Millisecond, time.Millisecond)
		p.SetTrayVisibility(false, false)
		if err := p.Activate(); err != nil {
			t.Fatalf("Activate failed: %v", err)
		}
		defer p.Close()

		p.RefreshLiveItems()
		select {
		case call := <-repairedCh:
			if call.srcWID != 15708 || call.targetWID != 15709 || call.placeLeft {
				t.Fatalf("expected MoveWindowAnchored(ownTray=15708 rightOf sep=15709), got %+v", call)
			}
		case <-time.After(time.Second):
			t.Fatal("timed out waiting for own-tray self-healing MoveWindowAnchored")
		}

		deadline := time.Now().Add(time.Second)
		for time.Now().Before(deadline) {
			st := p.Status()
			if st.Health == menubar.HealthRunning {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		st := p.Status()
		t.Fatalf("expected HealthRunning after own-tray self-heal, got health=%s msg=%q", st.Health, st.HealthMessage)
	})

	t.Run("ax_discovered_own_tray_filtered_from_always_hidden_and_repaired", func(t *testing.T) {
		snap := menubar.LiveSnapshot{
			AccessibilityTrusted:       true,
			DisplayID:                  1,
			SeparatorFound:             true,
			SeparatorWindowID:          15709,
			SeparatorOwnerPID:          84362,
			SeparatorX:                 1276,
			SeparatorWidth:             42,
			SeparatorOnScreen:          true,
			SpacerFound:                true,
			SpacerWindowID:             15710,
			SpacerOwnerPID:             84362,
			SpacerX:                    -3740,
			SpacerWidth:                5016,
			SpacerOrderValid:           true,
			AlwaysHiddenSepFound:       true,
			AlwaysHiddenSepWindowID:    15711,
			AlwaysHiddenSepOwnerPID:    84362,
			AlwaysHiddenSepX:           -3756,
			AlwaysHiddenSpacerFound:    true,
			AlwaysHiddenSpacerWindowID: 15712,
			AlwaysHiddenSpacerOwnerPID: 84362,
			AlwaysHiddenSpacerX:        -9010,
			AlwaysHiddenSpacerWidth:    5016,
			AlwaysHiddenOrderValid:     true,
			ScreenOriginX:              0,
			ScreenWidth:                1728,
			Items: []menubar.LiveMenuItem{
				{ID: "leak", IdentityKey: "Control Center::Item-0::#0", WindowID: 15708, OwnerPID: 84362, Owner: "Control Center", Title: "Item-0", X: -9076, Width: 34, OnScreen: false, Zone: "always_hidden"},
				{ID: "clash", IdentityKey: "party.mihomo.app::Item-0::#0", WindowID: 2306, OwnerPID: 84362, Owner: "Clash Party", BundleID: "party.mihomo.app", X: -9042, Width: 32, OnScreen: false, Zone: "always_hidden"},
			},
		}
		b := newIceFakeBackend(snap)
		b.mu.Lock()
		b.axIdentities = map[uint32]menubar.AXIdentity{
			15708: {BundleID: "dev.pocketlake.tuck", AppName: "Tuck", Title: "Item-0"},
		}
		b.mu.Unlock()
		repairedCh := make(chan struct{}, 1)
		b.onWinMove = func(call iceMoveCall, s *menubar.LiveSnapshot) error {
			if call.srcWID == 15708 && call.targetWID == 15709 && !call.placeLeft {
				s.OwnTrayFound = true
				s.OwnTrayWindowID = 15708
				s.OwnTrayOwnerPID = 84362
				s.OwnTrayX = s.SeparatorX + s.SeparatorWidth
				s.OwnTrayOnScreen = true
				// Remove leaked tray from raw snap.Items as native Pass 1 does once identified.
				s.Items = s.Items[1:]
				select {
				case repairedCh <- struct{}{}:
				default:
				}
				return nil
			}
			return errors.New("unexpected move")
		}

		p := menubar.NewWithBackend(plugin.HostCallbacks{}, true, b)
		p.SetTimingForTests(time.Millisecond, 10*time.Millisecond, time.Millisecond, time.Millisecond)
		if err := p.Activate(); err != nil {
			t.Fatalf("Activate failed: %v", err)
		}
		defer p.Close()

		select {
		case <-repairedCh:
		case <-time.After(time.Second):
			t.Fatal("timed out waiting for AX-discovered own-tray self-heal")
		}

		for _, it := range p.Status().LiveItems {
			if it.WindowID == 15708 || it.BundleID == "dev.pocketlake.tuck" {
				t.Fatalf("Tuck own tray leaked into LiveItems: %+v", it)
			}
		}
	})
}
