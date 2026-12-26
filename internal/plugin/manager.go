package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"

	"github.com/GrinZero/tuck/internal/brand"
	"github.com/GrinZero/tuck/internal/config"
)

// DefaultPluginSearchDirs returns plugin directories ordered by precedence:
// explicit env override -> workspace ./plugins -> app bundle Resources/plugins -> user config plugins.
func DefaultPluginSearchDirs() []string {
	var dirs []string
	if envDir := os.Getenv("TUCK_PLUGINS_DIR"); envDir != "" {
		dirs = append(dirs, envDir)
	}
	if wd, err := os.Getwd(); err == nil {
		dirs = append(dirs, filepath.Join(wd, "plugins"))
	}
	if exe, err := os.Executable(); err == nil {
		exeDir := filepath.Dir(exe)
		dirs = append(dirs,
			filepath.Join(exeDir, "..", "Resources", "plugins"),
			filepath.Join(exeDir, "plugins"),
		)
	}
	dirs = append(dirs, brand.UserPluginsDir())
	return dirs
}

type managedEntry struct {
	disc      DiscoveredPlugin
	inst      PluginInstance
	lastError string
}

// Manager orchestrates discovery, lifecycle, hot-reloaded configuration, and
// dispatch across all registered plugin runtime tracks.
type Manager struct {
	backends  map[RuntimeTrack]PluginBackend
	searchDir []string
	callbacks HostCallbacks

	mu        sync.RWMutex
	entries   map[string]*managedEntry
	order     []string
	onRefresh func()
}

// NewManager creates a plugin manager with the given runtime backends.
func NewManager(searchDirs []string, callbacks HostCallbacks, backends ...PluginBackend) *Manager {
	if len(searchDirs) == 0 {
		searchDirs = DefaultPluginSearchDirs()
	}
	bm := make(map[RuntimeTrack]PluginBackend, len(backends))
	for _, b := range backends {
		if b != nil {
			bm[b.Track()] = b
		}
	}
	return &Manager{
		backends:  bm,
		searchDir: searchDirs,
		callbacks: callbacks,
		entries:   make(map[string]*managedEntry),
	}
}

// SetRefreshHook registers a callback triggered whenever plugin state changes.
func (m *Manager) SetRefreshHook(fn func()) {
	m.mu.Lock()
	m.onRefresh = fn
	m.mu.Unlock()
}

func (m *Manager) notifyRefresh() {
	m.mu.RLock()
	fn := m.onRefresh
	m.mu.RUnlock()
	if fn != nil {
		fn()
	}
}

// DiscoverAndLoad scans all registered backends and loads plugins according to cfg.
func (m *Manager) DiscoverAndLoad(ctx context.Context, cfg config.AppConfig) error {
	for _, track := range []RuntimeTrack{TrackNativeExt, TrackTSX} {
		backend, ok := m.backends[track]
		if !ok {
			continue
		}
		found, err := backend.Discover(m.searchDir)
		if err != nil {
			continue
		}
		for _, disc := range found {
			m.loadSingle(ctx, backend, disc, cfg)
		}
	}
	m.notifyRefresh()
	return nil
}

func (m *Manager) loadSingle(ctx context.Context, backend PluginBackend, disc DiscoveredPlugin, cfg config.AppConfig) {
	m.mu.Lock()
	if _, exists := m.entries[disc.ID]; exists {
		m.mu.Unlock()
		return
	}
	entry := &managedEntry{disc: disc}
	m.entries[disc.ID] = entry
	m.order = append(m.order, disc.ID)
	m.mu.Unlock()

	inst, err := backend.Load(ctx, disc, m.callbacks)
	if err != nil {
		m.mu.Lock()
		entry.lastError = err.Error()
		m.mu.Unlock()
		return
	}

	m.mu.Lock()
	entry.inst = inst
	m.mu.Unlock()

	rec, hasRec := cfg.Plugins[disc.ID]
	shouldEnable := !hasRec || rec.Enabled
	if shouldEnable {
		if err := inst.Activate(); err != nil {
			m.mu.Lock()
			entry.lastError = fmt.Sprintf("activate: %v", err)
			m.mu.Unlock()
			return
		}
		if len(rec.Config) > 0 {
			if err := inst.ApplyConfig(rec.Config); err != nil {
				m.mu.Lock()
				entry.lastError = fmt.Sprintf("apply_config: %v", err)
				m.mu.Unlock()
			}
		}
	}
}

