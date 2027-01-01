package menubar

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/pocketlake/tuck/internal/brand"
	"github.com/pocketlake/tuck/internal/config"
	"github.com/pocketlake/tuck/internal/plugin"
)

// globalControllerGen issues strictly monotonic non-zero generations across all
// MenuBar Plugin instances in this process so native tuck_menubar_set_controller_v2
// can deterministically reject stale enable calls without blocking newly created plugins.
var globalControllerGen atomic.Uint64

// Plugin implements Tuck's single-coordinator, three-zone macOS top menu bar organizer
// with conflict read-only protection, Tuck Bar floating reveal, and verified physical reordering.
type Plugin struct {
	callbacks         plugin.HostCallbacks
	enableNativeItems bool
	backend           NativeBackend
	deferNativeStart  bool

	// Configurable timings for fast deterministic unit tests.
	settleInterval    time.Duration
	settleMaxWait     time.Duration
	verifyDelay       time.Duration
	collapseDelay     time.Duration
	axTimeoutMs       int
	reconcileIdleMin  time.Duration
	reconcileDebounce time.Duration
	reconcileDefer    time.Duration
	moveIdleMin       time.Duration
	moveIdleMaxWait   time.Duration
	userMoveCooldown  time.Duration

	moveMu sync.Mutex // serializes physical Cmd+Drag / Tuck Bar click-through transactions

	mu                    sync.Mutex
	state                 plugin.PluginState
	cfg                   config.MenuBarConfig
	lifecycleGen          uint64 // incremented ONLY on Activate/StartNativeController/Deactivate/Close/Conflict/Disable transitions
	generation            uint64 // snapshot, refresh, and controller sync ordering generation
	hasGeometry           bool
	lastSnap              LiveSnapshot
	rawItems              []LiveMenuItem // pre-dedup / pre-empty-prune candidates so same-slot siblings & transient empties can re-verify
	liveItems             []LiveMenuItem
	axCache               map[uint32]AXIdentity
	iconCache             map[uint32]CapturedIcon
	emptyOnScreenWIDs     map[uint32]bool
	bridgeError           string
	nativeActive          bool
	temporaryReveal       bool // physical expansion until the controller restores the requested layout
	readOnlyConflict      bool
	alwaysHiddenCollapsed bool
	systemDragActive      bool
	uiDragActive          bool
	moveInFlight          bool
	previewVisible        bool
	trayVisible           bool
	fullScreen            bool
	tuckBar               TuckBarState
	metrics               TelemetryMetrics
	lastActionNote        string
	lastError             string

	// Active cancellation & lifecycle guards.
	moveCancel                 context.CancelFunc
	repairCancel               context.CancelFunc
	eventPumpStop              chan struct{}
	eventPumpDone              chan struct{}
	oldPumpDones               []chan struct{}
	activePumps                atomic.Int32
	minCtrlGen                 atomic.Uint64 // highest disable/close controller generation issued by this Plugin
	closed                     bool
	autoCollapseStop           *time.Timer
	autoCollapseGen            uint64
	reconcileTimer             *time.Timer
	reconcileGen               uint64
	reconcileDefers            int
	userMoveCooldownUntil      time.Time
	tuckBarBlurHiddenAt        time.Time
	tuckBarBlurWasAlwaysHidden bool
	tuckBarBlurGuard           time.Duration

	// Single-flight async coordination & saved-config auto-reconciliation.
	geomInFlight        bool
	axInFlight          bool
	iconInFlight        bool
	reconcileInFlight   bool
	repairInFlight      bool
	repairAttempts      int
	reconcileAttempted  map[string]Section
	reconcileFailCounts map[string]int
	preSysDragZones     map[uint32]Section
	preSysDragDisplayID uint32
	preSysDragValid     bool

	onStatusChange func(Status)
	onConfigChange func(config.MenuBarConfig)
	trayCompactor  func(compact bool)
}

// Meta returns declarative metadata for the MenuBar organizer plugin.
func Meta() plugin.PluginMeta {
	return plugin.PluginMeta{
		ID:           brand.MenuBarPluginID,
		Name:         "顶栏收纳",
		Version:      brand.Version,
		Description:  "三分区（常显 / 隐藏 / 始终隐藏）管理与独立悬浮栏 Tuck Bar，支持 60fps 拖拽排序与竞品只读冲突保护。",
		Track:        plugin.TrackBuiltin,
		SettingsKind: "menubar",
		Capabilities: []string{"NSStatusItem", "CGWindowList", "AXExtrasMenuBar", "tuck-bar", "three-zone", "auto-collapse"},
		HostCaps:     plugin.DefaultHostCapabilities(),
		Rail: plugin.RailDescriptor{
			ShortLabel: "顶栏",
			IconName:   "panel-top",
			AccentKey:  "mint",
			StageMode:  "menubar",
		},
	}
}

// New creates a new MenuBar organizer plugin using the platform native backend.
// Pass enableNativeItems=false in headless nsgotest runs to avoid mutating the real NSStatusBar.
func New(callbacks plugin.HostCallbacks, enableNativeItems bool) *Plugin {
	return NewWithBackend(callbacks, enableNativeItems, newDefaultNativeBackend())
}

// NewWithBackend creates a MenuBar organizer plugin with an injectable NativeBackend (used in tests).
func NewWithBackend(callbacks plugin.HostCallbacks, enableNativeItems bool, backend NativeBackend) *Plugin {
	if backend == nil {
		backend = newDefaultNativeBackend()
	}
	return &Plugin{
		callbacks:             callbacks,
		enableNativeItems:     enableNativeItems,
		backend:               backend,
		settleInterval:        35 * time.Millisecond,
		settleMaxWait:         280 * time.Millisecond,
		verifyDelay:           120 * time.Millisecond,
		collapseDelay:         100 * time.Millisecond,
		axTimeoutMs:           800,
		reconcileIdleMin:      1200 * time.Millisecond,
		reconcileDebounce:     600 * time.Millisecond,
		reconcileDefer:        1500 * time.Millisecond,
		moveIdleMin:           120 * time.Millisecond,
		moveIdleMaxWait:       1200 * time.Millisecond,
		userMoveCooldown:      3 * time.Second,
		state:                 plugin.StateLoaded,
		cfg:                   config.DefaultMenuBarConfig(),
		axCache:               make(map[uint32]AXIdentity),
		iconCache:             make(map[uint32]CapturedIcon),
		emptyOnScreenWIDs:     make(map[uint32]bool),
		alwaysHiddenCollapsed: true,
		trayVisible:           true,
		tuckBarBlurGuard:      180 * time.Millisecond,
		reconcileAttempted:    make(map[string]Section),
		reconcileFailCounts:   make(map[string]int),
	}
}

// SetTuckBarBlurGuardForTests overrides the post-blur toggle guard window in unit tests.
func (p *Plugin) SetTuckBarBlurGuardForTests(d time.Duration) {
	p.mu.Lock()
	p.tuckBarBlurGuard = d
	p.mu.Unlock()
}

// SetDeferNativeStart defers creating NSStatusItems until StartNativeController is called.
func (p *Plugin) SetDeferNativeStart(deferStart bool) {
	p.mu.Lock()
	p.deferNativeStart = deferStart
	p.mu.Unlock()
}

// SetTimingForTests overrides wait durations for fast deterministic unit tests.
func (p *Plugin) SetTimingForTests(settlePoll, settleMax, verify, collapse time.Duration) {
	p.mu.Lock()
	p.settleInterval = settlePoll
	p.settleMaxWait = settleMax
	p.verifyDelay = verify
	p.collapseDelay = collapse
	p.reconcileDebounce = 0
	p.reconcileDefer = 10 * time.Millisecond
	p.moveIdleMin = 0
	p.moveIdleMaxWait = 50 * time.Millisecond
	p.userMoveCooldown = 0
	p.mu.Unlock()
}

// SetIdleTimingForTests overrides user-idle and reconcile gating durations for deterministic unit tests.
func (p *Plugin) SetIdleTimingForTests(reconcileIdle, reconcileDebounce, reconcileDefer, moveIdleMin, moveIdleMax time.Duration) {
	p.mu.Lock()
	p.reconcileIdleMin = reconcileIdle
	p.reconcileDebounce = reconcileDebounce
	p.reconcileDefer = reconcileDefer
	p.moveIdleMin = moveIdleMin
	p.moveIdleMaxWait = moveIdleMax
	p.mu.Unlock()
}

// SetUserMoveCooldownForTests overrides the post-manual-drag cooldown duration in unit tests.
func (p *Plugin) SetUserMoveCooldownForTests(d time.Duration) {
	p.mu.Lock()
	p.userMoveCooldown = d
	p.mu.Unlock()
}

// SetUIDragActive tracks whether the user is actively holding and dragging an icon inside Tuck's UI.
// While active, background reconciliation is strictly paused and any pending reconcile timer is cancelled.
func (p *Plugin) SetUIDragActive(active bool) {
	p.mu.Lock()
	p.uiDragActive = active
	if active {
		p.cancelReconcileTimerLocked()
		if p.repairCancel != nil {
			p.repairCancel()
			p.repairCancel = nil
		}
	}
	p.mu.Unlock()
	if !active {
		p.maybeScheduleReconcile("ui_drag_end")
	}
}

// IsMoveInFlight reports whether a physical Cmd+Drag transaction is currently executing.
func (p *Plugin) IsMoveInFlight() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.moveInFlight
}

// SetStatusListener registers a UI callback invoked when status updates.
func (p *Plugin) SetStatusListener(fn func(Status)) {
	p.mu.Lock()
	p.onStatusChange = fn
	p.mu.Unlock()
}

// SetConfigSyncListener registers a callback invoked when verified persistent changes update MenuBarConfig.
func (p *Plugin) SetConfigSyncListener(fn func(config.MenuBarConfig)) {
	p.mu.Lock()
	p.onConfigChange = fn
	p.mu.Unlock()
}

// SetTrayCompactor registers an optional host callback that temporarily strips Tuck's own tray
// title text during off-screen move recovery (and restores it unconditionally when done).
func (p *Plugin) SetTrayCompactor(fn func(compact bool)) {
	p.mu.Lock()
	p.trayCompactor = fn
	p.mu.Unlock()
}

// ClearError clears the last move/bridge error and transient action note (e.g. when the user
// dismisses the top notice banner).
func (p *Plugin) ClearError() {
	p.mu.Lock()
	changed := p.lastError != "" || p.lastActionNote != ""
	p.lastError = ""
	p.lastActionNote = ""
	listener := p.onStatusChange
	p.mu.Unlock()
	if changed {
		p.notifyStatus(listener)
	}
}

// SetPreviewVisible controls on-demand pixel capture: when false (and Tuck Bar is closed),
// zero pixel captures occur in the background.
func (p *Plugin) SetPreviewVisible(visible bool) {
	p.mu.Lock()
	changed := p.previewVisible != visible
	p.previewVisible = visible
	if changed && visible && len(p.emptyOnScreenWIDs) > 0 {
		// Allow any transiently empty on-screen item to re-verify when preview re-opens.
		p.emptyOnScreenWIDs = make(map[uint32]bool)
		if len(p.rawItems) > 0 {
			p.liveItems = FilterPhantomMenuItems(p.rawItems, p.lastSnap, p.emptyOnScreenWIDs)
			p.lastSnap.Items = cloneLiveItems(p.liveItems)
		}
	}
	gen := p.generation
	shouldCapture := visible && (len(p.rawItems) > 0 || len(p.liveItems) > 0)
	p.mu.Unlock()

	if changed && shouldCapture {
		p.captureVisibleIconsAsync(gen)
	}
}

// SetTrayVisibility feeds live desktop.Tray.Visible() and full-screen status into health detection.
func (p *Plugin) SetTrayVisibility(trayVisible, fullScreen bool) {
	p.mu.Lock()
	changed := p.trayVisible != trayVisible || p.fullScreen != fullScreen
	p.trayVisible = trayVisible
	p.fullScreen = fullScreen
	listener := p.onStatusChange
	p.mu.Unlock()
	if changed && listener != nil {
		p.notifyStatus(listener)
	}
}

func (p *Plugin) ID() string                 { return brand.MenuBarPluginID }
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
	if p.closed {
		p.mu.Unlock()
		return nil
	}
	p.state = plugin.StateActive
	p.cfg.Enabled = true
	p.repairAttempts = 0
	p.lifecycleGen++
	lifeGen := p.lifecycleGen
	p.generation++
	gen := p.generation
	enableNative := p.enableNativeItems && !p.deferNativeStart
	cfg := p.cfg.Clone()
	p.mu.Unlock()

	// Fast geometry-only probe FIRST so we detect external menu bar manager conflict
	// BEFORE ever mounting Tuck's own spacers!
	snap, err := p.probeGeometryAndApply(gen, false)
	readOnly := false
	if err == nil && enableNative {
		if snap.ConflictLevel == "confirmed" {
			p.enterReadOnlyConflictLocked(snap)
			readOnly = true
		} else {
			p.startEventPump(lifeGen)
			p.syncNativeControllerForLifecycle(lifeGen, false)
		}
	}
	p.mu.Lock()
	stillValid := !p.closed && p.state == plugin.StateActive && p.cfg.Enabled && p.lifecycleGen == lifeGen && !p.readOnlyConflict
	p.mu.Unlock()
	if stillValid && !readOnly && !cfg.Collapsed && cfg.AutoCollapse && cfg.ExpandMode == "inline" {
		p.scheduleAutoCollapse(cfg.AutoCollapseSec)
	}
	p.resolveAXAsync(gen)
	p.maybeCaptureIconsAsync(gen)
	return nil
}

// ActiveEventPumpCount returns the exact number of currently running event pump goroutines.
func (p *Plugin) ActiveEventPumpCount() int {
	return int(p.activePumps.Load())
}

func cloneLiveItems(in []LiveMenuItem) []LiveMenuItem {
	if len(in) == 0 {
		return nil
	}
	out := make([]LiveMenuItem, len(in))
	for i := range in {
		out[i] = in[i]
		if len(in[i].PNGData) > 0 {
			out[i].PNGData = slices.Clone(in[i].PNGData)
		}
	}
	return out
}

func cloneLiveSnapshot(s LiveSnapshot) LiveSnapshot {
	cp := s
	cp.Items = cloneLiveItems(s.Items)
	cp.ConflictManagers = slices.Clone(s.ConflictManagers)
	return cp
}

func (p *Plugin) getTimings() (settleInterval, settleMaxWait, verifyDelay, collapseDelay time.Duration) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.settleInterval, p.settleMaxWait, p.verifyDelay, p.collapseDelay
}

func (p *Plugin) notifyStatus(listener func(Status)) {
	if listener == nil {
		return
	}
	defer func() {
		if r := recover(); r != nil {
			fmt.Fprintf(os.Stderr, "[tuck] menubar status listener recovered panic: %v\n", r)
		}
	}()
	listener(p.Status())
}

func (p *Plugin) notifyConfig(listener func(config.MenuBarConfig), cfg config.MenuBarConfig) {
	if listener == nil {
		return
	}
	defer func() {
		if r := recover(); r != nil {
			fmt.Fprintf(os.Stderr, "[tuck] menubar config listener recovered panic: %v\n", r)
		}
	}()
	listener(cfg.Clone())
}

func (p *Plugin) spawnSafe(label string, fn func()) {
	go func() {
		defer func() {
			if r := recover(); r != nil {
				fmt.Fprintf(os.Stderr, "[tuck] menubar %s recovered panic: %v\n", label, r)
			}
		}()
		fn()
	}()
}

