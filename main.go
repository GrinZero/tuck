package main

import (
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/nsgo-dev/nsgo"
	"github.com/nsgo-dev/nsgo/core"

	"github.com/pocketlake/tuck/internal/brand"
	"github.com/pocketlake/tuck/internal/plugin"
	"github.com/pocketlake/tuck/internal/plugins/keepawake"
	"github.com/pocketlake/tuck/internal/safety"
	"github.com/pocketlake/tuck/internal/uiapp"
)

func main() {
	var (
		showWindow     = flag.Bool("show-window", false, "open the main window immediately on launch (default starts hidden in menu bar)")
		showTrayPanel  = flag.Bool("show-tray-panel", false, "open the menu bar tray popover immediately on launch")
		configPath     = flag.String("config", "", "override config.json path")
		pluginsDir     = flag.String("plugins-dir", "", "override external .dylib plugins directory")
		lockPath       = flag.String("lock-file", brand.LockFilePath, "isolated single-instance lock path")
		enableLiveHook = flag.Bool("enable-live-hook", false, "explicitly enable live side-button interception on startup (default false for safe isolation)")
		appearanceFlag = flag.String("appearance", "system", "initial appearance: system, dark, or light")
		pageFlag       = flag.String("page", "overview", "initial page: overview, menubar, capture, keepawake, sidechord, or mousedpi")
		expandFlag     = flag.String("expand", "", "initial expanded side-chord gesture drawer: up, down, or chord")
		tabFlag        = flag.String("tab", "side-chord", "initial mouse workspace tab: side-chord or mouse-dpi")
		demoCaptureHUD = flag.Bool("demo-capture-hud", false, "open the capture selection & annotation HUD showcase window on launch")
		demoPin        = flag.Bool("demo-pin", false, "open a floating desktop Pin showcase window on launch")
		demoDPIState   = flag.String("demo-dpi-state", "", "optional deterministic mouse DPI showcase state: tcc-denied or connected-restore")
		skipTray       = flag.Bool("skip-tray", false, "skip menu bar tray item and global hotkeys (isolated preview mode)")
		windowWidth    = flag.Float64("window-width", 1040, "initial main window width in points")
		windowHeight   = flag.Float64("window-height", 660, "initial main window height in points")
	)
	flag.Parse()

	if os.Getenv("TUCK_SHOW_WINDOW") == "1" {
		*showWindow = true
	}

	conflictLocks := safety.ConflictLockPathsFromEnv()
	// Always include the known external helper lock in read-only conflict avoidance
	// so Tuck never accidentally fights an existing mouse helper daemon.
	conflictLocks = append(conflictLocks, "/tmp/m575-voice-helper.lock")

	lock, err := safety.AcquireInstanceLock(*lockPath, conflictLocks...)
	if err != nil {
		fmt.Fprintf(os.Stderr, "[%s] single-instance lock error: %v\n", brand.Slug, err)
		os.Exit(1)
	}
	defer func() {
		keepawake.ReleaseAllAssertions()
		_ = lock.Release()
	}()

	// QA Fix #1: Guarantee IOPMAssertionRelease on SIGINT / SIGTERM before exiting.
	sigCh := make(chan os.Signal, 2)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		<-sigCh
		keepawake.ReleaseAllAssertions()
		_ = lock.Release()
		os.Exit(0)
	}()

	conflictStatus := safety.DetectConflictDaemon(conflictLocks)
	if conflictStatus.Detected {
		fmt.Fprintf(os.Stderr, "[%s] detected another active input daemon; staying in isolated safe preview mode.\n",
			brand.Slug)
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
		ConfigPath:        *configPath,
		PluginDirs:        dirs,
		ShowWindow:        *showWindow,
		ShowTrayPanel:     *showTrayPanel,
		EnableLiveHook:    *enableLiveHook,
		SkipTray:          *skipTray || strings.TrimSpace(*demoDPIState) != "",
		InitialAppearance: initAppearance,
		InitialPage:       initPage,
		InitialExpand:     initExpand,
		DemoCaptureHUD:    *demoCaptureHUD,
		DemoPin:           *demoPin,
		DemoDPIState:      *demoDPIState,
		InitialTab:        initTab,
		ConflictStatus:    conflictStatus,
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
	if !*showWindow {
		nsgoOpts = append(nsgoOpts, nsgo.StartHidden())
	}

	nsgo.Run(uiapp.StartApp(launchOpts), nsgoOpts...)
}
