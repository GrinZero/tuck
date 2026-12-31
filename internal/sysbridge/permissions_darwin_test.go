//go:build darwin

package sysbridge

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ebitengine/purego"
)

type fileURLPasteboardProbe struct {
	OK           bool     `json:"ok"`
	Wrote        bool     `json:"wrote"`
	HasFileURL   bool     `json:"has_file_url"`
	FileURL      string   `json:"file_url"`
	ResolvedPath string   `json:"resolved_path"`
	Types        []string `json:"types"`
	IconWidth    int      `json:"icon_width"`
	IconHeight   int      `json:"icon_height"`
	Error        string   `json:"error,omitempty"`
}

func TestNativePermissionRequestSymbolsExported(t *testing.T) {
	if err := BridgeError(); err != nil {
		t.Fatalf("libtuck_sys.dylib load failed: %v", err)
	}

	var dylibPath string
	for _, p := range candidatePaths() {
		if _, err := os.Stat(p); err == nil {
			dylibPath = p
			break
		}
	}
	if dylibPath == "" {
		t.Fatalf("could not locate libtuck_sys.dylib in candidatePaths")
	}

	handle, err := purego.Dlopen(dylibPath, purego.RTLD_NOW|purego.RTLD_GLOBAL)
	if err != nil {
		t.Fatalf("dlopen %s: %v", dylibPath, err)
	}

	// Verify all read-only & native Request symbols are exported without invoking real TCC prompts.
	requiredSymbols := []string{
		"tuck_permission_accessibility_trusted",
		"tuck_permission_request_accessibility",
		"tuck_capture_preflight_access",
		"tuck_capture_request_access",
		"tuck_permission_input_monitoring_status",
		"tuck_permission_request_input_monitoring",
		"tuck_app_bundle_path_cstring",
		"tuck_probe_file_url_pasteboard_json",
		"tuck_capture_wait_events",
		"tuck_capture_wake_events",
		"tuck_menubar_clear_ax_cache",
	}
	for _, sym := range requiredSymbols {
		addr, symErr := purego.Dlsym(handle, sym)
		if symErr != nil || addr == 0 {
			t.Errorf("missing expected native symbol %q in %s: %v", sym, dylibPath, symErr)
		}
	}

	// Safe read-only status calls (never mutate TCC or pop alerts).
	_ = AccessibilityTrusted()
	_ = CapturePreflightAccess()
	if st := InputMonitoringStatus(); st < 0 || st > 2 {
		t.Fatalf("InputMonitoringStatus() = %d, want 0, 1, or 2", st)
	}

	// Verify NSCondition-backed blocking wait wakes immediately on CaptureWakeEvents() with zero polling.
	woke := make(chan struct{})
	go func() {
		_, _ = CaptureWaitEvents(-1)
		close(woke)
	}()
	CaptureWakeEvents()
	<-woke
}

func TestIsolatedAppKitFileURLDragPasteboardSerialization(t *testing.T) {
	if err := BridgeError(); err != nil {
		t.Fatalf("libtuck_sys.dylib load failed: %v", err)
	}

	// Build a minimal isolated .app bundle in t.TempDir() so we never touch /Applications/Tuck.app.
	fakeApp := filepath.Join(t.TempDir(), "Tuck.app")
	if err := os.MkdirAll(filepath.Join(fakeApp, "Contents", "MacOS"), 0o755); err != nil {
		t.Fatal(err)
	}

	raw, err := ProbeFileURLPasteboardJSON(fakeApp)
	if err != nil {
		t.Fatalf("ProbeFileURLPasteboardJSON failed: %v", err)
	}
	var res fileURLPasteboardProbe
	if err := json.Unmarshal([]byte(raw), &res); err != nil {
		t.Fatalf("unmarshal pasteboard probe JSON failed: %v\nraw=%s", err, raw)
	}
	if !res.OK || !res.Wrote || !res.HasFileURL {
		t.Fatalf("AppKit private NSPasteboard file-URL serialization failed: %+v (raw=%s)", res, raw)
	}
	if !strings.HasPrefix(res.FileURL, "file://") {
		t.Fatalf("expected file:// URL on pasteboard, got %q", res.FileURL)
	}
	if filepath.Clean(res.ResolvedPath) != filepath.Clean(fakeApp) {
		t.Fatalf("resolved path = %q, want %q", res.ResolvedPath, fakeApp)
	}
	if !slices.Contains(res.Types, "public.file-url") {
		t.Fatalf("expected public.file-url in pasteboard types, got %v", res.Types)
	}
	if !slices.Contains(res.Types, "NSFilenamesPboardType") {
		t.Fatalf("expected NSFilenamesPboardType in pasteboard types, got %v", res.Types)
	}
	if res.IconWidth <= 0 || res.IconHeight <= 0 {
		t.Fatalf("expected valid NSWorkspace iconForFile size, got %dx%d", res.IconWidth, res.IconHeight)
	}
	t.Logf("Verified real AppKit NSPasteboard file-URL payload: types=%v url=%s icon=%dx%d",
		res.Types, res.FileURL, res.IconWidth, res.IconHeight)
}
