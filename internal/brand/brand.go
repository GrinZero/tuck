package brand

import (
	"os"
	"path/filepath"
)

// Centralized brand, bundle, config, and lock identifiers for Tuck.
const (
	AppName        = "Tuck"
	Slug           = "tuck"
	BundleID       = "dev.pocketlake.tuck"
	InstanceKey    = "dev.pocketlake.tuck.singleton"
	Version        = "0.3.6"
	License        = "AGPL-3.0"
	ConfigDirName  = "tuck"
	ConfigFileName = "config.json"

	// LockFilePath is Tuck's isolated single-instance lock file.
	LockFilePath = "/tmp/tuck.lock"

	// DefaultApplicationsPath is the standard macOS installation path for SMAppService login registration.
	DefaultApplicationsPath = "/Applications/Tuck.app"

	// DefaultRescueHotkey is the global fallback hotkey to restore/focus Tuck's main window.
	// Uses "alt" (not "opt") so nsgo's NormalizeKey preserves the Option modifier (⌘⌥T).
	DefaultRescueHotkey = "cmd+alt+t"

	// ConflictLocksEnv accepts a comma-separated list of external input daemon
	// lock file paths for strictly READ-ONLY conflict detection & safe avoidance.
	ConflictLocksEnv = "TUCK_CONFLICT_LOCKS"

	// Built-in native plugin IDs.
	MenuBarPluginID   = "dev.pocketlake.tuck.menubar"
	CapturePluginID   = "dev.pocketlake.tuck.capture"
	KeepAwakePluginID = "dev.pocketlake.tuck.keepawake"
	SideChordPluginID = "dev.pocketlake.tuck.side-chord"
	MouseDPIPluginID  = "dev.pocketlake.tuck.mouse-dpi"

	// Official installable Plugin Store native module IDs.
	FocusTidePluginID  = "dev.pocketlake.tuck.focus-tide"
	QuickPastePluginID = "dev.pocketlake.tuck.quick-paste"
	WarmTidePluginID   = "dev.pocketlake.tuck.warm-tide"
)

// ConfigDir returns the active configuration directory (~/.config/tuck by default).
// TUCK_CONFIG_DIR overrides the default path for isolated runs and tests.
func ConfigDir() string {
	if override := os.Getenv("TUCK_CONFIG_DIR"); override != "" {
		return override
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return filepath.Join(".config", ConfigDirName)
	}
	return filepath.Join(home, ".config", ConfigDirName)
}

// ConfigPath returns the path to the main JSON config file (~/.config/tuck/config.json).
func ConfigPath() string {
	return filepath.Join(ConfigDir(), ConfigFileName)
}

// UserPluginsDir returns the per-user external native plugins directory (~/.config/tuck/plugins).
func UserPluginsDir() string {
	return filepath.Join(ConfigDir(), "plugins")
}

// PluginDataDir returns the unsandboxed per-plugin data directory (~/.config/tuck/data/<plugin-id>).
func PluginDataDir(pluginID string) string {
	return filepath.Join(ConfigDir(), "data", pluginID)
}

// DefaultScreenshotsDir returns the default capture save directory (~/Desktop/Screenshots).
func DefaultScreenshotsDir() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return filepath.Join("Desktop", "Screenshots")
	}
	return filepath.Join(home, "Desktop", "Screenshots")
}
