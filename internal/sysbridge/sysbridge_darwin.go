//go:build darwin

package sysbridge

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
)

var (
	loadOnce sync.Once
	loadErr  error

	fnIOPMAcquire   func(assertionType, reason string, outID *uint32) int32
	fnIOPMRelease   func(assertionID uint32) int32
	fnIOPSReadPower func(hasBattery, percent, onAC *int32)

	fnMenuBarSetCtrl       func(enabled, collapsed int32, style, trigger string)
	fnMenuBarSetCtrlV2     func(enabled, hiddenCollapsed, alwaysHiddenEnabled, alwaysHiddenCollapsed, showDragMarkers int32, style, trigger string, hoverDelayMs int32, generation uint64)
	fnMenuBarSanitizePos   func()
	fnMenuBarListJSON      func() uintptr
	fnMenuBarListJSONEx    func(includeIcons int32) uintptr
	fnMenuBarProbeGeomJSON func() uintptr
	fnMenuBarResolveAXJSON func(timeoutMs int32) uintptr
	fnMenuBarClearAXCache  func()
	fnMenuBarCaptureIcons  func(widsCSV string) uintptr
	fnMenuBarClearIcons    func()
	fnMenuBarWaitEventJSON func(timeoutMs int32) uintptr
	fnMenuBarWakeEvents    func()
	fnMenuBarTrigSeq       func() uint64
	fnMenuBarMouseInBar    func() int32
	fnMenuBarUserIdleMs    func() int32
	fnMenuBarCmdDrag       func(fromX, toX int32) int32
	fnMenuBarCmdDragEx     func(fromX, fromY, toX, toY, steps int32) int32
	fnMenuBarClickAt       func(x, y int32) int32
	fnCapturePreflight    func() int32
	fnCaptureRequest      func() int32
	fnCaptureListJSON     func() uintptr
	fnCaptureCopyPNG      func(ptr uintptr, length uint64) int32
	fnCaptureCopyText     func(text string) int32
	fnCaptureReadPNG      func(outLen *uint64) uintptr
	fnFreeCString         func(ptr uintptr)
	fnFreeBuffer          func(ptr uintptr)
	fnOverlayStart        func(directPin, isDark, autoSnap int32, defaultTool, defaultColor string, defaultStroke int32) int32
	fnOverlaySetDark      func(isDark int32)
	fnOverlayClose        func()
	fnOverlayIsActive     func() int32
	fnOverlayPollEvent    func() uintptr
	fnPinShow             func(pinID, title string, pngPtr uintptr, pngLen uint64, logicalW, logicalH int32, screenX, screenY float64, hasOrigin, scalePct, opacityPct, isDark int32) int32
	fnPinUpdate           func(pinID string, visible, scalePct, opacityPct, isDark int32)
	fnPinSetAllDark       func(isDark int32)
	fnPinClose            func(pinID string)
	fnPinCloseAll         func()
	fnPinPollEvent        func() uintptr
	fnCaptureWaitEvents   func(timeoutMs int32) int32
	fnCaptureWakeEvents   func()

	fnPermAXTrusted      func() int32
	fnPermAXRequest      func() int32
	fnPermIMStatus       func() int32
	fnPermIMRequest      func() int32
	fnAppBundlePath        func() uintptr
	fnProbeFileURLPBJSON   func(path string) uintptr
	fnInstallAppDragSource func() int32
	fnVerifyLiveCapsuleDrg func(testID string, dx, dy float64) uintptr
)

func candidatePaths() []string {
	archDir := "macos-arm64"
	if runtime.GOARCH == "amd64" {
		archDir = "macos-x64"
	}
	rel := filepath.Join("tuck-sys", "lib", archDir, "libtuck_sys.dylib")
	var out []string
	if envDir := os.Getenv("TUCK_PLUGINS_DIR"); envDir != "" {
		out = append(out, filepath.Join(envDir, rel))
	}
	if exe, err := os.Executable(); err == nil {
		exeDir := filepath.Dir(exe)
		out = append(out,
			filepath.Join(exeDir, "..", "Resources", "plugins", rel),
			filepath.Join(exeDir, "plugins", rel),
		)
	}
	if wd, err := os.Getwd(); err == nil {
		cur := wd
		for i := 0; i < 5; i++ {
			out = append(out, filepath.Join(cur, "plugins", rel))
			parent := filepath.Dir(cur)
			if parent == cur {
				break
			}
			cur = parent
		}
	}
	return out
}