// StartNativeController mounts Tuck's native status items after Tuck's tray icon exists,
// strictly refusing to mount spacers if a confirmed external manager conflict is present.
func (p *Plugin) StartNativeController() {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return
	}
	p.deferNativeStart = false
	p.repairAttempts = 0
	active := p.state == plugin.StateActive && p.cfg.Enabled && !p.readOnlyConflict
	enableNative := p.enableNativeItems
	settleInterval := p.settleInterval
	p.lifecycleGen++
	lifeGen := p.lifecycleGen
	p.generation++
	gen := p.generation
	p.mu.Unlock()

	if !enableNative || !active {
		return
	}
	snap, err := p.probeGeometryAndApply(gen, false)
	if err == nil && snap.ConflictLevel == "confirmed" {
		p.enterReadOnlyConflictLocked(snap)
		return
	}
	// Check lifecycleGen (NOT snapshot generation) so concurrent RefreshLiveItems or TCC
	// notifications during the slow probe NEVER abort one-shot native controller startup.
	p.mu.Lock()
	stillValid := !p.closed && p.state == plugin.StateActive && p.cfg.Enabled && p.lifecycleGen == lifeGen && !p.readOnlyConflict
	cfg := p.cfg.Clone()
	p.mu.Unlock()
	if !stillValid {
		return
	}
	p.startEventPump(lifeGen)
	p.syncNativeControllerForLifecycle(lifeGen, false)
	if !cfg.Collapsed && cfg.AutoCollapse && cfg.ExpandMode == "inline" {
		p.scheduleAutoCollapse(cfg.AutoCollapseSec)
	}

	p.spawnSafe("startup-refresh", func() {
		if settleInterval > 0 {
			time.Sleep(settleInterval * 3)
		}
		p.mu.Lock()
		if p.closed || p.lifecycleGen != lifeGen || p.state != plugin.StateActive || !p.cfg.Enabled || p.readOnlyConflict {
			p.mu.Unlock()
			return
		}
		refreshGen := p.generation
		p.mu.Unlock()
		p.RefreshGeometry(refreshGen)
		p.resolveAXAsync(refreshGen)
		p.maybeScheduleReconcile("startup")
	})
}

func (p *Plugin) Deactivate() error {
	p.mu.Lock()
	p.state = plugin.StateDeactivated
	p.cfg.Enabled = false
	p.lifecycleGen++
	p.generation++
	ctrlGen := p.nextControllerGenLocked(true)
	p.cancelAutoCollapseLocked()
	p.cancelReconcileTimerLocked()
	if p.moveCancel != nil {
		p.moveCancel()
		p.moveCancel = nil
	}
	if p.repairCancel != nil {
		p.repairCancel()
		p.repairCancel = nil
	}
	p.alwaysHiddenCollapsed = true
	p.tuckBar.Open = false
	p.tuckBar.ShowAlwaysHidden = false
	p.tuckBar.BusyItemKey = ""
	p.systemDragActive = false
	p.uiDragActive = false
	wasNative := p.nativeActive
	p.nativeActive = false
	p.readOnlyConflict = false
	listener := p.onStatusChange
	p.mu.Unlock()

	p.stopEventPump(true)
	if wasNative || p.enableNativeItems {
		_ = p.applyNativeController(ControllerState{
			Enabled:    false,
			Generation: ctrlGen,
		})
	}
	p.notifyStatus(listener)
	return nil
}

func (p *Plugin) ApplyConfig(rawJSON json.RawMessage) error {
	if len(rawJSON) == 0 {
		return nil
	}
	var next config.MenuBarConfig
	if err := json.Unmarshal(rawJSON, &next); err != nil {
		return err
	}
	next.Normalize()

	p.mu.Lock()
	prev := p.cfg.Clone()
	p.cfg = next.Clone()
	settleInterval := p.settleInterval
	if !slices.Equal(prev.HiddenItems, next.HiddenItems) ||
		!slices.Equal(prev.AlwaysHiddenItems, next.AlwaysHiddenItems) ||
		prev.AlwaysHiddenEnabled != next.AlwaysHiddenEnabled {
		p.reconcileAttempted = make(map[string]Section)
		p.reconcileFailCounts = make(map[string]int)
	}
	if prev.Enabled != next.Enabled || prev.AlwaysHiddenEnabled != next.AlwaysHiddenEnabled {
		p.repairAttempts = 0
	}
	active := p.state == plugin.StateActive && next.Enabled
	enableNative := p.enableNativeItems && !p.deferNativeStart
	readOnly := p.readOnlyConflict
	wasOpen := p.tuckBar.Open
	if next.Collapsed || prev.ExpandMode != next.ExpandMode || !next.AlwaysHiddenEnabled {
		p.alwaysHiddenCollapsed = true
		p.cancelAutoCollapseLocked()
		p.tuckBar.Open = false
		p.tuckBar.ShowAlwaysHidden = false
	}
	var disableCtrlGen uint64
	shouldDisableNative := false
	if !next.Enabled {
		p.lifecycleGen++
		p.alwaysHiddenCollapsed = true
		p.cancelAutoCollapseLocked()
		p.cancelReconcileTimerLocked()
		if p.moveCancel != nil {
			p.moveCancel()
			p.moveCancel = nil
		}
		if p.repairCancel != nil {
			p.repairCancel()
			p.repairCancel = nil
		}
		p.tuckBar.Open = false
		p.tuckBar.ShowAlwaysHidden = false
	}
	if enableNative && (!active || readOnly) {
		wasNative := p.nativeActive
		p.nativeActive = false
		if wasNative || !next.Enabled {
			disableCtrlGen = p.nextControllerGenLocked(true)
			shouldDisableNative = true
		}
	}
	closedPanel := wasOpen && !p.tuckBar.Open
	lifeGen := p.lifecycleGen
	p.generation++
	gen := p.generation
	listener := p.onStatusChange
	p.mu.Unlock()

	if closedPanel {
		p.syncSeparatorExpandedVisual(false)
	}
	if enableNative {
		if active && !readOnly {
			p.startEventPump(lifeGen)
			p.syncNativeControllerForLifecycle(lifeGen, false)
			if prev.Collapsed != next.Collapsed || prev.AlwaysHiddenEnabled != next.AlwaysHiddenEnabled {
				p.spawnSafe("apply-config-refresh", func() {
					if settleInterval > 0 {
						time.Sleep(settleInterval * 3)
					}
					p.RefreshGeometry(gen)
				})
			}
		} else if shouldDisableNative {
			p.stopEventPump(true)
			_ = p.applyNativeController(ControllerState{Enabled: false, Generation: disableCtrlGen})
		}
	}

	if active && !readOnly && !next.Collapsed && next.AutoCollapse && next.ExpandMode == "inline" {
		p.scheduleAutoCollapse(next.AutoCollapseSec)
	}
	if active && !readOnly && enableNative &&
		(!slices.Equal(prev.HiddenItems, next.HiddenItems) ||
			!slices.Equal(prev.AlwaysHiddenItems, next.AlwaysHiddenItems) ||
			prev.AlwaysHiddenEnabled != next.AlwaysHiddenEnabled) {
		p.maybeScheduleReconcile("config_update")
	}
	p.notifyStatus(listener)
	return nil
}

func (p *Plugin) Invoke(method string, _ []byte) ([]byte, error) {
	switch method {
	case "get_status":
		return json.Marshal(p.Status())
	case "refresh_live_items":
		p.RefreshLiveItems()
		return json.Marshal(p.Status())
	case "toggle_collapsed":
		p.ToggleCollapsed()
		return json.Marshal(p.Status())
	default:
		return json.Marshal(p.Status())
	}
}

func (p *Plugin) Close() error {
	p.mu.Lock()
	p.closed = true
	p.lifecycleGen++
	_ = p.nextControllerGenLocked(true)
	p.mu.Unlock()
	return p.Deactivate()
}

func (p *Plugin) startEventPump(lifeGen uint64) {
	p.mu.Lock()
	if p.closed || p.state != plugin.StateActive || !p.cfg.Enabled || p.readOnlyConflict || (lifeGen != 0 && lifeGen != p.lifecycleGen) {
		p.mu.Unlock()
		return
	}
	if p.eventPumpStop != nil {
		p.mu.Unlock()
		return
	}
	if p.eventPumpDone != nil {
		p.oldPumpDones = append(p.oldPumpDones, p.eventPumpDone)
	}
	stopCh := make(chan struct{})
	doneCh := make(chan struct{})
	p.eventPumpStop = stopCh
	p.eventPumpDone = doneCh
	p.activePumps.Add(1)
	p.mu.Unlock()

	go func() {
		defer p.activePumps.Add(-1)
		defer close(doneCh)
		defer func() {
			if r := recover(); r != nil {
				fmt.Fprintf(os.Stderr, "[tuck] menubar event pump recovered panic: %v\n", r)
			}
		}()
		for {
			select {
			case <-stopCh:
				return
			default:
			}
			// Block without idle polling; stopEventPump() wakes WaitEvent immediately via WakeEvents().
			ev, ok := p.backend.WaitEvent(3600000)
			select {
			case <-stopCh:
				return
			default:
			}
			if !ok {
				continue
			}
			func() {
				defer func() {
					if r := recover(); r != nil {
						fmt.Fprintf(os.Stderr, "[tuck] menubar HandleNativeEvent recovered panic: %v\n", r)
					}
				}()
				p.HandleNativeEvent(ev)
			}()
		}
	}()
}

// stopEventPump signals the native event pump to exit. When wait is false, it
// returns immediately without waiting on doneCh so calling it from inside the
// event pump goroutine (e.g. layout_changed -> enterReadOnlyConflictLocked)
// can never self-deadlock. Deactivate/ApplyConfig pass wait=true to drain all
// pumps cleanly.
func (p *Plugin) stopEventPump(wait bool) {
	p.mu.Lock()
	stopCh := p.eventPumpStop
	p.eventPumpStop = nil
	var dones []chan struct{}
	if wait {
		if len(p.oldPumpDones) > 0 {
			dones = append(dones, p.oldPumpDones...)
			p.oldPumpDones = nil
		}
		if p.eventPumpDone != nil {
			dones = append(dones, p.eventPumpDone)
			p.eventPumpDone = nil
		}
	}
	p.mu.Unlock()
	if stopCh != nil {
		close(stopCh)
		p.backend.WakeEvents()
	}
	for _, ch := range dones {
		<-ch
	}
}

func (p *Plugin) enterReadOnlyConflictLocked(snap LiveSnapshot) {
	p.mu.Lock()
	wasNative := p.nativeActive
	p.readOnlyConflict = true
	p.lifecycleGen++
	p.generation++
	p.nativeActive = false
	p.alwaysHiddenCollapsed = true
	p.tuckBar.Open = false
	p.tuckBar.ShowAlwaysHidden = false
	p.cancelAutoCollapseLocked()
	p.cancelReconcileTimerLocked()
	if p.repairCancel != nil {
		p.repairCancel()
		p.repairCancel = nil
	}
	var disableCtrlGen uint64
	if wasNative {
		disableCtrlGen = p.nextControllerGenLocked(true)
	}
	p.lastActionNote = fmt.Sprintf("检测到外部菜单栏管理器（%s）· 已切入只读保护", strings.Join(snap.ConflictManagers, ", "))
	listener := p.onStatusChange
	p.mu.Unlock()

	// Non-blocking stop: this method can run on the event pump goroutine itself
	// via layout_changed -> RefreshGeometry -> enterReadOnlyConflictLocked.
	p.stopEventPump(false)
	if wasNative {
		_ = p.applyNativeController(ControllerState{Enabled: false, Generation: disableCtrlGen})
	}
	p.notifyStatus(listener)
}

func (p *Plugin) buildControllerStateLocked(gen uint64, showDragMarkers bool) ControllerState {
	// In Tuck Bar mode, original menu bar stays cleanly collapsed while Tuck Bar renders hidden items;
	// during system Cmd+Drag (showDragMarkers=true), always expand both boundaries so user can drop freely.
	hiddenCollapsed := p.cfg.Collapsed && !showDragMarkers
	alwaysHiddenCollapsed := p.alwaysHiddenCollapsed && !showDragMarkers
	if p.cfg.ExpandMode == "tuck_bar" && !showDragMarkers && p.tuckBar.BusyItemKey == "" {
		hiddenCollapsed = true
		alwaysHiddenCollapsed = true
	}
	p.nativeActive = true
	p.temporaryReveal = false
	return ControllerState{
		Enabled:               true,
		HiddenCollapsed:       hiddenCollapsed,
		AlwaysHiddenEnabled:   p.cfg.AlwaysHiddenEnabled,
		AlwaysHiddenCollapsed: alwaysHiddenCollapsed,
		ShowDragMarkers:       showDragMarkers,
		Style:                 p.cfg.SeparatorStyle,
		Trigger:               p.cfg.ExpandTrigger,
		HoverDelayMs:          p.cfg.HoverDelayMs,
		Generation:            gen,
	}
}

// nextControllerGenLocked allocates a globally monotonic non-zero native controller generation.
// When isDisable is true, it also advances minCtrlGen so any in-flight stale enable call with an
// older generation is rejected before dispatch and re-disabled if it raced concurrently.
func (p *Plugin) nextControllerGenLocked(isDisable bool) uint64 {
	g := globalControllerGen.Add(1)
	if isDisable {
		for {
			cur := p.minCtrlGen.Load()
			if g <= cur || p.minCtrlGen.CompareAndSwap(cur, g) {
				break
			}
		}
	}
	return g
}

func (p *Plugin) applyNativeController(st ControllerState) error {
	if st.Enabled {
		if st.Generation != 0 && st.Generation < p.minCtrlGen.Load() {
			return nil
		}
		err := p.backend.SetController(st)
		// Post-check defense-in-depth: if a concurrent Close/Deactivate/Disable issued a newer
		// disable generation while this enable call was in flight, immediately re-assert disable
		// so even non-generation-aware backends can never retain a ghost status item.
		if disableGen := p.minCtrlGen.Load(); st.Generation != 0 && st.Generation < disableGen {
			_ = p.backend.SetController(ControllerState{
				Enabled:    false,
				Generation: disableGen,
			})
		}
		return err
	}
	return p.backend.SetController(st)
}

func (p *Plugin) syncNativeControllerForLifecycle(lifeGen uint64, showDragMarkers bool) {
	p.mu.Lock()
	if p.closed || (lifeGen != 0 && lifeGen != p.lifecycleGen) || p.state != plugin.StateActive || !p.cfg.Enabled || p.readOnlyConflict {
		p.mu.Unlock()
		return
	}
	st := p.buildControllerStateLocked(p.nextControllerGenLocked(false), showDragMarkers)
	p.mu.Unlock()

	_ = p.applyNativeController(st)
}

func (p *Plugin) syncNativeController(gen uint64, showDragMarkers bool) {
	p.mu.Lock()
	if p.closed || gen != p.generation || p.state != plugin.StateActive || !p.cfg.Enabled || p.readOnlyConflict {
		p.mu.Unlock()
		return
	}
	st := p.buildControllerStateLocked(p.nextControllerGenLocked(false), showDragMarkers)
	p.mu.Unlock()

	_ = p.applyNativeController(st)
}

