package config

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/pocketlake/tuck/internal/brand"
)

var saveTmpSeq atomic.Uint64

// SlotKind represents the four supported mapping behaviors for each of the 6 slots.
type SlotKind string

const (
	SlotKindKey         SlotKind = "key"         // Single key or chord combo (e.g. "return", "f1", "cmd+c")
	SlotKindHold        SlotKind = "hold"        // Hold modifier while button is held (e.g. "hold:fn")
	SlotKindRepeat      SlotKind = "repeat"      // Auto-repeat key while button is held (e.g. "repeat:delete")
	SlotKindPassthrough SlotKind = "passthrough" // Pass through without remapping
)

// SlotSpec is the structured form of a slot expression such as "hold:fn" or "cmd+c".
type SlotSpec struct {
	Kind SlotKind
	Key  string
}

// ParseSlotSpec parses a binding expression into its kind and key target.
func ParseSlotSpec(expr string) SlotSpec {
	trimmed := strings.TrimSpace(expr)
	lower := strings.ToLower(trimmed)
	switch {
	case lower == "" || lower == "passthrough" || lower == "none":
		return SlotSpec{Kind: SlotKindPassthrough}
	case strings.HasPrefix(lower, "hold:"):
		key := strings.TrimSpace(lower[len("hold:"):])
		if key == "" {
			return SlotSpec{Kind: SlotKindPassthrough}
		}
		return SlotSpec{Kind: SlotKindHold, Key: key}
	case strings.HasPrefix(lower, "repeat:"):
		key := strings.TrimSpace(lower[len("repeat:"):])
		if key == "" {
			return SlotSpec{Kind: SlotKindPassthrough}
		}
		return SlotSpec{Kind: SlotKindRepeat, Key: key}
	case strings.HasPrefix(lower, "key:"):
		key := strings.TrimSpace(lower[len("key:"):])
		if key == "" {
			return SlotSpec{Kind: SlotKindPassthrough}
		}
		return SlotSpec{Kind: SlotKindKey, Key: key}
	default:
		return SlotSpec{Kind: SlotKindKey, Key: lower}
	}
}

// FormatSlotSpec converts a SlotSpec back to canonical JSON expression form.
func FormatSlotSpec(spec SlotSpec) string {
	key := strings.ToLower(strings.TrimSpace(spec.Key))
	switch spec.Kind {
	case SlotKindPassthrough:
		return "passthrough"
	case SlotKindHold:
		if key == "" {
			return "passthrough"
		}
		return "hold:" + key
	case SlotKindRepeat:
		if key == "" {
			return "passthrough"
		}
		return "repeat:" + key
	default:
		if key == "" {
			return "passthrough"
		}
		return key
	}
}

// ChordSlots holds the 6 customizable mappings for the 3x2 side-button matrix.
type ChordSlots struct {
	UpTap     string `json:"up_tap"`
	UpHold    string `json:"up_hold"`
	DownTap   string `json:"down_tap"`
	DownHold  string `json:"down_hold"`
	ChordTap  string `json:"chord_tap"`
	ChordHold string `json:"chord_hold"`
}

// DefaultChordSlots returns the proven ERGO M575 3x2 preset.
func DefaultChordSlots() ChordSlots {
	return ChordSlots{
		UpTap:     "return",
		UpHold:    "hold:fn",
		DownTap:   "delete",
		DownHold:  "repeat:delete",
		ChordTap:  "f1",
		ChordHold: "escape",
	}
}

// SideChordConfig configures the side-button 3x2 chord engine plugin.
type SideChordConfig struct {
	Enabled          bool       `json:"enabled"`
	LiveCapture      bool       `json:"live_capture"`
	UpButton         int        `json:"up_button"`
	DownButton       int        `json:"down_button"`
	UpHoldMs         int        `json:"up_hold_ms"`
	DownHoldMs       int        `json:"down_hold_ms"`
	RepeatIntervalMs int        `json:"repeat_interval_ms"`
	ChordHoldMs      int        `json:"chord_hold_ms"`
	Slots            ChordSlots `json:"slots"`
}

// DefaultSideChordConfig returns the safe default configuration:
// plugin enabled, live CGEventTap OFF by default so existing input daemons
// are never preempted unless explicitly enabled by the user.
func DefaultSideChordConfig() SideChordConfig {
	return SideChordConfig{
		Enabled:          true,
		LiveCapture:      false,
		UpButton:         4,
		DownButton:       3,
		UpHoldMs:         190,
		DownHoldMs:       240,
		RepeatIntervalMs: 45, // ~22 chars/sec smooth repeat
		ChordHoldMs:      240,
		Slots:            DefaultChordSlots(),
	}
}

