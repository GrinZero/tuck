package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/nsgo-dev/nsgo"
	"github.com/nsgo-dev/nsgo/core"

	"github.com/pocketlake/tuck/internal/brand"
	"github.com/pocketlake/tuck/internal/config"
	"github.com/pocketlake/tuck/internal/plugin"
	"github.com/pocketlake/tuck/internal/plugins/keepawake"
	"github.com/pocketlake/tuck/internal/safety"
	"github.com/pocketlake/tuck/internal/uiapp"
)

func main() {
	var (
		showWindow     = flag.Bool("show-window", false, "open the main window immediately on launch (overrides LaunchHidden)")
		showTrayPanel  = flag.Bool("show-tray-panel", false, "open the menu bar tray popover immediately on launch")
		configPath     = flag.String("config", "", "override config.json path")
		pluginsDir     = flag.String("plugins-dir", "", "override external .dylib plugins directory")
		lockPath       = flag.String("lock-file", brand.LockFilePath, "isolated single-instance lock path")
		enableLiveHook = flag.Bool("enable-live-hook", false, "explicitly enable live side-button interception on startup (default false for safe isolation)")
		appearanceFlag = flag.String("appearance", "system", "initial appearance: system, dark, or light")
		pageFlag       = flag.String("page", "overview", "initial page: overview, menubar, capture, keepawake, sidechord, mousedpi, or store")
		expandFlag     = flag.String("expand", "", "initial expanded side-chord gesture drawer: up, down, or chord")
		tabFlag        = flag.String("tab", "side-chord", "initial mouse workspace tab: side-chord or mouse-dpi")
		demoCaptureHUD = flag.Bool("demo-capture-hud", false, "open the capture selection & annotation HUD showcase window on launch")
		demoPin        = flag.Bool("demo-pin", false, "open a floating desktop Pin showcase window on launch")
		demoTuckBar    = flag.Bool("demo-tuck-bar", false, "open the floating Tuck Bar showcase panel on launch")
		demoDPIState   = flag.String("demo-dpi-state", "", "optional deterministic mouse DPI showcase state: tcc-denied or connected-restore")
		skipTray       = flag.Bool("skip-tray", false, "skip menu bar tray item and global hotkeys (isolated preview mode)")
		windowWidth    = flag.Float64("window-width", 1040, "initial main window width in points")
		windowHeight   = flag.Float64("window-height", 660, "initial main window height in points")
	)
	flag.Parse()

	showWindowExplicit := false
	flag.Visit(func(f *flag.Flag) {
		if f.Name == "show-window" {
			showWindowExplicit = true
		}
	})
	if os.Getenv("TUCK_SHOW_WINDOW") == "1" {
		*showWindow = true
		showWindowExplicit = true
	}

	conflictLocks := safety.ConflictLockPathsFromEnv()
	// Always include the known external helper lock in read-only conflict avoidance
	// so Tuck never accidentally fights an existing mouse helper daemon (e.g. VoiceMouse).
	conflictLocks = append(conflictLocks, "/tmp/m575-voice-helper.lock")

	lock, err := safety.AcquireInstanceLock(*lockPath, conflictLocks...)
	if err != nil {
		if errors.Is(err, safety.ErrAlreadyRunning) {
			if ipcErr := safety.NotifyRunningInstance(*lockPath, 600*time.Millisecond); ipcErr == nil {
				fmt.Fprintf(os.Stderr, "[%s] another instance is already running; requested it to open & focus its main window.\n", brand.Slug)
				os.Exit(0)
			} else {
				fmt.Fprintf(os.Stderr, "[%s] another instance already holds %s (IPC wake unavailable: %v).\n", brand.Slug, *lockPath, ipcErr)
				os.Exit(1)
			}
		}
		fmt.Fprintf(os.Stderr, "[%s] single-instance lock error: %v\n", brand.Slug, err)
		os.Exit(1)
	}

	// Start per-user restricted Unix IPC so duplicate launches focus this instance instead of vanishing.
	var (
		openMainMu      sync.Mutex
		openMainFn      func()
		pendingOpenMain bool
	)
	ipcSrv, ipcErr := safety.StartInstanceIPC(*lockPath, func() {
		openMainMu.Lock()
		fn := openMainFn
		if fn == nil {
			pendingOpenMain = true
		}
		openMainMu.Unlock()
		if fn != nil {
			fn()
		}
	})
	if ipcErr != nil {
		fmt.Fprintf(os.Stderr, "[%s] warning: instance IPC listener unavailable: %v\n", brand.Slug, ipcErr)
	}

	var cleanupOnce sync.Once
	cleanupRuntime := func() {
		cleanupOnce.Do(func() {
			keepawake.ReleaseAllAssertions()
			if ipcSrv != nil {
				_ = ipcSrv.Close()
			}
			_ = lock.Release()
		})
	}
	defer cleanupRuntime()

	// Guarantee IOPMAssertionRelease & IPC cleanup on SIGINT / SIGTERM before exiting.
	sigCh := make(chan os.Signal, 2)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		defer func() {
			if r := recover(); r != nil {
				fmt.Fprintf(os.Stderr, "[tuck] signal cleanup recovered panic: %v\n", r)
			}
		}()
		<-sigCh
		cleanupRuntime()
		os.Exit(0)
	}()

	conflictStatus := safety.DetectConflictDaemon(conflictLocks)
	if conflictStatus.Detected {
		fmt.Fprintf(os.Stderr, "[%s] detected another active input daemon; staying in isolated safe preview mode.\n",
			brand.Slug)
	}

	effectiveConfigPath := *configPath
	if effectiveConfigPath == "" {
		effectiveConfigPath = brand.ConfigPath()
	}
	preCfg, cfgErr := config.EnsureAndLoad(effectiveConfigPath)
	if cfgErr != nil {
		preCfg = config.DefaultAppConfig()
	}

	// LaunchHidden drives default startup visibility, while explicit --show-window / demo flags win.
	effectiveShowWindow := !preCfg.LaunchHidden
	if showWindowExplicit {
		effectiveShowWindow = *showWindow
	}
	if *demoCaptureHUD || *demoPin || *demoTuckBar || strings.TrimSpace(*demoDPIState) != "" {
		effectiveShowWindow = true
	}

	var dirs []string
	if *pluginsDir != "" {
		dirs = []string{*pluginsDir}
	} else {
		dirs = plugin.DefaultPluginSearchDirs()
	}

	initAppearance := core.AppearanceSystem
	switch strings.ToLower(strings.TrimSpace(*appearanceFlag)) {
	case "dark":
		initAppearance = core.AppearanceDark
	case "light":
		initAppearance = core.AppearanceLight
	}

	initPage := uiapp.PageOverview
	switch strings.ToLower(strings.TrimSpace(*pageFlag)) {
	case "menubar":
		initPage = uiapp.PageMenuBar
	case "capture":
		initPage = uiapp.PageCapture
	case "keepawake":
		initPage = uiapp.PageKeepAwake
	case "sidechord":
		initPage = uiapp.PageSideChord
	case "mousedpi", "mouse-dpi":
		initPage = uiapp.PageMouseDPI
	case "store", "plugins":
		initPage = uiapp.PageStore
	}

	initExpand := uiapp.GroupNone
	switch strings.ToLower(strings.TrimSpace(*expandFlag)) {
	case "up":
		initExpand = uiapp.GroupUp
	case "down":
		initExpand = uiapp.GroupDown
	case "chord":
		initExpand = uiapp.GroupChord
	}

	initTab := uiapp.TabSideChord
	switch strings.ToLower(strings.TrimSpace(*tabFlag)) {
	case "mouse-dpi", "dpi":
		initTab = uiapp.TabMouseDPI
	}

	launchOpts := uiapp.LaunchOptions{
		ConfigPath:        effectiveConfigPath,
		LockPath:          *lockPath,
		PluginDirs:        dirs,
		ShowWindow:        effectiveShowWindow,
		ShowWindowForced:  showWindowExplicit && *showWindow,
		ShowTrayPanel:     *showTrayPanel,
		EnableLiveHook:    *enableLiveHook,
		SkipTray:          *skipTray || strings.TrimSpace(*demoDPIState) != "",
		InitialAppearance: initAppearance,
		InitialPage:       initPage,
		InitialExpand:     initExpand,
		DemoCaptureHUD:    *demoCaptureHUD,
		DemoPin:           *demoPin,
		DemoTuckBar:       *demoTuckBar,
		DemoDPIState:      *demoDPIState,
		InitialTab:        initTab,
		ConflictStatus:    conflictStatus,
		OnOpenMainReady: func(fn func()) {
			openMainMu.Lock()
			openMainFn = fn
			shouldRunNow := pendingOpenMain
			pendingOpenMain = false
			openMainMu.Unlock()
			if shouldRunNow && fn != nil {
				fn()
			}
		},
	}

	nsgoOpts := []nsgo.Option{
		nsgo.WindowSize(core.Points(*windowWidth), core.Points(*windowHeight)),
		nsgo.WindowTitleBar(core.TitleBarHidden, 54),
		nsgo.WindowConstraints(core.WindowConstraints{
			MinWidth:  980,
			MinHeight: 620,
		}),
		nsgo.HideDock(),
	}
	if initAppearance != core.AppearanceSystem {
		nsgoOpts = append(nsgoOpts, nsgo.Appearance(initAppearance))
	}
	if !effectiveShowWindow {
		nsgoOpts = append(nsgoOpts, nsgo.StartHidden())
	}

	nsgo.Run(uiapp.StartApp(launchOpts), nsgoOpts...)
}
