package keepawake

import (
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"github.com/pocketlake/tuck/internal/brand"
	"github.com/pocketlake/tuck/internal/config"
	"github.com/pocketlake/tuck/internal/plugin"
)

// PowerInfo captures battery & AC adapter status from IOKit.
type PowerInfo struct {
	HasBattery     bool `json:"has_battery"`
	BatteryPercent int  `json:"battery_percent"`
	OnACPower      bool `json:"on_ac_power"`
}

// PowerBackend abstracts macOS IOKit IOPMAssertion + PowerSources for deterministic testing.
type PowerBackend interface {
	Acquire(assertionType string, reason string) (uint32, error)
	Release(assertionID uint32) error
	ReadPowerInfo() PowerInfo
}

// Status is the runtime snapshot exposed by the KeepAwake plugin.
type Status struct {
	Active              bool      `json:"active"`
	Indefinite          bool      `json:"indefinite"`
	AssertionID         uint32    `json:"assertion_id"`
	AssertionKind       string    `json:"assertion_kind"` // "display_and_system", "system_only", "none"
	TotalSeconds        int       `json:"total_seconds"`
	RemainingSeconds    int       `json:"remaining_seconds"`
	Progress            float64   `json:"progress"` // 0.0 .. 1.0
	EndsAt              time.Time `json:"ends_at,omitempty"`
	Power               PowerInfo `json:"power"`
	LidClosePolicy      string    `json:"lid_close_policy"`
	LowBatteryTriggered bool      `json:"low_battery_triggered"`
	LastMessage         string    `json:"last_message"`
}

// Global registry of active KeepAwake instances so OS signal handlers (SIGINT/SIGTERM)
// can guarantee strict IOPMAssertionRelease before process termination.
var (
	activePluginsMu sync.Mutex
	activePlugins   = map[*Plugin]struct{}{}
)

// ReleaseAllAssertions immediately releases every IOPMAssertion held by any KeepAwake plugin.
func ReleaseAllAssertions() {
	activePluginsMu.Lock()
	list := make([]*Plugin, 0, len(activePlugins))
	for p := range activePlugins {
		list = append(list, p)
	}
	activePluginsMu.Unlock()
	for _, p := range list {
		p.Stop("应用退出，已安全释放电源断言")
	}
}

// Plugin implements Tuck's native KeepAwake tool powered by IOKit IOPMAssertion.
type Plugin struct {
	callbacks plugin.HostCallbacks
	backend   PowerBackend
	nowFn     func() time.Time

	// opMu serializes lifecycle and power-guard transitions (StartDuration, Stop,
	// EvaluatePowerGuards, ApplyConfig, countdown expiry) so a concurrent AC power tick
	// can never race inside Stop() while Release() is running and spuriously restart KeepAwake.
	// Status() and non-expiring AddMinutes() only take mu so UI reads never block on IOKit.
	opMu sync.Mutex
	mu   sync.Mutex
	state               plugin.PluginState
	cfg                 config.KeepAwakeConfig
	active              bool
	indefinite          bool
	assertionID         uint32
	assertionKind       string
	totalSeconds        int
	remainingSeconds    int
	endsAt              time.Time
	power               PowerInfo
	lowBatteryTriggered bool
	lastMessage         string
	onStatusChange      func(Status)

	stopCh      chan struct{}
	doneCh      chan struct{}
	wakeCh      chan struct{}
	secInterval time.Duration
	pwrInterval time.Duration
}

// Meta returns declarative metadata for the KeepAwake plugin.
func Meta() plugin.PluginMeta {
	return plugin.PluginMeta{
		ID:           brand.KeepAwakePluginID,
		Name:         "防休眠",
		Version:      brand.Version,
		Description:  "融入原生 KeepYouAwake 能力，调用 IOKit 电源断言，支持定时倒计时、低电量保护与合盖策略。",
		Track:        plugin.TrackBuiltin,
		SettingsKind: "keepawake",
		Capabilities: []string{"IOPMAssertion", "IOPowerSources", "countdown", "lid-policy"},
		HostCaps:     plugin.DefaultHostCapabilities(),
		Rail: plugin.RailDescriptor{
			ShortLabel: "防休眠",
			IconName:   "coffee",
			AccentKey:  "amber",
			StageMode:  "keepawake",
		},
	}
}

// New creates a KeepAwake plugin using the native macOS IOKit backend (or a custom backend in tests).
func New(callbacks plugin.HostCallbacks, backend PowerBackend) *Plugin {
	return NewWithIntervals(callbacks, backend, time.Second, 10*time.Second)
}

