package uiapp

import (
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"

	"github.com/pocketlake/tuck/internal/config"
	"github.com/pocketlake/tuck/internal/plugins/menubar"
	"github.com/pocketlake/tuck/internal/safety"
	"github.com/pocketlake/tuck/internal/whale3d"
)

// PageID identifies the active destination in the left 88pt plugin rail.
type PageID string

const (
	PageOverview  PageID = "overview"
	PageMenuBar   PageID = "menubar"
	PageCapture   PageID = "capture"
	PageKeepAwake PageID = "keepawake"
	PageSideChord PageID = "sidechord"
	PageMouseDPI  PageID = "mousedpi"
	PageStore     PageID = "store"
)

// WorkspaceTab identifies the active mouse sub-view (Side-Buttons vs Mouse DPI).
type WorkspaceTab string

const (
	TabSideChord WorkspaceTab = "side-chord"
	TabMouseDPI  WorkspaceTab = "mouse-dpi"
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
	case PageSideChord, PageMouseDPI:
		return whale3d.SceneSideChord
	case PageStore:
		return whale3d.SceneStore
	default:
		return whale3d.SceneOverview
	}
}

// LaunchOptions configures how Tuck v3 starts (used by main.go and tests).
type LaunchOptions struct {
	ConfigPath        string
	LockPath          string
	PluginDirs        []string
	ShowWindow        bool
	ShowWindowForced  bool // true when user explicitly passed --show-window or TUCK_SHOW_WINDOW=1
	ShowTrayPanel     bool
	EnableLiveHook    bool
	SkipTray          bool
	EnableSaveDebounce bool                                            // Run real debounced async config save even when SkipTray=true (for tests)
	SaveDebounce       time.Duration                                   // Optional debounce duration override (defaults to 220ms)
	SaveConfigFunc     func(path string, cfg config.AppConfig) error   // Optional test hook wrapping config.SaveAtomic to deterministically pause in-flight disk saves
	InitialAppearance core.Appearance // core.AppearanceSystem / Dark / Light
	InitialPage       PageID          // Optional initial rail destination
	InitialExpand     GroupID         // Optional initial expanded side-chord drawer group
	InitialTab        WorkspaceTab    // Optional initial mouse tab (default TabSideChord)
	DemoCaptureHUD    bool            // Open Capture Selection & Annotation HUD in isolated preview mode
	DemoPin           bool            // Open a floating desktop Pin window on launch
	DemoTuckBar       bool            // Open a floating Tuck Bar showcase panel on launch
	DemoDPIState      string          // Optional deterministic DPI showcase state ("tcc-denied" or "connected-restore")
	DPIInvoker         func(method string, payload []byte) ([]byte, error) // Optional test hook replacing mouse-dpi plugin invoke
	DPIRestoreTiming   *DPIRestoreTiming                                   // Optional test timing override for reconnect/wake retry
	ConflictStatus     safety.ConflictDaemonStatus
	MenuBarBackend     menubar.NativeBackend                                  // Optional injectable backend for isolated tests
	HotkeyObserver     func(action, slot, key string)                         // Optional test hook observing global hotkey register/unregister
	PermissionProbe     func(core.Permission) (core.PermissionStatus, bool)                                                // Optional test hook overriding TCC Accessibility/InputMonitoring probes
	ScreenCaptureProbe  func() bool                                                                                        // Optional test hook overriding TCC Screen Recording preflight probe
	PermissionRequester func(core.Permission) (granted bool, handled bool)                                                 // Optional test hook overriding native macOS TCC Request calls
	PermissionGuider    func(core.Permission, desktop.GuideOptions, func(core.PermissionStatus)) (stop func(), handled bool) // Optional test hook overriding desktop.GuidePermission
	AppBundlePath       string                                                                                             // Optional override for draggable .app bundle path in tests/previews
	AppRevealer         func(path string)                                                                                  // Optional test hook overriding Reveal-in-Finder click fallback
	OnOpenMainReady     func(func())                                                                                       // Registers the unified openMain callback with main.go IPC
}

