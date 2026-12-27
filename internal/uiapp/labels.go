package uiapp

import (
	"fmt"
	"strings"

	"github.com/pocketlake/tuck/internal/config"
)

// GroupID identifies one of the 3 side-button gesture groups.
type GroupID string

const (
	GroupNone  GroupID = ""
	GroupUp    GroupID = "up"
	GroupDown  GroupID = "down"
	GroupChord GroupID = "chord"
)

// GroupMask maps a GroupID to its 3D keycap bitmask (bit 0 = up, bit 1 = down).
func GroupMask(g GroupID) int {
	switch g {
	case GroupUp:
		return 1
	case GroupDown:
		return 2
	case GroupChord:
		return 3
	default:
		return 0
	}
}

// GroupTitle returns the user-facing Chinese label for a button group.
func GroupTitle(g GroupID) string {
	switch g {
	case GroupUp:
		return "上侧键"
	case GroupDown:
		return "下侧键"
	case GroupChord:
		return "双键同按"
	default:
		return ""
	}
}

// HoldPresets holds the three tactile hold-duration presets (轻快 / 标准 / 防误触)
// and valid clamping bounds per DESIGN_SPEC_V2.md.
type HoldPresets struct {
	Fast     int
	Standard int
	Safe     int
	Min      int
	Max      int
}

func HoldPresetsFor(g GroupID) HoldPresets {
	switch g {
	case GroupUp:
		return HoldPresets{Fast: 150, Standard: 190, Safe: 260, Min: 80, Max: 1500}
	case GroupDown:
		return HoldPresets{Fast: 190, Standard: 240, Safe: 320, Min: 100, Max: 1500}
	case GroupChord:
		return HoldPresets{Fast: 190, Standard: 240, Safe: 320, Min: 120, Max: 1500}
	default:
		return HoldPresets{Fast: 190, Standard: 240, Safe: 320, Min: 100, Max: 1500}
	}
}

// KeycapBadgeInfo describes how an action renders as a compact keycap + plain label.
type KeycapBadgeInfo struct {
	IconKind string // "return", "delete", "" (use Text)
	CapText  string // e.g. "Fn", "F1", "Esc", "⌘C"
	Label    string // e.g. "回车", "按住 Fn", "连续退格", ""
}

// FriendlyKeyName turns an internal key token into concise user-facing text.
func FriendlyKeyName(key string) string {
	k := strings.ToLower(strings.TrimSpace(key))
	switch k {
	case "return", "enter":
		return "回车"
	case "delete", "backspace":
		return "退格"
	case "forwarddelete", "del":
		return "前向删除"
	case "escape", "esc":
		return "Esc"
	case "fn":
		return "Fn"
	case "space":
		return "空格"
	case "tab":
		return "Tab"
	case "up":
		return "上方向"
	case "down":
		return "下方向"
	case "left":
		return "左方向"
	case "right":
		return "右方向"
	case "cmd", "command":
		return "⌘"
	case "shift":
		return "⇧"
	case "alt", "opt", "option":
		return "⌥"
	case "ctrl", "control":
		return "⌃"
	}
	if strings.Contains(k, "+") {
		parts := strings.Split(k, "+")
		var b strings.Builder
		for _, p := range parts {
			switch strings.TrimSpace(p) {
			case "cmd", "command":
				b.WriteString("⌘")
			case "shift":
				b.WriteString("⇧")
			case "alt", "opt", "option":
				b.WriteString("⌥")
			case "ctrl", "control":
				b.WriteString("⌃")
			default:
				b.WriteString(strings.ToUpper(strings.TrimSpace(p)))
			}
		}
		return b.String()
	}
	return strings.ToUpper(k)
}

// DescribeSlotAction formats a slot expression into L1 keycap + plain Chinese label.
func DescribeSlotAction(expr string) KeycapBadgeInfo {
	sp := config.ParseSlotSpec(expr)
	if sp.Kind == config.SlotKindPassthrough {
		return KeycapBadgeInfo{CapText: "—", Label: "不发送按键"}
	}
	key := strings.ToLower(strings.TrimSpace(sp.Key))
	switch sp.Kind {
	case config.SlotKindHold:
		name := FriendlyKeyName(key)
		return KeycapBadgeInfo{CapText: name, Label: "按住 " + name}
	case config.SlotKindRepeat:
		if key == "delete" || key == "backspace" {
			return KeycapBadgeInfo{IconKind: "delete", Label: "连续退格"}
		}
		if key == "return" || key == "enter" {
			return KeycapBadgeInfo{IconKind: "return", Label: "连续回车"}
		}
		name := FriendlyKeyName(key)
		return KeycapBadgeInfo{CapText: name, Label: "连续 " + name}
	default:
		if key == "return" || key == "enter" {
			return KeycapBadgeInfo{IconKind: "return", Label: "回车"}
		}
		if key == "delete" || key == "backspace" {
			return KeycapBadgeInfo{IconKind: "delete", Label: "退格"}
		}
		if key == "escape" || key == "esc" {
			return KeycapBadgeInfo{CapText: "Esc", Label: ""}
		}
		if strings.HasPrefix(key, "f") && len(key) <= 3 {
			return KeycapBadgeInfo{CapText: strings.ToUpper(key), Label: ""}
		}
		name := FriendlyKeyName(key)
		return KeycapBadgeInfo{CapText: name, Label: ""}
	}
}

