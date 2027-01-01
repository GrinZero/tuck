package menubar

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/pocketlake/tuck/internal/config"
)

// IsSpacerOrderValid reports whether Tuck's hidden spacer sits strictly to the left of the separator.
func IsSpacerOrderValid(snap LiveSnapshot) bool {
	if !snap.SeparatorFound || !snap.SpacerFound {
		return true
	}
	if snap.SpacerX > snap.SeparatorX+2 {
		return false
	}
	return snap.SpacerOrderValid
}

// IsAlwaysHiddenOrderValid reports whether Tuck's 3rd-zone control items (always_hidden_spacer,
// always_hidden_sep) sit strictly to the left of the hidden spacer and separator.
// Computed directly from measured coordinates so out-of-order 3rd-zone controls can never
// misclassify Visible or Hidden icons into Always-Hidden.
func IsAlwaysHiddenOrderValid(snap LiveSnapshot) bool {
	spacerValid := IsSpacerOrderValid(snap)
	if snap.AlwaysHiddenSepFound {
		if snap.SpacerFound && spacerValid && snap.AlwaysHiddenSepX > snap.SpacerX+2 {
			return false
		}
		if snap.SeparatorFound && snap.AlwaysHiddenSepX > snap.SeparatorX+2 {
			return false
		}
	}
	if snap.AlwaysHiddenSpacerFound {
		if snap.AlwaysHiddenSepFound && snap.AlwaysHiddenSpacerX > snap.AlwaysHiddenSepX+2 {
			return false
		}
		if snap.SpacerFound && spacerValid && snap.AlwaysHiddenSpacerX > snap.SpacerX+2 {
			return false
		}
		if snap.SeparatorFound && snap.AlwaysHiddenSpacerX > snap.SeparatorX+2 {
			return false
		}
	}
	return true
}

// IsOwnTrayOrderValid reports whether Tuck's own tray status item (whale head) sits to the
// right of the main separator so Tuck never hides its own entry icon behind its spacers.
func IsOwnTrayOrderValid(snap LiveSnapshot) bool {
	if !snap.SeparatorFound || !snap.OwnTrayFound {
		return true
	}
	return snap.OwnTrayX >= snap.SeparatorX-2
}

// ValidateDividerGeometry performs unified 3-zone divider ordering validation across
// separator, hidden spacer, always-hidden separator, and always-hidden spacer.
func ValidateDividerGeometry(snap LiveSnapshot) (bool, string) {
	if !snap.SeparatorFound {
		return false, "未定位到顶栏分隔符"
	}
	if snap.SpacerFound && (!snap.SpacerOrderValid || snap.SpacerX > snap.SeparatorX+2) {
		return false, "顶栏分隔符与隐藏区撑开条顺序异常"
	}
	if snap.AlwaysHiddenSpacerFound {
		if snap.AlwaysHiddenSpacerX > snap.SeparatorX+2 {
			return false, "始终隐藏撑开条位于主分隔符右侧，顺序异常"
		}
		if snap.SpacerFound && snap.AlwaysHiddenSpacerX > snap.SpacerX+2 {
			return false, "始终隐藏撑开条位于隐藏区撑开条右侧，顺序异常"
		}
	}
	if snap.AlwaysHiddenSepFound {
		if snap.AlwaysHiddenSepX > snap.SeparatorX+2 {
			return false, "始终隐藏分隔符位于主分隔符右侧，顺序异常"
		}
		if snap.SpacerFound && snap.AlwaysHiddenSepX > snap.SpacerX+2 {
			return false, "始终隐藏分隔符位于隐藏区撑开条右侧，顺序异常"
		}
		if snap.AlwaysHiddenSpacerFound && snap.AlwaysHiddenSpacerX > snap.AlwaysHiddenSepX+2 {
			return false, "始终隐藏撑开条位于始终隐藏分隔符右侧，顺序异常"
		}
	}
	return true, ""
}

// ClassifyZone determines the true zone ("always_hidden", "hidden", or "visible") of an item
// from its real horizontal center relative to Tuck's spacers/separators.
// Third-section boundaries are honored only when they sit validly to the left of the primary boundary.
// When strict verification is required, callers must also confirm ValidateDividerGeometry(snap) is true.
func ClassifyZone(itemCenterX int, snap LiveSnapshot, onScreen bool) string {
	ahValid := IsAlwaysHiddenOrderValid(snap)
	if ahValid && snap.AlwaysHiddenSpacerFound && itemCenterX < snap.AlwaysHiddenSpacerX {
		return string(SectionAlwaysHidden)
	}
	if ahValid && snap.AlwaysHiddenSepFound && !snap.AlwaysHiddenSpacerFound && itemCenterX < snap.AlwaysHiddenSepX {
		return string(SectionAlwaysHidden)
	}
	if snap.SpacerFound && IsSpacerOrderValid(snap) {
		if itemCenterX < snap.SpacerX {
			return string(SectionHidden)
		}
		return string(SectionVisible)
	}
	if snap.SeparatorFound {
		if itemCenterX < snap.SeparatorX {
			return string(SectionHidden)
		}
		return string(SectionVisible)
	}
	if onScreen {
		return string(SectionVisible)
	}
	return string(SectionHidden)
}

// ResolveTargetIdentity finds an item without guessing when duplicate names/bundles exist.
// Returns (item, found, ambiguous).
func ResolveTargetIdentity(items []LiveMenuItem, itemKey string, windowID uint32, bundleID, title, disambiguator string) (LiveMenuItem, bool, bool) {
	// 1. Exact session WindowID match (strongest within same live session).
	if windowID != 0 {
		for _, it := range items {
			if it.WindowID == windowID {
				return it, true, false
			}
		}
	}
	// 2. Exact stable IdentityKey or session ID match (must be unique).
	if itemKey != "" {
		var matches []LiveMenuItem
		for _, it := range items {
			if it.IdentityKey == itemKey || it.ID == itemKey {
				matches = append(matches, it)
			}
		}
		if len(matches) == 1 {
			return matches[0], true, false
		}
		if len(matches) > 1 {
			return LiveMenuItem{}, false, true
		}
	}
	// 3. Structured source identity: BundleID + Title + Disambiguator (never guess on duplicates).
	if bundleID != "" {
		var matches []LiveMenuItem
		for _, it := range items {
			if it.BundleID != bundleID {
				continue
			}
			if title != "" && it.Title != title {
				continue
			}
			if disambiguator != "" && it.Disambiguator != "" && it.Disambiguator != disambiguator {
				continue
			}
			matches = append(matches, it)
		}
		if len(matches) == 1 {
			return matches[0], true, false
		}
		if len(matches) > 1 {
			return LiveMenuItem{}, false, true
		}
	}
	return LiveMenuItem{}, false, false
}

// isInsideNotch checks whether coordinate x lands inside the hardware notch dead zone [NotchLeftX, NotchRightX].
func isInsideNotch(x int, snap LiveSnapshot) bool {
	if snap.NotchRightX <= 0 {
		return false
	}
	left := snap.NotchLeftX
	if left <= 0 {
		left = snap.ScreenOriginX
	}
	return x >= left-4 && x <= snap.NotchRightX+4
}

// ComputeDragPlan computes physical Cmd+Drag coordinates for legacy two-zone cross-barrier calls.
func ComputeDragPlan(item LiveMenuItem, snap LiveSnapshot, toHidden bool, retry bool) (DragPlan, error) {
	sec := SectionVisible
	if toHidden {
		sec = SectionHidden
	}
	return ComputeMoveIntentPlan(item, MoveIntent{
		ItemKey:       item.StableKey(),
		WindowID:      item.WindowID,
		TargetSection: sec,
	}, snap, retry)
}

func isGenericItemTitle(title string) bool {
	t := strings.ToLower(strings.TrimSpace(title))
	return t == "" || t == "item" || strings.HasPrefix(t, "item-")
}

func isControlCenterBundle(bundleID string) bool {
	return strings.EqualFold(strings.TrimSpace(bundleID), "com.apple.controlcenter")
}

func isControlCenterName(name string) bool {
	low := strings.ToLower(strings.TrimSpace(name))
	return low == "control center" || low == "控制中心"
}

// IsUnstablePositionalKey reports whether a preference key is a volatile macOS 26
// Control Center placeholder (e.g. "Control Center::Item-0::#3" or localized "控制中心::Item-0::#3")
// whose trailing #N changes whenever any status bar item moves, launches, or exits.
// Such keys MUST NEVER drive background auto-reconciliation or be persisted as cross-session preferences.
func IsUnstablePositionalKey(key string) bool {
	low := strings.ToLower(strings.TrimSpace(key))
	if low == "" {
		return false
	}
	return strings.HasPrefix(low, "control center::item") ||
		strings.HasPrefix(low, "com.apple.controlcenter::item") ||
		strings.HasPrefix(low, "控制中心::item")
}

