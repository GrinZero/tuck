package uiapp

import (
	"context"
	"encoding/json"
	"fmt"
	"image"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nsgo-dev/nsgo"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"

	"github.com/pocketlake/tuck/assets"
	"github.com/pocketlake/tuck/internal/brand"
	"github.com/pocketlake/tuck/internal/config"
	"github.com/pocketlake/tuck/internal/plugin"
	"github.com/pocketlake/tuck/internal/plugins/capture"
	"github.com/pocketlake/tuck/internal/plugins/keepawake"
	"github.com/pocketlake/tuck/internal/plugins/menubar"
	"github.com/pocketlake/tuck/internal/plugins/storemods"
	"github.com/pocketlake/tuck/internal/sysbridge"
)

// Controller holds all reactive state, the unified native plugin host, config watcher,
// 3D stage signals, tray popover, capture HUD, and floating Pin windows.
type Controller struct {
	opts           LaunchOptions
	scope          *core.Scope
	builtinBackend *plugin.BuiltinBackend
	nativeBackend  *plugin.NativeExtBackend
	manager        *plugin.Manager
	watcher        *config.Watcher
	tray           *desktop.Tray
	trayCompact    *core.Signal[bool]
	trayPanel      *core.Window
	tuckBarPanel   *core.Window
	boundMainWin   *core.Window
	rescueHK       *desktop.HotKey
	rescueHKScope  *core.Scope
	rescueHKBound  string
	captureHKScope *core.Scope
	captureHKBound [3]string
	stopGuide      func()

	menuBarPlugin    *menubar.Plugin
	capturePlugin    *capture.Plugin
	keepAwakePlugin  *keepawake.Plugin
	focusTidePlugin  *storemods.FocusTidePlugin
	prevNonStorePage PageID

	mu                 sync.Mutex
	saveMu             sync.Mutex
	dpiOpMu            sync.Mutex
	appCfg             config.AppConfig
	frontmostSnap      plugin.FrontmostSnapshot
	trialTimer         *time.Timer
	saveTimer          *time.Timer
	nativeStartTimer   *time.Timer
	trayGraceTimer     *time.Timer
	pendingSaveCfg     *config.AppConfig
	saveSeq            uint64
	pendingSaveSeq     uint64
	lastWrittenSeq     uint64
	saveWG             sync.WaitGroup
	pinWindows         map[string]*core.Window
	nativePinIDs       map[string]bool
	overlayWin         *core.Window
	closed             atomic.Bool
	explicitQuit       atomic.Bool
	firstHiddenAlerted atomic.Bool
	autoApplied        bool
	dpiRestoreGen      atomic.Uint64
	dpiStopOnce        sync.Once
	dpiStopCh          chan struct{}
	permWatchWake      chan struct{}
	permMissing        atomic.Bool

	// P0 app lifecycle & global preferences
	LaunchHidden    *core.Signal[bool]
	ShowTrayTitle   *core.Signal[bool]
	RescueHotkey    *core.Signal[string]
	LaunchAtLogin   *core.Signal[bool]
	InstalledInApps *core.Signal[bool]
	TrayVisible     *core.Signal[bool]

	// Appearance state synced across main window, 3D stage, tray panel, HUD, and Pins.
	Appearance *core.Signal[core.Appearance]
	IsDark     *core.Signal[bool]

	// Multi-plugin navigation & sheets
	ActivePage        *core.Signal[PageID]
	ActiveTab         *core.Signal[WorkspaceTab]
	OverviewFilter    *core.Signal[string] // "all" or "running"
	ShowPluginHub     *core.Signal[bool]
	ShowSettings      *core.Signal[bool]
	StoreTab          *core.Signal[string] // "discover" or "installed"
	StoreCategory     *core.Signal[plugin.StoreCategory]
	StoreQuery        *core.Signal[string]
	StoreSelectedID   *core.Signal[string]
	StoreHoverID      *core.Signal[string]
	StoreAdvancedOpen *core.Signal[bool]
	InstalledStoreIDs *core.Signal[[]string]
	StoreConfigRev    *core.Signal[uint64]
	StoreToast        *core.Signal[string]
	FocusTideStatus   *core.Signal[storemods.FocusTideStatus]

	// 3D & SideChord spatial signals
	ExpandedGroup *core.Signal[GroupID]
	HoverMask     *core.Signal[int]
	TrialMask     *core.Signal[int]
	SimScenario   *core.Signal[string]
	SimResultText *core.Signal[string]

	// Core domain signals across all 4 built-in plugins + external .dylibs
	Plugins          *core.Signal[[]plugin.Snapshot]
	MenuBarConfig    *core.Signal[config.MenuBarConfig]
	MenuBarStatus    *core.Signal[menubar.Status]
	CaptureConfig    *core.Signal[config.CaptureConfig]
	CaptureStatus    *core.Signal[capture.Status]
	KeepAwakeConfig  *core.Signal[config.KeepAwakeConfig]
	KeepAwakeStatus  *core.Signal[keepawake.Status]
	SideConfig       *core.Signal[config.SideChordConfig]
	SideStatus       *core.Signal[SideChordStatus]
	Devices          *core.Signal[[]HIDDevice]
	Accessibility    *core.Signal[core.PermissionStatus]
	InputMonitoring  *core.Signal[core.PermissionStatus]
	ScreenCapture    *core.Signal[bool]
	Frontmost        *core.Signal[plugin.FrontmostSnapshot]
	BannerNotice     *core.Signal[string]
	ActivityLog      *core.Signal[[]string]
	ConfigReloadNote *core.Signal[string]

	// Mouse DPI (HID++ 2.0) reactive signals
	DPIConfig             *core.Signal[config.MouseDPIConfig]
	DPIDevices            *core.Signal[[]DPIDevice]
	SelectedDPIKey        *core.Signal[string]
	DraftDPI              *core.Signal[float64]
	DPIBusy               *core.Signal[bool]
	DPIStatusNote         *core.Signal[string]
	DPIErrorNote          *core.Signal[string]
	DPIPermissionDenied   *core.Signal[bool]
	DPIPermissionIOReturn *core.Signal[string]
	DPIAppIdentity        *core.Signal[AppIdentity]
	DPILastRestoreNote    *core.Signal[string]

	// SideChord inline editor draft state (L2)
	DraftTapKind  *core.Signal[config.SlotKind]
	DraftTapKey   *core.Signal[string]
	DraftHoldKind *core.Signal[config.SlotKind]
	DraftHoldKey  *core.Signal[string]
	DraftHoldMs   *core.Signal[float64]
	DraftRepeatMs *core.Signal[float64]

	// Active Capture Selection & Annotation HUD session
	CaptureSession *CaptureOverlayState
}

func (c *Controller) safePost(fn func()) {
	if c == nil || fn == nil || c.closed.Load() {
		return
	}
	sc := c.scope
	if sc == nil || sc.Disposed() {
		return
	}
	sc.Post(func() {
		if c.closed.Load() || sc.Disposed() {
			return
		}
		defer func() {
			if r := recover(); r != nil {
				fmt.Fprintf(os.Stderr, "[tuck] uiapp post callback recovered panic: %v\n", r)
			}
		}()
		fn()
	})
}

func (c *Controller) safePostOn(sc *core.Scope, fn func()) {
	if c == nil || fn == nil || c.closed.Load() {
		return
	}
	if sc == nil {
		sc = c.scope
	}
	if sc == nil || sc.Disposed() {
		return
	}
	sc.Post(func() {
		if c.closed.Load() || sc.Disposed() {
			return
		}
		defer func() {
			if r := recover(); r != nil {
				fmt.Fprintf(os.Stderr, "[tuck] uiapp post callback recovered panic: %v\n", r)
			}
		}()
		fn()
	})
}

func (c *Controller) safeGo(label string, fn func()) {
	go func() {
		defer func() {
			if r := recover(); r != nil {
				fmt.Fprintf(os.Stderr, "[tuck] uiapp %s goroutine recovered panic: %v\n", label, r)
			}
		}()
		fn()
	}()
}

