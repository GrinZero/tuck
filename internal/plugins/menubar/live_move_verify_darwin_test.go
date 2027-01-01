//go:build darwin

package menubar_test

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/pocketlake/tuck/internal/plugin"
	"github.com/pocketlake/tuck/internal/plugins/menubar"
	"github.com/pocketlake/tuck/internal/sysbridge"
)

func maybeCaptureMenuBar(t *testing.T, filename string) {
	t.Helper()
	dir := os.Getenv("TUCK_LIVE_CAPTURE_DIR")
	if dir == "" {
		return
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Logf("capture mkdir failed: %v", err)
		return
	}
	out := filepath.Join(dir, filename)
	if err := exec.Command("screencapture", "-x", "-R", "0,0,1728,44", out).Run(); err != nil {
		t.Logf("screencapture %s failed: %v", out, err)
		return
	}
	t.Logf("CAPTURED_MENUBAR: %s", out)
}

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

func waitForSettledLiveMenuBar(t *testing.T, maxWait time.Duration) menubar.LiveSnapshot {
	t.Helper()
	deadline := time.Now().Add(maxWait)
	var snap menubar.LiveSnapshot
	for {
		snap = probeLiveSnapshot(t)
		if snap.SeparatorFound && snap.SeparatorOnScreen && snap.SpacerFound &&
			menubar.IsSpacerOrderValid(snap) && menubar.IsAlwaysHiddenOrderValid(snap) {
			return snap
		}
		if time.Now().After(deadline) {
			return snap
		}
		time.Sleep(250 * time.Millisecond)
	}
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
	if dumpPath := os.Getenv("TUCK_LIVE_PROBE_JSON_OUT"); dumpPath != "" {
		// Also attach real 2x captured icons so UI verification renders real live pixels.
		var wids []uint32
		for _, it := range snap.Items {
			if it.WindowID != 0 {
				wids = append(wids, it.WindowID)
			}
		}
		if len(wids) > 0 {
			p := menubar.New(plugin.HostCallbacks{}, false)
			_ = p.Activate()
			p.SetPreviewVisible(true)
			p.RefreshLiveItems()
			time.Sleep(500 * time.Millisecond)
			st := p.Status()
			_ = p.Close()
			byWID := make(map[uint32]menubar.LiveMenuItem, len(st.LiveItems))
			for _, it := range st.LiveItems {
				byWID[it.WindowID] = it
			}
			for i := range snap.Items {
				if enriched, ok := byWID[snap.Items[i].WindowID]; ok && len(enriched.PNGData) > 0 {
					snap.Items[i].IconPNGB64 = base64.StdEncoding.EncodeToString(enriched.PNGData)
					snap.Items[i].HasRealPixels = enriched.HasRealPixels
				}
			}
		}
		if raw, err := json.Marshal(snap); err == nil {
			_ = os.WriteFile(dumpPath, raw, 0o644)
			t.Logf("DUMPED_JSON: %s (%d bytes)", dumpPath, len(raw))
		}
	}
	if os.Getenv("TUCK_LIVE_RESTORE_HIDDEN_TO_VISIBLE") == "1" {
		for _, it := range snap.Items {
			if it.Zone == string(menubar.SectionHidden) || it.Zone == string(menubar.SectionAlwaysHidden) {
				cur := probeLiveSnapshot(t)
				curItem, ok, _ := menubar.ResolveTargetIdentity(cur.Items, it.StableKey(), it.WindowID, it.BundleID, it.Title, it.Disambiguator)
				if !ok {
					continue
				}
				intent := menubar.MoveIntent{
					ItemKey:       curItem.StableKey(),
					WindowID:      curItem.WindowID,
					TargetSection: menubar.SectionVisible,
					Source:        "live_restore",
				}
				plan, err := menubar.ComputeWindowMovePlan(curItem, intent, cur)
				if err != nil {
					t.Fatalf("restore plan %q: %v", curItem.Owner, err)
				}
				if err := sysbridge.MenuBarMoveWindowAnchored(plan.SrcWindowID, plan.OwnerPID, plan.TargetWindowID, plan.PlaceLeft); err != nil {
					t.Fatalf("restore move %q: %v", curItem.Owner, err)
				}
				time.Sleep(150 * time.Millisecond)
				t.Logf("RESTORED_TO_VISIBLE: %q (wid=%d)", curItem.Owner, curItem.WindowID)
			}
		}
	}
}

