package capture

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/pocketlake/tuck/internal/brand"
	"github.com/pocketlake/tuck/internal/config"
	"github.com/pocketlake/tuck/internal/plugin"
)

// WindowBounds describes an on-screen macOS window rectangle used for auto-snapping.
type WindowBounds struct {
	Owner  string `json:"owner"`
	Title  string `json:"title"`
	X      int    `json:"x"`
	Y      int    `json:"y"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
}

// PinItem represents one floating screenshot pinned on top of the desktop.
type PinItem struct {
	ID         string    `json:"id"`
	Title      string    `json:"title"`
	Width      int       `json:"width"`      // logical width in points
	Height     int       `json:"height"`     // logical height in points
	PixelW     int       `json:"pixel_w"`    // backing pixel width
	PixelH     int       `json:"pixel_h"`    // backing pixel height
	ScreenX    float64   `json:"screen_x"`   // initial AppKit screen origin X (when HasOrigin)
	ScreenY    float64   `json:"screen_y"`   // initial AppKit screen origin Y (when HasOrigin)
	HasOrigin  bool      `json:"has_origin"` // true when pinned directly from screen selection
	ScalePct   int       `json:"scale_pct"`  // 25 .. 400
	OpacityPct int       `json:"opacity_pct"` // 20 .. 100
	Visible    bool      `json:"visible"`
	CreatedAt  time.Time `json:"created_at"`
	PNGData    []byte    `json:"-"`
}

// Status is the UI-facing runtime snapshot of the Capture & Pin plugin.
type Status struct {
	Enabled             bool      `json:"enabled"`
	ScreenCaptureAccess bool      `json:"screen_capture_access"`
	PinsHidden          bool      `json:"pins_hidden"`
	Pins                []PinItem `json:"pins"`
	LastSavedPath       string    `json:"last_saved_path,omitempty"`
	LastNotice          string    `json:"last_notice,omitempty"`
}

// Plugin implements Tuck's lightweight screenshot, annotation HUD, and desktop Pin engine.
type Plugin struct {
	callbacks plugin.HostCallbacks

	mu            sync.Mutex
	state         plugin.PluginState
	cfg           config.CaptureConfig
	pins          []PinItem
	pinsHidden    bool
	nextPinSeq    int
	lastSavedPath     string
	lastNotice        string
	onChange          func(Status)
	screenCapCached   bool
	screenCapValid    bool
	screenCapCachedAt time.Time
}

// Meta returns declarative metadata for the Capture & Pin plugin.
func Meta() plugin.PluginMeta {
	return plugin.PluginMeta{
		ID:           brand.CapturePluginID,
		Name:         "轻量截图与贴图",
		Version:      brand.Version,
		Description:  "轻量极速框选、窗口自动吸附、7 种标注工具、一键复制保存，或直接钉在桌面对照参考。",
		Track:        plugin.TrackBuiltin,
		SettingsKind: "capture",
		Capabilities: []string{"ScreenCaptureKit", "CGWindowList", "annotations", "floating-pin", "clipboard"},
		HostCaps:     plugin.DefaultHostCapabilities(),
		Rail: plugin.RailDescriptor{
			ShortLabel: "截图",
			IconName:   "scan",
			AccentKey:  "cyan",
			StageMode:  "capture",
		},
	}
}

// New constructs a Capture & Pin plugin instance.
func New(callbacks plugin.HostCallbacks) *Plugin {
	return &Plugin{
		callbacks:  callbacks,
		state:      plugin.StateLoaded,
		cfg:        config.DefaultCaptureConfig(),
		nextPinSeq: 1,
	}
}

// SetStatusListener registers a reactive callback for UI updates when pins change.
func (p *Plugin) SetStatusListener(fn func(Status)) {
	p.mu.Lock()
	p.onChange = fn
	p.mu.Unlock()
}

func (p *Plugin) ID() string                 { return brand.CapturePluginID }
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
	p.mu.Unlock()
	return nil
}

func (p *Plugin) Deactivate() error {
	p.mu.Lock()
	p.state = plugin.StateDeactivated
	p.cfg.Enabled = false
	p.mu.Unlock()
	return nil
}

func (p *Plugin) ApplyConfig(rawJSON json.RawMessage) error {
	if len(rawJSON) == 0 {
		return nil
	}
	var next config.CaptureConfig
	if err := json.Unmarshal(rawJSON, &next); err != nil {
		return err
	}
	next.Normalize()
	p.mu.Lock()
	p.cfg = next
	p.mu.Unlock()
	return nil
}

func (p *Plugin) Invoke(method string, _ []byte) ([]byte, error) {
	switch method {
	case "get_status":
		return json.Marshal(p.Status())
	case "list_windows":
		return json.Marshal(ListSnapWindows())
	case "toggle_all_pins":
		p.ToggleAllPinsVisibility()
		return json.Marshal(p.Status())
	default:
		return json.Marshal(p.Status())
	}
}

func (p *Plugin) Close() error {
	return p.Deactivate()
}

func (p *Plugin) notify() {
	p.mu.Lock()
	fn := p.onChange
	p.mu.Unlock()
	if fn != nil {
		defer func() {
			if r := recover(); r != nil {
				fmt.Fprintf(os.Stderr, "[tuck] capture status listener recovered panic: %v\n", r)
			}
		}()
		fn(p.Status())
	}
}

// SetScreenCaptureAccess updates the cached Screen Recording TCC status immediately
// (called by the host controller when permissions change so Status() stays instant and lock-free).
func (p *Plugin) SetScreenCaptureAccess(granted bool) {
	p.mu.Lock()
	p.screenCapCached = granted
	p.screenCapValid = true
	p.screenCapCachedAt = time.Now()
	p.mu.Unlock()
}

// Status returns a consistent snapshot of Capture & Pin state.
func (p *Plugin) Status() Status {
	p.mu.Lock()
	needProbe := !p.screenCapValid || time.Since(p.screenCapCachedAt) > 2*time.Second
	access := p.screenCapCached
	p.mu.Unlock()

	if needProbe {
		access = HasScreenCapturePermission()
		now := time.Now()
		p.mu.Lock()
		p.screenCapCached = access
		p.screenCapValid = true
		p.screenCapCachedAt = now
		st := Status{
			Enabled:             p.state == plugin.StateActive && p.cfg.Enabled,
			ScreenCaptureAccess: access,
			PinsHidden:          p.pinsHidden,
			Pins:                slices.Clone(p.pins),
			LastSavedPath:       p.lastSavedPath,
			LastNotice:          p.lastNotice,
		}
		p.mu.Unlock()
		return st
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	return Status{
		Enabled:             p.state == plugin.StateActive && p.cfg.Enabled,
		ScreenCaptureAccess: p.screenCapCached,
		PinsHidden:          p.pinsHidden,
		Pins:                slices.Clone(p.pins),
		LastSavedPath:       p.lastSavedPath,
		LastNotice:          p.lastNotice,
	}
}

// VisiblePinCount returns how many desktop pins are currently visible.
func (s Status) VisiblePinCount() int {
	if s.PinsHidden {
		return 0
	}
	n := 0
	for _, pin := range s.Pins {
		if pin.Visible {
			n++
		}
	}
	return n
}

// CaptureScreen captures the main display (returns live screenshot if permission allows,
// or a clean fallback preview canvas with fallback=true).
func (p *Plugin) CaptureScreen(isDark bool) (img image.Image, pngBytes []byte, fallback bool) {
	if HasScreenCapturePermission() {
		if raw, err := CaptureFullDisplayPNG(); err == nil && len(raw) > 0 {
			if decoded, err := png.Decode(bytes.NewReader(raw)); err == nil {
				return decoded, raw, false
			}
		}
	}
	sample := GeneratePreviewCanvas(960, 600, isDark)
	raw, _ := EncodeImage(sample, "png")
	return sample, raw, true
}

// AddPin creates and stores a new desktop pin from an annotated image.
func (p *Plugin) AddPin(title string, img image.Image) (PinItem, error) {
	if img == nil {
		return PinItem{}, fmt.Errorf("nil pin image")
	}
	raw, err := EncodeImage(img, "png")
	if err != nil {
		return PinItem{}, err
	}
	b := img.Bounds()
	return p.AddPinFromPNG(title, raw, b.Dx(), b.Dy(), 0, 0, false)
}

// AddPinFromPNG creates and stores a new desktop pin directly from encoded PNG bytes,
// preserving exact logical points and optional on-screen selection placement.
func (p *Plugin) AddPinFromPNG(title string, raw []byte, logicalW, logicalH int, screenX, screenY float64, hasOrigin bool) (PinItem, error) {
	if len(raw) == 0 {
		return PinItem{}, fmt.Errorf("empty pin PNG data")
	}
	if math.IsNaN(screenX) || math.IsInf(screenX, 0) || math.IsNaN(screenY) || math.IsInf(screenY, 0) {
		screenX, screenY = 0, 0
		hasOrigin = false
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(raw))
	pixelW, pixelH := logicalW, logicalH
	if err == nil && cfg.Width > 0 && cfg.Height > 0 {
		pixelW, pixelH = cfg.Width, cfg.Height
	}
	if logicalW <= 0 {
		logicalW = pixelW
	}
	if logicalH <= 0 {
		logicalH = pixelH
	}
	if logicalW > 16384 {
		logicalW = 16384
	}
	if logicalH > 16384 {
		logicalH = 16384
	}
	p.mu.Lock()
	seq := p.nextPinSeq
	p.nextPinSeq++
	if title == "" {
		title = fmt.Sprintf("桌面贴图 #%d", seq)
	}
	item := PinItem{
		ID:         fmt.Sprintf("pin-%d", seq),
		Title:      title,
		Width:      logicalW,
		Height:     logicalH,
		PixelW:     pixelW,
		PixelH:     pixelH,
		ScreenX:    screenX,
		ScreenY:    screenY,
		HasOrigin:  hasOrigin,
		ScalePct:   100,
		OpacityPct: 100,
		Visible:    true,
		CreatedAt:  time.Now(),
		PNGData:    append([]byte(nil), raw...),
	}
	p.pins = append([]PinItem{item}, p.pins...)
	p.pinsHidden = false
	p.lastNotice = fmt.Sprintf("已置顶贴图「%s」(%d×%d)", item.Title, item.Width, item.Height)
	p.mu.Unlock()
	p.notify()
	return item, nil
}

// SetPinScaleAndOpacity updates a pin's exact zoom/opacity from native window gestures without feedback loops.
func (p *Plugin) SetPinScaleAndOpacity(id string, scalePct, opacityPct int) {
	p.mu.Lock()
	changed := false
	for i := range p.pins {
		if p.pins[i].ID == id {
			if scalePct >= 25 && scalePct <= 400 && p.pins[i].ScalePct != scalePct {
				p.pins[i].ScalePct = scalePct
				changed = true
			}
			if opacityPct >= 20 && opacityPct <= 100 && p.pins[i].OpacityPct != opacityPct {
				p.pins[i].OpacityPct = opacityPct
				changed = true
			}
			break
		}
	}
	p.mu.Unlock()
	if changed {
		p.notify()
	}
}

// RemovePin closes and deletes a desktop pin by ID.
func (p *Plugin) RemovePin(id string) {
	p.mu.Lock()
	next := make([]PinItem, 0, len(p.pins))
	for _, it := range p.pins {
		if it.ID != id {
			next = append(next, it)
		}
	}
	p.pins = next
	p.mu.Unlock()
	p.notify()
}

// TogglePinVisible flips one pin's visibility.
func (p *Plugin) TogglePinVisible(id string) {
	p.mu.Lock()
	for i := range p.pins {
		if p.pins[i].ID == id {
			p.pins[i].Visible = !p.pins[i].Visible
			break
		}
	}
	p.mu.Unlock()
	p.notify()
}

// AdjustPinScale adjusts a pin's zoom percentage clamped to [25, 400].
func (p *Plugin) AdjustPinScale(id string, deltaPct int) int {
	p.mu.Lock()
	out := 100
	for i := range p.pins {
		if p.pins[i].ID == id {
			v := p.pins[i].ScalePct + deltaPct
			if v < 25 {
				v = 25
			}
			if v > 400 {
				v = 400
			}
			p.pins[i].ScalePct = v
			out = v
			break
		}
	}
	p.mu.Unlock()
	p.notify()
	return out
}

// CyclePinOpacity cycles or adjusts a pin's opacity within [20, 100].
func (p *Plugin) CyclePinOpacity(id string, deltaPct int) int {
	p.mu.Lock()
	out := 100
	for i := range p.pins {
		if p.pins[i].ID == id {
			v := p.pins[i].OpacityPct + deltaPct
			if deltaPct == 0 {
				// Quick cycle: 100 -> 80 -> 55 -> 30 -> 100
				switch {
				case p.pins[i].OpacityPct > 85:
					v = 80
				case p.pins[i].OpacityPct > 60:
					v = 55
				case p.pins[i].OpacityPct > 35:
					v = 30
				default:
					v = 100
				}
			}
			if v < 20 {
				v = 20
			}
			if v > 100 {
				v = 100
			}
			p.pins[i].OpacityPct = v
			out = v
			break
		}
	}
	p.mu.Unlock()
	p.notify()
	return out
}

// ToggleAllPinsVisibility hides or restores all desktop pins at once (⌘⇧H).
func (p *Plugin) ToggleAllPinsVisibility() bool {
	p.mu.Lock()
	p.pinsHidden = !p.pinsHidden
	hidden := p.pinsHidden
	if hidden {
		p.lastNotice = "已一键隐藏全部桌面贴图"
	} else {
		p.lastNotice = "已原地恢复全部桌面贴图"
	}
	p.mu.Unlock()
	p.notify()
	return hidden
}

// CopyImageToClipboard writes PNG bytes to the macOS pasteboard.
func (p *Plugin) CopyImageToClipboard(img image.Image) error {
	raw, err := EncodeImage(img, "png")
	if err != nil {
		return err
	}
	if err := CopyPNGToClipboard(raw); err != nil {
		return err
	}
	p.mu.Lock()
	p.lastNotice = "已复制标注截图到剪贴板"
	p.mu.Unlock()
	p.notify()
	return nil
}

// CopyPinByID copies an existing pin's PNG to clipboard.
func (p *Plugin) CopyPinByID(id string) error {
	p.mu.Lock()
	var raw []byte
	var title string
	for _, it := range p.pins {
		if it.ID == id {
			raw = it.PNGData
			title = it.Title
			break
		}
	}
	p.mu.Unlock()
	if len(raw) == 0 {
		return fmt.Errorf("pin %s not found", id)
	}
	if err := CopyPNGToClipboard(raw); err != nil {
		return err
	}
	p.mu.Lock()
	p.lastNotice = fmt.Sprintf("已复制「%s」到剪贴板", title)
	p.mu.Unlock()
	p.notify()
	return nil
}

// CopyPNGBytesToClipboard writes pre-encoded PNG bytes directly into NSPasteboard.
func (p *Plugin) CopyPNGBytesToClipboard(raw []byte) error {
	if err := CopyPNGToClipboard(raw); err != nil {
		return err
	}
	p.mu.Lock()
	p.lastNotice = "已复制标注截图到剪贴板"
	p.mu.Unlock()
	p.notify()
	return nil
}

// SavePNGBytes writes pre-encoded PNG bytes (converting to JPG if configured) to SaveDir.
func (p *Plugin) SavePNGBytes(pngRaw []byte) (string, error) {
	if len(pngRaw) == 0 {
		return "", fmt.Errorf("empty screenshot data")
	}
	p.mu.Lock()
	saveDir := p.cfg.SaveDir
	format := p.cfg.SaveFormat
	p.mu.Unlock()

	if saveDir == "" {
		saveDir = brand.DefaultScreenshotsDir()
	}
	if err := os.MkdirAll(saveDir, 0o755); err != nil {
		return "", fmt.Errorf("create screenshots dir: %w", err)
	}
	ext := "png"
	outBytes := pngRaw
	if format == "jpg" {
		ext = "jpg"
		if decoded, err := png.Decode(bytes.NewReader(pngRaw)); err == nil {
			if encoded, encErr := EncodeImage(decoded, "jpg"); encErr == nil {
				outBytes = encoded
			}
		}
	}
	name := fmt.Sprintf("Tuck-%s.%s", time.Now().Format("20060102-150405"), ext)
	fullPath := filepath.Join(saveDir, name)
	if err := os.WriteFile(fullPath, outBytes, 0o644); err != nil {
		return "", err
	}
	p.mu.Lock()
	p.lastSavedPath = fullPath
	p.lastNotice = "已保存至 " + name
	p.mu.Unlock()
	p.notify()
	return fullPath, nil
}

// SavePinByID saves an existing pin's image to SaveDir.
func (p *Plugin) SavePinByID(id string) (string, error) {
	p.mu.Lock()
	var raw []byte
	for _, it := range p.pins {
		if it.ID == id {
			raw = it.PNGData
			break
		}
	}
	p.mu.Unlock()
	if len(raw) == 0 {
		return "", fmt.Errorf("pin %s not found", id)
	}
	return p.SavePNGBytes(raw)
}

// SaveImage writes the annotated image to SaveDir using the configured format (png/jpg).
func (p *Plugin) SaveImage(img image.Image) (string, error) {
	p.mu.Lock()
	saveDir := p.cfg.SaveDir
	format := p.cfg.SaveFormat
	p.mu.Unlock()

	if saveDir == "" {
		saveDir = brand.DefaultScreenshotsDir()
	}
	if err := os.MkdirAll(saveDir, 0o755); err != nil {
		return "", fmt.Errorf("create screenshots dir: %w", err)
	}
	ext := "png"
	if format == "jpg" {
		ext = "jpg"
	}
	raw, err := EncodeImage(img, ext)
	if err != nil {
		return "", err
	}
	name := fmt.Sprintf("Tuck-%s.%s", time.Now().Format("20060102-150405"), ext)
	fullPath := filepath.Join(saveDir, name)
	if err := os.WriteFile(fullPath, raw, 0o644); err != nil {
		return "", err
	}
	p.mu.Lock()
	p.lastSavedPath = fullPath
	p.lastNotice = "已保存至 " + name
	p.mu.Unlock()
	p.notify()
	return fullPath, nil
}

// FindSnapWindowAt returns the topmost on-screen window containing point (x, y).
func FindSnapWindowAt(windows []WindowBounds, x, y int) (WindowBounds, bool) {
	for _, w := range windows {
		if x >= w.X && x <= w.X+w.Width && y >= w.Y && y <= w.Y+w.Height {
			return w, true
		}
	}
	return WindowBounds{}, false
}
