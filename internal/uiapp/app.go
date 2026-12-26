package uiapp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"

	"macos-toolkit/internal/brand"
	"macos-toolkit/internal/config"
	"macos-toolkit/internal/plugin"
)

// Controller holds all reactive state, the plugin manager, config watcher,
// and desktop integrations (tray, permissions, frontmost app).
type Controller struct {
	opts      LaunchOptions
	scope     *core.Scope
	backend   *plugin.NativeExtBackend
	manager   *plugin.Manager
	watcher   *config.Watcher
	tray      *desktop.Tray
	stopGuide func()

	mu            sync.Mutex
	appCfg        config.AppConfig
	frontmostSnap plugin.FrontmostSnapshot

	// Reactive UI signals
	SelectedPluginID *core.Signal[string]
	Plugins          *core.Signal[[]plugin.Snapshot]
	SideConfig       *core.Signal[config.SideChordConfig]
	SideStatus       *core.Signal[SideChordStatus]
	Devices          *core.Signal[[]HIDDevice]
	Accessibility    *core.Signal[core.PermissionStatus]
	Frontmost        *core.Signal[plugin.FrontmostSnapshot]
	BannerNotice     *core.Signal[string]
	SimOutput        *core.Signal[string]
	ActivityLog      *core.Signal[[]string]
	ConfigReloadNote *core.Signal[string]

	// Editable draft state for the 6-slot visual editor
	SlotKindSignals map[string]*core.Signal[config.SlotKind]
	SlotKeySignals  map[string]*core.Signal[string]
	UpHoldMsText    *core.Signal[string]
	DownHoldMsText  *core.Signal[string]
	RepeatMsText    *core.Signal[string]
	ChordHoldMsText *core.Signal[string]
}

