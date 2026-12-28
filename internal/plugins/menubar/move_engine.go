package menubar

import (
	"fmt"
	"strings"

	"github.com/pocketlake/tuck/internal/config"
)

// ClassifyZone determines the true zone ("always_hidden", "hidden", or "visible") of an item
// from its real horizontal center relative to Tuck's spacers/separators.
// When strict verification is required, callers must also confirm snap.SeparatorFound is true
// (never trusting an onScreen fallback to declare a move successful).
func ClassifyZone(itemCenterX int, snap LiveSnapshot, onScreen bool) string {
	if snap.AlwaysHiddenSpacerFound && itemCenterX < snap.AlwaysHiddenSpacerX {
		return string(SectionAlwaysHidden)
	}
	if snap.AlwaysHiddenSepFound && !snap.AlwaysHiddenSpacerFound && itemCenterX < snap.AlwaysHiddenSepX {
		return string(SectionAlwaysHidden)
	}
	if snap.SpacerFound && snap.SpacerOrderValid {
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

// ComputeMoveIntentPlan computes exact physical Cmd+Drag coordinates for a unified MoveIntent:
// supports three-zone boundaries, intra-section reordering before/after an anchor item,
// empty-section control-item anchors, NotchLeftX..NotchRightX dead-zone avoidance, negative-origin
// monitors, and secondary unnotched display fallback.
func ComputeMoveIntentPlan(item LiveMenuItem, intent MoveIntent, snap LiveSnapshot, retry bool) (DragPlan, error) {
	if !snap.SeparatorFound {
		return DragPlan{}, fmt.Errorf("未定位到顶栏分隔符 ‹，请确认顶栏收纳已开启")
	}

	offset := 20
	steps := 10
	if retry {
		offset = 34
		steps = 14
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
		if intent.AnchorKey != "" {
			if anchor, ok, ambig := ResolveTargetIdentity(snap.Items, intent.AnchorKey, 0, "", "", ""); ok && !ambig && anchor.OnScreen {
				hasAnchor = true
				if intent.InsertBefore {
					toX = anchor.X - 6
				} else {
					toX = anchor.X + anchor.Width + 6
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

	if !snap.SeparatorOnScreen && snap.NotchRightX > 0 {
		return DragPlan{}, fmt.Errorf("分隔符 ‹ 当前位于刘海区域左侧，无法自动跨区；请先按住 ⌘ 将 ‹ 拖到刘海右侧，或收窄右侧图标后再试")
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
	if intent.AnchorKey != "" {
		anchor, ok, anchorAmbig := ResolveTargetIdentity(afterSnap.Items, intent.AnchorKey, 0, "", "", "")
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

// MatchConfiguredItem reports whether a saved preference entry (owner name, localized name,
// bundle ID, or stable identity key) refers to a discovered LiveMenuItem.
func MatchConfiguredItem(pref string, it LiveMenuItem) bool {
	if it.Immovable {
		return false
	}
	want := strings.ToLower(strings.TrimSpace(pref))
	if want == "" {
		return false
	}
	candidates := []string{
		strings.ToLower(strings.TrimSpace(it.IdentityKey)),
		strings.ToLower(strings.TrimSpace(it.ID)),
		strings.ToLower(strings.TrimSpace(it.Owner)),
		strings.ToLower(strings.TrimSpace(it.AppName)),
		strings.ToLower(strings.TrimSpace(it.BundleID)),
		strings.ToLower(strings.TrimSpace(it.Title)),
	}
	matchToken := func(tok string) bool {
		for _, cand := range candidates {
			if cand == "" {
				continue
			}
			if cand == tok {
				return true
			}
			// Allow clean word-boundary prefix matches such as "docker" -> "docker desktop"
			// or "clash" -> "clash verge", avoiding short ambiguous substring matches.
			if len(tok) >= 3 && (strings.HasPrefix(cand, tok+" ") || strings.HasPrefix(cand, tok+".") || strings.HasPrefix(cand, tok+"-")) {
				return true
			}
		}
		return false
	}
	if matchToken(want) {
		return true
	}
	if aliases, ok := configuredAppAliases[want]; ok {
		for _, alias := range aliases {
			if matchToken(alias) {
				return true
			}
		}
	}
	return false
}

// PlanConfigReconciliation computes ordered MoveIntents for live icons whose saved
// config.MenuBarConfig preference places them in Hidden or Always-Hidden while their
// physical position on the macOS menu bar is still in a different section.
func PlanConfigReconciliation(cfg config.MenuBarConfig, snap LiveSnapshot) []MoveIntent {
	if len(snap.Items) == 0 || (len(cfg.HiddenItems) == 0 && (!cfg.AlwaysHiddenEnabled || len(cfg.AlwaysHiddenItems) == 0)) {
		return nil
	}
	intents := make([]MoveIntent, 0)
	seen := make(map[string]struct{})
	for _, it := range snap.Items {
		if it.Immovable {
			continue
		}
		key := it.StableKey()
		if key == "" {
			continue
		}
		if _, dup := seen[key]; dup {
			continue
		}
		actual := Section(it.Zone)
		if actual == "" {
			actual = Section(ClassifyZone(it.X+it.Width/2, snap, it.OnScreen))
		}

		var target Section
		if cfg.AlwaysHiddenEnabled {
			for _, pref := range cfg.AlwaysHiddenItems {
				if MatchConfiguredItem(pref, it) {
					target = SectionAlwaysHidden
					break
				}
			}
		}
		if target == "" {
			for _, pref := range cfg.HiddenItems {
				if MatchConfiguredItem(pref, it) {
					target = SectionHidden
					break
				}
			}
		}
		if target == "" || actual == target {
			continue
		}
		seen[key] = struct{}{}
		intents = append(intents, MoveIntent{
			ItemKey:       key,
			WindowID:      it.WindowID,
			TargetSection: target,
			Source:        "reconcile",
		})
	}
	return intents
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}
