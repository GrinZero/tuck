package plugin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"

	"github.com/pocketlake/tuck/internal/brand"
	"github.com/pocketlake/tuck/internal/config"
)

// DefaultPluginSearchDirs returns plugin directories ordered by precedence:
// explicit env override -> workspace ./plugins -> app bundle Resources/plugins -> user config plugins (~/.config/tuck/plugins).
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
	opMu           sync.RWMutex
	closed         bool
	disc           DiscoveredPlugin
	inst           PluginInstance
	lastError      string
	hasApplied     bool
	appliedEnabled bool
	appliedConfig  []byte
}

func canonicalConfigBytes(raw json.RawMessage) []byte {
	if len(raw) == 0 {
		return nil
	}
	var buf bytes.Buffer
	if err := json.Compact(&buf, raw); err != nil {
		return slices.Clone(raw)
	}
	return buf.Bytes()
}

// Manager orchestrates discovery, lifecycle, hot-reloaded configuration, and
// dispatch across both first-class built-in plugins and external nativeext (.dylib) plugins.
type Manager struct {
	backends  map[RuntimeTrack]PluginBackend
	searchDir []string
	callbacks HostCallbacks
	hostCaps  HostCapabilities

	mu        sync.RWMutex
	closed    bool
	entries   map[string]*managedEntry
	order     []string
	onRefresh func()
}

// NewManager creates a unified native plugin manager with the given runtime backends.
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
		hostCaps:  DefaultHostCapabilities(),
		entries:   make(map[string]*managedEntry),
	}
}

// HostCapabilities returns the unsandboxed capabilities offered by this host.
func (m *Manager) HostCapabilities() HostCapabilities {
	return m.hostCaps
}

// SearchDirs returns the configured external .dylib plugin search directories.
func (m *Manager) SearchDirs() []string {
	return slices.Clone(m.searchDir)
}

// SetRefreshHook registers a callback triggered whenever plugin state changes.
func (m *Manager) SetRefreshHook(fn func()) {
	m.mu.Lock()
	m.onRefresh = fn
	m.mu.Unlock()
}

func (m *Manager) notifyRefresh() {
	m.mu.RLock()
	closed := m.closed
	fn := m.onRefresh
	m.mu.RUnlock()
	if closed || fn == nil {
		return
	}
	defer func() {
		if r := recover(); r != nil {
			fmt.Fprintf(os.Stderr, "[tuck] plugin refresh hook recovered panic: %v\n", r)
		}
	}()
	fn()
}

// DiscoverAndLoad mounts built-in native plugins first, then scans external .dylib plugin directories.
func (m *Manager) DiscoverAndLoad(ctx context.Context, cfg config.AppConfig) error {
	cfgSnap := cfg.Clone()
	for _, track := range []RuntimeTrack{TrackBuiltin, TrackNativeExt} {
		m.mu.RLock()
		closed := m.closed
		m.mu.RUnlock()
		if closed {
			return nil
		}
		backend, ok := m.backends[track]
		if !ok {
			continue
		}
		found, err := backend.Discover(m.searchDir)
		if err != nil {
			continue
		}
		for _, disc := range found {
			m.loadSingle(ctx, backend, disc, cfgSnap)
		}
	}
	m.notifyRefresh()
	return nil
}

// RescanExternal scans search directories again for newly dropped external .dylib plugins.
// Returns the count of newly discovered & loaded plugins.
func (m *Manager) RescanExternal(ctx context.Context, cfg config.AppConfig) (int, error) {
	m.mu.RLock()
	closed := m.closed
	m.mu.RUnlock()
	if closed {
		return 0, fmt.Errorf("plugin manager closed")
	}
	cfgSnap := cfg.Clone()
	backend, ok := m.backends[TrackNativeExt]
	if !ok {
		return 0, nil
	}
	found, err := backend.Discover(m.searchDir)
	if err != nil {
		return 0, err
	}
	added := 0
	for _, disc := range found {
		m.mu.RLock()
		_, exists := m.entries[disc.ID]
		isClosed := m.closed
		m.mu.RUnlock()
		if isClosed {
			break
		}
		if exists {
			continue
		}
		m.loadSingle(ctx, backend, disc, cfgSnap)
		added++
	}
	if added > 0 {
		m.notifyRefresh()
	}
	return added, nil
}

