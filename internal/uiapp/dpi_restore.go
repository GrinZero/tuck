package uiapp

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"

	"github.com/pocketlake/tuck/internal/brand"
	"github.com/pocketlake/tuck/internal/plugin"
)

func defaultDPIRestoreTiming() DPIRestoreTiming {
	return DPIRestoreTiming{
		ReconnectSettle: 650 * time.Millisecond,
		WakeSettle:      1300 * time.Millisecond,
		RetryDelays: []time.Duration{
			800 * time.Millisecond,
			1800 * time.Millisecond,
			3500 * time.Millisecond,
		},
	}
}

func (c *Controller) dpiRestoreTiming() DPIRestoreTiming {
	if c.opts.DPIRestoreTiming != nil {
		return *c.opts.DPIRestoreTiming
	}
	return defaultDPIRestoreTiming()
}

func (c *Controller) invokeMouseDPI(method string, payload []byte) ([]byte, error) {
	if c.opts.DPIInvoker != nil {
		return c.opts.DPIInvoker(method, payload)
	}
	if c.manager == nil {
		return nil, fmt.Errorf("plugin manager unavailable")
	}
	return c.manager.Invoke(brand.MouseDPIPluginID, method, payload)
}

// SavedTargetDPI returns the persisted target DPI for dev if configured.
func (c *Controller) SavedTargetDPI(dev DPIDevice) (int, bool) {
	return c.DPIConfig.Get().PreferredDPIFor(dev.DeviceKey, dev.ModelKey)
}

// EffectiveAppIdentity returns the running app's identity for TCC troubleshooting.
func (c *Controller) EffectiveAppIdentity() AppIdentity {
	id := c.DPIAppIdentity.Get()
	if strings.TrimSpace(id.BundleName) == "" {
		id.BundleName = brand.AppName
	}
	if strings.TrimSpace(id.ExecutablePath) == "" {
		if exe, err := os.Executable(); err == nil {
			id.ExecutablePath = exe
		}
	}
	return id
}

// OpenInputMonitoringSettings triggers macOS Input Monitoring native registration
// (IOHIDRequestAccess) and opens System Settings with the floating drag-guide panel.
func (c *Controller) OpenInputMonitoringSettings() {
	c.RequestAndGuidePermission(core.PermissionInputMonitoring)
}

// HandleMouseDPIPluginEvent handles asynchronous IOKit reconnect/disconnect/wake events
// emitted by the mouse-dpi native plugin.
func (c *Controller) HandleMouseDPIPluginEvent(ev plugin.PluginEvent) {
	if c.closed.Load() {
		return
	}
	var payload struct {
		DeviceKey string `json:"device_key"`
		ModelKey  string `json:"model_key"`
		Product   string `json:"product"`
		Transport string `json:"transport"`
	}
	if strings.TrimSpace(ev.Payload) != "" {
		_ = json.Unmarshal([]byte(ev.Payload), &payload)
	}

	switch ev.Kind {
	case "dpi_device_connected":
		name := payload.Product
		if name == "" {
			name = ev.Message
		}
		if name == "" {
			name = "罗技鼠标"
		}
		c.appendLog(fmt.Sprintf("检测到 %s 已重新连接，准备校验并恢复目标 DPI", name))
		c.TriggerDPIAutoRestore("reconnect", payload.DeviceKey)
	case "dpi_device_disconnected":
		name := payload.Product
		if name == "" {
			name = ev.Message
		}
		if name != "" {
			c.appendLog(fmt.Sprintf("检测到 %s 已断开连接", name))
		}
		// Refresh list so UI reflects disconnect without writing hardware.
		c.RefreshDPIDevices()
	case "dpi_system_wake":
		c.appendLog("检测到 macOS 休眠唤醒，准备校验并恢复已保存的鼠标 DPI")
		c.TriggerDPIAutoRestore("wake", "")
	}
}

