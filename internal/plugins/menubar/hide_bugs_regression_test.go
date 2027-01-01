package menubar_test

import (
	"encoding/json"
	"errors"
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
				s.Items[i].X = s.SpacerX - 40 - i*44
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
		SpacerFound:          true,
		SpacerWindowID:       15247,
		SpacerX:              978,
		SpacerWidth:          16,
		SpacerOrderValid:     true,
		ScreenOriginX:        0,
		ScreenWidth:          1728,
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
