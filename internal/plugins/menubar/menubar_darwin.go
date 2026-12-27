//go:build darwin

package menubar

import (
	"encoding/json"
	"sync"
	"time"

	"github.com/GrinZero/tuck/internal/sysbridge"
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

func nativeDiscoverMenuBarItems() []LiveMenuItem {
	raw := sysbridge.MenuBarListItemsJSON()
	var items []LiveMenuItem
	_ = json.Unmarshal([]byte(raw), &items)
	return items
}