func ensureLoaded() error {
	loadOnce.Do(func() {
		var lib uintptr
		var lastErr error
		for _, p := range candidatePaths() {
			if _, err := os.Stat(p); err != nil {
				continue
			}
			h, err := purego.Dlopen(p, purego.RTLD_NOW|purego.RTLD_GLOBAL)
			if err == nil {
				lib = h
				break
			}
			lastErr = err
		}
		if lib == 0 {
			if lastErr != nil {
				loadErr = fmt.Errorf("dlopen libtuck_sys.dylib: %w", lastErr)
			} else {
				loadErr = fmt.Errorf("libtuck_sys.dylib not found (run ./scripts/build-plugins.sh)")
			}
			return
		}
		purego.RegisterLibFunc(&fnIOPMAcquire, lib, "tuck_iopm_acquire")
		purego.RegisterLibFunc(&fnIOPMRelease, lib, "tuck_iopm_release")
		purego.RegisterLibFunc(&fnIOPSReadPower, lib, "tuck_iops_read_power")
		purego.RegisterLibFunc(&fnMenuBarSetCtrl, lib, "tuck_menubar_set_controller")
		purego.RegisterLibFunc(&fnMenuBarSetCtrlV2, lib, "tuck_menubar_set_controller_v2")
		purego.RegisterLibFunc(&fnMenuBarSanitizePos, lib, "tuck_menubar_sanitize_positions")
		purego.RegisterLibFunc(&fnMenuBarListJSON, lib, "tuck_menubar_list_items_json")
		purego.RegisterLibFunc(&fnMenuBarListJSONEx, lib, "tuck_menubar_list_items_json_ex")
		purego.RegisterLibFunc(&fnMenuBarProbeGeomJSON, lib, "tuck_menubar_probe_geometry_json")
		purego.RegisterLibFunc(&fnMenuBarResolveAXJSON, lib, "tuck_menubar_resolve_ax_json")
		purego.RegisterLibFunc(&fnMenuBarClearAXCache, lib, "tuck_menubar_clear_ax_cache")
		purego.RegisterLibFunc(&fnMenuBarCaptureIcons, lib, "tuck_menubar_capture_icons_json")
		purego.RegisterLibFunc(&fnMenuBarClearIcons, lib, "tuck_menubar_clear_icon_cache")
		purego.RegisterLibFunc(&fnMenuBarWaitEventJSON, lib, "tuck_menubar_wait_event_json")
		purego.RegisterLibFunc(&fnMenuBarWakeEvents, lib, "tuck_menubar_wake_events")
		purego.RegisterLibFunc(&fnMenuBarTrigSeq, lib, "tuck_menubar_trigger_seq")
		purego.RegisterLibFunc(&fnMenuBarMouseInBar, lib, "tuck_menubar_is_mouse_in_bar")
		purego.RegisterLibFunc(&fnMenuBarUserIdleMs, lib, "tuck_menubar_user_idle_ms")
		purego.RegisterLibFunc(&fnMenuBarCmdDrag, lib, "tuck_menubar_cmd_drag")
		purego.RegisterLibFunc(&fnMenuBarCmdDragEx, lib, "tuck_menubar_cmd_drag_ex")
		purego.RegisterLibFunc(&fnMenuBarClickAt, lib, "tuck_menubar_click_at")
		purego.RegisterLibFunc(&fnCapturePreflight, lib, "tuck_capture_preflight_access")
		purego.RegisterLibFunc(&fnCaptureRequest, lib, "tuck_capture_request_access")
		purego.RegisterLibFunc(&fnCaptureListJSON, lib, "tuck_capture_list_windows_json")
		purego.RegisterLibFunc(&fnCaptureCopyPNG, lib, "tuck_capture_copy_png_clipboard")
		purego.RegisterLibFunc(&fnCaptureCopyText, lib, "tuck_capture_copy_text_clipboard")
		purego.RegisterLibFunc(&fnCaptureReadPNG, lib, "tuck_capture_read_png_clipboard")
		purego.RegisterLibFunc(&fnFreeCString, lib, "tuck_free_cstring")
		purego.RegisterLibFunc(&fnFreeBuffer, lib, "tuck_free_buffer")
		purego.RegisterLibFunc(&fnOverlayStart, lib, "tuck_capture_overlay_start")
		purego.RegisterLibFunc(&fnOverlaySetDark, lib, "tuck_capture_overlay_set_dark")
		purego.RegisterLibFunc(&fnOverlayClose, lib, "tuck_capture_overlay_close")
		purego.RegisterLibFunc(&fnOverlayIsActive, lib, "tuck_capture_overlay_is_active")
		purego.RegisterLibFunc(&fnOverlayPollEvent, lib, "tuck_capture_overlay_poll_event_json")
		purego.RegisterLibFunc(&fnPinShow, lib, "tuck_pin_show")
		purego.RegisterLibFunc(&fnPinUpdate, lib, "tuck_pin_update")
		purego.RegisterLibFunc(&fnPinSetAllDark, lib, "tuck_pin_set_all_dark")
		purego.RegisterLibFunc(&fnPinClose, lib, "tuck_pin_close")
		purego.RegisterLibFunc(&fnPinCloseAll, lib, "tuck_pin_close_all")
		purego.RegisterLibFunc(&fnPinPollEvent, lib, "tuck_pin_poll_event_json")
		purego.RegisterLibFunc(&fnCaptureWaitEvents, lib, "tuck_capture_wait_events")
		purego.RegisterLibFunc(&fnCaptureWakeEvents, lib, "tuck_capture_wake_events")
		purego.RegisterLibFunc(&fnPermAXTrusted, lib, "tuck_permission_accessibility_trusted")
		purego.RegisterLibFunc(&fnPermAXRequest, lib, "tuck_permission_request_accessibility")
		purego.RegisterLibFunc(&fnPermIMStatus, lib, "tuck_permission_input_monitoring_status")
		purego.RegisterLibFunc(&fnPermIMRequest, lib, "tuck_permission_request_input_monitoring")
		purego.RegisterLibFunc(&fnAppBundlePath, lib, "tuck_app_bundle_path_cstring")
		purego.RegisterLibFunc(&fnProbeFileURLPBJSON, lib, "tuck_probe_file_url_pasteboard_json")
		purego.RegisterLibFunc(&fnInstallAppDragSource, lib, "tuck_drag_install_app_source_support")
		purego.RegisterLibFunc(&fnVerifyLiveCapsuleDrg, lib, "tuck_verify_live_capsule_drag_json")
	})
	return loadErr
}