// Normalize clamps out-of-range timing/button values and fills empty slots.
func (c *SideChordConfig) Normalize() {
	if c.UpButton <= 2 {
		c.UpButton = 4
	}
	if c.DownButton <= 2 {
		c.DownButton = 3
	}
	if c.UpButton == c.DownButton {
		c.UpButton = 4
		c.DownButton = 3
	}
	if c.UpHoldMs < 80 {
		c.UpHoldMs = 80
	}
	if c.UpHoldMs > 1500 {
		c.UpHoldMs = 1500
	}
	if c.DownHoldMs < 100 {
		c.DownHoldMs = 100
	}
	if c.DownHoldMs > 1500 {
		c.DownHoldMs = 1500
	}
	if c.RepeatIntervalMs < 20 {
		c.RepeatIntervalMs = 20
	}
	if c.RepeatIntervalMs > 500 {
		c.RepeatIntervalMs = 500
	}
	if c.ChordHoldMs < 120 {
		c.ChordHoldMs = 120
	}
	if c.ChordHoldMs > 1500 {
		c.ChordHoldMs = 1500
	}
	def := DefaultChordSlots()
	if strings.TrimSpace(c.Slots.UpTap) == "" {
		c.Slots.UpTap = def.UpTap
	}
	if strings.TrimSpace(c.Slots.UpHold) == "" {
		c.Slots.UpHold = def.UpHold
	}
	if strings.TrimSpace(c.Slots.DownTap) == "" {
		c.Slots.DownTap = def.DownTap
	}
	if strings.TrimSpace(c.Slots.DownHold) == "" {
		c.Slots.DownHold = def.DownHold
	}
	if strings.TrimSpace(c.Slots.ChordTap) == "" {
		c.Slots.ChordTap = def.ChordTap
	}
	if strings.TrimSpace(c.Slots.ChordHold) == "" {
		c.Slots.ChordHold = def.ChordHold
	}
}

// MenuBarConfig configures the macOS top menu bar organizer plugin.
type MenuBarConfig struct {
	Enabled             bool     `json:"enabled"`
	Collapsed           bool     `json:"collapsed"`
	ExpandMode          string   `json:"expand_mode"`           // "tuck_bar" (floating Tuck Bar) or "inline" (original menu bar expand)
	ExpandTrigger       string   `json:"expand_trigger"`        // "click", "hover", "scroll"
	HoverDelayMs        int      `json:"hover_delay_ms"`        // delay before hover opens/expands (100..1200ms)
	AutoCollapse        bool     `json:"auto_collapse"`         // auto re-collapse after mouse leaves bar
	AutoCollapseSec     int      `json:"auto_collapse_sec"`     // 3, 5, 10, 15
	SeparatorStyle      string   `json:"separator_style"`       // "chevron", "dots", "whale"
	AlwaysHiddenEnabled bool     `json:"always_hidden_enabled"` // enables 3rd section ("始终隐藏")
	AlwaysVisible       []string `json:"always_visible"`
	HiddenItems         []string `json:"hidden_items"`
	AlwaysHiddenItems   []string `json:"always_hidden_items"`
}

// DefaultMenuBarConfig returns sensible defaults for top menu bar organization.
// Preference lists start empty and are never used to fabricate fake live icons.
func DefaultMenuBarConfig() MenuBarConfig {
	return MenuBarConfig{
		Enabled:             true,
		Collapsed:           true,
		ExpandMode:          "tuck_bar",
		ExpandTrigger:       "click",
		HoverDelayMs:        250,
		AutoCollapse:        true,
		AutoCollapseSec:     5,
		SeparatorStyle:      "chevron",
		AlwaysHiddenEnabled: true,
		AlwaysVisible:       []string{},
		HiddenItems:         []string{},
		AlwaysHiddenItems:   []string{},
	}
}