// NewController initializes the reactive plugin host inside an NSGo scope.
func NewController(cx *core.Scope, opts LaunchOptions) *Controller {
	if opts.ConfigPath == "" {
		opts.ConfigPath = brand.ConfigPath()
	}
	cfg, err := config.EnsureAndLoad(opts.ConfigPath)
	if err != nil {
		cfg = config.DefaultAppConfig()
	}
	if opts.EnableLiveHook {
		sc := cfg.SideChord()
		sc.LiveCapture = true
		cfg.SetSideChord(sc)
	}
	sc := cfg.SideChord()

	c := &Controller{
		opts:             opts,
		scope:            cx,
		appCfg:           cfg,
		SelectedPluginID: core.NewSignal(cx, brand.SideChordPluginID),
		Plugins:          core.NewSignalFunc(cx, []plugin.Snapshot(nil), slices.Equal),
		SideConfig:       core.NewSignal(cx, sc),
		SideStatus:       core.NewSignal(cx, SideChordStatus{MiddleButtonPassthrough: true, UpButton: sc.UpButton, DownButton: sc.DownButton}),
		Devices:          core.NewSignalFunc(cx, []HIDDevice(nil), func(a, b []HIDDevice) bool { return false }),
		Accessibility:    core.NewSignal(cx, core.PermissionUnknown),
		Frontmost:        core.NewSignal(cx, plugin.FrontmostSnapshot{}),
		BannerNotice:     core.NewSignal(cx, ""),
		SimOutput:        core.NewSignal(cx, "点击下方手势按钮，在安全隔离模式下直接调用 .dylib 真实 C 状态机（零系统按键副作用）"),
		ActivityLog:      core.NewSignalFunc(cx, []string(nil), slices.Equal),
		ConfigReloadNote: core.NewSignal(cx, fmt.Sprintf("配置已加载：%s", opts.ConfigPath)),
		SlotKindSignals:  make(map[string]*core.Signal[config.SlotKind], 6),
		SlotKeySignals:   make(map[string]*core.Signal[string], 6),
		UpHoldMsText:     core.NewSignal(cx, strconv.Itoa(sc.UpHoldMs)),
		DownHoldMsText:   core.NewSignal(cx, strconv.Itoa(sc.DownHoldMs)),
		RepeatMsText:     core.NewSignal(cx, strconv.Itoa(sc.RepeatIntervalMs)),
		ChordHoldMsText:  core.NewSignal(cx, strconv.Itoa(sc.ChordHoldMs)),
	}

	c.initSlotDraftSignals(cx, sc.Slots)

	c.backend = plugin.NewNativeExtBackend(cx)
	tsxStub := plugin.NewTSXBackendStub()
	c.manager = plugin.NewManager(opts.PluginDirs, plugin.HostCallbacks{
		OnMetaRegistered: func(pluginID string, meta plugin.PluginMeta) {
			c.appendLog(fmt.Sprintf("插件已注册: %s (%s v%s)", meta.Name, meta.Track, meta.Version))
			c.refreshPlugins()
		},
		OnEvent: func(ev plugin.PluginEvent) {
			cx.Post(func() {
				c.appendLog(fmt.Sprintf("[%s] %s", ev.Kind, ev.Message))
				c.RefreshSideChordStatus()
			})
		},
		OnLog: func(pluginID, level, msg string) {
			cx.Post(func() {
				c.appendLog(fmt.Sprintf("[%s/%s] %s", pluginID, level, msg))
			})
		},
		FrontmostApp: func() plugin.FrontmostSnapshot {
			c.mu.Lock()
			defer c.mu.Unlock()
			return c.frontmostSnap
		},
	}, c.backend, tsxStub)
	c.manager.SetRefreshHook(func() {
		cx.Post(c.refreshPlugins)
	})

	if err := c.manager.DiscoverAndLoad(context.Background(), cfg); err != nil {
		c.BannerNotice.Set("插件加载警告: " + err.Error())
	}
	c.refreshPlugins()
	c.RefreshSideChordStatus()
	c.ProbeDevices()
	c.RefreshPermissions()
	c.RefreshFrontmostApp()

	// Start config.json hot-reload watcher.
	c.watcher = config.NewWatcher(opts.ConfigPath, 400*time.Millisecond,
		func(newCfg config.AppConfig) {
			cx.Post(func() {
				c.onExternalConfigReload(newCfg)
			})
		},
		func(watchErr error) {
			cx.Post(func() {
				c.ConfigReloadNote.Set("配置热重载解析失败: " + watchErr.Error())
			})
		},
	)
	c.watcher.Start()

	// Periodically refresh frontmost app & accessibility permission gently.
	stopPoll := make(chan struct{})
	go func() {
		ticker := time.NewTicker(1500 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-stopPoll:
				return
			case <-ticker.C:
				cx.Post(func() {
					c.RefreshFrontmostApp()
					c.RefreshPermissions()
				})
			}
		}
	}()

	cx.Cleanup(func() {
		close(stopPoll)
		if c.stopGuide != nil {
			c.stopGuide()
			c.stopGuide = nil
		}
		if c.watcher != nil {
			c.watcher.Stop()
		}
		_ = c.manager.Close()
	})

	return c
}

// StartApp returns the nsgo.Run app bootstrap function (StartHidden tray host).
func StartApp(opts LaunchOptions) func(*core.Scope) {
	return func(app *core.Scope) {
		desktop.SetShutdownMode(app, desktop.ShutdownOnExplicit)
		ctrl := NewController(app, opts)
		nsgo.SetMainView(app, func(cx *core.Scope) core.Node {
			return SettingsRootView(cx, ctrl)
		})
		if !opts.SkipTray {
			ctrl.setupTray(app)
		}
		if opts.ShowWindow {
			if w := app.MainWindow(); w != nil {
				w.Show()
				w.Focus()
			}
		}
	}
}

func (c *Controller) setupTray(app *core.Scope) {
	panel := desktop.OpenPanel(app, desktop.PanelOptions{
		Width:      320,
		Height:     246,
		HideOnBlur: true,
	}, func(cx *core.Scope) core.Node {
		return TrayPanelView(cx, c, func() {
			if w := app.MainWindow(); w != nil {
				w.Show()
				w.Focus()
			}
		})
	})
	c.tray = desktop.NewTray(app, desktop.TrayOptions{
		Icon:     buildTrayTemplatePNG(),
		Template: true,
		Title:    "TK",
		Tooltip:  brand.AppName + " · 插件制 macOS 极简工具箱",
		Panel:    panel,
		Menu: func() []desktop.MenuItem {
			return c.buildTrayMenu(app)
		},
	})
	if c.opts.ShowTrayPanel {
		panel.Show()
		panel.Focus()
	}
}