// ApplyAppConfig reconciles plugin enablement and pushes hot-reloaded JSON config
// to every active plugin.
func (m *Manager) ApplyAppConfig(cfg config.AppConfig) error {
	m.mu.RLock()
	ids := slices.Clone(m.order)
	m.mu.RUnlock()

	var firstErr error
	for _, id := range ids {
		m.mu.RLock()
		entry := m.entries[id]
		m.mu.RUnlock()
		if entry == nil || entry.inst == nil {
			continue
		}
		rec, ok := cfg.Plugins[id]
		if !ok {
			continue
		}
		var err error
		if rec.Enabled {
			if entry.inst.State() != StateActive {
				err = entry.inst.Activate()
			}
			if err == nil && len(rec.Config) > 0 {
				err = entry.inst.ApplyConfig(rec.Config)
			}
		} else if entry.inst.State() == StateActive {
			err = entry.inst.Deactivate()
		}
		m.mu.Lock()
		if err != nil {
			entry.lastError = err.Error()
			if firstErr == nil {
				firstErr = err
			}
		} else {
			entry.lastError = ""
		}
		m.mu.Unlock()
	}
	m.notifyRefresh()
	return firstErr
}

// SetEnabled toggles a plugin's active state at runtime.
func (m *Manager) SetEnabled(id string, enabled bool, rawCfg json.RawMessage) error {
	m.mu.RLock()
	entry := m.entries[id]
	m.mu.RUnlock()
	if entry == nil || entry.inst == nil {
		return fmt.Errorf("plugin %s not loaded", id)
	}
	var err error
	if enabled {
		if entry.inst.State() != StateActive {
			err = entry.inst.Activate()
		}
		if err == nil && len(rawCfg) > 0 {
			err = entry.inst.ApplyConfig(rawCfg)
		}
	} else if entry.inst.State() == StateActive {
		err = entry.inst.Deactivate()
	}
	m.mu.Lock()
	if err != nil {
		entry.lastError = err.Error()
	} else {
		entry.lastError = ""
	}
	m.mu.Unlock()
	m.notifyRefresh()
	return err
}

// Invoke calls a method on a loaded plugin by ID.
func (m *Manager) Invoke(id, method string, input []byte) ([]byte, error) {
	m.mu.RLock()
	entry := m.entries[id]
	m.mu.RUnlock()
	if entry == nil || entry.inst == nil {
		return nil, fmt.Errorf("plugin %s not loaded", id)
	}
	return entry.inst.Invoke(method, input)
}

// Snapshots returns an ordered list of plugin snapshots for UI rendering.
func (m *Manager) Snapshots() []Snapshot {
	m.mu.RLock()
	defer m.mu.RUnlock()

	out := make([]Snapshot, 0, len(m.order))
	for _, id := range m.order {
		e := m.entries[id]
		if e == nil {
			continue
		}
		snap := Snapshot{
			ID:           e.disc.ID,
			Name:         e.disc.Name,
			Version:      e.disc.Version,
			Track:        e.disc.Track,
			ManifestPath: e.disc.ManifestPath,
			LastError:    e.lastError,
		}
		if e.inst != nil {
			meta := e.inst.Meta()
			if meta.Name != "" {
				snap.Name = meta.Name
			}
			if meta.Version != "" {
				snap.Version = meta.Version
			}
			snap.Description = meta.Description
			snap.SettingsKind = meta.SettingsKind
			snap.State = e.inst.State()
			snap.Enabled = snap.State == StateActive
			snap.Resident = e.inst.Resident()
			snap.RestartRequired = e.inst.RestartRequired()
		} else if e.disc.Track == TrackTSX {
			snap.State = StatePlanned
		} else if e.lastError != "" {
			snap.State = StateError
		} else {
			snap.State = StateDiscovered
		}
		out = append(out, snap)
	}
	return out
}

// Close deactivates and closes all loaded plugins.
func (m *Manager) Close() error {
	m.mu.RLock()
	entries := make([]*managedEntry, 0, len(m.order))
	for _, id := range m.order {
		if e := m.entries[id]; e != nil {
			entries = append(entries, e)
		}
	}
	m.mu.RUnlock()

	var errs []error
	for _, e := range entries {
		if e.inst != nil {
			if err := e.inst.Close(); err != nil {
				errs = append(errs, err)
			}
		}
	}
	return errors.Join(errs...)
}