// TestLiveMacOS26IceWindowAnchoredMoveRoundTrip runs a real, reversible macOS menu bar move
// round-trip (Visible -> Hidden consecutive x2 -> restore back to Visible) when TUCK_LIVE_MOVE_VERIFY=1.
func TestLiveMacOS26IceWindowAnchoredMoveRoundTrip(t *testing.T) {
	if os.Getenv("TUCK_LIVE_MOVE_VERIFY") != "1" {
		t.Skip("set TUCK_LIVE_MOVE_VERIFY=1 to execute live interactive menu bar move round-trip")
	}
	_, _ = sysbridge.MenuBarResolveAXJSON(800)
	before := waitForSettledLiveMenuBar(t, 4*time.Second)
	if !before.AccessibilityTrusted {
		t.Fatal("Accessibility permission is required for live move test")
	}
	if !before.SeparatorFound || !before.SpacerFound {
		t.Fatalf("expected active Tuck separator & spacer on live menu bar: sep=%v spacer=%v", before.SeparatorFound, before.SpacerFound)
	}
	t.Logf("BEFORE: sep(wid=%d pid=%d x=%d w=%d on=%v) spacer(wid=%d pid=%d x=%d w=%d on=%v valid=%v) ahValid=%v notch=[%d..%d]",
		before.SeparatorWindowID, before.SeparatorOwnerPID, before.SeparatorX, before.SeparatorWidth, before.SeparatorOnScreen,
		before.SpacerWindowID, before.SpacerOwnerPID, before.SpacerX, before.SpacerWidth, before.SpacerOnScreen, before.SpacerOrderValid,
		before.AlwaysHiddenOrderValid, before.NotchLeftX, before.NotchRightX)
	if !before.SeparatorOnScreen {
		t.Fatalf("initial separator must be on-screen before round-trip: sepX=%d w=%d notch=[%d..%d]",
			before.SeparatorX, before.SeparatorWidth, before.NotchLeftX, before.NotchRightX)
	}
	if !menubar.IsSpacerOrderValid(before) || !menubar.IsAlwaysHiddenOrderValid(before) {
		t.Fatalf("initial control order must be valid before round-trip: spacerValid=%v ahValid=%v sepX=%d spacerX=%d ahSepX=%d ahSpacerX=%d",
			menubar.IsSpacerOrderValid(before), menubar.IsAlwaysHiddenOrderValid(before),
			before.SeparatorX, before.SpacerX, before.AlwaysHiddenSepX, before.AlwaysHiddenSpacerX)
	}
	if before.SeparatorOwnerPID <= 0 || before.SpacerOwnerPID <= 0 {
		t.Fatalf("expected non-zero control owner PIDs: sepPID=%d spacerPID=%d", before.SeparatorOwnerPID, before.SpacerOwnerPID)
	}
	maybeCaptureMenuBar(t, "01-menubar-before.png")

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

	// Track items we moved so defer ALWAYS restores them back to their original Visible positions
	// and hard-fails the test if any item fails to restore or control anchors remain off-screen/inverted.
	moved := make([]candidate, 0, len(cands))
	defer func() {
		var restoreErrs []string
		for i := len(moved) - 1; i >= 0; i-- {
			c := moved[i]
			cur := probeLiveSnapshot(t)
			curItem, ok, _ := menubar.ResolveTargetIdentity(cur.Items, c.item.StableKey(), c.item.WindowID, c.item.BundleID, c.item.Title, c.item.Disambiguator)
			if !ok {
				restoreErrs = append(restoreErrs, fmt.Sprintf("restore target %q (wid=%d) not found", c.item.Owner, c.item.WindowID))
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
				restoreErrs = append(restoreErrs, fmt.Sprintf("restore plan for %q failed: %v", curItem.Owner, err))
				continue
			}
			var moveErr error
			for retry := 0; retry < 3; retry++ {
				moveErr = sysbridge.MenuBarMoveWindowAnchored(plan.SrcWindowID, plan.OwnerPID, plan.TargetWindowID, plan.PlaceLeft)
				if moveErr == nil {
					break
				}
				time.Sleep(250 * time.Millisecond)
			}
			if moveErr != nil {
				restoreErrs = append(restoreErrs, fmt.Sprintf("restore move for %q failed: %v", curItem.Owner, moveErr))
				continue
			}
			time.Sleep(150 * time.Millisecond)
			afterRestore := probeLiveSnapshot(t)
			restoredItem, verified, msg := menubar.VerifyMoveResult(curItem, restoreIntent, cur, afterRestore)
			t.Logf("RESTORE %q (wid=%d): verified=%v msg=%q newX=%d zone=%s",
				curItem.Owner, curItem.WindowID, verified, msg, restoredItem.X, restoredItem.Zone)
			if !verified {
				restoreErrs = append(restoreErrs, fmt.Sprintf("restore verify for %q failed: %s", curItem.Owner, msg))
			}
		}

		// Wait for macOS 26's transient purple screencapture privacy pill (~48pt) to clear
		// before asserting final settled separator visibility & capturing 04-menubar-restored.png.
		afterAll := waitForSettledLiveMenuBar(t, 15*time.Second)
		t.Logf("AFTER_RESTORE: sep(wid=%d x=%d w=%d on=%v) spacer(wid=%d x=%d w=%d valid=%v) ahValid=%v notch=[%d..%d]",
			afterAll.SeparatorWindowID, afterAll.SeparatorX, afterAll.SeparatorWidth, afterAll.SeparatorOnScreen,
			afterAll.SpacerWindowID, afterAll.SpacerX, afterAll.SpacerWidth, menubar.IsSpacerOrderValid(afterAll),
			menubar.IsAlwaysHiddenOrderValid(afterAll), afterAll.NotchLeftX, afterAll.NotchRightX)
		maybeCaptureMenuBar(t, "04-menubar-restored.png")

		if len(restoreErrs) > 0 {
			t.Fatalf("live restore failed: %s", strings.Join(restoreErrs, "; "))
		}
		if !afterAll.SeparatorFound || !afterAll.SeparatorOnScreen {
			t.Fatalf("post-restore separator missing or off-screen: found=%v onScreen=%v sepX=%d w=%d notch=[%d..%d]",
				afterAll.SeparatorFound, afterAll.SeparatorOnScreen, afterAll.SeparatorX, afterAll.SeparatorWidth, afterAll.NotchLeftX, afterAll.NotchRightX)
		}
		if !afterAll.SpacerFound {
			t.Fatalf("post-restore spacer missing: spacerFound=false sepX=%d", afterAll.SeparatorX)
		}
		if !menubar.IsSpacerOrderValid(afterAll) || !menubar.IsAlwaysHiddenOrderValid(afterAll) {
			t.Fatalf("post-restore control order invalid: spacerValid=%v ahValid=%v sepX=%d spacerX=%d ahSepX=%d ahSpacerX=%d",
				menubar.IsSpacerOrderValid(afterAll), menubar.IsAlwaysHiddenOrderValid(afterAll),
				afterAll.SeparatorX, afterAll.SpacerX, afterAll.AlwaysHiddenSepX, afterAll.AlwaysHiddenSpacerX)
		}
		for _, c := range moved {
			it, ok, _ := menubar.ResolveTargetIdentity(afterAll.Items, c.item.StableKey(), c.item.WindowID, c.item.BundleID, c.item.Title, c.item.Disambiguator)
			if !ok {
				t.Fatalf("post-restore item %q (wid=%d) missing from final snapshot", c.item.Owner, c.item.WindowID)
			}
			if it.Zone != string(menubar.SectionVisible) {
				t.Fatalf("post-restore item %q expected zone=visible, got %q (x=%d)", c.item.Owner, it.Zone, it.X)
			}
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
	maybeCaptureMenuBar(t, "02-menubar-hidden-2-items.png")

	// Also verify 3rd-zone (Always-Hidden) move if always_hidden_spacer is active on this machine.
	snapAH := probeLiveSnapshot(t)
	if snapAH.AlwaysHiddenSpacerFound && len(moved) > 0 {
		target := moved[0]
		curItem, ok, ambig := menubar.ResolveTargetIdentity(snapAH.Items, target.item.StableKey(), target.item.WindowID, target.item.BundleID, target.item.Title, target.item.Disambiguator)
		if ok && !ambig {
			ahIntent := menubar.MoveIntent{
				ItemKey:       curItem.StableKey(),
				WindowID:      curItem.WindowID,
				TargetSection: menubar.SectionAlwaysHidden,
				Source:        "live_verify_ah",
			}
			ahPlan, ahErr := menubar.ComputeWindowMovePlan(curItem, ahIntent, snapAH)
			if ahErr != nil {
				t.Fatalf("AH ComputeWindowMovePlan failed: %v", ahErr)
			}
			t.Logf("STEP AH MOVE %q (wid=%d x=%d) -> targetWID=%d(%s) placeLeft=%v (ahSpacerX=%d)",
				curItem.Owner, ahPlan.SrcWindowID, curItem.X, ahPlan.TargetWindowID, ahPlan.TargetLabel, ahPlan.PlaceLeft, snapAH.AlwaysHiddenSpacerX)
			if err := sysbridge.MenuBarMoveWindowAnchored(ahPlan.SrcWindowID, ahPlan.OwnerPID, ahPlan.TargetWindowID, ahPlan.PlaceLeft); err != nil {
				t.Fatalf("AH MenuBarMoveWindowAnchored failed: %v", err)
			}
			time.Sleep(150 * time.Millisecond)
			afterAH := probeLiveSnapshot(t)
			afterAHItem, verifiedAH, msgAH := menubar.VerifyMoveResult(curItem, ahIntent, snapAH, afterAH)
			t.Logf("STEP AH AFTER %q: verified=%v msg=%q oldX=%d newX=%d zone=%s ahSpacerX=%d",
				curItem.Owner, verifiedAH, msgAH, curItem.X, afterAHItem.X, afterAHItem.Zone, afterAH.AlwaysHiddenSpacerX)
			if !verifiedAH {
				t.Fatalf("AH VerifyMoveResult failed: %s", msgAH)
			}
			maybeCaptureMenuBar(t, "03-menubar-always-hidden.png")
		}
	}
}