// TriggerDPIAutoRestore schedules a debounced, retry/backoff auto-restore pass for
// configured mice after launch, Bluetooth/HID reconnect, or system wake.
func (c *Controller) TriggerDPIAutoRestore(reason string, targetDeviceKey string) {
	if c.closed.Load() || c.opts.DemoDPIState != "" {
		return
	}
	gen := c.dpiRestoreGen.Add(1)
	timing := c.dpiRestoreTiming()

	c.safeGo("dpi-auto-restore", func() {
		var settle time.Duration
		switch reason {
		case "reconnect":
			settle = timing.ReconnectSettle
		case "wake":
			settle = timing.WakeSettle
		}
		if settle > 0 && !c.sleepForRestore(settle, gen) {
			return
		}

		c.mu.Lock()
		md := c.appCfg.MouseDPI()
		c.mu.Unlock()

		allowRestore := false
		switch reason {
		case "launch":
			allowRestore = md.AutoApplyOnLaunch
		case "reconnect", "wake":
			allowRestore = md.AutoRestoreOnReconnect
		case "permission_granted":
			allowRestore = md.AutoApplyOnLaunch || md.AutoRestoreOnReconnect
		}

		// Safety invariant: never write to hardware if no preferred DPI is saved
		// or the user disabled the corresponding auto-restore switch.
		if !allowRestore || len(md.PreferredDPI) == 0 {
			if reason == "reconnect" || reason == "wake" || reason == "permission_granted" {
				out, err := func() ([]byte, error) {
					c.dpiOpMu.Lock()
					defer c.dpiOpMu.Unlock()
					return c.invokeMouseDPI("list_devices", nil)
				}()
				if c.closed.Load() || c.dpiRestoreGen.Load() != gen {
					return
				}
				c.safePost(func() {
					c.applyDPIListResult(out, err, false)
				})
			}
			return
		}

		reasonLabel := "启动后"
		switch reason {
		case "reconnect":
			reasonLabel = "蓝牙重连后"
		case "wake":
			reasonLabel = "休眠唤醒后"
		case "permission_granted":
			reasonLabel = "输入监控授权生效后"
		}

		maxAttempts := len(timing.RetryDelays) + 1
		for attempt := 0; attempt < maxAttempts; attempt++ {
			if attempt > 0 {
				if !c.sleepForRestore(timing.RetryDelays[attempt-1], gen) {
					return
				}
			}
			if c.closed.Load() || c.dpiRestoreGen.Load() != gen {
				return
			}

			// Re-read config on each attempt in case user toggled switch or changed target DPI.
			c.mu.Lock()
			md = c.appCfg.MouseDPI()
			c.mu.Unlock()
			switch reason {
			case "launch":
				allowRestore = md.AutoApplyOnLaunch
			case "reconnect", "wake":
				allowRestore = md.AutoRestoreOnReconnect
			case "permission_granted":
				allowRestore = md.AutoApplyOnLaunch || md.AutoRestoreOnReconnect
			}
			if !allowRestore || len(md.PreferredDPI) == 0 {
				return
			}

			var (
				listResp        DPIListResponse
				listFailed      bool
				permBlocked     bool
				needRetry       bool
				cancelled       bool
				restoredSummary []string
				lastPermResp    *DPISetResponse
			)
			func() {
				c.dpiOpMu.Lock()
				defer c.dpiOpMu.Unlock()
				if c.closed.Load() || c.dpiRestoreGen.Load() != gen {
					cancelled = true
					return
				}
				out, listErr := c.invokeMouseDPI("list_devices", nil)
				if listErr != nil {
					listFailed = true
					return
				}
				if c.closed.Load() || c.dpiRestoreGen.Load() != gen {
					cancelled = true
					return
				}
				if uerr := json.Unmarshal(out, &listResp); uerr != nil {
					listFailed = true
					return
				}
				if listResp.PermissionDenied {
					permBlocked = true
					return
				}

				matchedAnyConfigured := false
				for i := range listResp.Devices {
					// Re-check cancellation, generation, and latest saved MouseDPI config
					// immediately before EVERY hardware write so cancelled or superseded
					// restores can never overwrite newer user choices.
					if c.closed.Load() || c.dpiRestoreGen.Load() != gen {
						cancelled = true
						return
					}
					c.mu.Lock()
					latestMD := c.appCfg.MouseDPI()
					c.mu.Unlock()
					stillAllowed := false
					switch reason {
					case "launch":
						stillAllowed = latestMD.AutoApplyOnLaunch
					case "reconnect", "wake":
						stillAllowed = latestMD.AutoRestoreOnReconnect
					case "permission_granted":
						stillAllowed = latestMD.AutoApplyOnLaunch || latestMD.AutoRestoreOnReconnect
					}
					if !stillAllowed || len(latestMD.PreferredDPI) == 0 {
						cancelled = true
						return
					}

					d := listResp.Devices[i]
					pref, hasPref := latestMD.PreferredDPIFor(d.DeviceKey, d.ModelKey)
					if !hasPref {
						continue
					}
					matchedAnyConfigured = true
					if !d.HIDPPSupported {
						// Device is visible in HID/IORegistry but still waking or BLE GATT not ready yet.
						needRetry = true
						continue
					}
					target := SnapDPIFor(d, pref)
					if d.CurrentDPI == target {
						continue
					}

					reqBytes, _ := json.Marshal(map[string]any{
						"device_key": d.DeviceKey,
						"dpi":        target,
					})
					setOut, setErr := c.invokeMouseDPI("set_dpi", reqBytes)
					if setErr != nil {
						needRetry = true
						continue
					}
					var setResp DPISetResponse
					if uerr := json.Unmarshal(setOut, &setResp); uerr != nil {
						needRetry = true
						continue
					}
					if setResp.PermissionDenied {
						lastPermResp = &setResp
						needRetry = false
						break
					}
					if setResp.OK && setResp.ReadbackVerified && setResp.AppliedDPI == target {
						if setResp.Device != nil {
							listResp.Devices[i] = *setResp.Device
						} else {
							listResp.Devices[i].CurrentDPI = setResp.AppliedDPI
						}
						restoredSummary = append(restoredSummary, fmt.Sprintf("%s %d DPI", d.Product, setResp.AppliedDPI))
					} else {
						needRetry = true
					}
				}

				if !matchedAnyConfigured && (reason == "reconnect" || reason == "wake") && (targetDeviceKey != "" || len(listResp.Devices) == 0) {
					needRetry = true
				}
			}()

			if cancelled {
				return
			}

			if listFailed {
				continue
			}
			if permBlocked {
				if c.closed.Load() {
					return
				}
				respCopy := listResp
				c.safePost(func() {
					c.applyDPIListResponse(respCopy, false)
					c.appendLog(fmt.Sprintf("%s自动恢复 DPI 被 macOS「输入监控」权限拦截（%s）", reasonLabel, respCopy.IOReturnHex))
				})
				return
			}

			if c.closed.Load() || c.dpiRestoreGen.Load() != gen {
				return
			}

			if lastPermResp != nil {
				permCopy := *lastPermResp
				c.safePost(func() {
					c.applyDPIPermissionDenied(permCopy.IOReturnHex, permCopy.AppIdentity, permCopy.Error)
				})
				return
			}

			respCopy := listResp
			summaryCopy := slices.Clone(restoredSummary)
			c.safePost(func() {
				c.applyDPIListResponse(respCopy, false)
				if len(summaryCopy) > 0 {
					joined := strings.Join(summaryCopy, "、")
					note := fmt.Sprintf("%s已自动恢复 %s（回读确认）", reasonLabel, joined)
					c.DPIStatusNote.Set(note)
					c.DPILastRestoreNote.Set(fmt.Sprintf("%s · %s", note, time.Now().Format("15:04:05")))
					c.appendLog(note)
				}
			})

			if !needRetry {
				return
			}
		}
	})
}