func cstrToGoAndFree(ptr uintptr) string {
	if ptr == 0 {
		return ""
	}
	defer func() {
		if fnFreeCString != nil {
			fnFreeCString(ptr)
		}
	}()
	// Cap at 8MB so base64-encoded real menu bar PNG icons are never truncated.
	// Scan strictly within 4KB page boundaries via SIMD-accelerated bytes.IndexByte
	// and copy once directly into a single strings.Builder allocation.
	const maxLen = 8 << 20
	var total int
	for total < maxLen {
		cur := ptr + uintptr(total)
		pageRem := 4096 - int(cur&4095)
		chunk := min(pageRem, maxLen-total)
		slice := unsafe.Slice((*byte)(unsafe.Pointer(cur)), chunk)
		if idx := bytes.IndexByte(slice, 0); idx >= 0 {
			total += idx
			break
		}
		total += chunk
	}
	if total == 0 {
		return ""
	}
	var b strings.Builder
	b.Grow(total)
	b.Write(unsafe.Slice((*byte)(unsafe.Pointer(ptr)), total))
	return b.String()
}

func IOPMAcquire(assertionType, reason string) (uint32, error) {
	if err := ensureLoaded(); err != nil {
		return 0, err
	}
	var outID uint32
	rc := fnIOPMAcquire(assertionType, reason, &outID)
	if rc != 0 {
		return 0, fmt.Errorf("IOPMAssertionCreateWithName returned 0x%x", uint32(rc))
	}
	return outID, nil
}