// HasStableConfigIdentity reports whether a live item has a real application or system
// widget identity rather than an unresolved macOS 26 Control Center generic "Item-0" slot.
// System BundleID (com.apple.controlcenter) + generic title is rejected first regardless of
// localized AppName/Owner (such as Chinese "控制中心").
func HasStableConfigIdentity(it LiveMenuItem) bool {
	bundle := strings.ToLower(strings.TrimSpace(it.BundleID))
	owner := strings.TrimSpace(it.Owner)
	appName := strings.TrimSpace(it.AppName)
	title := strings.TrimSpace(it.Title)

	// Reject Control Center generic placeholder slots first, regardless of localization.
	if isControlCenterBundle(bundle) {
		return !isGenericItemTitle(title)
	}
	if bundle == "" && (isControlCenterName(appName) || isControlCenterName(owner)) && isGenericItemTitle(title) {
		return false
	}

	// Resolved non-Control-Center bundle or app name is always stable.
	if bundle != "" {
		return true
	}
	if appName != "" && !isControlCenterName(appName) {
		return true
	}
	if owner != "" && !isControlCenterName(owner) {
		return true
	}
	// Known Control Center built-in widgets (Clock, Battery, WiFi, BentoBox-0, etc.) have specific titles.
	if !isGenericItemTitle(title) {
		return true
	}
	return false
}

func itemNativeBaseKey(it LiveMenuItem) string {
	prefix := ""
	if b := strings.TrimSpace(it.BundleID); b != "" {
		prefix = b
	} else if a := strings.TrimSpace(it.AppName); a != "" && !isControlCenterName(a) {
		prefix = a
	} else if o := strings.TrimSpace(it.Owner); o != "" {
		prefix = o
	}
	if prefix == "" {
		return ""
	}
	titlePart := strings.TrimSpace(it.Title)
	if titlePart == "" {
		titlePart = "item"
	}
	return prefix + "::" + titlePart
}

// HasIndistinguishableDuplicate reports whether another live item in items shares the exact same
// native baseKey (BundleID/Owner + Title) as target, meaning they are only differentiated by
// positional #0/#1 suffixes that renumber on move/restart.
func HasIndistinguishableDuplicate(items []LiveMenuItem, target LiveMenuItem) bool {
	base := itemNativeBaseKey(target)
	if base == "" {
		return false
	}
	matches := 0
	for _, it := range items {
		if itemNativeBaseKey(it) == base {
			matches++
			if matches >= 2 {
				return true
			}
		}
	}
	return false
}

// RecomputeIdentityKeysAfterAX synchronously recomputes IdentityKey and Disambiguator
// across every affected (bundle/owner + title) group in strict left-to-right (X, WindowID)
// order, matching native tuck_menubar.m so late AX resolution never produces inverted #1/#0
// numbering and composite keys match on the very first pass.
func RecomputeIdentityKeysAfterAX(items []LiveMenuItem, updatedIndices []int) {
	if len(items) == 0 || len(updatedIndices) == 0 {
		return
	}
	affectedBases := make(map[string]bool, len(updatedIndices))
	updatedSet := make(map[int]bool, len(updatedIndices))
	for _, idx := range updatedIndices {
		if idx < 0 || idx >= len(items) {
			continue
		}
		updatedSet[idx] = true
		if bk := itemNativeBaseKey(items[idx]); bk != "" {
			affectedBases[bk] = true
		}
	}
	if len(updatedSet) == 0 {
		return
	}

	// Group every item belonging to an affected baseKey so the entire group is numbered
	// consistently left-to-right (#0, #1, ...) in parity with tuck_menubar.m.
	groups := make(map[string][]int, len(affectedBases))
	for i := range items {
		bk := itemNativeBaseKey(items[i])
		if bk == "" {
			continue
		}
		if affectedBases[bk] || updatedSet[i] {
			groups[bk] = append(groups[bk], i)
		}
	}

	for baseKey, idxs := range groups {
		slices.SortFunc(idxs, func(a, b int) int {
			if c := cmp.Compare(items[a].X, items[b].X); c != 0 {
				return c
			}
			if c := cmp.Compare(items[a].WindowID, items[b].WindowID); c != 0 {
				return c
			}
			return cmp.Compare(a, b)
		})
		for seq, idx := range idxs {
			it := &items[idx]
			disambig := "#" + strconv.Itoa(seq)
			it.IdentityKey = baseKey + "::" + disambig
			it.Disambiguator = disambig
			if it.WindowID != 0 && (strings.TrimSpace(it.ID) == "" || IsUnstablePositionalKey(it.ID)) {
				it.ID = fmt.Sprintf("%s::w%d", baseKey, it.WindowID)
			}
		}
	}
}

// IsHelperProcessIdentity reports whether an identifier (bundle ID, window title, or process name)
// belongs to a background Electron/Chromium/WebKit/XPC helper subprocess (such as com.electron.lark.helper)
// that cannot own a genuine user-interactive macOS menu bar status icon.
// It deliberately does NOT blanket-reject arbitrary "*.helper" bundles such as legitimate VPN companions.
func IsHelperProcessIdentity(raw string) bool {
	low := strings.ToLower(strings.TrimSpace(raw))
	if low == "" {
		return false
	}
	if strings.HasPrefix(low, "com.electron.") && (strings.HasSuffix(low, ".helper") || strings.Contains(low, ".helper.")) {
		return true
	}
	if strings.Contains(low, ".helper.renderer") ||
		strings.Contains(low, ".helper.gpu") ||
		strings.Contains(low, ".helper.plugin") ||
		strings.Contains(low, ".helper.alerts") ||
		strings.Contains(low, ".helper.network") ||
		strings.Contains(low, ".helper.utility") ||
		strings.Contains(low, ".helper.eh") ||
		strings.Contains(low, ".helper.np") ||
		strings.Contains(low, "helper (renderer)") ||
		strings.Contains(low, "helper (gpu)") ||
		strings.Contains(low, "helper (plugin)") ||
		strings.Contains(low, "helper (alerts)") ||
		strings.Contains(low, "helper (network)") ||
		strings.Contains(low, "helper (utility)") ||
		strings.HasSuffix(low, ".xpc") ||
		strings.HasSuffix(low, ".xpcservice") ||
		strings.Contains(low, "crashpad_handler") ||
		low == "com.apple.safariplatformsupport.helper" ||
		strings.HasPrefix(low, "com.apple.webkit.") {
		return true
	}
	return false
}

// IsTuckOwnItem reports whether a discovered status item belongs to Tuck itself.
func IsTuckOwnItem(it LiveMenuItem) bool {
	bid := strings.ToLower(strings.TrimSpace(it.BundleID))
	if bid == "dev.pocketlake.tuck" || bid == "dev.grinzero.tuck" {
		return true
	}
	app := strings.TrimSpace(it.AppName)
	if strings.EqualFold(app, "Tuck") {
		return true
	}
	title := strings.ToLower(strings.TrimSpace(it.Title))
	if strings.Contains(title, "dev.pocketlake.tuck") || strings.Contains(title, "dev.grinzero.tuck.menubar.") {
		return true
	}
	return false
}

// IsKnownSystemMenuItem reports whether it is a recognized macOS built-in system status widget.
func IsKnownSystemMenuItem(it LiveMenuItem) bool {
	switch strings.TrimSpace(it.Title) {
	case "Clock", "Battery", "BentoBox-0", "WiFi", "Siri", "Spotlight",
		"Sound", "Display", "Bluetooth", "FocusModes", "NowPlaying",
		"ScreenMirroring", "AirDrop", "TimeMachine", "VPN", "Weather",
		"Timer", "FastUserSwitching", "AccessibilityShortcuts", "Hearing",
		"KeyboardBrightness", "StageManager", "AudioVideoModule",
		"ScreenCapture", "ScreenSharing":
		return true
	}
	switch strings.ToLower(strings.TrimSpace(it.BundleID)) {
	case "com.apple.textinputmenuagent", "com.apple.spotlight", "com.apple.systemuiserver":
		return true
	}
	return false
}

// IsPhantomMenuItem reports whether it is a phantom / hidden-process / self status window
// that must never appear in Tuck's managed menu bar zones.
func IsPhantomMenuItem(it LiveMenuItem, snap LiveSnapshot) bool {
	if IsTuckOwnItem(it) {
		return true
	}
	if IsHelperProcessIdentity(it.BundleID) ||
		IsHelperProcessIdentity(it.Title) ||
		IsHelperProcessIdentity(it.Owner) ||
		IsHelperProcessIdentity(it.AppName) {
		return true
	}
	// Ordered-out / hidden window sitting on the visible side of an on-screen separator
	// while the menu bar is NOT auto-hidden is never a real visible icon.
	if !snap.MenuBarAutoHide && snap.SeparatorFound && snap.SeparatorOnScreen &&
		!it.OnScreen && it.X >= snap.SeparatorX-2 {
		return true
	}
	return false
}

