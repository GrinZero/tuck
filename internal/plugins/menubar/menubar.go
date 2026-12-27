package menubar

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/pocketlake/tuck/internal/brand"
	"github.com/pocketlake/tuck/internal/config"
	"github.com/pocketlake/tuck/internal/plugin"
)

// LiveMenuItem describes one real macOS menu bar icon discovered via CGWindowList + AXExtrasMenuBar,
// along with its captured 2x Retina transparent PNG pixels (or authentic SF Symbol / app icon fallback).
type LiveMenuItem struct {
	ID            string `json:"id"`
	WindowID      uint32 `json:"window_id"`
	Owner         string `json:"owner"`
	AppName       string `json:"app_name,omitempty"`
	BundleID      string `json:"bundle_id,omitempty"`
	Title         string `json:"title,omitempty"`
	Badge         string `json:"badge,omitempty"`
	Zone          string `json:"zone"` // "visible" or "hidden"
	X             int    `json:"x"`
	Width         int    `json:"width"`
	Height        int    `json:"height"`
	OnScreen      bool   `json:"on_screen"`
	Immovable     bool   `json:"immovable"`
	HasRealPixels bool   `json:"has_real_pixels"`
	IconPNGB64    string `json:"icon_png_b64,omitempty"`
	PNGData       []byte `json:"-"`
}

// LiveSnapshot is the native snapshot returned from macOS status bar inspection.
type LiveSnapshot struct {
	ScreenCaptureAccess  bool           `json:"screen_capture_access"`
	AccessibilityTrusted bool           `json:"accessibility_trusted"`
	Items                []LiveMenuItem `json:"items"`
}

// Status is the runtime snapshot exposed by the MenuBar organizer plugin.
type Status struct {
	Enabled              bool           `json:"enabled"`
	Collapsed            bool           `json:"collapsed"`
	ExpandTrigger        string         `json:"expand_trigger"`
	AutoCollapse         bool           `json:"auto_collapse"`
	AutoCollapseSec      int            `json:"auto_collapse_sec"`
	SeparatorStyle       string         `json:"separator_style"`
	AlwaysVisible        []string       `json:"always_visible"`
	HiddenItems          []string       `json:"hidden_items"`
	LiveItems            []LiveMenuItem `json:"live_items,omitempty"`
	ScreenCaptureAccess  bool           `json:"screen_capture_access"`
	AccessibilityTrusted bool           `json:"accessibility_trusted"`
	NativeSpacerOn       bool           `json:"native_spacer_on"`
	LastActionNote       string         `json:"last_action_note,omitempty"`
}

// VisibleLiveItems returns all live macOS menu bar items assigned to the Visible bar, in real left-to-right order.
func (s Status) VisibleLiveItems() []LiveMenuItem {
	out := make([]LiveMenuItem, 0, len(s.LiveItems))
	for _, it := range s.LiveItems {
		if it.Zone != "hidden" {
			out = append(out, it)
		}
	}
	return out
}

// HiddenLiveItems returns all live macOS menu bar items assigned to the Hidden bar, in real left-to-right order.
func (s Status) HiddenLiveItems() []LiveMenuItem {
	out := make([]LiveMenuItem, 0, len(s.LiveItems))
	for _, it := range s.LiveItems {
		if it.Zone == "hidden" {
			out = append(out, it)
		}
	}
	return out
}

// Plugin implements Tuck's first-class macOS top menu bar organizer.
type Plugin struct {
	callbacks         plugin.HostCallbacks
	enableNativeItems bool

	mu                   sync.Mutex
	state                plugin.PluginState
	cfg                  config.MenuBarConfig
	liveItems            []LiveMenuItem
	zoneOverrides        map[string]string // item ID -> "visible" or "hidden"
	screenCaptureAccess  bool
	accessibilityTrusted bool
	nativeActive         bool
	lastActionNote       string
	autoCollapseStop     *time.Timer
	onStatusChange       func(Status)
}