// HandleNativeEvent processes ordered native events (toggle/show/hide/sys_drag/mouse_left_bar/layout_changed/applied).
func (p *Plugin) HandleNativeEvent(ev NativeEvent) {
	now := time.Now()
	p.mu.Lock()
	if p.state != plugin.StateActive || !p.cfg.Enabled {
		p.mu.Unlock()
		return
	}
	p.metrics.LastInputAt = now
	readOnly := p.readOnlyConflict
	expandMode := p.cfg.ExpandMode
	autoCollapse := p.cfg.AutoCollapse
	autoSec := p.cfg.AutoCollapseSec
	gen := p.generation
	p.mu.Unlock()

	if readOnly && ev.Type != "layout_changed" {
		return
	}

	switch ev.Type {
	case "applied":
		p.mu.Lock()
		if !p.metrics.LastInputAt.IsZero() {
			p.metrics.LastNativeAppliedMs = time.Since(p.metrics.LastInputAt).Milliseconds()
		}
		p.mu.Unlock()
	case "toggle":
		if expandMode == "tuck_bar" {
			p.ToggleTuckBarSection(ev.AnchorX, ev.AnchorY, ev.DisplayID, false, ev.Source == "click")
		} else {
			p.ToggleCollapsed()
		}
	case "toggle_always_hidden":
		if expandMode == "tuck_bar" {
			fromClick := ev.Source == "" || ev.Source == "option_click" || ev.Source == "click"
			p.ToggleTuckBarSection(ev.AnchorX, ev.AnchorY, ev.DisplayID, true, fromClick)
		} else {
			p.ToggleAlwaysHiddenCollapsed()
		}
	case "show":
		if expandMode == "tuck_bar" {
			p.OpenTuckBar(ev.AnchorX, ev.AnchorY, ev.DisplayID)
		} else {
			p.SetCollapsed(false)
		}
	case "hide":
		if expandMode == "tuck_bar" {
			p.CloseTuckBar()
		} else {
			p.SetCollapsed(true)
		}
	case "mouse_left_bar":
		// Start full auto-collapse countdown strictly AFTER the pointer leaves the top menu bar!
		p.mu.Lock()
		collapsed := p.cfg.Collapsed
		tempReveal := p.temporaryReveal
		p.mu.Unlock()
		if (!collapsed && autoCollapse && expandMode == "inline") || tempReveal {
			p.scheduleAutoCollapse(autoSec)
		}
	case "sys_drag_start":
		// System Cmd+Drag in macOS top menu bar: expand spacers & display crisp boundary markers.
		p.mu.Lock()
		p.systemDragActive = true
		p.tuckBar.Open = false
		p.tuckBar.ShowAlwaysHidden = false
		p.cancelAutoCollapseLocked()
		p.cancelReconcileTimerLocked()
		if p.repairCancel != nil {
			p.repairCancel()
			p.repairCancel = nil
		}
		p.preSysDragDisplayID = p.lastSnap.DisplayID
		p.preSysDragValid = p.hasGeometry && p.areBoundariesCompleteAndOrderedLocked(p.lastSnap)
		p.preSysDragZones = make(map[uint32]Section, len(p.liveItems))
		for _, it := range p.liveItems {
			if it.WindowID != 0 {
				p.preSysDragZones[it.WindowID] = Section(it.Zone)
			}
		}
		p.generation++
		nextGen := p.generation
		listener := p.onStatusChange
		p.mu.Unlock()
		p.syncNativeController(nextGen, true)
		p.notifyStatus(listener)
	case "sys_drag_end":
		p.mu.Lock()
		p.systemDragActive = false
		if p.userMoveCooldown > 0 {
			p.userMoveCooldownUntil = time.Now().Add(p.userMoveCooldown)
		}
		preZones := p.preSysDragZones
		preDisplayID := p.preSysDragDisplayID
		preValid := p.preSysDragValid
		p.preSysDragZones = nil
		p.preSysDragDisplayID = 0
		p.preSysDragValid = false
		p.generation++
		nextGen := p.generation
		lifeGen := p.lifecycleGen
		settleInterval := p.settleInterval
		listener := p.onStatusChange
		p.mu.Unlock()
		p.syncNativeController(nextGen, false)
		p.spawnSafe("sys-drag-end-refresh", func() {
			p.handleSysDragEndSettled(nextGen, lifeGen, preDisplayID, preValid, preZones, settleInterval)
		})
		p.notifyStatus(listener)
	case "layout_changed":
		p.RefreshGeometry(gen)
	}
}

// =========================================================================
// Snapshot / Geometry Fast-Path + Bounded AX + On-Demand Icon Capture
// =========================================================================

func (p *Plugin) probeGeometryAndApply(gen uint64, allowStale bool) (LiveSnapshot, error) {
	t0 := time.Now()
	snap, err := p.backend.ProbeGeometry()
	if err != nil {
		p.mu.Lock()
		if allowStale || gen == p.generation {
			p.bridgeError = err.Error()
			p.lastError = "原生顶栏桥接不可用：" + err.Error()
		}
		listener := p.onStatusChange
		p.mu.Unlock()
		p.notifyStatus(listener)
		return LiveSnapshot{}, err
	}

	p.applyGeometrySnapshot(snap, gen, allowStale, time.Since(t0).Milliseconds())
	return cloneLiveSnapshot(snap), nil
}

// ApplyExternalSnapshotForTest allows unit tests to inject a snapshot with a specific generation to verify stale rejection.
func (p *Plugin) ApplyExternalSnapshotForTest(snap LiveSnapshot, gen uint64) bool {
	return p.applyGeometrySnapshot(snap, gen, false, 0)
}

func normalizeProbeSnapshot(snap LiveSnapshot) LiveSnapshot {
	snap = cloneLiveSnapshot(snap)
	snap.SpacerOrderValid = IsSpacerOrderValid(snap)
	snap.AlwaysHiddenOrderValid = IsAlwaysHiddenOrderValid(snap)
	for i := range snap.Items {
		centerX := snap.Items[i].X + snap.Items[i].Width/2
		snap.Items[i].Zone = ClassifyZone(centerX, snap, snap.Items[i].OnScreen)
	}
	return snap
}

func (p *Plugin) applyGeometrySnapshot(snap LiveSnapshot, gen uint64, allowStale bool, elapsedMs int64) bool {
	// Deep-copy snapshot immediately so caller's snap, p.lastSnap, and p.liveItems
	// never alias the same backing slice under concurrent AX/icon updates.
	snap = normalizeProbeSnapshot(snap)

	p.mu.Lock()
	if !allowStale && gen < p.generation {
		p.metrics.StaleSnapshotsDropped++
		p.mu.Unlock()
		return false
	}

	prevAXTrusted := p.hasGeometry && p.lastSnap.AccessibilityTrusted
	prevScreenCap := p.hasGeometry && p.lastSnap.ScreenCaptureAccess

	p.bridgeError = ""
	p.hasGeometry = true
	p.lastSnap = cloneLiveSnapshot(snap)
	p.metrics.LastLayoutStableMs = elapsedMs

	axJustGranted := !prevAXTrusted && snap.AccessibilityTrusted
	screenJustGranted := !prevScreenCap && snap.ScreenCaptureAccess
	if axJustGranted {
		p.reconcileAttempted = make(map[string]Section)
		p.reconcileFailCounts = make(map[string]int)
		if strings.Contains(p.lastError, "辅助功能") {
			p.lastError = ""
		}
	}

	// If Screen Recording was revoked, drop cached real pixels and empty-on-screen flags immediately.
	if !snap.ScreenCaptureAccess {
		if len(p.iconCache) > 0 {
			p.iconCache = make(map[uint32]CapturedIcon)
			go p.backend.ClearIconCache()
		}
		if len(p.emptyOnScreenWIDs) > 0 {
			p.emptyOnScreenWIDs = make(map[uint32]bool)
		}
	}

	// Merge cached AX identities and cached icons onto freshly discovered items.
	for i := range snap.Items {
		wid := snap.Items[i].WindowID
		if ax, ok := p.axCache[wid]; ok {
			if snap.Items[i].BundleID == "" {
				snap.Items[i].BundleID = ax.BundleID
			}
			if snap.Items[i].AppName == "" {
				snap.Items[i].AppName = ax.AppName
			}
			if snap.Items[i].Badge == "" && strings.TrimSpace(ax.Title) != "" {
				snap.Items[i].Badge = strings.TrimSpace(ax.Title)
			}
			if ax.AppName != "" && ax.AppName != "Control Center" && (snap.Items[i].Owner == "" || snap.Items[i].Owner == "Control Center") {
				snap.Items[i].Owner = ax.AppName
			}
		}
		if len(snap.Items[i].PNGData) == 0 {
			if ic, ok := p.iconCache[wid]; ok && len(ic.PNGData) > 0 {
				snap.Items[i].PNGData = slices.Clone(ic.PNGData)
				snap.Items[i].HasRealPixels = ic.HasRealPixels
				snap.Items[i].PixelSource = ic.Source
			}
		}
	}

	p.rawItems = cloneLiveItems(snap.Items)
	snap.Items = FilterPhantomMenuItems(p.rawItems, snap, p.emptyOnScreenWIDs)
	p.lastSnap = cloneLiveSnapshot(snap)
	p.liveItems = cloneLiveItems(snap.Items)
	if snap.ConflictLevel == "confirmed" {
		p.readOnlyConflict = true
		p.tuckBar.Open = false
	} else if p.readOnlyConflict && snap.ConflictLevel == "none" {
		p.readOnlyConflict = false
	}
	if p.tuckBar.Open {
		p.tuckBar.Items = p.collectTuckBarItemsLocked()
	}

	listener := p.onStatusChange
	shouldReconcile := axJustGranted || (snap.AccessibilityTrusted && p.hasPendingReconcileWorkLocked())
	shouldRepair := p.shouldScheduleControlRepairLocked(snap)
	lifeGen := p.lifecycleGen
	curGen := p.generation
	p.mu.Unlock()

	if axJustGranted {
		p.resolveAXAsync(curGen)
	}
	if screenJustGranted {
		p.maybeCaptureIconsAsync(curGen)
	}
	if shouldRepair {
		p.scheduleControlOrderRepairAsync(lifeGen)
	}
	if shouldReconcile {
		reason := "snapshot"
		if axJustGranted {
			reason = "accessibility_granted"
		}
		p.maybeScheduleReconcile(reason)
	}

	p.notifyStatus(listener)
	return true
}

// RefreshGeometry runs the fast geometry-only path (zero AX, zero pixel capture, zero disk).
func (p *Plugin) RefreshGeometry(gen uint64) []LiveMenuItem {
	p.mu.Lock()
	if p.geomInFlight {
		p.mu.Unlock()
		return p.Status().LiveItems
	}
	p.geomInFlight = true
	if gen == 0 {
		gen = p.generation
	}
	p.mu.Unlock()

	defer func() {
		p.mu.Lock()
		p.geomInFlight = false
		p.mu.Unlock()
	}()

	snap, err := p.probeGeometryAndApply(gen, false)
	if err == nil && snap.ConflictLevel == "confirmed" {
		p.enterReadOnlyConflictLocked(snap)
	}
	return p.Status().LiveItems
}

// RefreshLiveItems runs fast geometry refresh, triggers bounded async AX identity resolution,
// and triggers on-demand icon capture ONLY when preview or Tuck Bar is visible.
func (p *Plugin) RefreshLiveItems() []LiveMenuItem {
	p.mu.Lock()
	p.generation++
	gen := p.generation
	// Clear transient empty-on-screen flags on explicit refresh so any item that blinked blank
	// or recovered can be re-captured and never stays permanently missing.
	if len(p.emptyOnScreenWIDs) > 0 {
		p.emptyOnScreenWIDs = make(map[uint32]bool)
	}
	p.mu.Unlock()

	items := p.RefreshGeometry(gen)
	p.resolveAXAsync(gen)
	p.maybeCaptureIconsAsync(gen)
	return items
}

func (p *Plugin) resolveAXAsync(gen uint64) {
	p.mu.Lock()
	if p.axInFlight || p.state == plugin.StateDeactivated {
		p.mu.Unlock()
		return
	}
	p.axInFlight = true
	timeoutMs := p.axTimeoutMs
	p.mu.Unlock()

	p.spawnSafe("resolve-ax", func() {
		defer func() {
			p.mu.Lock()
			p.axInFlight = false
			p.mu.Unlock()
		}()
		t0 := time.Now()
		identities, err := p.backend.ResolveAXIdentities(timeoutMs)
		if err != nil || len(identities) == 0 {
			return
		}
		p.mu.Lock()
		if gen != p.generation {
			p.metrics.StaleSnapshotsDropped++
			p.mu.Unlock()
			return
		}
		for wid, id := range identities {
			p.axCache[wid] = id
		}
		needIconRefresh := false
		if len(p.rawItems) == 0 && len(p.liveItems) > 0 {
			p.rawItems = cloneLiveItems(p.liveItems)
		}
		for i := range p.rawItems {
			wid := p.rawItems[i].WindowID
			if ax, ok := identities[wid]; ok {
				prevBundle := p.rawItems[i].BundleID
				prevApp := p.rawItems[i].AppName
				if ax.BundleID != "" {
					p.rawItems[i].BundleID = ax.BundleID
				}
				if ax.AppName != "" {
					p.rawItems[i].AppName = ax.AppName
					if ax.AppName != "Control Center" {
						p.rawItems[i].Owner = ax.AppName
					}
				}
				if strings.TrimSpace(ax.Title) != "" {
					p.rawItems[i].Badge = strings.TrimSpace(ax.Title)
				}
				identityImproved := (prevBundle == "" || strings.EqualFold(prevBundle, "com.apple.controlcenter")) &&
					ax.BundleID != "" && !strings.EqualFold(ax.BundleID, "com.apple.controlcenter") ||
					(prevApp == "" || strings.EqualFold(prevApp, "Control Center")) &&
						ax.AppName != "" && !strings.EqualFold(ax.AppName, "Control Center")
				if identityImproved && !p.rawItems[i].HasRealPixels {
					delete(p.iconCache, wid)
					p.rawItems[i].PNGData = nil
					needIconRefresh = true
				}
			}
		}
		p.liveItems = FilterPhantomMenuItems(p.rawItems, p.lastSnap, p.emptyOnScreenWIDs)
		p.lastSnap.Items = cloneLiveItems(p.liveItems)
		if p.tuckBar.Open {
			p.tuckBar.Items = p.collectTuckBarItemsLocked()
		}
		p.metrics.LastAXResolveMs = time.Since(t0).Milliseconds()
		shouldReconcile := p.hasPendingReconcileWorkLocked()
		listener := p.onStatusChange
		p.mu.Unlock()
		if needIconRefresh {
			p.maybeCaptureIconsAsync(gen)
		}
		if shouldReconcile {
			p.maybeScheduleReconcile("ax_resolved")
		}
		p.notifyStatus(listener)
	})
}

func (p *Plugin) maybeCaptureIconsAsync(gen uint64) {
	p.mu.Lock()
	visible := p.previewVisible || p.tuckBar.Open
	p.mu.Unlock()
	if !visible {
		return // Strict invariant: zero pixel capture when neither settings page nor Tuck Bar is visible!
	}
	p.captureVisibleIconsAsync(gen)
}

func (p *Plugin) captureVisibleIconsAsync(gen uint64) {
	p.mu.Lock()
	if p.iconInFlight || (!p.previewVisible && !p.tuckBar.Open) {
		p.mu.Unlock()
		return
	}
	candidates := p.rawItems
	if len(candidates) == 0 {
		candidates = p.liveItems
	}
	dirtyWIDs := make([]uint32, 0, len(candidates))
	seenWID := make(map[uint32]struct{}, len(candidates))
	for _, it := range candidates {
		if it.WindowID == 0 {
			continue
		}
		if _, dup := seenWID[it.WindowID]; dup {
			continue
		}
		if IsPhantomMenuItem(it, p.lastSnap) {
			continue
		}
		if p.emptyOnScreenWIDs[it.WindowID] {
			continue
		}
		if ic, ok := p.iconCache[it.WindowID]; !ok || len(ic.PNGData) == 0 ||
			(!ic.HasRealPixels && it.OnScreen && p.lastSnap.ScreenCaptureAccess) {
			seenWID[it.WindowID] = struct{}{}
			dirtyWIDs = append(dirtyWIDs, it.WindowID)
		}
	}
	if len(dirtyWIDs) == 0 {
		p.mu.Unlock()
		return
	}
	p.iconInFlight = true
	p.metrics.PixelCaptureRequests++
	p.mu.Unlock()

	p.spawnSafe("capture-icons", func() {
		defer func() {
			p.mu.Lock()
			p.iconInFlight = false
			p.mu.Unlock()
		}()
		t0 := time.Now()
		res, err := p.backend.CaptureIcons(dirtyWIDs)
		if err != nil {
			return
		}
		p.mu.Lock()
		if gen != p.generation {
			p.metrics.StaleSnapshotsDropped++
			p.mu.Unlock()
			return
		}
		if !res.ScreenCaptureAccess {
			p.iconCache = make(map[uint32]CapturedIcon)
			p.emptyOnScreenWIDs = make(map[uint32]bool)
		}
		if len(p.rawItems) == 0 && len(p.liveItems) > 0 {
			p.rawItems = cloneLiveItems(p.liveItems)
		}
		for wid, ic := range res.Icons {
			if ic.HasRealPixels {
				delete(p.emptyOnScreenWIDs, wid)
			} else if res.ScreenCaptureAccess && ic.EmptyOnScreen {
				p.emptyOnScreenWIDs[wid] = true
			}
			if len(ic.PNGData) > 0 {
				icCopy := ic
				icCopy.PNGData = slices.Clone(ic.PNGData)
				p.iconCache[wid] = icCopy
			}
		}
		for i := range p.rawItems {
			if ic, ok := res.Icons[p.rawItems[i].WindowID]; ok && len(ic.PNGData) > 0 {
				p.rawItems[i].PNGData = slices.Clone(ic.PNGData)
				p.rawItems[i].HasRealPixels = ic.HasRealPixels
				p.rawItems[i].PixelSource = ic.Source
			}
		}
		p.lastSnap.ScreenCaptureAccess = res.ScreenCaptureAccess
		p.liveItems = FilterPhantomMenuItems(p.rawItems, p.lastSnap, p.emptyOnScreenWIDs)
		p.lastSnap.Items = cloneLiveItems(p.liveItems)
		if p.tuckBar.Open {
			p.tuckBar.Items = p.collectTuckBarItemsLocked()
		}
		p.metrics.LastPixelCaptureMs = time.Since(t0).Milliseconds()
		listener := p.onStatusChange
		p.mu.Unlock()
		p.notifyStatus(listener)
	})
}