// FilterPhantomMenuItems removes phantom/hidden-process/empty-on-screen ghost windows first,
// then deduplicates overlapping windows occupying the same (X, Width) slot using pixel/AX
// evidence and breaking ties in favor of the higher (newer) WindowID.
func FilterPhantomMenuItems(items []LiveMenuItem, snap LiveSnapshot, emptyOnScreenWIDs map[uint32]bool) []LiveMenuItem {
	if len(items) == 0 {
		return nil
	}
	filtered := make([]LiveMenuItem, 0, len(items))
	for _, it := range items {
		if IsPhantomMenuItem(it, snap) {
			continue
		}
		// Verified blank on-screen window under Screen Recording permission: draws zero visible
		// pixels on the actual menu bar, so omit it unless it is a known macOS system widget.
		if snap.ScreenCaptureAccess && it.OnScreen && it.WindowID != 0 &&
			emptyOnScreenWIDs[it.WindowID] && !it.HasRealPixels && !IsKnownSystemMenuItem(it) {
			continue
		}
		filtered = append(filtered, it)
	}
	if len(filtered) <= 1 {
		return filtered
	}

	// Deduplicate overlapping windows at the exact same (X, Width) slot within 2pt.
	// Priority: real pixels > on-screen > resolved non-Control-Center app > known system widget > higher WindowID.
	itemQuality := func(it LiveMenuItem) int {
		score := 0
		if it.HasRealPixels {
			score += 200
		}
		if it.OnScreen {
			score += 100
		}
		bid := strings.ToLower(strings.TrimSpace(it.BundleID))
		if bid != "" && bid != "com.apple.controlcenter" {
			score += 50
		} else {
			app := strings.ToLower(strings.TrimSpace(it.AppName))
			if app != "" && app != "control center" {
				score += 50
			}
		}
		if IsKnownSystemMenuItem(it) {
			score += 25
		}
		return score
	}
	betterSlotCandidate := func(cand, prev LiveMenuItem) bool {
		cq, pq := itemQuality(cand), itemQuality(prev)
		if cq != pq {
			return cq > pq
		}
		return cand.WindowID > prev.WindowID
	}

	out := make([]LiveMenuItem, 0, len(filtered))
	for _, it := range filtered {
		if len(out) > 0 && it.Width > 0 {
			prev := out[len(out)-1]
			if prev.Width > 0 && absInt(it.X-prev.X) <= 2 && absInt(it.Width-prev.Width) <= 2 {
				if betterSlotCandidate(it, prev) {
					out[len(out)-1] = it
				}
				continue
			}
		}
		out = append(out, it)
	}
	return out
}

// IsMoveIntentAlreadySatisfied reports whether the item is already physically in the
// requested target section and, when an anchor is specified, already immediately adjacent
// to that anchor on the requested side. Callers skip spacer expansion and Cmd+Drag when true.
func IsMoveIntentAlreadySatisfied(item LiveMenuItem, intent MoveIntent, snap LiveSnapshot) bool {
	if !snap.SeparatorFound {
		return false
	}
	liveZone := Section(ClassifyZone(item.X+item.Width/2, snap, item.OnScreen))
	if liveZone != intent.TargetSection {
		return false
	}
	if intent.AnchorKey == "" && intent.AnchorWindowID == 0 {
		return true
	}
	if (intent.AnchorKey != "" && (intent.AnchorKey == item.StableKey() || intent.AnchorKey == item.ID)) ||
		(intent.AnchorWindowID != 0 && intent.AnchorWindowID == item.WindowID) {
		return true
	}

	sectionItems := make([]LiveMenuItem, 0, len(snap.Items))
	for _, it := range snap.Items {
		z := Section(ClassifyZone(it.X+it.Width/2, snap, it.OnScreen))
		if z == intent.TargetSection {
			sectionItems = append(sectionItems, it)
		}
	}
	slices.SortFunc(sectionItems, func(a, b LiveMenuItem) int {
		if c := cmp.Compare(a.X, b.X); c != 0 {
			return c
		}
		return cmp.Compare(a.WindowID, b.WindowID)
	})

	itemIdx := -1
	anchorIdx := -1
	for i, it := range sectionItems {
		if itemIdx < 0 {
			if (item.WindowID != 0 && it.WindowID == item.WindowID) ||
				(item.WindowID == 0 && (it.StableKey() == item.StableKey() || (item.ID != "" && it.ID == item.ID))) {
				itemIdx = i
			}
		}
		if anchorIdx < 0 {
			if (intent.AnchorWindowID != 0 && it.WindowID == intent.AnchorWindowID) ||
				(intent.AnchorWindowID == 0 && intent.AnchorKey != "" && (it.IdentityKey == intent.AnchorKey || it.ID == intent.AnchorKey)) {
				anchorIdx = i
			}
		}
	}
	if itemIdx < 0 || anchorIdx < 0 {
		return false
	}
	if intent.InsertBefore {
		return itemIdx == anchorIdx-1
	}
	return itemIdx == anchorIdx+1
}

// DescribeSeparatorOffScreenReason returns an accurate description of why the separator is
// currently off-screen based on measured display and hardware notch coordinates (never
// blindly claiming "left of notch" when the separator is actually occluded inside the notch).
func DescribeSeparatorOffScreenReason(snap LiveSnapshot) string {
	if !snap.SeparatorFound {
		return "未定位到顶栏分隔符，请确认顶栏收纳已开启"
	}
	if snap.SeparatorOnScreen {
		return ""
	}
	sepW := snap.SeparatorWidth
	if sepW <= 0 {
		sepW = 1
	}
	sepRight := snap.SeparatorX + sepW
	if snap.NotchRightX > 0 {
		if snap.NotchLeftX > 0 && sepRight <= snap.NotchLeftX {
			return "分隔符当前位于刘海左侧"
		}
		if snap.NotchLeftX > 0 && snap.SeparatorX < snap.NotchRightX && sepRight > snap.NotchLeftX {
			return "分隔符当前被刘海遮挡"
		}
		if snap.SeparatorX < snap.ScreenOriginX {
			return "分隔符当前已被挤出屏幕左侧"
		}
		return "分隔符当前未在刘海右侧可视区显示"
	}
	if snap.SeparatorX < snap.ScreenOriginX {
		return "分隔符当前已被挤出屏幕左侧"
	}
	return "分隔符当前未在可视顶栏区域显示"
}

// DescribeEntryOffScreenHealth builds truthful health banner copy based on measured
// separator coordinates and tray visibility instead of assuming the separator sits left of the notch.
func DescribeEntryOffScreenHealth(snap LiveSnapshot, trayVisible bool) string {
	if snap.SeparatorFound && !snap.SeparatorOnScreen {
		reason := DescribeSeparatorOffScreenReason(snap)
		if snap.NotchRightX > 0 {
			return fmt.Sprintf("顶栏%s（刘海右侧图标较满），可直接将图标拖入隐藏区腾出空间", reason)
		}
		return fmt.Sprintf("顶栏%s，可直接将图标拖入隐藏区腾出空间", reason)
	}
	if !trayVisible {
		if snap.OwnTrayFound && snap.SeparatorFound && !IsOwnTrayOrderValid(snap) {
			return "Tuck 顶栏托盘当前位于分隔符左侧隐藏区，正在自动归位至分隔符右侧"
		}
		if snap.NotchRightX > 0 {
			return "Tuck 顶栏托盘当前被刘海遮挡，可关闭托盘文字或将图标拖入隐藏区腾出空间"
		}
		return "Tuck 顶栏托盘当前离屏（可能被过多图标挤出屏幕），可将图标拖入隐藏区腾出空间"
	}
	return "顶栏入口当前离屏"
}