func IOPMRelease(assertionID uint32) error {
	if assertionID == 0 {
		return nil
	}
	if err := ensureLoaded(); err != nil {
		return err
	}
	rc := fnIOPMRelease(assertionID)
	if rc != 0 {
		return fmt.Errorf("IOPMAssertionRelease returned 0x%x", uint32(rc))
	}
	return nil
}

func IOPSReadPower() (hasBattery bool, percent int, onAC bool) {
	if err := ensureLoaded(); err != nil {
		return false, 100, true
	}
	var hb, pct, ac int32
	fnIOPSReadPower(&hb, &pct, &ac)
	return hb != 0, int(pct), ac != 0
}

// BridgeError returns any dlopen/symbol load error from libtuck_sys.dylib so callers never silently swallow failures.
func BridgeError() error {
	return ensureLoaded()
}

func MenuBarSetController(enabled, collapsed bool, style, trigger string) {
	if err := ensureLoaded(); err != nil {
		return
	}
	fnMenuBarSetCtrl(boolToInt32(enabled), boolToInt32(collapsed), style, trigger)
}

func MenuBarSetControllerV2(enabled, hiddenCollapsed, alwaysHiddenEnabled, alwaysHiddenCollapsed, showDragMarkers bool, style, trigger string, hoverDelayMs int, generation uint64) error {
	if err := ensureLoaded(); err != nil {
		return err
	}
	fnMenuBarSetCtrlV2(
		boolToInt32(enabled),
		boolToInt32(hiddenCollapsed),
		boolToInt32(alwaysHiddenEnabled),
		boolToInt32(alwaysHiddenCollapsed),
		boolToInt32(showDragMarkers),
		style,
		trigger,
		int32(hoverDelayMs),
		generation,
	)
	return nil
}

func MenuBarSanitizePositions() {
	if err := ensureLoaded(); err != nil || fnMenuBarSanitizePos == nil {
		return
	}
	fnMenuBarSanitizePos()
}

func MenuBarProbeGeometryJSON() (string, error) {
	if err := ensureLoaded(); err != nil {
		return "", err
	}
	return cstrToGoAndFree(fnMenuBarProbeGeomJSON()), nil
}

func MenuBarResolveAXJSON(timeoutMs int) (string, error) {
	if err := ensureLoaded(); err != nil {
		return "", err
	}
	return cstrToGoAndFree(fnMenuBarResolveAXJSON(int32(timeoutMs))), nil
}

func MenuBarClearAXCache() {
	if err := ensureLoaded(); err != nil || fnMenuBarClearAXCache == nil {
		return
	}
	fnMenuBarClearAXCache()
}

func MenuBarCaptureIconsJSON(widsCSV string) (string, error) {
	if err := ensureLoaded(); err != nil {
		return "", err
	}
	return cstrToGoAndFree(fnMenuBarCaptureIcons(widsCSV)), nil
}

func MenuBarClearIconCache() {
	if err := ensureLoaded(); err != nil || fnMenuBarClearIcons == nil {
		return
	}
	fnMenuBarClearIcons()
}

func MenuBarWaitEventJSON(timeoutMs int) (string, error) {
	if err := ensureLoaded(); err != nil {
		return "", err
	}
	return cstrToGoAndFree(fnMenuBarWaitEventJSON(int32(timeoutMs))), nil
}