// buildTrayTemplatePNG generates a crisp 36x36 (@2x 18pt) monochrome template
// icon depicting a minimal 2x2 toolkit grid for the macOS menu bar.
func buildTrayTemplatePNG() []byte {
	const size = 36
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	black := color.NRGBA{0, 0, 0, 255}
	drawRoundedBox := func(x0, y0, x1, y1 int) {
		for y := y0; y < y1; y++ {
			for x := x0; x < x1; x++ {
				// Trim 1px outer corners for soft macOS glyph geometry.
				if (x == x0 || x == x1-1) && (y == y0 || y == y1-1) {
					continue
				}
				img.SetNRGBA(x, y, black)
			}
		}
	}
	// Outer rounded frame (2px stroke)
	for y := 4; y < 32; y++ {
		for x := 4; x < 32; x++ {
			onEdge := x < 7 || x >= 29 || y < 7 || y >= 29
			if !onEdge {
				continue
			}
			// Cut 2px rounded corners
			dx := min(x-4, 31-x)
			dy := min(y-4, 31-y)
			if dx+dy < 2 {
				continue
			}
			img.SetNRGBA(x, y, black)
		}
	}
	// Inner 2x2 modular plugin dots
	drawRoundedBox(10, 10, 16, 16)
	drawRoundedBox(20, 10, 26, 16)
	drawRoundedBox(10, 20, 16, 26)
	drawRoundedBox(20, 20, 26, 26)

	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	return buf.Bytes()
}

func (c *Controller) buildTrayMenu(app *core.Scope) []desktop.MenuItem {
	sc := c.SideConfig.Get()
	st := c.SideStatus.Get()
	modeLabel := "运行模式：安全隔离（Dry-Run，不抢占鼠标）"
	if st.LiveTapActive {
		modeLabel = "运行模式：实时侧键拦截生效中"
	} else if sc.LiveCapture {
		modeLabel = "运行模式：等待辅助功能权限后生效"
	}
	legacyLabel := ""
	if c.opts.LegacyStatus.Detected {
		legacyLabel = fmt.Sprintf("检测到线上守护进程 PID %d（已自动避让）", c.opts.LegacyStatus.PID)
	}

	items := []desktop.MenuItem{
		{Label: fmt.Sprintf("%s %s", brand.AppName, brand.Version), Disabled: true},
		{Label: modeLabel, Disabled: true},
	}
	if legacyLabel != "" {
		items = append(items, desktop.MenuItem{Label: legacyLabel, Disabled: true})
	}
	items = append(items,
		desktop.MenuItem{Separator: true},
		desktop.MenuItem{
			Label: "打开工具箱设置…",
			OnSelect: func() {
				if w := app.MainWindow(); w != nil {
					w.Show()
					w.Focus()
				}
			},
		},
		desktop.MenuItem{
			Label:     "启用 1 号插件：双侧键 3×2 引擎",
			Checkable: true,
			Checked:   sc.Enabled,
			OnSelect: func() {
				c.ToggleSideChordEnabled(!sc.Enabled)
			},
		},
		desktop.MenuItem{
			Label:     "实时侧键拦截 (CGEventTap)",
			Checkable: true,
			Checked:   sc.LiveCapture,
			Disabled:  !sc.Enabled,
			OnSelect: func() {
				c.ToggleLiveCapture(!sc.LiveCapture)
			},
		},
		desktop.MenuItem{Separator: true},
		desktop.MenuItem{
			Label: "引导开启辅助功能权限…",
			OnSelect: func() {
				c.StartAccessibilityGuide()
			},
		},
		desktop.MenuItem{
			Label: "立即重载 config.json",
			OnSelect: func() {
				c.ReloadConfigFromDisk()
			},
		},
		desktop.MenuItem{Separator: true},
		desktop.MenuItem{Label: "退出 " + brand.AppName, Role: desktop.MenuQuit},
	)
	return items
}

