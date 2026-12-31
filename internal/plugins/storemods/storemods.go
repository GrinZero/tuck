package storemods

import (
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/pocketlake/tuck/internal/brand"
	"github.com/pocketlake/tuck/internal/plugin"
)

// FocusTideStatus captures the live runtime status of the Focus Tide store plugin.
type FocusTideStatus struct {
	Running         bool   `json:"running"`
	Phase           string `json:"phase"` // "idle", "focus", "break"
	RemainingSec    int    `json:"remaining_sec"`
	TotalSec        int    `json:"total_sec"`
	CompletedRounds int    `json:"completed_rounds"`
	FocusMinutes    int    `json:"focus_minutes"`
	BreakMinutes    int    `json:"break_minutes"`
	RhythmMode      string `json:"rhythm_mode"`
	AccentColor     string `json:"accent_color"`
	AutoKeepAwake   bool   `json:"auto_keep_awake"`
}

// FocusTidePlugin is an installable official Plugin Store native module providing a
// real reactive Pomodoro / Flow timer engine with live config hot-apply.
type FocusTidePlugin struct {
	mu       sync.Mutex
	cb       plugin.HostCallbacks
	state    plugin.PluginState
	listener func(FocusTideStatus)

	focusMin      int
	breakMin      int
	rhythmMode    string
	accentColor   string
	autoKeepAwake bool
	gentleChime   bool

	running         bool
	phase           string
	remainingSec    int
	totalSec        int
	completedRounds int
	stopTicker      chan struct{}
}

func NewFocusTide(cb plugin.HostCallbacks) *FocusTidePlugin {
	return &FocusTidePlugin{
		cb:            cb,
		state:         plugin.StateLoaded,
		focusMin:      25,
		breakMin:      5,
		rhythmMode:    "pomodoro",
		accentColor:   "#FFC86B",
		autoKeepAwake: true,
		gentleChime:   true,
		phase:         "idle",
		remainingSec:  25 * 60,
		totalSec:      25 * 60,
	}
}

func (p *FocusTidePlugin) SetStatusListener(fn func(FocusTideStatus)) {
	p.mu.Lock()
	p.listener = fn
	p.mu.Unlock()
}

func (p *FocusTidePlugin) ID() string                 { return brand.FocusTidePluginID }
func (p *FocusTidePlugin) Track() plugin.RuntimeTrack { return plugin.TrackBuiltin }
func (p *FocusTidePlugin) Resident() bool             { return false }
func (p *FocusTidePlugin) RestartRequired() bool      { return false }

func (p *FocusTidePlugin) Meta() plugin.PluginMeta {
	return plugin.PluginMeta{
		ID:           brand.FocusTidePluginID,
		Name:         "潮汐专注",
		Version:      "1.0.0",
		Description:  "随鲸律动的番茄与心流计时器",
		Track:        plugin.TrackBuiltin,
		SettingsKind: "store-schema",
		HostCaps:     plugin.DefaultHostCapabilities(),
		Rail: plugin.RailDescriptor{
			ShortLabel: "专注",
			IconName:   "timer",
			AccentKey:  "amber",
			StageMode:  "store",
		},
	}
}

func (p *FocusTidePlugin) State() plugin.PluginState {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.state
}

func (p *FocusTidePlugin) Activate() error {
	p.mu.Lock()
	p.state = plugin.StateActive
	st := p.statusLocked()
	fn := p.listener
	p.mu.Unlock()
	if fn != nil {
		fn(st)
	}
	return nil
}

func (p *FocusTidePlugin) Deactivate() error {
	p.mu.Lock()
	p.stopTimerLocked()
	p.state = plugin.StateDeactivated
	st := p.statusLocked()
	fn := p.listener
	p.mu.Unlock()
	if fn != nil {
		fn(st)
	}
	return nil
}

func (p *FocusTidePlugin) Close() error {
	return p.Deactivate()
}

