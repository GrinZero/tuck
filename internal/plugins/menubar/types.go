package menubar

import (
	"strings"
	"time"
)

// Section identifies one of Tuck's three macOS menu bar zones.
type Section string

const (
	SectionVisible      Section = "visible"
	SectionHidden       Section = "hidden"
	SectionAlwaysHidden Section = "always_hidden"
)

// NormalizeSection clamps unknown section names to SectionVisible.
func NormalizeSection(s string) Section {
	switch Section(strings.ToLower(strings.TrimSpace(s))) {
	case SectionHidden:
		return SectionHidden
	case SectionAlwaysHidden:
		return SectionAlwaysHidden
	default:
		return SectionVisible
	}
}

// SectionLabel returns the Chinese display label for a section.
func SectionLabel(s Section) string {
	switch s {
	case SectionHidden:
		return "隐藏区"
	case SectionAlwaysHidden:
		return "始终隐藏区"
	default:
		return "常显区"
	}
}

// HealthState truthfully reports the live operational status of the menu bar organizer.
type HealthState string

const (
	HealthRunning         HealthState = "running"
	HealthDisabled        HealthState = "disabled"
	HealthEntryOffScreen  HealthState = "entry_off_screen"
	HealthManagerConflict HealthState = "manager_conflict"
	HealthNoPermission    HealthState = "no_permission"
	HealthBridgeError     HealthState = "bridge_error"
	HealthNoData          HealthState = "no_data"
)

// LiveMenuItem describes one real macOS menu bar icon discovered via CGWindowList + bounded AX cache,
// separating persistent identity (IdentityKey/BundleID/Title/Disambiguator) from session WindowID.
type LiveMenuItem struct {
	ID            string `json:"id"`
	IdentityKey   string `json:"identity_key,omitempty"`
	Disambiguator string `json:"disambiguator,omitempty"`
	WindowID      uint32 `json:"window_id"`
	DisplayID     uint32 `json:"display_id,omitempty"`
	SourcePID     int32  `json:"source_pid,omitempty"` // AX-resolved app PID (or CG owner PID when AX unavailable)
	OwnerPID      int32  `json:"owner_pid,omitempty"`  // Real CoreGraphics kCGWindowOwnerPID (e.g. Control Center on macOS 26)
	Owner         string `json:"owner"`
	AppName       string `json:"app_name,omitempty"`
	BundleID      string `json:"bundle_id,omitempty"`
	Title         string `json:"title,omitempty"`
	Badge         string `json:"badge,omitempty"`
	Zone          string `json:"zone"` // "visible", "hidden", or "always_hidden"
	X             int    `json:"x"`
	Y             int    `json:"y"`
	Width         int    `json:"width"`
	Height        int    `json:"height"`
	OnScreen      bool   `json:"on_screen"`
	Immovable     bool   `json:"immovable"`
	HasRealPixels bool   `json:"has_real_pixels"`
	PixelSource   string `json:"pixel_source,omitempty"` // "live", "cache", "fallback", ""
	IconPNGB64    string `json:"icon_png_b64,omitempty"`
	PNGData       []byte `json:"-"`

	// Optional secondary-display on-screen drag mirror when the primary display's menu bar is clipped by a notch.
	AltOnScreen bool `json:"alt_on_screen,omitempty"`
	AltX        int  `json:"alt_x,omitempty"`
	AltY        int  `json:"alt_y,omitempty"`
}

// StableKey returns the best persistent identifier for UI keying and move intents.
func (it LiveMenuItem) StableKey() string {
	if strings.TrimSpace(it.IdentityKey) != "" {
		return it.IdentityKey
	}
	if strings.TrimSpace(it.ID) != "" {
		return it.ID
	}
	return it.Owner
}