// NewWithIntervals creates a KeepAwake plugin with custom countdown and power-guard ticker intervals
// (used by deterministic tests to verify idle zero-wakeup and active power transitions cleanly).
func NewWithIntervals(callbacks plugin.HostCallbacks, backend PowerBackend, secInterval, pwrInterval time.Duration) *Plugin {
	if backend == nil {
		backend = newNativePowerBackend()
	}
	if secInterval <= 0 {
		secInterval = time.Second
	}
	if pwrInterval <= 0 {
		pwrInterval = 10 * time.Second
	}
	p := &Plugin{
		callbacks:     callbacks,
		backend:       backend,
		nowFn:         time.Now,
		state:         plugin.StateLoaded,
		cfg:           config.DefaultKeepAwakeConfig(),
		assertionKind: "none",
		power:         backend.ReadPowerInfo(),
		stopCh:        make(chan struct{}),
		doneCh:        make(chan struct{}),
		wakeCh:        make(chan struct{}, 1),
		secInterval:   secInterval,
		pwrInterval:   pwrInterval,
	}
	activePluginsMu.Lock()
	activePlugins[p] = struct{}{}
	activePluginsMu.Unlock()

	go p.tickerLoop()
	return p
}

// SetStatusListener registers a callback triggered whenever countdown or active state updates.
func (p *Plugin) SetStatusListener(fn func(Status)) {
	p.mu.Lock()
	p.onStatusChange = fn
	p.mu.Unlock()
}

func (p *Plugin) ID() string                 { return brand.KeepAwakePluginID }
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
	durMin := p.cfg.DefaultDurationMin
	p.mu.Unlock()
	return p.StartDuration(durMin)
}

func (p *Plugin) Deactivate() error {
	p.Stop("已停止保持清醒")
	return nil
}

func (p *Plugin) ApplyConfig(rawJSON json.RawMessage) error {
	if len(rawJSON) == 0 {
		return nil
	}
	var next config.KeepAwakeConfig
	if err := json.Unmarshal(rawJSON, &next); err != nil {
		return err
	}
	next.Normalize()

	p.opMu.Lock()
	p.mu.Lock()
	prev := p.cfg
	p.cfg = next
	isActive := p.active
	needReacquire := isActive && (prev.AllowDisplaySleep != next.AllowDisplaySleep || prev.LidClosePolicy != next.LidClosePolicy)
	needPowerEval := isActive || prev.AutoEnableOnAC != next.AutoEnableOnAC ||
		prev.LowBatteryDisable != next.LowBatteryDisable || prev.LowBatteryThreshold != next.LowBatteryThreshold
	p.mu.Unlock()

	var (
		reacqErr error
		notify   bool
		listener func(Status)
	)
	if needReacquire {
		reacqErr, notify, listener = p.reacquireAssertionLocked()
	}
	if reacqErr == nil && needPowerEval {
		evalNotify, evalListener := p.evaluatePowerGuardsLocked()
		if evalNotify {
			notify = true
			listener = evalListener
		}
	}
	p.opMu.Unlock()

	p.wakeTickerLoop()
	if notify && listener != nil {
		listener(p.Status())
	}
	return reacqErr
}

func (p *Plugin) Invoke(method string, input []byte) ([]byte, error) {
	switch method {
	case "get_status":
		return json.Marshal(p.Status())
	case "start":
		var req struct {
			Minutes int `json:"minutes"`
		}
		_ = json.Unmarshal(input, &req)
		if err := p.StartDuration(req.Minutes); err != nil {
			return nil, err
		}
		return json.Marshal(p.Status())
	case "add_minutes":
		var req struct {
			Minutes int `json:"minutes"`
		}
		_ = json.Unmarshal(input, &req)
		if req.Minutes <= 0 {
			req.Minutes = 15
		}
		p.AddMinutes(req.Minutes)
		return json.Marshal(p.Status())
	case "stop":
		p.Stop("已手动停止防休眠")
		return json.Marshal(p.Status())
	default:
		return json.Marshal(p.Status())
	}
}

func (p *Plugin) Close() error {
	activePluginsMu.Lock()
	delete(activePlugins, p)
	activePluginsMu.Unlock()

	// Stop the background ticker goroutine first so no final EvaluatePowerGuards tick
	// can race past Close()'s final Stop() and re-acquire an assertion.
	select {
	case <-p.stopCh:
	default:
		close(p.stopCh)
	}
	<-p.doneCh
	p.Stop("插件关闭，已释放电源断言")
	return nil
}

