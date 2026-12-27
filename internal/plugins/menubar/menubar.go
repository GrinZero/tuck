package menubar

import (
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/GrinZero/tuck/internal/brand"
	"github.com/GrinZero/tuck/internal/config"
	"github.com/GrinZero/tuck/internal/plugin"
)

// LiveMenuItem describes one macOS menu bar icon discovered via CGWindowList.
type LiveMenuItem struct {
	Owner string `json:"owner"`
	X     int    `json:"x"`
	Width int    `json:"width"`
}

// Status is the runtime snapshot exposed by the MenuBar organizer plugin.
type Status struct {
	Enabled         bool           `json:"enabled"`
	Collapsed       bool           `json:"collapsed"`
	ExpandTrigger   string         `json:"expand_trigger"`
	AutoCollapse    bool           `json:"auto_collapse"`
	AutoCollapseSec int            `json:"auto_collapse_sec"`
	SeparatorStyle  string         `json:"separator_style"`
	AlwaysVisible   []string       `json:"always_visible"`
	HiddenItems     []string       `json:"hidden_items"`
	LiveItems       []LiveMenuItem `json:"live_items,omitempty"`
	NativeSpacerOn  bool           `json:"native_spacer_on"`
}

// Plugin implements Tuck's first-class macOS top menu bar organizer.
type Plugin struct {
	callbacks         plugin.HostCallbacks
	enableNativeItems bool

	mu               sync.Mutex
	state            plugin.PluginState
	cfg              config.MenuBarConfig
	liveItems        []LiveMenuItem
	nativeActive     bool
	autoCollapseStop *time.Timer
	onStatusChange   func(Status)
}

// Meta returns declarative metadata for the MenuBar organizer plugin.
func Meta() plugin.PluginMeta {
	return plugin.PluginMeta{
		ID:           brand.MenuBarPluginID,
		Name:         "顶栏收纳",
		Version:      brand.Version,
		Description:  "管理 macOS 顶部状态栏图标，支持常显区与隐藏区一键切换、悬停或点击展开与自动收起。",
		Track:        plugin.TrackBuiltin,
		SettingsKind: "menubar",
		Capabilities: []string{"NSStatusItem", "CGWindowList", "auto-collapse"},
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
	}
}

// SetStatusListener registers a UI callback invoked when native status bar interaction toggles collapse.
func (p *Plugin) SetStatusListener(fn func(Status)) {
	p.mu.Lock()
	p.onStatusChange = fn
	p.mu.Unlock()
}

func (p *Plugin) ID() string              { return brand.MenuBarPluginID }
func (p *Plugin) Track() plugin.RuntimeTrack { return plugin.TrackBuiltin }
func (p *Plugin) Meta() plugin.PluginMeta { return Meta() }
func (p *Plugin) Resident() bool          { return false }
func (p *Plugin) RestartRequired() bool   { return false }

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

func (p *Plugin) Invoke(method string, input []byte) ([]byte, error) {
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
		Enabled:         p.state == plugin.StateActive && p.cfg.Enabled,
		Collapsed:       p.cfg.Collapsed,
		ExpandTrigger:   p.cfg.ExpandTrigger,
		AutoCollapse:    p.cfg.AutoCollapse,
		AutoCollapseSec: p.cfg.AutoCollapseSec,
		SeparatorStyle:  p.cfg.SeparatorStyle,
		AlwaysVisible:   slices.Clone(p.cfg.AlwaysVisible),
		HiddenItems:     slices.Clone(p.cfg.HiddenItems),
		LiveItems:       slices.Clone(p.liveItems),
		NativeSpacerOn:  p.nativeActive,
	}
}

// RefreshLiveItems queries macOS CGWindowList for real menu bar icons (read-only).
func (p *Plugin) RefreshLiveItems() []LiveMenuItem {
	items := nativeDiscoverMenuBarItems()
	p.mu.Lock()
	p.liveItems = items
	p.mu.Unlock()
	return items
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
