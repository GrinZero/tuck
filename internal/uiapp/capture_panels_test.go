package uiapp

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"github.com/pocketlake/tuck/internal/plugins/capture"
	"github.com/pocketlake/tuck/internal/safety"
)

// Regression test for P1 #6:
// When the native sysbridge fails to load, CaptureWaitEvents returns an error and the
// event loop MUST exit immediately after 1 call instead of busy-spinning at 100% CPU.
func TestNativeCaptureEventLoopExitsOnBridgeErrorWithoutSpin(t *testing.T) {
	var waitCalls atomic.Int64
	done := make(chan struct{})

	stop := startNativeCaptureEventLoop(
		nil,
		func() string { return "" },
		func() string { return "" },
		func(int) (bool, error) {
			if waitCalls.Add(1) == 1 {
				defer close(done)
			}
			return false, errors.New("libtuck_sys.dylib failed to load")
		},
		func() {},
		func(nativeCaptureEvent) {},
		func(nativePinEvent) {},
	)
	defer stop()

	select {
	case <-done:
	case <-time.After(500 * time.Millisecond):
		t.Fatal("timed out waiting for capture event loop error exit")
	}
	time.Sleep(80 * time.Millisecond)
	if got := waitCalls.Load(); got != 1 {
		t.Fatalf("capture event loop spun on bridge error: waitCalls=%d, want 1", got)
	}
}

// Defensive regression test for P1 #6:
// Even if a waiter unexpectedly returns (false, nil) repeatedly with empty queues,
// the 50ms backoff prevents a 100% CPU spin loop.
func TestNativeCaptureEventLoopBackoffOnSpuriousEmptyWake(t *testing.T) {
	var waitCalls atomic.Int64
	stop := startNativeCaptureEventLoop(
		nil,
		func() string { return "" },
		func() string { return "" },
		func(int) (bool, error) {
			waitCalls.Add(1)
			return false, nil
		},
		func() {},
		func(nativeCaptureEvent) {},
		func(nativePinEvent) {},
	)
	time.Sleep(90 * time.Millisecond)
	stop()

	if got := waitCalls.Load(); got > 4 {
		t.Fatalf("capture event loop spun on spurious empty wakeups: waitCalls=%d in 90ms (want <=4)", got)
	}
}

// Regression test for F1 -> F3 in Controller.StartRegionCapture:
// Pressing F1 opens the active capture session; pressing F3 while active MUST pin
// the active annotated selection immediately (never silently ignore or discard annotations),
// close the overlay, and allow a subsequent F3 to work cleanly.
func TestStartRegionCaptureF1ThenF3PinsActiveSession(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	var ctrl *Controller
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		ctrl = NewController(cx, LaunchOptions{
			ConfigPath:        cfgPath,
			SkipTray:          true,
			InitialAppearance: core.AppearanceDark,
			ConflictStatus:    safety.ConflictDaemonStatus{Detected: true},
		})
		return SettingsRootView(cx, ctrl)
	}, nsgotest.Size(1040, 660))

	// Step 1: F1 opens the capture session and user adds an annotation.
	app.PostTest(func() {
		ctrl.StartRegionCapture(false)
		ctrl.CaptureSession.Stack.Add(capture.Annotation{
			Tool:        capture.ToolRect,
			ColorHex:    "#FF5C72",
			StrokeWidth: 3.5,
			Start:       capture.Point2D{X: 10, Y: 10},
			End:         capture.Point2D{X: 120, Y: 80},
		})
		ctrl.CaptureSession.renderPreview()
	})
	app.Settle()

	if !ctrl.CaptureSession.Active.Get() {
		t.Fatalf("expected CaptureSession.Active=true after F1 StartRegionCapture(false)")
	}
	if got := len(ctrl.CaptureStatus.Get().Pins); got != 0 {
		t.Fatalf("expected 0 pins before F3, got %d", got)
	}

	// Calling F1 again while active must not wipe the in-progress session or annotations.
	app.PostTest(func() {
		ctrl.StartRegionCapture(false)
	})
	app.Settle()
	if !ctrl.CaptureSession.Active.Get() || len(ctrl.CaptureSession.Stack.Items) != 1 {
		t.Fatalf("second F1 unexpectedly reset active session: active=%v annotations=%d",
			ctrl.CaptureSession.Active.Get(), len(ctrl.CaptureSession.Stack.Items))
	}

	// Step 2: Press F3 while F1 session is active => MUST pin the active session and close overlay.
	app.PostTest(func() {
		ctrl.StartRegionCapture(true)
	})
	app.Settle()

	if ctrl.CaptureSession.Active.Get() {
		t.Fatalf("expected CaptureSession.Active=false after F1->F3 pin")
	}
	pins := ctrl.CaptureStatus.Get().Pins
	if len(pins) != 1 {
		t.Fatalf("expected 1 pin after F1->F3, got %d", len(pins))
	}
	if len(pins[0].PNGData) == 0 {
		t.Fatalf("expected non-empty PNGData on pinned item")
	}

	// Step 3: Pressing F3 again after overlay closed starts a fresh direct pin cleanly.
	app.PostTest(func() {
		ctrl.StartRegionCapture(true)
	})
	app.Settle()

	if got := len(ctrl.CaptureStatus.Get().Pins); got != 2 {
		t.Fatalf("expected 2 pins after subsequent F3, got %d", got)
	}
}