func (p *Plugin) desiredAssertionType(cfg config.KeepAwakeConfig, pwr PowerInfo) (string, string) {
	// When lid-close policy requests background keep-awake (or AC-only lid keep-awake while on AC),
	// or user allows display sleep, use PreventUserIdleSystemSleep; otherwise prevent both display and system sleep.
	if cfg.AllowDisplaySleep {
		return assertionTypeSystemSleep, "system_only"
	}
	if cfg.LidClosePolicy == "keep_background" || (cfg.LidClosePolicy == "ac_only" && pwr.OnACPower) {
		return assertionTypeDisplaySleep, "display_and_system"
	}
	return assertionTypeDisplaySleep, "display_and_system"
}

// StartDuration activates KeepAwake for durationMinutes (0 means indefinite ∞).
func (p *Plugin) StartDuration(durationMinutes int) error {
	p.opMu.Lock()
	err, notify, listener := p.startDurationLocked(durationMinutes)
	p.opMu.Unlock()

	p.wakeTickerLoop()
	if notify && listener != nil {
		listener(p.Status())
	}
	return err
}

func (p *Plugin) startDurationLocked(durationMinutes int) (error, bool, func(Status)) {
	pwr := p.backend.ReadPowerInfo()

	p.mu.Lock()
	p.power = pwr
	cfg := p.cfg
	// Check low battery protection before acquiring assertion.
	if cfg.LowBatteryDisable && pwr.HasBattery && !pwr.OnACPower && pwr.BatteryPercent > 0 && pwr.BatteryPercent < cfg.LowBatteryThreshold {
		msg := fmt.Sprintf("当前电量 %d%% 低于阈值 %d%%，已暂停防休眠", pwr.BatteryPercent, cfg.LowBatteryThreshold)
		p.lowBatteryTriggered = true
		p.lastMessage = msg
		listener := p.onStatusChange
		p.mu.Unlock()
		_, stopListener := p.stopLocked(msg)
		if stopListener != nil {
			listener = stopListener
		}
		return nil, true, listener
	}

	oldID := p.assertionID
	p.assertionID = 0
	p.mu.Unlock()

	if oldID != 0 {
		_ = p.backend.Release(oldID)
	}

	assertType, kind := p.desiredAssertionType(cfg, pwr)
	id, err := p.backend.Acquire(assertType, "Tuck KeepAwake Active")
	if err != nil {
		p.mu.Lock()
		p.active = false
		p.state = plugin.StateDeactivated
		p.assertionKind = "none"
		p.lastMessage = "创建 IOKit 电源断言失败：" + err.Error()
		listener := p.onStatusChange
		p.mu.Unlock()
		return err, true, listener
	}

	now := p.nowFn()
	p.mu.Lock()
	p.assertionID = id
	p.assertionKind = kind
	p.active = true
	p.state = plugin.StateActive
	p.cfg.Enabled = true
	p.cfg.DefaultDurationMin = durationMinutes
	p.lowBatteryTriggered = false
	if durationMinutes <= 0 {
		p.indefinite = true
		p.totalSeconds = 0
		p.remainingSeconds = 0
		p.endsAt = time.Time{}
		p.lastMessage = "保持清醒中（手动关闭前持续生效）"
	} else {
		p.indefinite = false
		p.totalSeconds = durationMinutes * 60
		p.remainingSeconds = durationMinutes * 60
		p.endsAt = now.Add(time.Duration(durationMinutes) * time.Minute)
		p.lastMessage = fmt.Sprintf("保持清醒中（%d 分钟）", durationMinutes)
	}
	listener := p.onStatusChange
	p.mu.Unlock()
	return nil, true, listener
}

// AddMinutes extends an active timed session (or starts a new timed session if inactive).
func (p *Plugin) AddMinutes(minutes int) {
	if minutes <= 0 {
		return
	}
	p.mu.Lock()
	active := p.active
	indef := p.indefinite
	if active && !indef {
		addSec := minutes * 60
		p.remainingSeconds += addSec
		p.totalSeconds += addSec
		p.endsAt = p.nowFn().Add(time.Duration(p.remainingSeconds) * time.Second)
		p.lastMessage = fmt.Sprintf("已延长 %d 分钟", minutes)
		listener := p.onStatusChange
		p.mu.Unlock()
		if listener != nil {
			listener(p.Status())
		}
		return
	}
	p.mu.Unlock()
	if !active {
		_ = p.StartDuration(minutes)
	}
}