// NewController initializes the unified native multi-plugin host inside an NSGo scope.
func NewController(cx *core.Scope, opts LaunchOptions) *Controller {
	if opts.ConfigPath == "" {
		opts.ConfigPath = brand.ConfigPath()
	}
	cfg, err := config.EnsureAndLoad(opts.ConfigPath)
	if err != nil {
		cfg = config.DefaultAppConfig()
	}
	if opts.EnableLiveHook && !opts.ConflictStatus.Detected {
		sc := cfg.SideChord()
		sc.LiveCapture = true
		cfg.SetSideChord(sc)
	}
	// Safety invariant: when a conflicting external daemon is present, never auto-enable live capture.
	if opts.ConflictStatus.Detected {
		sc := cfg.SideChord()
		sc.LiveCapture = false
		cfg.SetSideChord(sc)
	}

	mc := cfg.MenuBar()
	cc := cfg.Capture()
	kc := cfg.KeepAwake()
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

	initPage := opts.InitialPage
	if initPage == "" {
		if opts.InitialExpand != GroupNone {
			initPage = PageSideChord
		} else {
			initPage = PageOverview
		}
	}

	exePath, _ := os.Executable()
	cleanExe := filepath.Clean(exePath)
	installedInApps := strings.HasPrefix(cleanExe, brand.DefaultApplicationsPath+"/")

	c := &Controller{
		opts:             opts,
		scope:            cx,
		appCfg:           cfg.Clone(),
		pinWindows:      make(map[string]*core.Window),
		nativePinIDs:    make(map[string]bool),
		dpiStopCh:       make(chan struct{}),
		permWatchWake:   make(chan struct{}, 1),
		LaunchHidden:    core.NewSignal(cx, cfg.LaunchHidden),
		ShowTrayTitle:   core.NewSignal(cx, cfg.ShowTrayTitle),
		RescueHotkey:    core.NewSignal(cx, cfg.RescueHotkey),
		LaunchAtLogin:   core.NewSignal(cx, false),
		InstalledInApps: core.NewSignal(cx, installedInApps),
		TrayVisible:     core.NewSignal(cx, true),
		Appearance:      core.NewSignal(cx, initAppearance),
		IsDark:           core.NewSignal(cx, initDark),
		ActivePage:        core.NewSignal(cx, initPage),
		ActiveTab:         core.NewSignal(cx, initTab),
		OverviewFilter:    core.NewSignal(cx, "all"),
		ShowPluginHub:     core.NewSignal(cx, initPage == PageStore),
		ShowSettings:      core.NewSignal(cx, false),
		StoreTab:          core.NewSignal(cx, "discover"),
		StoreCategory:     core.NewSignal(cx, plugin.CategoryAll),
		StoreQuery:        core.NewSignal(cx, ""),
		StoreSelectedID:   core.NewSignal(cx, ""),
		StoreHoverID:      core.NewSignal(cx, ""),
		StoreAdvancedOpen: core.NewSignal(cx, false),
		InstalledStoreIDs: core.NewSignalFunc(cx, slices.Clone(cfg.InstalledStorePlugins), slices.Equal),
		StoreConfigRev:    core.NewSignal(cx, uint64(0)),
		StoreToast:        core.NewSignal(cx, ""),
		FocusTideStatus: core.NewSignal(cx, storemods.FocusTideStatus{
			Phase:        "idle",
			FocusMinutes: 25,
			BreakMinutes: 5,
			RemainingSec: 25 * 60,
			TotalSec:     25 * 60,
			RhythmMode:   "pomodoro",
			AccentColor:  "#FFC86B",
			AutoKeepAwake: true,
		}),
		ExpandedGroup:    core.NewSignal(cx, GroupNone),
		HoverMask:        core.NewSignal(cx, 0),
		TrialMask:        core.NewSignal(cx, 0),
		SimScenario:      core.NewSignal(cx, ""),
		SimResultText:    core.NewSignal(cx, "只显示结果，不会发送按键。"),
		Plugins:          core.NewSignalFunc(cx, []plugin.Snapshot(nil), snapshotsEqual),
		MenuBarConfig:    core.NewSignalFunc(cx, mc, menuBarConfigEqual),
		MenuBarStatus: core.NewSignalFunc(cx, menubar.Status{
			Enabled: mc.Enabled, Collapsed: mc.Collapsed,
			SeparatorStyle: mc.SeparatorStyle, ExpandMode: mc.ExpandMode,
			AlwaysVisible: mc.AlwaysVisible, HiddenItems: mc.HiddenItems,
		}, menuBarStatusEqual),
		CaptureConfig:    core.NewSignal(cx, cc),
		CaptureStatus:    core.NewSignalFunc(cx, capture.Status{Enabled: cc.Enabled}, captureStatusEqual),
		KeepAwakeConfig:  core.NewSignal(cx, kc),
		KeepAwakeStatus:  core.NewSignal(cx, keepawake.Status{AssertionKind: "none", LidClosePolicy: kc.LidClosePolicy}),
		SideConfig:       core.NewSignal(cx, sc),
		SideStatus:       core.NewSignal(cx, SideChordStatus{MiddleButtonPassthrough: true, UpButton: sc.UpButton, DownButton: sc.DownButton}),
		Devices:               core.NewSignalFunc(cx, []HIDDevice(nil), hidDevicesEqual),
		Accessibility:         core.NewSignal(cx, core.PermissionUnknown),
		InputMonitoring:       core.NewSignal(cx, core.PermissionUnknown),
		ScreenCapture:         core.NewSignal(cx, true),
		Frontmost:             core.NewSignal(cx, plugin.FrontmostSnapshot{}),
		BannerNotice:          core.NewSignal(cx, ""),
		ActivityLog:           core.NewSignalFunc(cx, []string(nil), slices.Equal),
		ConfigReloadNote:      core.NewSignal(cx, fmt.Sprintf("配置文件：%s", opts.ConfigPath)),
		DPIConfig:             core.NewSignalFunc(cx, md, dpiConfigEqual),
		DPIDevices:            core.NewSignalFunc(cx, []DPIDevice(nil), dpiDevicesEqual),
		SelectedDPIKey:        core.NewSignal(cx, ""),
		DraftDPI:              core.NewSignal(cx, 400.0),
		DPIBusy:               core.NewSignal(cx, false),
		DPIStatusNote:         core.NewSignal(cx, "正在通过 HID++ 2.0 读取鼠标硬件灵敏度…"),
		DPIErrorNote:          core.NewSignal(cx, ""),
		DPIPermissionDenied:   core.NewSignal(cx, false),
		DPIPermissionIOReturn: core.NewSignal(cx, ""),
		DPIAppIdentity:        core.NewSignal(cx, AppIdentity{BundleID: brand.BundleID, BundleName: brand.AppName}),
		DPILastRestoreNote:    core.NewSignal(cx, ""),
		DraftTapKind:     core.NewSignal(cx, config.SlotKindKey),
		DraftTapKey:      core.NewSignal(cx, "return"),
		DraftHoldKind:    core.NewSignal(cx, config.SlotKindHold),
		DraftHoldKey:     core.NewSignal(cx, "fn"),
		DraftHoldMs:      core.NewSignal(cx, float64(sc.UpHoldMs)),
		DraftRepeatMs:    core.NewSignal(cx, float64(sc.RepeatIntervalMs)),
		CaptureSession:   NewCaptureOverlayState(cx),
	}

	// Keep IsDark in sync when following system appearance, and propagate theme to native Capture/Pin panels.
	cx.Effect(func() {
		a := c.Appearance.Get()
		dark := cx.Dark()
		if a == core.AppearanceDark {
			dark = true
		} else if a == core.AppearanceLight {
			dark = false
		}
		c.IsDark.Set(dark)
		if !opts.SkipTray {
			sysbridge.CaptureOverlaySetDark(dark)
			sysbridge.PinSetAllDark(dark)
		}
	})

	// Keep MenuBar preview visibility in sync so background pixel capture count stays strictly 0 when hidden.
	cx.Effect(func() {
		vis := c.ActivePage.Get() == PageMenuBar
		if c.menuBarPlugin != nil {
			c.menuBarPlugin.SetPreviewVisible(vis)
		}
	})

	// Register unified native backends: built-in first-class Go/ObjC++ + external .dylib nativeext.
	c.builtinBackend = plugin.NewBuiltinBackend()
	enableNativeStatusBar := !opts.SkipTray || opts.MenuBarBackend != nil
	c.builtinBackend.Register(menubar.Meta(), func(cb plugin.HostCallbacks) plugin.PluginInstance {
		var p *menubar.Plugin
		if opts.MenuBarBackend != nil {
			p = menubar.NewWithBackend(cb, enableNativeStatusBar, opts.MenuBarBackend)
		} else {
			p = menubar.New(cb, enableNativeStatusBar)
		}
		if !opts.SkipTray && opts.MenuBarBackend == nil {
			// Defer creating separator/spacer until setupTray mounts Tuck's own tray whale icon,
			// so macOS always places Tuck's tray icon to the RIGHT of the separator & spacer.
			p.SetDeferNativeStart(true)
		}
		p.SetPreviewVisible(initPage == PageMenuBar)
		p.SetStatusListener(func(st menubar.Status) {
			c.safePost(func() {
				c.MenuBarStatus.Set(st)
				c.mu.Lock()
				mcCur := c.appCfg.MenuBar()
				collapsedChanged := mcCur.Collapsed != st.Collapsed
				if collapsedChanged {
					mcCur.Collapsed = st.Collapsed
					c.appCfg.SetMenuBar(mcCur)
				}
				c.mu.Unlock()
				if collapsedChanged {
					c.MenuBarConfig.Set(mcCur)
				}
				c.syncTuckBarPanel(st)
			})
		})
		p.SetConfigSyncListener(func(mcUpdated config.MenuBarConfig) {
			mcSnap := mcUpdated.Clone()
			c.safePost(func() {
				c.mu.Lock()
				c.appCfg.SetMenuBar(mcSnap)
				cfgCopy := c.appCfg.Clone()
				c.mu.Unlock()
				c.MenuBarConfig.Set(mcSnap)
				if c.manager != nil {
					c.manager.SyncAppliedRecord(brand.MenuBarPluginID, cfgCopy.Plugins[brand.MenuBarPluginID])
				}
				c.scheduleSaveConfig(cfgCopy)
			})
		})
		p.SetTrayCompactor(func(compact bool) {
			if c.closed.Load() || c.opts.SkipTray {
				return
			}
			done := make(chan struct{})
			c.safePost(func() {
				defer close(done)
				if c.trayCompact != nil {
					c.trayCompact.Set(compact)
				}
			})
			select {
			case <-done:
			case <-time.After(180 * time.Millisecond):
			}
		})
		c.menuBarPlugin = p
		return p
	})
	c.builtinBackend.Register(capture.Meta(), func(cb plugin.HostCallbacks) plugin.PluginInstance {
		p := capture.New(cb)
		p.SetStatusListener(func(st capture.Status) {
			c.safePost(func() {
				c.CaptureStatus.Set(st)
				c.syncPinWindows(st)
			})
		})
		c.capturePlugin = p
		return p
	})
	c.builtinBackend.Register(keepawake.Meta(), func(cb plugin.HostCallbacks) plugin.PluginInstance {
		p := keepawake.New(cb, nil)
		p.SetStatusListener(func(st keepawake.Status) {
			c.safePost(func() {
				c.KeepAwakeStatus.Set(st)
				// Sync autonomous expiry / low-battery stop back into appCfg & manager so unrelated
				// saves (e.g. menu bar settings) can NEVER falsely re-activate expired KeepAwake!
				if !st.Active {
					c.mu.Lock()
					kc := c.appCfg.KeepAwake()
					changed := kc.Enabled
					if changed {
						kc.Enabled = false
						c.appCfg.SetKeepAwake(kc)
					}
					rec := c.appCfg.Plugins[brand.KeepAwakePluginID].Clone()
					c.mu.Unlock()
					if changed {
						c.KeepAwakeConfig.Set(kc)
						if c.manager != nil {
							c.manager.SyncAppliedRecord(brand.KeepAwakePluginID, rec)
						}
					}
				}
			})
		})
		c.keepAwakePlugin = p
		return p
	})

	c.nativeBackend = plugin.NewNativeExtBackend(cx)
	c.manager = plugin.NewManager(opts.PluginDirs, plugin.HostCallbacks{
		OnMetaRegistered: func(pluginID string, meta plugin.PluginMeta) {
			c.safePost(func() {
				c.appendLog(fmt.Sprintf("已挂载原生插件：%s (%s v%s)", meta.Name, meta.Track, meta.Version))
				c.refreshPlugins()
			})
		},
		OnEvent: func(ev plugin.PluginEvent) {
			c.safePost(func() {
				if ev.PluginID == brand.MouseDPIPluginID {
					c.HandleMouseDPIPluginEvent(ev)
					return
				}
				c.appendLog(fmt.Sprintf("[%s] %s", ev.Kind, ev.Message))
				c.RefreshSideChordStatus()
			})
		},
		OnLog: func(pluginID, level, msg string) {
			c.safePost(func() {
				c.appendLog(fmt.Sprintf("[%s/%s] %s", pluginID, level, msg))
			})
		},
		FrontmostApp: func() plugin.FrontmostSnapshot {
			c.mu.Lock()
			defer c.mu.Unlock()
			return c.frontmostSnap
		},
	}, c.builtinBackend, c.nativeBackend)
	c.manager.SetRefreshHook(func() {
		c.safePost(c.refreshPlugins)
	})

	if err := c.manager.DiscoverAndLoad(context.Background(), cfg.Clone()); err != nil {
		c.BannerNotice.Set("插件加载提示：" + err.Error())
	}
	c.hydrateInstalledStorePlugins(cfg.Clone())
	c.refreshPlugins()
	c.RefreshAllPluginStatuses()
	c.ProbeDevices()
	if opts.DemoDPIState != "" {
		c.ApplyDemoDPIState(opts.DemoDPIState)
	} else {
		c.RefreshDPIDevices()
	}
	c.RefreshPermissions()

	// Event-driven frontmost-app & fullscreen tracking via NSGo's native workspace signal (0 polling!).
	cx.Effect(func() {
		c.RefreshFrontmostApp()
	})
	// Refresh permissions automatically whenever the user switches back to Tuck (e.g. from System Settings).
	lastLC := cx.Env().Lifecycle()
	cx.Effect(func() {
		lc := cx.Env().Lifecycle()
		if lc == core.LifecycleActive && lastLC != core.LifecycleActive {
			c.RefreshPermissions()
		}
		lastLC = lc
	})

	if opts.InitialExpand != GroupNone {
		c.ActivePage.Set(PageSideChord)
		c.ExpandGroup(opts.InitialExpand)
	}

	// Register global hotkeys & start native Capture/Pin event poller in real desktop mode.
	var stopCapturePoll func()
	if !opts.SkipTray {
		c.registerGlobalHotkeys(cx)
		stopCapturePoll = c.startNativeCapturePoller(cx)
	} else if opts.HotkeyObserver != nil {
		c.registerGlobalHotkeys(cx)
	}

	c.watcher = config.NewWatcher(opts.ConfigPath, 400*time.Millisecond,
		func(newCfg config.AppConfig) {
			cfgSnap := newCfg.Clone()
			// Advance saveSeq synchronously inside watcher onChange BEFORE posting to the UI
			// thread so any older in-flight save finishing tmpFile.Sync() sees saveSeq mismatch
			// immediately under Watcher.ioMu and aborts without overwriting the external edit.
			c.mu.Lock()
			c.saveSeq++
			if c.saveTimer != nil {
				c.saveTimer.Stop()
				c.saveTimer = nil
			}
			c.pendingSaveCfg = nil
			c.pendingSaveSeq = 0
			c.mu.Unlock()
			c.safePost(func() {
				c.onExternalConfigReload(cfgSnap)
			})
		},
		func(watchErr error) {
			c.safePost(func() {
				c.ConfigReloadNote.Set("配置解析失败：" + watchErr.Error())
			})
		},
	)
	c.watcher.Start()

	// Reactive effect: keep permission-recovery watcher synchronized whenever ANY of the
	// 4 permission signals transitions (including async DPI TCC denial in dpi_restore.go).
	cx.Effect(func() {
		_ = c.Accessibility.Get()
		_ = c.InputMonitoring.Get()
		_ = c.ScreenCapture.Get()
		_ = c.DPIPermissionDenied.Get()
		c.syncPermissionWatchState()
	})
	// Adaptive permission-recovery watcher: polls every 2.5s ONLY while a required TCC permission
	// is missing; parks at 0 wakeups/sec once all permissions are granted.
	c.syncPermissionWatchState()
	stopPoll := make(chan struct{})
	var stopPollOnce sync.Once
	c.safeGo("permission-watcher", func() {
		var ticker *time.Ticker
		var tickC <-chan time.Time
		sync := func() {
			if c.permMissing.Load() {
				if ticker == nil {
					ticker = time.NewTicker(2500 * time.Millisecond)
					tickC = ticker.C
				}
			} else if ticker != nil {
				ticker.Stop()
				ticker = nil
				tickC = nil
			}
		}
		defer func() {
			if ticker != nil {
				ticker.Stop()
			}
		}()
		sync()
		for {
			select {
			case <-stopPoll:
				return
			case <-c.permWatchWake:
				sync()
			case <-tickC:
				c.safePost(func() {
					c.RefreshPermissions()
				})
			}
		}
	})

	cx.Cleanup(func() {
		// Mark closed under c.mu BEFORE stopping timers and waiting on saveWG so no
		// debounced save callback can call saveWG.Add(1) after this critical section.
		c.mu.Lock()
		c.closed.Store(true)
		if c.nativeStartTimer != nil {
			c.nativeStartTimer.Stop()
			c.nativeStartTimer = nil
		}
		if c.trayGraceTimer != nil {
			c.trayGraceTimer.Stop()
			c.trayGraceTimer = nil
		}
		if c.trialTimer != nil {
			c.trialTimer.Stop()
			c.trialTimer = nil
		}
		if c.saveTimer != nil {
			c.saveTimer.Stop()
			c.saveTimer = nil
		}
		pendingCfg := c.pendingSaveCfg
		pendingSeq := c.pendingSaveSeq
		c.pendingSaveCfg = nil
		c.pendingSaveSeq = 0
		wins := make([]*core.Window, 0, len(c.pinWindows))
		for _, w := range c.pinWindows {
			wins = append(wins, w)
		}
		c.pinWindows = make(map[string]*core.Window)
		ov := c.overlayWin
		c.overlayWin = nil
		tb := c.tuckBarPanel
		c.tuckBarPanel = nil
		c.mu.Unlock()

		c.dpiRestoreGen.Add(1)
		c.dpiStopOnce.Do(func() { close(c.dpiStopCh) })
		stopPollOnce.Do(func() { close(stopPoll) })
		if stopCapturePoll != nil {
			stopCapturePoll()
		}
		if !opts.SkipTray {
			sysbridge.CaptureOverlayClose()
			sysbridge.PinCloseAll()
		}

		// Wait for any already-running debounced save goroutine before flushing the
		// latest pending snapshot so shutdown never drops or reorders config writes.
		c.saveWG.Wait()
		if pendingCfg != nil {
			c.saveMu.Lock()
			c.mu.Lock()
			shouldWrite := pendingSeq == c.saveSeq && pendingSeq > c.lastWrittenSeq
			c.mu.Unlock()
			if shouldWrite {
				if err := c.persistConfigAtomicIf(*pendingCfg, func() bool {
					c.mu.Lock()
					defer c.mu.Unlock()
					return pendingSeq == c.saveSeq && pendingSeq > c.lastWrittenSeq
				}); err == nil {
					c.mu.Lock()
					if pendingSeq > c.lastWrittenSeq {
						c.lastWrittenSeq = pendingSeq
					}
					c.mu.Unlock()
				}
			}
			c.saveMu.Unlock()
		}
		for _, w := range wins {
			if w != nil {
				w.Close()
			}
		}
		if ov != nil {
			ov.Close()
		}
		if tb != nil {
			tb.Close()
		}
		if c.stopGuide != nil {
			c.stopGuide()
			c.stopGuide = nil
		}
		if c.watcher != nil {
			c.watcher.Stop()
		}
		// Strictly release any KeepAwake IOKit assertion & close all plugins cleanly.
		keepawake.ReleaseAllAssertions()
		if c.manager != nil {
			_ = c.manager.Close()
		}
	})

	return c
}

