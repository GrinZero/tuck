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
	Y             int    `json:"y"`
	Width         int    `json:"width"`
	Height        int    `json:"height"`
	OnScreen      bool   `json:"on_screen"`
	Immovable     bool   `json:"immovable"`
	HasRealPixels bool   `json:"has_real_pixels"`
	IconPNGB64    string `json:"icon_png_b64,omitempty"`
	PNGData       []byte `json:"-"`

	// Optional secondary-display on-screen drag mirror when the primary display's menu bar is clipped by a notch.
	AltOnScreen bool `json:"alt_on_screen,omitempty"`
	AltX        int  `json:"alt_x,omitempty"`
	AltY        int  `json:"alt_y,omitempty"`
}

// LiveSnapshot is the native snapshot returned from macOS status bar inspection.
type LiveSnapshot struct {
	ScreenCaptureAccess  bool           `json:"screen_capture_access"`
	AccessibilityTrusted bool           `json:"accessibility_trusted"`
	SeparatorFound       bool           `json:"separator_found"`
	SeparatorX           int            `json:"separator_x"`
	SeparatorY           int            `json:"separator_y"`
	SeparatorWidth       int            `json:"separator_width"`
	SeparatorHeight      int            `json:"separator_height"`
	SeparatorOnScreen    bool           `json:"separator_on_screen"`
	SpacerFound          bool           `json:"spacer_found"`
	SpacerX              int            `json:"spacer_x"`
	SpacerWidth          int            `json:"spacer_width"`
	SpacerOrderValid     bool           `json:"spacer_order_valid"`
	ScreenOriginX        int            `json:"screen_origin_x"`
	ScreenWidth          int            `json:"screen_width"`
	NotchLeftX           int            `json:"notch_left_x"`
	NotchRightX          int            `json:"notch_right_x"`
	AltDragAvailable     bool           `json:"alt_drag_available"`
	AltSepX              int            `json:"alt_sep_x"`
	AltSepY              int            `json:"alt_sep_y"`
	AltSepWidth          int            `json:"alt_sep_width"`
	AltSepHeight         int            `json:"alt_sep_height"`
	AltSpacerFound       bool           `json:"alt_spacer_found"`
	AltSpacerX           int            `json:"alt_spacer_x"`
	AltSpacerWidth       int            `json:"alt_spacer_width"`
	AltScreenOriginX     int            `json:"alt_screen_origin_x"`
	AltScreenWidth       int            `json:"alt_screen_width"`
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
	SeparatorFound       bool           `json:"separator_found"`
	SeparatorX           int            `json:"separator_x"`
	SeparatorWidth       int            `json:"separator_width"`
	SeparatorOnScreen    bool           `json:"separator_on_screen"`
	SpacerOrderValid     bool           `json:"spacer_order_valid"`
	NotchRightX          int            `json:"notch_right_x"`
	LastActionNote       string         `json:"last_action_note,omitempty"`
	LastError            string         `json:"last_error,omitempty"`
}

// VisibleLiveItems returns all live macOS menu bar items in the Visible zone, in real left-to-right order.
func (s Status) VisibleLiveItems() []LiveMenuItem {
	out := make([]LiveMenuItem, 0, len(s.LiveItems))
	for _, it := range s.LiveItems {
		if it.Zone != "hidden" {
			out = append(out, it)
		}
	}
	return out
}

// HiddenLiveItems returns all live macOS menu bar items in the Hidden zone, in real left-to-right order.
func (s Status) HiddenLiveItems() []LiveMenuItem {
	out := make([]LiveMenuItem, 0, len(s.LiveItems))
	for _, it := range s.LiveItems {
		if it.Zone == "hidden" {
			out = append(out, it)
		}
	}
	return out
}

// NativeBackend abstracts macOS NSStatusItem / CGWindowList / Cmd+Drag calls for clean testing.
type NativeBackend interface {
	SetController(enabled, collapsed bool, style, trigger string)
	DiscoverSnapshot(includeIcons bool) LiveSnapshot
	CmdDrag(fromX, fromY, toX, toY, steps int) error
	IsMouseInBar() bool
	RegisterToggleCallback(fn func())
}

