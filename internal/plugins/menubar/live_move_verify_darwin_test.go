//go:build darwin

package menubar_test

import (
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/pocketlake/tuck/internal/plugins/menubar"
	"github.com/pocketlake/tuck/internal/sysbridge"
)

func probeLiveSnapshot(t *testing.T) menubar.LiveSnapshot {
	t.Helper()
	raw, err := sysbridge.MenuBarProbeGeometryJSON()
	if err != nil {
		t.Fatalf("MenuBarProbeGeometryJSON failed: %v", err)
	}
	var snap menubar.LiveSnapshot
	if err := json.Unmarshal([]byte(raw), &snap); err != nil {
		t.Fatalf("unmarshal live snapshot failed: %v", err)
	}
	return snap
}

// TestLiveMacOS26ProbeDump prints the real menu bar geometry snapshot when TUCK_LIVE_PROBE_DUMP=1.
func TestLiveMacOS26ProbeDump(t *testing.T) {
	if os.Getenv("TUCK_LIVE_PROBE_DUMP") != "1" {
		t.Skip("set TUCK_LIVE_PROBE_DUMP=1 to dump live macOS menu bar geometry")
	}
	_, _ = sysbridge.MenuBarResolveAXJSON(800)
	snap := probeLiveSnapshot(t)
	t.Logf("disp=%d ax=%v sc=%v screen=[%d..%d] notch=[%d..%d]",
		snap.DisplayID, snap.AccessibilityTrusted, snap.ScreenCaptureAccess,
		snap.ScreenOriginX, snap.ScreenOriginX+snap.ScreenWidth, snap.NotchLeftX, snap.NotchRightX)
	t.Logf("sep: found=%v wid=%d x=%d w=%d on=%v | spacer: found=%v wid=%d x=%d w=%d on=%v valid=%v",
		snap.SeparatorFound, snap.SeparatorWindowID, snap.SeparatorX, snap.SeparatorWidth, snap.SeparatorOnScreen,
		snap.SpacerFound, snap.SpacerWindowID, snap.SpacerX, snap.SpacerWidth, snap.SpacerOnScreen, snap.SpacerOrderValid)
	t.Logf("health_desc: %s", menubar.DescribeEntryOffScreenHealth(snap, false))
	for _, it := range snap.Items {
		t.Logf("  wid=%5d ownerPID=%5d srcPID=%5d zone=%-13s on=%-5v immov=%-5v x=%5d w=%3d owner=%q title=%q key=%q",
			it.WindowID, it.OwnerPID, it.SourcePID, it.Zone, it.OnScreen, it.Immovable, it.X, it.Width, it.Owner, it.Title, it.StableKey())
	}
}