// =========================================================================
// Collapse / Expand & Tuck Bar (Floating Hidden Bar + Temporary Reveal Click)
// =========================================================================

// SetCollapsed explicitly sets desired collapsed state (transient, does NOT write disk).
func (p *Plugin) SetCollapsed(collapsed bool) bool {
	p.mu.Lock()
	if p.readOnlyConflict {
		cur := p.cfg.Collapsed
		p.mu.Unlock()
		return cur
	}
	p.cfg.Collapsed = collapsed
	p.generation++
	gen := p.generation
	autoCollapse := p.cfg.AutoCollapse
	autoSec := p.cfg.AutoCollapseSec
	expandMode := p.cfg.ExpandMode
	nativeOn := p.nativeActive
	settleInterval := p.settleInterval
	closedPanel := collapsed && p.tuckBar.Open
	if collapsed {
		p.alwaysHiddenCollapsed = true
		p.cancelAutoCollapseLocked()
		p.tuckBar.Open = false
		p.tuckBar.ShowAlwaysHidden = false
	}
	listener := p.onStatusChange
	p.mu.Unlock()

	if closedPanel {
		p.syncSeparatorExpandedVisual(false)
	}
	if nativeOn {
		p.syncNativeController(gen, false)
		p.spawnSafe("set-collapsed-refresh", func() {
			if settleInterval > 0 {
				time.Sleep(settleInterval * 2)
			}
			p.RefreshGeometry(gen)
		})
	}
	if !collapsed && autoCollapse && expandMode == "inline" && !p.backend.IsMouseInBar() {
		p.scheduleAutoCollapse(autoSec)
	}
	p.notifyStatus(listener)
	return collapsed
}

// ToggleCollapsed flips between collapsed and expanded states without disk churn.
func (p *Plugin) ToggleCollapsed() bool {
	p.mu.Lock()
	next := !p.cfg.Collapsed
	p.mu.Unlock()
	return p.SetCollapsed(next)
}

// SetAlwaysHiddenCollapsed expands or collapses the 3rd ("Always-Hidden") zone in inline mode.
// Expanding Always-Hidden also temporarily expands the Hidden zone so deep-hidden icons can slide on-screen.
func (p *Plugin) SetAlwaysHiddenCollapsed(collapsed bool) bool {
	p.mu.Lock()
	if p.readOnlyConflict || !p.cfg.AlwaysHiddenEnabled {
		cur := p.alwaysHiddenCollapsed
		p.mu.Unlock()
		return cur
	}
	p.alwaysHiddenCollapsed = collapsed
	if !collapsed {
		p.cfg.Collapsed = false
	}
	p.generation++
	gen := p.generation
	autoCollapse := p.cfg.AutoCollapse
	autoSec := p.cfg.AutoCollapseSec
	expandMode := p.cfg.ExpandMode
	nativeOn := p.nativeActive
	settleInterval := p.settleInterval
	listener := p.onStatusChange
	p.mu.Unlock()

	if nativeOn {
		p.syncNativeController(gen, false)
		p.spawnSafe("set-ah-collapsed-refresh", func() {
			if settleInterval > 0 {
				time.Sleep(settleInterval * 2)
			}
			p.RefreshGeometry(gen)
		})
	}
	if !collapsed && autoCollapse && expandMode == "inline" && !p.backend.IsMouseInBar() {
		p.scheduleAutoCollapse(autoSec)
	}
	p.notifyStatus(listener)
	return collapsed
}

// ToggleAlwaysHiddenCollapsed flips the inline Always-Hidden zone reveal state.
func (p *Plugin) ToggleAlwaysHiddenCollapsed() bool {
	p.mu.Lock()
	next := !p.alwaysHiddenCollapsed
	p.mu.Unlock()
	return p.SetAlwaysHiddenCollapsed(next)
}

// OpenTuckBar opens the floating Tuck Bar panel anchored beneath the menu bar separator
// while keeping the real macOS menu bar clean & collapsed.
func (p *Plugin) OpenTuckBar(anchorX, anchorY int, displayID uint32) {
	p.OpenTuckBarSection(anchorX, anchorY, displayID, false)
}

// OpenTuckBarSection opens the floating Tuck Bar panel directly on either Hidden or Always-Hidden.
func (p *Plugin) OpenTuckBarSection(anchorX, anchorY int, displayID uint32, showAlwaysHidden bool) {
	p.mu.Lock()
	if p.state != plugin.StateActive || !p.cfg.Enabled {
		p.mu.Unlock()
		return
	}
	p.tuckBar.Open = true
	p.tuckBar.ShowAlwaysHidden = showAlwaysHidden && p.cfg.AlwaysHiddenEnabled
	p.tuckBarBlurHiddenAt = time.Time{}
	p.tuckBarBlurWasAlwaysHidden = false
	if anchorX != 0 || anchorY != 0 {
		p.tuckBar.AnchorX = anchorX
		p.tuckBar.AnchorY = anchorY
		p.tuckBar.DisplayID = displayID
	}
	p.tuckBar.Notice = ""
	p.tuckBar.Items = p.collectTuckBarItemsLocked()
	gen := p.generation
	listener := p.onStatusChange
	p.mu.Unlock()

	p.captureVisibleIconsAsync(gen)
	p.syncSeparatorExpandedVisual(true)
	p.notifyStatus(listener)
}

func (p *Plugin) syncSeparatorExpandedVisual(expanded bool) {
	type separatorVisualBackend interface {
		SetSeparatorExpanded(expanded bool)
	}
	if b, ok := p.backend.(separatorVisualBackend); ok {
		b.SetSeparatorExpanded(expanded)
	}
}

// CloseTuckBar dismisses the floating Tuck Bar panel cleanly.
func (p *Plugin) CloseTuckBar() {
	p.mu.Lock()
	wasOpen := p.tuckBar.Open
	p.tuckBar.Open = false
	p.tuckBar.ShowAlwaysHidden = false
	p.tuckBarBlurHiddenAt = time.Time{}
	p.tuckBarBlurWasAlwaysHidden = false
	listener := p.onStatusChange
	p.mu.Unlock()
	if wasOpen {
		p.syncSeparatorExpandedVisual(false)
		p.notifyStatus(listener)
	}
}

// NotifyTuckBarHiddenByBlur synchronizes internal Tuck Bar open state when the native
// HideOnBlur floating panel dismisses after clicking outside or losing focus.
func (p *Plugin) NotifyTuckBarHiddenByBlur() {
	p.mu.Lock()
	wasOpen := p.tuckBar.Open
	wasAH := p.tuckBar.ShowAlwaysHidden
	p.tuckBar.Open = false
	p.tuckBar.ShowAlwaysHidden = false
	if wasOpen {
		p.tuckBarBlurHiddenAt = time.Now()
		p.tuckBarBlurWasAlwaysHidden = wasAH
	}
	listener := p.onStatusChange
	p.mu.Unlock()
	if wasOpen {
		p.syncSeparatorExpandedVisual(false)
		p.notifyStatus(listener)
	}
}

func (p *Plugin) consumeBlurGuardLocked(wantAlwaysHidden bool, fromClick bool) bool {
	if p.tuckBar.Open || !fromClick || p.tuckBarBlurGuard <= 0 || p.tuckBarBlurHiddenAt.IsZero() {
		return false
	}
	if time.Since(p.tuckBarBlurHiddenAt) < p.tuckBarBlurGuard && p.tuckBarBlurWasAlwaysHidden == wantAlwaysHidden {
		p.tuckBarBlurHiddenAt = time.Time{}
		p.tuckBarBlurWasAlwaysHidden = false
		return true
	}
	return false
}

// ToggleTuckBarSection toggles Tuck Bar for either Hidden (showAlwaysHidden=false) or
// Always-Hidden (showAlwaysHidden=true), sharing the same-section HideOnBlur debounce guard
// across native menu bar clicks (click / option_click) and UI toggle controls.
func (p *Plugin) ToggleTuckBarSection(anchorX, anchorY int, displayID uint32, showAlwaysHidden bool, fromClick bool) bool {
	p.mu.Lock()
	wantAH := showAlwaysHidden && p.cfg.AlwaysHiddenEnabled
	if p.consumeBlurGuardLocked(wantAH, fromClick) {
		p.mu.Unlock()
		return false
	}
	alreadyOpenSame := p.tuckBar.Open && p.tuckBar.ShowAlwaysHidden == wantAH
	p.mu.Unlock()
	if alreadyOpenSame {
		p.CloseTuckBar()
		return false
	}
	p.OpenTuckBarSection(anchorX, anchorY, displayID, wantAH)
	return true
}

// NotifyAccessibilityGranted triggers an immediate geometry probe, AX identity refresh,
// and first-pass hidden-zone reconciliation once macOS Accessibility TCC becomes active
// (no process restart required).
func (p *Plugin) NotifyAccessibilityGranted() {
	p.mu.Lock()
	if p.state != plugin.StateActive || !p.cfg.Enabled {
		p.mu.Unlock()
		return
	}
	p.reconcileAttempted = make(map[string]Section)
	p.reconcileFailCounts = make(map[string]int)
	if strings.Contains(p.lastError, "辅助功能") {
		p.lastError = ""
	}
	p.generation++
	gen := p.generation
	p.mu.Unlock()

	p.spawnSafe("ax-granted-refresh", func() {
		p.RefreshGeometry(gen)
		p.resolveAXAsync(gen)
		p.maybeScheduleReconcile("accessibility_granted")
	})
}

// NotifyScreenCaptureGranted refreshes geometry & triggers on-demand 2x icon capture once
// macOS Screen Recording TCC becomes active (no process restart required).
func (p *Plugin) NotifyScreenCaptureGranted() {
	p.mu.Lock()
	if p.state != plugin.StateActive || !p.cfg.Enabled {
		p.mu.Unlock()
		return
	}
	p.generation++
	gen := p.generation
	p.mu.Unlock()

	p.spawnSafe("sc-granted-refresh", func() {
		p.RefreshGeometry(gen)
		p.maybeCaptureIconsAsync(gen)
	})
}

func (p *Plugin) cancelReconcileTimerLocked() {
	p.reconcileGen++
	if p.reconcileTimer != nil {
		p.reconcileTimer.Stop()
		p.reconcileTimer = nil
	}
}

func (p *Plugin) pendingReconcileIntentsLocked() []MoveIntent {
	if !p.hasGeometry || len(p.liveItems) == 0 {
		return nil
	}
	snap := p.lastSnap
	snap.Items = p.liveItems
	return PlanConfigReconciliation(p.cfg, snap)
}

const maxReconcileItemRetries = 3

func (p *Plugin) hasPendingReconcileWorkLocked() bool {
	if p.closed || p.state != plugin.StateActive || !p.cfg.Enabled || !p.enableNativeItems || !p.nativeActive ||
		p.readOnlyConflict {
		return false
	}
	if !p.hasGeometry || !p.lastSnap.AccessibilityTrusted || !p.lastSnap.SeparatorFound {
		return false
	}
	if p.lastSnap.SpacerFound && !p.lastSnap.SpacerOrderValid {
		return false
	}
	if p.cfg.AlwaysHiddenEnabled && (p.lastSnap.AlwaysHiddenSepFound || p.lastSnap.AlwaysHiddenSpacerFound) && !p.lastSnap.AlwaysHiddenOrderValid {
		return false
	}
	for _, intent := range p.pendingReconcileIntentsLocked() {
		if prev, tried := p.reconcileAttempted[intent.ItemKey]; !tried || prev != intent.TargetSection {
			return true
		}
	}
	return false
}

func (p *Plugin) hasPendingUnattemptedReconcileLocked() bool {
	if p.systemDragActive || p.uiDragActive || p.moveInFlight {
		return false
	}
	if !p.userMoveCooldownUntil.IsZero() && time.Now().Before(p.userMoveCooldownUntil) {
		return false
	}
	return p.hasPendingReconcileWorkLocked()
}

func (p *Plugin) scheduleReconcileAfterLocked(reason string, delay time.Duration) {
	p.cancelReconcileTimerLocked()
	rGen := p.reconcileGen
	p.reconcileTimer = time.AfterFunc(delay, func() {
		defer func() {
			if r := recover(); r != nil {
				fmt.Fprintf(os.Stderr, "[tuck] menubar reconcile timer recovered panic: %v\n", r)
			}
		}()
		p.mu.Lock()
		valid := rGen == p.reconcileGen
		if valid {
			p.reconcileTimer = nil
		}
		p.mu.Unlock()
		if valid {
			p.ReconcileSavedZones(reason)
		}
	})
}

func (p *Plugin) maybeScheduleReconcile(reason string) {
	p.mu.Lock()
	if p.reconcileInFlight || !p.hasPendingReconcileWorkLocked() {
		p.mu.Unlock()
		return
	}
	if p.systemDragActive || p.uiDragActive || p.moveInFlight {
		// Active drag or move will call maybeScheduleReconcile upon completion.
		p.mu.Unlock()
		return
	}
	delay := p.reconcileDebounce
	if !p.userMoveCooldownUntil.IsZero() {
		if rem := time.Until(p.userMoveCooldownUntil); rem > 0 {
			if rem+20*time.Millisecond > delay {
				delay = rem + 20*time.Millisecond
			}
		}
	}
	p.reconcileDefers = 0
	if delay <= 0 {
		p.cancelReconcileTimerLocked()
		p.mu.Unlock()
		p.spawnSafe("reconcile", func() {
			p.ReconcileSavedZones(reason)
		})
		return
	}
	p.scheduleReconcileAfterLocked(reason, delay)
	p.mu.Unlock()
}

func (p *Plugin) scheduleDeferredReconcileLocked(reason string) {
	if p.reconcileDefer <= 0 || p.reconcileDefers >= 12 {
		return
	}
	p.reconcileDefers++
	delay := p.reconcileDefer
	if !p.userMoveCooldownUntil.IsZero() {
		if rem := time.Until(p.userMoveCooldownUntil); rem > 0 && rem+20*time.Millisecond > delay {
			delay = rem + 20*time.Millisecond
		}
	}
	p.scheduleReconcileAfterLocked(reason+"_deferred", delay)
}

func isUserBusyMoveError(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "手动移动了鼠标") ||
		strings.Contains(msg, "正在操作鼠标") ||
		strings.Contains(msg, "正在拖拽") ||
		strings.Contains(msg, "user_intervened")
}

func isRetryableItemMoveError(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "event_tap_timeout") ||
		strings.Contains(msg, "frame_unchanged") ||
		strings.Contains(msg, "position_mismatch") ||
		strings.Contains(msg, "未接受该落点") ||
		strings.Contains(msg, "校验未通过")
}

func (p *Plugin) areBoundariesCompleteAndOrderedLocked(snap LiveSnapshot) bool {
	if !snap.SeparatorFound || !snap.SpacerFound || !IsSpacerOrderValid(snap) {
		return false
	}
	if p.cfg.AlwaysHiddenEnabled {
		if !snap.AlwaysHiddenSepFound || !snap.AlwaysHiddenSpacerFound || !IsAlwaysHiddenOrderValid(snap) {
			return false
		}
	} else if (snap.AlwaysHiddenSepFound || snap.AlwaysHiddenSpacerFound) && !IsAlwaysHiddenOrderValid(snap) {
		return false
	}
	return true
}

func isSameValidDisplay(preDisplayID, curDisplayID uint32) bool {
	return preDisplayID != 0 && curDisplayID != 0 && preDisplayID == curDisplayID
}

