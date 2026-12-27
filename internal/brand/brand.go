package brand

import (
	"os"
	"path/filepath"
)

// Centralized brand, bundle, config, and lock identifiers for Tuck.
const (
	AppName        = "Tuck"
	Slug           = "tuck"
	BundleID       = "dev.grinzero.tuck"
	InstanceKey    = "dev.grinzero.tuck.singleton"
	Version        = "0.1.0"
	License        = "AGPL-3.0"
	ConfigDirName  = "tuck"
	ConfigFileName = "config.json"

	// LockFilePath is Tuck's isolated single-instance lock file.
	LockFilePath = "/tmp/tuck.lock"

	// ConflictLocksEnv accepts a comma-separated list of external input daemon
	// lock file paths for strictly READ-ONLY conflict detection & safe avoidance.
	ConflictLocksEnv = "TUCK_CONFLICT_LOCKS"

	// Built-in plugin IDs.
	SideChordPluginID = "dev.grinzero.tuck.side-chord"
	MouseDPIPluginID  = "dev.grinzero.tuck.mouse-dpi"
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

// UserPluginsDir returns the per-user plugins directory (~/.config/tuck/plugins).
func UserPluginsDir() string {
	return filepath.Join(ConfigDir(), "plugins")
}