// ComputeWindowMovePlan builds an Ice-aligned window-anchored move plan:
//   - Explicit neighbor anchor -> leftOfItem / rightOfItem that anchor window.
//   - Non-empty target section -> adjacent to the target section's boundary neighbor
//     (right of rightmost item for Hidden/Always-Hidden; left of leftmost item for Visible).
//   - Empty Hidden / Always-Hidden -> left of the real spacer window (if spacer exists with
//     zero width / missing WID, signals NeedsSpacerAnchor / NeedsAHSpacerAnchor so caller
//     temporarily materializes a narrow anchor; falls back to separator ONLY when no spacer exists).
//   - Empty Visible -> right of separator window.
func ComputeWindowMovePlan(item LiveMenuItem, intent MoveIntent, snap LiveSnapshot) (WindowMovePlan, error) {
	if !snap.SeparatorFound {
		return WindowMovePlan{}, fmt.Errorf("未定位到顶栏分隔符，请确认顶栏收纳已开启")
	}
	if item.WindowID == 0 {
		return WindowMovePlan{}, fmt.Errorf("目标图标缺少有效窗口标识，无法执行窗口锚定移动")
	}
	ownerPID := item.OwnerPID
	if ownerPID <= 0 {
		ownerPID = item.SourcePID
	}
	if ownerPID <= 0 {
		return WindowMovePlan{}, fmt.Errorf("目标图标缺少有效窗口属主进程标识，无法执行窗口锚定移动")
	}

	// 1. Explicit anchor item requested (e.g., drag-and-drop insertion before/after a neighbor).
	if intent.AnchorKey != "" || intent.AnchorWindowID != 0 {
		if anchor, ok, ambig := ResolveTargetIdentity(snap.Items, intent.AnchorKey, intent.AnchorWindowID, "", "", ""); ok && !ambig && anchor.WindowID != 0 && anchor.WindowID != item.WindowID {
			anchorZone := Section(ClassifyZone(anchor.X+anchor.Width/2, snap, anchor.OnScreen))
			if anchorZone == intent.TargetSection {
				placeLeft := intent.InsertBefore
				// macOS refuses dropping to the right of immovable system widgets (Clock/BentoBox/Siri).
				if !placeLeft && anchor.Immovable {
					placeLeft = true
				}
				return WindowMovePlan{
					SrcWindowID:    item.WindowID,
					OwnerPID:       ownerPID,
					TargetWindowID: anchor.WindowID,
					PlaceLeft:      placeLeft,
					TargetLabel:    anchor.Owner,
				}, nil
			}
		}
	}

	// Collect current items in the target section (excluding the moving item itself), sorted left-to-right.
	secItems := make([]LiveMenuItem, 0, len(snap.Items))
	for _, it := range snap.Items {
		if it.WindowID == item.WindowID || it.WindowID == 0 {
			continue
		}
		z := Section(ClassifyZone(it.X+it.Width/2, snap, it.OnScreen))
		if z == intent.TargetSection {
			secItems = append(secItems, it)
		}
	}
	slices.SortFunc(secItems, func(a, b LiveMenuItem) int {
		if c := cmp.Compare(a.X, b.X); c != 0 {
			return c
		}
		return cmp.Compare(a.WindowID, b.WindowID)
	})

	// 2. Non-empty target section: anchor relative to a real neighbor inside that section.
	if len(secItems) > 0 {
		switch intent.TargetSection {
		case SectionVisible:
			// Anchor left of the leftmost visible item sitting strictly right of the separator
			// (avoiding any stray item parked between spacer and separator, and staying safely
			// left of Clock/BentoBox/Siri).
			for _, anchor := range secItems {
				if anchor.X >= snap.SeparatorX+snap.SeparatorWidth-2 {
					return WindowMovePlan{
						SrcWindowID:    item.WindowID,
						OwnerPID:       ownerPID,
						TargetWindowID: anchor.WindowID,
						PlaceLeft:      true,
						TargetLabel:    anchor.Owner,
					}, nil
				}
			}
		default: // SectionHidden, SectionAlwaysHidden
			// Anchor right of the rightmost item in the hidden section (appends at section end, matching Ice).
			anchor := secItems[len(secItems)-1]
			return WindowMovePlan{
				SrcWindowID:    item.WindowID,
				OwnerPID:       ownerPID,
				TargetWindowID: anchor.WindowID,
				PlaceLeft:      false,
				TargetLabel:    anchor.Owner,
			}, nil
		}
	}

	// 3. Empty target section: anchor against the real control item boundary.
	switch intent.TargetSection {
	case SectionHidden:
		if snap.SpacerFound {
			if !IsSpacerOrderValid(snap) {
				return WindowMovePlan{}, fmt.Errorf("顶栏分隔符与撑开条顺序异常，请关闭后重新开启顶栏收纳")
			}
			if snap.SpacerWindowID != 0 && snap.SpacerWidth > 0 {
				return WindowMovePlan{
					SrcWindowID:    item.WindowID,
					OwnerPID:       ownerPID,
					TargetWindowID: snap.SpacerWindowID,
					PlaceLeft:      true,
					TargetLabel:    "spacer",
				}, nil
			}
			return WindowMovePlan{
				SrcWindowID:       item.WindowID,
				OwnerPID:          ownerPID,
				PlaceLeft:         true,
				TargetLabel:       "spacer",
				NeedsSpacerAnchor: true,
			}, nil
		}
		// Only when confirmed there is no spacer at all, fall back to separator.
		if snap.SeparatorWindowID != 0 {
			return WindowMovePlan{
				SrcWindowID:    item.WindowID,
				OwnerPID:       ownerPID,
				TargetWindowID: snap.SeparatorWindowID,
				PlaceLeft:      true,
				TargetLabel:    "separator",
			}, nil
		}
		return WindowMovePlan{}, fmt.Errorf("未找到隐藏区控制锚点窗口，无法执行跨区移动")

	case SectionAlwaysHidden:
		if !IsAlwaysHiddenOrderValid(snap) {
			return WindowMovePlan{}, fmt.Errorf("始终隐藏区控制锚点顺序异常")
		}
		if snap.AlwaysHiddenSpacerFound {
			if snap.AlwaysHiddenSpacerWindowID != 0 && snap.AlwaysHiddenSpacerWidth > 0 {
				return WindowMovePlan{
					SrcWindowID:    item.WindowID,
					OwnerPID:       ownerPID,
					TargetWindowID: snap.AlwaysHiddenSpacerWindowID,
					PlaceLeft:      true,
					TargetLabel:    "always_hidden_spacer",
				}, nil
			}
			return WindowMovePlan{
				SrcWindowID:         item.WindowID,
				OwnerPID:            ownerPID,
				PlaceLeft:           true,
				TargetLabel:         "always_hidden_spacer",
				NeedsAHSpacerAnchor: true,
			}, nil
		}
		if snap.AlwaysHiddenSepFound && snap.AlwaysHiddenSepWindowID != 0 {
			return WindowMovePlan{
				SrcWindowID:    item.WindowID,
				OwnerPID:       ownerPID,
				TargetWindowID: snap.AlwaysHiddenSepWindowID,
				PlaceLeft:      true,
				TargetLabel:    "always_hidden_sep",
			}, nil
		}
		return WindowMovePlan{}, fmt.Errorf("未找到始终隐藏区控制锚点窗口，无法执行跨区移动")

	default: // SectionVisible
		if snap.SeparatorWindowID != 0 {
			return WindowMovePlan{
				SrcWindowID:    item.WindowID,
				OwnerPID:       ownerPID,
				TargetWindowID: snap.SeparatorWindowID,
				PlaceLeft:      false,
				TargetLabel:    "separator",
			}, nil
		}
		return WindowMovePlan{}, fmt.Errorf("未找到顶栏分隔符窗口，无法移回常显区")
	}
}

