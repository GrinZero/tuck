package menubar_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/pocketlake/tuck/internal/config"
	"github.com/pocketlake/tuck/internal/plugin"
	"github.com/pocketlake/tuck/internal/plugins/menubar"
)

type iceMoveCall struct {
	srcWID    uint32
	ownerPID  int32
	targetWID uint32
	placeLeft bool
}

type moveOverrideCall struct {
	active         bool
	compactSep     bool
	anchorSpacer   bool
	anchorAHSpacer bool
}

// iceFakeBackend extends fakeBackend with Ice-style WindowMoveBackend and MoveOverrideBackend.
type iceFakeBackend struct {
	*fakeBackend
	winMoveCalls  []iceMoveCall
	overrideCalls []moveOverrideCall
	onWinMove     func(call iceMoveCall, snap *menubar.LiveSnapshot) error
	onOverride    func(call moveOverrideCall, snap *menubar.LiveSnapshot)
}

func newIceFakeBackend(snap menubar.LiveSnapshot) *iceFakeBackend {
	return &iceFakeBackend{fakeBackend: newFakeBackend(snap)}
}

func (b *iceFakeBackend) MoveWindowAnchored(srcWID uint32, ownerPID int32, targetWID uint32, placeLeft bool) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	call := iceMoveCall{
		srcWID:    srcWID,
		ownerPID:  ownerPID,
		targetWID: targetWID,
		placeLeft: placeLeft,
	}
	b.winMoveCalls = append(b.winMoveCalls, call)
	if b.onWinMove != nil {
		return b.onWinMove(call, &b.snap)
	}
	return nil
}

func (b *iceFakeBackend) SetMoveOverride(active, compactSep, anchorSpacer, anchorAHSpacer bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	call := moveOverrideCall{
		active:         active,
		compactSep:     compactSep,
		anchorSpacer:   anchorSpacer,
		anchorAHSpacer: anchorAHSpacer,
	}
	b.overrideCalls = append(b.overrideCalls, call)
	if b.onOverride != nil {
		b.onOverride(call, &b.snap)
		return
	}
	if active && anchorSpacer && b.snap.SpacerFound {
		b.snap.SpacerWidth = 12
		if b.snap.SpacerWindowID == 0 {
			b.snap.SpacerWindowID = 9002
		}
	}
	if active && anchorAHSpacer && b.snap.AlwaysHiddenSpacerFound {
		b.snap.AlwaysHiddenSpacerWidth = 12
		if b.snap.AlwaysHiddenSpacerWindowID == 0 {
			b.snap.AlwaysHiddenSpacerWindowID = 9004
		}
	}
}

func TestDescribeOffScreenCopyMatchesMeasuredNotchGeometry(t *testing.T) {
	// Case 1: Separator sits INSIDE the notch [771..956] (real macOS 26.6.2 measurement: x=869, w=42).
	insideNotch := menubar.LiveSnapshot{
		SeparatorFound:    true,
		SeparatorX:        869,
		SeparatorWidth:    42,
		SeparatorOnScreen: false,
		ScreenOriginX:     0,
		NotchLeftX:        771,
		NotchRightX:       956,
	}
	reason := menubar.DescribeSeparatorOffScreenReason(insideNotch)
	if !strings.Contains(reason, "被刘海遮挡") || strings.Contains(reason, "刘海左侧") {
		t.Fatalf("inside-notch reason = %q, want 被刘海遮挡 and NOT 刘海左侧", reason)
	}
	health := menubar.DescribeEntryOffScreenHealth(insideNotch, false)
	if !strings.Contains(health, "被刘海遮挡") || strings.Contains(health, "刘海左侧") {
		t.Fatalf("inside-notch health = %q, want 被刘海遮挡 and NOT 刘海左侧", health)
	}

	// Case 2: Separator sits genuinely LEFT of notch (x=700, w=42 => right=742 <= 771).
	leftOfNotch := insideNotch
	leftOfNotch.SeparatorX = 700
	if got := menubar.DescribeSeparatorOffScreenReason(leftOfNotch); !strings.Contains(got, "位于刘海左侧") {
		t.Fatalf("left-of-notch reason = %q, want 位于刘海左侧", got)
	}

	// Case 3: Separator pushed off left edge of screen (x=-40).
	offLeft := insideNotch
	offLeft.SeparatorX = -40
	offLeft.NotchLeftX = 0
	offLeft.NotchRightX = 0
	if got := menubar.DescribeSeparatorOffScreenReason(offLeft); !strings.Contains(got, "挤出屏幕左侧") {
		t.Fatalf("off-left reason = %q, want 挤出屏幕左侧", got)
	}

	// Case 4: Legacy ComputeMoveIntentPlan error also reflects real position (never blindly blames left of notch).
	_, err := menubar.ComputeMoveIntentPlan(menubar.LiveMenuItem{
		ID: "wechat", Owner: "WeChat", X: 1100, Width: 38, OnScreen: true,
	}, menubar.MoveIntent{ItemKey: "wechat", TargetSection: menubar.SectionHidden}, insideNotch, false)
	if err == nil || strings.Contains(err.Error(), "刘海区域左侧") || !strings.Contains(err.Error(), "被刘海遮挡") {
		t.Fatalf("ComputeMoveIntentPlan off-screen err = %v, want 被刘海遮挡 without false 刘海区域左侧", err)
	}
}

