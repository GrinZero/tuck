package plugin

import (
	"context"
	"encoding/json"
	"time"
)

// RuntimeTrack distinguishes unified native plugin execution tracks supported by the host.
// Tuck v3 retires the sandboxed TSX track in favor of direct native capabilities.
type RuntimeTrack string

const (
	// TrackBuiltin runs first-class Go + CGO/ObjC++ plugins compiled directly into Tuck.app.
	TrackBuiltin RuntimeTrack = "builtin"
	// TrackNativeExt runs versioned C-ABI .dylib plugins in-process via NSGo nativeext (purego.Dlopen).
	TrackNativeExt RuntimeTrack = "nativeext"
)

// PluginState describes the lifecycle state of a managed plugin.
type PluginState string

const (
	StateDiscovered  PluginState = "discovered"
	StateLoaded      PluginState = "loaded"
	StateActive      PluginState = "active"
	StateDeactivated PluginState = "deactivated"
	StateError       PluginState = "error"
)

// HostCapabilities exposes unsandboxed native OS & filesystem capabilities to plugins.
type HostCapabilities struct {
	SystemAPI    bool `json:"system_api"`    // CGEventTap, IOKit, ScreenCaptureKit, NSStatusItem, AXUIElement
	FileAccess   bool `json:"file_access"`   // Direct ~/.config/tuck/config.json, data dir & screenshots dir
	TrayWidget   bool `json:"tray_widget"`   // Quick-action tile / row in Tuck menu bar popover
	Stage3DScene bool `json:"stage_3d_scene"` // 3D Tuck Whale stage prop binding
}

// DefaultHostCapabilities returns the unified unsandboxed native capability set.
func DefaultHostCapabilities() HostCapabilities {
	return HostCapabilities{
		SystemAPI:    true,
		FileAccess:   true,
		TrayWidget:   true,
		Stage3DScene: true,
	}
}

// RailDescriptor describes how a plugin appears in the 88pt left plugin rail.
type RailDescriptor struct {
	ShortLabel string `json:"short_label"` // <= 4 Chinese chars
	IconName   string `json:"icon_name"`   // Lucide icon identifier or custom glyph
	AccentKey  string `json:"accent_key"`  // "mint", "cyan", "amber", "lavender"
	StageMode  string `json:"stage_mode"`  // "menubar", "capture", "keepawake", "sidechord"
}

// DiscoveredPlugin is a plugin package found on disk or registered as a built-in.
type DiscoveredPlugin struct {
	ID           string
	Name         string
	Version      string
	Track        RuntimeTrack
	ManifestPath string
	Dir          string
}

// PluginMeta is declarative metadata exposed by a loaded plugin for host UI rendering.
type PluginMeta struct {
	ID           string           `json:"id"`
	Name         string           `json:"name"`
	Version      string           `json:"version"`
	Description  string           `json:"description"`
	Track        RuntimeTrack     `json:"track"`
	SettingsKind string           `json:"settings_kind"`
	Capabilities []string         `json:"capabilities,omitempty"`
	HostCaps     HostCapabilities `json:"host_caps"`
	Rail         RailDescriptor   `json:"rail"`
}

// PluginEvent is an asynchronous status or action event emitted by a plugin.
type PluginEvent struct {
	PluginID  string    `json:"plugin_id"`
	Kind      string    `json:"kind"`
	Message   string    `json:"message"`
	Payload   string    `json:"payload,omitempty"`
	Timestamp time.Time `json:"timestamp"`
}

// FrontmostSnapshot captures the host's frontmost macOS application awareness.
type FrontmostSnapshot struct {
	BundleID   string `json:"bundle_id"`
	Name       string `json:"name"`
	PID        int    `json:"pid"`
	FullScreen bool   `json:"full_screen"`
}

// HostCallbacks connects plugin backends back to host-managed state and signals.
type HostCallbacks struct {
	OnMetaRegistered func(pluginID string, meta PluginMeta)
	OnEvent          func(ev PluginEvent)
	OnLog            func(pluginID string, level string, msg string)
	FrontmostApp     func() FrontmostSnapshot
}

// PluginInstance is the runtime-agnostic handle owned by Manager.
// Both built-in Go/ObjC++ plugins and external nativeext (.dylib) plugins implement this interface.
type PluginInstance interface {
	ID() string
	Track() RuntimeTrack
	Meta() PluginMeta
	State() PluginState
	Resident() bool
	RestartRequired() bool
	Activate() error
	Deactivate() error
	ApplyConfig(rawJSON json.RawMessage) error
	Invoke(method string, input []byte) ([]byte, error)
	Close() error
}

// PluginBackend discovers and loads plugins for one runtime track.
type PluginBackend interface {
	Track() RuntimeTrack
	Discover(dirs []string) ([]DiscoveredPlugin, error)
	Load(ctx context.Context, disc DiscoveredPlugin, callbacks HostCallbacks) (PluginInstance, error)
}

// Snapshot is an immutable UI-friendly view of a managed plugin.
type Snapshot struct {
	ID              string
	Name            string
	Version         string
	Description     string
	Track           RuntimeTrack
	SettingsKind    string
	State           PluginState
	Enabled         bool
	Resident        bool
	RestartRequired bool
	ManifestPath    string
	LastError       string
	HostCaps        HostCapabilities
	Rail            RailDescriptor
}