func MenuBarWakeEvents() {
	if err := ensureLoaded(); err != nil || fnMenuBarWakeEvents == nil {
		return
	}
	fnMenuBarWakeEvents()
}

func MenuBarListItemsJSON() string {
	return MenuBarListItemsJSONEx(true)
}

func MenuBarListItemsJSONEx(includeIcons bool) string {
	if err := ensureLoaded(); err != nil {
		return `{"screen_capture_access":false,"accessibility_trusted":false,"items":[]}`
	}
	if fnMenuBarListJSONEx != nil {
		return cstrToGoAndFree(fnMenuBarListJSONEx(boolToInt32(includeIcons)))
	}
	return cstrToGoAndFree(fnMenuBarListJSON())
}

func MenuBarTriggerSeq() uint64 {
	if err := ensureLoaded(); err != nil {
		return 0
	}
	return fnMenuBarTrigSeq()
}

func MenuBarIsMouseInBar() bool {
	if err := ensureLoaded(); err != nil || fnMenuBarMouseInBar == nil {
		return false
	}
	return fnMenuBarMouseInBar() != 0
}

// MenuBarUserIdleMs returns milliseconds since the last hardware mouse/keyboard event,
// or 0 if any mouse button or modifier key is currently held (or if the bridge failed to load).
func MenuBarUserIdleMs() int {
	if err := ensureLoaded(); err != nil || fnMenuBarUserIdleMs == nil {
		return 0
	}
	return int(fnMenuBarUserIdleMs())
}

func MenuBarCmdDrag(fromX, toX int) error {
	return MenuBarCmdDragEx(fromX, 16, toX, 16, 10)
}

func MenuBarCmdDragEx(fromX, fromY, toX, toY, steps int) error {
	if err := ensureLoaded(); err != nil {
		return err
	}
	var rc int32
	if fnMenuBarCmdDragEx != nil {
		rc = fnMenuBarCmdDragEx(int32(fromX), int32(fromY), int32(toX), int32(toY), int32(steps))
	} else {
		rc = fnMenuBarCmdDrag(int32(fromX), int32(toX))
	}
	if rc == -10 {
		return fmt.Errorf("user_intervened")
	}
	if rc != 0 {
		return fmt.Errorf("cmd-drag returned %d", rc)
	}
	return nil
}

func MenuBarClickAt(x, y int) error {
	if err := ensureLoaded(); err != nil {
		return err
	}
	rc := fnMenuBarClickAt(int32(x), int32(y))
	if rc != 0 {
		return fmt.Errorf("click-at returned %d", rc)
	}
	return nil
}

func CapturePreflightAccess() bool {
	if err := ensureLoaded(); err != nil {
		return false
	}
	return fnCapturePreflight() != 0
}

func CaptureRequestAccess() bool {
	if err := ensureLoaded(); err != nil {
		return false
	}
	return fnCaptureRequest() != 0
}

func CaptureListWindowsJSON() string {
	if err := ensureLoaded(); err != nil {
		return "[]"
	}
	return cstrToGoAndFree(fnCaptureListJSON())
}

func CaptureCopyPNGClipboard(pngBytes []byte) error {
	if len(pngBytes) == 0 {
		return fmt.Errorf("empty png buffer")
	}
	if err := ensureLoaded(); err != nil {
		return err
	}
	ok := fnCaptureCopyPNG(uintptr(unsafe.Pointer(&pngBytes[0])), uint64(len(pngBytes)))
	runtime.KeepAlive(pngBytes)
	if ok == 0 {
		return fmt.Errorf("failed to write PNG to NSPasteboard")
	}
	return nil
}

func CaptureCopyTextClipboard(text string) error {
	if err := ensureLoaded(); err != nil {
		return err
	}
	if fnCaptureCopyText(text) == 0 {
		return fmt.Errorf("failed to write text to NSPasteboard")
	}
	return nil
}