func (p *FocusTidePlugin) ApplyConfig(rawJSON json.RawMessage) error {
	if len(rawJSON) == 0 {
		return nil
	}
	var cfg struct {
		FocusMinutes  *float64 `json:"focus_minutes"`
		BreakMinutes  *float64 `json:"break_minutes"`
		RhythmMode    *string  `json:"rhythm_mode"`
		AccentColor   *string  `json:"accent_color"`
		AutoKeepAwake *bool    `json:"auto_keep_awake"`
		GentleChime   *bool    `json:"gentle_chime"`
	}
	if err := json.Unmarshal(rawJSON, &cfg); err != nil {
		return err
	}
	p.mu.Lock()
	if cfg.FocusMinutes != nil {
		v := int(*cfg.FocusMinutes + 0.5)
		if v < 10 {
			v = 10
		}
		if v > 90 {
			v = 90
		}
		p.focusMin = v
		if !p.running {
			p.totalSec = v * 60
			p.remainingSec = v * 60
		}
	}
	if cfg.BreakMinutes != nil {
		v := int(*cfg.BreakMinutes + 0.5)
		if v < 3 {
			v = 3
		}
		if v > 20 {
			v = 20
		}
		p.breakMin = v
	}
	if cfg.RhythmMode != nil && *cfg.RhythmMode != "" {
		p.rhythmMode = *cfg.RhythmMode
	}
	if cfg.AccentColor != nil && *cfg.AccentColor != "" {
		p.accentColor = *cfg.AccentColor
	}
	if cfg.AutoKeepAwake != nil {
		p.autoKeepAwake = *cfg.AutoKeepAwake
	}
	if cfg.GentleChime != nil {
		p.gentleChime = *cfg.GentleChime
	}
	st := p.statusLocked()
	fn := p.listener
	p.mu.Unlock()
	if fn != nil {
		fn(st)
	}
	return nil
}

func (p *FocusTidePlugin) Start() FocusTideStatus {
	p.mu.Lock()
	if p.state != plugin.StateActive {
		p.state = plugin.StateActive
	}
	if p.remainingSec <= 0 {
		p.totalSec = p.focusMin * 60
		p.remainingSec = p.totalSec
	}
	if !p.running {
		p.running = true
		p.phase = "focus"
		stopCh := make(chan struct{})
		p.stopTicker = stopCh
		go p.runTicker(stopCh)
	}
	st := p.statusLocked()
	fn := p.listener
	p.mu.Unlock()
	if fn != nil {
		fn(st)
	}
	return st
}

func (p *FocusTidePlugin) Pause() FocusTideStatus {
	p.mu.Lock()
	p.stopTimerLocked()
	st := p.statusLocked()
	fn := p.listener
	p.mu.Unlock()
	if fn != nil {
		fn(st)
	}
	return st
}

func (p *FocusTidePlugin) Reset() FocusTideStatus {
	p.mu.Lock()
	p.stopTimerLocked()
	p.phase = "idle"
	p.totalSec = p.focusMin * 60
	p.remainingSec = p.totalSec
	st := p.statusLocked()
	fn := p.listener
	p.mu.Unlock()
	if fn != nil {
		fn(st)
	}
	return st
}

func (p *FocusTidePlugin) stopTimerLocked() {
	p.running = false
	if p.stopTicker != nil {
		close(p.stopTicker)
		p.stopTicker = nil
	}
}

func (p *FocusTidePlugin) runTicker(stopCh chan struct{}) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-stopCh:
			return
		case <-ticker.C:
			p.mu.Lock()
			if !p.running {
				p.mu.Unlock()
				return
			}
			if p.remainingSec > 0 {
				p.remainingSec--
			}
			if p.remainingSec <= 0 {
				p.completedRounds++
				if p.rhythmMode == "pomodoro" && p.phase == "focus" {
					p.phase = "break"
					p.totalSec = p.breakMin * 60
					p.remainingSec = p.totalSec
				} else {
					p.stopTimerLocked()
					p.phase = "idle"
					p.totalSec = p.focusMin * 60
					p.remainingSec = p.totalSec
				}
			}
			st := p.statusLocked()
			fn := p.listener
			p.mu.Unlock()
			if fn != nil {
				fn(st)
			}
		}
	}
}

func (p *FocusTidePlugin) Status() FocusTideStatus {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.statusLocked()
}

func (p *FocusTidePlugin) statusLocked() FocusTideStatus {
	return FocusTideStatus{
		Running:         p.running,
		Phase:           p.phase,
		RemainingSec:    p.remainingSec,
		TotalSec:        p.totalSec,
		CompletedRounds: p.completedRounds,
		FocusMinutes:    p.focusMin,
		BreakMinutes:    p.breakMin,
		RhythmMode:      p.rhythmMode,
		AccentColor:     p.accentColor,
		AutoKeepAwake:   p.autoKeepAwake,
	}
}

func (p *FocusTidePlugin) Invoke(method string, _ []byte) ([]byte, error) {
	switch method {
	case "start":
		return json.Marshal(p.Start())
	case "pause":
		return json.Marshal(p.Pause())
	case "reset":
		return json.Marshal(p.Reset())
	case "get_status":
		return json.Marshal(p.Status())
	default:
		return nil, fmt.Errorf("focus-tide: unknown method %q", method)
	}
}