// StartApp returns the nsgo.Run app bootstrap function with unified main window recovery,
// OnClosing hide interception, OnReopen restoration, tray visibility tracking, SMAppService
// readback, and floating Tuck Bar panel setup.
func StartApp(opts LaunchOptions) func(*core.Scope) {
	return func(app *core.Scope) {
		desktop.SetShutdownMode(app, desktop.ShutdownOnExplicit)
		ctrl := NewController(app, opts)

		desktop.OnQuitRequest(app, func(*desktop.QuitRequest) {
			ctrl.explicitQuit.Store(true)
		})
		desktop.OnReopen(app, func() {
			ctrl.OpenMainWindow()
		})

		nsgo.SetMainView(app, func(cx *core.Scope) core.Node {
			return SettingsRootView(cx, ctrl)
		})
		sysbridge.InstallAppDragSourceSupport()
		ctrl.bindMainWindowClosing(app, app.MainWindow())

		if opts.OnOpenMainReady != nil {
			opts.OnOpenMainReady(func() {
				ctrl.safePostOn(app, func() {
					ctrl.OpenMainWindow()
				})
			})
		}

		if !opts.SkipTray {
			sysbridge.MenuBarSanitizePositions()
			ctrl.setupTray(app)
			ctrl.setupTuckBarPanel(app)
			desktop.LaunchAtLogin(app, func(on bool) {
				ctrl.safePostOn(app, func() {
					ctrl.LaunchAtLogin.Set(on)
				})
			})
			if ctrl.menuBarPlugin != nil {
				// Let NSGo commit and mount Tuck's own tray NSStatusItem first so separator & spacer
				// are always created strictly to the LEFT of Tuck's tray whale icon.
				ctrl.mu.Lock()
				ctrl.nativeStartTimer = time.AfterFunc(260*time.Millisecond, func() {
					defer func() {
						if r := recover(); r != nil {
							fmt.Fprintf(os.Stderr, "[tuck] StartNativeController timer recovered panic: %v\n", r)
						}
					}()
					if !ctrl.closed.Load() {
						ctrl.menuBarPlugin.StartNativeController()
					}
				})
				ctrl.mu.Unlock()
			}
		}

		shouldShow := opts.ShowWindow
		if desktop.LaunchedAtLogin(app) && !opts.ShowWindowForced {
			shouldShow = false
		}
		if shouldShow {
			ctrl.OpenMainWindow()
		}
		if opts.DemoPin {
			ctrl.OpenSamplePin("Tuck v3 色板速查")
		}
		if opts.DemoCaptureHUD {
			ctrl.OpenCaptureOverlayDemo()
		}
		if opts.DemoTuckBar {
			ctrl.OpenTuckBar()
		}
	}
}

func (c *Controller) bindMainWindowClosing(app *core.Scope, w *core.Window) {
	if w == nil || app == nil {
		return
	}
	c.mu.Lock()
	if c.boundMainWin == w {
		c.mu.Unlock()
		return
	}
	c.boundMainWin = w
	c.mu.Unlock()

	w.OnClosing(app, func(ev *desktop.WindowClosing) {
		if !c.explicitQuit.Load() {
			ev.Cancel()
			w.Hide()
			if c.menuBarPlugin != nil {
				c.menuBarPlugin.SetPreviewVisible(false)
			}
		}
	})
}

// OpenMainWindow is the single unified main-window recovery entry shared by OnReopen,
// tray click/menu, configurable rescue hotkey, and duplicate-launch IPC.
// If the window was unexpectedly destroyed, it safely rebuilds it while reusing existing
// controller, plugins, pollers, and global hotkeys (never duplicating them).
func (c *Controller) OpenMainWindow() {
	if c.closed.Load() || c.scope == nil {
		return
	}
	w := c.scope.MainWindow()
	if w == nil {
		nsgo.SetMainView(c.scope, func(cx *core.Scope) core.Node {
			return SettingsRootView(cx, c)
		})
		w = c.scope.MainWindow()
	}
	if w != nil {
		c.bindMainWindowClosing(c.scope, w)
		w.Show()
		w.Focus()
	}
	if c.menuBarPlugin != nil && c.ActivePage.Get() == PageMenuBar {
		c.menuBarPlugin.SetPreviewVisible(true)
	}
}

// RequestExplicitQuit marks shutdown as explicit so OnClosing allows closing the window cleanly.
func (c *Controller) RequestExplicitQuit() {
	c.explicitQuit.Store(true)
	if c.scope != nil {
		desktop.RequestQuit(c.scope)
	}
}

func (c *Controller) registerGlobalHotkeys(cx *core.Scope) {
	c.rebindCaptureHotkeys(c.CaptureConfig.Get())
	c.rebindRescueHotkey(c.RescueHotkey.Get())
}

func (c *Controller) rebindCaptureHotkeys(cc config.CaptureConfig) {
	cc.Normalize()
	next := [3]string{cc.RegionHotkey, cc.PinHotkey, cc.TogglePinsHotkey}

	c.mu.Lock()
	prev := c.captureHKBound
	oldScope := c.captureHKScope
	c.captureHKScope = nil
	c.mu.Unlock()

	if oldScope != nil {
		oldScope.Dispose()
	}
	if prev != [3]string{} && c.opts.HotkeyObserver != nil {
		if prev[0] != "" {
			c.opts.HotkeyObserver("unregister", "capture_region", prev[0])
		}
		if prev[1] != "" {
			c.opts.HotkeyObserver("unregister", "capture_pin", prev[1])
		}
		if prev[2] != "" {
			c.opts.HotkeyObserver("unregister", "capture_toggle_pins", prev[2])
		}
	}

	var newScope *core.Scope
	if !c.opts.SkipTray && c.scope != nil && !c.closed.Load() {
		newScope = c.scope.Child()
		desktop.RegisterHotKey(newScope, next[0], func() {
			if c.CaptureConfig.Get().Enabled {
				c.StartRegionCapture(false)
			}
		})
		desktop.RegisterHotKey(newScope, next[1], func() {
			if c.CaptureConfig.Get().Enabled {
				c.StartRegionCapture(true)
			}
		})
		desktop.RegisterHotKey(newScope, next[2], func() {
			if c.CaptureConfig.Get().Enabled {
				c.ToggleAllPins()
			}
		})
	}

	c.mu.Lock()
	c.captureHKScope = newScope
	c.captureHKBound = next
	c.mu.Unlock()

	if c.opts.HotkeyObserver != nil {
		c.opts.HotkeyObserver("register", "capture_region", next[0])
		c.opts.HotkeyObserver("register", "capture_pin", next[1])
		c.opts.HotkeyObserver("register", "capture_toggle_pins", next[2])
	}
}

func (c *Controller) rebindRescueHotkey(hotkey string) {
	hk := config.NormalizeHotkey(hotkey)
	if hk == "" {
		hk = brand.DefaultRescueHotkey
	}

	c.mu.Lock()
	prev := c.rescueHKBound
	oldScope := c.rescueHKScope
	c.rescueHKScope = nil
	c.rescueHK = nil
	c.mu.Unlock()

	if oldScope != nil {
		oldScope.Dispose()
	}
	if prev != "" && c.opts.HotkeyObserver != nil {
		c.opts.HotkeyObserver("unregister", "rescue", prev)
	}

	var newScope *core.Scope
	var newHK *desktop.HotKey
	if !c.opts.SkipTray && c.scope != nil && !c.closed.Load() {
		newScope = c.scope.Child()
		newHK = desktop.RegisterHotKey(newScope, hk, func() {
			c.OpenMainWindow()
		})
	}

	c.mu.Lock()
	c.rescueHKScope = newScope
	c.rescueHK = newHK
	c.rescueHKBound = hk
	c.mu.Unlock()

	if c.opts.HotkeyObserver != nil {
		c.opts.HotkeyObserver("register", "rescue", hk)
	}
}

// BoundRescueHotkey returns the normalized rescue hotkey currently bound at runtime.
func (c *Controller) BoundRescueHotkey() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.rescueHKBound
}

func (c *Controller) setupTuckBarPanel(app *core.Scope) {
	panel := desktop.OpenPanel(app, desktop.PanelOptions{
		Width:       520,
		Height:      64,
		FitContent:  true,
		Transparent: true,
		HideOnBlur:  true,
	}, func(cx *core.Scope) core.Node {
		return TuckBarView(cx, c)
	})
	c.BindTuckBarPanel(app, panel)
}