// Normalize ensures MenuBarConfig fields hold valid values without injecting fake sample icons.
func (c *MenuBarConfig) Normalize() {
	switch c.ExpandMode {
	case "tuck_bar", "inline":
	default:
		c.ExpandMode = "tuck_bar"
	}
	switch c.ExpandTrigger {
	case "click", "hover", "scroll":
	default:
		c.ExpandTrigger = "click"
	}
	if c.HoverDelayMs < 100 {
		c.HoverDelayMs = 250
	}
	if c.HoverDelayMs > 1200 {
		c.HoverDelayMs = 1200
	}
	if c.AutoCollapseSec < 2 {
		c.AutoCollapseSec = 5
	}
	if c.AutoCollapseSec > 60 {
		c.AutoCollapseSec = 60
	}
	switch c.SeparatorStyle {
	case "chevron", "dots", "whale":
	default:
		c.SeparatorStyle = "chevron"
	}
	seen := make(map[string]struct{})
	dedupe := func(in []string) []string {
		out := make([]string, 0, len(in))
		for _, raw := range in {
			item := strings.TrimSpace(raw)
			if item == "" {
				continue
			}
			if _, dup := seen[item]; dup {
				continue
			}
			seen[item] = struct{}{}
			out = append(out, item)
		}
		return out
	}
	c.AlwaysVisible = dedupe(c.AlwaysVisible)
	c.HiddenItems = dedupe(c.HiddenItems)
	c.AlwaysHiddenItems = dedupe(c.AlwaysHiddenItems)
}

// CaptureConfig configures the lightweight screenshot, annotation & pin plugin.
type CaptureConfig struct {
	Enabled          bool   `json:"enabled"`
	RegionHotkey     string `json:"region_hotkey"` // default: "f1"
	PinHotkey        string `json:"pin_hotkey"`    // default: "f3"
	TogglePinsHotkey string `json:"toggle_pins_hotkey"`
	DefaultTool      string `json:"default_tool"` // rect, ellipse, arrow, pen, mosaic, text, number
	DefaultColor     string `json:"default_color"`
	DefaultStroke    int    `json:"default_stroke"` // 0=thin(2pt), 1=medium(3.5pt), 2=thick(5.5pt)
	SaveDir          string `json:"save_dir"`
	SaveFormat       string `json:"save_format"` // "png", "jpg"
	AutoWindowSnap   bool   `json:"auto_window_snap"`
}

// DefaultCaptureConfig returns defaults for the capture & pin plugin.
func DefaultCaptureConfig() CaptureConfig {
	return CaptureConfig{
		Enabled:          true,
		RegionHotkey:     "f1",
		PinHotkey:        "f3",
		TogglePinsHotkey: "cmd+shift+h",
		DefaultTool:      "arrow",
		DefaultColor:     "#FF5C72",
		DefaultStroke:    1,
		SaveDir:          brand.DefaultScreenshotsDir(),
		SaveFormat:       "png",
		AutoWindowSnap:   true,
	}
}

// NormalizeHotkey canonicalizes a shortcut expression for nsgo global hotkey registration.
// Specifically, "opt" and "option" are mapped to "alt" because nsgo v0.7.0 NormalizeKey
// drops unrecognized "opt" modifiers.
func NormalizeHotkey(expr string) string {
	raw := strings.TrimSpace(expr)
	if raw == "" {
		return ""
	}
	parts := strings.Split(raw, "+")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		tok := strings.ToLower(strings.TrimSpace(p))
		if tok == "" {
			continue
		}
		switch tok {
		case "opt", "option":
			tok = "alt"
		case "command":
			tok = "cmd"
		case "control":
			tok = "ctrl"
		}
		out = append(out, tok)
	}
	return strings.Join(out, "+")
}

// Normalize clamps and validates CaptureConfig fields.
func (c *CaptureConfig) Normalize() {
	c.RegionHotkey = NormalizeHotkey(c.RegionHotkey)
	if c.RegionHotkey == "" {
		c.RegionHotkey = "f1"
	}
	c.PinHotkey = NormalizeHotkey(c.PinHotkey)
	if c.PinHotkey == "" {
		c.PinHotkey = "f3"
	}
	c.TogglePinsHotkey = NormalizeHotkey(c.TogglePinsHotkey)
	if c.TogglePinsHotkey == "" {
		c.TogglePinsHotkey = "cmd+shift+h"
	}
	switch c.DefaultTool {
	case "rect", "ellipse", "arrow", "pen", "mosaic", "text", "number":
	default:
		c.DefaultTool = "arrow"
	}
	if strings.TrimSpace(c.DefaultColor) == "" {
		c.DefaultColor = "#FF5C72"
	}
	if c.DefaultStroke < 0 || c.DefaultStroke > 2 {
		c.DefaultStroke = 1
	}
	if strings.TrimSpace(c.SaveDir) == "" {
		c.SaveDir = brand.DefaultScreenshotsDir()
	}
	switch strings.ToLower(strings.TrimSpace(c.SaveFormat)) {
	case "jpg", "jpeg":
		c.SaveFormat = "jpg"
	default:
		c.SaveFormat = "png"
	}
}