func (c *Controller) initSlotDraftSignals(cx *core.Scope, slots config.ChordSlots) {
	pairs := []struct {
		key  string
		expr string
	}{
		{"up_tap", slots.UpTap},
		{"up_hold", slots.UpHold},
		{"down_tap", slots.DownTap},
		{"down_hold", slots.DownHold},
		{"chord_tap", slots.ChordTap},
		{"chord_hold", slots.ChordHold},
	}
	for _, p := range pairs {
		sp := config.ParseSlotSpec(p.expr)
		c.SlotKindSignals[p.key] = core.NewSignal(cx, sp.Kind)
		c.SlotKeySignals[p.key] = core.NewSignal(cx, sp.Key)
	}
}

func (c *Controller) syncDraftFromConfig(sc config.SideChordConfig) {
	pairs := []struct {
		key  string
		expr string
	}{
		{"up_tap", sc.Slots.UpTap},
		{"up_hold", sc.Slots.UpHold},
		{"down_tap", sc.Slots.DownTap},
		{"down_hold", sc.Slots.DownHold},
		{"chord_tap", sc.Slots.ChordTap},
		{"chord_hold", sc.Slots.ChordHold},
	}
	for _, p := range pairs {
		sp := config.ParseSlotSpec(p.expr)
		if sig, ok := c.SlotKindSignals[p.key]; ok {
			sig.Set(sp.Kind)
		}
		if sig, ok := c.SlotKeySignals[p.key]; ok {
			sig.Set(sp.Key)
		}
	}
	c.UpHoldMsText.Set(strconv.Itoa(sc.UpHoldMs))
	c.DownHoldMsText.Set(strconv.Itoa(sc.DownHoldMs))
	c.RepeatMsText.Set(strconv.Itoa(sc.RepeatIntervalMs))
	c.ChordHoldMsText.Set(strconv.Itoa(sc.ChordHoldMs))
}

func (c *Controller) slotExprFromDraft(slotKey string) string {
	kind := c.SlotKindSignals[slotKey].Get()
	key := c.SlotKeySignals[slotKey].Get()
	return config.FormatSlotSpec(config.SlotSpec{Kind: kind, Key: key})
}

// Manager returns the underlying plugin manager (used in tests and diagnostics).
func (c *Controller) Manager() *plugin.Manager {
	return c.manager
}

func (c *Controller) refreshPlugins() {
	c.Plugins.Set(c.manager.Snapshots())
}

func (c *Controller) appendLog(line string) {
	stamp := time.Now().Format("15:04:05")
	entry := fmt.Sprintf("[%s] %s", stamp, line)
	c.ActivityLog.Update(func(prev []string) []string {
		next := make([]string, 0, min(len(prev)+1, 14))
		next = append(next, entry)
		for i := 0; i < len(prev) && len(next) < 14; i++ {
			next = append(next, prev[i])
		}
		return next
	})
}

// RefreshPermissions checks macOS Accessibility permission status.
func (c *Controller) RefreshPermissions() {
	c.scope.PermissionStatus(core.PermissionAccessibility, func(st core.PermissionStatus) {
		c.Accessibility.Set(st)
	})
}

// StartAccessibilityGuide triggers NSGo's native macOS desktop.GuidePermission panel.
func (c *Controller) StartAccessibilityGuide() {
	if c.stopGuide != nil {
		c.stopGuide()
		c.stopGuide = nil
	}
	c.appendLog("已打开 macOS 辅助功能权限引导 (desktop.GuidePermission)")
	c.stopGuide = desktop.GuidePermission(c.scope, core.PermissionAccessibility, desktop.GuideOptions{}, func(st core.PermissionStatus) {
		c.Accessibility.Set(st)
		c.RefreshSideChordStatus()
		c.appendLog(fmt.Sprintf("辅助功能权限引导回调: %v", st))
	})
}

// RefreshFrontmostApp reads the frontmost macOS application via NSGo desktop.FrontmostApp.
func (c *Controller) RefreshFrontmostApp() {
	info := desktop.FrontmostApp(c.scope)
	snap := plugin.FrontmostSnapshot{
		BundleID:   info.ID,
		Name:       info.Name,
		PID:        info.PID,
		FullScreen: info.FullScreen,
	}
	c.mu.Lock()
	c.frontmostSnap = snap
	c.mu.Unlock()
	c.Frontmost.Set(snap)
}