// Stop releases the IOKit assertion immediately and returns to standby.
func (p *Plugin) Stop(reason string) {
	p.opMu.Lock()
	wasActive, listener := p.stopLocked(reason)
	p.opMu.Unlock()

	p.wakeTickerLoop()
	if wasActive && listener != nil {
		listener(p.Status())
	}
}

func (p *Plugin) stopLocked(reason string) (bool, func(Status)) {
	p.mu.Lock()
	oldID := p.assertionID
	p.assertionID = 0
	wasActive := p.active
	autoAC := p.cfg.AutoEnableOnAC
	p.active = false
	p.indefinite = false
	p.remainingSeconds = 0
	p.totalSeconds = 0
	p.endsAt = time.Time{}
	p.assertionKind = "none"
	p.state = plugin.StateDeactivated
	p.cfg.Enabled = false
	if reason != "" {
		p.lastMessage = reason
	}
	listener := p.onStatusChange
	p.mu.Unlock()

	if oldID != 0 {
		_ = p.backend.Release(oldID)
	}
	// Snapshot live AC state while still holding opMu so no concurrent EvaluatePowerGuards
	// tick can observe !active with stale prevAC=false and spuriously re-acquire an assertion.
	if wasActive && autoAC {
		pwr := p.backend.ReadPowerInfo()
		p.mu.Lock()
		p.power = pwr
		p.mu.Unlock()
	}
	return wasActive, listener
}

func (p *Plugin) reacquireAssertionLocked() (error, bool, func(Status)) {
	p.mu.Lock()
	if !p.active {
		p.mu.Unlock()
		return nil, false, nil
	}
	oldID := p.assertionID
	p.assertionID = 0
	cfg := p.cfg
	pwr := p.power
	p.mu.Unlock()

	if oldID != 0 {
		_ = p.backend.Release(oldID)
	}
	assertType, kind := p.desiredAssertionType(cfg, pwr)
	id, err := p.backend.Acquire(assertType, "Tuck KeepAwake Active")
	if err != nil {
		wasActive, listener := p.stopLocked("切换电源断言失败：" + err.Error())
		return err, wasActive, listener
	}
	p.mu.Lock()
	p.assertionID = id
	p.assertionKind = kind
	listener := p.onStatusChange
	p.mu.Unlock()
	return nil, true, listener
}

// StepSecond advances countdown by 1 second (called by background ticker or unit tests).
func (p *Plugin) StepSecond() {
	p.mu.Lock()
	if !p.active || p.indefinite {
		p.mu.Unlock()
		return
	}
	if p.remainingSeconds > 1 {
		p.remainingSeconds--
		listener := p.onStatusChange
		p.mu.Unlock()
		if listener != nil {
			listener(p.Status())
		}
		return
	}
	p.mu.Unlock()

	p.opMu.Lock()
	p.mu.Lock()
	shouldExpire := p.active && !p.indefinite && p.remainingSeconds <= 1
	p.mu.Unlock()
	var (
		wasActive bool
		listener  func(Status)
	)
	if shouldExpire {
		wasActive, listener = p.stopLocked("倒计时归零，已恢复系统休眠策略")
	}
	p.opMu.Unlock()

	if shouldExpire {
		p.wakeTickerLoop()
		if wasActive && listener != nil {
			listener(p.Status())
		}
	}
}

// EvaluatePowerGuards refreshes battery/AC info and enforces low-battery stop and AC auto-enable.
func (p *Plugin) EvaluatePowerGuards() {
	p.opMu.Lock()
	notify, listener := p.evaluatePowerGuardsLocked()
	p.opMu.Unlock()

	if notify {
		p.wakeTickerLoop()
		if listener != nil {
			listener(p.Status())
		}
	}
}

func (p *Plugin) evaluatePowerGuardsLocked() (bool, func(Status)) {
	pwr := p.backend.ReadPowerInfo()
	p.mu.Lock()
	prevAC := p.power.OnACPower
	p.power = pwr
	cfg := p.cfg
	active := p.active
	p.mu.Unlock()

	if active && cfg.LowBatteryDisable && pwr.HasBattery && !pwr.OnACPower && pwr.BatteryPercent > 0 && pwr.BatteryPercent < cfg.LowBatteryThreshold {
		p.mu.Lock()
		p.lowBatteryTriggered = true
		p.mu.Unlock()
		wasActive, listener := p.stopLocked(fmt.Sprintf("电量低于 %d%%，已自动停止防休眠并释放断言", cfg.LowBatteryThreshold))
		return wasActive, listener
	}
	if !active && cfg.AutoEnableOnAC && pwr.OnACPower && !prevAC {
		_, notify, listener := p.startDurationLocked(cfg.DefaultDurationMin)
		return notify, listener
	}
	return false, nil
}