func (c *Controller) sleepForRestore(d time.Duration, gen uint64) bool {
	if d <= 0 {
		return !c.closed.Load() && c.dpiRestoreGen.Load() == gen
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	ticker := time.NewTicker(min(d, 50*time.Millisecond))
	defer ticker.Stop()
	for {
		select {
		case <-c.dpiStopCh:
			return false
		case <-timer.C:
			return !c.closed.Load() && c.dpiRestoreGen.Load() == gen
		case <-ticker.C:
			if c.closed.Load() || c.dpiRestoreGen.Load() != gen {
				return false
			}
		}
	}
}

func (c *Controller) applyDPIPermissionDenied(ioRetHex string, appID AppIdentity, rawErr string) {
	c.DPIPermissionDenied.Set(true)
	c.syncPermissionWatchState()
	if ioRetHex != "" {
		c.DPIPermissionIOReturn.Set(ioRetHex)
	}
	if appID.BundleID != "" || appID.BundleName != "" || appID.BundlePath != "" {
		c.DPIAppIdentity.Set(appID)
	}
	c.DPIErrorNote.Set("需要「输入监控（Input Monitoring）」权限才能打开罗技 HID++ 2.0 硬件通道。")
	c.DPIStatusNote.Set("macOS TCC 拒绝了 IOHIDDeviceOpen，请在系统设置中授权当前 Tuck 后重新检测。")
	if rawErr != "" {
		c.appendLog("鼠标 DPI 权限受限：" + rawErr)
	}
}

// ApplyDemoDPIState populates deterministic showcase states for visual verification
// without touching live mouse hardware.
func (c *Controller) ApplyDemoDPIState(mode string) {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "tcc-denied":
		batt := 85
		m575Blocked := DPIDevice{
			DeviceKey:        "046D:B027:M575-DEMO",
			ModelKey:         "046D:B027",
			Product:          "ERGO M575",
			Manufacturer:     "Logitech",
			VendorIDHex:      "046D",
			ProductIDHex:     "B027",
			Transport:        "Bluetooth Low Energy",
			BatteryPercent:   &batt,
			IsM575:           true,
			HIDPPSupported:   false,
			PermissionDenied: true,
			IOReturnHex:      "0xe00002e2",
			ReadOnlyFallback: true,
			Error:            "IOHIDManagerOpen denied by macOS Input Monitoring TCC (0xe00002e2)",
		}
		c.DPIDevices.Set([]DPIDevice{m575Blocked})
		c.SelectedDPIKey.Set(m575Blocked.DeviceKey)
		c.DPIBusy.Set(false)
		c.applyDPIPermissionDenied("0xe00002e2", AppIdentity{
			BundleID:          brand.BundleID,
			BundleName:        brand.AppName,
			BundlePath:        "/Applications/Tuck.app",
			ExecutablePath:    "/Applications/Tuck.app/Contents/MacOS/Tuck",
			IsBundledApp:      true,
			SigningMode:       "adhoc",
			SigningIdentifier: brand.BundleID,
		}, m575Blocked.Error)
	case "connected-restore":
		batt := 85
		m575 := DPIDevice{
			DeviceKey:                "046D:B027:M575-DEMO",
			ModelKey:                 "046D:B027",
			Product:                  "ERGO M575",
			Manufacturer:             "Logitech",
			VendorIDHex:              "046D",
			ProductIDHex:             "B027",
			Transport:                "Bluetooth Low Energy",
			BatteryPercent:           &batt,
			IsM575:                   true,
			HIDPPSupported:           true,
			FeatureIndex:             8,
			DPIFeatureVersion:        1,
			OnboardProfilesSupported: false,
			CurrentDPI:               1100,
			DefaultDPI:               400,
			IsRange:                  true,
			MinDPI:                   100,
			MaxDPI:                   2000,
			Step:                     50,
		}
		pebble := DPIDevice{
			DeviceKey:                "046D:B021:PEBBLE-DEMO",
			ModelKey:                 "046D:B021",
			Product:                  "Logitech Pebble",
			Manufacturer:             "Logitech",
			VendorIDHex:              "046D",
			ProductIDHex:             "B021",
			Transport:                "Bluetooth Low Energy",
			HIDPPSupported:           true,
			FeatureIndex:             6,
			DPIFeatureVersion:        1,
			OnboardProfilesSupported: false,
			CurrentDPI:               1000,
			DefaultDPI:               1000,
			IsRange:                  true,
			MinDPI:                   400,
			MaxDPI:                   4000,
			Step:                     100,
		}
		c.mu.Lock()
		md := c.appCfg.MouseDPI()
		md.AutoApplyOnLaunch = true
		md.AutoRestoreOnReconnect = true
		md.SetPreferredDPI(m575.DeviceKey, m575.ModelKey, 1100)
		c.appCfg.SetMouseDPI(md)
		c.mu.Unlock()
		c.DPIConfig.Set(md)
		c.DPIPermissionDenied.Set(false)
		c.DPIPermissionIOReturn.Set("")
		c.DPIBusy.Set(false)
		c.DPIDevices.Set([]DPIDevice{m575, pebble})
		c.SelectedDPIKey.Set(m575.DeviceKey)
		c.DraftDPI.Set(1100)
		c.DPIErrorNote.Set("")
		c.DPIStatusNote.Set("蓝牙重连后已自动恢复 ERGO M575 1100 DPI（回读确认）")
		c.DPILastRestoreNote.Set("蓝牙重连后已自动恢复 ERGO M575 1100 DPI（回读确认）")
	}
}
