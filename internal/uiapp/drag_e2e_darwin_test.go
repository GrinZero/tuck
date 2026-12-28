//go:build darwin

package uiapp_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"github.com/pocketlake/tuck/internal/sysbridge"
	"github.com/pocketlake/tuck/internal/uiapp"
)

type liveCapsuleDragReport struct {
	OK                                bool     `json:"ok"`
	Error                             string   `json:"error,omitempty"`
	TestID                            string   `json:"test_id"`
	CapsuleClass                      string   `json:"capsule_class"`
	HitClass                          string   `json:"hit_class"`
	HitID                             string   `json:"hit_id"`
	BeginDragCalled                   bool     `json:"begin_drag_called"`
	CalledSynchronouslyInMouseDragged bool     `json:"called_synchronously_in_mouse_dragged"`
	EventType                         int      `json:"event_type"`
	SessionCreated                    bool     `json:"session_created"`
	ItemCount                         int      `json:"item_count"`
	SourceConformsNSDraggingSource    bool     `json:"source_conforms_nsdraggingsource"`
	SourceMaskOutsideApp              uint64   `json:"source_mask_outside_app"`
	HasCopy                           bool     `json:"has_copy"`
	HasLink                           bool     `json:"has_link"`
	HasGeneric                        bool     `json:"has_generic"`
	HasMove                           bool     `json:"has_move"`
	PasteboardTypes                   []string `json:"pasteboard_types"`
	FileURL                           string   `json:"file_url"`
	Filenames                         []string `json:"filenames"`
	ResolvedAppPath                   string   `json:"resolved_app_path"`
	DropTargetEnteredOp               uint64   `json:"drop_target_entered_op"`
	DropTargetAccepted                bool     `json:"drop_target_accepted"`
	DroppedAppPath                    string   `json:"dropped_app_path"`
}

