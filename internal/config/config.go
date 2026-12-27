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
	"time"

	"github.com/GrinZero/tuck/internal/brand"
)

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

// SideChordConfig configures plugin #1 (nativeext side-button 3x2 chord engine).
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

// MouseDPIConfig configures plugin #2 (HID++ 2.0 hardware DPI controller).
type MouseDPIConfig struct {
	Enabled           bool           `json:"enabled"`
	AutoApplyOnLaunch bool           `json:"auto_apply_on_launch"`
	PreferredDPI      map[string]int `json:"preferred_dpi,omitempty"`
}

// DefaultMouseDPIConfig returns the safe default DPI plugin configuration:
// enabled for live hardware read/write, with auto-apply on startup OFF by default
// so isolated runs never unexpectedly mutate hardware DPI.
func DefaultMouseDPIConfig() MouseDPIConfig {
	return MouseDPIConfig{
		Enabled:           true,
		AutoApplyOnLaunch: false,
		PreferredDPI:      map[string]int{},
	}
}

// Normalize ensures PreferredDPI is non-nil and removes out-of-range entries.
func (c *MouseDPIConfig) Normalize() {
	if c.PreferredDPI == nil {
		c.PreferredDPI = map[string]int{}
	}
	for k, v := range c.PreferredDPI {
		tk := strings.TrimSpace(k)
		if tk == "" || v < 50 || v > 32000 {
			delete(c.PreferredDPI, k)
			continue
		}
		if tk != k {
			delete(c.PreferredDPI, k)
			c.PreferredDPI[tk] = v
		}
	}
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
	Plugins       map[string]PluginRecord `json:"plugins"`
}

// DefaultAppConfig constructs a ready-to-use default configuration.
func DefaultAppConfig() AppConfig {
	sc := DefaultSideChordConfig()
	rawSC, _ := json.Marshal(sc)
	md := DefaultMouseDPIConfig()
	rawMD, _ := json.Marshal(md)
	return AppConfig{
		SchemaVersion: 1,
		LaunchHidden:  true,
		ShowTrayTitle: true,
		Plugins: map[string]PluginRecord{
			brand.SideChordPluginID: {
				Enabled: sc.Enabled,
				Config:  rawSC,
			},
			brand.MouseDPIPluginID: {
				Enabled: md.Enabled,
				Config:  rawMD,
			},
		},
	}
}

// SideChord extracts and normalizes plugin #1's configuration.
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

// SetSideChord writes plugin #1's configuration back into the generic map.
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

// MouseDPI extracts and normalizes plugin #2's configuration.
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

// SetMouseDPI writes plugin #2's configuration back into the generic map.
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
	if cfg.SchemaVersion == 0 {
		cfg.SchemaVersion = 1
	}
	if cfg.Plugins == nil {
		cfg.Plugins = DefaultAppConfig().Plugins
	}
	// Ensure built-in plugin records are normalized.
	sc := cfg.SideChord()
	cfg.SetSideChord(sc)
	md := cfg.MouseDPI()
	cfg.SetMouseDPI(md)
	return cfg, nil
}

// SaveAtomic writes pretty-printed JSON via temp file + rename.
func SaveAtomic(path string, cfg AppConfig) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("mkdir config dir: %w", err)
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal config: %w", err)
	}
	data = append(data, '\n')
	tmp := fmt.Sprintf("%s.tmp.%d", path, time.Now().UnixNano())
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return fmt.Errorf("write temp config: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("rename config: %w", err)
	}
	return nil
}

// Watcher polls config.json content hash so external edits hot-reload cleanly
// without platform-specific kqueue edge cases on atomic renames.
type Watcher struct {
	path     string
	interval time.Duration
	onChange func(AppConfig)
	onError  func(error)

	mu       sync.Mutex
	lastHash [32]byte
	hasHash  bool
	stopCh   chan struct{}
	doneCh   chan struct{}
}

// NewWatcher creates a hot-reload watcher for path.
func NewWatcher(path string, interval time.Duration, onChange func(AppConfig), onError func(error)) *Watcher {
	if interval <= 0 {
		interval = 400 * time.Millisecond
	}
	w := &Watcher{
		path:     path,
		interval: interval,
		onChange: onChange,
		onError:  onError,
		stopCh:   make(chan struct{}),
		doneCh:   make(chan struct{}),
	}
	if raw, err := os.ReadFile(path); err == nil {
		w.lastHash = sha256.Sum256(raw)
		w.hasHash = true
	}
	return w
}

// MarkSaved records the hash of a host-initiated save so we do not double-reload.
func (w *Watcher) MarkSaved(cfg AppConfig) {
	if w == nil {
		return
	}
	if raw, err := os.ReadFile(w.path); err == nil {
		w.mu.Lock()
		w.lastHash = sha256.Sum256(raw)
		w.hasHash = true
		w.mu.Unlock()
	}
}

// Start begins watching in a background goroutine.
func (w *Watcher) Start() {
	go func() {
		defer close(w.doneCh)
		ticker := time.NewTicker(w.interval)
		defer ticker.Stop()
		for {
			select {
			case <-w.stopCh:
				return
			case <-ticker.C:
				w.checkOnce()
			}
		}
	}()
}

func (w *Watcher) checkOnce() {
	raw, err := os.ReadFile(w.path)
	if err != nil {
		return
	}
	sum := sha256.Sum256(raw)
	w.mu.Lock()
	unchanged := w.hasHash && sum == w.lastHash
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
	<-w.doneCh
}