// DescribeSimResult formats a dry-run simulation outcome in plain human language.
func DescribeSimResult(scenario string, resp SimResponse) string {
	scenarioLabel := map[string]string{
		"up_tap":       "上侧键轻点",
		"up_hold":      "上侧键长按",
		"down_tap":     "下侧键轻点",
		"down_hold":    "下侧键长按",
		"chord_tap":    "双键同点",
		"chord_hold":   "双键同按",
		"middle_click": "滚轮中键",
	}[scenario]
	if scenarioLabel == "" {
		scenarioLabel = scenario
	}
	if scenario == "middle_click" {
		return "滚轮中键 → 保留系统默认操作（完全直通）"
	}
	if len(resp.Actions) == 0 {
		return scenarioLabel + " → 不发送按键"
	}
	first := resp.Actions[0]
	info := DescribeSlotAction(first.Expr)
	target := info.Label
	if target == "" {
		target = info.CapText
	}
	if len(resp.Actions) > 2 && first.Slot == "down_hold" {
		return fmt.Sprintf("%s → %s（示例连发 %d 次）", scenarioLabel, target, len(resp.Actions))
	}
	if first.Key == "escape" || first.Key == "esc" {
		return fmt.Sprintf("%s → Esc（仅预览演示，接管时自动保护不广播裸 Esc）", scenarioLabel)
	}
	return fmt.Sprintf("%s → %s", scenarioLabel, target)
}

// FriendlyTransport turns macOS IOKit Transport strings into clean Chinese labels.
func FriendlyTransport(t string) string {
	lower := strings.ToLower(strings.TrimSpace(t))
	switch {
	case strings.Contains(lower, "bluetooth"):
		return "蓝牙已连接"
	case strings.Contains(lower, "usb"):
		return "USB 已连接"
	case strings.Contains(lower, "spi") || strings.Contains(lower, "hid"):
		return "已连接"
	default:
		return "已连接"
	}
}

// SnapDPIFor clamps and snaps requested DPI to a valid hardware value for dev.
func SnapDPIFor(dev DPIDevice, requested int) int {
	if !dev.HIDPPSupported {
		return requested
	}
	if dev.IsRange && dev.MinDPI > 0 && dev.MaxDPI >= dev.MinDPI {
		if requested <= dev.MinDPI {
			return dev.MinDPI
		}
		if requested >= dev.MaxDPI {
			return dev.MaxDPI
		}
		if dev.Step <= 0 {
			return requested
		}
		steps := (requested - dev.MinDPI + dev.Step/2) / dev.Step
		snapped := dev.MinDPI + steps*dev.Step
		if snapped > dev.MaxDPI {
			snapped = dev.MaxDPI
		}
		return snapped
	}
	if len(dev.DiscreteDPIs) > 0 {
		best := dev.DiscreteDPIs[0]
		bestDiff := absInt(requested - best)
		for _, v := range dev.DiscreteDPIs[1:] {
			if d := absInt(requested - v); d < bestDiff {
				best = v
				bestDiff = d
			}
		}
		return best
	}
	return requested
}

// DPIPresetsFor returns up to 4 ergonomic hardware-valid DPI presets tailored to dev.
func DPIPresetsFor(dev DPIDevice) []int {
	if !dev.HIDPPSupported {
		return []int{400, 800, 1100, 1600}
	}
	if !dev.IsRange && len(dev.DiscreteDPIs) > 0 {
		if len(dev.DiscreteDPIs) <= 4 {
			out := make([]int, len(dev.DiscreteDPIs))
			copy(out, dev.DiscreteDPIs)
			return out
		}
		n := len(dev.DiscreteDPIs)
		return []int{
			dev.DiscreteDPIs[0],
			dev.DiscreteDPIs[n/3],
			dev.DiscreteDPIs[(2*n)/3],
			dev.DiscreteDPIs[n-1],
		}
	}

	var candidates []int
	switch {
	case dev.IsM575 || (dev.MinDPI <= 400 && dev.MaxDPI <= 2400):
		candidates = []int{400, 800, 1100, 1600}
	case dev.MaxDPI >= 3600:
		candidates = []int{600, 1000, 1600, 2400}
	default:
		candidates = []int{dev.MinDPI, dev.DefaultDPI, (dev.MinDPI + dev.MaxDPI) / 2, dev.MaxDPI}
	}

	out := make([]int, 0, 4)
	seen := make(map[int]bool, 4)
	for _, c := range candidates {
		if c <= 0 {
			continue
		}
		snapped := SnapDPIFor(dev, c)
		if !seen[snapped] {
			seen[snapped] = true
			out = append(out, snapped)
		}
	}
	return out
}

// FormatDPIRange formats a mouse's supported DPI capability cleanly in Chinese.
func FormatDPIRange(dev DPIDevice) string {
	if !dev.HIDPPSupported {
		return "不支持 HID++ 2.0 DPI 调节"
	}
	if dev.IsRange && dev.Step > 0 {
		return fmt.Sprintf("%d–%d DPI · 步进 %d", dev.MinDPI, dev.MaxDPI, dev.Step)
	}
	if len(dev.DiscreteDPIs) > 0 {
		return fmt.Sprintf("%d–%d DPI · %d 档可选", dev.MinDPI, dev.MaxDPI, len(dev.DiscreteDPIs))
	}
	return fmt.Sprintf("%d–%d DPI", dev.MinDPI, dev.MaxDPI)
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}