// QuickPastePlugin is an installable official Plugin Store native module managing
// plain-text clipboard sanitization rules and history depth.
type QuickPastePlugin struct {
	mu           sync.Mutex
	cb           plugin.HostCallbacks
	state        plugin.PluginState
	hotkey       string
	historyLimit int
	stripFormat  bool
	pasteMode    string
	ignorePwd    bool
	deduplicate  bool
	sanitizedCnt int
}

func NewQuickPaste(cb plugin.HostCallbacks) *QuickPastePlugin {
	return &QuickPastePlugin{
		cb:           cb,
		state:        plugin.StateLoaded,
		hotkey:       "cmd+shift+v",
		historyLimit: 40,
		stripFormat:  true,
		pasteMode:    "direct",
		ignorePwd:    true,
		deduplicate:  true,
	}
}

func (p *QuickPastePlugin) ID() string                 { return brand.QuickPastePluginID }
func (p *QuickPastePlugin) Track() plugin.RuntimeTrack { return plugin.TrackBuiltin }
func (p *QuickPastePlugin) Resident() bool             { return false }
func (p *QuickPastePlugin) RestartRequired() bool      { return false }

func (p *QuickPastePlugin) Meta() plugin.PluginMeta {
	return plugin.PluginMeta{
		ID:           brand.QuickPastePluginID,
		Name:         "灵感剪贴板",
		Version:      "1.0.0",
		Description:  "纯文本净化与高频片段历史栈",
		Track:        plugin.TrackBuiltin,
		SettingsKind: "store-schema",
		HostCaps:     plugin.DefaultHostCapabilities(),
		Rail: plugin.RailDescriptor{
			ShortLabel: "剪贴板",
			IconName:   "clipboard",
			AccentKey:  "coral",
			StageMode:  "store",
		},
	}
}

func (p *QuickPastePlugin) State() plugin.PluginState {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.state
}

func (p *QuickPastePlugin) Activate() error {
	p.mu.Lock()
	p.state = plugin.StateActive
	p.mu.Unlock()
	return nil
}

func (p *QuickPastePlugin) Deactivate() error {
	p.mu.Lock()
	p.state = plugin.StateDeactivated
	p.mu.Unlock()
	return nil
}

func (p *QuickPastePlugin) Close() error { return p.Deactivate() }

func (p *QuickPastePlugin) ApplyConfig(rawJSON json.RawMessage) error {
	if len(rawJSON) == 0 {
		return nil
	}
	var cfg struct {
		Hotkey             *string  `json:"hotkey"`
		HistoryLimit       *float64 `json:"history_limit"`
		StripFormat        *bool    `json:"strip_format"`
		PasteMode          *string  `json:"paste_mode"`
		IgnorePasswordApps *bool    `json:"ignore_password_apps"`
		Deduplicate        *bool    `json:"deduplicate"`
	}
	if err := json.Unmarshal(rawJSON, &cfg); err != nil {
		return err
	}
	p.mu.Lock()
	if cfg.Hotkey != nil && *cfg.Hotkey != "" {
		p.hotkey = *cfg.Hotkey
	}
	if cfg.HistoryLimit != nil {
		v := int(*cfg.HistoryLimit + 0.5)
		if v < 10 {
			v = 10
		}
		if v > 100 {
			v = 100
		}
		p.historyLimit = v
	}
	if cfg.StripFormat != nil {
		p.stripFormat = *cfg.StripFormat
	}
	if cfg.PasteMode != nil && *cfg.PasteMode != "" {
		p.pasteMode = *cfg.PasteMode
	}
	if cfg.IgnorePasswordApps != nil {
		p.ignorePwd = *cfg.IgnorePasswordApps
	}
	if cfg.Deduplicate != nil {
		p.deduplicate = *cfg.Deduplicate
	}
	p.mu.Unlock()
	return nil
}

func (p *QuickPastePlugin) Invoke(method string, input []byte) ([]byte, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	switch method {
	case "get_status":
		return json.Marshal(map[string]any{
			"active":        p.state == plugin.StateActive,
			"hotkey":        p.hotkey,
			"history_limit": p.historyLimit,
			"strip_format":  p.stripFormat,
			"paste_mode":    p.pasteMode,
			"sanitized":     p.sanitizedCnt,
		})
	case "test_sanitize":
		p.sanitizedCnt++
		cleaned := strings.TrimSpace(strings.ReplaceAll(string(input), "\t", " "))
		return json.Marshal(map[string]any{
			"ok":           true,
			"strip_format": p.stripFormat,
			"output":       cleaned,
		})
	default:
		return nil, fmt.Errorf("quick-paste: unknown method %q", method)
	}
}

// WarmTidePlugin is an installable official Plugin Store native module managing
// circadian color-temperature profiles and smooth transition settings.
type WarmTidePlugin struct {
	mu                sync.Mutex
	cb                plugin.HostCallbacks
	state             plugin.PluginState
	colorTempK        int
	intensityPct      int
	schedule          string
	tintSwatch        string
	pauseInDesignApps bool
	smoothTransition  bool
}