func (p *Plugin) handleSysDragEndSettled(dragGen, lifeGen uint64, preDisplayID uint32, preValid bool, preZones map[uint32]Section, settleInterval time.Duration) {
	if settleInterval > 0 {
		time.Sleep(settleInterval * 2)
	}
	p.mu.Lock()
	if p.closed || p.lifecycleGen != lifeGen || p.generation != dragGen || p.state != plugin.StateActive || !p.cfg.Enabled || p.readOnlyConflict || p.systemDragActive {
		p.mu.Unlock()
		return
	}
	p.mu.Unlock()

	// Probe raw geometry directly first (bypassing RefreshGeometry's geomInFlight skip)
	// so a degraded/inverted post-drag snapshot is NEVER published to lastSnap or allowed
	// to spawn a competing background repair/reconcile before we repair & settle it here.
	t0 := time.Now()
	rawSnap, err := p.backend.ProbeGeometry()
	if err != nil {
		return
	}
	snap := normalizeProbeSnapshot(rawSnap)
	if snap.ConflictLevel == "confirmed" {
		p.enterReadOnlyConflictLocked(snap)
		return
	}

	// Strictly require valid pre-drag boundaries AND a matching non-zero DisplayID before
	// running any drag-end repair or persisting manual zone changes (never repair/sync across
	// display switches 1->2 or missing display IDs 1->0).
	if !preValid || !isSameValidDisplay(preDisplayID, snap.DisplayID) {
		p.maybeScheduleReconcile("sys_drag_end_display_mismatch")
		return
	}

	p.mu.Lock()
	stillSameDrag := !p.closed && p.lifecycleGen == lifeGen && p.generation == dragGen &&
		p.state == plugin.StateActive && p.cfg.Enabled && !p.readOnlyConflict && !p.systemDragActive
	needsRepair := stillSameDrag && p.needsControlOrderRepairLocked(snap)
	p.mu.Unlock()
	if !stillSameDrag {
		return
	}

	if needsRepair {
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		p.mu.Lock()
		p.repairCancel = cancel
		p.mu.Unlock()
		p.moveMu.Lock()
		_, _, repErr := p.repairControlItemOrder(ctx, snap, dragGen, lifeGen, true, false)
		p.moveMu.Unlock()
		p.mu.Lock()
		p.repairCancel = nil
		p.mu.Unlock()
		cancel()
		if repErr != nil {
			p.maybeScheduleReconcile("sys_drag_end_repair_failed")
			return
		}
		reRaw, reErr := p.backend.ProbeGeometry()
		if reErr != nil {
			return
		}
		snap = normalizeProbeSnapshot(reRaw)
		if !isSameValidDisplay(preDisplayID, snap.DisplayID) {
			p.maybeScheduleReconcile("sys_drag_end_post_repair_display_mismatch")
			return
		}
	}

	// Sync manual Cmd+Drag zone edits into p.cfg BEFORE publishing the snapshot so
	// applyGeometrySnapshot's reconcile hook sees the updated user preferences first.
	p.syncManualSysDragZoneChanges(dragGen, lifeGen, preDisplayID, preValid, preZones, snap)
	p.applyGeometrySnapshot(snap, dragGen, false, time.Since(t0).Milliseconds())
	p.maybeScheduleReconcile("sys_drag_end")
}

// syncManualSysDragZoneChanges persists any physical zone changes made directly by the user
// via macOS Cmd+Drag ONLY when the post-drag snapshot belongs to the exact same drag generation,
// same valid non-zero display, and has complete, ordered boundaries for all enabled zones.
func (p *Plugin) syncManualSysDragZoneChanges(dragGen, lifeGen uint64, preDisplayID uint32, preValid bool, preZones map[uint32]Section, snap LiveSnapshot) {
	if len(preZones) == 0 || !preValid {
		return
	}
	snap = normalizeProbeSnapshot(snap)
	p.mu.Lock()
	if p.closed || p.lifecycleGen != lifeGen || p.generation != dragGen || p.state != plugin.StateActive || !p.cfg.Enabled || p.readOnlyConflict || p.systemDragActive {
		p.mu.Unlock()
		return
	}
	if !isSameValidDisplay(preDisplayID, snap.DisplayID) {
		p.mu.Unlock()
		return
	}
	if !p.areBoundariesCompleteAndOrderedLocked(snap) {
		p.mu.Unlock()
		return
	}
	// Merge cached AX identities so stable config keys match the post-drag snapshot accurately.
	for i := range snap.Items {
		if ax, ok := p.axCache[snap.Items[i].WindowID]; ok {
			if snap.Items[i].BundleID == "" {
				snap.Items[i].BundleID = ax.BundleID
			}
			if snap.Items[i].AppName == "" {
				snap.Items[i].AppName = ax.AppName
			}
			if ax.AppName != "" && ax.AppName != "Control Center" && (snap.Items[i].Owner == "" || snap.Items[i].Owner == "Control Center") {
				snap.Items[i].Owner = ax.AppName
			}
		}
	}
	changed := false
	for _, it := range snap.Items {
		if it.WindowID == 0 || it.Immovable || !HasStableConfigIdentity(it) {
			continue
		}
		prevZone, had := preZones[it.WindowID]
		curZone := Section(it.Zone)
		if !had || curZone == "" || prevZone == curZone {
			continue
		}
		p.cfg = MoveLiveItemInConfig(p.cfg, it, itemConfigKey(it), curZone, "", false)
		if sk := it.StableKey(); sk != "" {
			p.reconcileAttempted[sk] = curZone
			delete(p.reconcileFailCounts, sk)
		}
		changed = true
	}
	var cfgCopy config.MenuBarConfig
	var cfgListener func(config.MenuBarConfig)
	if changed {
		cfgCopy = p.cfg.Clone()
		cfgListener = p.onConfigChange
	}
	p.mu.Unlock()
	if changed {
		p.notifyConfig(cfgListener, cfgCopy)
	}
}

func (p *Plugin) needsControlOrderRepairLocked(snap LiveSnapshot) bool {
	if !snap.SeparatorFound {
		return false
	}
	if snap.SpacerFound && !IsSpacerOrderValid(snap) {
		return true
	}
	if p.cfg.AlwaysHiddenEnabled && (snap.AlwaysHiddenSepFound || snap.AlwaysHiddenSpacerFound) && !IsAlwaysHiddenOrderValid(snap) {
		return true
	}
	return false
}

func (p *Plugin) shouldScheduleControlRepairLocked(snap LiveSnapshot) bool {
	if p.closed || p.state != plugin.StateActive || !p.cfg.Enabled || !p.enableNativeItems || !p.nativeActive ||
		p.readOnlyConflict || p.systemDragActive || p.uiDragActive || p.moveInFlight || p.repairInFlight {
		return false
	}
	if p.repairAttempts >= 3 || !snap.AccessibilityTrusted {
		return false
	}
	if _, hasWinMove := p.backend.(WindowMoveBackend); !hasWinMove {
		return false
	}
	return p.needsControlOrderRepairLocked(snap)
}

func (p *Plugin) scheduleControlOrderRepairAsync(lifeGen uint64) {
	p.mu.Lock()
	if p.closed || p.lifecycleGen != lifeGen || p.state != plugin.StateActive || !p.cfg.Enabled ||
		p.readOnlyConflict || p.systemDragActive || p.uiDragActive || p.repairInFlight || p.repairAttempts >= 3 {
		p.mu.Unlock()
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	p.repairInFlight = true
	p.repairCancel = cancel
	p.repairAttempts++
	idleMin := p.moveIdleMin
	idleMax := p.moveIdleMaxWait
	p.mu.Unlock()

	p.spawnSafe("repair-control-order", func() {
		defer func() {
			cancel()
			p.mu.Lock()
			p.repairCancel = nil
			p.repairInFlight = false
			p.mu.Unlock()
		}()
		if !p.waitForUserIdle(ctx, idleMin, idleMax) || ctx.Err() != nil {
			return
		}
		p.moveMu.Lock()
		defer p.moveMu.Unlock()

		p.mu.Lock()
		if ctx.Err() != nil || p.closed || p.lifecycleGen != lifeGen || p.state != plugin.StateActive || !p.cfg.Enabled ||
			p.readOnlyConflict || p.systemDragActive || p.uiDragActive {
			p.mu.Unlock()
			return
		}
		p.generation++
		repairGen := p.generation
		p.mu.Unlock()

		rawSnap, err := p.backend.ProbeGeometry()
		if err != nil {
			return
		}
		snap := normalizeProbeSnapshot(rawSnap)
		if snap.ConflictLevel == "confirmed" {
			p.enterReadOnlyConflictLocked(snap)
			return
		}

		_, repaired, repErr := p.repairControlItemOrder(ctx, snap, repairGen, lifeGen, true, true)
		if repErr == nil && repaired {
			p.mu.Lock()
			stillValid := !p.closed && p.lifecycleGen == lifeGen && p.state == plugin.StateActive && p.cfg.Enabled && !p.readOnlyConflict
			if stillValid {
				p.repairAttempts = 0
				p.lastError = ""
				p.lastActionNote = "已自动修复顶栏分隔符与撑开条顺序"
			}
			listener := p.onStatusChange
			p.mu.Unlock()
			if stillValid {
				p.notifyStatus(listener)
				p.maybeScheduleReconcile("order_repaired")
			}
		}
	})
}

func resolveControlOwnerPID(explicitPID int32, snap LiveSnapshot) int32 {
	if explicitPID > 0 {
		return explicitPID
	}
	if snap.SpacerOwnerPID > 0 {
		return snap.SpacerOwnerPID
	}
	if snap.SeparatorOwnerPID > 0 {
		return snap.SeparatorOwnerPID
	}
	if snap.AlwaysHiddenSepOwnerPID > 0 {
		return snap.AlwaysHiddenSepOwnerPID
	}
	if snap.AlwaysHiddenSpacerOwnerPID > 0 {
		return snap.AlwaysHiddenSpacerOwnerPID
	}
	for _, it := range snap.Items {
		if it.OwnerPID > 0 {
			return it.OwnerPID
		}
	}
	return 0
}

func isCollapsedSnapshotSettled(snap LiveSnapshot, wantCollapsed, wantAHCollapsed, ahEnabled bool) bool {
	if wantCollapsed && snap.SpacerFound && snap.SpacerWidth <= 100 {
		return false
	}
	if wantAHCollapsed && ahEnabled && snap.AlwaysHiddenSpacerFound && snap.AlwaysHiddenSpacerWidth > 0 && snap.AlwaysHiddenSpacerWidth <= 100 {
		return false
	}
	return true
}

// scheduleDelayedCollapsedReprobe polls asynchronously after a slow native collapse exceeds
// waitStableGeometry's budget, publishing lastSnap ONLY once spacers actually reach collapsed width.
func (p *Plugin) scheduleDelayedCollapsedReprobe(lifeGen, curGen uint64) {
	p.spawnSafe("repair-collapse-reprobe", func() {
		p.mu.Lock()
		poll := p.settleInterval
		p.mu.Unlock()
		if poll < 15*time.Millisecond {
			poll = 15 * time.Millisecond
		}
		deadline := time.Now().Add(2500 * time.Millisecond)
		for {
			time.Sleep(poll)
			p.mu.Lock()
			if p.closed || p.lifecycleGen != lifeGen || p.generation != curGen ||
				p.state != plugin.StateActive || !p.cfg.Enabled || p.readOnlyConflict ||
				p.systemDragActive {
				p.mu.Unlock()
				return
			}
			if p.moveInFlight || p.repairInFlight {
				p.mu.Unlock()
				if time.Now().After(deadline) {
					return
				}
				continue
			}
			latestCfg := p.cfg.Clone()
			wantCollapsed := latestCfg.Collapsed || latestCfg.ExpandMode == "tuck_bar"
			wantAHCollapsed := p.alwaysHiddenCollapsed || latestCfg.ExpandMode == "tuck_bar"
			p.mu.Unlock()

			raw, err := p.backend.ProbeGeometry()
			if err != nil {
				return
			}
			if !wantCollapsed || isCollapsedSnapshotSettled(raw, wantCollapsed, wantAHCollapsed, latestCfg.AlwaysHiddenEnabled) {
				p.applyGeometrySnapshot(raw, curGen, false, 0)
				return
			}
			if time.Now().After(deadline) {
				return
			}
		}
	})
}

// repairControlItemOrder physically moves out-of-order Tuck control status items back into the
// required left-to-right order: [ahSpacer] <= [ahSep] <= [spacer] <= [separator].
// When restoreAfter is true, a guaranteed defer restores native spacer widths according to the
// latest plugin state on EVERY exit path; when publishSettled is also true, it re-probes and
// publishes the settled geometry snapshot (deferring publication if native collapse hasn't settled yet).
// Caller must hold p.moveMu.
func (p *Plugin) repairControlItemOrder(ctx context.Context, snap LiveSnapshot, moveGen uint64, lifeGen uint64, restoreAfter bool, publishSettled bool) (LiveSnapshot, bool, error) {
	p.mu.Lock()
	if lifeGen == 0 {
		lifeGen = p.lifecycleGen
	}
	if p.closed || p.lifecycleGen != lifeGen || p.state != plugin.StateActive ||
		!p.cfg.Enabled || p.readOnlyConflict || p.systemDragActive || p.uiDragActive {
		p.mu.Unlock()
		return snap, false, fmt.Errorf("顶栏收纳状态已变更，已取消顺序修复")
	}
	p.mu.Unlock()

	checkRepairStillActive := func() error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		p.mu.Lock()
		ok := !p.closed && p.lifecycleGen == lifeGen &&
			p.state == plugin.StateActive && p.cfg.Enabled && !p.readOnlyConflict &&
			!p.systemDragActive && !p.uiDragActive
		p.mu.Unlock()
		if !ok {
			return fmt.Errorf("顶栏收纳状态已变更，已中止顺序修复")
		}
		return nil
	}

	snap = normalizeProbeSnapshot(snap)

	p.mu.Lock()
	if p.closed || p.lifecycleGen != lifeGen || p.state != plugin.StateActive ||
		!p.cfg.Enabled || p.readOnlyConflict || p.systemDragActive || p.uiDragActive {
		p.mu.Unlock()
		return snap, false, fmt.Errorf("顶栏收纳状态已变更，已取消顺序修复")
	}
	needRepair := p.needsControlOrderRepairLocked(snap)
	if !needRepair {
		p.mu.Unlock()
		return snap, false, nil
	}
	winBackend, hasWinMove := p.backend.(WindowMoveBackend)
	if !hasWinMove {
		p.mu.Unlock()
		return snap, false, fmt.Errorf("顶栏分隔符与撑开条顺序异常，当前后端不支持自动修复")
	}
	if !snap.AccessibilityTrusted {
		p.mu.Unlock()
		return snap, false, fmt.Errorf("顶栏分隔符与撑开条顺序异常，请授予「辅助功能」权限以自动修复")
	}
	if ctx.Err() != nil {
		p.mu.Unlock()
		return snap, false, ctx.Err()
	}
	cfgSnap := p.cfg.Clone()
	verifyDelay := p.verifyDelay
	collapseDelay := p.collapseDelay
	p.temporaryReveal = true
	expandCtrlGen := p.nextControllerGenLocked(false)
	p.mu.Unlock()

	ovrBackend, hasOvr := p.backend.(MoveOverrideBackend)
	overrideApplied := false
	expandedForRepair := false
	defer func() {
		if overrideApplied && hasOvr {
			ovrBackend.SetMoveOverride(false, false, false, false)
		}
		if restoreAfter && expandedForRepair {
			p.mu.Lock()
			stillActive := !p.closed && p.lifecycleGen == lifeGen &&
				p.state == plugin.StateActive && p.cfg.Enabled && !p.readOnlyConflict && !p.systemDragActive
			latestCfg := p.cfg.Clone()
			wantCollapsed := latestCfg.Collapsed || latestCfg.ExpandMode == "tuck_bar"
			wantAHCollapsed := p.alwaysHiddenCollapsed || latestCfg.ExpandMode == "tuck_bar"
			curGen := p.generation
			p.mu.Unlock()
			if stillActive {
				p.syncNativeControllerForLifecycle(lifeGen, false)
				if wantCollapsed {
					if collapseDelay > 0 {
						time.Sleep(collapseDelay)
					}
					_, _ = p.waitStableGeometry(context.Background(), false)
				} else if collapseDelay > 0 {
					time.Sleep(collapseDelay)
				}
				// Re-probe settled geometry so p.lastSnap reflects the restored state (never an
				// uncollapsed/expanded repair snapshot if native collapse exceeded waitStableGeometry).
				if publishSettled {
					p.mu.Lock()
					okToPublish := !p.closed && p.lifecycleGen == lifeGen &&
						p.state == plugin.StateActive && p.cfg.Enabled && !p.readOnlyConflict
					p.mu.Unlock()
					if okToPublish {
						if postSnap, postErr := p.backend.ProbeGeometry(); postErr == nil {
							if !wantCollapsed || isCollapsedSnapshotSettled(postSnap, wantCollapsed, wantAHCollapsed, latestCfg.AlwaysHiddenEnabled) {
								p.applyGeometrySnapshot(postSnap, curGen, false, 0)
							} else {
								p.scheduleDelayedCollapsedReprobe(lifeGen, curGen)
							}
						}
					}
				}
			}
		}
	}()

	// Expand both spacers to narrow draggable widths before moving control items.
	expandedForRepair = true
	if err := p.applyNativeController(ControllerState{
		Enabled:               true,
		HiddenCollapsed:       false,
		AlwaysHiddenEnabled:   cfgSnap.AlwaysHiddenEnabled,
		AlwaysHiddenCollapsed: false,
		ShowDragMarkers:       false,
		Style:                 cfgSnap.SeparatorStyle,
		Trigger:               cfgSnap.ExpandTrigger,
		HoverDelayMs:          cfgSnap.HoverDelayMs,
		Generation:            expandCtrlGen,
	}); err != nil {
		return snap, false, err
	}
	if err := checkRepairStillActive(); err != nil {
		return snap, false, err
	}
	if hasOvr {
		ovrBackend.SetMoveOverride(true, false, true, cfgSnap.AlwaysHiddenEnabled)
		overrideApplied = true
	}
	if _, err := p.waitStableGeometry(ctx, true); err != nil {
		return snap, false, err
	}
	if err := checkRepairStillActive(); err != nil {
		return snap, false, err
	}
	if cur, err := p.backend.ProbeGeometry(); err == nil {
		snap = normalizeProbeSnapshot(cur)
	}
	if err := checkRepairStillActive(); err != nil {
		return snap, false, err
	}

	repairedAny := false
	pauseAndReprobe := func() {
		if verifyDelay > 0 {
			select {
			case <-ctx.Done():
				return
			case <-time.After(verifyDelay):
			}
		}
		if err := checkRepairStillActive(); err != nil {
			return
		}
		if cur, err := p.backend.ProbeGeometry(); err == nil {
			snap = normalizeProbeSnapshot(cur)
		}
	}

	// 1. Place hidden spacer strictly to the LEFT of separator.
	if snap.SpacerFound && snap.SeparatorFound && !IsSpacerOrderValid(snap) {
		if snap.SpacerWindowID == 0 || snap.SeparatorWindowID == 0 {
			return snap, false, fmt.Errorf("顶栏分隔符与撑开条顺序异常且缺少控制窗口标识")
		}
		pid := resolveControlOwnerPID(snap.SpacerOwnerPID, snap)
		if pid <= 0 {
			return snap, false, fmt.Errorf("顶栏分隔符与撑开条顺序异常且缺少属主进程标识")
		}
		if err := checkRepairStillActive(); err != nil {
			return snap, repairedAny, err
		}
		if err := winBackend.MoveWindowAnchored(snap.SpacerWindowID, pid, snap.SeparatorWindowID, true); err != nil {
			return snap, false, fmt.Errorf("自动修复撑开条顺序失败：%w", err)
		}
		repairedAny = true
		pauseAndReprobe()
	}

	// 2. Place always_hidden_sep strictly to the LEFT of spacer (or separator).
	if cfgSnap.AlwaysHiddenEnabled && snap.AlwaysHiddenSepFound && !IsAlwaysHiddenOrderValid(snap) {
		anchorWID := snap.SpacerWindowID
		anchorX := snap.SpacerX
		if anchorWID == 0 || !snap.SpacerFound {
			anchorWID = snap.SeparatorWindowID
			anchorX = snap.SeparatorX
		}
		if anchorWID != 0 && snap.AlwaysHiddenSepWindowID != 0 && snap.AlwaysHiddenSepX > anchorX+2 {
			pid := resolveControlOwnerPID(snap.AlwaysHiddenSepOwnerPID, snap)
			if pid > 0 {
				if err := checkRepairStillActive(); err != nil {
					return snap, repairedAny, err
				}
				if err := winBackend.MoveWindowAnchored(snap.AlwaysHiddenSepWindowID, pid, anchorWID, true); err != nil {
					return snap, repairedAny, fmt.Errorf("自动修复始终隐藏分隔符顺序失败：%w", err)
				}
				repairedAny = true
				pauseAndReprobe()
			}
		}
	}

	// 3. Place always_hidden_spacer strictly to the LEFT of always_hidden_sep (or spacer).
	if cfgSnap.AlwaysHiddenEnabled && snap.AlwaysHiddenSpacerFound && !IsAlwaysHiddenOrderValid(snap) {
		anchorWID := snap.AlwaysHiddenSepWindowID
		anchorX := snap.AlwaysHiddenSepX
		if anchorWID == 0 || !snap.AlwaysHiddenSepFound {
			anchorWID = snap.SpacerWindowID
			anchorX = snap.SpacerX
		}
		if anchorWID != 0 && snap.AlwaysHiddenSpacerWindowID != 0 && snap.AlwaysHiddenSpacerX > anchorX+2 {
			pid := resolveControlOwnerPID(snap.AlwaysHiddenSpacerOwnerPID, snap)
			if pid > 0 {
				if err := checkRepairStillActive(); err != nil {
					return snap, repairedAny, err
				}
				if err := winBackend.MoveWindowAnchored(snap.AlwaysHiddenSpacerWindowID, pid, anchorWID, true); err != nil {
					return snap, repairedAny, fmt.Errorf("自动修复始终隐藏撑开条顺序失败：%w", err)
				}
				repairedAny = true
				pauseAndReprobe()
			}
		}
	}

	if snap.SpacerFound && !IsSpacerOrderValid(snap) {
		return snap, repairedAny, fmt.Errorf("顶栏分隔符与撑开条顺序异常，自动修复未生效，请按住 ⌘ 将顶栏分隔符拖到撑开条右侧")
	}
	if cfgSnap.AlwaysHiddenEnabled && (snap.AlwaysHiddenSepFound || snap.AlwaysHiddenSpacerFound) && !IsAlwaysHiddenOrderValid(snap) {
		return snap, repairedAny, fmt.Errorf("始终隐藏区控制锚点顺序异常，自动修复未生效")
	}
	return snap, repairedAny, nil
}