func TestComputeWindowMovePlanAnchors(t *testing.T) {
	baseSnap := menubar.LiveSnapshot{
		SeparatorFound:    true,
		SeparatorWindowID: 9001,
		SeparatorX:        869,
		SeparatorWidth:    42,
		SeparatorOnScreen: false,
		SpacerFound:       true,
		SpacerWindowID:    9002,
		SpacerX:           853,
		SpacerWidth:       16,
		SpacerOrderValid:  true,
		NotchLeftX:        771,
		NotchRightX:       956,
		Items: []menubar.LiveMenuItem{
			{ID: "wechat", IdentityKey: "com.tencent.xinWeChat::Item-0::#0", WindowID: 101, SourcePID: 5555, OwnerPID: 84362, Owner: "WeChat", X: 1100, Width: 64, OnScreen: true, Zone: "visible"},
			{ID: "clock", IdentityKey: "com.apple.controlcenter::Clock::#0", WindowID: 102, SourcePID: 84362, OwnerPID: 84362, Owner: "Clock", X: 1568, Width: 162, OnScreen: true, Immovable: true, Zone: "visible"},
		},
	}

	// 1. Empty Hidden section -> MUST anchor leftOfItem(spacerWindowID) with real CG OwnerPID (84362, NOT AX SourcePID 5555).
	plan, err := menubar.ComputeWindowMovePlan(baseSnap.Items[0], menubar.MoveIntent{
		ItemKey:       baseSnap.Items[0].StableKey(),
		WindowID:      101,
		TargetSection: menubar.SectionHidden,
	}, baseSnap)
	if err != nil {
		t.Fatalf("empty hidden plan err: %v", err)
	}
	if plan.SrcWindowID != 101 || plan.OwnerPID != 84362 || plan.TargetWindowID != 9002 || !plan.PlaceLeft {
		t.Fatalf("empty hidden plan = %+v, want src=101 ownerPID=84362 target=9002(spacer) placeLeft=true", plan)
	}

	// 2. Zero-width spacer -> MUST request NeedsSpacerAnchor rather than jumping straight to separator!
	zeroSpacerSnap := baseSnap
	zeroSpacerSnap.SpacerWidth = 0
	planZero, err := menubar.ComputeWindowMovePlan(baseSnap.Items[0], menubar.MoveIntent{
		ItemKey:       baseSnap.Items[0].StableKey(),
		WindowID:      101,
		TargetSection: menubar.SectionHidden,
	}, zeroSpacerSnap)
	if err != nil {
		t.Fatalf("zero-width spacer plan err: %v", err)
	}
	if !planZero.NeedsSpacerAnchor || planZero.TargetWindowID != 0 {
		t.Fatalf("zero-width spacer plan = %+v, want NeedsSpacerAnchor=true", planZero)
	}

	// 3. Confirmed NO spacer -> ONLY then fall back to separator!
	noSpacerSnap := baseSnap
	noSpacerSnap.SpacerFound = false
	noSpacerSnap.SpacerWindowID = 0
	planNoSpacer, err := menubar.ComputeWindowMovePlan(baseSnap.Items[0], menubar.MoveIntent{
		ItemKey:       baseSnap.Items[0].StableKey(),
		WindowID:      101,
		TargetSection: menubar.SectionHidden,
	}, noSpacerSnap)
	if err != nil {
		t.Fatalf("no-spacer fallback plan err: %v", err)
	}
	if planNoSpacer.TargetWindowID != 9001 || !planNoSpacer.PlaceLeft {
		t.Fatalf("no-spacer fallback plan = %+v, want target=9001(separator) placeLeft=true", planNoSpacer)
	}

	// 4. Non-empty Hidden section -> anchor rightOfItem(rightmost hidden item).
	nonEmptySnap := baseSnap
	nonEmptySnap.Items = append([]menubar.LiveMenuItem{
		{ID: "feishu", IdentityKey: "com.electron.lark::Item-0::#0", WindowID: 201, SourcePID: 6666, OwnerPID: 84362, Owner: "Feishu", X: 780, Width: 36, OnScreen: false, Zone: "hidden"},
	}, baseSnap.Items...)
	planNonEmpty, err := menubar.ComputeWindowMovePlan(baseSnap.Items[0], menubar.MoveIntent{
		ItemKey:       baseSnap.Items[0].StableKey(),
		WindowID:      101,
		TargetSection: menubar.SectionHidden,
	}, nonEmptySnap)
	if err != nil {
		t.Fatalf("non-empty hidden plan err: %v", err)
	}
	if planNonEmpty.TargetWindowID != 201 || planNonEmpty.PlaceLeft {
		t.Fatalf("non-empty hidden plan = %+v, want rightOfItem(201)", planNonEmpty)
	}

	// 5. Explicit InsertBefore anchor -> leftOfItem(anchor).
	planBefore, err := menubar.ComputeWindowMovePlan(baseSnap.Items[0], menubar.MoveIntent{
		ItemKey:        baseSnap.Items[0].StableKey(),
		WindowID:       101,
		TargetSection:  menubar.SectionHidden,
		AnchorKey:      "com.electron.lark::Item-0::#0",
		AnchorWindowID: 201,
		InsertBefore:   true,
	}, nonEmptySnap)
	if err != nil {
		t.Fatalf("explicit before plan err: %v", err)
	}
	if planBefore.TargetWindowID != 201 || !planBefore.PlaceLeft {
		t.Fatalf("explicit before plan = %+v, want leftOfItem(201)", planBefore)
	}
}