// MountInstance dynamically mounts and activates/configures an installed plugin instance
// at runtime (used by the Plugin Store when installing optional native store modules).
func (m *Manager) MountInstance(inst PluginInstance, rec config.PluginRecord) error {
	if inst == nil || inst.ID() == "" {
		return fmt.Errorf("invalid plugin instance")
	}
	id := inst.ID()
	meta := inst.Meta()
	disc := DiscoveredPlugin{
		ID:           id,
		Name:         meta.Name,
		Version:      meta.Version,
		Track:        inst.Track(),
		ManifestPath: "store://" + id,
	}

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return fmt.Errorf("plugin manager closed")
	}
	if existing, exists := m.entries[id]; exists && existing != nil && !existing.closed {
		m.mu.Unlock()
		return m.ApplyPluginConfig(id, rec)
	}
	entry := &managedEntry{
		disc: disc,
		inst: inst,
	}
	m.entries[id] = entry
	if !slices.Contains(m.order, id) {
		m.order = append(m.order, id)
	}
	m.mu.Unlock()

	entry.opMu.Lock()
	var err error
	if len(rec.Config) > 0 {
		err = inst.ApplyConfig(rec.Config)
	}
	if err == nil && rec.Enabled {
		err = inst.Activate()
	}
	m.mu.Lock()
	if err != nil {
		entry.lastError = err.Error()
	} else {
		entry.lastError = ""
		entry.hasApplied = true
		entry.appliedEnabled = rec.Enabled
		entry.appliedConfig = canonicalConfigBytes(rec.Config)
	}
	m.mu.Unlock()
	entry.opMu.Unlock()

	if m.callbacks.OnMetaRegistered != nil {
		m.callbacks.OnMetaRegistered(id, meta)
	}
	m.notifyRefresh()
	return err
}

// UnmountPlugin deactivates, closes, and removes a dynamically installed plugin instance.
func (m *Manager) UnmountPlugin(id string) error {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil
	}
	entry, ok := m.entries[id]
	if !ok || entry == nil {
		m.mu.Unlock()
		return nil
	}
	delete(m.entries, id)
	nextOrder := make([]string, 0, len(m.order))
	for _, cur := range m.order {
		if cur != id {
			nextOrder = append(nextOrder, cur)
		}
	}
	m.order = nextOrder
	m.mu.Unlock()

	entry.opMu.Lock()
	m.mu.Lock()
	entry.closed = true
	inst := entry.inst
	entry.inst = nil
	m.mu.Unlock()
	var closeErr error
	if inst != nil {
		_ = inst.Deactivate()
		closeErr = inst.Close()
	}
	entry.opMu.Unlock()

	m.notifyRefresh()
	return closeErr
}

func (m *Manager) loadSingle(ctx context.Context, backend PluginBackend, disc DiscoveredPlugin, cfg config.AppConfig) {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	if _, exists := m.entries[disc.ID]; exists {
		m.mu.Unlock()
		return
	}
	entry := &managedEntry{disc: disc}
	m.entries[disc.ID] = entry
	m.order = append(m.order, disc.ID)
	m.mu.Unlock()

	entry.opMu.Lock()
	defer entry.opMu.Unlock()
	if entry.closed {
		return
	}

	inst, err := backend.Load(ctx, disc, m.callbacks)
	if err != nil {
		m.mu.Lock()
		entry.lastError = err.Error()
		m.mu.Unlock()
		return
	}

	m.mu.Lock()
	isClosed := m.closed || entry.closed
	if !isClosed {
		entry.inst = inst
	}
	m.mu.Unlock()
	if isClosed {
		_ = inst.Close()
		return
	}

	rec, hasRec := cfg.Plugins[disc.ID]
	shouldEnable := !hasRec || rec.Enabled
	configApplied := len(rec.Config) == 0

	if inst.Track() == TrackNativeExt {
		// NSGo nativeext rejects Invoke("apply_config") before Activate(), so activate first
		// and deliver initial config exactly once while Active.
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
				} else {
					configApplied = true
				}
			}
		}
	} else {
		// Built-in plugins accept config before Activate() so Activate() observes saved settings
		// (e.g. KeepAwake duration, MenuBar collapsed/inline state) and deactivated plugins keep config synced.
		if len(rec.Config) > 0 {
			if err := inst.ApplyConfig(rec.Config); err != nil {
				m.mu.Lock()
				entry.lastError = fmt.Sprintf("apply_config: %v", err)
				m.mu.Unlock()
			} else {
				configApplied = true
			}
		}
		if shouldEnable {
			if err := inst.Activate(); err != nil {
				m.mu.Lock()
				entry.lastError = fmt.Sprintf("activate: %v", err)
				m.mu.Unlock()
				return
			}
		}
	}

	m.mu.Lock()
	entry.hasApplied = true
	entry.appliedEnabled = shouldEnable
	if configApplied {
		entry.appliedConfig = canonicalConfigBytes(rec.Config)
	} else {
		entry.appliedConfig = nil
	}
	m.mu.Unlock()
}

