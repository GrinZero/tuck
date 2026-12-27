package uiapp

import (
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nsgo-dev/nsgo"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"

	"github.com/GrinZero/tuck/assets"
	"github.com/GrinZero/tuck/internal/brand"
	"github.com/GrinZero/tuck/internal/config"
	"github.com/GrinZero/tuck/internal/plugin"
)

// Controller holds all reactive state, the plugin manager, config watcher,
// 3D stage interaction signals, and desktop integrations.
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
	trialTimer    *time.Timer
	closed        atomic.Bool
	autoApplied   bool

	// Appearance state synced across main window, 3D stage, and tray panel.
	Appearance *core.Signal[core.Appearance]
	IsDark     *core.Signal[bool]

	// Spatial UI & 3D interaction signals
	ActiveTab     *core.Signal[WorkspaceTab]
	ExpandedGroup *core.Signal[GroupID]
	HoverMask     *core.Signal[int]
	TrialMask     *core.Signal[int]
	ShowToolbox   *core.Signal[bool]
	ShowSettings  *core.Signal[bool]
	SimScenario   *core.Signal[string]
	SimResultText *core.Signal[string]

	// Core domain signals
	Plugins          *core.Signal[[]plugin.Snapshot]
	SideConfig       *core.Signal[config.SideChordConfig]
	SideStatus       *core.Signal[SideChordStatus]
	Devices          *core.Signal[[]HIDDevice]
	Accessibility    *core.Signal[core.PermissionStatus]
	Frontmost        *core.Signal[plugin.FrontmostSnapshot]
	BannerNotice     *core.Signal[string]
	ActivityLog      *core.Signal[[]string]
	ConfigReloadNote *core.Signal[string]

	// Mouse DPI (HID++ 2.0) reactive signals
	DPIConfig      *core.Signal[config.MouseDPIConfig]
	DPIDevices     *core.Signal[[]DPIDevice]
	SelectedDPIKey *core.Signal[string]
	DraftDPI       *core.Signal[float64]
	DPIBusy        *core.Signal[bool]
	DPIStatusNote  *core.Signal[string]
	DPIErrorNote   *core.Signal[string]

	// Editable draft state for the currently expanded group drawer (L2)
	DraftTapKind  *core.Signal[config.SlotKind]
	DraftTapKey   *core.Signal[string]
	DraftHoldKind *core.Signal[config.SlotKind]
	DraftHoldKey  *core.Signal[string]
	DraftHoldMs   *core.Signal[float64]
	DraftRepeatMs *core.Signal[float64]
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
	md := cfg.MouseDPI()

	initTab := opts.InitialTab
	if initTab != TabMouseDPI {
		initTab = TabSideChord
	}

	initAppearance := opts.InitialAppearance
	initDark := true
	switch initAppearance {
	case core.AppearanceLight:
		initDark = false
	case core.AppearanceDark:
		initDark = true
	default:
		initDark = cx.Dark()
	}
	cx.SetTheme(TuckTheme())
	if initAppearance != core.AppearanceSystem {
		cx.SetAppearance(initAppearance)
	}

	c := &Controller{
		opts:             opts,
		scope:            cx,
		appCfg:           cfg,
		Appearance:       core.NewSignal(cx, initAppearance),
		IsDark:           core.NewSignal(cx, initDark),
		ActiveTab:        core.NewSignal(cx, initTab),
		ExpandedGroup:    core.NewSignal(cx, GroupNone),
		HoverMask:        core.NewSignal(cx, 0),
		TrialMask:        core.NewSignal(cx, 0),
		ShowToolbox:      core.NewSignal(cx, false),
		ShowSettings:     core.NewSignal(cx, false),
		SimScenario:      core.NewSignal(cx, ""),
		SimResultText:    core.NewSignal(cx, "只显示结果，不会发送按键。"),
		Plugins:          core.NewSignalFunc(cx, []plugin.Snapshot(nil), slices.Equal),
		SideConfig:       core.NewSignal(cx, sc),
		SideStatus:       core.NewSignal(cx, SideChordStatus{MiddleButtonPassthrough: true, UpButton: sc.UpButton, DownButton: sc.DownButton}),
		Devices:          core.NewSignalFunc(cx, []HIDDevice(nil), func(a, b []HIDDevice) bool { return false }),
		Accessibility:    core.NewSignal(cx, core.PermissionUnknown),
		Frontmost:        core.NewSignal(cx, plugin.FrontmostSnapshot{}),
		BannerNotice:     core.NewSignal(cx, ""),
		ActivityLog:      core.NewSignalFunc(cx, []string(nil), slices.Equal),
		ConfigReloadNote: core.NewSignal(cx, fmt.Sprintf("配置文件：%s", opts.ConfigPath)),
		DPIConfig:        core.NewSignalFunc(cx, md, func(a, b config.MouseDPIConfig) bool { return false }),
		DPIDevices:       core.NewSignalFunc(cx, []DPIDevice(nil), func(a, b []DPIDevice) bool { return false }),
		SelectedDPIKey:   core.NewSignal(cx, ""),
		DraftDPI:         core.NewSignal(cx, 400.0),
		DPIBusy:          core.NewSignal(cx, false),
		DPIStatusNote:    core.NewSignal(cx, "正在通过 HID++ 2.0 读取鼠标硬件灵敏度…"),
		DPIErrorNote:     core.NewSignal(cx, ""),
		DraftTapKind:     core.NewSignal(cx, config.SlotKindKey),
		DraftTapKey:      core.NewSignal(cx, "return"),
		DraftHoldKind:    core.NewSignal(cx, config.SlotKindHold),
		DraftHoldKey:     core.NewSignal(cx, "fn"),
		DraftHoldMs:      core.NewSignal(cx, float64(sc.UpHoldMs)),
		DraftRepeatMs:    core.NewSignal(cx, float64(sc.RepeatIntervalMs)),
	}

	// Keep IsDark in sync when following system appearance.
	cx.Effect(func() {
		a := c.Appearance.Get()
		if a == core.AppearanceDark {
			c.IsDark.Set(true)
		} else if a == core.AppearanceLight {
			c.IsDark.Set(false)
		} else {
			c.IsDark.Set(cx.Dark())
		}
	})

	c.backend = plugin.NewNativeExtBackend(cx)
	tsxStub := plugin.NewTSXBackendStub()
	c.manager = plugin.NewManager(opts.PluginDirs, plugin.HostCallbacks{
		OnMetaRegistered: func(pluginID string, meta plugin.PluginMeta) {
			c.appendLog(fmt.Sprintf("已载入插件：%s (%s v%s)", meta.Name, meta.Track, meta.Version))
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
		c.BannerNotice.Set("插件加载提示：" + err.Error())
	}
	c.refreshPlugins()
	c.RefreshSideChordStatus()
	c.ProbeDevices()
	c.RefreshDPIDevices()
	c.RefreshPermissions()
	c.RefreshFrontmostApp()

	if opts.InitialExpand != GroupNone {
		c.ExpandGroup(opts.InitialExpand)
	}

	c.watcher = config.NewWatcher(opts.ConfigPath, 400*time.Millisecond,
		func(newCfg config.AppConfig) {
			cx.Post(func() {
				c.onExternalConfigReload(newCfg)
			})
		},
		func(watchErr error) {
			cx.Post(func() {
				c.ConfigReloadNote.Set("配置解析失败：" + watchErr.Error())
			})
		},
	)
	c.watcher.Start()

	stopPoll := make(chan struct{})
	go func() {
		ticker := time.NewTicker(2000 * time.Millisecond)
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
		c.closed.Store(true)
		close(stopPoll)
		c.mu.Lock()
		if c.trialTimer != nil {
			c.trialTimer.Stop()
			c.trialTimer = nil
		}
		c.mu.Unlock()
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

// StartApp returns the nsgo.Run app bootstrap function.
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
		Height:     306,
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
		Icon:     assets.TrayTemplatePNG,
		Template: true,
		Tooltip:  brand.AppName,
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

func (c *Controller) buildTrayMenu(app *core.Scope) []desktop.MenuItem {
	sc := c.SideConfig.Get()
	st := c.SideStatus.Get()
	modeLabel := "当前模式：仅预览"
	if st.LiveTapActive {
		modeLabel = "当前模式：已接管侧键"
	} else if sc.LiveCapture {
		modeLabel = "当前模式：等待辅助功能权限"
	}
	items := []desktop.MenuItem{
		{Label: fmt.Sprintf("%s %s", brand.AppName, brand.Version), Disabled: true},
		{Label: modeLabel, Disabled: true},
	}
	if c.opts.ConflictStatus.Detected {
		items = append(items, desktop.MenuItem{Label: "检测到同类工具运行，已保持仅预览", Disabled: true})
	}
	items = append(items,
		desktop.MenuItem{Separator: true},
		desktop.MenuItem{
			Label: "打开设置…",
			OnSelect: func() {
				if w := app.MainWindow(); w != nil {
					w.Show()
					w.Focus()
				}
			},
		},
		desktop.MenuItem{
			Label:     "启用鼠标侧键",
			Checkable: true,
			Checked:   sc.Enabled,
			OnSelect: func() {
				c.ToggleSideChordEnabled(!sc.Enabled)
			},
		},
		desktop.MenuItem{
			Label:     "接管侧键",
			Checkable: true,
			Checked:   sc.LiveCapture,
			Disabled:  !sc.Enabled,
			OnSelect: func() {
				c.ToggleLiveCapture(!sc.LiveCapture)
			},
		},
		desktop.MenuItem{Separator: true},
		desktop.MenuItem{
			Label: "切换深色 / 浅色外观",
			OnSelect: func() {
				c.ToggleAppearance()
			},
		},
		desktop.MenuItem{
			Label: "打开辅助功能设置…",
			OnSelect: func() {
				c.StartAccessibilityGuide()
			},
		},
		desktop.MenuItem{Separator: true},
		desktop.MenuItem{Label: "退出 " + brand.AppName, Role: desktop.MenuQuit},
	)
	return items
}

// Active3DMask combines the currently expanded editing group and any brief trial pulse.
func (c *Controller) Active3DMask() int {
	if tm := c.TrialMask.Get(); tm != 0 {
		return tm
	}
	return GroupMask(c.ExpandedGroup.Get())
}

// PrimaryDevice returns the first detected mouse device (ERGO M575 preferred), if any.
func (c *Controller) PrimaryDevice() (HIDDevice, bool) {
	devs := c.Devices.Get()
	if len(devs) == 0 {
		return HIDDevice{}, false
	}
	return devs[0], true
}

// SetActiveTab switches the right-side workspace between Side-Buttons and Mouse DPI.
func (c *Controller) SetActiveTab(tab WorkspaceTab) {
	if tab != TabMouseDPI {
		tab = TabSideChord
	}
	c.ShowToolbox.Set(false)
	c.ShowSettings.Set(false)
	if tab == TabMouseDPI {
		c.ExpandedGroup.Set(GroupNone)
		c.HoverMask.Set(0)
	}
	c.ActiveTab.Set(tab)
}

// SelectedDPIDevice returns the currently selected HID++ 2.0 mouse (or the first one available).
func (c *Controller) SelectedDPIDevice() (DPIDevice, bool) {
	devs := c.DPIDevices.Get()
	if len(devs) == 0 {
		return DPIDevice{}, false
	}
	sel := c.SelectedDPIKey.Get()
	for _, d := range devs {
		if d.DeviceKey == sel {
			return d, true
		}
	}
	return devs[0], true
}

// StageDeviceDisplay returns the product name, transport text, and optional live DPI
// to display above the left 3D whale stage.
func (c *Controller) StageDeviceDisplay() (product string, transport string, liveDPI int, connected bool) {
	if c.ActiveTab.Get() == TabMouseDPI {
		if d, ok := c.SelectedDPIDevice(); ok {
			dpi := 0
			if d.HIDPPSupported && d.CurrentDPI > 0 {
				dpi = d.CurrentDPI
			}
			return d.Product, FriendlyTransport(d.Transport), dpi, true
		}
	}
	if d, ok := c.PrimaryDevice(); ok {
		dpi := 0
		for _, dd := range c.DPIDevices.Get() {
			if dd.HIDPPSupported && dd.CurrentDPI > 0 &&
				(dd.Product == d.Product || (dd.VendorIDHex == d.VendorIDHex && dd.ProductIDHex == d.ProductIDHex)) {
				dpi = dd.CurrentDPI
				break
			}
		}
		return d.Product, FriendlyTransport(d.Transport), dpi, true
	}
	if d, ok := c.SelectedDPIDevice(); ok {
		dpi := 0
		if d.HIDPPSupported && d.CurrentDPI > 0 {
			dpi = d.CurrentDPI
		}
		return d.Product, FriendlyTransport(d.Transport), dpi, true
	}
	return "未检测到鼠标", "仍可预览与试按手势", 0, false
}

// SelectDPIDevice switches the active mouse in the Mouse DPI workspace.
func (c *Controller) SelectDPIDevice(deviceKey string) {
	devs := c.DPIDevices.Get()
	for _, d := range devs {
		if d.DeviceKey == deviceKey {
			c.SelectedDPIKey.Set(d.DeviceKey)
			if d.HIDPPSupported && d.CurrentDPI > 0 {
				c.DraftDPI.Set(float64(d.CurrentDPI))
				c.DPIErrorNote.Set("")
				c.DPIStatusNote.Set("已通过 HID++ 2.0 直连读取硬件档位，无需安装 Logi Options+。")
			} else if d.Error != "" {
				c.DPIErrorNote.Set(d.Error)
			}
			return
		}
	}
}

// RefreshDPIDevices queries live Logitech HID++ 2.0 mice asynchronously without blocking the UI.
func (c *Controller) RefreshDPIDevices() {
	if c.DPIBusy.Get() {
		return
	}
	c.DPIBusy.Set(true)
	c.DPIErrorNote.Set("")
	c.DPIStatusNote.Set("正在通过 HID++ 2.0 读取鼠标硬件灵敏度…")
	go func() {
		out, err := c.manager.Invoke(brand.MouseDPIPluginID, "list_devices", nil)
		if c.closed.Load() {
			return
		}
		c.scope.Post(func() {
			if c.closed.Load() {
				return
			}
			c.applyDPIListResult(out, err)
		})
	}()
}

// RefreshDPIDevicesSync synchronously refreshes HID++ 2.0 devices (used in deterministic tests).
func (c *Controller) RefreshDPIDevicesSync() {
	out, err := c.manager.Invoke(brand.MouseDPIPluginID, "list_devices", nil)
	c.applyDPIListResult(out, err)
}

func (c *Controller) applyDPIListResult(out []byte, err error) {
	c.DPIBusy.Set(false)
	if err != nil {
		c.DPIErrorNote.Set("读取鼠标 DPI 失败：" + err.Error())
		c.DPIStatusNote.Set("HID++ 2.0 读取未完成，请确认蓝牙连接或点击重新读取。")
		c.appendLog("鼠标 DPI 读取失败：" + err.Error())
		return
	}
	var resp DPIListResponse
	if uerr := json.Unmarshal(out, &resp); uerr != nil {
		c.DPIErrorNote.Set("DPI 数据解析失败：" + uerr.Error())
		return
	}
	c.DPIDevices.Set(resp.Devices)
	if len(resp.Devices) == 0 {
		c.SelectedDPIKey.Set("")
		c.DPIErrorNote.Set("")
		c.DPIStatusNote.Set("未检测到支持 HID++ 2.0 的罗技鼠标，请确认蓝牙已连接或轻移鼠标唤醒。")
		return
	}

	curSel := c.SelectedDPIKey.Get()
	chosen := resp.Devices[0]
	for _, d := range resp.Devices {
		if d.DeviceKey == curSel {
			chosen = d
			break
		}
	}
	c.SelectedDPIKey.Set(chosen.DeviceKey)
	if chosen.HIDPPSupported && chosen.CurrentDPI > 0 {
		c.DraftDPI.Set(float64(chosen.CurrentDPI))
		c.DPIErrorNote.Set("")
		c.DPIStatusNote.Set("已通过 HID++ 2.0 直连读取硬件档位，无需安装 Logi Options+。")
		c.appendLog(fmt.Sprintf("已读取 %s 硬件 DPI：%d", chosen.Product, chosen.CurrentDPI))
	} else {
		c.DPIErrorNote.Set(chosen.Error)
		c.DPIStatusNote.Set("设备已连接，但当前未返回可调 DPI 信息（可轻移鼠标唤醒后重试）。")
	}

	// Optional opt-in auto-apply on startup (OFF by default for safe isolation).
	c.mu.Lock()
	shouldAuto := !c.autoApplied && c.appCfg.MouseDPI().AutoApplyOnLaunch
	var autoTargets []struct {
		key string
		dpi int
	}
	if shouldAuto {
		c.autoApplied = true
		prefs := c.appCfg.MouseDPI().PreferredDPI
		for _, d := range resp.Devices {
			if !d.HIDPPSupported {
				continue
			}
			pref := prefs[d.DeviceKey]
			if pref == 0 {
				pref = prefs[d.ModelKey]
			}
			if pref > 0 {
				snapped := SnapDPIFor(d, pref)
				if snapped != d.CurrentDPI {
					autoTargets = append(autoTargets, struct {
						key string
						dpi int
					}{key: d.DeviceKey, dpi: snapped})
				}
			}
		}
	}
	c.mu.Unlock()

	if len(autoTargets) > 0 {
		t := autoTargets[0]
		c.ApplyDPIForDevice(t.key, t.dpi, false)
	}
}

// ApplyDraftDPI writes the current DraftDPI to the selected mouse via HID++ 2.0.
func (c *Controller) ApplyDraftDPI() {
	dev, ok := c.SelectedDPIDevice()
	if !ok || !dev.HIDPPSupported {
		return
	}
	target := SnapDPIFor(dev, int(c.DraftDPI.Get()+0.5))
	c.DraftDPI.Set(float64(target))
	c.ApplyDPIForDevice(dev.DeviceKey, target, true)
}

// ApplyPresetDPI immediately applies a clicked preset DPI to the selected mouse.
func (c *Controller) ApplyPresetDPI(dpi int) {
	dev, ok := c.SelectedDPIDevice()
	if !ok || !dev.HIDPPSupported {
		return
	}
	snapped := SnapDPIFor(dev, dpi)
	c.DraftDPI.Set(float64(snapped))
	c.ApplyDPIForDevice(dev.DeviceKey, snapped, true)
}

// StepSelectedDPI adjusts the selected mouse DPI by deltaSteps * hardware step and applies immediately.
func (c *Controller) StepSelectedDPI(deltaSteps int) {
	dev, ok := c.SelectedDPIDevice()
	if !ok || !dev.HIDPPSupported {
		return
	}
	var target int
	if dev.IsRange && dev.Step > 0 {
		target = SnapDPIFor(dev, dev.CurrentDPI+deltaSteps*dev.Step)
	} else if len(dev.DiscreteDPIs) > 0 {
		idx := 0
		for i, v := range dev.DiscreteDPIs {
			if v == dev.CurrentDPI {
				idx = i
				break
			}
		}
		next := idx + deltaSteps
		if next < 0 {
			next = 0
		}
		if next >= len(dev.DiscreteDPIs) {
			next = len(dev.DiscreteDPIs) - 1
		}
		target = dev.DiscreteDPIs[next]
	} else {
		target = dev.CurrentDPI + deltaSteps*100
	}
	if target == dev.CurrentDPI {
		return
	}
	c.DraftDPI.Set(float64(target))
	c.ApplyDPIForDevice(dev.DeviceKey, target, true)
}

// ResetSelectedDPIDefault restores the selected mouse to its hardware default DPI.
func (c *Controller) ResetSelectedDPIDefault() {
	dev, ok := c.SelectedDPIDevice()
	if !ok || !dev.HIDPPSupported {
		return
	}
	defDPI := dev.DefaultDPI
	if defDPI <= 0 {
		defDPI = SnapDPIFor(dev, 400)
	}
	c.DraftDPI.Set(float64(defDPI))
	c.ApplyDPIForDevice(dev.DeviceKey, defDPI, true)
}

// ApplyDPIForDevice writes DPI to hardware via plugin #2 asynchronously and verifies readback.
func (c *Controller) ApplyDPIForDevice(deviceKey string, dpi int, persist bool) {
	if c.DPIBusy.Get() {
		return
	}
	c.DPIBusy.Set(true)
	c.DPIErrorNote.Set("")
	c.DPIStatusNote.Set(fmt.Sprintf("正在写入 %d DPI 并回读硬件校验…", dpi))

	payload, _ := json.Marshal(map[string]any{
		"device_key": deviceKey,
		"dpi":        dpi,
	})
	go func() {
		out, err := c.manager.Invoke(brand.MouseDPIPluginID, "set_dpi", payload)
		if c.closed.Load() {
			return
		}
		c.scope.Post(func() {
			if c.closed.Load() {
				return
			}
			c.DPIBusy.Set(false)
			if err != nil {
				c.DPIErrorNote.Set("写入 DPI 失败：" + err.Error())
				c.DPIStatusNote.Set("写入未生效，请轻移鼠标唤醒后重试。")
				c.appendLog("写入鼠标 DPI 失败：" + err.Error())
				return
			}
			var resp DPISetResponse
			if uerr := json.Unmarshal(out, &resp); uerr != nil {
				c.DPIErrorNote.Set("写入结果解析失败：" + uerr.Error())
				return
			}
			if !resp.OK {
				c.DPIErrorNote.Set(resp.Error)
				c.DPIStatusNote.Set("硬件拒绝或未响应，请轻移鼠标唤醒后重试。")
				c.appendLog("写入鼠标 DPI 失败：" + resp.Error)
				return
			}
			if resp.Device != nil {
				updated := slices.Clone(c.DPIDevices.Get())
				replaced := false
				for i := range updated {
					if updated[i].DeviceKey == resp.Device.DeviceKey {
						updated[i] = *resp.Device
						replaced = true
						break
					}
				}
				if !replaced {
					updated = append(updated, *resp.Device)
				}
				c.DPIDevices.Set(updated)
				if c.SelectedDPIKey.Get() == "" || c.SelectedDPIKey.Get() == resp.Device.DeviceKey {
					c.SelectedDPIKey.Set(resp.Device.DeviceKey)
					c.DraftDPI.Set(float64(resp.AppliedDPI))
				}
				c.DPIErrorNote.Set("")
				c.DPIStatusNote.Set(fmt.Sprintf("已写入 %s 硬件 DPI：%d（已回读确认）", resp.Device.Product, resp.AppliedDPI))
				c.appendLog(fmt.Sprintf("已设置 %s 硬件 DPI：%d → %d", resp.Device.Product, resp.PreviousDPI, resp.AppliedDPI))

				if persist {
					c.mu.Lock()
					md := c.appCfg.MouseDPI()
					if md.PreferredDPI == nil {
						md.PreferredDPI = map[string]int{}
					}
					md.PreferredDPI[resp.Device.DeviceKey] = resp.AppliedDPI
					md.PreferredDPI[resp.Device.ModelKey] = resp.AppliedDPI
					c.appCfg.SetMouseDPI(md)
					cfgCopy := c.appCfg
					c.mu.Unlock()
					c.commitConfig(cfgCopy, fmt.Sprintf("已记录 %s 常用档位 %d DPI", resp.Device.Product, resp.AppliedDPI))
				}
			}
		})
	}()
}

// ToggleDPIAutoApply updates whether Tuck reapplies saved DPI preferences on startup.
func (c *Controller) ToggleDPIAutoApply(enable bool) {
	c.mu.Lock()
	md := c.appCfg.MouseDPI()
	md.AutoApplyOnLaunch = enable
	c.appCfg.SetMouseDPI(md)
	cfgCopy := c.appCfg
	c.mu.Unlock()

	c.commitConfig(cfgCopy, fmt.Sprintf("启动自动应用 DPI 已%s", boolText(enable, "开启", "关闭")))
}

// SetAppearance updates the root NSGo appearance across all windows & panels.
func (c *Controller) SetAppearance(a core.Appearance) {
	c.Appearance.Set(a)
	c.scope.SetAppearance(a)
	switch a {
	case core.AppearanceDark:
		c.IsDark.Set(true)
	case core.AppearanceLight:
		c.IsDark.Set(false)
	default:
		c.IsDark.Set(c.scope.Dark())
	}
}

// ToggleAppearance flips between Light and Dark appearances immediately.
func (c *Controller) ToggleAppearance() {
	if c.IsDark.Get() {
		c.SetAppearance(core.AppearanceLight)
	} else {
		c.SetAppearance(core.AppearanceDark)
	}
}

// ToggleExpandGroup toggles a gesture group's inline spatial editor drawer.
func (c *Controller) ToggleExpandGroup(g GroupID) {
	if c.ExpandedGroup.Get() == g {
		c.ExpandedGroup.Set(GroupNone)
		return
	}
	c.ExpandGroup(g)
}

// ExpandGroup opens group g's inline editor and loads its current settings into draft signals.
func (c *Controller) ExpandGroup(g GroupID) {
	if g == GroupNone {
		c.ExpandedGroup.Set(GroupNone)
		return
	}
	c.ActiveTab.Set(TabSideChord)
	c.ShowSettings.Set(false)
	c.ShowToolbox.Set(false)
	sc := c.SideConfig.Get()
	var tapExpr, holdExpr string
	var holdMs int
	switch g {
	case GroupUp:
		tapExpr, holdExpr, holdMs = sc.Slots.UpTap, sc.Slots.UpHold, sc.UpHoldMs
	case GroupDown:
		tapExpr, holdExpr, holdMs = sc.Slots.DownTap, sc.Slots.DownHold, sc.DownHoldMs
	case GroupChord:
		tapExpr, holdExpr, holdMs = sc.Slots.ChordTap, sc.Slots.ChordHold, sc.ChordHoldMs
	}
	tapSp := config.ParseSlotSpec(tapExpr)
	holdSp := config.ParseSlotSpec(holdExpr)
	c.DraftTapKind.Set(tapSp.Kind)
	c.DraftTapKey.Set(tapSp.Key)
	c.DraftHoldKind.Set(holdSp.Kind)
	c.DraftHoldKey.Set(holdSp.Key)
	c.DraftHoldMs.Set(float64(holdMs))
	c.DraftRepeatMs.Set(float64(sc.RepeatIntervalMs))
	c.ExpandedGroup.Set(g)
}

// CancelEdit discards unsaved draft edits and collapses the drawer.
func (c *Controller) CancelEdit() {
	c.ExpandedGroup.Set(GroupNone)
}

// ResetCurrentGroupDraft restores the default preset for the expanded group in draft only.
func (c *Controller) ResetCurrentGroupDraft() {
	g := c.ExpandedGroup.Get()
	if g == GroupNone {
		return
	}
	def := config.DefaultSideChordConfig()
	var tapExpr, holdExpr string
	var holdMs int
	switch g {
	case GroupUp:
		tapExpr, holdExpr, holdMs = def.Slots.UpTap, def.Slots.UpHold, def.UpHoldMs
	case GroupDown:
		tapExpr, holdExpr, holdMs = def.Slots.DownTap, def.Slots.DownHold, def.DownHoldMs
	case GroupChord:
		tapExpr, holdExpr, holdMs = def.Slots.ChordTap, def.Slots.ChordHold, def.ChordHoldMs
	}
	tapSp := config.ParseSlotSpec(tapExpr)
	holdSp := config.ParseSlotSpec(holdExpr)
	c.DraftTapKind.Set(tapSp.Kind)
	c.DraftTapKey.Set(tapSp.Key)
	c.DraftHoldKind.Set(holdSp.Kind)
	c.DraftHoldKey.Set(holdSp.Key)
	c.DraftHoldMs.Set(float64(holdMs))
	c.DraftRepeatMs.Set(float64(def.RepeatIntervalMs))
}

// SaveCurrentGroupDraft merges the active group's draft into config.json, hot-applies it, and closes the drawer.
func (c *Controller) SaveCurrentGroupDraft() {
	g := c.ExpandedGroup.Get()
	if g == GroupNone {
		return
	}
	tapExpr := config.FormatSlotSpec(config.SlotSpec{Kind: c.DraftTapKind.Get(), Key: c.DraftTapKey.Get()})
	holdExpr := config.FormatSlotSpec(config.SlotSpec{Kind: c.DraftHoldKind.Get(), Key: c.DraftHoldKey.Get()})
	holdMs := int(c.DraftHoldMs.Get() + 0.5)
	repeatMs := int(c.DraftRepeatMs.Get() + 0.5)

	c.mu.Lock()
	sc := c.appCfg.SideChord()
	switch g {
	case GroupUp:
		sc.Slots.UpTap = tapExpr
		sc.Slots.UpHold = holdExpr
		sc.UpHoldMs = holdMs
	case GroupDown:
		sc.Slots.DownTap = tapExpr
		sc.Slots.DownHold = holdExpr
		sc.DownHoldMs = holdMs
	case GroupChord:
		sc.Slots.ChordTap = tapExpr
		sc.Slots.ChordHold = holdExpr
		sc.ChordHoldMs = holdMs
	}
	if c.DraftHoldKind.Get() == config.SlotKindRepeat {
		sc.RepeatIntervalMs = repeatMs
	}
	sc.Normalize()
	c.appCfg.SetSideChord(sc)
	cfgCopy := c.appCfg
	c.mu.Unlock()

	c.commitConfig(cfgCopy, fmt.Sprintf("已保存%s设置", GroupTitle(g)))
	c.ExpandedGroup.Set(GroupNone)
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
	c.appendLog("已打开辅助功能权限引导")
	c.stopGuide = desktop.GuidePermission(c.scope, core.PermissionAccessibility, desktop.GuideOptions{}, func(st core.PermissionStatus) {
		c.Accessibility.Set(st)
		c.RefreshSideChordStatus()
		c.appendLog(fmt.Sprintf("辅助功能权限状态更新：%v", st))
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
		c.appendLog("外设只读探测失败：" + err.Error())
		return
	}
	var list []HIDDevice
	if err := json.Unmarshal(out, &list); err != nil {
		c.appendLog("外设信息解析失败：" + err.Error())
		return
	}
	c.Devices.Set(list)
}

// ToggleSideChordEnabled enables or disables plugin #1. Re-enabling always starts safely in preview mode.
func (c *Controller) ToggleSideChordEnabled(enabled bool) {
	c.mu.Lock()
	sc := c.appCfg.SideChord()
	sc.Enabled = enabled
	// Per DESIGN_SPEC_V2: disabling releases takeover, re-enabling returns to preview.
	sc.LiveCapture = false
	c.appCfg.SetSideChord(sc)
	cfgCopy := c.appCfg
	c.mu.Unlock()

	c.commitConfig(cfgCopy, fmt.Sprintf("鼠标侧键已%s", boolText(enabled, "启用（仅预览）", "停用")))
}

// ToggleLiveCapture explicitly switches between preview mode and live side-button takeover.
func (c *Controller) ToggleLiveCapture(enable bool) {
	if enable && c.opts.ConflictStatus.Detected {
		c.BannerNotice.Set("检测到已有同类输入工具运行，为避免冲突已保持仅预览模式。")
		return
	}
	c.mu.Lock()
	sc := c.appCfg.SideChord()
	sc.LiveCapture = enable
	if enable {
		sc.Enabled = true
	}
	c.appCfg.SetSideChord(sc)
	cfgCopy := c.appCfg
	c.mu.Unlock()

	msg := "已切换至仅预览模式"
	if enable {
		msg = "已请求接管鼠标侧键"
	}
	c.commitConfig(cfgCopy, msg)
}

// ResetAllDefaults restores all 6 slots & thresholds to defaults while keeping current preview/live mode.
func (c *Controller) ResetAllDefaults() {
	c.mu.Lock()
	cur := c.appCfg.SideChord()
	def := config.DefaultSideChordConfig()
	def.Enabled = cur.Enabled
	def.LiveCapture = cur.LiveCapture
	c.appCfg.SetSideChord(def)
	cfgCopy := c.appCfg
	c.mu.Unlock()

	c.commitConfig(cfgCopy, "已恢复全部默认按键设置")
}

// ReloadConfigFromDisk forces an immediate reload of config.json.
func (c *Controller) ReloadConfigFromDisk() {
	cfg, err := config.EnsureAndLoad(c.opts.ConfigPath)
	if err != nil {
		c.ConfigReloadNote.Set("读取配置文件失败：" + err.Error())
		return
	}
	c.onExternalConfigReload(cfg)
}

func (c *Controller) onExternalConfigReload(cfg config.AppConfig) {
	sc := cfg.SideChord()
	md := cfg.MouseDPI()
	if c.opts.ConflictStatus.Detected {
		sc.LiveCapture = false
		cfg.SetSideChord(sc)
	}
	c.mu.Lock()
	c.appCfg = cfg
	c.mu.Unlock()

	c.SideConfig.Set(sc)
	c.DPIConfig.Set(md)
	if g := c.ExpandedGroup.Get(); g != GroupNone {
		c.ExpandGroup(g)
	}
	if err := c.manager.ApplyAppConfig(cfg); err != nil {
		c.BannerNotice.Set("热重载提示：" + err.Error())
	} else {
		c.BannerNotice.Set("")
	}
	c.RefreshSideChordStatus()
	c.ConfigReloadNote.Set(fmt.Sprintf("已自动载入最新配置（%s）", time.Now().Format("15:04:05")))
	c.appendLog("检测到配置文件变更，已自动热更新")
}

func (c *Controller) commitConfig(cfg config.AppConfig, note string) {
	if err := config.SaveAtomic(c.opts.ConfigPath, cfg); err != nil {
		c.BannerNotice.Set("保存配置失败：" + err.Error())
		return
	}
	if c.watcher != nil {
		c.watcher.MarkSaved(cfg)
	}
	sc := cfg.SideChord()
	md := cfg.MouseDPI()
	c.SideConfig.Set(sc)
	c.DPIConfig.Set(md)
	if err := c.manager.ApplyAppConfig(cfg); err != nil {
		c.BannerNotice.Set("配置应用提示：" + err.Error())
	} else {
		c.BannerNotice.Set("")
	}
	c.RefreshSideChordStatus()
	c.ConfigReloadNote.Set(fmt.Sprintf("%s（%s）", note, time.Now().Format("15:04:05")))
	c.appendLog(note)
}

// RunSimulation invokes the .dylib's isolated dry-run 3x2 FSM simulator and pulses the 3D whale keycap.
func (c *Controller) RunSimulation(scenario string) {
	if strings.TrimSpace(scenario) == "" {
		return
	}
	c.SimScenario.Set(scenario)
	payload, _ := json.Marshal(map[string]any{"scenario": scenario})
	out, err := c.manager.Invoke(brand.SideChordPluginID, "simulate_event", payload)
	if err != nil {
		c.SimResultText.Set("试按失败：" + err.Error())
		return
	}
	var resp SimResponse
	if err := json.Unmarshal(out, &resp); err != nil {
		c.SimResultText.Set("试按结果解析失败：" + err.Error())
		return
	}
	msg := DescribeSimResult(scenario, resp)
	c.SimResultText.Set(msg)
	c.appendLog("[试按] " + msg)

	// Briefly pulse the matching 3D keycap(s) on the whale stage.
	mask := 0
	switch scenario {
	case "up_tap", "up_hold":
		mask = 1
	case "down_tap", "down_hold":
		mask = 2
	case "chord_tap", "chord_hold":
		mask = 3
	}
	if mask != 0 {
		c.TrialMask.Set(mask)
		c.mu.Lock()
		if c.trialTimer != nil {
			c.trialTimer.Stop()
		}
		c.trialTimer = time.AfterFunc(810*time.Millisecond, func() {
			c.scope.Post(func() {
				c.TrialMask.Set(0)
			})
		})
		c.mu.Unlock()
	}
}

// RevealConfigInFinder opens config.json in Finder.
func (c *Controller) RevealConfigInFinder() {
	_ = exec.Command("open", "-R", c.opts.ConfigPath).Start()
}

func boolText(v bool, yes, no string) string {
	if v {
		return yes
	}
	return no
}
