package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/nsgo-dev/nsgo"
	"github.com/nsgo-dev/nsgo/core"

	"github.com/GrinZero/tuck/internal/brand"
	"github.com/GrinZero/tuck/internal/plugin"
	"github.com/GrinZero/tuck/internal/safety"
	"github.com/GrinZero/tuck/internal/uiapp"
)

func main() {
	var (
		showWindow     = flag.Bool("show-window", false, "open the settings window immediately on launch (default starts hidden in menu bar)")
		showTrayPanel  = flag.Bool("show-tray-panel", false, "open the menu bar tray status panel immediately on launch")
		configPath     = flag.String("config", "", "override config.json path")
		pluginsDir     = flag.String("plugins-dir", "", "override plugins directory")
		lockPath       = flag.String("lock-file", brand.LockFilePath, "isolated single-instance lock path")
		enableLiveHook = flag.Bool("enable-live-hook", false, "explicitly enable live CGEventTap interception on startup (default false for safe isolation)")
		windowHeight   = flag.Float64("window-height", 760, "initial settings window height in points")
	)
	flag.Parse()

	if os.Getenv("TUCK_SHOW_WINDOW") == "1" {
		*showWindow = true
	}

	conflictLocks := safety.ConflictLockPathsFromEnv()
	lock, err := safety.AcquireInstanceLock(*lockPath, conflictLocks...)
	if err != nil {
		fmt.Fprintf(os.Stderr, "[%s] single-instance lock error: %v\n", brand.Slug, err)
		os.Exit(1)
	}
	defer func() { _ = lock.Release() }()

	conflictStatus := safety.DetectConflictDaemon(conflictLocks)
	if conflictStatus.Detected {
		fmt.Fprintf(os.Stderr, "[%s] detected another active input daemon; staying in isolated safe mode unless live capture is explicitly enabled.\n",
			brand.Slug)
	}

	var dirs []string
	if *pluginsDir != "" {
		dirs = []string{*pluginsDir}
	} else {
		dirs = plugin.DefaultPluginSearchDirs()
	}

	launchOpts := uiapp.LaunchOptions{
		ConfigPath:     *configPath,
		PluginDirs:     dirs,
		ShowWindow:     *showWindow,
		ShowTrayPanel:  *showTrayPanel,
		EnableLiveHook: *enableLiveHook,
		ConflictStatus: conflictStatus,
	}

	nsgoOpts := []nsgo.Option{
		nsgo.WindowSize(980, core.Points(*windowHeight)),
		nsgo.WindowConstraints(core.WindowConstraints{
			MinWidth:  820,
			MinHeight: 580,
		}),
		nsgo.HideDock(),
	}
	if !*showWindow {
		nsgoOpts = append(nsgoOpts, nsgo.StartHidden())
	}

	nsgo.Run(uiapp.StartApp(launchOpts), nsgoOpts...)
}