// BindTuckBarPanel attaches a floating Tuck Bar panel and keeps menuBarPlugin's internal
// Open state strictly synchronized when HideOnBlur auto-dismisses the panel.
func (c *Controller) BindTuckBarPanel(app *core.Scope, panel *core.Window) {
	c.mu.Lock()
	c.tuckBarPanel = panel
	c.mu.Unlock()
	if app == nil || panel == nil {
		return
	}
	wasVisible := panel.Visible()
	app.Effect(func() {
		vis := panel.Visible()
		if wasVisible && !vis {
			c.onTuckBarPanelHidden()
		}
		wasVisible = vis
	})
}

func (c *Controller) onTuckBarPanelHidden() {
	if c.closed.Load() || c.menuBarPlugin == nil {
		return
	}
	if c.menuBarPlugin.Status().TuckBar.Open {
		c.menuBarPlugin.NotifyTuckBarHiddenByBlur()
		c.MenuBarStatus.Set(c.menuBarPlugin.Status())
	}
}

func (c *Controller) syncTuckBarPanel(st menubar.Status) {
	c.mu.Lock()
	panel := c.tuckBarPanel
	c.mu.Unlock()
	if panel == nil {
		return
	}
	if st.TuckBar.Open {
		if st.TuckBar.AnchorX != 0 || st.TuckBar.AnchorY > 0 {
			anchor := core.Bounds{
				Origin: core.Point{X: core.Points(st.TuckBar.AnchorX - 14), Y: core.Points(max(0, st.TuckBar.AnchorY-24))},
				Size:   core.Size{Width: 28, Height: 24},
			}
			if err := panel.ShowAt(anchor, core.PlaceBottom); err != nil {
				panel.Show()
			}
		} else {
			panel.Show()
		}
		panel.Focus()
	} else {
		panel.Hide()
	}
}

// A floating Tuck Bar leaves the physical spacer collapsed. Follow the
// panel instead of the saved inline preference when choosing the pose.
func trayAppearance(st menubar.Status, showTitle, compact bool) (icon []byte, title string) {
	if st.Enabled && !st.ReadOnlyConflict && st.SeparatorStyle == "whale" {
		if st.TuckBar.Open || st.TemporaryReveal || (st.ExpandMode == "inline" && !st.Collapsed) {
			return assets.WhaleSwimPNG, ""
		}
		return assets.WhalePeekPNG, ""
	}
	if showTitle && !compact {
		title = brand.AppName
	}
	return assets.TrayTemplatePNG, title
}

func (c *Controller) mountTray(app *core.Scope, panel *core.Window) {
	c.trayCompact = core.NewSignal(app, false)
	icon, trayTitle := trayAppearance(c.MenuBarStatus.Get(), c.ShowTrayTitle.Get(), false)
	c.tray = desktop.NewTray(app, desktop.TrayOptions{
		Icon:     icon,
		Template: true,
		Title:    trayTitle,
		Tooltip:  brand.AppName,
		Panel:    panel,
		Menu: func() []desktop.MenuItem {
			return c.buildTrayMenu(app)
		},
	})
	// Geometry, health and telemetry also update MenuBarStatus. Only send a
	// tray change to AppKit when the actual image or title changes.
	app.Effect(func() {
		nextIcon, nextTitle := trayAppearance(c.MenuBarStatus.Get(), c.ShowTrayTitle.Get(), c.trayCompact.Get())
		if !slices.Equal(icon, nextIcon) {
			icon = nextIcon
			c.tray.SetIcon(icon, true)
		}
		if trayTitle != nextTitle {
			trayTitle = nextTitle
			c.tray.SetTitle(trayTitle)
		}
	})
}

func (c *Controller) setupTray(app *core.Scope) {
	panel := desktop.OpenPanel(app, desktop.PanelOptions{
		Width:      344,
		Height:     432,
		HideOnBlur: true,
	}, func(cx *core.Scope) core.Node {
		return TrayPanelView(cx, c, func() {
			c.OpenMainWindow()
		}, func() {
			c.RequestExplicitQuit()
		})
	})
	c.trayPanel = panel
	c.mountTray(app, panel)
	// Subscribe to real macOS tray visibility (behind notch / pushed off / fullscreen / auto-hide).
	// nsgo initializes Tray.Visible() to false until macOS delivers the first tray layout report,
	// so wait past a brief startup grace window (or until tray was previously visible) before alerting,
	// and automatically clear any stale off-screen banner once the tray becomes visible.
	trayGracePassed := core.NewSignal(app, false)
	var traySeenVisible atomic.Bool
	c.mu.Lock()
	c.trayGraceTimer = time.AfterFunc(1500*time.Millisecond, func() {
		c.safePostOn(app, func() {
			trayGracePassed.Set(true)
		})
	})
	c.mu.Unlock()
	app.Effect(func() {
		vis := c.tray != nil && c.tray.Visible()
		graceDone := trayGracePassed.Get()
		fs := c.Frontmost.Get().FullScreen
		if vis {
			traySeenVisible.Store(true)
			if strings.HasPrefix(c.BannerNotice.Get(), "顶栏图标当前未在屏") {
				c.BannerNotice.Set("")
			}
		}
		effectiveVis := vis || (!graceDone && !traySeenVisible.Load())
		c.TrayVisible.Set(effectiveVis)
		if c.menuBarPlugin != nil {
			c.menuBarPlugin.SetTrayVisibility(effectiveVis, fs)
		}
		if !effectiveVis && !fs && !c.opts.ShowWindow && !c.MenuBarStatus.Get().SeparatorOnScreen && !c.firstHiddenAlerted.Swap(true) {
			c.BannerNotice.Set(fmt.Sprintf("顶栏图标当前未在屏（可能被刘海或外部管理器遮挡），可随时按 %s 打开 Tuck 主窗口。", formatHotkeyDisplay(c.RescueHotkey.Get())))
		}
	})
	if c.opts.ShowTrayPanel {
		panel.Show()
		panel.Focus()
	}
}

func (c *Controller) buildTrayMenu(app *core.Scope) []desktop.MenuItem {
	kaSt := c.KeepAwakeStatus.Get()
	mbSt := c.MenuBarStatus.Get()
	sc := c.SideConfig.Get()

	kaLabel := "开启防休眠（1 小时）"
	if kaSt.Active {
		kaLabel = fmt.Sprintf("停止防休眠（剩余 %s）", keepawake.FormatShortCountdown(kaSt))
	}
	mbLabel := "展开顶栏隐藏图标"
	if mbSt.ExpandMode == "tuck_bar" {
		if mbSt.TuckBar.Open {
			mbLabel = "收起独立悬浮栏 (Tuck Bar)"
		} else {
			mbLabel = "打开独立悬浮栏 (Tuck Bar)"
		}
	} else if !mbSt.Collapsed {
		mbLabel = "收起顶栏隐藏图标"
	}

	return []desktop.MenuItem{
		{Label: fmt.Sprintf("%s %s · %d 个原生插件", brand.AppName, brand.Version, c.CorePluginCount()), Disabled: true},
		{Separator: true},
		{
			Label: fmt.Sprintf("打开 Tuck 主窗口… (%s)", formatHotkeyDisplay(c.RescueHotkey.Get())),
			OnSelect: func() {
				c.OpenMainWindow()
			},
		},
		{
			Label:    fmt.Sprintf("区域截图与标注 (%s)", formatHotkeyDisplay(c.CaptureConfig.Get().RegionHotkey)),
			OnSelect: func() { c.StartRegionCapture(false) },
		},
		{
			Label:    fmt.Sprintf("截屏并贴图 (%s)", formatHotkeyDisplay(c.CaptureConfig.Get().PinHotkey)),
			OnSelect: func() { c.StartRegionCapture(true) },
		},
		{
			Label:    kaLabel,
			OnSelect: func() { c.ToggleKeepAwake(!kaSt.Active) },
		},
		{
			Label:    mbLabel,
			Disabled: mbSt.ReadOnlyConflict,
			OnSelect: func() { c.ToggleMenuBarCollapsed() },
		},
		{
			Label:     "接管鼠标侧键",
			Checkable: true,
			Checked:   sc.LiveCapture,
			OnSelect:  func() { c.ToggleLiveCapture(!sc.LiveCapture) },
		},
		{Separator: true},
		{
			Label:    "切换深色 / 浅色外观",
			OnSelect: func() { c.ToggleAppearance() },
		},
		{Separator: true},
		{
			Label: "退出 " + brand.AppName,
			Role:  desktop.MenuQuit,
			OnSelect: func() {
				c.RequestExplicitQuit()
			},
		},
	}
}

// =========================================================================
// Unified Runtime Semantics (QA Fix #3: 100% consistent across overview, rail dots, switches, and counter)
// =========================================================================

// CorePluginCount returns total mounted plugins (4 built-in + any external .dylibs).
func (c *Controller) CorePluginCount() int {
	snaps := c.Plugins.Get()
	if len(snaps) < 4 {
		return 4
	}
	return len(snaps)
}

// IsPluginRunning returns whether a core plugin is actively running right now.
// Specifically, SideChord in safe "仅预览" mode is NOT running live takeover, so its
// rail dot, overview switch, and top running counter stay strictly aligned with zero contradiction.
func (c *Controller) IsPluginRunning(page PageID) bool {
	switch page {
	case PageMenuBar:
		st := c.MenuBarStatus.Get()
		return st.Enabled && st.Health != menubar.HealthBridgeError && !st.ReadOnlyConflict
	case PageCapture:
		return c.CaptureConfig.Get().Enabled
	case PageKeepAwake:
		return c.KeepAwakeStatus.Get().Active
	case PageSideChord:
		return c.SideConfig.Get().Enabled && c.SideStatus.Get().LiveTapActive
	default:
		return false
	}
}

// RunningPluginCount returns the exact count of currently running core plugins.
func (c *Controller) RunningPluginCount() int {
	n := 0
	for _, p := range []PageID{PageMenuBar, PageCapture, PageKeepAwake, PageSideChord} {
		if c.IsPluginRunning(p) {
			n++
		}
	}
	return n
}

// RefreshAllPluginStatuses syncs all 4 core plugin statuses into reactive signals.
func (c *Controller) RefreshAllPluginStatuses() {
	if c.menuBarPlugin != nil {
		c.MenuBarStatus.Set(c.menuBarPlugin.Status())
	}
	if c.capturePlugin != nil {
		c.CaptureStatus.Set(c.capturePlugin.Status())
	}
	if c.keepAwakePlugin != nil {
		c.KeepAwakeStatus.Set(c.keepAwakePlugin.Status())
	}
	c.RefreshSideChordStatus()
}

// Navigate switches the active page in the left plugin rail.
func (c *Controller) Navigate(p PageID) {
	if p == PageStore {
		c.OpenPluginStore()
		return
	}
	c.ShowPluginHub.Set(false)
	c.ShowSettings.Set(false)
	c.StoreSelectedID.Set("")
	c.StoreHoverID.Set("")
	if p != PageSideChord {
		c.ExpandedGroup.Set(GroupNone)
		c.HoverMask.Set(0)
	}
	if p == PageMouseDPI {
		c.ActiveTab.Set(TabMouseDPI)
	} else if p == PageSideChord {
		c.ActiveTab.Set(TabSideChord)
	}
	c.ActivePage.Set(p)
}

// =========================================================================
// MenuBar Organizer Actions (Zero Disk Churn on Collapse, Per-Plugin Diff, Three-Zone, Tuck Bar)
// =========================================================================

func (c *Controller) ToggleMenuBarEnabled(enabled bool) {
	c.mu.Lock()
	mc := c.appCfg.MenuBar()
	mc.Enabled = enabled
	c.appCfg.SetMenuBar(mc)
	cfgCopy := c.appCfg.Clone()
	c.mu.Unlock()
	c.commitPluginConfig(brand.MenuBarPluginID, cfgCopy, "顶栏收纳已"+boolText(enabled, "启用", "停用"))
}

// SetMenuBarCollapsed performs a transient expand/collapse without writing disk or touching other plugins.
func (c *Controller) SetMenuBarCollapsed(collapsed bool) {
	if c.menuBarPlugin == nil {
		return
	}
	if !c.MenuBarConfig.Get().Enabled {
		c.ToggleMenuBarEnabled(true)
	}
	c.menuBarPlugin.SetCollapsed(collapsed)
	st := c.menuBarPlugin.Status()
	c.MenuBarStatus.Set(st)
	c.mu.Lock()
	mc := c.appCfg.MenuBar()
	mc.Collapsed = st.Collapsed
	c.appCfg.SetMenuBar(mc)
	c.mu.Unlock()
	c.MenuBarConfig.Set(mc)
}