// SyncAppliedRecord updates the manager's recorded applied state for a plugin when the plugin
// transitions its own runtime enablement autonomously (for example, KeepAwake countdown expiry),
// preventing subsequent unrelated config saves from falsely re-activating it.
func (m *Manager) SyncAppliedRecord(id string, rec config.PluginRecord) {
	m.mu.Lock()
	if entry := m.entries[id]; entry != nil {
		entry.hasApplied = true
		entry.appliedEnabled = rec.Enabled
		entry.appliedConfig = canonicalConfigBytes(rec.Config)
	}
	m.mu.Unlock()
}

// ApplyPluginConfig applies a single plugin's configuration if its enablement or config payload
// changed, leaving all other plugins completely untouched.
func (m *Manager) ApplyPluginConfig(id string, rec config.PluginRecord) error {
	changed, err := m.applySingleRecord(id, rec)
	if changed {
		m.notifyRefresh()
	}
	return err
}

func (m *Manager) applySingleRecord(id string, rec config.PluginRecord) (bool, error) {
	m.mu.RLock()
	closed := m.closed
	entry := m.entries[id]
	m.mu.RUnlock()
	if closed || entry == nil {
		return false, nil
	}

	entry.opMu.Lock()
	defer entry.opMu.Unlock()

	m.mu.RLock()
	inst := entry.inst
	entryClosed := m.closed || entry.closed
	nextCfg := canonicalConfigBytes(rec.Config)
	actualActive := inst != nil && inst.State() == StateActive
	unchanged := entry.hasApplied &&
		entry.appliedEnabled == rec.Enabled &&
		actualActive == rec.Enabled &&
		bytes.Equal(entry.appliedConfig, nextCfg)
	m.mu.RUnlock()

	if entryClosed || inst == nil || unchanged {
		return false, nil
	}

	var err error
	if rec.Enabled {
		if inst.State() != StateActive {
			err = inst.Activate()
		}
		if err == nil && len(rec.Config) > 0 {
			err = inst.ApplyConfig(rec.Config)
		}
	} else {
		if len(rec.Config) > 0 {
			_ = inst.ApplyConfig(rec.Config)
		}
		if inst.State() == StateActive {
			err = inst.Deactivate()
		}
	}
	m.mu.Lock()
	if err != nil {
		entry.lastError = err.Error()
	} else {
		entry.lastError = ""
		entry.hasApplied = true
		entry.appliedEnabled = rec.Enabled
		entry.appliedConfig = nextCfg
	}
	m.mu.Unlock()
	return true, err
}

