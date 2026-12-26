package brand

import (
	"os"
	"path/filepath"
)

// Centralized placeholder identity & path constants so renaming the project
// and swapping logos later is a single-place update.
const (
	AppName        = "macOS Toolkit"
	Slug           = "macos-toolkit"
	BundleID       = "dev.macos-toolkit.app"
	InstanceKey    = "dev.macos-toolkit.app.singleton"
	Version        = "0.1.0-mvp"
	License        = "MIT"
	ConfigDirName  = "macos-toolkit"
	ConfigFileName = "config.json"

	// LockFilePath is strictly isolated from any legacy helper locks.
	LockFilePath = "/tmp/macos-toolkit-nsgo.lock"

	// LegacyHelperLockPath is inspected READ-ONLY so the UI can warn the user
	// and keep safe dry-run isolation active whenever a legacy mouse helper
	// (such as PID 49284) is already serving side buttons.
	LegacyHelperLockPath = "/tmp/m575-voice-helper.lock"

	// Built-in plugin IDs.
	SideChordPluginID = "com.macos-toolkit.side-chord"
)

// ConfigDir returns the active configuration directory.
// MACOS_TOOLKIT_CONFIG_DIR overrides the default ~/Library/Application Support path
// for isolated development, screenshots, and automated testing.
func ConfigDir() string {
	if override := os.Getenv("MACOS_TOOLKIT_CONFIG_DIR"); override != "" {
		return override
	}
	base, err := os.UserConfigDir()
	if err != nil || base == "" {
		home, _ := os.UserHomeDir()
		base = filepath.Join(home, "Library", "Application Support")
	}
	return filepath.Join(base, ConfigDirName)
}

// ConfigPath returns the path to the main JSON config file.
func ConfigPath() string {
	return filepath.Join(ConfigDir(), ConfigFileName)
}

// UserPluginsDir returns the per-user plugins directory.
func UserPluginsDir() string {
	return filepath.Join(ConfigDir(), "plugins")
}
