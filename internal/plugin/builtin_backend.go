package plugin

import (
	"context"
	"fmt"
	"sync"
)

// BuiltinFactory constructs a first-class built-in native plugin instance.
type BuiltinFactory func(callbacks HostCallbacks) PluginInstance

type registeredBuiltin struct {
	meta    PluginMeta
	factory BuiltinFactory
}

// BuiltinBackend manages first-class Go + CGO/ObjC++ plugins compiled directly into Tuck.app.
type BuiltinBackend struct {
	mu    sync.RWMutex
	order []string
	items map[string]registeredBuiltin
}

// NewBuiltinBackend creates an empty built-in plugin registry backend.
func NewBuiltinBackend() *BuiltinBackend {
	return &BuiltinBackend{
		items: make(map[string]registeredBuiltin),
	}
}

// Register adds a first-class built-in plugin factory in deterministic display order.
func (b *BuiltinBackend) Register(meta PluginMeta, factory BuiltinFactory) {
	if meta.ID == "" || factory == nil {
		return
	}
	meta.Track = TrackBuiltin
	if !meta.HostCaps.SystemAPI && !meta.HostCaps.FileAccess && !meta.HostCaps.TrayWidget && !meta.HostCaps.Stage3DScene {
		meta.HostCaps = DefaultHostCapabilities()
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if _, exists := b.items[meta.ID]; !exists {
		b.order = append(b.order, meta.ID)
	}
	b.items[meta.ID] = registeredBuiltin{meta: meta, factory: factory}
}

func (b *BuiltinBackend) Track() RuntimeTrack {
	return TrackBuiltin
}

func (b *BuiltinBackend) Discover(_ []string) ([]DiscoveredPlugin, error) {
	b.mu.RLock()
	defer b.mu.RUnlock()
	out := make([]DiscoveredPlugin, 0, len(b.order))
	for _, id := range b.order {
		it := b.items[id]
		out = append(out, DiscoveredPlugin{
			ID:           it.meta.ID,
			Name:         it.meta.Name,
			Version:      it.meta.Version,
			Track:        TrackBuiltin,
			ManifestPath: "builtin://" + it.meta.ID,
		})
	}
	return out, nil
}

func (b *BuiltinBackend) Load(_ context.Context, disc DiscoveredPlugin, callbacks HostCallbacks) (PluginInstance, error) {
	b.mu.RLock()
	it, ok := b.items[disc.ID]
	b.mu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("builtin plugin %s not registered", disc.ID)
	}
	inst := it.factory(callbacks)
	if inst == nil {
		return nil, fmt.Errorf("builtin plugin %s factory returned nil", disc.ID)
	}
	if callbacks.OnMetaRegistered != nil {
		callbacks.OnMetaRegistered(disc.ID, inst.Meta())
	}
	return inst, nil
}
