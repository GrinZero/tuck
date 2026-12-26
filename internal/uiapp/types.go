package uiapp

import (
	"github.com/nsgo-dev/nsgo/core"

	"github.com/GrinZero/tuck/internal/safety"
)

// LaunchOptions configures how Tuck starts (used by main.go and tests).
type LaunchOptions struct {
	ConfigPath        string
	PluginDirs        []string
	ShowWindow        bool
	ShowTrayPanel     bool
	EnableLiveHook    bool
	SkipTray          bool
	InitialAppearance core.Appearance // core.AppearanceSystem / Dark / Light
	InitialExpand     GroupID         // Optional initial expanded drawer group
	ConflictStatus    safety.ConflictDaemonStatus
}

// SideChordStatus mirrors the JSON returned by plugin #1's get_status / apply_config.
type SideChordStatus struct {
	Active                  bool   `json:"active"`
	LiveCaptureRequested    bool   `json:"live_capture_requested"`
	LiveTapActive           bool   `json:"live_tap_active"`
	AccessibilityTrusted    bool   `json:"accessibility_trusted"`
	MiddleButtonPassthrough bool   `json:"middle_button_passthrough"`
	MiddlePassthroughCount  uint64 `json:"middle_passthrough_count"`
	InterceptedCount        uint64 `json:"intercepted_count"`
	ActionCount             uint64 `json:"action_count"`
	UpButton                int    `json:"up_button"`
	DownButton              int    `json:"down_button"`
	LastAction              string `json:"last_action"`
	LastError               string `json:"last_error"`
	Applied                 bool   `json:"applied,omitempty"`
}

// HIDDevice mirrors one entry from plugin #1's read-only IOKit probe_devices JSON.
type HIDDevice struct {
	Product        string `json:"product"`
	Manufacturer   string `json:"manufacturer"`
	VendorIDHex    string `json:"vendor_id_hex"`
	ProductIDHex   string `json:"product_id_hex"`
	Transport      string `json:"transport"`
	BatteryPercent *int   `json:"battery_percent,omitempty"`
	IsM575         bool   `json:"is_m575"`
	ReadOnlyProbe  bool   `json:"read_only_probe"`
}

// SimAction is one emitted action from the dry-run 3x2 FSM simulator.
type SimAction struct {
	Slot       string `json:"slot"`
	Expr       string `json:"expr"`
	Key        string `json:"key"`
	Kind       string `json:"kind"`
	Autorepeat bool   `json:"autorepeat"`
	AtMs       uint64 `json:"at_ms"`
}

// SimResponse mirrors the JSON returned by plugin #1's simulate_event method.
type SimResponse struct {
	DryRun                  bool        `json:"dry_run"`
	MiddleButtonPassthrough bool        `json:"middle_button_passthrough"`
	Actions                 []SimAction `json:"actions"`
}
