package plugin

import (
	"context"
	"encoding/json"
	"time"
)

// RuntimeTrack distinguishes plugin execution tracks supported by the host.
type RuntimeTrack string

const (
	// TrackNativeExt runs versioned C-ABI .dylib plugins in-process via NSGo nativeext (purego.Dlopen).
	TrackNativeExt RuntimeTrack = "nativeext"
	// TrackTSX is reserved for phase-2 signed sandboxed nsgo-tsx plugin bundles.
	TrackTSX RuntimeTrack = "nsgo-tsx"
)

// PluginState describes the lifecycle state of a managed plugin.
type PluginState string

const (
	StateDiscovered  PluginState = "discovered"
	StateLoaded      PluginState = "loaded"
	StateActive      PluginState = "active"
	StateDeactivated PluginState = "deactivated"
	StateError       PluginState = "error"
	StatePlanned     PluginState = "planned"
)

// DiscoveredPlugin is a plugin package found on disk before loading.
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
	ID           string       `json:"id"`
	Name         string       `json:"name"`
	Version      string       `json:"version"`
	Description  string       `json:"description"`
	Track        RuntimeTrack `json:"track"`
	SettingsKind string       `json:"settings_kind"`
	Capabilities []string     `json:"capabilities,omitempty"`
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
// Both nativeext (.dylib) and future nsgo-tsx plugins implement this interface.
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
}