func NewWarmTide(cb plugin.HostCallbacks) *WarmTidePlugin {
	return &WarmTidePlugin{
		cb:                cb,
		state:             plugin.StateLoaded,
		colorTempK:        4200,
		intensityPct:      45,
		schedule:          "sunset",
		tintSwatch:        "#FFB86C",
		pauseInDesignApps: true,
		smoothTransition:  true,
	}
}

func (p *WarmTidePlugin) ID() string                 { return brand.WarmTidePluginID }
func (p *WarmTidePlugin) Track() plugin.RuntimeTrack { return plugin.TrackBuiltin }
func (p *WarmTidePlugin) Resident() bool             { return false }
func (p *WarmTidePlugin) RestartRequired() bool      { return false }

func (p *WarmTidePlugin) Meta() plugin.PluginMeta {
	return plugin.PluginMeta{
		ID:           brand.WarmTidePluginID,
		Name:         "护眼暖潮",
		Version:      "1.0.0",
		Description:  "色温光谱预览与日落柔光护眼",
		Track:        plugin.TrackBuiltin,
		SettingsKind: "store-schema",
		HostCaps:     plugin.DefaultHostCapabilities(),
		Rail: plugin.RailDescriptor{
			ShortLabel: "暖潮",
			IconName:   "sun",
			AccentKey:  "cyan",
			StageMode:  "store",
		},
	}
}

func (p *WarmTidePlugin) State() plugin.PluginState {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.state
}

func (p *WarmTidePlugin) Activate() error {
	p.mu.Lock()
	p.state = plugin.StateActive
	p.mu.Unlock()
	return nil
}

func (p *WarmTidePlugin) Deactivate() error {
	p.mu.Lock()
	p.state = plugin.StateDeactivated
	p.mu.Unlock()
	return nil
}

func (p *WarmTidePlugin) Close() error { return p.Deactivate() }

func (p *WarmTidePlugin) ApplyConfig(rawJSON json.RawMessage) error {
	if len(rawJSON) == 0 {
		return nil
	}
	var cfg struct {
		ColorTempK        *float64 `json:"color_temp_k"`
		IntensityPct      *float64 `json:"intensity_pct"`
		Schedule          *string  `json:"schedule"`
		TintSwatch        *string  `json:"tint_swatch"`
		PauseInDesignApps *bool    `json:"pause_in_design_apps"`
		SmoothTransition  *bool    `json:"smooth_transition"`
	}
	if err := json.Unmarshal(rawJSON, &cfg); err != nil {
		return err
	}
	p.mu.Lock()
	if cfg.ColorTempK != nil {
		v := int(*cfg.ColorTempK + 0.5)
		if v < 2700 {
			v = 2700
		}
		if v > 6500 {
			v = 6500
		}
		p.colorTempK = v
	}
	if cfg.IntensityPct != nil {
		v := int(*cfg.IntensityPct + 0.5)
		if v < 10 {
			v = 10
		}
		if v > 90 {
			v = 90
		}
		p.intensityPct = v
	}
	if cfg.Schedule != nil && *cfg.Schedule != "" {
		p.schedule = *cfg.Schedule
	}
	if cfg.TintSwatch != nil && *cfg.TintSwatch != "" {
		p.tintSwatch = *cfg.TintSwatch
	}
	if cfg.PauseInDesignApps != nil {
		p.pauseInDesignApps = *cfg.PauseInDesignApps
	}
	if cfg.SmoothTransition != nil {
		p.smoothTransition = *cfg.SmoothTransition
	}
	p.mu.Unlock()
	return nil
}

func (p *WarmTidePlugin) Invoke(method string, _ []byte) ([]byte, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	switch method {
	case "get_status":
		return json.Marshal(map[string]any{
			"active":        p.state == plugin.StateActive,
			"color_temp_k":  p.colorTempK,
			"intensity_pct": p.intensityPct,
			"schedule":      p.schedule,
			"tint_swatch":   p.tintSwatch,
		})
	default:
		return nil, fmt.Errorf("warm-tide: unknown method %q", method)
	}
}

// CreateByID constructs an installable official store plugin instance by ID.
func CreateByID(id string, cb plugin.HostCallbacks) plugin.PluginInstance {
	switch id {
	case brand.FocusTidePluginID:
		return NewFocusTide(cb)
	case brand.QuickPastePluginID:
		return NewQuickPaste(cb)
	case brand.WarmTidePluginID:
		return NewWarmTide(cb)
	default:
		return nil
	}
}