func (c *Controller) ToggleMenuBarCollapsed() {
	if c.MenuBarConfig.Get().ExpandMode == "tuck_bar" {
		c.ToggleTuckBar()
		return
	}
	c.SetMenuBarCollapsed(!c.MenuBarConfig.Get().Collapsed)
}

// ToggleMenuBarAlwaysHiddenCollapsed toggles viewing the Always-Hidden 3rd section:
// opens/closes the floating Tuck Bar on the Always-Hidden tab in tuck_bar mode (sharing the
// same-section HideOnBlur debounce guard), or expands/collapses the native always_hidden_spacer
// in inline mode.
func (c *Controller) ToggleMenuBarAlwaysHiddenCollapsed() {
	if c.menuBarPlugin == nil || !c.MenuBarConfig.Get().AlwaysHiddenEnabled {
		return
	}
	st := c.menuBarPlugin.Status()
	if c.MenuBarConfig.Get().ExpandMode == "tuck_bar" {
		c.mu.Lock()
		tbPanel := c.tuckBarPanel
		c.mu.Unlock()
		if st.TuckBar.Open && tbPanel != nil && !tbPanel.Visible() {
			c.menuBarPlugin.NotifyTuckBarHiddenByBlur()
		}
		c.menuBarPlugin.ToggleTuckBarSection(st.SeparatorX, 32, 0, true, true)
		c.MenuBarStatus.Set(c.menuBarPlugin.Status())
		c.syncTuckBarPanel(c.MenuBarStatus.Get())
		return
	}
	c.menuBarPlugin.ToggleAlwaysHiddenCollapsed()
	nextSt := c.menuBarPlugin.Status()
	c.MenuBarStatus.Set(nextSt)
	c.mu.Lock()
	mc := c.appCfg.MenuBar()
	mc.Collapsed = nextSt.Collapsed
	c.appCfg.SetMenuBar(mc)
	c.mu.Unlock()
	c.MenuBarConfig.Set(mc)
}

func (c *Controller) OpenTuckBar() {
	if c.menuBarPlugin == nil {
		return
	}
	st := c.menuBarPlugin.Status()
	c.menuBarPlugin.OpenTuckBar(st.SeparatorX, 32, 0)
	c.MenuBarStatus.Set(c.menuBarPlugin.Status())
	c.syncTuckBarPanel(c.MenuBarStatus.Get())
}

func (c *Controller) CloseTuckBar() {
	if c.menuBarPlugin == nil {
		return
	}
	c.menuBarPlugin.CloseTuckBar()
	c.MenuBarStatus.Set(c.menuBarPlugin.Status())
	c.syncTuckBarPanel(c.MenuBarStatus.Get())
}

func (c *Controller) ToggleTuckBar() {
	if c.menuBarPlugin == nil {
		return
	}
	st := c.menuBarPlugin.Status()
	// Reconcile stale Open state if the floating HideOnBlur panel is already hidden.
	c.mu.Lock()
	tbPanel := c.tuckBarPanel
	c.mu.Unlock()
	if st.TuckBar.Open && tbPanel != nil && !tbPanel.Visible() {
		c.menuBarPlugin.NotifyTuckBarHiddenByBlur()
	}
	c.menuBarPlugin.ToggleTuckBarSection(st.SeparatorX, 32, 0, false, true)
	c.MenuBarStatus.Set(c.menuBarPlugin.Status())
	c.syncTuckBarPanel(c.MenuBarStatus.Get())
}

// HandleMenuBarNativeEvent forwards a native menu bar event to the menu bar plugin.
func (c *Controller) HandleMenuBarNativeEvent(ev menubar.NativeEvent) {
	if c.menuBarPlugin == nil {
		return
	}
	c.menuBarPlugin.HandleNativeEvent(ev)
	c.MenuBarStatus.Set(c.menuBarPlugin.Status())
	c.syncTuckBarPanel(c.MenuBarStatus.Get())
}

// SetTuckBarBlurGuardForTests configures the blur-to-click debounce window in tests.
func (c *Controller) SetTuckBarBlurGuardForTests(d time.Duration) {
	if c.menuBarPlugin != nil {
		c.menuBarPlugin.SetTuckBarBlurGuardForTests(d)
	}
}

func (c *Controller) SetTuckBarShowAlwaysHidden(show bool) {
	if c.menuBarPlugin == nil {
		return
	}
	c.menuBarPlugin.SetTuckBarShowAlwaysHidden(show)
	c.MenuBarStatus.Set(c.menuBarPlugin.Status())
}

func (c *Controller) TriggerTuckBarItem(itemKey string) {
	if c.menuBarPlugin == nil {
		return
	}
	run := func() {
		err := c.menuBarPlugin.TriggerTuckBarItem(itemKey)
		if c.closed.Load() {
			return
		}
		apply := func() {
			if c.closed.Load() {
				return
			}
			c.MenuBarStatus.Set(c.menuBarPlugin.Status())
			if err != nil {
				c.BannerNotice.Set(err.Error())
				c.appendLog("悬浮栏调出失败：" + err.Error())
			} else {
				c.BannerNotice.Set("")
			}
		}
		if !c.opts.SkipTray {
			c.safePost(apply)
		} else {
			apply()
		}
	}
	if !c.opts.SkipTray {
		c.safeGo("tuckbar-trigger", run)
		return
	}
	run()
}

func (c *Controller) RefreshLiveMenuBar() {
	if c.menuBarPlugin == nil {
		return
	}
	if !c.opts.SkipTray && c.opts.MenuBarBackend == nil {
		c.safeGo("menubar-refresh", func() {
			c.menuBarPlugin.RefreshLiveItems()
			c.safePost(func() {
				c.MenuBarStatus.Set(c.menuBarPlugin.Status())
			})
		})
		return
	}
	c.menuBarPlugin.RefreshLiveItems()
	c.MenuBarStatus.Set(c.menuBarPlugin.Status())
}

func (c *Controller) SetMenuBarUIDragActive(active bool) {
	if c.menuBarPlugin == nil {
		return
	}
	c.menuBarPlugin.SetUIDragActive(active)
}

func (c *Controller) IsMenuBarMoveInFlight() bool {
	if c.menuBarPlugin == nil {
		return false
	}
	return c.menuBarPlugin.IsMoveInFlight()
}

// DismissBannerNotice closes the top notice banner and clears any lingering menu bar error/note.
func (c *Controller) DismissBannerNotice() {
	c.BannerNotice.Set("")
	if c.menuBarPlugin != nil {
		c.menuBarPlugin.ClearError()
		c.MenuBarStatus.Set(c.menuBarPlugin.Status())
	}
}

func (c *Controller) ExecuteMenuBarMoveIntent(intent menubar.MoveIntent) {
	if c.menuBarPlugin == nil {
		return
	}
	if !c.opts.SkipTray && c.opts.MenuBarBackend == nil {
		if c.menuBarPlugin.IsMoveInFlight() {
			return
		}
		c.safeGo("menubar-move", func() {
			note, err := c.menuBarPlugin.ExecuteMoveIntent(intent)
			c.safePost(func() {
				c.MenuBarStatus.Set(c.menuBarPlugin.Status())
				if err != nil {
					c.BannerNotice.Set(err.Error())
					c.appendLog("顶栏移动未生效：" + err.Error())
					return
				}
				c.BannerNotice.Set("")
				if note != "" {
					c.appendLog(note)
				}
			})
		})
		return
	}

	note, err := c.menuBarPlugin.ExecuteMoveIntent(intent)
	c.MenuBarStatus.Set(c.menuBarPlugin.Status())
	if err != nil {
		c.BannerNotice.Set(err.Error())
		return
	}
	c.BannerNotice.Set("")
	if note != "" {
		c.appendLog(note)
	}
}

func (c *Controller) MoveLiveMenuBarItem(itemID string, toHidden bool) {
	sec := menubar.SectionVisible
	if toHidden {
		sec = menubar.SectionHidden
	}
	c.ExecuteMenuBarMoveIntent(menubar.MoveIntent{
		ItemKey:       itemID,
		TargetSection: sec,
		Source:        "click",
	})
}

// MenuBarHiddenCount strictly counts REAL discovered items (never fabricates fake sample counts).
func (c *Controller) MenuBarHiddenCount() int {
	return len(c.MenuBarStatus.Get().HiddenLiveItems())
}

// MenuBarVisibleCount strictly counts REAL discovered items (never fabricates fake sample counts).
func (c *Controller) MenuBarVisibleCount() int {
	return len(c.MenuBarStatus.Get().VisibleLiveItems())
}

// MenuBarAlwaysHiddenCount strictly counts REAL discovered items in the 3rd zone.
func (c *Controller) MenuBarAlwaysHiddenCount() int {
	return len(c.MenuBarStatus.Get().AlwaysHiddenLiveItems())
}

func (c *Controller) MoveMenuBarItem(name string, toHidden bool) {
	c.mu.Lock()
	mc := menubar.MoveItemBetweenZones(c.appCfg.MenuBar(), name, toHidden)
	c.appCfg.SetMenuBar(mc)
	cfgCopy := c.appCfg.Clone()
	c.mu.Unlock()
	zone := "常显区"
	if toHidden {
		zone = "隐藏区"
	}
	c.commitPluginConfig(brand.MenuBarPluginID, cfgCopy, fmt.Sprintf("已将「%s」移至%s", name, zone))
}

func (c *Controller) SetMenuBarExpandMode(mode string) {
	c.mu.Lock()
	mc := c.appCfg.MenuBar()
	mc.ExpandMode = mode
	c.appCfg.SetMenuBar(mc)
	cfgCopy := c.appCfg.Clone()
	c.mu.Unlock()
	label := "独立悬浮栏 (Tuck Bar)"
	if mode == "inline" {
		label = "原栏展开"
	}
	c.commitPluginConfig(brand.MenuBarPluginID, cfgCopy, "顶栏展开形态已切换为"+label)
}

func (c *Controller) SetMenuBarAlwaysHiddenEnabled(enabled bool) {
	c.mu.Lock()
	mc := c.appCfg.MenuBar()
	mc.AlwaysHiddenEnabled = enabled
	c.appCfg.SetMenuBar(mc)
	cfgCopy := c.appCfg.Clone()
	c.mu.Unlock()
	c.commitPluginConfig(brand.MenuBarPluginID, cfgCopy, "始终隐藏第三分区已"+boolText(enabled, "开启", "关闭"))
}

func (c *Controller) SetMenuBarExpandTrigger(trigger string) {
	c.mu.Lock()
	mc := c.appCfg.MenuBar()
	mc.ExpandTrigger = trigger
	c.appCfg.SetMenuBar(mc)
	cfgCopy := c.appCfg.Clone()
	c.mu.Unlock()
	c.commitPluginConfig(brand.MenuBarPluginID, cfgCopy, "已更新顶栏展开触发方式")
}

func (c *Controller) SetMenuBarAutoCollapse(enabled bool, sec int) {
	c.mu.Lock()
	mc := c.appCfg.MenuBar()
	mc.AutoCollapse = enabled
	if sec > 0 {
		mc.AutoCollapseSec = sec
	}
	c.appCfg.SetMenuBar(mc)
	cfgCopy := c.appCfg.Clone()
	c.mu.Unlock()
	c.commitPluginConfig(brand.MenuBarPluginID, cfgCopy, "已更新顶栏自动收起策略")
}

func (c *Controller) SetMenuBarSeparatorStyle(style string) {
	c.mu.Lock()
	mc := c.appCfg.MenuBar()
	mc.SeparatorStyle = style
	c.appCfg.SetMenuBar(mc)
	cfgCopy := c.appCfg.Clone()
	c.mu.Unlock()
	c.commitPluginConfig(brand.MenuBarPluginID, cfgCopy, "已更新顶栏分隔符样式")
}

// =========================================================================
// P0 App-Level Preferences (LaunchHidden, ShowTrayTitle, RescueHotkey, SMAppService)
// =========================================================================

func (c *Controller) SetLaunchHidden(hidden bool) {
	c.mu.Lock()
	c.appCfg.LaunchHidden = hidden
	cfgCopy := c.appCfg.Clone()
	c.mu.Unlock()
	c.LaunchHidden.Set(hidden)
	c.scheduleSaveConfig(cfgCopy)
	c.appendLog("启动时隐藏主窗口已" + boolText(hidden, "开启", "关闭"))
}