// LiveSnapshot is the fast geometry & conflict snapshot returned from macOS status bar inspection.
type LiveSnapshot struct {
	ScreenCaptureAccess     bool           `json:"screen_capture_access"`
	AccessibilityTrusted    bool           `json:"accessibility_trusted"`
	MenuBarAutoHide         bool           `json:"menu_bar_auto_hide"`
	DisplayID               uint32         `json:"display_id"`
	ConflictLevel           string         `json:"conflict_level"` // "none", "suspected", "confirmed"
	ConflictDetected        bool           `json:"conflict_detected"`
	ConflictManagers        []string       `json:"conflict_managers,omitempty"`
	ExternalSpacerCount     int            `json:"external_spacer_count"`
	SeparatorFound             bool           `json:"separator_found"`
	SeparatorWindowID          uint32         `json:"separator_window_id,omitempty"`
	SeparatorOwnerPID          int32          `json:"separator_owner_pid,omitempty"`
	SeparatorX                 int            `json:"separator_x"`
	SeparatorY                 int            `json:"separator_y"`
	SeparatorWidth             int            `json:"separator_width"`
	SeparatorHeight            int            `json:"separator_height"`
	SeparatorOnScreen          bool           `json:"separator_on_screen"`
	SpacerFound                bool           `json:"spacer_found"`
	SpacerWindowID             uint32         `json:"spacer_window_id,omitempty"`
	SpacerOwnerPID             int32          `json:"spacer_owner_pid,omitempty"`
	SpacerX                    int            `json:"spacer_x"`
	SpacerY                    int            `json:"spacer_y,omitempty"`
	SpacerWidth                int            `json:"spacer_width"`
	SpacerHeight               int            `json:"spacer_height,omitempty"`
	SpacerOnScreen             bool           `json:"spacer_on_screen,omitempty"`
	SpacerOrderValid           bool           `json:"spacer_order_valid"`
	AlwaysHiddenOrderValid     bool           `json:"always_hidden_order_valid"`
	AlwaysHiddenSepFound       bool           `json:"always_hidden_sep_found"`
	AlwaysHiddenSepWindowID    uint32         `json:"always_hidden_sep_window_id,omitempty"`
	AlwaysHiddenSepOwnerPID    int32          `json:"always_hidden_sep_owner_pid,omitempty"`
	AlwaysHiddenSepX           int            `json:"always_hidden_sep_x"`
	AlwaysHiddenSepY           int            `json:"always_hidden_sep_y,omitempty"`
	AlwaysHiddenSepWidth       int            `json:"always_hidden_sep_width"`
	AlwaysHiddenSepHeight      int            `json:"always_hidden_sep_height,omitempty"`
	AlwaysHiddenSepOnScreen    bool           `json:"always_hidden_sep_on_screen,omitempty"`
	AlwaysHiddenSpacerFound    bool           `json:"always_hidden_spacer_found"`
	AlwaysHiddenSpacerWindowID uint32         `json:"always_hidden_spacer_window_id,omitempty"`
	AlwaysHiddenSpacerOwnerPID int32          `json:"always_hidden_spacer_owner_pid,omitempty"`
	AlwaysHiddenSpacerX        int            `json:"always_hidden_spacer_x"`
	AlwaysHiddenSpacerY        int            `json:"always_hidden_spacer_y,omitempty"`
	AlwaysHiddenSpacerWidth    int            `json:"always_hidden_spacer_width"`
	AlwaysHiddenSpacerHeight   int            `json:"always_hidden_spacer_height,omitempty"`
	AlwaysHiddenSpacerOnScreen bool           `json:"always_hidden_spacer_on_screen,omitempty"`
	OwnTrayFound               bool           `json:"own_tray_found,omitempty"`
	OwnTrayWindowID            uint32         `json:"own_tray_window_id,omitempty"`
	OwnTrayOwnerPID            int32          `json:"own_tray_owner_pid,omitempty"`
	OwnTrayX                   int            `json:"own_tray_x,omitempty"`
	OwnTrayWidth               int            `json:"own_tray_width,omitempty"`
	OwnTrayOnScreen            bool           `json:"own_tray_on_screen,omitempty"`
	ScreenOriginX           int            `json:"screen_origin_x"`
	ScreenWidth             int            `json:"screen_width"`
	NotchLeftX              int            `json:"notch_left_x"`
	NotchRightX             int            `json:"notch_right_x"`
	AltDragAvailable        bool           `json:"alt_drag_available"`
	AltSepX                 int            `json:"alt_sep_x"`
	AltSepY                 int            `json:"alt_sep_y"`
	AltSepWidth             int            `json:"alt_sep_width"`
	AltSepHeight            int            `json:"alt_sep_height"`
	AltSpacerFound          bool           `json:"alt_spacer_found"`
	AltSpacerX              int            `json:"alt_spacer_x"`
	AltSpacerWidth          int            `json:"alt_spacer_width"`
	AltScreenOriginX        int            `json:"alt_screen_origin_x"`
	AltScreenWidth          int            `json:"alt_screen_width"`
	Items                   []LiveMenuItem `json:"items"`
}