// KeepAwakeConfig configures the IOKit power-assertion KeepAwake plugin.
type KeepAwakeConfig struct {
	Enabled             bool   `json:"enabled"`
	DefaultDurationMin  int    `json:"default_duration_min"` // 0 means indefinite (∞), otherwise 15/30/60/120/300
	LowBatteryDisable   bool   `json:"low_battery_disable"`
	LowBatteryThreshold int    `json:"low_battery_threshold"` // 10, 15, 20, 30
	AllowDisplaySleep   bool   `json:"allow_display_sleep"`   // true => PreventUserIdleSystemSleep only
	AutoEnableOnAC      bool   `json:"auto_enable_on_ac"`     // auto activate when AC power connected
	LidClosePolicy      string `json:"lid_close_policy"`      // "system_default", "ac_only", "keep_background"
}

// DefaultKeepAwakeConfig returns safe defaults (starts inactive so it never conflicts with external KeepAwake apps).
func DefaultKeepAwakeConfig() KeepAwakeConfig {
	return KeepAwakeConfig{
		Enabled:             false,
		DefaultDurationMin:  60,
		LowBatteryDisable:   true,
		LowBatteryThreshold: 20,
		AllowDisplaySleep:   false,
		AutoEnableOnAC:      false,
		LidClosePolicy:      "system_default",
	}
}

// Normalize clamps KeepAwakeConfig fields.
func (c *KeepAwakeConfig) Normalize() {
	if c.DefaultDurationMin < 0 {
		c.DefaultDurationMin = 60
	}
	if c.LowBatteryThreshold < 5 {
		c.LowBatteryThreshold = 20
	}
	if c.LowBatteryThreshold > 50 {
		c.LowBatteryThreshold = 50
	}
	switch c.LidClosePolicy {
	case "system_default", "ac_only", "keep_background":
	default:
		c.LidClosePolicy = "system_default"
	}
}

// MouseDPIConfig configures the HID++ 2.0 hardware DPI controller plugin.
type MouseDPIConfig struct {
	Enabled                bool           `json:"enabled"`
	AutoApplyOnLaunch      bool           `json:"auto_apply_on_launch"`
	AutoRestoreOnReconnect bool           `json:"auto_restore_on_reconnect"`
	PreferredDPI           map[string]int `json:"preferred_dpi,omitempty"`
}

// DefaultMouseDPIConfig returns the safe default DPI plugin configuration:
// enabled for live hardware read/write, with auto-apply on launch and
// auto-restore on Bluetooth/HID reconnect enabled by default.
// Because PreferredDPI starts empty, fresh or isolated runs never write to
// hardware DPI until the user explicitly sets and confirms a target DPI.
func DefaultMouseDPIConfig() MouseDPIConfig {
	return MouseDPIConfig{
		Enabled:                true,
		AutoApplyOnLaunch:      true,
		AutoRestoreOnReconnect: true,
		PreferredDPI:           map[string]int{},
	}
}

// PreferredDPIFor returns the saved target DPI for a device, preferring exact
// deviceKey match and falling back to modelKey (VID:PID).
func (c MouseDPIConfig) PreferredDPIFor(deviceKey, modelKey string) (int, bool) {
	if len(c.PreferredDPI) == 0 {
		return 0, false
	}
	if dk := strings.TrimSpace(deviceKey); dk != "" {
		if v := c.PreferredDPI[dk]; v >= 50 && v <= 32000 {
			return v, true
		}
	}
	if mk := strings.TrimSpace(modelKey); mk != "" {
		if v := c.PreferredDPI[mk]; v >= 50 && v <= 32000 {
			return v, true
		}
	}
	return 0, false
}

// SetPreferredDPI records a verified target DPI for deviceKey (and modelKey fallback).
func (c *MouseDPIConfig) SetPreferredDPI(deviceKey, modelKey string, dpi int) {
	if dpi < 50 || dpi > 32000 {
		return
	}
	if c.PreferredDPI == nil {
		c.PreferredDPI = map[string]int{}
	}
	if dk := strings.TrimSpace(deviceKey); dk != "" {
		c.PreferredDPI[dk] = dpi
	}
	if mk := strings.TrimSpace(modelKey); mk != "" {
		c.PreferredDPI[mk] = dpi
	}
}

// Normalize ensures PreferredDPI is non-nil and removes out-of-range entries.
func (c *MouseDPIConfig) Normalize() {
	if c.PreferredDPI == nil {
		c.PreferredDPI = map[string]int{}
		return
	}
	cleaned := make(map[string]int, len(c.PreferredDPI))
	// Pass 1: preserve already-canonical keys first.
	for k, v := range c.PreferredDPI {
		tk := strings.TrimSpace(k)
		if tk == "" || v < 50 || v > 32000 {
			continue
		}
		if tk == k {
			cleaned[tk] = v
		}
	}
	// Pass 2: trim padded keys without clobbering canonical keys.
	for k, v := range c.PreferredDPI {
		tk := strings.TrimSpace(k)
		if tk == "" || v < 50 || v > 32000 || tk == k {
			continue
		}
		if _, exists := cleaned[tk]; !exists {
			cleaned[tk] = v
		}
	}
	c.PreferredDPI = cleaned
}