func (c *Controller) SetShowTrayTitle(show bool) {
	c.mu.Lock()
	c.appCfg.ShowTrayTitle = show
	cfgCopy := c.appCfg.Clone()
	c.mu.Unlock()
	c.ShowTrayTitle.Set(show)
	c.scheduleSaveConfig(cfgCopy)
	c.appendLog("顶栏显示 Tuck 名称已" + boolText(show, "开启", "关闭"))
}

func (c *Controller) SetRescueHotkey(hotkey string) {
	hk := config.NormalizeHotkey(hotkey)
	if hk == "" {
		hk = brand.DefaultRescueHotkey
	}
	c.mu.Lock()
	c.appCfg.RescueHotkey = hk
	cfgCopy := c.appCfg.Clone()
	c.mu.Unlock()
	c.RescueHotkey.Set(hk)
	c.rebindRescueHotkey(hk)
	c.scheduleSaveConfig(cfgCopy)
	c.appendLog("主窗救援热键已更新并生效：" + formatHotkeyDisplay(hk))
}

func (c *Controller) SetLaunchAtLogin(on bool) {
	if c.opts.SkipTray || c.scope == nil {
		c.LaunchAtLogin.Set(on)
		return
	}
	desktop.SetLaunchAtLogin(c.scope, on)
	desktop.LaunchAtLogin(c.scope, func(actual bool) {
		c.safePost(func() {
			c.LaunchAtLogin.Set(actual)
		})
	})
	c.appendLog("登录时自动启动（SMAppService）已请求" + boolText(on, "开启", "关闭"))
}

// =========================================================================
// KeepAwake Actions (including QA Fix #1: LidClosePolicy + strict release)
// =========================================================================

func (c *Controller) ToggleKeepAwake(enable bool) {
	if enable {
		dur := c.KeepAwakeConfig.Get().DefaultDurationMin
		c.StartKeepAwakeDuration(dur)
		return
	}
	c.StopKeepAwake()
}

func (c *Controller) syncKeepAwakeManagerRecord(cfgCopy config.AppConfig) {
	if c.manager == nil {
		return
	}
	if rec, ok := cfgCopy.Plugins[brand.KeepAwakePluginID]; ok {
		c.manager.SyncAppliedRecord(brand.KeepAwakePluginID, rec)
	}
}

func (c *Controller) StartKeepAwakeDuration(minutes int) {
	c.mu.Lock()
	kc := c.appCfg.KeepAwake()
	kc.Enabled = true
	kc.DefaultDurationMin = minutes
	c.appCfg.SetKeepAwake(kc)
	cfgCopy := c.appCfg.Clone()
	c.mu.Unlock()

	if c.keepAwakePlugin != nil {
		raw, _ := json.Marshal(kc)
		_ = c.keepAwakePlugin.ApplyConfig(raw)
		if err := c.keepAwakePlugin.StartDuration(minutes); err != nil {
			c.BannerNotice.Set("开启防休眠失败：" + err.Error())
		} else {
			c.BannerNotice.Set("")
		}
		st := c.keepAwakePlugin.Status()
		c.KeepAwakeStatus.Set(st)
		if !st.Active {
			kc.Enabled = false
			c.mu.Lock()
			c.appCfg.SetKeepAwake(kc)
			cfgCopy = c.appCfg.Clone()
			c.mu.Unlock()
		}
	}
	c.syncKeepAwakeManagerRecord(cfgCopy)
	c.KeepAwakeConfig.Set(kc)
	c.saveConfigSync(cfgCopy)
	c.appendLog(fmt.Sprintf("已开启防休眠（%s）", keepAwakeDurationLabel(minutes)))
}

func (c *Controller) AddKeepAwakeMinutes(minutes int) {
	if c.keepAwakePlugin == nil {
		return
	}
	c.keepAwakePlugin.AddMinutes(minutes)
	c.KeepAwakeStatus.Set(c.keepAwakePlugin.Status())
	c.appendLog(fmt.Sprintf("防休眠已延长 %d 分钟", minutes))
}

func (c *Controller) StopKeepAwake() {
	if c.keepAwakePlugin != nil {
		c.keepAwakePlugin.Stop("已停止防休眠并释放电源断言")
		c.KeepAwakeStatus.Set(c.keepAwakePlugin.Status())
	}
	c.mu.Lock()
	kc := c.appCfg.KeepAwake()
	kc.Enabled = false
	c.appCfg.SetKeepAwake(kc)
	cfgCopy := c.appCfg.Clone()
	c.mu.Unlock()

	c.syncKeepAwakeManagerRecord(cfgCopy)
	c.KeepAwakeConfig.Set(kc)
	c.saveConfigSync(cfgCopy)
	c.appendLog("已停止防休眠并释放 IOKit 电源断言")
}

func (c *Controller) UpdateKeepAwakeConfig(mutate func(*config.KeepAwakeConfig), note string) {
	if mutate == nil {
		return
	}
	c.mu.Lock()
	kc := c.appCfg.KeepAwake()
	mutate(&kc)
	kc.Normalize()
	c.appCfg.SetKeepAwake(kc)
	cfgCopy := c.appCfg.Clone()
	c.mu.Unlock()

	c.KeepAwakeConfig.Set(kc)
	if c.keepAwakePlugin != nil {
		raw, _ := json.Marshal(kc)
		_ = c.keepAwakePlugin.ApplyConfig(raw)
		c.KeepAwakeStatus.Set(c.keepAwakePlugin.Status())
	}
	c.syncKeepAwakeManagerRecord(cfgCopy)
	c.saveConfigSync(cfgCopy)
	c.appendLog(note)
}

func keepAwakeDurationLabel(min int) string {
	switch min {
	case 0:
		return "直到手动关闭 ∞"
	case 15:
		return "15 分钟"
	case 30:
		return "30 分钟"
	case 60:
		return "1 小时"
	case 120:
		return "2 小时"
	case 300:
		return "5 小时"
	default:
		return fmt.Sprintf("%d 分钟", min)
	}
}

// =========================================================================
// Capture & Pin Actions
// =========================================================================

func (c *Controller) ToggleCaptureEnabled(enabled bool) {
	c.mu.Lock()
	cc := c.appCfg.Capture()
	cc.Enabled = enabled
	c.appCfg.SetCapture(cc)
	cfgCopy := c.appCfg.Clone()
	c.mu.Unlock()
	c.commitConfig(cfgCopy, "轻量截图与贴图已"+boolText(enabled, "启用", "停用"))
}

func (c *Controller) UpdateCaptureConfig(mutate func(*config.CaptureConfig), note string) {
	if mutate == nil {
		return
	}
	c.mu.Lock()
	prevCC := c.appCfg.Capture()
	cc := prevCC
	mutate(&cc)
	cc.Normalize()
	c.appCfg.SetCapture(cc)
	cfgCopy := c.appCfg.Clone()
	c.mu.Unlock()
	if prevCC.RegionHotkey != cc.RegionHotkey || prevCC.PinHotkey != cc.PinHotkey || prevCC.TogglePinsHotkey != cc.TogglePinsHotkey {
		c.rebindCaptureHotkeys(cc)
	}
	c.commitConfig(cfgCopy, note)
}

func (c *Controller) ToggleAllPins() {
	if c.capturePlugin == nil {
		return
	}
	c.capturePlugin.ToggleAllPinsVisibility()
	st := c.capturePlugin.Status()
	c.CaptureStatus.Set(st)
	c.syncPinWindows(st)
}

func (c *Controller) RemovePin(id string) {
	if c.capturePlugin == nil {
		return
	}
	c.capturePlugin.RemovePin(id)
}

func (c *Controller) TogglePinVisible(id string) {
	if c.capturePlugin == nil {
		return
	}
	c.capturePlugin.TogglePinVisible(id)
}

func (c *Controller) CopyPin(id string) {
	if c.capturePlugin == nil {
		return
	}
	if err := c.capturePlugin.CopyPinByID(id); err != nil {
		c.BannerNotice.Set("复制贴图失败：" + err.Error())
		return
	}
	c.BannerNotice.Set("")
}

func (c *Controller) AdjustPinScale(id string, delta int) {
	if c.capturePlugin == nil {
		return
	}
	c.capturePlugin.AdjustPinScale(id, delta)
}

func (c *Controller) CyclePinOpacity(id string) {
	if c.capturePlugin == nil {
		return
	}
	c.capturePlugin.CyclePinOpacity(id, 0)
}

func (c *Controller) RevealScreenshotsDir() {
	dir := c.CaptureConfig.Get().SaveDir
	_ = os.MkdirAll(dir, 0o755)
	_ = exec.Command("open", dir).Start()
}

// OpenSamplePin creates a real floating desktop Pin window with a crisp Tuck preview image.
func (c *Controller) OpenSamplePin(title string) {
	if c.capturePlugin == nil {
		return
	}
	img := capture.GeneratePreviewCanvas(420, 236, c.IsDark.Get())
	if _, err := c.capturePlugin.AddPin(title, img); err != nil {
		c.BannerNotice.Set("创建贴图失败：" + err.Error())
	}
}

// PinImage creates a real floating Pin from any captured/annotated image.
func (c *Controller) PinImage(title string, img image.Image) {
	if c.capturePlugin == nil {
		return
	}
	if _, err := c.capturePlugin.AddPin(title, img); err != nil {
		c.BannerNotice.Set("置顶贴图失败：" + err.Error())
	}
}

// =========================================================================
// External Plugin Hub Actions
// =========================================================================

func (c *Controller) OpenUserPluginsDir() {
	dir := brand.UserPluginsDir()
	_ = os.MkdirAll(dir, 0o755)
	_ = exec.Command("open", dir).Start()
}

func (c *Controller) RescanExternalPlugins() {
	if c.manager == nil {
		return
	}
	c.mu.Lock()
	cfgCopy := c.appCfg.Clone()
	c.mu.Unlock()
	added, err := c.manager.RescanExternal(context.Background(), cfgCopy)
	if err != nil {
		c.BannerNotice.Set("扫描插件目录失败：" + err.Error())
		return
	}
	c.refreshPlugins()
	if added > 0 {
		c.appendLog(fmt.Sprintf("热发现并载入 %d 个外部原生插件", added))
	} else {
		c.appendLog("已扫描 ~/.config/tuck/plugins/，暂无新增 .dylib 插件")
	}
}

// =========================================================================
// SideChord & Shared Controller Helpers (100% preserved v2 behavior)
// =========================================================================

func (c *Controller) Active3DMask() int {
	if c.ActivePage.Get() != PageSideChord {
		return 0
	}
	if tm := c.TrialMask.Get(); tm != 0 {
		return tm
	}
	return GroupMask(c.ExpandedGroup.Get())
}

func (c *Controller) PrimaryDevice() (HIDDevice, bool) {
	devs := c.Devices.Get()
	if len(devs) == 0 {
		return HIDDevice{}, false
	}
	return devs[0], true
}