func TestIceWindowAnchoredConsecutiveHideWhenNotchRightStaysFull(t *testing.T) {
	// Realistic macOS 26.6.2 notch-full scenario:
	// Separator is behind notch (x=869, on_screen=false), spacer is 0-width initially when expanded,
	// WeChat & Feishu are in Visible with real OwnerPID=84362 (Control Center) and AX SourcePID!=84362.
	snap := menubar.LiveSnapshot{
		AccessibilityTrusted: true,
		DisplayID:            1,
		SeparatorFound:       true,
		SeparatorWindowID:    14076,
		SeparatorX:           869,
		SeparatorY:           0,
		SeparatorWidth:       42,
		SeparatorHeight:      33,
		SeparatorOnScreen:    false,
		SpacerFound:          true,
		SpacerWindowID:       14077,
		SpacerX:              869,
		SpacerWidth:          0, // zero-width until materialized as recognizable anchor!
		SpacerOrderValid:     true,
		ScreenOriginX:        0,
		ScreenWidth:          1728,
		NotchLeftX:           771,
		NotchRightX:          956,
		Items: []menubar.LiveMenuItem{
			{ID: "wechat", IdentityKey: "com.tencent.xinWeChat::Item-0::#0", WindowID: 13605, SourcePID: 4001, OwnerPID: 84362, Owner: "WeChat", BundleID: "com.tencent.xinWeChat", Title: "Item-0", X: 1100, Width: 64, Height: 33, OnScreen: true, Zone: "visible"},
			{ID: "feishu", IdentityKey: "com.electron.lark::Item-0::#0", WindowID: 12848, SourcePID: 4002, OwnerPID: 84362, Owner: "Feishu", BundleID: "com.electron.lark", Title: "Item-0", X: 1062, Width: 38, Height: 33, OnScreen: true, Zone: "visible"},
		},
	}

	b := newIceFakeBackend(snap)
	b.onOverride = func(call moveOverrideCall, s *menubar.LiveSnapshot) {
		if call.active && call.anchorSpacer {
			s.SpacerWidth = 12
			s.SpacerX = s.SeparatorX - 12
		} else if !call.active && s.SpacerWidth == 12 {
			s.SpacerWidth = 0
			s.SpacerX = s.SeparatorX
		}
	}
	b.onWinMove = func(call iceMoveCall, s *menubar.LiveSnapshot) error {
		// Simulate Control Center moving srcWID relative to targetWID while separator remains behind notch (SeparatorOnScreen stays false!).
		for i := range s.Items {
			if s.Items[i].WindowID != call.srcWID {
				continue
			}
			if call.targetWID == s.SpacerWindowID && call.placeLeft {
				s.Items[i].X = s.SpacerX - s.Items[i].Width
				s.Items[i].OnScreen = false
				s.Items[i].Zone = "hidden"
				return nil
			}
			for _, anc := range s.Items {
				if anc.WindowID == call.targetWID {
					if call.placeLeft {
						s.Items[i].X = anc.X - s.Items[i].Width
					} else {
						// Shift anchor left slightly so new item sits right of anchor AND strictly left of spacer.
						s.Items[i].X = s.SpacerX - s.Items[i].Width
					}
					s.Items[i].OnScreen = false
					s.Items[i].Zone = "hidden"
					return nil
				}
			}
		}
		return errors.New("target not found")
	}

	p := menubar.NewWithBackend(plugin.HostCallbacks{}, true, b)
	p.SetTimingForTests(time.Millisecond, 10*time.Millisecond, time.Millisecond, time.Millisecond)

	var trayCompactions []bool
	p.SetTrayCompactor(func(compact bool) {
		trayCompactions = append(trayCompactions, compact)
	})
	var savedCfg config.MenuBarConfig
	p.SetConfigSyncListener(func(cfg config.MenuBarConfig) {
		savedCfg = cfg
	})
	if err := p.Activate(); err != nil {
		t.Fatalf("Activate failed: %v", err)
	}
	defer p.Close()

	// Move #1: WeChat -> empty Hidden (while separator is behind notch & spacer was 0-width).
	if _, err := p.ExecuteMoveIntent(menubar.MoveIntent{
		ItemKey:       "com.tencent.xinWeChat::Item-0::#0",
		WindowID:      13605,
		TargetSection: menubar.SectionHidden,
		Source:        "drag",
	}); err != nil {
		t.Fatalf("Move #1 (WeChat -> empty Hidden behind notch) failed: %v", err)
	}

	// Verify Move #1 used real CG OwnerPID (84362) and spacer WID (14077) with placeLeft=true.
	if len(b.winMoveCalls) != 1 {
		t.Fatalf("expected 1 window move call, got %+v", b.winMoveCalls)
	}
	if c := b.winMoveCalls[0]; c.srcWID != 13605 || c.ownerPID != 84362 || c.targetWID != 14077 || !c.placeLeft {
		t.Fatalf("Move #1 call = %+v, want src=13605 pid=84362 target=14077 left=true", c)
	}
	// Verify temporary tray compaction & move override were both activated AND cleanly restored!
	if len(trayCompactions) < 2 || !trayCompactions[0] || trayCompactions[len(trayCompactions)-1] {
		t.Fatalf("trayCompactions = %v, want [true, false]", trayCompactions)
	}
	if len(b.overrideCalls) == 0 || b.overrideCalls[len(b.overrideCalls)-1].active {
		t.Fatalf("last override call must restore active=false, got %+v", b.overrideCalls)
	}

	// Move #2: Feishu -> Hidden IMMEDIATELY AFTER even though notch-right is STILL full (SeparatorOnScreen == false)!
	if _, err := p.ExecuteMoveIntent(menubar.MoveIntent{
		ItemKey:       "com.electron.lark::Item-0::#0",
		WindowID:      12848,
		TargetSection: menubar.SectionHidden,
		Source:        "drag",
	}); err != nil {
		t.Fatalf("Move #2 (consecutive hide while notch-right still full) failed: %v", err)
	}

	if len(b.winMoveCalls) != 2 {
		t.Fatalf("expected 2 window move calls, got %+v", b.winMoveCalls)
	}
	if c := b.winMoveCalls[1]; c.srcWID != 12848 || c.ownerPID != 84362 || c.targetWID != 13605 || c.placeLeft {
		t.Fatalf("Move #2 call = %+v, want src=12848 pid=84362 target=13605(WeChat) left=false", c)
	}
	if len(savedCfg.HiddenItems) != 2 {
		t.Fatalf("persisted HiddenItems = %v, want 2 verified items", savedCfg.HiddenItems)
	}
}