// PluginRecord stores generic per-plugin enablement and raw JSON config.
type PluginRecord struct {
	Enabled bool            `json:"enabled"`
	Config  json.RawMessage `json:"config,omitempty"`
}

// AppConfig is the top-level persisted JSON configuration file.
type AppConfig struct {
	SchemaVersion int                     `json:"schema_version"`
	LaunchHidden  bool                    `json:"launch_hidden"`
	ShowTrayTitle bool                    `json:"show_tray_title"`
	RescueHotkey  string                  `json:"rescue_hotkey,omitempty"`
	Plugins       map[string]PluginRecord `json:"plugins"`
}

// Normalize clamps top-level app preferences.
func (a *AppConfig) Normalize() {
	a.RescueHotkey = NormalizeHotkey(a.RescueHotkey)
	if a.RescueHotkey == "" {
		a.RescueHotkey = brand.DefaultRescueHotkey
	}
}

// DefaultAppConfig constructs a ready-to-use default v3 configuration with all built-in plugins.
func DefaultAppConfig() AppConfig {
	cfg := AppConfig{
		SchemaVersion: 3,
		LaunchHidden:  true,
		ShowTrayTitle: true,
		RescueHotkey:  brand.DefaultRescueHotkey,
		Plugins:       make(map[string]PluginRecord),
	}
	cfg.SetMenuBar(DefaultMenuBarConfig())
	cfg.SetCapture(DefaultCaptureConfig())
	cfg.SetKeepAwake(DefaultKeepAwakeConfig())
	cfg.SetSideChord(DefaultSideChordConfig())
	cfg.SetMouseDPI(DefaultMouseDPIConfig())
	return cfg
}

// SideChord extracts and normalizes the side-chord plugin's configuration.
func (a *AppConfig) SideChord() SideChordConfig {
	sc := DefaultSideChordConfig()
	if a == nil || a.Plugins == nil {
		return sc
	}
	rec, ok := a.Plugins[brand.SideChordPluginID]
	if !ok {
		return sc
	}
	if len(rec.Config) > 0 {
		_ = json.Unmarshal(rec.Config, &sc)
	}
	sc.Enabled = rec.Enabled
	sc.Normalize()
	return sc
}

// SetSideChord writes the side-chord plugin's configuration back into the generic map.
func (a *AppConfig) SetSideChord(sc SideChordConfig) {
	sc.Normalize()
	if a.Plugins == nil {
		a.Plugins = make(map[string]PluginRecord)
	}
	raw, _ := json.Marshal(sc)
	a.Plugins[brand.SideChordPluginID] = PluginRecord{
		Enabled: sc.Enabled,
		Config:  raw,
	}
}

// MenuBar extracts and normalizes the menu bar organizer plugin's configuration.
func (a *AppConfig) MenuBar() MenuBarConfig {
	mc := DefaultMenuBarConfig()
	if a == nil || a.Plugins == nil {
		return mc
	}
	rec, ok := a.Plugins[brand.MenuBarPluginID]
	if !ok {
		return mc
	}
	if len(rec.Config) > 0 {
		_ = json.Unmarshal(rec.Config, &mc)
		// Backward-compatibility: accept legacy "hidden_apps" alias alongside "hidden_items".
		var legacy struct {
			HiddenApps []string `json:"hidden_apps"`
		}
		if err := json.Unmarshal(rec.Config, &legacy); err == nil && len(legacy.HiddenApps) > 0 {
			mc.HiddenItems = append(mc.HiddenItems, legacy.HiddenApps...)
		}
	}
	mc.Enabled = rec.Enabled
	mc.Normalize()
	return mc
}

// SetMenuBar writes the menu bar organizer configuration back into the map.
func (a *AppConfig) SetMenuBar(mc MenuBarConfig) {
	mc.Normalize()
	if a.Plugins == nil {
		a.Plugins = make(map[string]PluginRecord)
	}
	raw, _ := json.Marshal(mc)
	a.Plugins[brand.MenuBarPluginID] = PluginRecord{
		Enabled: mc.Enabled,
		Config:  raw,
	}
}