// ControllerState is the diff-friendly native controller payload sent to ObjC main thread.
type ControllerState struct {
	Enabled               bool
	HiddenCollapsed       bool
	AlwaysHiddenEnabled   bool
	AlwaysHiddenCollapsed bool
	ShowDragMarkers       bool
	Style                 string
	Trigger               string
	HoverDelayMs          int
	Generation            uint64
}

// NativeEvent is an ordered event produced on the ObjC main thread (zero 120ms polling).
type NativeEvent struct {
	Type       string `json:"type"` // toggle, show, hide, sys_drag_start, sys_drag_end, mouse_left_bar, layout_changed, applied
	Source     string `json:"source,omitempty"`
	Generation uint64 `json:"generation,omitempty"`
	AnchorX    int    `json:"anchor_x,omitempty"`
	AnchorY    int    `json:"anchor_y,omitempty"`
	DisplayID  uint32 `json:"display_id,omitempty"`
	Enabled    bool   `json:"enabled,omitempty"`
	WindowID   uint32 `json:"window_id,omitempty"`
	DragSeq    uint64 `json:"drag_seq,omitempty"`
	DragMoved  bool   `json:"drag_moved,omitempty"`
}

// AXIdentity holds asynchronously resolved source app identity under macOS 26 Control Center hosting.
type AXIdentity struct {
	PID      int32  `json:"pid"`
	AppName  string `json:"app_name"`
	BundleID string `json:"bundle_id"`
	Title    string `json:"title"`
	Desc     string `json:"desc"`
}

// CapturedIcon holds an on-demand captured icon payload and its provenance.
type CapturedIcon struct {
	PNGData       []byte
	HasRealPixels bool
	EmptyOnScreen bool   // true when window claimed on-screen under Screen Recording yet drew zero visible pixels
	Source        string // "live", "cache", "fallback", "empty_on_screen"
}

// IconCaptureResult is the batch response from on-demand icon capture.
type IconCaptureResult struct {
	ScreenCaptureAccess bool
	Icons               map[uint32]CapturedIcon
}

// MoveIntent unifies 60fps drag-and-drop, quick-click, and keyboard moves onto one verified transaction pipeline.
type MoveIntent struct {
	ItemKey        string  `json:"item_key"`
	WindowID       uint32  `json:"window_id,omitempty"`
	TargetSection  Section `json:"target_section"`
	AnchorKey      string  `json:"anchor_key,omitempty"`       // empty => section boundary / empty section drop
	AnchorWindowID uint32  `json:"anchor_window_id,omitempty"` // stable session WindowID of anchor (immune to macOS 26 #N shifts)
	InsertBefore   bool    `json:"insert_before"`
	DisplayID      uint32  `json:"display_id,omitempty"`
	Generation     uint64  `json:"generation,omitempty"`
	Source         string  `json:"source,omitempty"` // "drag", "click", "keyboard", "reconcile"
}

// TuckBarState describes the floating Tuck Bar presentation state.
type TuckBarState struct {
	Open             bool           `json:"open"`
	AnchorX          int            `json:"anchor_x"`
	AnchorY          int            `json:"anchor_y"`
	DisplayID        uint32         `json:"display_id"`
	ShowAlwaysHidden bool           `json:"show_always_hidden"`
	BusyItemKey      string         `json:"busy_item_key,omitempty"`
	Notice           string         `json:"notice,omitempty"`
	Items            []LiveMenuItem `json:"items,omitempty"`
}