// RefreshSideChordStatus fetches runtime diagnostics from plugin #1 (.dylib).
func (c *Controller) RefreshSideChordStatus() {
	out, err := c.manager.Invoke(brand.SideChordPluginID, "get_status", nil)
	if err != nil {
		return
	}
	var st SideChordStatus
	if err := json.Unmarshal(out, &st); err == nil {
		c.SideStatus.Set(st)
	}
}

// ProbeDevices triggers a strictly READ-ONLY IOKit HID probe in plugin #1.
func (c *Controller) ProbeDevices() {
	out, err := c.manager.Invoke(brand.SideChordPluginID, "probe_devices", nil)
	if err != nil {
		c.appendLog("HID 只读探测失败: " + err.Error())
		return
	}
	var list []HIDDevice
	if err := json.Unmarshal(out, &list); err != nil {
		c.appendLog("HID 探测结果解析失败: " + err.Error())
		return
	}
	c.Devices.Set(list)
}

// ToggleSideChordEnabled enables or disables plugin #1 and persists config.json.
func (c *Controller) ToggleSideChordEnabled(enabled bool) {
	c.mu.Lock()
	sc := c.appCfg.SideChord()
	sc.Enabled = enabled
	if !enabled {
		sc.LiveCapture = false
	}
	c.appCfg.SetSideChord(sc)
	cfgCopy := c.appCfg
	c.mu.Unlock()

	c.commitConfig(cfgCopy, fmt.Sprintf("1 号插件已%s", boolText(enabled, "启用", "停用")))
}

// ToggleLiveCapture explicitly toggles real CGEventTap interception.
func (c *Controller) ToggleLiveCapture(enable bool) {
	c.mu.Lock()
	sc := c.appCfg.SideChord()
	sc.LiveCapture = enable
	if enable {
		sc.Enabled = true
	}
	c.appCfg.SetSideChord(sc)
	cfgCopy := c.appCfg
	c.mu.Unlock()

	msg := "已切换至安全隔离模式（释放 CGEventTap）"
	if enable {
		msg = "已请求开启实时侧键拦截 (CGEventTap)"
	}
	c.commitConfig(cfgCopy, msg)
}

// SaveDraftConfig parses the 6-slot visual editor values, persists config.json,
// and hot-applies them to the loaded .dylib plugin.
func (c *Controller) SaveDraftConfig() {
	c.mu.Lock()
	sc := c.appCfg.SideChord()
	c.mu.Unlock()

	sc.Slots = config.ChordSlots{
		UpTap:     c.slotExprFromDraft("up_tap"),
		UpHold:    c.slotExprFromDraft("up_hold"),
		DownTap:   c.slotExprFromDraft("down_tap"),
		DownHold:  c.slotExprFromDraft("down_hold"),
		ChordTap:  c.slotExprFromDraft("chord_tap"),
		ChordHold: c.slotExprFromDraft("chord_hold"),
	}
	if v, err := strconv.Atoi(strings.TrimSpace(c.UpHoldMsText.Get())); err == nil {
		sc.UpHoldMs = v
	}
	if v, err := strconv.Atoi(strings.TrimSpace(c.DownHoldMsText.Get())); err == nil {
		sc.DownHoldMs = v
	}
	if v, err := strconv.Atoi(strings.TrimSpace(c.RepeatMsText.Get())); err == nil {
		sc.RepeatIntervalMs = v
	}
	if v, err := strconv.Atoi(strings.TrimSpace(c.ChordHoldMsText.Get())); err == nil {
		sc.ChordHoldMs = v
	}
	sc.Normalize()

	c.mu.Lock()
	c.appCfg.SetSideChord(sc)
	cfgCopy := c.appCfg
	c.mu.Unlock()

	c.syncDraftFromConfig(sc)
	c.commitConfig(cfgCopy, "6 槽映射与阈值已保存并热生效")
}

// ResetDefaultPreset restores the canonical ERGO M575 3x2 preset while keeping
// the current safe/live capture switch intact.
func (c *Controller) ResetDefaultPreset() {
	c.mu.Lock()
	cur := c.appCfg.SideChord()
	def := config.DefaultSideChordConfig()
	def.Enabled = cur.Enabled
	def.LiveCapture = cur.LiveCapture
	c.appCfg.SetSideChord(def)
	cfgCopy := c.appCfg
	c.mu.Unlock()

	c.syncDraftFromConfig(def)
	c.commitConfig(cfgCopy, "已恢复默认 3×2 预设（Enter / Fn / Delete / 22ch/s / F1 / ESC）")
}