// DPIRestoreTiming configures settle & retry/backoff delays for DPI reconnect auto-restore.
type DPIRestoreTiming struct {
	ReconnectSettle time.Duration
	WakeSettle      time.Duration
	RetryDelays     []time.Duration
}

// AppIdentity describes the running macOS app bundle and signing identity reported by native transport.
type AppIdentity struct {
	BundleID          string `json:"bundle_id"`
	BundleName        string `json:"bundle_name"`
	BundlePath        string `json:"bundle_path"`
	ExecutablePath    string `json:"executable_path"`
	IsBundledApp      bool   `json:"is_bundled_app"`
	SigningMode       string `json:"signing_mode"` // "signed", "adhoc", "unsigned"
	SigningIdentifier string `json:"signing_identifier"`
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

// DPIDevice mirrors one Logitech HID++ 2.0 mouse reported by plugin #2 (mouse-dpi).
type DPIDevice struct {
	DeviceKey                string `json:"device_key"`
	ModelKey                 string `json:"model_key"`
	Product                  string `json:"product"`
	Manufacturer             string `json:"manufacturer"`
	VendorIDHex              string `json:"vendor_id_hex"`
	ProductIDHex             string `json:"product_id_hex"`
	Transport                string `json:"transport"`
	BatteryPercent           *int   `json:"battery_percent,omitempty"`
	IsM575                   bool   `json:"is_m575"`
	DeviceIndex              int    `json:"device_index"`
	HIDPPSupported           bool   `json:"hidpp_supported"`
	FeatureIndex             int    `json:"feature_index"`
	DPIFeatureVersion        int    `json:"dpi_feature_version,omitempty"`
	OnboardProfilesSupported bool   `json:"onboard_profiles_supported,omitempty"`
	CurrentDPI               int    `json:"current_dpi"`
	DefaultDPI               int    `json:"default_dpi"`
	IsRange                  bool   `json:"is_range"`
	MinDPI                   int    `json:"min_dpi"`
	MaxDPI                   int    `json:"max_dpi"`
	Step                     int    `json:"step"`
	DiscreteDPIs             []int  `json:"discrete_dpis,omitempty"`
	PermissionDenied         bool   `json:"permission_denied,omitempty"`
	IOReturn                 int    `json:"io_return,omitempty"`
	IOReturnHex              string `json:"io_return_hex,omitempty"`
	ReadOnlyFallback         bool   `json:"read_only_fallback,omitempty"`
	Error                    string `json:"error,omitempty"`
}

// DPIListResponse mirrors plugin #2's list_devices response JSON.
type DPIListResponse struct {
	Devices               []DPIDevice `json:"devices"`
	PermissionDenied      bool        `json:"permission_denied,omitempty"`
	PermissionKind        string      `json:"permission_kind,omitempty"`
	InputMonitoringAccess string      `json:"input_monitoring_access,omitempty"`
	IOReturn              int         `json:"io_return,omitempty"`
	IOReturnHex           string      `json:"io_return_hex,omitempty"`
	Error                 string      `json:"error,omitempty"`
	AppIdentity           AppIdentity `json:"app_identity,omitempty"`
}

// DPISetResponse mirrors plugin #2's set_dpi response JSON.
type DPISetResponse struct {
	OK                    bool        `json:"ok"`
	ReadbackVerified      bool        `json:"readback_verified,omitempty"`
	PermissionDenied      bool        `json:"permission_denied,omitempty"`
	PermissionKind        string      `json:"permission_kind,omitempty"`
	InputMonitoringAccess string      `json:"input_monitoring_access,omitempty"`
	IOReturn              int         `json:"io_return,omitempty"`
	IOReturnHex           string      `json:"io_return_hex,omitempty"`
	RequestedDPI          int         `json:"requested_dpi,omitempty"`
	SnappedDPI            int         `json:"snapped_dpi,omitempty"`
	AppliedDPI            int         `json:"applied_dpi,omitempty"`
	PreviousDPI           int         `json:"previous_dpi,omitempty"`
	Device                *DPIDevice  `json:"device,omitempty"`
	Error                 string      `json:"error,omitempty"`
	AppIdentity           AppIdentity `json:"app_identity,omitempty"`
}