func (p *Plugin) wakeTickerLoop() {
	if p == nil || p.wakeCh == nil {
		return
	}
	select {
	case p.wakeCh <- struct{}{}:
	default:
	}
}

func (p *Plugin) tickerLoop() {
	defer close(p.doneCh)
	var (
		secTicker *time.Ticker
		pwrTicker *time.Ticker
		secC      <-chan time.Time
		pwrC      <-chan time.Time
	)
	stopTickers := func() {
		if secTicker != nil {
			secTicker.Stop()
			secTicker = nil
			secC = nil
		}
		if pwrTicker != nil {
			pwrTicker.Stop()
			pwrTicker = nil
			pwrC = nil
		}
	}
	defer stopTickers()

	syncTimers := func() {
		p.mu.Lock()
		needSec := p.active && !p.indefinite
		// Keep tracking AC power transitions whenever AutoEnableOnAC is enabled (even while active)
		// so plugging AC during an active session never causes a spurious restart on Stop/expiry.
		// Default standby (inactive && !AutoEnableOnAC) still arms 0 timers (0 wakeups/sec).
		needPwr := (p.active && p.cfg.LowBatteryDisable) || p.cfg.AutoEnableOnAC
		secInt := p.secInterval
		pwrInt := p.pwrInterval
		p.mu.Unlock()

		if needSec && secTicker == nil {
			secTicker = time.NewTicker(secInt)
			secC = secTicker.C
		} else if !needSec && secTicker != nil {
			secTicker.Stop()
			secTicker = nil
			secC = nil
		}

		if needPwr && pwrTicker == nil {
			pwrTicker = time.NewTicker(pwrInt)
			pwrC = pwrTicker.C
		} else if !needPwr && pwrTicker != nil {
			pwrTicker.Stop()
			pwrTicker = nil
			pwrC = nil
		}
	}

	syncTimers()
	for {
		select {
		case <-p.stopCh:
			return
		case <-p.wakeCh:
			syncTimers()
		case <-secC:
			p.StepSecond()
			syncTimers()
		case <-pwrC:
			p.EvaluatePowerGuards()
			syncTimers()
		}
	}
}

// Status returns an immutable snapshot of KeepAwake runtime state.
func (p *Plugin) Status() Status {
	p.mu.Lock()
	defer p.mu.Unlock()
	prog := 0.0
	if p.active {
		if p.indefinite {
			prog = 1.0
		} else if p.totalSeconds > 0 {
			prog = float64(p.remainingSeconds) / float64(p.totalSeconds)
			if prog < 0 {
				prog = 0
			}
			if prog > 1 {
				prog = 1
			}
		}
	}
	return Status{
		Active:              p.active,
		Indefinite:          p.indefinite,
		AssertionID:         p.assertionID,
		AssertionKind:       p.assertionKind,
		TotalSeconds:        p.totalSeconds,
		RemainingSeconds:    p.remainingSeconds,
		Progress:            prog,
		EndsAt:              p.endsAt,
		Power:               p.power,
		LidClosePolicy:      p.cfg.LidClosePolicy,
		LowBatteryTriggered: p.lowBatteryTriggered,
		LastMessage:         p.lastMessage,
	}
}

// FormatCountdown formats remaining seconds as HH:MM:SS or "∞ 持续中".
func FormatCountdown(st Status) string {
	if !st.Active {
		return "00:00:00"
	}
	if st.Indefinite {
		return "∞ 持续中"
	}
	sec := st.RemainingSeconds
	if sec < 0 {
		sec = 0
	}
	h := sec / 3600
	m := (sec % 3600) / 60
	s := sec % 60
	return fmt.Sprintf("%02d:%02d:%02d", h, m, s)
}

// FormatShortCountdown formats remaining time compactly for TopBar pill and Tray tile (e.g. "42:18" or "∞").
func FormatShortCountdown(st Status) string {
	if !st.Active {
		return "未开启"
	}
	if st.Indefinite {
		return "∞"
	}
	sec := st.RemainingSeconds
	if sec < 0 {
		sec = 0
	}
	h := sec / 3600
	m := (sec % 3600) / 60
	s := sec % 60
	if h > 0 {
		return fmt.Sprintf("%d:%02d:%02d", h, m, s)
	}
	return fmt.Sprintf("%02d:%02d", m, s)
}
