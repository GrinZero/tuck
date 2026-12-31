package plugin

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nativeext"
)

// NativeExtBackend runs TrackNativeExt plugins using NSGo's nativeext.Host
// (purego.Dlopen + versioned C ABI v1 + SHA-256 verification).
type NativeExtBackend struct {
	host *nativeext.Host

	mu        sync.RWMutex
	callbacks HostCallbacks
	metas     map[string]PluginMeta
}

// NewNativeExtBackend creates a nativeext backend bound to cx (an NSGo *core.Scope).
func NewNativeExtBackend(cx *core.Scope) *NativeExtBackend {
	b := &NativeExtBackend{
		metas: make(map[string]PluginMeta),
	}
	b.host = nativeext.NewHost(cx, nativeext.HostOptions{
		Log: func(extensionID string, level nativeext.LogLevel, message string) {
			defer func() {
				if r := recover(); r != nil {
					fmt.Fprintf(os.Stderr, "[tuck] nativeext Log callback recovered panic: %v\n", r)
				}
			}()
			b.mu.RLock()
			cb := b.callbacks.OnLog
			b.mu.RUnlock()
			if cb != nil {
				cb(extensionID, level.String(), message)
			}
		},
	})
	b.registerHostServices()
	return b
}

func (b *NativeExtBackend) registerHostServices() {
	// Service 1: declarative plugin metadata registration (host retains full UI ownership).
	_ = b.host.RegisterService("toolkit.plugins", "register_meta", nativeext.ServiceOptions{},
		func(sctx *nativeext.ServiceContext, req nativeext.ServiceRequest) (resp []byte, retErr error) {
			defer func() {
				if r := recover(); r != nil {
					fmt.Fprintf(os.Stderr, "[tuck] register_meta callback recovered panic: %v\n", r)
					retErr = fmt.Errorf("register_meta panic: %v", r)
				}
			}()
			var meta PluginMeta
			if err := json.Unmarshal(req.Payload, &meta); err != nil {
				return nil, fmt.Errorf("decode plugin meta: %w", err)
			}
			if meta.ID == "" {
				meta.ID = req.ExtensionID
			}
			meta.Track = TrackNativeExt
			if _, _, err := sctx.BindHandle(func() {
				b.mu.Lock()
				delete(b.metas, meta.ID)
				b.mu.Unlock()
			}); err != nil {
				return nil, err
			}
			b.mu.Lock()
			b.metas[meta.ID] = meta
			cb := b.callbacks.OnMetaRegistered
			b.mu.Unlock()
			if cb != nil {
				cb(meta.ID, meta)
			}
			return []byte(`{"ok":true}`), nil
		},
	)

	// Service 2: thread-safe plugin event emission (usable from background CGEventTap threads).
	_ = b.host.RegisterService("toolkit.events", "emit", nativeext.ServiceOptions{ThreadSafe: true},
		func(sctx *nativeext.ServiceContext, req nativeext.ServiceRequest) (resp []byte, retErr error) {
			defer func() {
				if r := recover(); r != nil {
					fmt.Fprintf(os.Stderr, "[tuck] toolkit.events emit recovered panic: %v\n", r)
					retErr = fmt.Errorf("emit panic: %v", r)
				}
			}()
			var ev PluginEvent
			if err := json.Unmarshal(req.Payload, &ev); err != nil {
				ev = PluginEvent{
					Kind:    "raw",
					Message: string(req.Payload),
				}
			}
			ev.PluginID = req.ExtensionID
			ev.Timestamp = time.Now()
			b.mu.RLock()
			cb := b.callbacks.OnEvent
			b.mu.RUnlock()
			if cb != nil {
				cb(ev)
			}
			return nil, nil
		},
	)

	// Service 3: host frontmost-app awareness query.
	_ = b.host.RegisterService("toolkit.host", "frontmost_app", nativeext.ServiceOptions{ThreadSafe: true},
		func(_ *nativeext.ServiceContext, _ nativeext.ServiceRequest) (resp []byte, retErr error) {
			defer func() {
				if r := recover(); r != nil {
					fmt.Fprintf(os.Stderr, "[tuck] frontmost_app callback recovered panic: %v\n", r)
					retErr = fmt.Errorf("frontmost_app panic: %v", r)
				}
			}()
			b.mu.RLock()
			fn := b.callbacks.FrontmostApp
			b.mu.RUnlock()
			var snap FrontmostSnapshot
			if fn != nil {
				snap = fn()
			}
			return json.Marshal(snap)
		},
	)
}

func (b *NativeExtBackend) Track() RuntimeTrack {
	return TrackNativeExt
}

// Host exposes the underlying NSGo nativeext.Host for diagnostics & tests.
func (b *NativeExtBackend) Host() *nativeext.Host {
	return b.host
}

