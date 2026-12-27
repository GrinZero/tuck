package uiapp

import (
	"github.com/nsgo-dev/nsgo/core"

	"github.com/GrinZero/tuck/internal/safety"
	"github.com/GrinZero/tuck/internal/whale3d"
)

// PageID identifies the active destination in the left 88pt plugin rail.
type PageID string

const (
	PageOverview  PageID = "overview"
	PageMenuBar   PageID = "menubar"
	PageCapture   PageID = "capture"
	PageKeepAwake PageID = "keepawake"
	PageSideChord PageID = "sidechord"
)

// StageMode maps a PageID to its corresponding 3D Tuck Whale stage prop mode.
func (p PageID) StageMode() whale3d.SceneMode {
	switch p {
	case PageMenuBar:
		return whale3d.SceneMenuBar
	case PageCapture:
		return whale3d.SceneCapture
	case PageKeepAwake:
		return whale3d.SceneKeepAwake
	case PageSideChord:
		return whale3d.SceneSideChord
	default:
		return whale3d.SceneOverview
	}
}

// LaunchOptions configures how Tuck v3 starts (used by main.go and tests).
type LaunchOptions struct {
	ConfigPath        string
	PluginDirs        []string
	ShowWindow        bool
	ShowTrayPanel     bool
	EnableLiveHook    bool
	SkipTray          bool
	InitialAppearance core.Appearance // core.AppearanceSystem / Dark / Light
	InitialPage       PageID          // Optional initial rail destination
	InitialExpand     GroupID         // Optional initial expanded side-chord drawer group
	DemoCaptureHUD    bool            // Open Capture Selection & Annotation HUD in isolated preview mode
	DemoPin           bool            // Open a floating desktop Pin window on launch
	ConflictStatus    safety.ConflictDaemonStatus
}

// SideChordStatus mirrors the JSON returned by the side-chord .dylib plugin's get_status / apply_config.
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

// HIDDevice mirrors one entry from the side-chord plugin's read-only IOKit probe_devices JSON.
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

// SimResponse mirrors the JSON returned by the side-chord plugin's simulate_event method.
type SimResponse struct {
	DryRun                  bool        `json:"dry_run"`
	MiddleButtonPassthrough bool        `json:"middle_button_passthrough"`
	Actions                 []SimAction `json:"actions"`
}