// Meta returns declarative metadata for the MenuBar organizer plugin.
func Meta() plugin.PluginMeta {
	return plugin.PluginMeta{
		ID:           brand.MenuBarPluginID,
		Name:         "顶栏收纳",
		Version:      brand.Version,
		Description:  "实时读取 macOS 真实顶部状态栏图标与实像素画面，仿 Ice 上下双胶囊条直观管理常显区与隐藏区。",
		Track:        plugin.TrackBuiltin,
		SettingsKind: "menubar",
		Capabilities: []string{"NSStatusItem", "CGWindowList", "AXExtrasMenuBar", "auto-collapse"},
		HostCaps:     plugin.DefaultHostCapabilities(),
		Rail: plugin.RailDescriptor{
			ShortLabel: "顶栏",
			IconName:   "panel-top",
			AccentKey:  "mint",
			StageMode:  "menubar",
		},
	}
}

// New creates a new MenuBar organizer plugin.
// Pass enableNativeItems=false in headless nsgotest runs to avoid mutating the real NSStatusBar.
func New(callbacks plugin.HostCallbacks, enableNativeItems bool) *Plugin {
	return &Plugin{
		callbacks:         callbacks,
		enableNativeItems: enableNativeItems,
		state:             plugin.StateLoaded,
		cfg:               config.DefaultMenuBarConfig(),
		zoneOverrides:     make(map[string]string),
	}
}

// SetStatusListener registers a UI callback invoked when native status bar state updates.
func (p *Plugin) SetStatusListener(fn func(Status)) {
	p.mu.Lock()
	p.onStatusChange = fn
	p.mu.Unlock()
}

func (p *Plugin) ID() string                 { return brand.MenuBarPluginID }
func (p *Plugin) Track() plugin.RuntimeTrack { return plugin.TrackBuiltin }
func (p *Plugin) Meta() plugin.PluginMeta    { return Meta() }
func (p *Plugin) Resident() bool             { return false }
func (p *Plugin) RestartRequired() bool      { return false }

func (p *Plugin) State() plugin.PluginState {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.state
}

func (p *Plugin) Activate() error {
	p.mu.Lock()
	p.state = plugin.StateActive
	p.cfg.Enabled = true
	cfg := p.cfg
	enableNative := p.enableNativeItems
	p.mu.Unlock()

	p.RefreshLiveItems()
	if enableNative {
		registerNativeToggleCallback(p.handleNativeSeparatorTrigger)
		nativeSetMenuBarController(true, cfg.Collapsed, cfg.SeparatorStyle, cfg.ExpandTrigger)
		p.mu.Lock()
		p.nativeActive = true
		p.mu.Unlock()
	}
	return nil
}

func (p *Plugin) Deactivate() error {
	p.mu.Lock()
	p.state = plugin.StateDeactivated
	p.cfg.Enabled = false
	if p.autoCollapseStop != nil {
		p.autoCollapseStop.Stop()
		p.autoCollapseStop = nil
	}
	wasNative := p.nativeActive
	p.nativeActive = false
	p.mu.Unlock()

	if wasNative {
		nativeSetMenuBarController(false, false, "chevron", "click")
		registerNativeToggleCallback(nil)
	}
	return nil
}

func (p *Plugin) ApplyConfig(rawJSON json.RawMessage) error {
	if len(rawJSON) == 0 {
		return nil
	}
	var next config.MenuBarConfig
	if err := json.Unmarshal(rawJSON, &next); err != nil {
		return err
	}
	next.Normalize()

	p.mu.Lock()
	p.cfg = next
	active := p.state == plugin.StateActive && next.Enabled
	enableNative := p.enableNativeItems
	if next.Collapsed && p.autoCollapseStop != nil {
		p.autoCollapseStop.Stop()
		p.autoCollapseStop = nil
	}
	p.mu.Unlock()

	if enableNative {
		if active {
			registerNativeToggleCallback(p.handleNativeSeparatorTrigger)
			nativeSetMenuBarController(true, next.Collapsed, next.SeparatorStyle, next.ExpandTrigger)
			p.mu.Lock()
			p.nativeActive = true
			p.mu.Unlock()
		} else {
			nativeSetMenuBarController(false, false, next.SeparatorStyle, next.ExpandTrigger)
			p.mu.Lock()
			p.nativeActive = false
			p.mu.Unlock()
		}
	}

	if active && !next.Collapsed && next.AutoCollapse {
		p.scheduleAutoCollapse(next.AutoCollapseSec)
	}
	return nil
}