// SetActiveTab switches the right-side mouse workspace between Side-Buttons and Mouse DPI.
func (c *Controller) SetActiveTab(tab WorkspaceTab) {
	if tab != TabMouseDPI {
		tab = TabSideChord
	}
	c.ShowPluginHub.Set(false)
	c.ShowSettings.Set(false)
	if tab == TabMouseDPI {
		c.ExpandedGroup.Set(GroupNone)
		c.HoverMask.Set(0)
		c.ActivePage.Set(PageMouseDPI)
	} else {
		c.ActivePage.Set(PageSideChord)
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
	c.safeGo("dpi-refresh", func() {
		posted := false
		defer func() {
			if !posted {
				c.safePost(func() { c.DPIBusy.Set(false) })
			}
		}()
		out, err := func() ([]byte, error) {
			c.dpiOpMu.Lock()
			defer c.dpiOpMu.Unlock()
			return c.invokeMouseDPI("list_devices", nil)
		}()
		posted = true
		c.safePost(func() {
			c.applyDPIListResult(out, err, true)
		})
	})
}

// RefreshDPIDevicesSync synchronously refreshes HID++ 2.0 devices (used in deterministic tests).
func (c *Controller) RefreshDPIDevicesSync() {
	c.dpiOpMu.Lock()
	out, err := c.invokeMouseDPI("list_devices", nil)
	c.dpiOpMu.Unlock()
	c.applyDPIListResult(out, err, true)
}

func (c *Controller) applyDPIListResult(out []byte, err error, allowStartupAutoApply bool) {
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
	c.applyDPIListResponse(resp, allowStartupAutoApply)
}

func (c *Controller) applyDPIListResponse(resp DPIListResponse, allowStartupAutoApply bool) {
	if resp.AppIdentity.BundleID != "" || resp.AppIdentity.BundleName != "" || resp.AppIdentity.BundlePath != "" {
		c.DPIAppIdentity.Set(resp.AppIdentity)
	}
	c.DPIDevices.Set(resp.Devices)

	if resp.PermissionDenied {
		if len(resp.Devices) > 0 {
			c.SelectedDPIKey.Set(resp.Devices[0].DeviceKey)
		} else {
			c.SelectedDPIKey.Set("")
		}
		c.applyDPIPermissionDenied(resp.IOReturnHex, resp.AppIdentity, resp.Error)
		return
	}

	c.DPIPermissionDenied.Set(false)
	c.DPIPermissionIOReturn.Set("")

	if len(resp.Devices) == 0 {
		c.SelectedDPIKey.Set("")
		c.DPIErrorNote.Set(resp.Error)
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
		if c.DPIConfig.Get().AutoRestoreOnReconnect {
			if saved, ok := c.SavedTargetDPI(chosen); ok {
				c.DPIStatusNote.Set(fmt.Sprintf("已通过 HID++ 2.0 直连读取硬件档位 · 已开启重连自动恢复（目标 %d DPI）", saved))
			} else {
				c.DPIStatusNote.Set("已通过 HID++ 2.0 直连读取硬件档位，写入后将自动记录并在重连时恢复。")
			}
		} else {
			c.DPIStatusNote.Set("已通过 HID++ 2.0 直连读取硬件档位，无需安装 Logi Options+。")
		}
		c.appendLog(fmt.Sprintf("已读取 %s 硬件 DPI：%d", chosen.Product, chosen.CurrentDPI))
	} else {
		c.DPIErrorNote.Set(chosen.Error)
		c.DPIStatusNote.Set("设备已连接，但当前未返回可调 DPI 信息（可轻移鼠标唤醒后重试）。")
	}

	if !allowStartupAutoApply {
		return
	}

	// Startup auto-apply (only acts when user has explicitly persisted target DPIs).
	c.mu.Lock()
	md := c.appCfg.MouseDPI()
	shouldAuto := !c.autoApplied && md.AutoApplyOnLaunch && len(md.PreferredDPI) > 0
	if !c.autoApplied {
		c.autoApplied = true
	}
	needLaunchRestore := false
	if shouldAuto {
		for _, d := range resp.Devices {
			pref, ok := md.PreferredDPIFor(d.DeviceKey, d.ModelKey)
			if !ok {
				continue
			}
			if !d.HIDPPSupported || SnapDPIFor(d, pref) != d.CurrentDPI {
				needLaunchRestore = true
				break
			}
		}
	}
	c.mu.Unlock()

	if needLaunchRestore {
		c.TriggerDPIAutoRestore("launch", "")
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
	// Cancel any pending background auto-restore so manual user choice always wins.
	c.dpiRestoreGen.Add(1)
	c.DPIBusy.Set(true)
	c.DPIErrorNote.Set("")
	c.DPIStatusNote.Set(fmt.Sprintf("正在写入 %d DPI 并回读硬件校验…", dpi))

	payload, _ := json.Marshal(map[string]any{
		"device_key": deviceKey,
		"dpi":        dpi,
	})
	c.safeGo("dpi-apply", func() {
		posted := false
		defer func() {
			if !posted {
				c.safePost(func() { c.DPIBusy.Set(false) })
			}
		}()
		out, err := func() ([]byte, error) {
			c.dpiOpMu.Lock()
			defer c.dpiOpMu.Unlock()
			return c.invokeMouseDPI("set_dpi", payload)
		}()
		posted = true
		c.safePost(func() {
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
			if resp.PermissionDenied {
				c.applyDPIPermissionDenied(resp.IOReturnHex, resp.AppIdentity, resp.Error)
				return
			}
			if !resp.OK || !resp.ReadbackVerified {
				errText := resp.Error
				if errText == "" {
					errText = "硬件回读校验未通过，未保存本次目标档位"
				}
				c.DPIErrorNote.Set(errText)
				c.DPIStatusNote.Set("写入未通过硬件回读确认，请轻移鼠标唤醒后重试。")
				c.appendLog("写入鼠标 DPI 校验失败：" + errText)
				return
			}
			c.DPIPermissionDenied.Set(false)
			c.DPIPermissionIOReturn.Set("")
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
				c.appendLog(fmt.Sprintf("已设置 %s 硬件 DPI：%d → %d（回读确认）", resp.Device.Product, resp.PreviousDPI, resp.AppliedDPI))

				if persist {
					c.mu.Lock()
					md := c.appCfg.MouseDPI()
					md.SetPreferredDPI(resp.Device.DeviceKey, resp.Device.ModelKey, resp.AppliedDPI)
					c.appCfg.SetMouseDPI(md)
					cfgCopy := c.appCfg.Clone()
					c.mu.Unlock()
					c.commitConfig(cfgCopy, fmt.Sprintf("已保存 %s 目标档位 %d DPI", resp.Device.Product, resp.AppliedDPI))
				}
			}
		})
	})
}

// ToggleDPIAutoApply updates whether Tuck reapplies saved DPI preferences on startup.
func (c *Controller) ToggleDPIAutoApply(enable bool) {
	if !enable {
		c.dpiRestoreGen.Add(1)
	}
	c.mu.Lock()
	md := c.appCfg.MouseDPI()
	md.AutoApplyOnLaunch = enable
	c.appCfg.SetMouseDPI(md)
	cfgCopy := c.appCfg.Clone()
	c.mu.Unlock()

	c.commitConfig(cfgCopy, fmt.Sprintf("启动自动恢复 DPI 已%s", boolText(enable, "开启", "关闭")))
}

// ToggleDPIAutoRestore updates whether Tuck automatically replays saved DPI on Bluetooth/HID reconnect & wake.
func (c *Controller) ToggleDPIAutoRestore(enable bool) {
	if !enable {
		c.dpiRestoreGen.Add(1)
	}
	c.mu.Lock()
	md := c.appCfg.MouseDPI()
	md.AutoRestoreOnReconnect = enable
	c.appCfg.SetMouseDPI(md)
	cfgCopy := c.appCfg.Clone()
	c.mu.Unlock()

	c.commitConfig(cfgCopy, fmt.Sprintf("蓝牙重连与唤醒自动恢复 DPI 已%s", boolText(enable, "开启", "关闭")))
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

func (c *Controller) ToggleAppearance() {
	if c.IsDark.Get() {
		c.SetAppearance(core.AppearanceLight)
	} else {
		c.SetAppearance(core.AppearanceDark)
	}
}

func (c *Controller) ToggleExpandGroup(g GroupID) {
	if c.ExpandedGroup.Get() == g {
		c.ExpandedGroup.Set(GroupNone)
		return
	}
	c.ExpandGroup(g)
}

func (c *Controller) ExpandGroup(g GroupID) {
	if g == GroupNone {
		c.ExpandedGroup.Set(GroupNone)
		return
	}
	c.ActiveTab.Set(TabSideChord)
	c.ShowSettings.Set(false)
	c.ShowPluginHub.Set(false)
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

func (c *Controller) CancelEdit() {
	c.ExpandedGroup.Set(GroupNone)
}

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
	cfgCopy := c.appCfg.Clone()
	c.mu.Unlock()

	c.commitConfig(cfgCopy, fmt.Sprintf("已保存%s设置", GroupTitle(g)))
	c.ExpandedGroup.Set(GroupNone)
}

func (c *Controller) Manager() *plugin.Manager {
	return c.manager
}

func (c *Controller) refreshPlugins() {
	if c.manager == nil {
		return
	}
	c.Plugins.Set(c.manager.Snapshots())
}

func (c *Controller) appendLog(line string) {
	stamp := time.Now().Format("15:04:05")
	entry := fmt.Sprintf("[%s] %s", stamp, line)
	c.ActivityLog.Update(func(prev []string) []string {
		next := make([]string, 0, min(len(prev)+1, 60))
		next = append(next, entry)
		for i := 0; i < len(prev) && len(next) < 60; i++ {
			next = append(next, prev[i])
		}
		return next
	})
}

func (c *Controller) probeScreenCapture() bool {
	if c.opts.ScreenCaptureProbe != nil {
		return c.opts.ScreenCaptureProbe()
	}
	if c.opts.SkipTray {
		if c.menuBarPlugin != nil {
			st := c.menuBarPlugin.Status()
			if len(st.LiveItems) > 0 || st.SeparatorFound || st.ConflictDetected {
				return st.ScreenCaptureAccess
			}
		}
		return true
	}
	return capture.HasScreenCapturePermission()
}

func (c *Controller) syncPermissionWatchState() {
	missing := c.Accessibility.Get() != core.PermissionGranted ||
		c.InputMonitoring.Get() != core.PermissionGranted ||
		!c.ScreenCapture.Get() ||
		c.DPIPermissionDenied.Get()
	prev := c.permMissing.Swap(missing)
	if prev != missing && c.permWatchWake != nil {
		select {
		case c.permWatchWake <- struct{}{}:
		default:
		}
	}
}

// PermissionWatchActive reports whether the background permission poller is currently armed.
func (c *Controller) PermissionWatchActive() bool {
	return c.permMissing.Load()
}

func (c *Controller) handleAccessibilityStatus(st core.PermissionStatus) {
	prev := c.Accessibility.Get()
	c.Accessibility.Set(st)
	mbNeedsRecovery := c.menuBarPlugin != nil && !c.menuBarPlugin.Status().AccessibilityTrusted
	if st == core.PermissionGranted && (prev != core.PermissionGranted || mbNeedsRecovery) {
		if prev != core.PermissionUnknown || mbNeedsRecovery {
			c.appendLog("检测到辅助功能权限已生效，正在自动对账顶栏隐藏区与外设状态")
		}
		if c.menuBarPlugin != nil {
			c.menuBarPlugin.NotifyAccessibilityGranted()
		}
		c.RefreshSideChordStatus()
	}
	c.syncPermissionWatchState()
}

func (c *Controller) handleInputMonitoringStatus(st core.PermissionStatus) {
	prev := c.InputMonitoring.Get()
	c.InputMonitoring.Set(st)
	if c.opts.DemoDPIState != "" {
		c.syncPermissionWatchState()
		return
	}
	if st == core.PermissionGranted && (prev != core.PermissionGranted || c.DPIPermissionDenied.Get()) {
		if prev != core.PermissionUnknown || c.DPIPermissionDenied.Get() {
			c.appendLog("检测到输入监控权限已生效，正在自动重连罗技鼠标并恢复目标 DPI")
			c.mu.Lock()
			c.autoApplied = false
			c.mu.Unlock()
			c.TriggerDPIAutoRestore("permission_granted", "")
		}
	}
	c.syncPermissionWatchState()
}

func (c *Controller) handleScreenCaptureStatus(granted bool) {
	prev := c.ScreenCapture.Get()
	c.ScreenCapture.Set(granted)
	mbNeedsRecovery := c.menuBarPlugin != nil && !c.menuBarPlugin.Status().ScreenCaptureAccess
	capNeedsRecovery := c.capturePlugin != nil && !c.capturePlugin.Status().ScreenCaptureAccess
	if c.capturePlugin != nil {
		c.capturePlugin.SetScreenCaptureAccess(granted)
	}
	if granted && (!prev || mbNeedsRecovery || capNeedsRecovery) {
		if !prev {
			c.appendLog("检测到屏幕录制权限已生效，正在自动刷新截图与 2x 顶栏图标")
		}
		if c.capturePlugin != nil {
			c.CaptureStatus.Set(c.capturePlugin.Status())
		}
		if c.menuBarPlugin != nil {
			c.menuBarPlugin.NotifyScreenCaptureGranted()
		}
	} else if !granted && prev {
		if c.capturePlugin != nil {
			c.CaptureStatus.Set(c.capturePlugin.Status())
		}
	}
	c.syncPermissionWatchState()
}

func (c *Controller) RefreshPermissions() {
	if c.opts.PermissionProbe != nil {
		if st, ok := c.opts.PermissionProbe(core.PermissionAccessibility); ok {
			c.handleAccessibilityStatus(st)
		}
		if st, ok := c.opts.PermissionProbe(core.PermissionInputMonitoring); ok {
			c.handleInputMonitoringStatus(st)
		}
	} else if c.scope != nil {
		c.scope.PermissionStatus(core.PermissionAccessibility, func(st core.PermissionStatus) {
			if c.closed.Load() {
				return
			}
			c.handleAccessibilityStatus(st)
		})
		c.scope.PermissionStatus(core.PermissionInputMonitoring, func(st core.PermissionStatus) {
			if c.closed.Load() {
				return
			}
			c.handleInputMonitoringStatus(st)
		})
	}
	c.handleScreenCaptureStatus(c.probeScreenCapture())
}

func (c *Controller) StartAccessibilityGuide() {
	c.RequestAndGuidePermission(core.PermissionAccessibility)
}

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

func (c *Controller) RefreshSideChordStatus() {
	if c.manager == nil {
		return
	}
	out, err := c.manager.Invoke(brand.SideChordPluginID, "get_status", nil)
	if err != nil {
		return
	}
	var st SideChordStatus
	if err := json.Unmarshal(out, &st); err == nil {
		c.SideStatus.Set(st)
	}
}

func (c *Controller) ProbeDevices() {
	if c.manager == nil {
		return
	}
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

func (c *Controller) ToggleSideChordEnabled(enabled bool) {
	c.mu.Lock()
	sc := c.appCfg.SideChord()
	sc.Enabled = enabled
	sc.LiveCapture = false
	c.appCfg.SetSideChord(sc)
	cfgCopy := c.appCfg.Clone()
	c.mu.Unlock()

	c.commitConfig(cfgCopy, fmt.Sprintf("鼠标侧键已%s", boolText(enabled, "启用（仅预览）", "停用")))
}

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
	cfgCopy := c.appCfg.Clone()
	c.mu.Unlock()

	msg := "已切换至仅预览模式"
	if enable {
		msg = "已请求接管鼠标侧键"
	}
	c.commitConfig(cfgCopy, msg)
}

func (c *Controller) ResetAllDefaults() {
	c.mu.Lock()
	cur := c.appCfg.SideChord()
	def := config.DefaultSideChordConfig()
	def.Enabled = cur.Enabled
	def.LiveCapture = cur.LiveCapture
	c.appCfg.SetSideChord(def)
	cfgCopy := c.appCfg.Clone()
	c.mu.Unlock()

	c.commitConfig(cfgCopy, "已恢复全部默认按键设置")
}

func (c *Controller) ReloadConfigFromDisk() {
	cfg, err := config.EnsureAndLoad(c.opts.ConfigPath)
	if err != nil {
		c.ConfigReloadNote.Set("读取配置文件失败：" + err.Error())
		return
	}
	c.onExternalConfigReload(cfg)
}

func (c *Controller) onExternalConfigReload(cfg config.AppConfig) {
	cfg = cfg.Clone()
	sc := cfg.SideChord()
	md := cfg.MouseDPI()
	if c.opts.ConflictStatus.Detected {
		sc.LiveCapture = false
		cfg.SetSideChord(sc)
	}
	c.mu.Lock()
	prevRescue := c.appCfg.RescueHotkey
	prevCC := c.appCfg.Capture()
	c.appCfg = cfg.Clone()
	// External config reload supersedes any older queued or in-flight debounced save.
	c.saveSeq++
	if c.saveTimer != nil {
		c.saveTimer.Stop()
		c.saveTimer = nil
	}
	c.pendingSaveCfg = nil
	c.pendingSaveSeq = 0
	c.mu.Unlock()

	c.LaunchHidden.Set(cfg.LaunchHidden)
	c.ShowTrayTitle.Set(cfg.ShowTrayTitle)
	c.RescueHotkey.Set(cfg.RescueHotkey)
	nextCC := cfg.Capture()
	c.MenuBarConfig.Set(cfg.MenuBar())
	c.CaptureConfig.Set(nextCC)
	c.KeepAwakeConfig.Set(cfg.KeepAwake())
	c.SideConfig.Set(sc)
	c.DPIConfig.Set(md)
	if cfg.RescueHotkey != prevRescue {
		c.rebindRescueHotkey(cfg.RescueHotkey)
	}
	if prevCC.RegionHotkey != nextCC.RegionHotkey || prevCC.PinHotkey != nextCC.PinHotkey || prevCC.TogglePinsHotkey != nextCC.TogglePinsHotkey {
		c.rebindCaptureHotkeys(nextCC)
	}
	if g := c.ExpandedGroup.Get(); g != GroupNone {
		c.ExpandGroup(g)
	}
	if c.manager != nil {
		if err := c.manager.ApplyAppConfig(cfg); err != nil {
			c.BannerNotice.Set("热重载提示：" + err.Error())
		} else {
			c.BannerNotice.Set("")
		}
	}
	c.hydrateInstalledStorePlugins(cfg)
	c.RefreshAllPluginStatuses()
	c.ConfigReloadNote.Set(fmt.Sprintf("已自动载入最新配置（%s）", time.Now().Format("15:04:05")))
	c.appendLog("检测到配置文件变更，已自动热更新")
}

func (c *Controller) persistConfigAtomicIf(cfg config.AppConfig, shouldCommit func() bool) error {
	if c.opts.SaveConfigFunc != nil {
		if shouldCommit != nil && !shouldCommit() {
			return config.ErrSaveSuperseded
		}
		err := c.opts.SaveConfigFunc(c.opts.ConfigPath, cfg)
		if err == nil && c.watcher != nil && (shouldCommit == nil || shouldCommit()) {
			c.watcher.MarkSaved(cfg)
		}
		return err
	}
	return config.SaveAtomicAndMarkIf(c.opts.ConfigPath, cfg, c.watcher, shouldCommit)
}

// saveConfigSync cancels any pending debounced snapshot, invalidates older in-flight timer
// writes via monotonic saveSeq, and atomically persists + marks cfg under saveMu.
func (c *Controller) saveConfigSync(cfg config.AppConfig) {
	cfgSnap := cfg.Clone()
	c.mu.Lock()
	c.saveSeq++
	mySeq := c.saveSeq
	if c.saveTimer != nil {
		c.saveTimer.Stop()
		c.saveTimer = nil
	}
	c.pendingSaveCfg = nil
	c.pendingSaveSeq = 0
	c.mu.Unlock()

	c.saveMu.Lock()
	defer c.saveMu.Unlock()
	shouldCommit := func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		return mySeq == c.saveSeq && mySeq > c.lastWrittenSeq
	}
	if !shouldCommit() {
		return
	}
	if err := c.persistConfigAtomicIf(cfgSnap, shouldCommit); err == nil {
		c.mu.Lock()
		if mySeq > c.lastWrittenSeq {
			c.lastWrittenSeq = mySeq
		}
		c.mu.Unlock()
	}
}

func (c *Controller) scheduleSaveConfig(cfg config.AppConfig) {
	cfgSnap := cfg.Clone()
	useDebounce := !c.opts.SkipTray || c.opts.EnableSaveDebounce || c.opts.SaveDebounce > 0
	if !useDebounce {
		c.saveConfigSync(cfgSnap)
		return
	}
	delay := 220 * time.Millisecond
	if c.opts.SaveDebounce > 0 {
		delay = c.opts.SaveDebounce
	}
	c.mu.Lock()
	if c.closed.Load() {
		c.mu.Unlock()
		return
	}
	c.saveSeq++
	mySeq := c.saveSeq
	c.pendingSaveCfg = &cfgSnap
	c.pendingSaveSeq = mySeq
	if c.saveTimer != nil {
		c.saveTimer.Stop()
	}
	c.saveTimer = time.AfterFunc(delay, func() {
		defer func() {
			if r := recover(); r != nil {
				fmt.Fprintf(os.Stderr, "[tuck] config save timer recovered panic: %v\n", r)
			}
		}()
		c.mu.Lock()
		if c.closed.Load() || c.pendingSaveCfg == nil || c.pendingSaveSeq != mySeq {
			c.mu.Unlock()
			return
		}
		toSave := c.pendingSaveCfg
		toSeq := c.pendingSaveSeq
		c.pendingSaveCfg = nil
		c.pendingSaveSeq = 0
		c.saveTimer = nil
		c.saveWG.Add(1)
		c.mu.Unlock()

		defer c.saveWG.Done()
		c.saveMu.Lock()
		defer c.saveMu.Unlock()
		// Re-check sequence under saveMu AND right before os.Rename under Watcher.ioMu so a
		// newer sync save or external reload during tmpFile.Sync() can NEVER be overwritten.
		shouldCommit := func() bool {
			c.mu.Lock()
			defer c.mu.Unlock()
			return !c.closed.Load() && toSeq == c.saveSeq && toSeq > c.lastWrittenSeq
		}
		if !shouldCommit() {
			return
		}
		if err := c.persistConfigAtomicIf(*toSave, shouldCommit); err == nil {
			c.mu.Lock()
			if toSeq > c.lastWrittenSeq {
				c.lastWrittenSeq = toSeq
			}
			c.mu.Unlock()
		}
	})
	c.mu.Unlock()
}

// commitPluginConfig dispatches strictly to ONE target plugin (zero cross-plugin ApplyConfig)
// and persists preferences via coalesced async disk save.
func (c *Controller) commitPluginConfig(pluginID string, cfg config.AppConfig, note string) {
	cfgSnap := cfg.Clone()
	switch pluginID {
	case brand.MenuBarPluginID:
		c.MenuBarConfig.Set(cfgSnap.MenuBar())
	case brand.CapturePluginID:
		c.CaptureConfig.Set(cfgSnap.Capture())
	case brand.KeepAwakePluginID:
		c.KeepAwakeConfig.Set(cfgSnap.KeepAwake())
	case brand.SideChordPluginID:
		c.SideConfig.Set(cfgSnap.SideChord())
	case brand.MouseDPIPluginID:
		c.DPIConfig.Set(cfgSnap.MouseDPI())
	}
	if rec, ok := cfgSnap.Plugins[pluginID]; ok && c.manager != nil {
		if err := c.manager.ApplyPluginConfig(pluginID, rec); err != nil {
			c.BannerNotice.Set("配置应用提示：" + err.Error())
		} else {
			c.BannerNotice.Set("")
		}
	}
	c.scheduleSaveConfig(cfgSnap)
	switch pluginID {
	case brand.MenuBarPluginID:
		if c.menuBarPlugin != nil {
			c.MenuBarStatus.Set(c.menuBarPlugin.Status())
		}
	case brand.CapturePluginID:
		if c.capturePlugin != nil {
			c.CaptureStatus.Set(c.capturePlugin.Status())
		}
	case brand.KeepAwakePluginID:
		if c.keepAwakePlugin != nil {
			c.KeepAwakeStatus.Set(c.keepAwakePlugin.Status())
		}
	case brand.SideChordPluginID:
		c.RefreshSideChordStatus()
	}
	c.ConfigReloadNote.Set(fmt.Sprintf("%s（%s）", note, time.Now().Format("15:04:05")))
	c.appendLog(note)
}

func (c *Controller) commitConfig(cfg config.AppConfig, note string) {
	cfgSnap := cfg.Clone()
	c.scheduleSaveConfig(cfgSnap)
	c.MenuBarConfig.Set(cfgSnap.MenuBar())
	c.CaptureConfig.Set(cfgSnap.Capture())
	c.KeepAwakeConfig.Set(cfgSnap.KeepAwake())
	c.SideConfig.Set(cfgSnap.SideChord())
	c.DPIConfig.Set(cfgSnap.MouseDPI())
	if c.manager != nil {
		if err := c.manager.ApplyAppConfig(cfgSnap); err != nil {
			c.BannerNotice.Set("配置应用提示：" + err.Error())
		} else {
			c.BannerNotice.Set("")
		}
	}
	c.RefreshAllPluginStatuses()
	c.ConfigReloadNote.Set(fmt.Sprintf("%s（%s）", note, time.Now().Format("15:04:05")))
	c.appendLog(note)
}

func (c *Controller) RunSimulation(scenario string) {
	if strings.TrimSpace(scenario) == "" || c.manager == nil {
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
			c.safePost(func() {
				c.TrialMask.Set(0)
			})
		})
		c.mu.Unlock()
	}
}

func (c *Controller) RevealConfigInFinder() {
	_ = exec.Command("open", "-R", c.opts.ConfigPath).Start()
}

func boolText(v bool, yes, no string) string {
	if v {
		return yes
	}
	return no
}