func CaptureReadPNGClipboard() ([]byte, error) {
	if err := ensureLoaded(); err != nil {
		return nil, err
	}
	var outLen uint64
	ptr := fnCaptureReadPNG(&outLen)
	if ptr == 0 || outLen == 0 {
		if ptr != 0 && fnFreeBuffer != nil {
			fnFreeBuffer(ptr)
		}
		return nil, fmt.Errorf("no PNG image in NSPasteboard")
	}
	defer func() {
		if fnFreeBuffer != nil {
			fnFreeBuffer(ptr)
		}
	}()
	out := make([]byte, outLen)
	copy(out, unsafe.Slice((*byte)(unsafe.Pointer(ptr)), outLen))
	return out, nil
}

func boolToInt32(v bool) int32 {
	if v {
		return 1
	}
	return 0
}

func CaptureOverlayStart(directPin, isDark, autoSnap bool, defaultTool, defaultColor string, defaultStroke int) error {
	if err := ensureLoaded(); err != nil {
		return err
	}
	rc := fnOverlayStart(
		boolToInt32(directPin),
		boolToInt32(isDark),
		boolToInt32(autoSnap),
		defaultTool,
		defaultColor,
		int32(defaultStroke),
	)
	if rc == 0 {
		return fmt.Errorf("capture overlay did not start")
	}
	return nil
}

func CaptureOverlaySetDark(isDark bool) {
	if err := ensureLoaded(); err != nil {
		return
	}
	fnOverlaySetDark(boolToInt32(isDark))
}

func CaptureOverlayClose() {
	if err := ensureLoaded(); err != nil {
		return
	}
	fnOverlayClose()
}

func CaptureOverlayIsActive() bool {
	if err := ensureLoaded(); err != nil {
		return false
	}
	return fnOverlayIsActive() != 0
}

func CaptureOverlayPollEventJSON() string {
	if err := ensureLoaded(); err != nil {
		return ""
	}
	return cstrToGoAndFree(fnOverlayPollEvent())
}

func PinShow(pinID, title string, pngBytes []byte, logicalW, logicalH int, screenX, screenY float64, hasOrigin bool, scalePct, opacityPct int, isDark bool) error {
	if len(pngBytes) == 0 {
		return fmt.Errorf("empty pin png")
	}
	if err := ensureLoaded(); err != nil {
		return err
	}
	rc := fnPinShow(
		pinID,
		title,
		uintptr(unsafe.Pointer(&pngBytes[0])),
		uint64(len(pngBytes)),
		int32(logicalW),
		int32(logicalH),
		screenX,
		screenY,
		boolToInt32(hasOrigin),
		int32(scalePct),
		int32(opacityPct),
		boolToInt32(isDark),
	)
	runtime.KeepAlive(pngBytes)
	if rc == 0 {
		return fmt.Errorf("failed to open native pin window")
	}
	return nil
}

func PinUpdate(pinID string, visible bool, scalePct, opacityPct int, isDark bool) {
	if err := ensureLoaded(); err != nil {
		return
	}
	fnPinUpdate(pinID, boolToInt32(visible), int32(scalePct), int32(opacityPct), boolToInt32(isDark))
}

func PinSetAllDark(isDark bool) {
	if err := ensureLoaded(); err != nil {
		return
	}
	fnPinSetAllDark(boolToInt32(isDark))
}

func PinClose(pinID string) {
	if err := ensureLoaded(); err != nil {
		return
	}
	fnPinClose(pinID)
}

func PinCloseAll() {
	if err := ensureLoaded(); err != nil {
		return
	}
	fnPinCloseAll()
}

func PinPollEventJSON() string {
	if err := ensureLoaded(); err != nil {
		return ""
	}
	return cstrToGoAndFree(fnPinPollEvent())
}

// CaptureWaitEvents blocks until a capture overlay or pin event arrives (or CaptureWakeEvents is called).
// timeoutMs < 0 waits indefinitely with zero idle polling. Returns a non-nil error if libtuck_sys
// failed to load so callers exit cleanly instead of busy-spinning.
func CaptureWaitEvents(timeoutMs int) (bool, error) {
	if err := ensureLoaded(); err != nil {
		return false, err
	}
	if fnCaptureWaitEvents == nil {
		return false, fmt.Errorf("tuck_capture_wait_events symbol unavailable")
	}
	return fnCaptureWaitEvents(int32(timeoutMs)) != 0, nil
}