func TestIceMoveFailureRestoresTempUIAndDoesNotPolluteActionNote(t *testing.T) {
	snap := menubar.LiveSnapshot{
		AccessibilityTrusted: true,
		DisplayID:            1,
		SeparatorFound:       true,
		SeparatorWindowID:    14076,
		SeparatorX:           869,
		SeparatorWidth:       42,
		SeparatorOnScreen:    false,
		SpacerFound:          true,
		SpacerWindowID:       14077,
		SpacerX:              853,
		SpacerWidth:          16,
		SpacerOrderValid:     true,
		NotchLeftX:           771,
		NotchRightX:          956,
		Items: []menubar.LiveMenuItem{
			{ID: "wechat", IdentityKey: "com.tencent.xinWeChat::Item-0::#0", WindowID: 13605, SourcePID: 4001, OwnerPID: 84362, Owner: "WeChat", X: 1100, Width: 64, OnScreen: true, Zone: "visible"},
		},
	}

	b := newIceFakeBackend(snap)
	b.onWinMove = func(call iceMoveCall, s *menubar.LiveSnapshot) error {
		return errors.New("event_tap_timeout")
	}

	p := menubar.NewWithBackend(plugin.HostCallbacks{}, true, b)
	p.SetTimingForTests(time.Millisecond, 10*time.Millisecond, time.Millisecond, time.Millisecond)

	trayActive := false
	p.SetTrayCompactor(func(compact bool) { trayActive = compact })
	persisted := false
	p.SetConfigSyncListener(func(config.MenuBarConfig) { persisted = true })

	if err := p.Activate(); err != nil {
		t.Fatalf("Activate failed: %v", err)
	}
	defer p.Close()

	_, err := p.ExecuteMoveIntent(menubar.MoveIntent{
		ItemKey:       "com.tencent.xinWeChat::Item-0::#0",
		WindowID:      13605,
		TargetSection: menubar.SectionHidden,
		Source:        "drag",
	})
	if err == nil {
		t.Fatal("expected error when window move fails and separator is off-screen")
	}
	if persisted {
		t.Fatal("failed move MUST NOT persist config")
	}
	if trayActive {
		t.Fatal("temporary tray compaction MUST be restored on failure")
	}
	if len(b.overrideCalls) == 0 || b.overrideCalls[len(b.overrideCalls)-1].active {
		t.Fatalf("temporary move override MUST be cleared on failure, got %+v", b.overrideCalls)
	}
	st := p.Status()
	if st.LastError == "" {
		t.Fatal("expected LastError to be populated on failure")
	}
	if st.LastActionNote != "" {
		t.Fatalf("LastActionNote must NOT duplicate LastError, got %q", st.LastActionNote)
	}
	p.ClearError()
	stAfter := p.Status()
	if stAfter.LastError != "" || stAfter.LastActionNote != "" {
		t.Fatalf("ClearError must clear both LastError and LastActionNote, got err=%q note=%q", stAfter.LastError, stAfter.LastActionNote)
	}
}