// ComputeMoveIntentPlan computes exact physical Cmd+Drag coordinates for a unified MoveIntent:
// supports three-zone boundaries, intra-section reordering before/after an anchor item,
// empty-section control-item anchors, NotchLeftX..NotchRightX dead-zone avoidance, negative-origin
// monitors, and secondary unnotched display fallback.
func ComputeMoveIntentPlan(item LiveMenuItem, intent MoveIntent, snap LiveSnapshot, retry bool) (DragPlan, error) {
	if !snap.SeparatorFound {
		return DragPlan{}, fmt.Errorf("未定位到顶栏分隔符 ‹，请确认顶栏收纳已开启")
	}

	offset := 20
	steps := 8
	if retry {
		offset = 34
		steps = 12
	}

	minDispX := snap.ScreenOriginX
	primaryReachable := item.OnScreen && snap.SeparatorOnScreen && item.X >= minDispX && snap.SeparatorX >= minDispX

	if primaryReachable {
		fromX := item.X + item.Width/2
		h := item.Height
		if h <= 0 {
			h = 30
		}
		fromY := item.Y + h/2

		sepH := snap.SeparatorHeight
		if sepH <= 0 {
			sepH = h
		}
		toY := snap.SeparatorY + sepH/2

		sepW := snap.SeparatorWidth
		if sepW <= 0 {
			sepW = 26
		}

		var toX int
		hasAnchor := false
		if intent.AnchorKey != "" || intent.AnchorWindowID != 0 {
			if anchor, ok, ambig := ResolveTargetIdentity(snap.Items, intent.AnchorKey, intent.AnchorWindowID, "", "", ""); ok && !ambig && anchor.OnScreen {
				hasAnchor = true
				if intent.InsertBefore {
					toX = anchor.X - 6
				} else {
					toX = anchor.X + anchor.Width + 6
				}
				// Clamp anchored drop strictly inside the target section boundary so a neighbor
				// sitting flush against the spacer/separator never spills into the wrong zone.
				anchorCX := anchor.X + anchor.Width/2
				switch intent.TargetSection {
				case SectionHidden:
					barrierX := snap.SeparatorX
					if snap.SpacerFound && snap.SpacerOrderValid && snap.SpacerWidth <= 64 {
						barrierX = snap.SpacerX
					}
					if toX >= barrierX && anchorCX < barrierX-1 {
						toX = barrierX - 2
						if toX <= anchorCX {
							toX = anchorCX + 1
						}
					}
				case SectionAlwaysHidden:
					if snap.AlwaysHiddenSpacerFound && snap.AlwaysHiddenSpacerWidth <= 64 && toX >= snap.AlwaysHiddenSpacerX && anchorCX < snap.AlwaysHiddenSpacerX-1 {
						toX = snap.AlwaysHiddenSpacerX - 2
						if toX <= anchorCX {
							toX = anchorCX + 1
						}
					}
				case SectionVisible:
					minVisX := snap.SeparatorX + sepW + 2
					if toX < minVisX {
						toX = minVisX
					}
				}
			}
		}

		if !hasAnchor {
			switch intent.TargetSection {
			case SectionAlwaysHidden:
				barrierX := snap.SeparatorX - 48
				if snap.AlwaysHiddenSpacerFound && snap.AlwaysHiddenSpacerWidth <= 64 {
					barrierX = snap.AlwaysHiddenSpacerX
				} else if snap.AlwaysHiddenSepFound {
					barrierX = snap.AlwaysHiddenSepX - 16
				} else if snap.SpacerFound && snap.SpacerOrderValid && snap.SpacerWidth <= 64 {
					barrierX = snap.SpacerX - 28
				}
				toX = barrierX - offset
			case SectionHidden:
				barrierX := snap.SeparatorX - 16
				if snap.SpacerFound && snap.SpacerOrderValid && snap.SpacerWidth <= 64 {
					barrierX = snap.SpacerX
				}
				toX = barrierX - offset
				// Keep strictly to the right of Always-Hidden boundary when moving into Hidden zone.
				if snap.AlwaysHiddenSepFound && toX <= snap.AlwaysHiddenSepX+snap.AlwaysHiddenSepWidth+4 {
					mid := (snap.AlwaysHiddenSepX + snap.AlwaysHiddenSepWidth + barrierX) / 2
					if mid > snap.AlwaysHiddenSepX+snap.AlwaysHiddenSepWidth && mid < barrierX {
						toX = mid
					}
				}
			default: // SectionVisible
				toX = snap.SeparatorX + sepW + offset
				rightLimit := minDispX + snap.ScreenWidth - 180
				if snap.ScreenWidth > 300 && toX > rightLimit {
					toX = rightLimit
				}
				if toX <= snap.SeparatorX+sepW {
					toX = snap.SeparatorX + sepW + 6
				}
			}
		}

		// Strictly protect against dropping inside hardware notch [NotchLeftX, NotchRightX].
		if isInsideNotch(toX, snap) {
			if snap.AltDragAvailable && item.AltOnScreen {
				primaryReachable = false
			} else if intent.TargetSection == SectionVisible {
				toX = snap.NotchRightX + 8
			} else {
				// For Hidden / Always-Hidden: try right of notch if still strictly left of barrier,
				// else try left of NotchLeftX if on screen, otherwise fail closed!
				barrierX := snap.SeparatorX - 16
				if snap.SpacerFound && snap.SpacerOrderValid && snap.SpacerWidth <= 64 {
					barrierX = snap.SpacerX
				}
				if snap.NotchRightX+6 < barrierX {
					toX = snap.NotchRightX + 6
				} else if snap.NotchLeftX > minDispX+24 {
					toX = snap.NotchLeftX - 18
				} else {
					return DragPlan{}, fmt.Errorf("目标落点位于刘海遮挡区间 [%d..%d]，已取消本次拖拽以避免误落", snap.NotchLeftX, snap.NotchRightX)
				}
			}
		}

		if primaryReachable {
			if toX < minDispX+8 {
				toX = minDispX + 8
			}
			// Guard against zero-distance no-op drag when reordering adjacent items.
			if absInt(toX-fromX) < 6 {
				if intent.InsertBefore {
					toX = fromX - 12
				} else {
					toX = fromX + 12
				}
			}
			return DragPlan{
				FromX: fromX,
				FromY: fromY,
				ToX:   toX,
				ToY:   toY,
				Steps: steps,
			}, nil
		}
	}

	// Secondary display fallback: unnotched external display mirror.
	if snap.AltDragAvailable && item.AltOnScreen {
		altSepW := snap.AltSepWidth
		if altSepW <= 0 {
			altSepW = 26
		}
		altSepH := snap.AltSepHeight
		if altSepH <= 0 {
			altSepH = 30
		}
		toY := snap.AltSepY + altSepH/2
		var toX int
		switch intent.TargetSection {
		case SectionAlwaysHidden, SectionHidden:
			altBarrierX := snap.AltSepX - 16
			if snap.AltSpacerFound && snap.AltSpacerWidth <= 64 {
				altBarrierX = snap.AltSpacerX
			}
			if intent.TargetSection == SectionAlwaysHidden {
				altBarrierX -= 32
			}
			toX = altBarrierX - offset
			if snap.AltScreenWidth > 0 && toX < snap.AltScreenOriginX+8 {
				toX = snap.AltScreenOriginX + 8
			}
		default:
			toX = snap.AltSepX + altSepW + offset
			if snap.AltScreenWidth > 300 {
				altRightLimit := snap.AltScreenOriginX + snap.AltScreenWidth - 180
				if toX > altRightLimit {
					toX = altRightLimit
				}
			}
		}
		return DragPlan{
			FromX:    item.AltX,
			FromY:    item.AltY,
			ToX:      toX,
			ToY:      toY,
			Steps:    steps,
			UsingAlt: true,
		}, nil
	}

	if !snap.SeparatorOnScreen {
		return DragPlan{}, fmt.Errorf("%s，当前无法执行在屏坐标拖拽", DescribeSeparatorOffScreenReason(snap))
	}
	return DragPlan{}, fmt.Errorf("图标「%s」当前未在可点击的顶栏区域显示，无法执行物理拖拽", item.Owner)
}

// VerifyMoveResult strictly validates post-drag ground truth:
// 1. Separator must be present (never trusts onScreen fallback).
// 2. Display ID must match.
// 3. Item identity must be resolved unambiguously (same WindowID or BundleID+Disambiguator).
// 4. Target section must match real boundary classification.
// 5. If an anchor neighbor was specified, relative left/right order must match.
func VerifyMoveResult(orig LiveMenuItem, intent MoveIntent, beforeSnap, afterSnap LiveSnapshot) (LiveMenuItem, bool, string) {
	if !afterSnap.SeparatorFound {
		return LiveMenuItem{}, false, "回读快照缺失分隔符边界，拒绝按在屏状态猜测结果"
	}
	if ok, reason := ValidateDividerGeometry(afterSnap); !ok {
		return LiveMenuItem{}, false, "回读快照检测到边界异常：" + reason
	}
	if intent.TargetSection == SectionAlwaysHidden && !IsAlwaysHiddenOrderValid(afterSnap) {
		return LiveMenuItem{}, false, "回读快照检测到始终隐藏区控制锚点顺序异常"
	}
	if beforeSnap.DisplayID != 0 && afterSnap.DisplayID != 0 && beforeSnap.DisplayID != afterSnap.DisplayID {
		return LiveMenuItem{}, false, "拖拽期间活跃显示器发生变化，已中止校验"
	}
	afterItem, found, ambig := ResolveTargetIdentity(
		afterSnap.Items,
		orig.StableKey(),
		orig.WindowID,
		orig.BundleID,
		orig.Title,
		orig.Disambiguator,
	)
	if ambig {
		return LiveMenuItem{}, false, "存在重名顶栏项，身份消歧不足，拒绝猜测结果"
	}
	if !found {
		return LiveMenuItem{}, false, "拖拽后未在当前显示器回读到目标图标"
	}

	actualZone := Section(ClassifyZone(afterItem.X+afterItem.Width/2, afterSnap, afterItem.OnScreen))
	if actualZone != intent.TargetSection {
		return afterItem, false, fmt.Sprintf("目标仍在%s，未进入%s", SectionLabel(actualZone), SectionLabel(intent.TargetSection))
	}

	// Verify neighbor adjacency when a specific anchor was requested.
	// Resolve anchor's stable WindowID from beforeSnap when not explicitly provided so
	// macOS 26 Control Center positional #N renumbering never causes false verification failures.
	if intent.AnchorKey != "" || intent.AnchorWindowID != 0 {
		anchorWID := intent.AnchorWindowID
		if anchorWID == 0 && intent.AnchorKey != "" {
			if prevAnchor, prevOK, prevAmbig := ResolveTargetIdentity(beforeSnap.Items, intent.AnchorKey, 0, "", "", ""); prevOK && !prevAmbig {
				anchorWID = prevAnchor.WindowID
			}
		}
		anchor, ok, anchorAmbig := ResolveTargetIdentity(afterSnap.Items, intent.AnchorKey, anchorWID, "", "", "")
		if !ok || anchorAmbig {
			return afterItem, false, "未能回读参考邻项位置以确认次序"
		}
		movedCX := afterItem.X + afterItem.Width/2
		anchorCX := anchor.X + anchor.Width/2
		if intent.InsertBefore && !(movedCX < anchorCX) {
			return afterItem, false, "未能落到目标邻项左侧"
		}
		if !intent.InsertBefore && !(movedCX > anchorCX) {
			return afterItem, false, "未能落到目标邻项右侧"
		}
	}

	afterItem.Zone = string(actualZone)
	return afterItem, true, ""
}