// ApplyAppConfig reconciles plugin enablement and pushes hot-reloaded JSON config
// strictly on a per-plugin diff basis: unchanged plugins receive zero ApplyConfig calls.
func (m *Manager) ApplyAppConfig(cfg config.AppConfig) error {
	cfgSnap := cfg.Clone()
	m.mu.RLock()
	if m.closed {
		m.mu.RUnlock()
		return nil
	}
	ids := slices.Clone(m.order)
	m.mu.RUnlock()

	var firstErr error
	anyChanged := false
	for _, id := range ids {
		rec, ok := cfgSnap.Plugins[id]
		if !ok {
			continue
		}
		changed, err := m.applySingleRecord(id, rec)
		if changed {
			anyChanged = true
		}
		if err != nil && firstErr == nil {
			firstErr = err
		}
	}
	if anyChanged {
		m.notifyRefresh()
	}
	return firstErr
}

// SetEnabled toggles a plugin's active state at runtime.
func (m *Manager) SetEnabled(id string, enabled bool, rawCfg json.RawMessage) error {
	m.mu.RLock()
	closed := m.closed
	entry := m.entries[id]
	m.mu.RUnlock()
	if closed {
		return fmt.Errorf("plugin manager closed")
	}
	if entry == nil {
		return fmt.Errorf("plugin %s not loaded", id)
	}

	entry.opMu.Lock()
	m.mu.RLock()
	inst := entry.inst
	entryClosed := m.closed || entry.closed
	m.mu.RUnlock()
	if entryClosed || inst == nil {
		entry.opMu.Unlock()
		return fmt.Errorf("plugin %s not loaded", id)
	}

	var err error
	if enabled {
		if inst.State() != StateActive {
			err = inst.Activate()
		}
		if err == nil && len(rawCfg) > 0 {
			err = inst.ApplyConfig(rawCfg)
		}
	} else {
		if len(rawCfg) > 0 {
			_ = inst.ApplyConfig(rawCfg)
		}
		if inst.State() == StateActive {
			err = inst.Deactivate()
		}
	}
	m.mu.Lock()
	if err != nil {
		entry.lastError = err.Error()
	} else {
		entry.lastError = ""
		entry.hasApplied = true
		entry.appliedEnabled = enabled
		if len(rawCfg) > 0 {
			entry.appliedConfig = canonicalConfigBytes(rawCfg)
		}
	}
	m.mu.Unlock()
	entry.opMu.Unlock()
	m.notifyRefresh()
	return err
}

// Instance returns the raw PluginInstance for direct typed access by the host.
func (m *Manager) Instance(id string) PluginInstance {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.closed {
		return nil
	}
	if e := m.entries[id]; e != nil && !e.closed {
		return e.inst
	}
	return nil
}

// Invoke calls a method on a loaded plugin by ID.
func (m *Manager) Invoke(id, method string, input []byte) ([]byte, error) {
	m.mu.RLock()
	closed := m.closed
	entry := m.entries[id]
	m.mu.RUnlock()
	if closed {
		return nil, fmt.Errorf("plugin manager closed")
	}
	if entry == nil {
		return nil, fmt.Errorf("plugin %s not loaded", id)
	}
	entry.opMu.RLock()
	defer entry.opMu.RUnlock()
	m.mu.RLock()
	inst := entry.inst
	entryClosed := m.closed || entry.closed
	m.mu.RUnlock()
	if entryClosed || inst == nil {
		return nil, fmt.Errorf("plugin %s not loaded", id)
	}
	return inst.Invoke(method, input)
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
			HostCaps:     m.hostCaps,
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
			snap.Rail = meta.Rail
		} else if e.lastError != "" {
			snap.State = StateError
		} else {
			snap.State = StateDiscovered
		}
		out = append(out, snap)
	}
	return out
}

// Close deactivates and closes all loaded plugins. Safe to call multiple times.
func (m *Manager) Close() error {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil
	}
	m.closed = true
	entries := make([]*managedEntry, 0, len(m.order))
	for _, id := range m.order {
		if e := m.entries[id]; e != nil {
			entries = append(entries, e)
		}
	}
	m.mu.Unlock()

	var errs []error
	for _, e := range entries {
		e.opMu.Lock()
		m.mu.Lock()
		e.closed = true
		inst := e.inst
		m.mu.Unlock()
		if inst != nil {
			if err := inst.Close(); err != nil {
				errs = append(errs, err)
			}
		}
		e.opMu.Unlock()
	}
	return errors.Join(errs...)
}