func TestIceMoveDegradesGracefullyToOnScreenCmdDragWhenUnsupported(t *testing.T) {
	snap := menubar.LiveSnapshot{
		AccessibilityTrusted: true,
		DisplayID:            1,
		SeparatorFound:       true,
		SeparatorWindowID:    14076,
		SeparatorX:           1000,
		SeparatorY:           0,
		SeparatorWidth:       26,
		SeparatorHeight:      33,
		SeparatorOnScreen:    true,
		SpacerFound:          true,
		SpacerWindowID:       14077,
		SpacerX:              984,
		SpacerWidth:          16,
		SpacerOrderValid:     true,
		ScreenOriginX:        0,
		ScreenWidth:          1728,
		Items: []menubar.LiveMenuItem{
			{ID: "wechat", IdentityKey: "com.tencent.xinWeChat::Item-0::#0", WindowID: 13605, SourcePID: 4001, OwnerPID: 84362, Owner: "WeChat", X: 1100, Y: 0, Width: 38, Height: 33, OnScreen: true, Zone: "visible"},
		},
	}

	b := newIceFakeBackend(snap)
	b.onWinMove = func(call iceMoveCall, s *menubar.LiveSnapshot) error {
		return errors.New("window_move_unsupported")
	}
	b.onDrag = func(attempt int, call dragCall, s *menubar.LiveSnapshot) error {
		s.Items[0].X = s.SpacerX - 40
		s.Items[0].Zone = "hidden"
		return nil
	}

	p := menubar.NewWithBackend(plugin.HostCallbacks{}, true, b)
	p.SetTimingForTests(time.Millisecond, 10*time.Millisecond, time.Millisecond, time.Millisecond)
	if err := p.Activate(); err != nil {
		t.Fatalf("Activate failed: %v", err)
	}
	defer p.Close()

	if _, err := p.ExecuteMoveIntent(menubar.MoveIntent{
		ItemKey:       "com.tencent.xinWeChat::Item-0::#0",
		WindowID:      13605,
		TargetSection: menubar.SectionHidden,
		Source:        "drag",
	}); err != nil {
		t.Fatalf("expected graceful fallback to on-screen CmdDrag, got err: %v", err)
	}
	if len(b.winMoveCalls) != 1 || len(b.dragCalls) != 1 {
		t.Fatalf("expected 1 window move attempt + 1 fallback CmdDrag, got win=%d drag=%d", len(b.winMoveCalls), len(b.dragCalls))
	}
}
