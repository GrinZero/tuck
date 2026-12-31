//go:build darwin

package capture

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"

	"github.com/pocketlake/tuck/internal/sysbridge"
)

// HasScreenCapturePermission checks macOS Screen Recording permission without prompting.
func HasScreenCapturePermission() bool {
	return sysbridge.CapturePreflightAccess()
}

// RequestScreenCapturePermission triggers macOS Screen Recording permission dialog if needed.
func RequestScreenCapturePermission() bool {
	return sysbridge.CaptureRequestAccess()
}

// OpenScreenCaptureSettings opens macOS System Settings directly to Screen Recording privacy pane.
func OpenScreenCaptureSettings() error {
	return exec.Command("open", "x-apple.systempreferences:com.apple.preference.security?Privacy_ScreenCapture").Start()
}

// ListSnapWindows enumerates visible standard macOS windows for boundary auto-snapping.
func ListSnapWindows() []WindowBounds {
	raw := sysbridge.CaptureListWindowsJSON()
	var out []WindowBounds
	_ = json.Unmarshal([]byte(raw), &out)
	return out
}

// CopyPNGToClipboard writes PNG bytes directly into NSPasteboard.
func CopyPNGToClipboard(pngBytes []byte) error {
	return sysbridge.CaptureCopyPNGClipboard(pngBytes)
}

// ReadPNGFromClipboard reads PNG image bytes currently stored in NSPasteboard (if any).
func ReadPNGFromClipboard() ([]byte, error) {
	return sysbridge.CaptureReadPNGClipboard()
}

// CopyTextToClipboard writes UTF-8 text (such as "#4CC9FF") to NSPasteboard.
func CopyTextToClipboard(text string) error {
	return sysbridge.CaptureCopyTextClipboard(text)
}

// CaptureFullDisplayPNG captures the primary display silently via macOS screencapture.
func CaptureFullDisplayPNG() ([]byte, error) {
	f, err := os.CreateTemp("", "tuck-capture-*.png")
	if err != nil {
		return nil, fmt.Errorf("create temp capture file: %w", err)
	}
	tmp := f.Name()
	_ = f.Close()
	defer func() { _ = os.Remove(tmp) }()
	cmd := exec.Command("/usr/sbin/screencapture", "-x", "-t", "png", tmp)
	if out, err := cmd.CombinedOutput(); err != nil {
		return nil, fmt.Errorf("screencapture failed: %w (%s)", err, string(out))
	}
	return os.ReadFile(tmp)
}