// Capture extracts and normalizes the screenshot & pin plugin's configuration.
func (a *AppConfig) Capture() CaptureConfig {
	cc := DefaultCaptureConfig()
	if a == nil || a.Plugins == nil {
		return cc
	}
	rec, ok := a.Plugins[brand.CapturePluginID]
	if !ok {
		return cc
	}
	if len(rec.Config) > 0 {
		_ = json.Unmarshal(rec.Config, &cc)
	}
	cc.Enabled = rec.Enabled
	cc.Normalize()
	return cc
}

// SetCapture writes the screenshot & pin configuration back into the map.
func (a *AppConfig) SetCapture(cc CaptureConfig) {
	cc.Normalize()
	if a.Plugins == nil {
		a.Plugins = make(map[string]PluginRecord)
	}
	raw, _ := json.Marshal(cc)
	a.Plugins[brand.CapturePluginID] = PluginRecord{
		Enabled: cc.Enabled,
		Config:  raw,
	}
}

// KeepAwake extracts and normalizes the KeepAwake plugin's configuration.
func (a *AppConfig) KeepAwake() KeepAwakeConfig {
	kc := DefaultKeepAwakeConfig()
	if a == nil || a.Plugins == nil {
		return kc
	}
	rec, ok := a.Plugins[brand.KeepAwakePluginID]
	if !ok {
		return kc
	}
	if len(rec.Config) > 0 {
		_ = json.Unmarshal(rec.Config, &kc)
	}
	kc.Enabled = rec.Enabled
	kc.Normalize()
	return kc
}

// SetKeepAwake writes the KeepAwake configuration back into the map.
func (a *AppConfig) SetKeepAwake(kc KeepAwakeConfig) {
	kc.Normalize()
	if a.Plugins == nil {
		a.Plugins = make(map[string]PluginRecord)
	}
	raw, _ := json.Marshal(kc)
	a.Plugins[brand.KeepAwakePluginID] = PluginRecord{
		Enabled: kc.Enabled,
		Config:  raw,
	}
}

// MouseDPI extracts and normalizes the mouse-dpi plugin's configuration.
func (a *AppConfig) MouseDPI() MouseDPIConfig {
	md := DefaultMouseDPIConfig()
	if a == nil || a.Plugins == nil {
		return md
	}
	rec, ok := a.Plugins[brand.MouseDPIPluginID]
	if !ok {
		return md
	}
	if len(rec.Config) > 0 {
		_ = json.Unmarshal(rec.Config, &md)
	}
	md.Enabled = rec.Enabled
	md.Normalize()
	return md
}

// SetMouseDPI writes the mouse-dpi plugin's configuration back into the generic map.
func (a *AppConfig) SetMouseDPI(md MouseDPIConfig) {
	md.Normalize()
	if a.Plugins == nil {
		a.Plugins = make(map[string]PluginRecord)
	}
	raw, _ := json.Marshal(md)
	a.Plugins[brand.MouseDPIPluginID] = PluginRecord{
		Enabled: md.Enabled,
		Config:  raw,
	}
}

// EnsureAndLoad reads config from path, creating defaults if missing.
func EnsureAndLoad(path string) (AppConfig, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			cfg := DefaultAppConfig()
			if saveErr := SaveAtomic(path, cfg); saveErr != nil {
				return cfg, saveErr
			}
			return cfg, nil
		}
		return DefaultAppConfig(), fmt.Errorf("read config %s: %w", path, err)
	}
	var cfg AppConfig
	if err := json.Unmarshal(data, &cfg); err != nil {
		return DefaultAppConfig(), fmt.Errorf("parse config %s: %w", path, err)
	}
	migratedFromV2 := cfg.SchemaVersion < 3
	if cfg.SchemaVersion < 3 {
		cfg.SchemaVersion = 3
	}
	cfg.Normalize()
	if cfg.Plugins == nil {
		cfg.Plugins = make(map[string]PluginRecord)
	}
	migrateBuiltInPluginKeys(cfg.Plugins)
	// Ensure all built-in plugin records are normalized & present.
	cfg.SetMenuBar(cfg.MenuBar())
	cc := cfg.Capture()
	if migratedFromV2 {
		// Upgrade untouched pre-v3 capture default hotkeys to F1 (Region) / F3 (Pin).
		if strings.EqualFold(cc.RegionHotkey, "cmd+shift+a") {
			cc.RegionHotkey = "f1"
		}
		if strings.EqualFold(cc.PinHotkey, "cmd+shift+p") {
			cc.PinHotkey = "f3"
		}
	}
	cfg.SetCapture(cc)
	cfg.SetKeepAwake(cfg.KeepAwake())
	cfg.SetSideChord(cfg.SideChord())
	cfg.SetMouseDPI(cfg.MouseDPI())
	return cfg, nil
}