// Regression test: pressing F3 directly inside CaptureOverlayView pins the active selection.
func TestCaptureOverlayViewF3KeyPinsActiveSession(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	var ctrl *Controller
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		ctrl = NewController(cx, LaunchOptions{
			ConfigPath:        cfgPath,
			SkipTray:          true,
			InitialAppearance: core.AppearanceDark,
			ConflictStatus:    safety.ConflictDaemonStatus{Detected: true},
		})
		ctrl.OpenCaptureOverlayDemo()
		return CaptureOverlayView(cx, ctrl)
	}, nsgotest.Size(960, 640))

	if !ctrl.CaptureSession.Active.Get() {
		t.Fatalf("expected CaptureSession.Active=true after OpenCaptureOverlayDemo")
	}
	app.Key("f3")
	app.Settle()

	if ctrl.CaptureSession.Active.Get() {
		t.Fatalf("expected CaptureSession.Active=false after pressing F3 in CaptureOverlayView")
	}
	if got := len(ctrl.CaptureStatus.Get().Pins); got != 1 {
		t.Fatalf("expected 1 pin after F3 keypress in CaptureOverlayView, got %d", got)
	}
}

// End-to-end Go controller event handler verification for native F1->F3 "pin" event:
// reads temp PNG emitted by libtuck_sys, removes the temp file, and registers a PinItem.
func TestNativeCapturePinEventCreatesPinAndDeletesTempPNG(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	var ctrl *Controller
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		ctrl = NewController(cx, LaunchOptions{
			ConfigPath:        cfgPath,
			SkipTray:          true,
			InitialAppearance: core.AppearanceDark,
			ConflictStatus:    safety.ConflictDaemonStatus{Detected: true},
		})
		return SettingsRootView(cx, ctrl)
	}, nsgotest.Size(1040, 660))

	img := image.NewRGBA(image.Rect(0, 0, 240, 160))
	for y := 0; y < 160; y++ {
		for x := 0; x < 240; x++ {
			img.SetRGBA(x, y, color.RGBA{R: 76, G: 201, B: 255, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode test png: %v", err)
	}
	tmpPNG := filepath.Join(t.TempDir(), "f1-f3-pin.png")
	if err := os.WriteFile(tmpPNG, buf.Bytes(), 0o600); err != nil {
		t.Fatalf("write temp png: %v", err)
	}

	app.PostTest(func() {
		ctrl.handleNativeCaptureEvent(nativeCaptureEvent{
			Action:   "pin",
			PNGPath:  tmpPNG,
			LogicalW: 120,
			LogicalH: 80,
			PixelW:   240,
			PixelH:   160,
			ScreenX:  100,
			ScreenY:  200,
			Title:    "F1后按F3测试",
		})
	})
	app.Settle()

	if _, err := os.Stat(tmpPNG); !os.IsNotExist(err) {
		t.Fatalf("expected temp PNG %s to be deleted after handleNativeCaptureEvent", tmpPNG)
	}
	pins := ctrl.CaptureStatus.Get().Pins
	if len(pins) != 1 {
		t.Fatalf("expected 1 pin created from native pin event, got %d", len(pins))
	}
	p := pins[0]
	if p.Width != 120 || p.Height != 80 || p.PixelW != 240 || p.PixelH != 160 || !p.HasOrigin {
		t.Fatalf("unexpected pin geometry: %+v", p)
	}
	if p.Title != "F1后按F3测试" {
		t.Fatalf("pin title = %q, want %q", p.Title, "F1后按F3测试")
	}
}
