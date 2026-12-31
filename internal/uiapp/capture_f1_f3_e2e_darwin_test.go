//go:build darwin

package uiapp_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"github.com/pocketlake/tuck/internal/safety"
	"github.com/pocketlake/tuck/internal/sysbridge"
	"github.com/pocketlake/tuck/internal/uiapp"
)

type captureF1F3TransitionReport struct {
	OK                                   bool   `json:"ok"`
	Error                                string `json:"error,omitempty"`
	F1SelectedThenF3GlobalHotkey         bool   `json:"f1_selected_then_f3_global_hotkey"`
	F1SelectedThenF3NoUAFAndDealloc      bool   `json:"f1_selected_then_f3_no_uaf_and_dealloc"`
	F1SelectingThenF3UpgradesDirectPin   bool   `json:"f1_selecting_then_f3_upgrades_direct_pin"`
	F1StartingInflightThenF3UpgradesPend bool   `json:"f1_starting_inflight_then_f3_upgrades_pending"`
	F1SelectedThenF3KeyDownFallback      bool   `json:"f1_selected_then_f3_keydown_fallback"`
	F3SelectingThenF1DowngradesRegion    bool   `json:"f3_selecting_then_f1_downgrades_region"`
	F1DrawingThenF3CommitsAndPins        bool   `json:"f1_drawing_then_f3_commits_and_pins"`
	F1StartingF3EscCancelThenFreshF1     bool   `json:"f1_starting_f3_esc_cancel_then_fresh_f1"`
	StartupCancelBeforeMainClearsStale   bool   `json:"startup_cancel_before_main_work_clears_stale"`
}

// TestCaptureVerifyF1F3TransitionBridgeSafeWithoutNSApp verifies the native verification
// symbol loads cleanly from libtuck_sys.dylib and never deadlocks or crashes when called
// under headless `go test -race` without an active AppKit NSApp main runloop.
func TestCaptureVerifyF1F3TransitionBridgeSafeWithoutNSApp(t *testing.T) {
	raw, err := sysbridge.CaptureVerifyF1F3TransitionJSON()
	if err != nil {
		t.Fatalf("CaptureVerifyF1F3TransitionJSON bridge error: %v", err)
	}
	var rep captureF1F3TransitionReport
	if err := json.Unmarshal([]byte(raw), &rep); err != nil {
		t.Fatalf("CaptureVerifyF1F3TransitionJSON returned invalid JSON: %v raw=%q", err, raw)
	}
	if !rep.OK && rep.Error == "" {
		t.Fatalf("expected non-empty error when ok=false in headless test, raw=%s", raw)
	}
}

// TestRealAppKitCaptureOverlayF1ThenF3Transitions runs inside a real isolated macOS AppKit host
// (`TUCK_LIVE_CAPTURE_E2E=1 nsgo test -target macos -v -run TestRealAppKitCaptureOverlayF1ThenF3Transitions ./internal/uiapp`)
// without touching /Applications/Tuck.app, stealing focus, or needing Screen Recording prompts.
// It exercises the real production TuckCaptureOverlayWindow, TuckCaptureOverlayView,
// tuck_capture_overlay_start(), mouse/keyboard NSEvents, and event queue across all 6 F1/F3 paths.
func TestRealAppKitCaptureOverlayF1ThenF3Transitions(t *testing.T) {
	if os.Getenv("TUCK_LIVE_CAPTURE_E2E") != "1" {
		t.Skip("set TUCK_LIVE_CAPTURE_E2E=1 with `nsgo test -target macos` to run live AppKit F1->F3 E2E verification")
	}

	pluginsDir, err := filepath.Abs(filepath.Join("..", "..", "plugins"))
	if err != nil {
		t.Fatal(err)
	}

	var ctrl *uiapp.Controller
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		ctrl = uiapp.NewController(cx, uiapp.LaunchOptions{
			ConfigPath:        filepath.Join(t.TempDir(), "cfg.json"),
			PluginDirs:        []string{pluginsDir},
			SkipTray:          true,
			InitialAppearance: core.AppearanceDark,
			ConflictStatus:    safety.ConflictDaemonStatus{Detected: true},
		})
		return uiapp.SettingsRootView(cx, ctrl)
	}, nsgotest.Size(1040, 660))
	app.Settle()

	var raw string
	var callErr error
	app.PostTest(func() {
		raw, callErr = sysbridge.CaptureVerifyF1F3TransitionJSON()
	})
	app.Settle()

	if callErr != nil {
		t.Fatalf("CaptureVerifyF1F3TransitionJSON failed: %v", callErr)
	}
	var rep captureF1F3TransitionReport
	if err := json.Unmarshal([]byte(raw), &rep); err != nil {
		t.Fatalf("invalid JSON from CaptureVerifyF1F3TransitionJSON: %v raw=%q", err, raw)
	}
	t.Logf("live AppKit F1->F3 report: %s", raw)
	if !rep.OK {
		t.Fatalf("live AppKit F1->F3 verification failed: %+v", rep)
	}
	if !rep.F1SelectedThenF3GlobalHotkey ||
		!rep.F1SelectedThenF3NoUAFAndDealloc ||
		!rep.F1SelectingThenF3UpgradesDirectPin ||
		!rep.F1StartingInflightThenF3UpgradesPend ||
		!rep.F1SelectedThenF3KeyDownFallback ||
		!rep.F3SelectingThenF1DowngradesRegion ||
		!rep.F1DrawingThenF3CommitsAndPins ||
		!rep.F1StartingF3EscCancelThenFreshF1 ||
		!rep.StartupCancelBeforeMainClearsStale {
		t.Fatalf("not all F1->F3 transitions succeeded: %+v", rep)
	}
}