// migrateBuiltInPluginKeys re-keys built-in plugin entries saved under an older
// reverse-DNS org prefix (e.g. "<old-org>.tuck.<plugin>") to the current brand IDs.
func migrateBuiltInPluginKeys(plugins map[string]PluginRecord) {
	if len(plugins) == 0 {
		return
	}
	builtIns := []struct {
		suffix string
		target string
	}{
		{".tuck.menubar", brand.MenuBarPluginID},
		{".tuck.capture", brand.CapturePluginID},
		{".tuck.keepawake", brand.KeepAwakePluginID},
		{".tuck.side-chord", brand.SideChordPluginID},
		{".tuck.mouse-dpi", brand.MouseDPIPluginID},
	}
	for _, b := range builtIns {
		for k, rec := range plugins {
			if k == b.target || !strings.HasSuffix(k, b.suffix) {
				continue
			}
			if _, exists := plugins[b.target]; !exists {
				plugins[b.target] = rec
			}
			delete(plugins, k)
		}
	}
}

// Clone returns a deep copy of AppConfig with an isolated Plugins map and config byte slices
// so async disk persistence can never race with concurrent UI mutations on c.appCfg.Plugins.
func (c AppConfig) Clone() AppConfig {
	out := c
	if c.Plugins != nil {
		out.Plugins = make(map[string]PluginRecord, len(c.Plugins))
		for k, rec := range c.Plugins {
			var rawCopy json.RawMessage
			if rec.Config != nil {
				rawCopy = make(json.RawMessage, len(rec.Config))
				copy(rawCopy, rec.Config)
			}
			out.Plugins[k] = PluginRecord{
				Enabled: rec.Enabled,
				Config:  rawCopy,
			}
		}
	}
	return out
}

// MarshalAtomic encodes cfg into the exact canonical pretty-printed bytes written by SaveAtomic.
func MarshalAtomic(cfg AppConfig) ([]byte, error) {
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("marshal config: %w", err)
	}
	return append(data, '\n'), nil
}

// SaveAtomicBytes writes pre-serialized config bytes via temp file + atomic rename.
func SaveAtomicBytes(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("mkdir config dir: %w", err)
	}
	tmp := fmt.Sprintf("%s.tmp.%d.%d", path, time.Now().UnixNano(), saveTmpSeq.Add(1))
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return fmt.Errorf("write temp config: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("rename config: %w", err)
	}
	return nil
}

// SaveAtomic writes pretty-printed JSON via temp file + rename.
func SaveAtomic(path string, cfg AppConfig) error {
	data, err := MarshalAtomic(cfg)
	if err != nil {
		return err
	}
	return SaveAtomicBytes(path, data)
}

// SaveAtomicAndMark serializes cfg once, writes it atomically to path, and marks watcher
// with the exact written bytes (zero duplicate serialization, zero shared-map iteration race).
func SaveAtomicAndMark(path string, cfg AppConfig, w *Watcher) error {
	data, err := MarshalAtomic(cfg)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("mkdir config dir: %w", err)
	}
	tmp := fmt.Sprintf("%s.tmp.%d.%d", path, time.Now().UnixNano(), saveTmpSeq.Add(1))
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return fmt.Errorf("write temp config: %w", err)
	}
	// Record the exact payload hash before atomic rename so kqueue wakeups immediately recognize
	// this host-initiated save without racing MarkSaved.
	if w != nil {
		w.MarkSavedBytes(data)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		if w != nil {
			w.resyncFromDisk()
		}
		return fmt.Errorf("rename config: %w", err)
	}
	if w != nil {
		w.recordStatFromDisk()
	}
	return nil
}

// Watcher observes config.json changes using OS file-system events (kqueue on macOS)
// with SHA-256 deduplication so external edits hot-reload in ~milliseconds with zero idle disk I/O.
type Watcher struct {
	path     string
	interval time.Duration
	onChange func(AppConfig)
	onError  func(error)

	mu          sync.Mutex
	lastHash    [32]byte
	hasHash     bool
	recentSaved map[[32]byte]time.Time
	lastSize    int64
	lastMtime   int64
	hasStat     bool
	stopCh      chan struct{}
	doneCh      chan struct{}
	wakeFn      func()
}