// TestLiveMacOS26IceWindowAnchoredMoveRoundTrip runs a real, reversible macOS menu bar move
// round-trip (Visible -> Hidden consecutive x2 -> restore back to Visible) when TUCK_LIVE_MOVE_VERIFY=1.
func TestLiveMacOS26IceWindowAnchoredMoveRoundTrip(t *testing.T) {
	if os.Getenv("TUCK_LIVE_MOVE_VERIFY") != "1" {
		t.Skip("set TUCK_LIVE_MOVE_VERIFY=1 to execute live interactive menu bar move round-trip")
	}
	_, _ = sysbridge.MenuBarResolveAXJSON(800)
	before := probeLiveSnapshot(t)
	if !before.AccessibilityTrusted {
		t.Fatal("Accessibility permission is required for live move test")
	}
	if !before.SeparatorFound || !before.SpacerFound {
		t.Fatalf("expected active Tuck separator & spacer on live menu bar: sep=%v spacer=%v", before.SeparatorFound, before.SpacerFound)
	}
	t.Logf("BEFORE: sep(wid=%d x=%d w=%d on=%v) spacer(wid=%d x=%d w=%d on=%v) notch=[%d..%d]",
		before.SeparatorWindowID, before.SeparatorX, before.SeparatorWidth, before.SeparatorOnScreen,
		before.SpacerWindowID, before.SpacerX, before.SpacerWidth, before.SpacerOnScreen,
		before.NotchLeftX, before.NotchRightX)

	// Collect movable visible items that have a right neighbor we can anchor back to during restore.
	var visible []menubar.LiveMenuItem
	for _, it := range before.Items {
		if it.Zone == string(menubar.SectionVisible) {
			visible = append(visible, it)
		}
	}
	type candidate struct {
		item          menubar.LiveMenuItem
		restoreAnchor menubar.LiveMenuItem
	}
	var cands []candidate
	for i := 0; i < len(visible)-1; i++ {
		it := visible[i]
		if it.Immovable || it.WindowID == 0 || it.OwnerPID <= 0 || !it.OnScreen {
			continue
		}
		if menubar.IsKnownSystemMenuItem(it) {
			continue
		}
		// Pick a non-adjacent pair or track exact right neighbor (for 2 items, restore in reverse order).
		cands = append(cands, candidate{item: it, restoreAnchor: visible[i+1]})
		if len(cands) == 2 {
			break
		}
	}
	if len(cands) == 0 {
		t.Fatal("no movable third-party visible menu bar item found for live round-trip")
	}

	// Track items we moved so defer ALWAYS restores them back to their original Visible positions.
	moved := make([]candidate, 0, len(cands))
	defer func() {
		for i := len(moved) - 1; i >= 0; i-- {
			c := moved[i]
			cur := probeLiveSnapshot(t)
			curItem, ok, _ := menubar.ResolveTargetIdentity(cur.Items, c.item.StableKey(), c.item.WindowID, c.item.BundleID, c.item.Title, c.item.Disambiguator)
			if !ok {
				t.Logf("RESTORE skip: item %q (wid=%d) not found", c.item.Owner, c.item.WindowID)
				continue
			}
			restoreIntent := menubar.MoveIntent{
				ItemKey:        curItem.StableKey(),
				WindowID:       curItem.WindowID,
				TargetSection:  menubar.SectionVisible,
				AnchorKey:      c.restoreAnchor.StableKey(),
				AnchorWindowID: c.restoreAnchor.WindowID,
				InsertBefore:   true,
				Source:         "live_restore",
			}
			plan, err := menubar.ComputeWindowMovePlan(curItem, restoreIntent, cur)
			if err != nil {
				t.Errorf("RESTORE plan for %q failed: %v", curItem.Owner, err)
				continue
			}
			if err := sysbridge.MenuBarMoveWindowAnchored(plan.SrcWindowID, plan.OwnerPID, plan.TargetWindowID, plan.PlaceLeft); err != nil {
				t.Errorf("RESTORE move for %q failed: %v", curItem.Owner, err)
				continue
			}
			time.Sleep(150 * time.Millisecond)
			afterRestore := probeLiveSnapshot(t)
			restoredItem, verified, msg := menubar.VerifyMoveResult(curItem, restoreIntent, cur, afterRestore)
			t.Logf("RESTORE %q (wid=%d): verified=%v msg=%q newX=%d zone=%s",
				curItem.Owner, curItem.WindowID, verified, msg, restoredItem.X, restoredItem.Zone)
		}
	}()

	// Execute consecutive moves from Visible -> Hidden!
	for idx, c := range cands {
		snap := probeLiveSnapshot(t)
		curItem, ok, ambig := menubar.ResolveTargetIdentity(snap.Items, c.item.StableKey(), c.item.WindowID, c.item.BundleID, c.item.Title, c.item.Disambiguator)
		if !ok || ambig {
			t.Fatalf("step %d: failed to resolve %q (wid=%d)", idx+1, c.item.Owner, c.item.WindowID)
		}
		intent := menubar.MoveIntent{
			ItemKey:       curItem.StableKey(),
			WindowID:      curItem.WindowID,
			TargetSection: menubar.SectionHidden,
			Source:        "live_verify",
		}
		plan, err := menubar.ComputeWindowMovePlan(curItem, intent, snap)
		if err != nil {
			t.Fatalf("step %d: ComputeWindowMovePlan failed: %v", idx+1, err)
		}
		t.Logf("STEP %d MOVE %q (wid=%d ownerPID=%d x=%d on=%v) -> targetWID=%d(%s) placeLeft=%v (sepOn=%v sepX=%d spacerX=%d)",
			idx+1, curItem.Owner, plan.SrcWindowID, plan.OwnerPID, curItem.X, curItem.OnScreen,
			plan.TargetWindowID, plan.TargetLabel, plan.PlaceLeft, snap.SeparatorOnScreen, snap.SeparatorX, snap.SpacerX)

		if err := sysbridge.MenuBarMoveWindowAnchored(plan.SrcWindowID, plan.OwnerPID, plan.TargetWindowID, plan.PlaceLeft); err != nil {
			t.Fatalf("step %d: MenuBarMoveWindowAnchored failed: %v", idx+1, err)
		}
		moved = append(moved, c)
		time.Sleep(150 * time.Millisecond)

		after := probeLiveSnapshot(t)
		afterItem, verified, msg := menubar.VerifyMoveResult(curItem, intent, snap, after)
		t.Logf("STEP %d AFTER %q: verified=%v msg=%q oldX=%d newX=%d zone=%s sepX=%d sepOn=%v spacerX=%d",
			idx+1, curItem.Owner, verified, msg, curItem.X, afterItem.X, afterItem.Zone, after.SeparatorX, after.SeparatorOnScreen, after.SpacerX)
		if !verified {
			t.Fatalf("step %d: VerifyMoveResult failed: %s", idx+1, msg)
		}
	}
}