// MoveItemBetweenZones moves a chip name between AlwaysVisible and HiddenItems in cfg.
func MoveItemBetweenZones(cfg config.MenuBarConfig, name string, toHidden bool) config.MenuBarConfig {
	sec := SectionVisible
	if toHidden {
		sec = SectionHidden
	}
	return MoveItemToSection(cfg, name, sec, "", false)
}

// MoveItemToSection updates the 3-zone preference lists in cfg, honoring optional anchor placement.
func MoveItemToSection(cfg config.MenuBarConfig, name string, section Section, anchor string, insertBefore bool) config.MenuBarConfig {
	name = strings.TrimSpace(name)
	if name == "" {
		return cfg
	}
	remove := func(list []string, target string) []string {
		out := make([]string, 0, len(list))
		for _, item := range list {
			if item != target {
				out = append(out, item)
			}
		}
		return out
	}
	insert := func(list []string, item, anc string, before bool) []string {
		if anc != "" {
			for i, cur := range list {
				if cur == anc {
					pos := i
					if !before {
						pos = i + 1
					}
					out := make([]string, 0, len(list)+1)
					out = append(out, list[:pos]...)
					out = append(out, item)
					out = append(out, list[pos:]...)
					return out
				}
			}
		}
		return append(list, item)
	}

	cfg.AlwaysVisible = remove(cfg.AlwaysVisible, name)
	cfg.HiddenItems = remove(cfg.HiddenItems, name)
	cfg.AlwaysHiddenItems = remove(cfg.AlwaysHiddenItems, name)

	switch section {
	case SectionHidden:
		cfg.HiddenItems = insert(cfg.HiddenItems, name, anchor, insertBefore)
	case SectionAlwaysHidden:
		cfg.AlwaysHiddenItems = insert(cfg.AlwaysHiddenItems, name, anchor, insertBefore)
	default:
		cfg.AlwaysVisible = insert(cfg.AlwaysVisible, name, anchor, insertBefore)
	}
	return cfg
}

// MoveLiveItemInConfig updates 3-zone preferences for a real verified LiveMenuItem:
// it removes ALL stale alias/key entries matching that live item across all sections
// (so e.g. dragging Docker out of Hidden removes legacy "Docker" too, preventing reconcile
// from yanking it back), and only persists a stable canonical key (never volatile macOS 26
// "Control Center::Item-0::#N" positional keys).
func MoveLiveItemInConfig(cfg config.MenuBarConfig, it LiveMenuItem, canonicalKey string, section Section, anchor string, insertBefore bool) config.MenuBarConfig {
	canonicalKey = strings.TrimSpace(canonicalKey)
	removeMatching := func(list []string) []string {
		out := make([]string, 0, len(list))
		for _, entry := range list {
			if canonicalKey != "" && entry == canonicalKey {
				continue
			}
			if HasStableConfigIdentity(it) && MatchConfiguredItem(entry, it) {
				continue
			}
			out = append(out, entry)
		}
		return out
	}
	cfg.AlwaysVisible = removeMatching(cfg.AlwaysVisible)
	cfg.HiddenItems = removeMatching(cfg.HiddenItems)
	cfg.AlwaysHiddenItems = removeMatching(cfg.AlwaysHiddenItems)

	if canonicalKey == "" || IsUnstablePositionalKey(canonicalKey) {
		return cfg
	}
	if IsUnstablePositionalKey(anchor) {
		anchor = ""
	}
	return MoveItemToSection(cfg, canonicalKey, section, anchor, insertBefore)
}

var configuredAppAliases = map[string][]string{
	"飞书":        {"feishu", "lark", "com.electron.lark", "com.bytedance.feishu"},
	"feishu":    {"飞书", "lark", "com.electron.lark", "com.bytedance.feishu"},
	"lark":      {"飞书", "feishu", "com.electron.lark", "com.bytedance.feishu"},
	"微信":        {"wechat", "com.tencent.xinwechat"},
	"wechat":    {"微信", "com.tencent.xinwechat"},
	"docker":    {"docker desktop", "com.docker.docker"},
	"clash":     {"clashx", "clashx pro", "clash verge", "clash verge rev", "clash nyx", "mihomo"},
	"onedrive":  {"microsoft onedrive", "com.microsoft.onedrive"},
	"dropbox":   {"dropbox", "com.getdropbox.dropbox"},
	"raycast":   {"raycast", "com.raycast.macos"},
	"输入法":      {"textinputmenuagent", "input menu"},
	"控制中心":    {"control center"},
	"电池":       {"battery"},
}

type normalizedPref struct {
	want    string
	aliases []string
}

func asciiLowerByte(b byte) byte {
	if b >= 'A' && b <= 'Z' {
		return b + ('a' - 'A')
	}
	return b
}

// matchCandFoldLower matches a raw trimmed candidate string against an already-lowercased token
// (exact match or word-boundary prefix " " / "." / "-") with ZERO heap allocations for ASCII strings.
func matchCandFoldLower(rawCand, lowerTok string) bool {
	cand := strings.TrimSpace(rawCand)
	n := len(lowerTok)
	if len(cand) < n || n == 0 {
		return false
	}
	if len(cand) == n {
		for i := 0; i < n; i++ {
			cb := cand[i]
			tb := lowerTok[i]
			if cb >= 0x80 || tb >= 0x80 {
				return strings.ToLower(cand) == lowerTok
			}
			if asciiLowerByte(cb) != tb {
				return false
			}
		}
		return true
	}
	if n < 3 {
		return false
	}
	sep := cand[n]
	if sep != ' ' && sep != '.' && sep != '-' {
		return false
	}
	for i := 0; i < n; i++ {
		cb := cand[i]
		tb := lowerTok[i]
		if cb >= 0x80 || tb >= 0x80 {
			lc := strings.ToLower(cand)
			return len(lc) > n && strings.HasPrefix(lc, lowerTok) && (lc[n] == ' ' || lc[n] == '.' || lc[n] == '-')
		}
		if asciiLowerByte(cb) != tb {
			return false
		}
	}
	return true
}

func extractItemCandidates(it LiveMenuItem) [6]string {
	return [6]string{it.IdentityKey, it.ID, it.Owner, it.AppName, it.BundleID, it.Title}
}

func matchTokenAgainstCandidates(tok string, cands *[6]string) bool {
	for i := range cands {
		cand := cands[i]
		if cand == "" {
			continue
		}
		if matchCandFoldLower(cand, tok) {
			return true
		}
	}
	return false
}

func matchNormalizedPref(np normalizedPref, cands *[6]string) bool {
	if matchTokenAgainstCandidates(np.want, cands) {
		return true
	}
	for _, alias := range np.aliases {
		if matchTokenAgainstCandidates(alias, cands) {
			return true
		}
	}
	return false
}

// MatchConfiguredItem reports whether a saved preference entry (owner name, localized name,
// bundle ID, or stable identity key) refers to a discovered LiveMenuItem.
func MatchConfiguredItem(pref string, it LiveMenuItem) bool {
	if it.Immovable {
		return false
	}
	if IsUnstablePositionalKey(pref) || !HasStableConfigIdentity(it) {
		return false
	}
	want := strings.ToLower(strings.TrimSpace(pref))
	if want == "" {
		return false
	}
	cands := extractItemCandidates(it)
	return matchNormalizedPref(normalizedPref{want: want, aliases: configuredAppAliases[want]}, &cands)
}