// NewWatcher creates a hot-reload watcher for path.
func NewWatcher(path string, interval time.Duration, onChange func(AppConfig), onError func(error)) *Watcher {
	if interval <= 0 {
		interval = 400 * time.Millisecond
	}
	w := &Watcher{
		path:        path,
		interval:    interval,
		onChange:    onChange,
		onError:     onError,
		recentSaved: make(map[[32]byte]time.Time),
		stopCh:      make(chan struct{}),
		doneCh:      make(chan struct{}),
	}
	if info, err := os.Stat(path); err == nil {
		w.lastSize = info.Size()
		w.lastMtime = info.ModTime().UnixNano()
		w.hasStat = true
	}
	if raw, err := os.ReadFile(path); err == nil {
		w.lastHash = sha256.Sum256(raw)
		w.hasHash = true
	}
	return w
}

const recentSavedSelfSaveTTL = 2 * time.Second

// MarkSavedBytes records the hash of exact host-serialized bytes without re-marshaling or disk reads.
func (w *Watcher) MarkSavedBytes(raw []byte) {
	if w == nil || len(raw) == 0 {
		return
	}
	sum := sha256.Sum256(raw)
	now := time.Now()
	w.mu.Lock()
	w.lastHash = sum
	w.hasHash = true
	if w.recentSaved == nil {
		w.recentSaved = make(map[[32]byte]time.Time)
	}
	for k, ts := range w.recentSaved {
		if now.Sub(ts) > recentSavedSelfSaveTTL {
			delete(w.recentSaved, k)
		}
	}
	w.recentSaved[sum] = now
	w.mu.Unlock()
}

func (w *Watcher) recordStatFromDisk() {
	if w == nil {
		return
	}
	if info, err := os.Stat(w.path); err == nil {
		w.mu.Lock()
		w.lastSize = info.Size()
		w.lastMtime = info.ModTime().UnixNano()
		w.hasStat = true
		w.mu.Unlock()
	}
}

func (w *Watcher) resyncFromDisk() {
	if w == nil {
		return
	}
	if raw, err := os.ReadFile(w.path); err == nil {
		sum := sha256.Sum256(raw)
		w.mu.Lock()
		w.lastHash = sum
		w.hasHash = true
		w.mu.Unlock()
		w.recordStatFromDisk()
	}
}

// MarkSaved records the hash of a host-initiated save so we do not double-reload.
// Prefer SaveAtomicAndMark when persisting from concurrent callers to avoid re-marshaling.
func (w *Watcher) MarkSaved(cfg AppConfig) {
	if w == nil {
		return
	}
	if data, err := MarshalAtomic(cfg); err == nil {
		w.MarkSavedBytes(data)
		w.recordStatFromDisk()
		return
	}
	w.resyncFromDisk()
}

// Start begins watching in a background goroutine.
func (w *Watcher) Start() {
	go func() {
		defer close(w.doneCh)
		w.watchLoop()
	}()
}

func (w *Watcher) watchLoopPoll() {
	ticker := time.NewTicker(w.interval)
	defer ticker.Stop()
	for {
		select {
		case <-w.stopCh:
			return
		case <-ticker.C:
			w.checkOnce(false)
		}
	}
}

func (w *Watcher) checkOnce(forceRead bool) {
	info, err := os.Stat(w.path)
	if err != nil {
		return
	}
	size := info.Size()
	mtime := info.ModTime().UnixNano()
	if !forceRead {
		w.mu.Lock()
		sameStat := w.hasStat && size == w.lastSize && mtime == w.lastMtime
		w.mu.Unlock()
		if sameStat {
			return
		}
	}
	raw, err := os.ReadFile(w.path)
	if err != nil {
		return
	}
	sum := sha256.Sum256(raw)
	now := time.Now()
	w.mu.Lock()
	unchanged := w.hasHash && sum == w.lastHash
	if !unchanged && len(w.recentSaved) > 0 {
		if ts, ok := w.recentSaved[sum]; ok && now.Sub(ts) <= recentSavedSelfSaveTTL {
			unchanged = true
		}
	}
	w.lastSize = size
	w.lastMtime = mtime
	w.hasStat = true
	if !unchanged {
		w.lastHash = sum
		w.hasHash = true
	}
	w.mu.Unlock()
	if unchanged {
		return
	}
	cfg, err := EnsureAndLoad(w.path)
	if err != nil {
		if w.onError != nil {
			w.onError(err)
		}
		return
	}
	if w.onChange != nil {
		w.onChange(cfg)
	}
}

// Stop terminates the background watcher.
func (w *Watcher) Stop() {
	if w == nil {
		return
	}
	select {
	case <-w.stopCh:
	default:
		close(w.stopCh)
	}
	w.mu.Lock()
	wake := w.wakeFn
	w.mu.Unlock()
	if wake != nil {
		wake()
	}
	<-w.doneCh
}