// ReconcileSavedZones physically moves live icons that match saved HiddenItems / AlwaysHiddenItems
// preferences into their configured zones ONLY when Accessibility & native control are ready,
// the user is NOT dragging in UI or menu bar, and hardware input has been idle for >= reconcileIdleMin.
// Returns the number of items successfully moved and verified.
func (p *Plugin) ReconcileSavedZones(reason string) int {
	p.mu.Lock()
	if p.reconcileInFlight || !p.hasPendingReconcileWorkLocked() {
		p.mu.Unlock()
		return 0
	}
	if p.systemDragActive || p.uiDragActive || p.moveInFlight {
		delay := p.reconcileDefer
		if delay <= 0 {
			delay = 50 * time.Millisecond
		}
		p.scheduleReconcileAfterLocked(reason+"_busy", delay)
		p.mu.Unlock()
		return 0
	}
	if !p.userMoveCooldownUntil.IsZero() {
		if rem := time.Until(p.userMoveCooldownUntil); rem > 0 {
			p.scheduleReconcileAfterLocked(reason+"_cooldown", rem+20*time.Millisecond)
			p.mu.Unlock()
			return 0
		}
	}
	idleMin := p.reconcileIdleMin
	p.mu.Unlock()

	// Strict Ice-grade user-idle gate: NEVER hijack the cursor while the user is moving the mouse,
	// scrolling, clicking, holding a modifier key, or typing!
	if idleMin > 0 && time.Duration(p.backend.UserIdleMs())*time.Millisecond < idleMin {
		p.mu.Lock()
		if p.hasPendingReconcileWorkLocked() && !p.reconcileInFlight {
			p.scheduleDeferredReconcileLocked(reason)
		}
		p.mu.Unlock()
		return 0
	}

	p.mu.Lock()
	if p.reconcileInFlight || !p.hasPendingUnattemptedReconcileLocked() {
		if !p.reconcileInFlight && p.hasPendingReconcileWorkLocked() {
			if !p.userMoveCooldownUntil.IsZero() {
				if rem := time.Until(p.userMoveCooldownUntil); rem > 0 {
					p.scheduleReconcileAfterLocked(reason+"_cooldown", rem+20*time.Millisecond)
				}
			}
		}
		p.mu.Unlock()
		return 0
	}
	p.reconcileInFlight = true
	intents := p.pendingReconcileIntentsLocked()
	toRun := make([]MoveIntent, 0, len(intents))
	for _, intent := range intents {
		if prev, tried := p.reconcileAttempted[intent.ItemKey]; tried && prev == intent.TargetSection {
			continue
		}
		toRun = append(toRun, intent)
	}
	p.mu.Unlock()

	defer func() {
		p.mu.Lock()
		p.reconcileInFlight = false
		p.mu.Unlock()
	}()

	if len(toRun) == 0 {
		return 0
	}

	moved := 0
	hasRetryableFailure := false
	abortedByUser := false
	for _, intent := range toRun {
		p.mu.Lock()
		stillReady := !p.closed && p.state == plugin.StateActive && p.cfg.Enabled && p.enableNativeItems && p.nativeActive &&
			!p.readOnlyConflict && !p.systemDragActive && !p.uiDragActive && p.lastSnap.AccessibilityTrusted
		idleMinNow := p.reconcileIdleMin
		p.mu.Unlock()
		if !stillReady {
			break
		}
		// Re-verify user idle before EVERY item so we yield immediately if user touches mouse/keyboard!
		if idleMinNow > 0 && time.Duration(p.backend.UserIdleMs())*time.Millisecond < idleMinNow {
			p.mu.Lock()
			p.scheduleDeferredReconcileLocked(reason)
			p.mu.Unlock()
			abortedByUser = true
			break
		}
		_, err := p.ExecuteMoveIntent(intent)
		if err != nil {
			if isUserBusyMoveError(err) {
				p.mu.Lock()
				p.scheduleDeferredReconcileLocked(reason)
				p.mu.Unlock()
				abortedByUser = true
				break
			}
			if strings.Contains(err.Error(), "辅助功能") || strings.Contains(err.Error(), "只读保护") {
				break
			}
			if isRetryableItemMoveError(err) {
				// Accumulate per-item retry count across rounds and continue to remaining items
				// so one stubborn item (e.g. notch-blocked fallback + frame_unchanged) can never
				// reset the defer counter or starve later items.
				p.mu.Lock()
				p.reconcileFailCounts[intent.ItemKey]++
				if p.reconcileFailCounts[intent.ItemKey] >= maxReconcileItemRetries {
					p.reconcileAttempted[intent.ItemKey] = intent.TargetSection
				} else {
					hasRetryableFailure = true
				}
				p.mu.Unlock()
				continue
			}
			// Non-transient item-specific error (e.g. immovable / ambiguous): skip this item without poisoning remaining items.
			p.mu.Lock()
			p.reconcileAttempted[intent.ItemKey] = intent.TargetSection
			delete(p.reconcileFailCounts, intent.ItemKey)
			p.mu.Unlock()
			continue
		}
		p.mu.Lock()
		p.reconcileAttempted[intent.ItemKey] = intent.TargetSection
		delete(p.reconcileFailCounts, intent.ItemKey)
		p.mu.Unlock()
		moved++
	}

	if moved > 0 {
		p.mu.Lock()
		p.reconcileDefers = 0
		p.lastActionNote = fmt.Sprintf("已按保存配置自动收纳 %d 个顶栏图标", moved)
		listener := p.onStatusChange
		p.mu.Unlock()
		p.notifyStatus(listener)
	}
	if !abortedByUser && hasRetryableFailure {
		p.mu.Lock()
		if p.hasPendingReconcileWorkLocked() {
			p.scheduleDeferredReconcileLocked(reason)
		}
		p.mu.Unlock()
	}
	return moved
}

// ToggleTuckBar toggles the floating Tuck Bar panel open or closed.
func (p *Plugin) ToggleTuckBar(anchorX, anchorY int, displayID uint32) bool {
	p.mu.Lock()
	isOpen := p.tuckBar.Open
	p.mu.Unlock()
	if isOpen {
		p.CloseTuckBar()
		return false
	}
	p.OpenTuckBar(anchorX, anchorY, displayID)
	return true
}

// SetTuckBarShowAlwaysHidden toggles whether Tuck Bar shows the Always-Hidden archive section.
func (p *Plugin) SetTuckBarShowAlwaysHidden(show bool) {
	p.mu.Lock()
	p.tuckBar.ShowAlwaysHidden = show
	p.tuckBar.Items = p.collectTuckBarItemsLocked()
	listener := p.onStatusChange
	p.mu.Unlock()
	p.notifyStatus(listener)
}

func (p *Plugin) collectTuckBarItemsLocked() []LiveMenuItem {
	want := SectionHidden
	if p.tuckBar.ShowAlwaysHidden {
		want = SectionAlwaysHidden
	}
	out := make([]LiveMenuItem, 0, len(p.liveItems))
	for _, it := range p.liveItems {
		if Section(it.Zone) == want {
			out = append(out, it)
		}
	}
	return out
}

// TriggerTuckBarItem temporarily reveals the real hidden macOS menu bar item, sends a clean click
// so its native menu opens, and re-collapses once the pointer leaves the menu bar (or rolls back cleanly on failure).
func (p *Plugin) TriggerTuckBarItem(itemKey string) error {
	p.moveMu.Lock()
	defer p.moveMu.Unlock()

	p.mu.Lock()
	if p.state != plugin.StateActive || !p.cfg.Enabled {
		p.mu.Unlock()
		return fmt.Errorf("顶栏收纳已停用")
	}
	if p.readOnlyConflict {
		p.mu.Unlock()
		return fmt.Errorf("当前处于外部管理器冲突只读保护模式")
	}
	target, found, ambig := ResolveTargetIdentity(p.liveItems, itemKey, 0, "", "", "")
	if ambig {
		p.mu.Unlock()
		return fmt.Errorf("存在重名项，无法唯一确认目标图标")
	}
	if !found {
		p.mu.Unlock()
		return fmt.Errorf("未找到对应隐藏图标")
	}
	ctx, cancel := context.WithCancel(context.Background())
	p.moveCancel = cancel
	p.tuckBar.Open = false
	p.tuckBar.BusyItemKey = target.StableKey()
	p.temporaryReveal = true
	needAHExpand := Section(target.Zone) == SectionAlwaysHidden
	p.generation++
	expandCtrlGen := p.nextControllerGenLocked(false)
	autoCollapse := p.cfg.AutoCollapse
	autoSec := p.cfg.AutoCollapseSec
	cfgSnap := p.cfg.Clone()
	listener := p.onStatusChange
	p.mu.Unlock()

	p.notifyStatus(listener)

	trayCompacted := false
	moveOverrideActive := false
	clickSucceeded := false
	ovrBackend, hasOvrBackend := p.backend.(MoveOverrideBackend)
	p.mu.Lock()
	trayCompactor := p.trayCompactor
	p.mu.Unlock()

	defer func() {
		cancel()
		if moveOverrideActive && hasOvrBackend {
			ovrBackend.SetMoveOverride(false, false, false, false)
		}
		if trayCompacted && trayCompactor != nil {
			trayCompactor(false)
		}
		p.mu.Lock()
		p.moveCancel = nil
		p.tuckBar.BusyItemKey = ""
		stillActive := !p.closed && p.state == plugin.StateActive && p.cfg.Enabled && !p.readOnlyConflict
		curGen := p.generation
		stListener := p.onStatusChange
		p.mu.Unlock()

		if stillActive {
			if clickSucceeded {
				// Keep the temporary reveal open long enough for the user to interact with the
				// newly opened native menu even when AutoCollapse is disabled, then fold back
				// cleanly once the pointer leaves the menu bar.
				delaySec := autoSec
				if !autoCollapse || delaySec < 2 {
					delaySec = 5
				}
				p.scheduleAutoCollapse(delaySec)
			} else {
				p.syncNativeController(curGen, false)
			}
		}
		p.notifyStatus(stListener)
	}()

	// 1. Temporarily expand spacer(s) so the real macOS item slides onto the visible menu bar.
	if err := p.applyNativeController(ControllerState{
		Enabled:               true,
		HiddenCollapsed:       false,
		AlwaysHiddenEnabled:   cfgSnap.AlwaysHiddenEnabled,
		AlwaysHiddenCollapsed: !needAHExpand,
		Style:                 cfgSnap.SeparatorStyle,
		Trigger:               cfgSnap.ExpandTrigger,
		HoverDelayMs:          cfgSnap.HoverDelayMs,
		Generation:            expandCtrlGen,
	}); err != nil {
		return err
	}

	// 2. Wait for stable geometry confirming the target item is physically on-screen.
	snap, err := p.waitStableGeometry(ctx, true)
	if err != nil {
		return err
	}
	liveTarget, ok, _ := ResolveTargetIdentity(snap.Items, target.StableKey(), target.WindowID, target.BundleID, target.Title, target.Disambiguator)
	// If crowded notch-right space keeps the target off-screen, temporarily compact Tuck's own
	// tray/separator to reclaim horizontal room before giving up.
	if ok && !liveTarget.OnScreen {
		relieved := false
		if trayCompactor != nil {
			trayCompactor(true)
			trayCompacted = true
			relieved = true
		}
		if hasOvrBackend {
			ovrBackend.SetMoveOverride(true, true, false, false)
			moveOverrideActive = true
			relieved = true
		}
		if relieved {
			if reSnap, waitErr := p.waitStableGeometry(ctx, true); waitErr == nil {
				if reItem, reOK, _ := ResolveTargetIdentity(reSnap.Items, target.StableKey(), target.WindowID, target.BundleID, target.Title, target.Disambiguator); reOK {
					liveTarget = reItem
					ok = true
				}
			}
		}
	}
	if !ok || !liveTarget.OnScreen {
		return fmt.Errorf("图标「%s」临时展开后仍不在可视区域，已恢复收起", target.Owner)
	}

	// 3. Click the real macOS status item so its native dropdown/action triggers.
	// Wait briefly for user's click release to settle before atomic cursor click-through.
	p.mu.Lock()
	clickIdleMin := p.moveIdleMin
	clickIdleMax := p.moveIdleMaxWait
	p.mu.Unlock()
	if !p.waitForUserIdle(ctx, clickIdleMin, clickIdleMax) {
		return fmt.Errorf("检测到您正在操作鼠标或按键，已取消触发「%s」", liveTarget.Owner)
	}
	if ctx.Err() != nil {
		return fmt.Errorf("触发「%s」已取消：%w", liveTarget.Owner, ctx.Err())
	}

	cx := liveTarget.X + liveTarget.Width/2
	cy := liveTarget.Y + max(24, liveTarget.Height)/2
	if err := p.backend.ClickAt(cx, cy); err != nil {
		return fmt.Errorf("触发「%s」失败：%w", liveTarget.Owner, err)
	}
	clickSucceeded = true
	return nil
}

