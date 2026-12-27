//go:build darwin

package sysbridge

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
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

	fnMenuBarSetCtrl   func(enabled, collapsed int32, style, trigger string)
	fnMenuBarListJSON  func() uintptr
	fnMenuBarTrigSeq   func() uint64
	fnMenuBarCmdDrag   func(fromX, toX int32) int32
	fnCapturePreflight func() int32
	fnCaptureListJSON  func() uintptr
	fnCaptureCopyPNG   func(ptr uintptr, length uint64) int32
	fnFreeCString      func(ptr uintptr)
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
		purego.RegisterLibFunc(&fnMenuBarListJSON, lib, "tuck_menubar_list_items_json")
		purego.RegisterLibFunc(&fnMenuBarTrigSeq, lib, "tuck_menubar_trigger_seq")
		purego.RegisterLibFunc(&fnMenuBarCmdDrag, lib, "tuck_menubar_cmd_drag")
		purego.RegisterLibFunc(&fnCapturePreflight, lib, "tuck_capture_preflight_access")
		purego.RegisterLibFunc(&fnCaptureListJSON, lib, "tuck_capture_list_windows_json")
		purego.RegisterLibFunc(&fnCaptureCopyPNG, lib, "tuck_capture_copy_png_clipboard")
		purego.RegisterLibFunc(&fnFreeCString, lib, "tuck_free_cstring")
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
	var buf []byte
	for i := uintptr(0); i < 8<<20; i++ {
		b := *(*byte)(unsafe.Pointer(ptr + i))
		if b == 0 {
			break
		}
		buf = append(buf, b)
	}
	return string(buf)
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

func MenuBarSetController(enabled, collapsed bool, style, trigger string) {
	if err := ensureLoaded(); err != nil {
		return
	}
	e, c := int32(0), int32(0)
	if enabled {
		e = 1
	}
	if collapsed {
		c = 1
	}
	fnMenuBarSetCtrl(e, c, style, trigger)
}

func MenuBarListItemsJSON() string {
	if err := ensureLoaded(); err != nil {
		return `{"screen_capture_access":false,"accessibility_trusted":false,"items":[]}`
	}
	return cstrToGoAndFree(fnMenuBarListJSON())
}

func MenuBarTriggerSeq() uint64 {
	if err := ensureLoaded(); err != nil {
		return 0
	}
	return fnMenuBarTrigSeq()
}

func MenuBarCmdDrag(fromX, toX int) error {
	if err := ensureLoaded(); err != nil {
		return err
	}
	rc := fnMenuBarCmdDrag(int32(fromX), int32(toX))
	if rc != 0 {
		return fmt.Errorf("cmd-drag returned %d", rc)
	}
	return nil
}

func CapturePreflightAccess() bool {
	if err := ensureLoaded(); err != nil {
		return false
	}
	return fnCapturePreflight() != 0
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