// ReloadConfigFromDisk forces an immediate reload of config.json.
func (c *Controller) ReloadConfigFromDisk() {
	cfg, err := config.EnsureAndLoad(c.opts.ConfigPath)
	if err != nil {
		c.ConfigReloadNote.Set("读取 config.json 失败: " + err.Error())
		return
	}
	c.onExternalConfigReload(cfg)
}

func (c *Controller) onExternalConfigReload(cfg config.AppConfig) {
	sc := cfg.SideChord()
	c.mu.Lock()
	c.appCfg = cfg
	c.mu.Unlock()

	c.SideConfig.Set(sc)
	c.syncDraftFromConfig(sc)
	if err := c.manager.ApplyAppConfig(cfg); err != nil {
		c.BannerNotice.Set("热重载应用失败: " + err.Error())
	} else {
		c.BannerNotice.Set("")
	}
	c.RefreshSideChordStatus()
	c.ConfigReloadNote.Set(fmt.Sprintf("已自动热重载 config.json（%s）", time.Now().Format("15:04:05")))
	c.appendLog("检测到 config.json 外部变更，已自动热更新 .dylib 插件")
}

func (c *Controller) commitConfig(cfg config.AppConfig, note string) {
	if err := config.SaveAtomic(c.opts.ConfigPath, cfg); err != nil {
		c.BannerNotice.Set("保存配置失败: " + err.Error())
		return
	}
	if c.watcher != nil {
		c.watcher.MarkSaved(cfg)
	}
	sc := cfg.SideChord()
	c.SideConfig.Set(sc)
	if err := c.manager.ApplyAppConfig(cfg); err != nil {
		c.BannerNotice.Set("插件应用配置失败: " + err.Error())
	} else {
		c.BannerNotice.Set("")
	}
	c.RefreshSideChordStatus()
	c.ConfigReloadNote.Set(fmt.Sprintf("%s（%s）", note, time.Now().Format("15:04:05")))
	c.appendLog(note)
}

// RunSimulation invokes the .dylib's isolated dry-run 3x2 FSM simulator.
func (c *Controller) RunSimulation(scenario string) {
	payload, _ := json.Marshal(map[string]any{
		"scenario": scenario,
	})
	out, err := c.manager.Invoke(brand.SideChordPluginID, "simulate_event", payload)
	if err != nil {
		c.SimOutput.Set("模拟调用失败: " + err.Error())
		return
	}
	var resp SimResponse
	if err := json.Unmarshal(out, &resp); err != nil {
		c.SimOutput.Set("模拟结果解析失败: " + err.Error())
		return
	}
	if scenario == "middle_click" {
		if resp.MiddleButtonPassthrough && len(resp.Actions) == 0 {
			msg := "滚轮中键 (buttonNumber == 2)：0 次拦截，100% 物理直通保护通过 ✓"
			c.SimOutput.Set(msg)
			c.appendLog("[Dry-Run] " + msg)
			return
		}
	}
	if len(resp.Actions) == 0 {
		msg := fmt.Sprintf("场景 %s：未产生合成按键（放行）", scenario)
		c.SimOutput.Set(msg)
		c.appendLog("[Dry-Run] " + msg)
		return
	}
	parts := make([]string, 0, len(resp.Actions))
	for _, a := range resp.Actions {
		parts = append(parts, fmt.Sprintf("%s[%s @%dms]", a.Expr, a.Kind, a.AtMs))
	}
	msg := fmt.Sprintf("场景 %s -> %s（Dry-Run 零系统按键）", scenario, strings.Join(parts, " → "))
	c.SimOutput.Set(msg)
	c.appendLog("[Dry-Run] " + msg)
}

// RevealConfigInFinder opens config.json in Finder for convenient external editing.
func (c *Controller) RevealConfigInFinder() {
	_ = exec.Command("open", "-R", c.opts.ConfigPath).Start()
}

func boolText(v bool, yes, no string) string {
	if v {
		return yes
	}
	return no
}