// TelemetryMetrics tracks split pipeline latencies and correctness invariants.
type TelemetryMetrics struct {
	LastInputAt             time.Time `json:"last_input_at,omitempty"`
	LastNativeAppliedMs     int64     `json:"last_native_applied_ms"`
	LastLayoutStableMs      int64     `json:"last_layout_stable_ms"`
	LastAXResolveMs         int64     `json:"last_ax_resolve_ms"`
	LastPixelCaptureMs      int64     `json:"last_pixel_capture_ms"`
	LastMoveVerifyMs        int64     `json:"last_move_verify_ms"`
	BackgroundPixelCaptures uint64    `json:"background_pixel_captures"`
	PixelCaptureRequests    uint64    `json:"pixel_capture_requests"`
	UnverifiedSuccesses     uint64    `json:"unverified_successes"`
	MoveAttempts            uint64    `json:"move_attempts"`
	MoveSuccesses           uint64    `json:"move_successes"`
	MoveFailures            uint64    `json:"move_failures"`
	MoveUserCancelled       uint64    `json:"move_user_cancelled"`
	StaleSnapshotsDropped   uint64    `json:"stale_snapshots_dropped"`
}

// Status is the runtime snapshot exposed by the MenuBar organizer plugin.
type Status struct {
	Enabled               bool             `json:"enabled"`
	Collapsed             bool             `json:"collapsed"`
	TemporaryReveal       bool             `json:"temporary_reveal,omitempty"`
	ExpandMode            string           `json:"expand_mode"` // "tuck_bar" or "inline"
	ExpandTrigger         string           `json:"expand_trigger"`
	HoverDelayMs          int              `json:"hover_delay_ms"`
	AutoCollapse          bool             `json:"auto_collapse"`
	AutoCollapseSec       int              `json:"auto_collapse_sec"`
	SeparatorStyle        string           `json:"separator_style"`
	AlwaysHiddenEnabled   bool             `json:"always_hidden_enabled"`
	AlwaysHiddenCollapsed bool             `json:"always_hidden_collapsed"`
	AlwaysVisible         []string         `json:"always_visible"`
	HiddenItems           []string         `json:"hidden_items"`
	AlwaysHiddenItems     []string         `json:"always_hidden_items"`
	LiveItems             []LiveMenuItem   `json:"live_items,omitempty"`
	Health                HealthState      `json:"health"`
	HealthMessage         string           `json:"health_message,omitempty"`
	ConflictLevel         string           `json:"conflict_level"`
	ConflictDetected      bool             `json:"conflict_detected"`
	ConflictManagers      []string         `json:"conflict_managers,omitempty"`
	ExternalSpacerCount   int              `json:"external_spacer_count"`
	ReadOnlyConflict      bool             `json:"read_only_conflict"`
	BridgeError           string           `json:"bridge_error,omitempty"`
	ScreenCaptureAccess   bool             `json:"screen_capture_access"`
	AccessibilityTrusted  bool             `json:"accessibility_trusted"`
	NativeSpacerOn        bool             `json:"native_spacer_on"`
	SystemDragActive      bool             `json:"system_drag_active"`
	TrayVisible           bool             `json:"tray_visible"`
	FullScreen            bool             `json:"full_screen"`
	MenuBarAutoHide       bool             `json:"menu_bar_auto_hide"`
	SeparatorFound        bool             `json:"separator_found"`
	SeparatorX            int              `json:"separator_x"`
	SeparatorWidth        int              `json:"separator_width"`
	SeparatorOnScreen     bool             `json:"separator_on_screen"`
	SpacerOrderValid      bool             `json:"spacer_order_valid"`
	NotchLeftX            int              `json:"notch_left_x"`
	NotchRightX           int              `json:"notch_right_x"`
	TuckBar               TuckBarState     `json:"tuck_bar"`
	Metrics               TelemetryMetrics `json:"metrics"`
	Generation            uint64           `json:"generation"`
	PendingReconcileCount int                   `json:"pending_reconcile_count,omitempty"`
	PendingReconcileItems []string              `json:"pending_reconcile_items,omitempty"`
	UnmatchedConfigItems  []UnmatchedConfigItem `json:"unmatched_config_items,omitempty"`
	ReconcileDiagnostics  []string              `json:"reconcile_diagnostics,omitempty"`
	LastActionNote        string                `json:"last_action_note,omitempty"`
	LastError             string                `json:"last_error,omitempty"`
}