// Discover scans search directories for nsgo-extension.yaml manifests.
func (b *NativeExtBackend) Discover(dirs []string) ([]DiscoveredPlugin, error) {
	seen := make(map[string]struct{})
	var found []DiscoveredPlugin
	for _, root := range dirs {
		if root == "" {
			continue
		}
		entries, err := os.ReadDir(root)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if !entry.IsDir() {
				continue
			}
			manifestPath := filepath.Join(root, entry.Name(), "nsgo-extension.yaml")
			if _, err := os.Stat(manifestPath); err != nil {
				continue
			}
			m, err := nativeext.LoadManifest(manifestPath)
			if err != nil {
				continue
			}
			if _, dup := seen[m.ID]; dup {
				continue
			}
			seen[m.ID] = struct{}{}
			found = append(found, DiscoveredPlugin{
				ID:           m.ID,
				Name:         m.Name,
				Version:      m.Version,
				Track:        TrackNativeExt,
				ManifestPath: manifestPath,
				Dir:          filepath.Dir(manifestPath),
			})
		}
	}
	return found, nil
}

// Load loads and initializes a nativeext plugin from its manifest.
func (b *NativeExtBackend) Load(ctx context.Context, disc DiscoveredPlugin, callbacks HostCallbacks) (PluginInstance, error) {
	b.mu.Lock()
	b.callbacks = callbacks
	b.mu.Unlock()

	ext, err := b.host.LoadManifest(ctx, disc.ManifestPath, nativeext.LoadOptions{
		AllowedCapabilities: nativeext.CapLog | nativeext.CapHostService | nativeext.CapEnginePost | nativeext.CapResources,
	})
	if err != nil {
		return nil, fmt.Errorf("load nativeext %s: %w", disc.ManifestPath, err)
	}
	if err := ext.Initialize(nil); err != nil {
		_ = ext.Close()
		return nil, fmt.Errorf("initialize nativeext %s: %w", disc.ID, err)
	}
	return &nativePluginInstance{
		backend: b,
		disc:    disc,
		ext:     ext,
	}, nil
}

// Close shuts down the underlying nativeext.Host.
func (b *NativeExtBackend) Close() error {
	if b.host == nil {
		return nil
	}
	return b.host.Close()
}

type nativePluginInstance struct {
	backend *NativeExtBackend
	disc    DiscoveredPlugin
	ext     *nativeext.Extension
}

func (n *nativePluginInstance) ID() string {
	if n == nil || n.ext == nil {
		return ""
	}
	return n.ext.Descriptor().ID
}

func (n *nativePluginInstance) Track() RuntimeTrack {
	return TrackNativeExt
}

func (n *nativePluginInstance) Meta() PluginMeta {
	if n == nil || n.ext == nil {
		return PluginMeta{Track: TrackNativeExt}
	}
	n.backend.mu.RLock()
	meta, ok := n.backend.metas[n.ID()]
	n.backend.mu.RUnlock()
	if ok {
		return meta
	}
	d := n.ext.Descriptor()
	return PluginMeta{
		ID:      d.ID,
		Name:    d.Name,
		Version: d.Version,
		Track:   TrackNativeExt,
	}
}

func (n *nativePluginInstance) State() PluginState {
	if n == nil || n.ext == nil {
		return StateDeactivated
	}
	switch n.ext.Status().State {
	case nativeext.StateActive:
		return StateActive
	case nativeext.StateDeactivated:
		return StateDeactivated
	case nativeext.StateInitialized, nativeext.StateLoaded:
		return StateLoaded
	default:
		return StateDeactivated
	}
}

func (n *nativePluginInstance) Resident() bool {
	if n == nil || n.ext == nil {
		return false
	}
	return n.ext.Status().Resident
}

func (n *nativePluginInstance) RestartRequired() bool {
	if n == nil || n.ext == nil {
		return false
	}
	return n.ext.Status().RestartRequired
}

func (n *nativePluginInstance) Activate() error {
	if n == nil || n.ext == nil {
		return fmt.Errorf("native plugin not initialized")
	}
	return n.ext.Activate()
}

func (n *nativePluginInstance) Deactivate() error {
	if n == nil || n.ext == nil {
		return nil
	}
	return n.ext.Deactivate()
}

func (n *nativePluginInstance) ApplyConfig(rawJSON json.RawMessage) error {
	if len(rawJSON) == 0 {
		return nil
	}
	if n == nil || n.ext == nil {
		return fmt.Errorf("native plugin not initialized")
	}
	_, err := n.ext.Invoke("apply_config", rawJSON)
	return err
}

func (n *nativePluginInstance) Invoke(method string, input []byte) ([]byte, error) {
	if n == nil || n.ext == nil {
		return nil, fmt.Errorf("native plugin not initialized")
	}
	return n.ext.Invoke(method, input)
}

func (n *nativePluginInstance) Close() error {
	if n == nil || n.ext == nil {
		return nil
	}
	return n.ext.Close()
}