// waitForUserIdle waits up to maxWait for hardware mouse/keyboard input to pause for at least
// minIdle (mirroring Ice's waitForUserToPauseInput), returning true when idle was reached.
func (p *Plugin) waitForUserIdle(ctx context.Context, minIdle, maxWait time.Duration) bool {
	if minIdle <= 0 {
		return true
	}
	needMs := int(minIdle.Milliseconds())
	if needMs < 1 {
		needMs = 1
	}
	if p.backend.UserIdleMs() >= needMs {
		return true
	}
	if maxWait <= 0 {
		return false
	}
	deadline := time.Now().Add(maxWait)
	for time.Now().Before(deadline) {
		if ctx.Err() != nil {
			return false
		}
		if p.backend.UserIdleMs() >= needMs {
			return true
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(30 * time.Millisecond):
		}
	}
	return p.backend.UserIdleMs() >= needMs
}

// =========================================================================
// Serial Verified MoveIntent Transaction Pipeline (Shared by Drag & Click)
// =========================================================================

// MoveLiveItem moves a live icon between Visible and Hidden via the unified MoveIntent pipeline.
func (p *Plugin) MoveLiveItem(itemID string, toHidden bool) (string, error) {
	sec := SectionVisible
	if toHidden {
		sec = SectionHidden
	}
	return p.ExecuteMoveIntent(MoveIntent{
		ItemKey:       itemID,
		TargetSection: sec,
		Source:        "click",
	})
}

// ExecuteMoveIntent runs the serial, verified, cancelable physical reorder transaction.
func (p *Plugin) ExecuteMoveIntent(intent MoveIntent) (string, error) {
	p.moveMu.Lock()
	defer p.moveMu.Unlock()

	tStart := time.Now()
	p.mu.Lock()
	active := p.state == plugin.StateActive && p.cfg.Enabled
	readOnly := p.readOnlyConflict
	enableNative := p.enableNativeItems && p.nativeActive
	uiDragging := p.uiDragActive
	sysDragging := p.systemDragActive
	hasGeom := p.hasGeometry
	cachedSnap := p.lastSnap
	cachedSnap.Items = slices.Clone(p.liveItems)
	it, found, ambig := ResolveTargetIdentity(p.liveItems, intent.ItemKey, intent.WindowID, "", "", "")
	p.metrics.MoveAttempts++
	p.mu.Unlock()

	fail := func(msg string, userCancel bool) (string, error) {
		p.mu.Lock()
		p.lastError = msg
		if userCancel {
			p.metrics.MoveUserCancelled++
		} else {
			p.metrics.MoveFailures++
		}
		listener := p.onStatusChange
		p.mu.Unlock()
		p.notifyStatus(listener)
		return "", fmt.Errorf("%s", msg)
	}

	if !active {
		return fail("顶栏收纳未启用，已取消移动", false)
	}
	if readOnly {
		return fail("检测到外部菜单栏管理器冲突，当前为只读保护模式，禁止移动图标", false)
	}
	if intent.Source == "reconcile" && (uiDragging || sysDragging) {
		return fail("检测到正在拖拽顶栏图标，已中止后台自动对账", true)
	}
	if ambig {
		return fail("存在重名顶栏项且身份消歧不足，已拒绝猜测移动", false)
	}
	if !found {
		return fail("未找到对应的顶栏图标，请刷新后重试", false)
	}
	if it.Immovable && intent.TargetSection != SectionVisible {
		return fail(fmt.Sprintf("「%s」为 macOS 系统右侧固定项，不可移出常显区", it.Owner), false)
	}
	if !enableNative {
		return fail("当前未启用原生顶栏控制，无法执行物理移动", false)
	}
	if intent.TargetSection == SectionAlwaysHidden && !p.Status().AlwaysHiddenEnabled {
		return fail("尚未开启「始终隐藏」第三分区", false)
	}

	// Fast no-op short-circuit BEFORE expanding spacers or touching cursor:
	// if item is already in target section & exact requested neighbor order, do nothing!
	if hasGeom && cachedSnap.SeparatorFound && IsMoveIntentAlreadySatisfied(it, intent, cachedSnap) {
		note := fmt.Sprintf("「%s」已在%s目标位置", it.Owner, SectionLabel(intent.TargetSection))
		p.recordVerifiedMove(it, intent, note, time.Since(tStart).Milliseconds())
		return note, nil
	}

	ctx, cancel := context.WithCancel(context.Background())
	p.mu.Lock()
	p.moveInFlight = true
	p.moveCancel = cancel
	p.cancelAutoCollapseLocked()
	p.cancelReconcileTimerLocked()
	closedPanel := p.tuckBar.Open
	p.tuckBar.Open = false
	panelListener := p.onStatusChange
	p.generation++
	moveGen := p.generation
	lifeGen := p.lifecycleGen
	reconcileIdleMin := p.reconcileIdleMin
	moveIdleMin := p.moveIdleMin
	moveIdleMax := p.moveIdleMaxWait
	cooldownDur := p.userMoveCooldown
	p.mu.Unlock()

	if closedPanel {
		p.syncSeparatorExpandedVisual(false)
		p.notifyStatus(panelListener)
	}

	needAHExpand := intent.TargetSection == SectionAlwaysHidden || Section(it.Zone) == SectionAlwaysHidden
	enteredMovePhase := false
	expandedTemporarily := false
	trayCompacted := false
	moveOverrideActive := false
	ovrBackend, hasOvrBackend := p.backend.(MoveOverrideBackend)

	p.mu.Lock()
	trayCompactor := p.trayCompactor
	p.mu.Unlock()

	// Unified guaranteed cleanup path registered BEFORE waitForUserIdle so EVERY early return
	// (including idle timeout/cancellation) clears moveInFlight, restores auto-collapse, and
	// re-arms any pending reconcile timer that was cancelled upon entering ExecuteMoveIntent.
	defer func() {
		cancel()
		if moveOverrideActive && hasOvrBackend {
			ovrBackend.SetMoveOverride(false, false, false, false)
		}
		if trayCompacted && trayCompactor != nil {
			trayCompactor(false)
		}
		p.mu.Lock()
		p.moveInFlight = false
		p.moveCancel = nil
		if enteredMovePhase && intent.Source != "reconcile" && cooldownDur > 0 {
			p.userMoveCooldownUntil = time.Now().Add(cooldownDur)
		}
		stillActive := !p.closed && p.state == plugin.StateActive && p.cfg.Enabled && !p.readOnlyConflict
		latestCfg := p.cfg.Clone()
		collapseDelay := p.collapseDelay
		curGen := p.generation
		p.mu.Unlock()

		if stillActive {
			if expandedTemporarily {
				p.syncNativeController(curGen, false)
				wantCollapsed := latestCfg.Collapsed || latestCfg.ExpandMode == "tuck_bar"
				if wantCollapsed {
					if collapseDelay > 0 {
						time.Sleep(collapseDelay)
					}
					_, _ = p.waitStableGeometry(context.Background(), false)
				} else if collapseDelay > 0 {
					time.Sleep(collapseDelay)
				}
			}
			// Always re-arm auto-collapse on every exit path (including early returns!) when expanded inline.
			if !latestCfg.Collapsed && latestCfg.AutoCollapse && latestCfg.ExpandMode == "inline" {
				p.scheduleAutoCollapse(latestCfg.AutoCollapseSec)
			}
			if enteredMovePhase {
				p.RefreshGeometry(curGen)
			}
			if intent.Source != "reconcile" {
				p.maybeScheduleReconcile("post_move")
			}
		}
	}()

	// Wait for user input to pause BEFORE expanding spacers or touching the cursor (Ice pattern).
	if intent.Source == "reconcile" {
		if reconcileIdleMin > 0 && time.Duration(p.backend.UserIdleMs())*time.Millisecond < reconcileIdleMin {
			return fail("检测到您正在操作鼠标或按键，已取消本次后台移动", true)
		}
	} else {
		if !p.waitForUserIdle(ctx, moveIdleMin, moveIdleMax) {
			return fail("检测到您正在操作鼠标或按键，已取消本次自动移动", true)
		}
	}
	enteredMovePhase = true

	// Expand spacers temporarily so hidden/always-hidden icons slide on-screen for Cmd+Drag.
	p.mu.Lock()
	if p.closed || p.state != plugin.StateActive || !p.cfg.Enabled || p.readOnlyConflict {
		p.mu.Unlock()
		return fail("移动途中模块已停用，已安全中止", false)
	}
	needExpand := p.cfg.Collapsed || p.cfg.ExpandMode == "tuck_bar" || needAHExpand
	cfgSnap := p.cfg.Clone()
	var expandCtrlGen uint64
	if needExpand {
		p.temporaryReveal = true
		expandCtrlGen = p.nextControllerGenLocked(false)
	}
	p.mu.Unlock()

	if needExpand {
		expandedTemporarily = true
		if err := p.applyNativeController(ControllerState{
			Enabled:               true,
			HiddenCollapsed:       false,
			AlwaysHiddenEnabled:   cfgSnap.AlwaysHiddenEnabled,
			AlwaysHiddenCollapsed: !needAHExpand,
			ShowDragMarkers:       false,
			Style:                 cfgSnap.SeparatorStyle,
			Trigger:               cfgSnap.ExpandTrigger,
			HoverDelayMs:          cfgSnap.HoverDelayMs,
			Generation:            expandCtrlGen,
		}); err != nil {
			return fail("展开顶栏失败："+err.Error(), false)
		}
		if _, err := p.waitStableGeometry(ctx, true); err != nil {
			return fail("等待顶栏展开稳定失败："+err.Error(), false)
		}
	}

	// Check deactivation/cancellation before touching input.
	if ctx.Err() != nil {
		return fail("移动途中模块已停用，已安全中止", false)
	}

	snap, err := p.probeGeometryAndApply(moveGen, true)
	if err != nil {
		return fail("读取顶栏几何失败："+err.Error(), false)
	}
	if snap.ConflictLevel == "confirmed" {
		p.enterReadOnlyConflictLocked(snap)
		return fail("检测到外部菜单栏管理器冲突，已中止移动并切入只读保护", false)
	}
	if !snap.AccessibilityTrusted {
		return fail("需要授予「辅助功能」权限才能物理移动顶栏图标", false)
	}
	if !snap.SeparatorFound {
		return fail("未定位到顶栏分隔符 ‹，请确认顶栏收纳已开启", false)
	}
	if (snap.SpacerFound && !IsSpacerOrderValid(snap)) ||
		(intent.TargetSection == SectionAlwaysHidden && !IsAlwaysHiddenOrderValid(snap)) {
		expandedTemporarily = true
		repairedSnap, _, repErr := p.repairControlItemOrder(ctx, snap, moveGen, lifeGen, false, false)
		if repErr != nil {
			return fail(repErr.Error(), false)
		}
		snap = repairedSnap
	}

	liveItem, ok, liveAmbig := ResolveTargetIdentity(snap.Items, it.StableKey(), it.WindowID, it.BundleID, it.Title, it.Disambiguator)
	if liveAmbig {
		return fail("当前存在重名顶栏项，无法唯一锁定移动目标", false)
	}
	if !ok {
		return fail(fmt.Sprintf("未在当前顶栏中找到「%s」，请刷新后重试", it.Owner), false)
	}

	zoneLabel := SectionLabel(intent.TargetSection)
	if IsMoveIntentAlreadySatisfied(liveItem, intent, snap) {
		note := fmt.Sprintf("「%s」已在%s", liveItem.Owner, zoneLabel)
		p.recordVerifiedMove(liveItem, intent, note, time.Since(tStart).Milliseconds())
		return note, nil
	}

	// Final idle check right before posting synthetic events for background reconcile.
	if intent.Source == "reconcile" && reconcileIdleMin > 0 && time.Duration(p.backend.UserIdleMs())*time.Millisecond < reconcileIdleMin {
		return fail("检测到您正在操作鼠标或按键，已中止后台自动移动", true)
	}

	if ctx.Err() != nil {
		return fail("移动途中模块已停用，已安全中止", false)
	}

	// Off-screen recovery chain: when the separator, spacer, or target icon is currently off-screen
	// (e.g. crowded notch-right menu bar), temporarily strip Tuck's own tray title text and narrow
	// Tuck's control items, then re-probe geometry to recover space before moving.
	needOffScreenRelief := !snap.SeparatorOnScreen || !liveItem.OnScreen ||
		(snap.SpacerFound && !snap.SpacerOnScreen && intent.TargetSection == SectionHidden)
	if needOffScreenRelief {
		relieved := false
		if trayCompactor != nil {
			trayCompactor(true)
			trayCompacted = true
			relieved = true
		}
		if hasOvrBackend {
			ovrBackend.SetMoveOverride(true, true, false, false)
			moveOverrideActive = true
			relieved = true
		}
		if relieved {
			if _, waitErr := p.waitStableGeometry(ctx, true); waitErr == nil {
				if reSnap, reErr := p.probeGeometryAndApply(moveGen, true); reErr == nil && reSnap.SeparatorFound {
					snap = reSnap
					if reItem, reOK, reAmbig := ResolveTargetIdentity(snap.Items, it.StableKey(), it.WindowID, it.BundleID, it.Title, it.Disambiguator); reOK && !reAmbig {
						liveItem = reItem
					}
				}
			}
		}
	}

	if ctx.Err() != nil {
		return fail("移动途中模块已停用，已安全中止", false)
	}

	// Primary path: Ice-aligned window-anchored Cmd-down/up move (works even when the menu bar
	// right of the notch stays full or control anchors sit behind the notch / off-screen).
	executedMove := false
	var winMoveErr error
	if winBackend, hasWinMove := p.backend.(WindowMoveBackend); hasWinMove {
		winPlan, wpErr := ComputeWindowMovePlan(liveItem, intent, snap)
		if wpErr == nil && (winPlan.NeedsSpacerAnchor || winPlan.NeedsAHSpacerAnchor) && hasOvrBackend {
			ovrBackend.SetMoveOverride(true, !snap.SeparatorOnScreen || moveOverrideActive, winPlan.NeedsSpacerAnchor, winPlan.NeedsAHSpacerAnchor)
			moveOverrideActive = true
			if _, waitErr := p.waitStableGeometry(ctx, true); waitErr == nil {
				if reSnap, reErr := p.probeGeometryAndApply(moveGen, true); reErr == nil && reSnap.SeparatorFound {
					snap = reSnap
					if reItem, reOK, reAmbig := ResolveTargetIdentity(snap.Items, it.StableKey(), it.WindowID, it.BundleID, it.Title, it.Disambiguator); reOK && !reAmbig {
						liveItem = reItem
					}
					winPlan, wpErr = ComputeWindowMovePlan(liveItem, intent, snap)
				}
			}
		}
		if wpErr == nil && winPlan.TargetWindowID != 0 && !winPlan.NeedsSpacerAnchor && !winPlan.NeedsAHSpacerAnchor {
			winMoveErr = winBackend.MoveWindowAnchored(winPlan.SrcWindowID, winPlan.OwnerPID, winPlan.TargetWindowID, winPlan.PlaceLeft)
			if winMoveErr == nil {
				executedMove = true
			} else if strings.Contains(winMoveErr.Error(), "user_intervened") {
				return fail("检测到您正在操作鼠标或按键，已立即中止自动移动且未抢回光标", true)
			} else if strings.Contains(winMoveErr.Error(), "accessibility_denied") {
				return fail("需要授予「辅助功能」权限才能物理移动顶栏图标", false)
			}
		} else if wpErr != nil {
			winMoveErr = wpErr
		} else {
			winMoveErr = fmt.Errorf("未找到可用的控制锚点窗口")
		}
	}

	// Safe version/environment fallback: when window-anchored move is unavailable or rejected by
	// this macOS build/process, fall back to physical on-screen Cmd+Drag ONLY if reachable.
	if !executedMove {
		plan, planErr := ComputeMoveIntentPlan(liveItem, intent, snap, false)
		if planErr != nil {
			if winMoveErr != nil {
				return fail(fmt.Sprintf("移动「%s」至%s失败：%s（%s）", liveItem.Owner, zoneLabel, planErr.Error(), winMoveErr.Error()), false)
			}
			return fail(fmt.Sprintf("移动「%s」至%s失败：%s", liveItem.Owner, zoneLabel, planErr.Error()), false)
		}
		if err := p.backend.CmdDrag(plan.FromX, plan.FromY, plan.ToX, plan.ToY, plan.Steps); err != nil {
			if strings.Contains(err.Error(), "user_intervened") {
				return fail("检测到您手动移动了鼠标，已立即中止自动拖拽且未抢回光标", true)
			}
			return fail(fmt.Sprintf("移动「%s」至%s失败：%s", liveItem.Owner, zoneLabel, err.Error()), false)
		}
	}
	if ctx.Err() != nil {
		return fail("移动途中模块已停用，已安全中止", false)
	}
	_, _, verifyDelay, _ := p.getTimings()
	if verifyDelay > 0 {
		select {
		case <-ctx.Done():
			return fail("移动途中模块已停用，已安全中止", false)
		case <-time.After(verifyDelay):
		}
	}

	afterSnap, probeErr := p.backend.ProbeGeometry()
	if probeErr != nil {
		return fail(fmt.Sprintf("移动「%s」至%s失败：%s", liveItem.Owner, zoneLabel, probeErr.Error()), false)
	}
	afterItem, verified, verifyMsg := VerifyMoveResult(liveItem, intent, snap, afterSnap)
	if !verified {
		if verifyMsg != "" {
			return fail(fmt.Sprintf("移动「%s」校验未通过：%s（已回滚并保持真实状态）", liveItem.Owner, verifyMsg), false)
		}
		return fail(fmt.Sprintf("未能将「%s」移至%s（macOS 未接受该落点），当前状态未变更", liveItem.Owner, zoneLabel), false)
	}

	note := fmt.Sprintf("已将「%s」移至%s", liveItem.Owner, zoneLabel)
	p.recordVerifiedMove(afterItem, intent, note, time.Since(tStart).Milliseconds())
	return note, nil
}