func (p *Plugin) Invoke(method string, _ []byte) ([]byte, error) {
	switch method {
	case "get_status":
		return json.Marshal(p.Status())
	case "refresh_live_items":
		p.RefreshLiveItems()
		return json.Marshal(p.Status())
	case "toggle_collapsed":
		p.ToggleCollapsed()
		return json.Marshal(p.Status())
	default:
		return json.Marshal(p.Status())
	}
}

func (p *Plugin) Close() error {
	return p.Deactivate()
}

// Status returns a consistent immutable snapshot of the MenuBar organizer.
func (p *Plugin) Status() Status {
	p.mu.Lock()
	defer p.mu.Unlock()
	return Status{
		Enabled:              p.state == plugin.StateActive && p.cfg.Enabled,
		Collapsed:            p.cfg.Collapsed,
		ExpandTrigger:        p.cfg.ExpandTrigger,
		AutoCollapse:         p.cfg.AutoCollapse,
		AutoCollapseSec:      p.cfg.AutoCollapseSec,
		SeparatorStyle:       p.cfg.SeparatorStyle,
		AlwaysVisible:        slices.Clone(p.cfg.AlwaysVisible),
		HiddenItems:          slices.Clone(p.cfg.HiddenItems),
		LiveItems:            slices.Clone(p.liveItems),
		ScreenCaptureAccess:  p.screenCaptureAccess,
		AccessibilityTrusted: p.accessibilityTrusted,
		NativeSpacerOn:       p.nativeActive,
		LastActionNote:       p.lastActionNote,
	}
}

// RefreshLiveItems reads real macOS menu bar items and their 2x Retina icon pixels.
func (p *Plugin) RefreshLiveItems() []LiveMenuItem {
	snap := nativeDiscoverMenuBarSnapshot()

	p.mu.Lock()
	for i := range snap.Items {
		if ov, ok := p.zoneOverrides[snap.Items[i].ID]; ok {
			snap.Items[i].Zone = ov
		}
	}
	p.liveItems = snap.Items
	p.screenCaptureAccess = snap.ScreenCaptureAccess
	p.accessibilityTrusted = snap.AccessibilityTrusted
	listener := p.onStatusChange
	p.mu.Unlock()

	if listener != nil {
		listener(p.Status())
	}
	return snap.Items
}

// MoveLiveItem moves a real menu bar icon between Visible and Hidden zones.
// When the item is on-screen and Accessibility is granted, it also triggers a genuine
// macOS Cmd+Drag across the menu bar separator to physically relocate the status icon.
func (p *Plugin) MoveLiveItem(itemID string, toHidden bool) (string, error) {
	p.mu.Lock()
	idx := -1
	for i := range p.liveItems {
		if p.liveItems[i].ID == itemID {
			idx = i
			break
		}
	}
	if idx < 0 {
		p.mu.Unlock()
		return "", fmt.Errorf("未找到对应的顶栏图标")
	}
	it := p.liveItems[idx]
	if it.Immovable && toHidden {
		note := fmt.Sprintf("「%s」为 macOS 系统右侧固定项，不可移出常显区", it.Owner)
		p.lastActionNote = note
		listener := p.onStatusChange
		p.mu.Unlock()
		if listener != nil {
			listener(p.Status())
		}
		return note, nil
	}

	targetZone := "visible"
	zoneLabel := "常显区"
	if toHidden {
		targetZone = "hidden"
		zoneLabel = "隐藏区"
	}

	// Compute target X coordinate on the live menu bar for physical Cmd+Drag when applicable.
	var leftmostVisibleX, rightmostVisibleX int
	for _, other := range p.liveItems {
		if other.OnScreen && other.X > 0 {
			if leftmostVisibleX == 0 || other.X < leftmostVisibleX {
				leftmostVisibleX = other.X
			}
			if other.X > rightmostVisibleX {
				rightmostVisibleX = other.X
			}
		}
	}
	canPhysicalDrag := p.enableNativeItems && p.accessibilityTrusted && it.OnScreen && it.X > 0 && leftmostVisibleX > 0
	fromX := it.X + it.Width/2
	toX := leftmostVisibleX - 48
	if !toHidden {
		toX = leftmostVisibleX + 24
	}
	if toX < 40 {
		toX = 40
	}

	p.zoneOverrides[itemID] = targetZone
	p.liveItems[idx].Zone = targetZone
	note := fmt.Sprintf("已将「%s」移至%s", it.Owner, zoneLabel)
	p.lastActionNote = note
	listener := p.onStatusChange
	p.mu.Unlock()

	if canPhysicalDrag {
		if err := nativeCmdDragMenuBarItem(fromX, toX); err == nil {
			// Refresh live coordinates shortly after macOS finishes the Cmd+Drag animation.
			go func() {
				time.Sleep(240 * time.Millisecond)
				p.RefreshLiveItems()
			}()
		}
	}

	if listener != nil {
		listener(p.Status())
	}
	return note, nil
}