// DragPlan describes one verified physical Cmd+Drag gesture across the menu bar separator.
type DragPlan struct {
	FromX     int
	FromY     int
	ToX       int
	ToY       int
	Steps     int
	UsingAlt  bool
}

// ClassifyZone determines the true zone ("hidden" or "visible") of an item from its real
// horizontal center relative to Tuck's spacer (the actual hiding barrier) or separator.
func ClassifyZone(itemCenterX int, snap LiveSnapshot, onScreen bool) string {
	if snap.SpacerFound && snap.SpacerOrderValid {
		if itemCenterX < snap.SpacerX {
			return "hidden"
		}
		return "visible"
	}
	if snap.SeparatorFound {
		if itemCenterX < snap.SeparatorX {
			return "hidden"
		}
		return "visible"
	}
	if onScreen {
		return "visible"
	}
	return "hidden"
}

// ComputeDragPlan computes exact physical Cmd+Drag start/end coordinates to move item across
// the spacer/separator barrier, respecting menu bar vertical center, notch exclusion zones,
// negative multi-display origins, and unnotched secondary display fallback.
func ComputeDragPlan(item LiveMenuItem, snap LiveSnapshot, toHidden bool, retry bool) (DragPlan, error) {
	if !snap.SeparatorFound {
		return DragPlan{}, fmt.Errorf("未定位到顶栏分隔符 ‹，请确认顶栏收纳已开启")
	}

	offset := 22
	steps := 16
	if retry {
		offset = 38
		steps = 22
	}

	// Active/primary display path: both target item and separator are physically visible on this display.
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
		if toHidden {
			// Must cross strictly to the LEFT of the expanded spacer (macOS 26 gives length=0 spacers a 16pt window),
			// otherwise the item lands between spacer and separator and is never hidden on collapse.
			barrierX := snap.SeparatorX - 16
			if snap.SpacerFound && snap.SpacerOrderValid && snap.SpacerWidth <= 64 {
				barrierX = snap.SpacerX
			}
			toX = barrierX - offset
			// Avoid dropping directly inside the hardware notch dead zone on the built-in display.
			if snap.NotchRightX > 0 && toX < snap.NotchRightX {
				if snap.AltDragAvailable && item.AltOnScreen {
					primaryReachable = false
				} else if barrierX-6 >= snap.NotchRightX {
					toX = barrierX - 6
				} else {
					toX = barrierX - 10
				}
			}
			if toX < minDispX+8 {
				toX = minDispX + 8
			}
		} else {
			toX = snap.SeparatorX + sepW + offset
			if snap.NotchRightX > 0 && toX < snap.NotchRightX+6 {
				toX = snap.NotchRightX + 6
			}
			// Keep clear of the immovable Clock / Control Center block on the far right.
			rightLimit := minDispX + snap.ScreenWidth - 180
			if snap.ScreenWidth > 300 && toX > rightLimit {
				toX = rightLimit
			}
			if toX <= snap.SeparatorX+sepW {
				toX = snap.SeparatorX + sepW + 6
			}
		}

		if primaryReachable {
			return DragPlan{
				FromX: fromX,
				FromY: fromY,
				ToX:   toX,
				ToY:   toY,
				Steps: steps,
			}, nil
		}
	}

	// Secondary display fallback: when the active MacBook display's menu bar is clipped by the notch,
	// macOS mirrors the exact same global status bar order onto an unnotched external display.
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
		if toHidden {
			altBarrierX := snap.AltSepX - 16
			if snap.AltSpacerFound && snap.AltSpacerWidth <= 64 {
				altBarrierX = snap.AltSpacerX
			}
			toX = altBarrierX - offset
			if snap.AltScreenWidth > 0 && toX < snap.AltScreenOriginX+8 {
				toX = snap.AltScreenOriginX + 8
			}
		} else {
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

// Plugin implements Tuck's first-class macOS top menu bar organizer.
type Plugin struct {
	callbacks         plugin.HostCallbacks
	enableNativeItems bool
	backend           NativeBackend
	deferNativeStart  bool

	// Delays are configurable for fast deterministic unit tests.
	expandPollInterval time.Duration
	expandMaxWait      time.Duration
	verifyDelay        time.Duration
	collapseDelay      time.Duration

	moveMu sync.Mutex // serializes physical Cmd+Drag operations

	mu                   sync.Mutex
	state                plugin.PluginState
	cfg                  config.MenuBarConfig
	liveItems            []LiveMenuItem
	screenCaptureAccess  bool
	accessibilityTrusted bool
	nativeActive         bool
	separatorFound       bool
	separatorX           int
	separatorWidth       int
	separatorOnScreen    bool
	spacerOrderValid     bool
	notchRightX          int
	lastActionNote       string
	lastError            string
	autoCollapseStop     *time.Timer
	autoCollapseGen      uint64
	onStatusChange       func(Status)
	onConfigChange       func(config.MenuBarConfig)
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

// New creates a new MenuBar organizer plugin using the platform native backend.
// Pass enableNativeItems=false in headless nsgotest runs to avoid mutating the real NSStatusBar.
func New(callbacks plugin.HostCallbacks, enableNativeItems bool) *Plugin {
	return NewWithBackend(callbacks, enableNativeItems, newDefaultNativeBackend())
}

// NewWithBackend creates a MenuBar organizer plugin with an injectable NativeBackend (used in tests).
func NewWithBackend(callbacks plugin.HostCallbacks, enableNativeItems bool, backend NativeBackend) *Plugin {
	if backend == nil {
		backend = newDefaultNativeBackend()
	}
	return &Plugin{
		callbacks:          callbacks,
		enableNativeItems:  enableNativeItems,
		backend:            backend,
		expandPollInterval: 60 * time.Millisecond,
		expandMaxWait:      420 * time.Millisecond,
		verifyDelay:        220 * time.Millisecond,
		collapseDelay:      160 * time.Millisecond,
		state:              plugin.StateLoaded,
		cfg:                config.DefaultMenuBarConfig(),
		spacerOrderValid:   true,
	}
}

// SetDeferNativeStart defers creating NSStatusItems until StartNativeController is called
// (ensuring Tuck's own tray whale icon is created first and stays to the right of the separator).
func (p *Plugin) SetDeferNativeStart(deferStart bool) {
	p.mu.Lock()
	p.deferNativeStart = deferStart
	p.mu.Unlock()
}

// SetTimingForTests overrides sleep durations for fast deterministic unit tests.
func (p *Plugin) SetTimingForTests(expandPoll, expandMax, verify, collapse time.Duration) {
	p.expandPollInterval = expandPoll
	p.expandMaxWait = expandMax
	p.verifyDelay = verify
	p.collapseDelay = collapse
}

// SetStatusListener registers a UI callback invoked when native status bar state updates.
func (p *Plugin) SetStatusListener(fn func(Status)) {
	p.mu.Lock()
	p.onStatusChange = fn
	p.mu.Unlock()
}

// SetConfigSyncListener registers a callback invoked when verified live moves update MenuBarConfig.
func (p *Plugin) SetConfigSyncListener(fn func(config.MenuBarConfig)) {
	p.mu.Lock()
	p.onConfigChange = fn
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
	enableNative := p.enableNativeItems && !p.deferNativeStart
	p.mu.Unlock()

	if enableNative {
		p.backend.RegisterToggleCallback(p.handleNativeSeparatorTrigger)
		p.backend.SetController(true, cfg.Collapsed, cfg.SeparatorStyle, cfg.ExpandTrigger)
		p.mu.Lock()
		p.nativeActive = true
		p.mu.Unlock()
	}
	p.RefreshLiveItems()
	return nil
}

// StartNativeController mounts the native separator & spacer NSStatusItems after the app's tray icon exists.
func (p *Plugin) StartNativeController() {
	p.mu.Lock()
	p.deferNativeStart = false
	active := p.state == plugin.StateActive && p.cfg.Enabled
	cfg := p.cfg
	enableNative := p.enableNativeItems
	p.mu.Unlock()

	if !enableNative || !active {
		return
	}
	p.backend.RegisterToggleCallback(p.handleNativeSeparatorTrigger)
	p.backend.SetController(true, cfg.Collapsed, cfg.SeparatorStyle, cfg.ExpandTrigger)
	p.mu.Lock()
	p.nativeActive = true
	p.mu.Unlock()

	// Give macOS a moment to register the newly created status items in CGWindowList, then refresh.
	go func() {
		time.Sleep(180 * time.Millisecond)
		p.RefreshLiveItems()
	}()
}

func (p *Plugin) Deactivate() error {
	p.mu.Lock()
	p.state = plugin.StateDeactivated
	p.cfg.Enabled = false
	p.cancelAutoCollapseLocked()
	wasNative := p.nativeActive
	p.nativeActive = false
	p.mu.Unlock()

	if wasNative {
		p.backend.SetController(false, false, "chevron", "click")
		p.backend.RegisterToggleCallback(nil)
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
	prevCollapsed := p.cfg.Collapsed
	p.cfg = next
	active := p.state == plugin.StateActive && next.Enabled
	enableNative := p.enableNativeItems && !p.deferNativeStart
	if next.Collapsed {
		p.cancelAutoCollapseLocked()
	}
	p.mu.Unlock()

	if enableNative {
		if active {
			p.backend.RegisterToggleCallback(p.handleNativeSeparatorTrigger)
			p.backend.SetController(true, next.Collapsed, next.SeparatorStyle, next.ExpandTrigger)
			p.mu.Lock()
			p.nativeActive = true
			p.mu.Unlock()
		} else {
			p.backend.SetController(false, false, next.SeparatorStyle, next.ExpandTrigger)
			p.mu.Lock()
			p.nativeActive = false
			p.mu.Unlock()
		}
		if active && prevCollapsed != next.Collapsed {
			go func() {
				time.Sleep(180 * time.Millisecond)
				p.RefreshLiveItems()
			}()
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
		SeparatorFound:       p.separatorFound,
		SeparatorX:           p.separatorX,
		SeparatorWidth:       p.separatorWidth,
		SeparatorOnScreen:    p.separatorOnScreen,
		SpacerOrderValid:     p.spacerOrderValid,
		NotchRightX:          p.notchRightX,
		LastActionNote:       p.lastActionNote,
		LastError:            p.lastError,
	}
}

func (p *Plugin) applySnapshot(snap LiveSnapshot, preserveIcons bool) []LiveMenuItem {
	// Always classify zones strictly from real macOS coordinates relative to separatorX.
	for i := range snap.Items {
		centerX := snap.Items[i].X + snap.Items[i].Width/2
		snap.Items[i].Zone = ClassifyZone(centerX, snap, snap.Items[i].OnScreen)
	}

	p.mu.Lock()
	if preserveIcons && len(p.liveItems) > 0 {
		prevByID := make(map[string]LiveMenuItem, len(p.liveItems))
		prevByWID := make(map[uint32]LiveMenuItem, len(p.liveItems))
		for _, prev := range p.liveItems {
			prevByID[prev.ID] = prev
			if prev.WindowID != 0 {
				prevByWID[prev.WindowID] = prev
			}
		}
		for i := range snap.Items {
			if len(snap.Items[i].PNGData) == 0 {
				if prev, ok := prevByID[snap.Items[i].ID]; ok && len(prev.PNGData) > 0 {
					snap.Items[i].PNGData = prev.PNGData
					snap.Items[i].HasRealPixels = prev.HasRealPixels
				} else if prev, ok := prevByWID[snap.Items[i].WindowID]; ok && len(prev.PNGData) > 0 {
					snap.Items[i].PNGData = prev.PNGData
					snap.Items[i].HasRealPixels = prev.HasRealPixels
				}
			}
		}
	}
	p.liveItems = snap.Items
	p.screenCaptureAccess = snap.ScreenCaptureAccess
	p.accessibilityTrusted = snap.AccessibilityTrusted
	p.separatorFound = snap.SeparatorFound
	p.separatorX = snap.SeparatorX
	p.separatorWidth = snap.SeparatorWidth
	p.separatorOnScreen = snap.SeparatorOnScreen
	p.spacerOrderValid = snap.SpacerOrderValid || !snap.SeparatorFound || !snap.SpacerFound
	p.notchRightX = snap.NotchRightX
	listener := p.onStatusChange
	p.mu.Unlock()

	if listener != nil {
		listener(p.Status())
	}
	return snap.Items
}

// RefreshLiveItems reads real macOS menu bar items and their 2x Retina icon pixels.
func (p *Plugin) RefreshLiveItems() []LiveMenuItem {
	snap := p.backend.DiscoverSnapshot(true)
	return p.applySnapshot(snap, false)
}

func findLiveItem(items []LiveMenuItem, itemID string, windowID uint32, bundleID, title, owner string) (LiveMenuItem, bool) {
	for _, it := range items {
		if it.ID == itemID {
			return it, true
		}
	}
	if windowID != 0 {
		for _, it := range items {
			if it.WindowID == windowID {
				return it, true
			}
		}
	}
	if bundleID != "" {
		for _, it := range items {
			if it.BundleID == bundleID && (title == "" || it.Title == title) {
				return it, true
			}
		}
	}
	if owner != "" {
		for _, it := range items {
			if it.Owner == owner {
				return it, true
			}
		}
	}
	return LiveMenuItem{}, false
}

func itemConfigKey(it LiveMenuItem) string {
	if strings.TrimSpace(it.Owner) != "" {
		return strings.TrimSpace(it.Owner)
	}
	if strings.TrimSpace(it.BundleID) != "" {
		return strings.TrimSpace(it.BundleID)
	}
	return it.ID
}

// MoveLiveItem physically moves a real menu bar icon between Visible and Hidden zones via Cmd+Drag,
// verifies the post-drag CGWindowList coordinate against the separator, and fails closed if macOS
// rejects or blocks the move (never faking success or overriding real coordinates in memory).
func (p *Plugin) MoveLiveItem(itemID string, toHidden bool) (string, error) {
	p.moveMu.Lock()
	defer p.moveMu.Unlock()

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
	enableNative := p.enableNativeItems
	wasCollapsed := p.cfg.Collapsed
	style := p.cfg.SeparatorStyle
	trigger := p.cfg.ExpandTrigger
	autoCollapse := p.cfg.AutoCollapse
	autoSec := p.cfg.AutoCollapseSec
	p.mu.Unlock()

	fail := func(msg string) (string, error) {
		p.mu.Lock()
		p.lastError = msg
		p.lastActionNote = msg
		listener := p.onStatusChange
		p.mu.Unlock()
		if listener != nil {
			listener(p.Status())
		}
		return "", fmt.Errorf("%s", msg)
	}

	if it.Immovable && toHidden {
		return fail(fmt.Sprintf("「%s」为 macOS 系统右侧固定项，不可移出常显区", it.Owner))
	}
	if !enableNative {
		return fail("当前未启用原生顶栏控制，无法执行物理移动")
	}

	targetZone := "visible"
	zoneLabel := "常显区"
	if toHidden {
		targetZone = "hidden"
		zoneLabel = "隐藏区"
	}

	// Pause auto-collapse during the physical drag so the spacer never snaps shut mid-gesture.
	p.mu.Lock()
	p.cancelAutoCollapseLocked()
	p.mu.Unlock()

	// Temporarily expand the spacer if currently collapsed so left-of-separator icons slide back on-screen.
	expandedTemporarily := false
	restoreCollapseIfNeeded := func() {
		if !expandedTemporarily {
			return
		}
		p.backend.SetController(true, true, style, trigger)
		if p.collapseDelay > 0 {
			time.Sleep(p.collapseDelay)
		}
	}

	if wasCollapsed {
		p.backend.SetController(true, false, style, trigger)
		expandedTemporarily = true
		if p.expandMaxWait > 0 {
			deadline := time.Now().Add(p.expandMaxWait)
			for {
				if p.expandPollInterval > 0 {
					time.Sleep(p.expandPollInterval)
				}
				probe := p.backend.DiscoverSnapshot(false)
				if !probe.SpacerFound || probe.SpacerWidth <= 32 || time.Now().After(deadline) {
					break
				}
			}
		}
	}

	// Read fresh live coordinates (zero image capture overhead).
	snap := p.backend.DiscoverSnapshot(false)
	p.applySnapshot(snap, true)

	if !snap.AccessibilityTrusted {
		restoreCollapseIfNeeded()
		p.RefreshLiveItems()
		return fail("需要授予「辅助功能」权限才能物理移动顶栏图标")
	}
	if !snap.SeparatorFound {
		restoreCollapseIfNeeded()
		p.RefreshLiveItems()
		return fail("未定位到顶栏分隔符 ‹，请确认顶栏收纳已开启")
	}
	if snap.SpacerFound && !snap.SpacerOrderValid {
		// Attempt automatic order self-healing once via controller re-sync.
		p.backend.SetController(true, false, style, trigger)
		if p.verifyDelay > 0 {
			time.Sleep(p.verifyDelay)
		}
		snap = p.backend.DiscoverSnapshot(false)
		if snap.SpacerFound && !snap.SpacerOrderValid {
			restoreCollapseIfNeeded()
			p.RefreshLiveItems()
			return fail("顶栏分隔符与撑开条顺序异常，请关闭后重新开启顶栏收纳")
		}
	}

	liveItem, found := findLiveItem(snap.Items, it.ID, it.WindowID, it.BundleID, it.Title, it.Owner)
	if !found {
		restoreCollapseIfNeeded()
		p.RefreshLiveItems()
		return fail(fmt.Sprintf("未在当前顶栏中找到「%s」，请刷新后重试", it.Owner))
	}

	liveCenterX := liveItem.X + liveItem.Width/2
	liveItem.Zone = ClassifyZone(liveCenterX, snap, liveItem.OnScreen)
	if liveItem.Zone == targetZone {
		restoreCollapseIfNeeded()
		p.RefreshLiveItems()
		note := fmt.Sprintf("「%s」已在%s", liveItem.Owner, zoneLabel)
		p.recordVerifiedZone(liveItem, toHidden, note)
		return note, nil
	}

	// Perform physical Cmd+Drag and verify real post-drag CGWindowList position against separatorX (retry once).
	verified := false
	var lastDragErr error
	curSnap := snap
	curItem := liveItem

	for attempt := 0; attempt < 2; attempt++ {
		plan, planErr := ComputeDragPlan(curItem, curSnap, toHidden, attempt > 0)
		if planErr != nil {
			lastDragErr = planErr
			break
		}
		if err := p.backend.CmdDrag(plan.FromX, plan.FromY, plan.ToX, plan.ToY, plan.Steps); err != nil {
			lastDragErr = err
			break
		}
		if p.verifyDelay > 0 {
			time.Sleep(p.verifyDelay)
		}
		afterSnap := p.backend.DiscoverSnapshot(false)
		afterItem, ok := findLiveItem(afterSnap.Items, curItem.ID, curItem.WindowID, curItem.BundleID, curItem.Title, curItem.Owner)
		if ok {
			afterZone := ClassifyZone(afterItem.X+afterItem.Width/2, afterSnap, afterItem.OnScreen)
			if afterZone == targetZone {
				verified = true
				break
			}
			curItem = afterItem
		}
		curSnap = afterSnap
	}

	restoreCollapseIfNeeded()
	if !wasCollapsed && autoCollapse {
		p.scheduleAutoCollapse(autoSec)
	}
	// Refresh full live snapshot (with icons) so UI shows 100% real ground-truth state.
	p.RefreshLiveItems()

	if !verified {
		if lastDragErr != nil {
			return fail(fmt.Sprintf("移动「%s」至%s失败：%s", liveItem.Owner, zoneLabel, lastDragErr.Error()))
		}
		return fail(fmt.Sprintf("未能将「%s」移过分隔符至%s（macOS 未接受该拖拽落点或被刘海/系统限制），当前状态未变更", liveItem.Owner, zoneLabel))
	}

	note := fmt.Sprintf("已将「%s」移至%s", liveItem.Owner, zoneLabel)
	p.recordVerifiedZone(liveItem, toHidden, note)
	return note, nil
}

func (p *Plugin) recordVerifiedZone(it LiveMenuItem, toHidden bool, note string) {
	p.mu.Lock()
	p.cfg = MoveItemBetweenZones(p.cfg, itemConfigKey(it), toHidden)
	cfgCopy := p.cfg
	p.lastError = ""
	p.lastActionNote = note
	statusListener := p.onStatusChange
	cfgListener := p.onConfigChange
	p.mu.Unlock()

	if cfgListener != nil {
		cfgListener(cfgCopy)
	}
	if statusListener != nil {
		statusListener(p.Status())
	}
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
	if collapsed {
		p.cancelAutoCollapseLocked()
	}
	p.mu.Unlock()

	if nativeOn {
		p.backend.SetController(true, collapsed, style, trigger)
		// Refresh live coordinates & pixels shortly after macOS completes status bar slide.
		go func() {
			time.Sleep(180 * time.Millisecond)
			p.RefreshLiveItems()
		}()
	}
	if !collapsed && autoCollapse {
		p.scheduleAutoCollapse(autoSec)
	}
	if listener != nil {
		listener(p.Status())
	}
	return collapsed
}

func (p *Plugin) handleNativeSeparatorTrigger() {
	p.ToggleCollapsed()
}

func (p *Plugin) cancelAutoCollapseLocked() {
	p.autoCollapseGen++
	if p.autoCollapseStop != nil {
		p.autoCollapseStop.Stop()
		p.autoCollapseStop = nil
	}
}

func (p *Plugin) scheduleAutoCollapse(sec int) {
	if sec < 2 {
		sec = 5
	}
	p.mu.Lock()
	p.cancelAutoCollapseLocked()
	gen := p.autoCollapseGen
	p.autoCollapseStop = time.AfterFunc(time.Duration(sec)*time.Second, func() {
		p.onAutoCollapseTimer(gen)
	})
	p.mu.Unlock()
}

func (p *Plugin) onAutoCollapseTimer(gen uint64) {
	p.mu.Lock()
	if gen != p.autoCollapseGen || p.state != plugin.StateActive || !p.cfg.AutoCollapse || p.cfg.Collapsed {
		p.mu.Unlock()
		return
	}
	enableNative := p.nativeActive
	p.mu.Unlock()

	// Defer collapsing by 2s if the user's pointer is still actively hovering in the top menu bar.
	if enableNative && p.backend.IsMouseInBar() {
		p.mu.Lock()
		if gen == p.autoCollapseGen && p.state == plugin.StateActive && p.cfg.AutoCollapse && !p.cfg.Collapsed {
			p.autoCollapseStop = time.AfterFunc(2*time.Second, func() {
				p.onAutoCollapseTimer(gen)
			})
		}
		p.mu.Unlock()
		return
	}

	p.mu.Lock()
	if gen != p.autoCollapseGen || p.state != plugin.StateActive || !p.cfg.AutoCollapse || p.cfg.Collapsed {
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
		p.backend.SetController(true, true, style, trigger)
		go func() {
			time.Sleep(180 * time.Millisecond)
			p.RefreshLiveItems()
		}()
	}
	if listener != nil {
		listener(p.Status())
	}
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