// waitStableGeometry polls fast geometry-only snapshots until spacers settle and two consecutive
// probes report identical separator/item X positions (no bloated fixed sleeps).
func (p *Plugin) waitStableGeometry(ctx context.Context, expectExpanded bool) (LiveSnapshot, error) {
	settleInterval, settleMaxWait, _, _ := p.getTimings()
	deadline := time.Now().Add(settleMaxWait)
	var prev LiveSnapshot
	havePrev := false
	stableCount := 0

	for {
		if ctx.Err() != nil {
			return LiveSnapshot{}, ctx.Err()
		}
		snap, err := p.backend.ProbeGeometry()
		if err != nil {
			return LiveSnapshot{}, err
		}
		spacerOK := (!expectExpanded && (!snap.SpacerFound || snap.SpacerWidth > 100)) ||
			(expectExpanded && (!snap.SpacerFound || snap.SpacerWidth <= 32))
		if spacerOK && havePrev && snap.SeparatorX == prev.SeparatorX && len(snap.Items) == len(prev.Items) {
			same := true
			for i := range snap.Items {
				if snap.Items[i].WindowID != prev.Items[i].WindowID || snap.Items[i].X != prev.Items[i].X {
					same = false
					break
				}
			}
			if same {
				stableCount++
				if stableCount >= 1 {
					return snap, nil
				}
			} else {
				stableCount = 0
			}
		}
		prev = snap
		havePrev = true

		if settleMaxWait <= 0 || time.Now().After(deadline) {
			return snap, nil
		}
		if settleInterval > 0 {
			select {
			case <-ctx.Done():
				return LiveSnapshot{}, ctx.Err()
			case <-time.After(settleInterval):
			}
		}
	}
}

func itemConfigKey(it LiveMenuItem) string {
	idKey := strings.TrimSpace(it.IdentityKey)
	if idKey != "" && !IsUnstablePositionalKey(idKey) {
		return idKey
	}
	if b := strings.TrimSpace(it.BundleID); b != "" && !strings.EqualFold(b, "com.apple.controlcenter") {
		return b
	}
	if a := strings.TrimSpace(it.AppName); a != "" && !strings.EqualFold(a, "Control Center") {
		return a
	}
	if o := strings.TrimSpace(it.Owner); o != "" && !strings.EqualFold(o, "Control Center") {
		return o
	}
	if id := strings.TrimSpace(it.ID); id != "" && !IsUnstablePositionalKey(id) && !strings.HasPrefix(strings.ToLower(id), "control center::item") {
		return id
	}
	return ""
}

func (p *Plugin) recordVerifiedMove(it LiveMenuItem, intent MoveIntent, note string, elapsedMs int64) {
	p.mu.Lock()
	p.cfg = MoveLiveItemInConfig(p.cfg, it, itemConfigKey(it), intent.TargetSection, intent.AnchorKey, intent.InsertBefore)
	if sk := it.StableKey(); sk != "" {
		p.reconcileAttempted[sk] = intent.TargetSection
	}
	cfgCopy := p.cfg.Clone()
	p.lastError = ""
	p.lastActionNote = note
	p.metrics.MoveSuccesses++
	p.metrics.LastMoveVerifyMs = elapsedMs
	statusListener := p.onStatusChange
	cfgListener := p.onConfigChange
	p.mu.Unlock()

	p.notifyConfig(cfgListener, cfgCopy)
	p.notifyStatus(statusListener)
}

// =========================================================================
// Auto-Collapse Timer (Starts/Restarts After Leaving Bar)
// =========================================================================

func (p *Plugin) cancelAutoCollapseLocked() {
	p.autoCollapseGen++
	if p.autoCollapseStop != nil {
		p.autoCollapseStop.Stop()
		p.autoCollapseStop = nil
	}
}

func (p *Plugin) scheduleAutoCollapse(sec int) {
	if sec < 2 {
		sec = 5
	}
	p.mu.Lock()
	p.cancelAutoCollapseLocked()
	gen := p.autoCollapseGen
	p.autoCollapseStop = time.AfterFunc(time.Duration(sec)*time.Second, func() {
		defer func() {
			if r := recover(); r != nil {
				fmt.Fprintf(os.Stderr, "[tuck] menubar auto-collapse recovered panic: %v\n", r)
			}
		}()
		p.onAutoCollapseTimer(gen)
	})
	p.mu.Unlock()
}

func (p *Plugin) onAutoCollapseTimer(timerGen uint64) {
	p.mu.Lock()
	if timerGen != p.autoCollapseGen || p.state != plugin.StateActive || (!p.cfg.AutoCollapse && !p.temporaryReveal) || p.readOnlyConflict {
		p.mu.Unlock()
		return
	}
	autoSec := p.cfg.AutoCollapseSec
	if autoSec < 2 {
		autoSec = 5
	}
	nativeOn := p.nativeActive
	settleInterval := p.settleInterval
	p.mu.Unlock()

	// If pointer is still inside the menu bar, wait and restart full countdown once pointer leaves.
	if nativeOn && p.backend.IsMouseInBar() {
		p.mu.Lock()
		if timerGen == p.autoCollapseGen && p.state == plugin.StateActive && (p.cfg.AutoCollapse || p.temporaryReveal) {
			p.autoCollapseStop = time.AfterFunc(time.Duration(autoSec)*time.Second, func() {
				defer func() {
					if r := recover(); r != nil {
						fmt.Fprintf(os.Stderr, "[tuck] menubar auto-collapse retry recovered panic: %v\n", r)
					}
				}()
				p.onAutoCollapseTimer(timerGen)
			})
		}
		p.mu.Unlock()
		return
	}

	p.mu.Lock()
	if timerGen != p.autoCollapseGen || p.state != plugin.StateActive || (!p.cfg.AutoCollapse && !p.temporaryReveal) || p.readOnlyConflict {
		p.mu.Unlock()
		return
	}
	p.cfg.Collapsed = true
	p.alwaysHiddenCollapsed = true
	closedPanel := p.tuckBar.Open
	p.tuckBar.Open = false
	p.autoCollapseStop = nil
	p.generation++
	nextGen := p.generation
	listener := p.onStatusChange
	p.mu.Unlock()

	if closedPanel {
		p.syncSeparatorExpandedVisual(false)
	}
	if nativeOn {
		p.syncNativeController(nextGen, false)
		p.spawnSafe("auto-collapse-refresh", func() {
			if settleInterval > 0 {
				time.Sleep(settleInterval * 2)
			}
			p.RefreshGeometry(nextGen)
		})
	}
	p.notifyStatus(listener)
}

// =========================================================================
// Truthful Health Computation & Status Snapshot
// =========================================================================

func (p *Plugin) computeHealthLocked(pendingCount int) (HealthState, string) {
	if p.bridgeError != "" {
		return HealthBridgeError, "原生桥接加载失败：" + p.bridgeError
	}
	if p.state != plugin.StateActive || !p.cfg.Enabled {
		return HealthDisabled, "顶栏收纳已停用"
	}
	if p.readOnlyConflict {
		mgrs := strings.Join(p.lastSnap.ConflictManagers, " / ")
		if mgrs == "" {
			mgrs = "外部菜单栏管理器"
		}
		return HealthManagerConflict, fmt.Sprintf("检测到外部菜单栏管理器冲突（%s）· 只读保护中，Tuck 已撤回占位条以防顶栏入口离屏", mgrs)
	}
	if p.hasGeometry && !p.lastSnap.AccessibilityTrusted {
		if pendingCount > 0 {
			return HealthNoPermission, fmt.Sprintf("未授予「辅助功能」权限，已配置的 %d 个隐藏项暂无法自动收纳，授权后将自动对账", pendingCount)
		}
		return HealthNoPermission, "未授予「辅助功能」权限，无法识别托管应用或执行物理排序"
	}
	if p.hasGeometry && !p.fullScreen && !p.lastSnap.MenuBarAutoHide {
		if !p.trayVisible || (p.lastSnap.SeparatorFound && !p.lastSnap.SeparatorOnScreen) {
			return HealthEntryOffScreen, DescribeEntryOffScreenHealth(p.lastSnap, p.trayVisible)
		}
	}
	if !p.hasGeometry || len(p.liveItems) == 0 {
		return HealthNoData, "暂未读取到可管理的本机菜单栏图标"
	}
	return HealthRunning, "运行中"
}

// Status returns a consistent immutable snapshot of the MenuBar organizer.
func (p *Plugin) Status() Status {
	p.mu.Lock()
	defer p.mu.Unlock()
	pendingIntents := p.pendingReconcileIntentsLocked()
	health, healthMsg := p.computeHealthLocked(len(pendingIntents))
	tb := p.tuckBar
	tb.Items = cloneLiveItems(p.tuckBar.Items)
	var pendingNames []string
	if len(pendingIntents) > 0 {
		pendingNames = make([]string, 0, len(pendingIntents))
		for _, intent := range pendingIntents {
			if it, ok, _ := ResolveTargetIdentity(p.liveItems, intent.ItemKey, intent.WindowID, "", "", ""); ok && it.Owner != "" {
				pendingNames = append(pendingNames, it.Owner)
			} else {
				pendingNames = append(pendingNames, intent.ItemKey)
			}
		}
	}
	return Status{
		Enabled:               p.state == plugin.StateActive && p.cfg.Enabled,
		Collapsed:             p.cfg.Collapsed,
		TemporaryReveal:       p.nativeActive && p.temporaryReveal,
		ExpandMode:            p.cfg.ExpandMode,
		ExpandTrigger:         p.cfg.ExpandTrigger,
		HoverDelayMs:          p.cfg.HoverDelayMs,
		AutoCollapse:          p.cfg.AutoCollapse,
		AutoCollapseSec:       p.cfg.AutoCollapseSec,
		SeparatorStyle:        p.cfg.SeparatorStyle,
		AlwaysHiddenEnabled:   p.cfg.AlwaysHiddenEnabled,
		AlwaysHiddenCollapsed: p.alwaysHiddenCollapsed,
		AlwaysVisible:         slices.Clone(p.cfg.AlwaysVisible),
		HiddenItems:           slices.Clone(p.cfg.HiddenItems),
		AlwaysHiddenItems:     slices.Clone(p.cfg.AlwaysHiddenItems),
		LiveItems:             cloneLiveItems(p.liveItems),
		Health:                health,
		HealthMessage:         healthMsg,
		ConflictLevel:         p.lastSnap.ConflictLevel,
		ConflictDetected:      p.lastSnap.ConflictDetected,
		ConflictManagers:      slices.Clone(p.lastSnap.ConflictManagers),
		ExternalSpacerCount:   p.lastSnap.ExternalSpacerCount,
		ReadOnlyConflict:      p.readOnlyConflict,
		BridgeError:           p.bridgeError,
		ScreenCaptureAccess:   p.lastSnap.ScreenCaptureAccess,
		AccessibilityTrusted:  p.lastSnap.AccessibilityTrusted,
		NativeSpacerOn:        p.nativeActive,
		SystemDragActive:      p.systemDragActive,
		TrayVisible:           p.trayVisible,
		FullScreen:            p.fullScreen,
		MenuBarAutoHide:       p.lastSnap.MenuBarAutoHide,
		SeparatorFound:        p.lastSnap.SeparatorFound,
		SeparatorX:            p.lastSnap.SeparatorX,
		SeparatorWidth:        p.lastSnap.SeparatorWidth,
		SeparatorOnScreen:     p.lastSnap.SeparatorOnScreen,
		SpacerOrderValid:      p.lastSnap.SpacerOrderValid || !p.lastSnap.SeparatorFound || !p.lastSnap.SpacerFound,
		NotchLeftX:            p.lastSnap.NotchLeftX,
		NotchRightX:           p.lastSnap.NotchRightX,
		TuckBar:               tb,
		Metrics:               p.metrics,
		Generation:            p.generation,
		PendingReconcileCount: len(pendingIntents),
		PendingReconcileItems: pendingNames,
		LastActionNote:        p.lastActionNote,
		LastError:             p.lastError,
	}
}