// TestRealAppKitWindowCapsuleDragToSystemSettingsTarget runs inside a real macOS AppKit NSWindow
// (`TUCK_LIVE_DRAG_E2E=1 nsgo test -target macos -v -run TestRealAppKitWindowCapsuleDragToSystemSettingsTarget ./internal/uiapp`)
// and proves end-to-end (without moving the physical cursor or touching /Applications/Tuck.app or TCC) that:
//  1. Pressing & dragging each Tuck.app capsule by just 4pt synchronously invokes AppKit
//     -[NSView beginDraggingSessionWithItems:event:source:] inside mouseDragged: (NSEventTypeLeftMouseDragged == 6),
//     never waiting for mouseUp/click and never misfiring OnPress.
//  2. AppKit creates a real non-nil NSDraggingSession whose NSDraggingSource mask includes
//     Copy | Link | Generic (0x7) and excludes Move.
//  3. session.draggingPasteboard carries both public.file-url and NSFilenamesPboardType pointing to
//     the real .app bundle, and a real System-Settings-identical NSDraggingDestination view accepts it.
func TestRealAppKitWindowCapsuleDragToSystemSettingsTarget(t *testing.T) {
	if os.Getenv("TUCK_LIVE_DRAG_E2E") != "1" {
		t.Skip("set TUCK_LIVE_DRAG_E2E=1 with `nsgo test -target macos` to run live AppKit NSWindow drag E2E verification")
	}

	pluginsDir, err := filepath.Abs(filepath.Join("..", "..", "plugins"))
	if err != nil {
		t.Fatal(err)
	}

	// Create a real isolated .app bundle in t.TempDir() so we never touch /Applications/Tuck.app.
	fakeApp := filepath.Join(t.TempDir(), "Tuck.app")
	if err := os.MkdirAll(filepath.Join(fakeApp, "Contents", "MacOS"), 0o755); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name     string
		page     uiapp.PageID
		tab      uiapp.WorkspaceTab
		demoDPI  string
		openSet  bool
		capsule  string
	}{
		{
			name:    "TopTCCBannerCapsule",
			page:    uiapp.PageOverview,
			capsule: "tcc-drag-app-capsule",
		},
		{
			name:    "MouseDPIPermissionCardCapsule",
			page:    uiapp.PageMouseDPI,
			tab:     uiapp.TabMouseDPI,
			demoDPI: "tcc-denied",
			capsule: "dpi-drag-app-capsule",
		},
		{
			name:    "GlobalSettingsSheetCapsule",
			page:    uiapp.PageOverview,
			openSet: true,
			capsule: "settings-drag-app-capsule",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			snap := makeAcceptanceThreeZoneSnapshot(true)
			snap.AccessibilityTrusted = false
			snap.ScreenCaptureAccess = false
			fb := &uiFakeMenuBarBackend{snap: snap}

			var revealCalls atomic.Int32
			var ctrl *uiapp.Controller
			app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
				ctrl = uiapp.NewController(cx, uiapp.LaunchOptions{
					ConfigPath:        filepath.Join(t.TempDir(), "cfg.json"),
					PluginDirs:        []string{pluginsDir},
					SkipTray:          true,
					InitialAppearance: core.AppearanceDark,
					InitialPage:       tc.page,
					InitialTab:        tc.tab,
					DemoDPIState:      tc.demoDPI,
					MenuBarBackend:    fb,
					AppBundlePath:     fakeApp,
					PermissionProbe: func(p core.Permission) (core.PermissionStatus, bool) {
						if p == core.PermissionAccessibility || p == core.PermissionInputMonitoring {
							return core.PermissionDenied, true
						}
						return core.PermissionUnknown, false
					},
					ScreenCaptureProbe: func() bool { return false },
					AppRevealer: func(string) {
						revealCalls.Add(1)
					},
				})
				if tc.openSet {
					ctrl.ShowSettings.Set(true)
				}
				return uiapp.SettingsRootView(cx, ctrl)
			}, nsgotest.Size(1040, 660))
			app.Settle()

			if app.Find("id:"+tc.capsule) == nil {
				t.Fatalf("expected capsule id:%s to be mounted", tc.capsule)
			}

			// First-frame drag: move by just 4pt horizontally (past 3pt PanActivation).
			raw, err := sysbridge.VerifyLiveCapsuleDragJSON(tc.capsule, 4, 0)
			if err != nil {
				t.Fatalf("VerifyLiveCapsuleDragJSON(%s) error: %v", tc.capsule, err)
			}
			t.Logf("[%s] live AppKit drag report: %s", tc.capsule, raw)

			var rep liveCapsuleDragReport
			if err := json.Unmarshal([]byte(raw), &rep); err != nil {
				t.Fatalf("unmarshal live drag report: %v\nraw=%s", err, raw)
			}
			if !rep.OK {
				t.Fatalf("live AppKit drag verification failed: %+v", rep)
			}
			if !rep.BeginDragCalled || !rep.CalledSynchronouslyInMouseDragged {
				t.Fatalf("expected synchronous beginDraggingSessionWithItems inside mouseDragged:, got %+v", rep)
			}
			if rep.EventType != 6 { // NSEventTypeLeftMouseDragged == 6
				t.Fatalf("expected NSEventTypeLeftMouseDragged (6), got %d", rep.EventType)
			}
			if !rep.SessionCreated || rep.ItemCount != 1 {
				t.Fatalf("expected real NSDraggingSession with 1 item, got session=%v items=%d", rep.SessionCreated, rep.ItemCount)
			}
			if !rep.SourceConformsNSDraggingSource {
				t.Fatalf("expected drag source to conform to NSDraggingSource")
			}
			if !rep.HasCopy || !rep.HasLink || !rep.HasGeneric || rep.HasMove {
				t.Fatalf("unexpected source operation mask 0x%x (copy=%v link=%v generic=%v move=%v), want Copy|Link|Generic without Move",
					rep.SourceMaskOutsideApp, rep.HasCopy, rep.HasLink, rep.HasGeneric, rep.HasMove)
			}
			if !slices.Contains(rep.PasteboardTypes, "public.file-url") || !slices.Contains(rep.PasteboardTypes, "NSFilenamesPboardType") {
				t.Fatalf("pasteboard missing System Settings required types: %v", rep.PasteboardTypes)
			}
			if !strings.HasPrefix(rep.FileURL, "file://") || filepath.Clean(rep.ResolvedAppPath) != filepath.Clean(fakeApp) {
				t.Fatalf("unexpected file URL %q / resolved %q, want %q", rep.FileURL, rep.ResolvedAppPath, fakeApp)
			}
			if !rep.DropTargetAccepted || filepath.Clean(rep.DroppedAppPath) != filepath.Clean(fakeApp) {
				t.Fatalf("System-Settings-identical drop target rejected drag: accepted=%v path=%q want=%q",
					rep.DropTargetAccepted, rep.DroppedAppPath, fakeApp)
			}

			// Give AppKit a brief moment to settle and confirm dragging NEVER triggered OnPress (RevealAppInFinder).
			time.Sleep(50 * time.Millisecond)
			app.Settle()
			if got := revealCalls.Load(); got != 0 {
				t.Fatalf("dragging capsule accidentally triggered OnPress RevealAppInFinder %d time(s)", got)
			}
		})
	}
}
