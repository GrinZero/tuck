//go:build darwin

package capture

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/GrinZero/tuck/internal/sysbridge"
)

// HasScreenCapturePermission checks macOS Screen Recording permission without prompting.
func HasScreenCapturePermission() bool {
	return sysbridge.CapturePreflightAccess()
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

// CaptureFullDisplayPNG captures the primary display silently via macOS screencapture.
func CaptureFullDisplayPNG() ([]byte, error) {
	tmp := filepath.Join(os.TempDir(), fmt.Sprintf("tuck-capture-%d.png", os.Getpid()))
	defer func() { _ = os.Remove(tmp) }()
	cmd := exec.Command("/usr/sbin/screencapture", "-x", "-t", "png", tmp)
	if out, err := cmd.CombinedOutput(); err != nil {
		return nil, fmt.Errorf("screencapture failed: %w (%s)", err, string(out))
	}
	return os.ReadFile(tmp)
}