// UnmatchedConfigItem reports a saved preference entry that could not be matched to a live menu bar item.
type UnmatchedConfigItem struct {
	Key     string  `json:"key"`
	Section Section `json:"section"`
	Reason  string  `json:"reason"` // "not_running_or_not_found", "unstable_positional_key"
}

// ReconcilePlan holds ordered move intents plus unmatched saved preference diagnostics.
type ReconcilePlan struct {
	Intents   []MoveIntent
	Unmatched []UnmatchedConfigItem
}

// SystemDragChange records one verified stable-identity zone/order change from a direct macOS Cmd+Drag.
type SystemDragChange struct {
	ItemKey     string
	Owner       string
	FromSection Section
	ToSection   Section
}

// VisibleLiveItems returns all live macOS menu bar items in the Visible zone, in real left-to-right order.
func (s Status) VisibleLiveItems() []LiveMenuItem {
	out := make([]LiveMenuItem, 0, len(s.LiveItems))
	for _, it := range s.LiveItems {
		if it.Zone == "" || it.Zone == string(SectionVisible) {
			out = append(out, it)
		}
	}
	return out
}

// HiddenLiveItems returns all live macOS menu bar items in the Hidden zone, in real left-to-right order.
func (s Status) HiddenLiveItems() []LiveMenuItem {
	out := make([]LiveMenuItem, 0, len(s.LiveItems))
	for _, it := range s.LiveItems {
		if it.Zone == string(SectionHidden) {
			out = append(out, it)
		}
	}
	return out
}

// AlwaysHiddenLiveItems returns all live macOS menu bar items in the Always-Hidden zone, in real left-to-right order.
func (s Status) AlwaysHiddenLiveItems() []LiveMenuItem {
	out := make([]LiveMenuItem, 0, len(s.LiveItems))
	for _, it := range s.LiveItems {
		if it.Zone == string(SectionAlwaysHidden) {
			out = append(out, it)
		}
	}
	return out
}

// NativeBackend abstracts macOS NSStatusItem / CGWindowList / AX / Icon Capture / Cmd+Drag / Event Queue.
type NativeBackend interface {
	SetController(state ControllerState) error
	ProbeGeometry() (LiveSnapshot, error)
	ResolveAXIdentities(timeoutMs int) (map[uint32]AXIdentity, error)
	CaptureIcons(windowIDs []uint32) (IconCaptureResult, error)
	ClearIconCache()
	CmdDrag(fromX, fromY, toX, toY, steps int) error
	ClickAt(x, y int) error
	IsMouseInBar() bool
	UserIdleMs() int
	WaitEvent(timeoutMs int) (NativeEvent, bool)
	WakeEvents()
}

// WindowMovePlan describes an Ice-style window-anchored move relative to a target anchor window.
type WindowMovePlan struct {
	SrcWindowID         uint32
	OwnerPID            int32
	TargetWindowID      uint32
	PlaceLeft           bool // true = leftOfItem, false = rightOfItem
	TargetLabel         string
	NeedsSpacerAnchor   bool // spacer exists but is 0-width / lacks a usable window anchor
	NeedsAHSpacerAnchor bool // always-hidden spacer exists but is 0-width / lacks a usable window anchor
}

// WindowMoveBackend is an optional capability implemented by backends that support
// Ice-style window-anchored Cmd-down/up moves (works even when off-screen or behind a notch).
type WindowMoveBackend interface {
	MoveWindowAnchored(srcWID uint32, ownerPID int32, targetWID uint32, placeLeft bool) error
}

// MoveOverrideBackend is an optional capability for temporarily narrowing Tuck's own control
// items and materializing a recognizable non-zero spacer anchor during a move transaction.
type MoveOverrideBackend interface {
	SetMoveOverride(active, compactSep, anchorSpacer, anchorAHSpacer bool)
}

// DragPlan describes one verified physical Cmd+Drag gesture.
type DragPlan struct {
	FromX    int
	FromY    int
	ToX      int
	ToY      int
	Steps    int
	UsingAlt bool
}