// PlanConfigReconciliation computes ordered MoveIntents for live icons whose saved
// config.MenuBarConfig preferences place them in Always-Hidden, Hidden, or Always-Visible
// (honoring both section membership and saved left-to-right target order).
func PlanConfigReconciliation(cfg config.MenuBarConfig, snap LiveSnapshot) []MoveIntent {
	return AnalyzeConfigReconciliation(cfg, snap).Intents
}

// AnalyzeConfigReconciliation matches all saved 3-zone preferences against snap.Items in saved
// target order, producing ordered MoveIntents (with neighbor anchors when order differs) and
// explicit UnmatchedConfigItems diagnostics without guessing or mutating cfg.
func AnalyzeConfigReconciliation(cfg config.MenuBarConfig, snap LiveSnapshot) ReconcilePlan {
	var plan ReconcilePlan
	if len(cfg.AlwaysVisible) == 0 && len(cfg.HiddenItems) == 0 && (!cfg.AlwaysHiddenEnabled || len(cfg.AlwaysHiddenItems) == 0) {
		return plan
	}

	type sectionSpec struct {
		section Section
		prefs   []string
	}
	specs := make([]sectionSpec, 0, 3)
	if cfg.AlwaysHiddenEnabled && len(cfg.AlwaysHiddenItems) > 0 {
		specs = append(specs, sectionSpec{section: SectionAlwaysHidden, prefs: cfg.AlwaysHiddenItems})
	}
	if len(cfg.HiddenItems) > 0 {
		specs = append(specs, sectionSpec{section: SectionHidden, prefs: cfg.HiddenItems})
	}
	if len(cfg.AlwaysVisible) > 0 {
		specs = append(specs, sectionSpec{section: SectionVisible, prefs: cfg.AlwaysVisible})
	}

	// Pre-extract candidates once in deterministic left-to-right physical order.
	sortedItems := cloneLiveItems(snap.Items)
	slices.SortFunc(sortedItems, func(a, b LiveMenuItem) int {
		if c := cmp.Compare(a.X, b.X); c != 0 {
			return c
		}
		return cmp.Compare(a.WindowID, b.WindowID)
	})
	candsList := make([][6]string, len(sortedItems))
	actualZones := make([]Section, len(sortedItems))
	for i, it := range sortedItems {
		candsList[i] = extractItemCandidates(it)
		z := Section(it.Zone)
		if z == "" {
			z = Section(ClassifyZone(it.X+it.Width/2, snap, it.OnScreen))
		}
		actualZones[i] = z
	}

	claimedIdx := make([]bool, len(sortedItems))
	claimedKeys := make(map[string]bool, len(sortedItems))

	for _, sp := range specs {
		desired := make([]LiveMenuItem, 0, len(sp.prefs))
		desiredZones := make([]Section, 0, len(sp.prefs))
		for _, rawPref := range sp.prefs {
			trimmed := strings.TrimSpace(rawPref)
			if trimmed == "" {
				continue
			}
			if IsUnstablePositionalKey(trimmed) {
				plan.Unmatched = append(plan.Unmatched, UnmatchedConfigItem{
					Key:     trimmed,
					Section: sp.section,
					Reason:  "unstable_positional_key",
				})
				continue
			}
			want := strings.ToLower(trimmed)
			np := normalizedPref{want: want, aliases: configuredAppAliases[want]}

			matchIdx := -1
			for i, it := range sortedItems {
				if claimedIdx[i] || it.Immovable || !HasStableConfigIdentity(it) {
					continue
				}
				sk := it.StableKey()
				if sk == "" || claimedKeys[sk] {
					continue
				}
				if matchNormalizedPref(np, &candsList[i]) {
					matchIdx = i
					break
				}
			}
			if matchIdx < 0 {
				plan.Unmatched = append(plan.Unmatched, UnmatchedConfigItem{
					Key:     trimmed,
					Section: sp.section,
					Reason:  "not_running_or_not_found",
				})
				continue
			}
			claimedIdx[matchIdx] = true
			claimedKeys[sortedItems[matchIdx].StableKey()] = true
			desired = append(desired, sortedItems[matchIdx])
			desiredZones = append(desiredZones, actualZones[matchIdx])
		}

		if len(desired) == 0 {
			continue
		}

		// Plan right-to-left (i = n-1 down to 0) so Hidden/Always-Hidden insertions grow cleanly
		// leftward away from the spacer barrier and Visible insertions place left of their right neighbor.
		for i := len(desired) - 1; i >= 0; i-- {
			cur := desired[i]
			curZone := desiredZones[i]

			if i == len(desired)-1 {
				if curZone != sp.section {
					plan.Intents = append(plan.Intents, MoveIntent{
						ItemKey:       cur.StableKey(),
						WindowID:      cur.WindowID,
						TargetSection: sp.section,
						Source:        "reconcile",
					})
				}
				continue
			}

			right := desired[i+1]
			if curZone == sp.section {
				// Already in target section: check whether cur sits strictly left of every
				// higher-index desired item that is already in target section.
				outOfOrder := false
				anchor := right
				for j := i + 1; j < len(desired); j++ {
					if desiredZones[j] == sp.section {
						if desiredZones[i+1] != sp.section {
							anchor = desired[j]
						}
						if cur.X >= desired[j].X {
							outOfOrder = true
							break
						}
					}
				}
				if !outOfOrder {
					continue
				}
				plan.Intents = append(plan.Intents, MoveIntent{
					ItemKey:        cur.StableKey(),
					WindowID:       cur.WindowID,
					TargetSection:  sp.section,
					AnchorKey:      anchor.StableKey(),
					AnchorWindowID: anchor.WindowID,
					InsertBefore:   true,
					Source:         "reconcile",
				})
				continue
			}

			// cur needs to move into sp.section and sit to the left of right (which is planned first).
			plan.Intents = append(plan.Intents, MoveIntent{
				ItemKey:        cur.StableKey(),
				WindowID:       cur.WindowID,
				TargetSection:  sp.section,
				AnchorKey:      right.StableKey(),
				AnchorWindowID: right.WindowID,
				InsertBefore:   true,
				Source:         "reconcile",
			})
		}
	}
	return plan
}

// FindConfigAnchorForItem finds the closest already-configured neighbor of item inside section
// in snap so persisting a verified move preserves the exact physical left-to-right order in cfg.
func FindConfigAnchorForItem(cfg config.MenuBarConfig, snap LiveSnapshot, item LiveMenuItem, sec Section) (string, bool) {
	var list []string
	switch sec {
	case SectionAlwaysHidden:
		list = cfg.AlwaysHiddenItems
	case SectionHidden:
		list = cfg.HiddenItems
	default:
		list = cfg.AlwaysVisible
	}
	if len(list) == 0 {
		return "", false
	}

	sorted := cloneLiveItems(snap.Items)
	slices.SortFunc(sorted, func(a, b LiveMenuItem) int {
		if c := cmp.Compare(a.X, b.X); c != 0 {
			return c
		}
		return cmp.Compare(a.WindowID, b.WindowID)
	})

	itemCX := item.X + item.Width/2
	matchEntryInList := func(cand LiveMenuItem) string {
		if (item.WindowID != 0 && cand.WindowID == item.WindowID) ||
			(item.StableKey() != "" && cand.StableKey() == item.StableKey()) {
			return ""
		}
		if !HasStableConfigIdentity(cand) {
			return ""
		}
		for _, entry := range list {
			if !IsUnstablePositionalKey(entry) && MatchConfiguredItem(entry, cand) {
				return entry
			}
		}
		return ""
	}

	// Prefer closest configured neighbor strictly to the right (insertBefore=true).
	for _, cand := range sorted {
		if Section(ClassifyZone(cand.X+cand.Width/2, snap, cand.OnScreen)) != sec {
			continue
		}
		if cand.X+cand.Width/2 < itemCX {
			continue
		}
		if entry := matchEntryInList(cand); entry != "" {
			return entry, true
		}
	}
	// Otherwise closest configured neighbor strictly to the left (insertBefore=false).
	for i := len(sorted) - 1; i >= 0; i-- {
		cand := sorted[i]
		if Section(ClassifyZone(cand.X+cand.Width/2, snap, cand.OnScreen)) != sec {
			continue
		}
		if cand.X+cand.Width/2 > itemCX {
			continue
		}
		if entry := matchEntryInList(cand); entry != "" {
			return entry, false
		}
	}
	return "", false
}

