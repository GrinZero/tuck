//go:build darwin

package menubar

import (
	"encoding/base64"
	"encoding/json"
	"sync"
	"time"

	"github.com/pocketlake/tuck/internal/sysbridge"
)

var (
	nativeCallbackMu sync.Mutex
	nativeCallbackFn func()
	pollOnce         sync.Once
)

func registerNativeToggleCallback(fn func()) {
	nativeCallbackMu.Lock()
	nativeCallbackFn = fn
	nativeCallbackMu.Unlock()

	if fn != nil {
		pollOnce.Do(func() {
			go func() {
				last := sysbridge.MenuBarTriggerSeq()
				ticker := time.NewTicker(120 * time.Millisecond)
				defer ticker.Stop()
				for range ticker.C {
					cur := sysbridge.MenuBarTriggerSeq()
					if cur != last {
						last = cur
						nativeCallbackMu.Lock()
						cb := nativeCallbackFn
						nativeCallbackMu.Unlock()
						if cb != nil {
							cb()
						}
					}
				}
			}()
		})
	}
}

func nativeSetMenuBarController(enabled, collapsed bool, style, trigger string) {
	sysbridge.MenuBarSetController(enabled, collapsed, style, trigger)
}

func nativeDiscoverMenuBarSnapshot() LiveSnapshot {
	raw := sysbridge.MenuBarListItemsJSON()
	var snap LiveSnapshot
	if err := json.Unmarshal([]byte(raw), &snap); err != nil {
		return snap
	}
	for i := range snap.Items {
		if snap.Items[i].IconPNGB64 != "" {
			if decoded, err := base64.StdEncoding.DecodeString(snap.Items[i].IconPNGB64); err == nil {
				snap.Items[i].PNGData = decoded
			}
			snap.Items[i].IconPNGB64 = ""
		}
	}
	return snap
}

func nativeCmdDragMenuBarItem(fromX, toX int) error {
	return sysbridge.MenuBarCmdDrag(fromX, toX)
}