// CaptureWakeEvents wakes any goroutine blocked in CaptureWaitEvents.
func CaptureWakeEvents() {
	if err := ensureLoaded(); err != nil || fnCaptureWakeEvents == nil {
		return
	}
	fnCaptureWakeEvents()
}

// AccessibilityTrusted returns true if macOS Accessibility (AXIsProcessTrusted) is granted.
func AccessibilityTrusted() bool {
	if err := ensureLoaded(); err != nil || fnPermAXTrusted == nil {
		return false
	}
	return fnPermAXTrusted() != 0
}

// RequestAccessibilityAccess calls AXIsProcessTrustedWithOptions({kAXTrustedCheckOptionPrompt: YES})
// so macOS registers and prefills Tuck.app into System Settings -> Accessibility.
func RequestAccessibilityAccess() bool {
	if err := ensureLoaded(); err != nil || fnPermAXRequest == nil {
		return false
	}
	return fnPermAXRequest() != 0
}

// InputMonitoringStatus returns 1 (granted), 0 (denied), or 2 (unknown) via IOHIDCheckAccess.
func InputMonitoringStatus() int {
	if err := ensureLoaded(); err != nil || fnPermIMStatus == nil {
		return 2
	}
	return int(fnPermIMStatus())
}

// RequestInputMonitoringAccess calls IOHIDRequestAccess(kIOHIDRequestTypeListenEvent)
// so macOS registers and prefills Tuck.app into System Settings -> Input Monitoring.
func RequestInputMonitoringAccess() bool {
	if err := ensureLoaded(); err != nil || fnPermIMRequest == nil {
		return false
	}
	return fnPermIMRequest() != 0
}

// AppBundlePath returns the active NSBundle.mainBundle.bundlePath when running inside a .app bundle.
func AppBundlePath() string {
	if err := ensureLoaded(); err != nil || fnAppBundlePath == nil {
		return ""
	}
	return cstrToGoAndFree(fnAppBundlePath())
}

// ProbeFileURLPasteboardJSON verifies AppKit NSURL file-URL pasteboard serialization on an
// isolated private NSPasteboard without touching generalPasteboard or TCC.
func ProbeFileURLPasteboardJSON(path string) (string, error) {
	if err := ensureLoaded(); err != nil {
		return "", err
	}
	if fnProbeFileURLPBJSON == nil {
		return "", fmt.Errorf("tuck_probe_file_url_pasteboard_json symbol unavailable")
	}
	return cstrToGoAndFree(fnProbeFileURLPBJSON(path)), nil
}

// InstallAppDragSourceSupport ensures NsgoView conforms to NSDraggingSource and advertises
// Copy | Link | Generic (never Move) + ignoreModifierKeysForDraggingSession for .app bundle drags.
func InstallAppDragSourceSupport() bool {
	if err := ensureLoaded(); err != nil || fnInstallAppDragSource == nil {
		return false
	}
	return fnInstallAppDragSource() != 0
}

// VerifyLiveCapsuleDragJSON dispatches synthetic LeftMouseDown + LeftMouseDragged directly to the
// live NSWindow hosting testID (without moving the physical cursor) and returns JSON proof of
// synchronous NSDraggingSession startup, pasteboard file URLs, source operation mask, and
// System-Settings-identical NSDraggingDestination acceptance.
func VerifyLiveCapsuleDragJSON(testID string, dragDx, dragDy float64) (string, error) {
	if err := ensureLoaded(); err != nil {
		return "", err
	}
	if fnVerifyLiveCapsuleDrg == nil {
		return "", fmt.Errorf("tuck_verify_live_capsule_drag_json symbol unavailable")
	}
	return cstrToGoAndFree(fnVerifyLiveCapsuleDrg(testID, dragDx, dragDy)), nil
}