// ToggleCollapsed flips between collapsed (hiding left items) and expanded states.
func (p *Plugin) ToggleCollapsed() bool {
	p.mu.Lock()
	p.cfg.Collapsed = !p.cfg.Collapsed
	collapsed := p.cfg.Collapsed
	autoCollapse := p.cfg.AutoCollapse
	autoSec := p.cfg.AutoCollapseSec
	style := p.cfg.SeparatorStyle
	trigger := p.cfg.ExpandTrigger
	nativeOn := p.nativeActive
	listener := p.onStatusChange
	if collapsed && p.autoCollapseStop != nil {
		p.autoCollapseStop.Stop()
		p.autoCollapseStop = nil
	}
	p.mu.Unlock()

	if nativeOn {
		nativeSetMenuBarController(true, collapsed, style, trigger)
	}
	if !collapsed {
		// When expanded, freshly capture real pixels of newly revealed items so cache stays warm.
		go func() {
			time.Sleep(180 * time.Millisecond)
			p.RefreshLiveItems()
		}()
		if autoCollapse {
			p.scheduleAutoCollapse(autoSec)
		}
	}
	if listener != nil {
		listener(p.Status())
	}
	return collapsed
}

func (p *Plugin) handleNativeSeparatorTrigger() {
	p.ToggleCollapsed()
}

func (p *Plugin) scheduleAutoCollapse(sec int) {
	if sec < 2 {
		sec = 5
	}
	p.mu.Lock()
	if p.autoCollapseStop != nil {
		p.autoCollapseStop.Stop()
	}
	p.autoCollapseStop = time.AfterFunc(time.Duration(sec)*time.Second, func() {
		p.mu.Lock()
		if p.state != plugin.StateActive || !p.cfg.AutoCollapse || p.cfg.Collapsed {
			p.mu.Unlock()
			return
		}
		p.cfg.Collapsed = true
		style := p.cfg.SeparatorStyle
		trigger := p.cfg.ExpandTrigger
		nativeOn := p.nativeActive
		listener := p.onStatusChange
		p.autoCollapseStop = nil
		p.mu.Unlock()

		if nativeOn {
			nativeSetMenuBarController(true, true, style, trigger)
		}
		if listener != nil {
			listener(p.Status())
		}
	})
	p.mu.Unlock()
}

// MoveItemBetweenZones moves a chip name between AlwaysVisible and HiddenItems in cfg.
func MoveItemBetweenZones(cfg config.MenuBarConfig, name string, toHidden bool) config.MenuBarConfig {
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
	cfg.AlwaysVisible = remove(cfg.AlwaysVisible, name)
	cfg.HiddenItems = remove(cfg.HiddenItems, name)
	if toHidden {
		cfg.HiddenItems = append(cfg.HiddenItems, name)
	} else {
		cfg.AlwaysVisible = append(cfg.AlwaysVisible, name)
	}
	return cfg
}