// ValidateSystemDragBoundaryContinuity ensures beforeSnap and afterSnap share valid,
// unbroken divider boundaries on the same display and did not suffer an anchor rebuild or
// multi-item bulk boundary shift (which must NEVER be misinterpreted as user drags).
func ValidateSystemDragBoundaryContinuity(beforeSnap, afterSnap LiveSnapshot, targetWID uint32) (bool, string) {
	if ok, reason := ValidateDividerGeometry(beforeSnap); !ok {
		return false, "拖动前分界几何异常（" + reason + "），已跳过配置写回"
	}
	if ok, reason := ValidateDividerGeometry(afterSnap); !ok {
		return false, "拖动后分界几何异常（" + reason + "），已跳过配置写回"
	}
	if beforeSnap.DisplayID != 0 && afterSnap.DisplayID != 0 && beforeSnap.DisplayID != afterSnap.DisplayID {
		return false, "系统拖动期间活跃显示器变化，已跳过配置写回"
	}
	if beforeSnap.SeparatorWindowID != 0 && afterSnap.SeparatorWindowID != 0 && beforeSnap.SeparatorWindowID != afterSnap.SeparatorWindowID {
		return false, "系统拖动期间分隔符已重建，已跳过配置写回"
	}
	if beforeSnap.SpacerWindowID != 0 && afterSnap.SpacerWindowID != 0 && beforeSnap.SpacerWindowID != afterSnap.SpacerWindowID {
		return false, "系统拖动期间撑开条已重建，已跳过配置写回"
	}
	if beforeSnap.AlwaysHiddenSepWindowID != 0 && afterSnap.AlwaysHiddenSepWindowID != 0 && beforeSnap.AlwaysHiddenSepWindowID != afterSnap.AlwaysHiddenSepWindowID {
		return false, "系统拖动期间始终隐藏分隔符已重建，已跳过配置写回"
	}
	if beforeSnap.AlwaysHiddenSpacerWindowID != 0 && afterSnap.AlwaysHiddenSpacerWindowID != 0 && beforeSnap.AlwaysHiddenSpacerWindowID != afterSnap.AlwaysHiddenSpacerWindowID {
		return false, "系统拖动期间始终隐藏撑开条已重建，已跳过配置写回"
	}

	// Guard against silent divider shift/rebuild (even when window IDs are omitted or reused):
	// a single-icon user Cmd+Drag must NEVER cause >= 2 unrelated items to jump sections.
	unrelatedCross := 0
	for _, afterIt := range afterSnap.Items {
		if afterIt.WindowID == 0 || afterIt.WindowID == targetWID || afterIt.Immovable {
			continue
		}
		beforeIt, found, ambig := ResolveTargetIdentity(beforeSnap.Items, "", afterIt.WindowID, "", "", "")
		if !found || ambig {
			continue
		}
		bz := Section(ClassifyZone(beforeIt.X+beforeIt.Width/2, beforeSnap, beforeIt.OnScreen))
		az := Section(ClassifyZone(afterIt.X+afterIt.Width/2, afterSnap, afterIt.OnScreen))
		if bz != az {
			unrelatedCross++
			if unrelatedCross >= 2 {
				return false, "检测到多个非目标图标同时跨区（疑似分界偏移或重建），已拒绝写回配置"
			}
		}
	}
	return true, ""
}

func configuredItemsInSectionOrder(cfg config.MenuBarConfig, snap LiveSnapshot, sec Section) []uint32 {
	var list []string
	switch sec {
	case SectionAlwaysHidden:
		list = cfg.AlwaysHiddenItems
	case SectionHidden:
		list = cfg.HiddenItems
	default:
		list = cfg.AlwaysVisible
	}
	if len(list) == 0 {
		return nil
	}
	sorted := cloneLiveItems(snap.Items)
	slices.SortFunc(sorted, func(a, b LiveMenuItem) int {
		if c := cmp.Compare(a.X, b.X); c != 0 {
			return c
		}
		return cmp.Compare(a.WindowID, b.WindowID)
	})
	out := make([]uint32, 0, len(sorted))
	for _, it := range sorted {
		if it.WindowID == 0 || !HasStableConfigIdentity(it) {
			continue
		}
		if Section(ClassifyZone(it.X+it.Width/2, snap, it.OnScreen)) != sec {
			continue
		}
		for _, entry := range list {
			if !IsUnstablePositionalKey(entry) && MatchConfiguredItem(entry, it) {
				out = append(out, it.WindowID)
				break
			}
		}
	}
	return out
}

// SyncSystemDragTargetToConfig persists ONLY the single verified target window (targetWID)
// moved by a real macOS top-bar Cmd+Drag into config.MenuBarConfig, supporting both cross-zone
// moves and intra-section reordering while rejecting boundary rebuilds, bulk shifts, volatile
// Control Center placeholders, and indistinguishable duplicate items.
func SyncSystemDragTargetToConfig(cfg config.MenuBarConfig, beforeSnap, afterSnap LiveSnapshot, targetWID uint32) (config.MenuBarConfig, []SystemDragChange, []string) {
	if targetWID == 0 {
		return cfg, nil, []string{"系统拖动未命中有效图标窗口，已跳过配置写回"}
	}
	if ok, reason := ValidateSystemDragBoundaryContinuity(beforeSnap, afterSnap, targetWID); !ok {
		return cfg, nil, []string{reason}
	}

	beforeIt, foundBefore, ambigBefore := ResolveTargetIdentity(beforeSnap.Items, "", targetWID, "", "", "")
	afterIt, foundAfter, ambigAfter := ResolveTargetIdentity(afterSnap.Items, "", targetWID, "", "", "")
	if !foundBefore || ambigBefore || !foundAfter || ambigAfter {
		return cfg, nil, []string{"系统拖动目标窗口在前后快照中无法唯一匹配，已跳过配置写回"}
	}
	if afterIt.Immovable {
		return cfg, nil, nil
	}

	key := itemConfigKey(afterIt)
	if !HasStableConfigIdentity(afterIt) || !HasStableConfigIdentity(beforeIt) || key == "" || IsUnstablePositionalKey(key) {
		return cfg, nil, []string{fmt.Sprintf("系统拖动跳过不稳定占位项（%s），未覆盖配置", afterIt.StableKey())}
	}
	if HasIndistinguishableDuplicate(afterSnap.Items, afterIt) {
		return cfg, nil, []string{fmt.Sprintf("系统拖动跳过不可辨别同名重复项（%s），未覆盖配置", afterIt.StableKey())}
	}

	beforeZone := Section(ClassifyZone(beforeIt.X+beforeIt.Width/2, beforeSnap, beforeIt.OnScreen))
	afterZone := Section(ClassifyZone(afterIt.X+afterIt.Width/2, afterSnap, afterIt.OnScreen))
	owner := strings.TrimSpace(afterIt.Owner)
	if owner == "" {
		owner = key
	}

	next := cfg.Clone()
	if beforeZone != afterZone {
		anchor, insertBefore := FindConfigAnchorForItem(next, afterSnap, afterIt, afterZone)
		next = MoveLiveItemInConfig(next, afterIt, key, afterZone, anchor, insertBefore)
		return next, []SystemDragChange{{
			ItemKey:     key,
			Owner:       owner,
			FromSection: beforeZone,
			ToSection:   afterZone,
		}}, nil
	}

	// Same-section Cmd+Drag reorder (P2-1): persist only if this target item's relative order
	// among configured stable items in the same section actually changed.
	beforeOrder := configuredItemsInSectionOrder(next, beforeSnap, afterZone)
	afterOrder := configuredItemsInSectionOrder(next, afterSnap, afterZone)
	if slices.Contains(beforeOrder, targetWID) && slices.Contains(afterOrder, targetWID) && !slices.Equal(beforeOrder, afterOrder) {
		anchor, insertBefore := FindConfigAnchorForItem(next, afterSnap, afterIt, afterZone)
		if anchor != "" {
			next = MoveLiveItemInConfig(next, afterIt, key, afterZone, anchor, insertBefore)
			return next, []SystemDragChange{{
				ItemKey:     key,
				Owner:       owner,
				FromSection: beforeZone,
				ToSection:   afterZone,
			}}, nil
		}
	}
	return cfg, nil, nil
}

// SyncSystemDragChangesToConfig preserves legacy compatibility by refusing un-targeted bulk writes.
func SyncSystemDragChangesToConfig(cfg config.MenuBarConfig, beforeSnap, afterSnap LiveSnapshot) (config.MenuBarConfig, []SystemDragChange, []string) {
	return SyncSystemDragTargetToConfig(cfg, beforeSnap, afterSnap, 0)
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}
