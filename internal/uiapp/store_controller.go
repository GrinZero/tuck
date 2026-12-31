package uiapp

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/pocketlake/tuck/internal/brand"
	"github.com/pocketlake/tuck/internal/config"
	"github.com/pocketlake/tuck/internal/plugin"
	"github.com/pocketlake/tuck/internal/plugins/storemods"
)

// OpenPluginStore navigates cleanly into the full-canvas graphical Plugin Store.
func (c *Controller) OpenPluginStore() {
	if cur := c.ActivePage.Get(); cur != PageStore {
		c.mu.Lock()
		c.prevNonStorePage = cur
		c.mu.Unlock()
	}
	c.ShowSettings.Set(false)
	c.ShowPluginHub.Set(true)
	c.StoreSelectedID.Set("")
	c.StoreAdvancedOpen.Set(false)
	c.ActivePage.Set(PageStore)
}

// ClosePluginStore leaves the Plugin Store back to the previous workspace (default Overview).
func (c *Controller) ClosePluginStore() {
	c.ShowPluginHub.Set(false)
	c.StoreSelectedID.Set("")
	c.StoreHoverID.Set("")
	c.StoreAdvancedOpen.Set(false)
	c.mu.Lock()
	prev := c.prevNonStorePage
	c.mu.Unlock()
	if prev == "" || prev == PageStore {
		prev = PageOverview
	}
	c.ActivePage.Set(prev)
}

// OpenStorePluginConfig opens the in-place graphical Config Studio for pluginID inside the Plugin Store.
func (c *Controller) OpenStorePluginConfig(pluginID string) {
	id := strings.TrimSpace(pluginID)
	if id == "" {
		return
	}
	if cur := c.ActivePage.Get(); cur != PageStore {
		c.mu.Lock()
		c.prevNonStorePage = cur
		c.mu.Unlock()
	}
	c.ShowSettings.Set(false)
	c.ShowPluginHub.Set(true)
	c.StoreAdvancedOpen.Set(false)
	c.StoreSelectedID.Set(id)
	c.ActivePage.Set(PageStore)
}

// BackToStoreGrid returns from the Config Studio to the main Plugin Store browse grid.
func (c *Controller) BackToStoreGrid() {
	c.StoreSelectedID.Set("")
	c.StoreAdvancedOpen.Set(false)
}

// StoreListings returns the complete catalog: official curated listings + any external .dylib plugins.
func (c *Controller) StoreListings() []plugin.StorePluginListing {
	catalog := plugin.DefaultStoreCatalog()
	seen := make(map[string]struct{}, len(catalog))
	for _, item := range catalog {
		seen[item.ID] = struct{}{}
	}
	for _, snap := range c.Plugins.Get() {
		if _, ok := seen[snap.ID]; ok {
			continue
		}
		seen[snap.ID] = struct{}{}
		catalog = append(catalog, plugin.ListingFromSnapshot(snap))
	}
	return catalog
}

// StoreListingByID finds a listing in the live combined catalog.
func (c *Controller) StoreListingByID(id string) (plugin.StorePluginListing, bool) {
	for _, item := range c.StoreListings() {
		if item.ID == id {
			return item, true
		}
	}
	return plugin.StorePluginListing{}, false
}

// FilteredStoreListings returns listings matching the active StoreTab, StoreCategory, and StoreQuery.
func (c *Controller) FilteredStoreListings() []plugin.StorePluginListing {
	all := c.StoreListings()
	tab := c.StoreTab.Get()
	cat := c.StoreCategory.Get()
	q := strings.ToLower(strings.TrimSpace(c.StoreQuery.Get()))

	out := make([]plugin.StorePluginListing, 0, len(all))
	for _, item := range all {
		if tab == "installed" && !c.IsStorePluginInstalled(item.ID) {
			continue
		}
		if cat != "" && cat != plugin.CategoryAll && item.Category != cat {
			continue
		}
		if q != "" {
			hay := strings.ToLower(item.Name + " " + item.Tagline + " " + item.Summary + " " + item.ID + " " + strings.Join(item.Capabilities, " "))
			if !strings.Contains(hay, q) {
				continue
			}
		}
		out = append(out, item)
	}
	return out
}

// IsStorePluginInstalled reports whether a plugin is installed and mounted in Tuck.
func (c *Controller) IsStorePluginInstalled(pluginID string) bool {
	if plugin.IsCoreBuiltinID(pluginID) {
		return true
	}
	if slices.Contains(c.InstalledStoreIDs.Get(), pluginID) {
		return true
	}
	for _, snap := range c.Plugins.Get() {
		if snap.ID == pluginID && snap.Track == plugin.TrackNativeExt {
			return true
		}
	}
	return false
}

// IsStorePluginEnabled reports whether an installed plugin is currently enabled/active.
func (c *Controller) IsStorePluginEnabled(pluginID string) bool {
	_ = c.StoreConfigRev.Get()
	switch pluginID {
	case brand.MenuBarPluginID:
		return c.MenuBarConfig.Get().Enabled
	case brand.CapturePluginID:
		return c.CaptureConfig.Get().Enabled
	case brand.KeepAwakePluginID:
		return c.KeepAwakeStatus.Get().Active
	case brand.SideChordPluginID:
		return c.SideConfig.Get().LiveCapture
	case brand.MouseDPIPluginID:
		return c.DPIConfig.Get().Enabled
	default:
		if !c.IsStorePluginInstalled(pluginID) {
			return false
		}
		c.mu.Lock()
		rec, ok := c.appCfg.Plugins[pluginID]
		c.mu.Unlock()
		if ok {
			return rec.Enabled
		}
		for _, snap := range c.Plugins.Get() {
			if snap.ID == pluginID {
				return snap.Enabled
			}
		}
		return false
	}
}

// StoreInstalledCount returns the number of installed plugins across core + store + external modules.
func (c *Controller) StoreInstalledCount() int {
	n := 0
	for _, item := range c.StoreListings() {
		if c.IsStorePluginInstalled(item.ID) {
			n++
		}
	}
	return n
}

// StoreCatalogCount returns total discoverable plugins in the Store catalog.
func (c *Controller) StoreCatalogCount() int {
	return len(c.StoreListings())
}

// StoreStageFocusListing returns the plugin currently highlighted in the 3D Whale Store stage.
func (c *Controller) StoreStageFocusListing() (plugin.StorePluginListing, bool) {
	if sel := c.StoreSelectedID.Get(); sel != "" {
		if item, ok := c.StoreListingByID(sel); ok {
			return item, true
		}
	}
	if hov := c.StoreHoverID.Get(); hov != "" {
		if item, ok := c.StoreListingByID(hov); ok {
			return item, true
		}
	}
	return plugin.StorePluginListing{}, false
}

// StoreStageAccentKey returns the accent color key for the 3D Whale Stage when on PageStore.
func (c *Controller) StoreStageAccentKey() string {
	if c.ActivePage.Get() != PageStore {
		return ""
	}
	if item, ok := c.StoreStageFocusListing(); ok {
		return item.AccentKey
	}
	return "cyan"
}

// hydrateInstalledStorePlugins mounts any persisted optional store plugins at startup or config hot-reload.
func (c *Controller) hydrateInstalledStorePlugins(cfg config.AppConfig) {
	desired := slices.Clone(cfg.InstalledStorePlugins)
	c.InstalledStoreIDs.Set(desired)

	// Unmount any optional store plugin that was removed by an external config edit.
	for _, id := range []string{brand.FocusTidePluginID, brand.QuickPastePluginID, brand.WarmTidePluginID} {
		if !slices.Contains(desired, id) && c.manager != nil && c.manager.Instance(id) != nil {
			_ = c.manager.UnmountPlugin(id)
			if id == brand.FocusTidePluginID {
				c.mu.Lock()
				c.focusTidePlugin = nil
				c.mu.Unlock()
			}
		}
	}

	// Mount or reconcile all installed optional store plugins.
	for _, id := range desired {
		c.mountOptionalStorePlugin(id, cfg)
	}
	c.refreshPlugins()
	c.StoreConfigRev.Set(c.StoreConfigRev.Get() + 1)
}

func (c *Controller) mountOptionalStorePlugin(pluginID string, cfg config.AppConfig) {
	if c.manager == nil {
		return
	}
	listing, ok := plugin.FindStoreListing(pluginID)
	if !ok || listing.CoreBuiltin {
		return
	}
	rec, hasRec := cfg.Plugins[pluginID]
	if !hasRec {
		raw, _ := json.Marshal(listing.DefaultConfig)
		rec = config.PluginRecord{Enabled: true, Config: raw}
	}
	if c.manager.Instance(pluginID) != nil {
		_ = c.manager.ApplyPluginConfig(pluginID, rec)
		return
	}
	inst := storemods.CreateByID(pluginID, plugin.HostCallbacks{})
	if inst == nil {
		return
	}
	if ft, isFT := inst.(*storemods.FocusTidePlugin); isFT {
		ft.SetStatusListener(func(st storemods.FocusTideStatus) {
			c.safePost(func() {
				c.FocusTideStatus.Set(st)
			})
		})
		c.mu.Lock()
		c.focusTidePlugin = ft
		c.mu.Unlock()
	}
	_ = c.manager.MountInstance(inst, rec)
	if ft, isFT := inst.(*storemods.FocusTidePlugin); isFT {
		c.FocusTideStatus.Set(ft.Status())
	}
}

// InstallStorePlugin installs an optional Plugin Store module, activates it, updates the left rail, and persists to config.json.
func (c *Controller) InstallStorePlugin(pluginID string) {
	listing, ok := c.StoreListingByID(pluginID)
	if !ok || listing.CoreBuiltin {
		return
	}
	if c.IsStorePluginInstalled(pluginID) {
		c.OpenStorePluginConfig(pluginID)
		return
	}

	c.mu.Lock()
	c.appCfg.SetStorePluginInstalled(pluginID, true)
	if _, exists := c.appCfg.Plugins[pluginID]; !exists {
		c.appCfg.SetPluginConfigMap(pluginID, true, listing.DefaultConfig)
	} else {
		rec := c.appCfg.Plugins[pluginID]
		rec.Enabled = true
		c.appCfg.Plugins[pluginID] = rec
	}
	cfgCopy := c.appCfg.Clone()
	c.mu.Unlock()

	c.mountOptionalStorePlugin(pluginID, cfgCopy)
	c.InstalledStoreIDs.Set(slices.Clone(cfgCopy.InstalledStorePlugins))
	c.refreshPlugins()
	c.StoreConfigRev.Set(c.StoreConfigRev.Get() + 1)
	c.saveConfigSync(cfgCopy)

	msg := fmt.Sprintf("已安装「%s」，已接入左侧插件栏并实时生效", listing.Name)
	c.StoreToast.Set(msg)
	c.ConfigReloadNote.Set(fmt.Sprintf("%s（%s）", msg, time.Now().Format("15:04:05")))
	c.appendLog(msg)
}

// UninstallStorePlugin deactivates and removes an optional Plugin Store module and persists to config.json.
func (c *Controller) UninstallStorePlugin(pluginID string) {
	listing, ok := c.StoreListingByID(pluginID)
	if !ok || listing.CoreBuiltin {
		return
	}
	if !c.IsStorePluginInstalled(pluginID) {
		return
	}

	if c.manager != nil {
		_ = c.manager.UnmountPlugin(pluginID)
	}
	if pluginID == brand.FocusTidePluginID {
		c.mu.Lock()
		c.focusTidePlugin = nil
		c.mu.Unlock()
		c.FocusTideStatus.Set(storemods.FocusTideStatus{
			Phase:        "idle",
			FocusMinutes: 25,
			BreakMinutes: 5,
			RemainingSec: 25 * 60,
			TotalSec:     25 * 60,
			RhythmMode:   "pomodoro",
			AccentColor:  "#FFC86B",
		})
	}

	c.mu.Lock()
	c.appCfg.SetStorePluginInstalled(pluginID, false)
	if rec, exists := c.appCfg.Plugins[pluginID]; exists {
		rec.Enabled = false
		c.appCfg.Plugins[pluginID] = rec
	}
	cfgCopy := c.appCfg.Clone()
	c.mu.Unlock()

	c.InstalledStoreIDs.Set(slices.Clone(cfgCopy.InstalledStorePlugins))
	c.refreshPlugins()
	c.StoreConfigRev.Set(c.StoreConfigRev.Get() + 1)
	c.saveConfigSync(cfgCopy)

	msg := fmt.Sprintf("已卸载「%s」，可随时在插件商店重新安装", listing.Name)
	c.StoreToast.Set(msg)
	c.ConfigReloadNote.Set(fmt.Sprintf("%s（%s）", msg, time.Now().Format("15:04:05")))
	c.appendLog(msg)
}

// SetStorePluginEnabled toggles any installed plugin (core or store extension) live and persists it.
func (c *Controller) SetStorePluginEnabled(pluginID string, enabled bool) {
	switch pluginID {
	case brand.MenuBarPluginID:
		c.ToggleMenuBarEnabled(enabled)
	case brand.CapturePluginID:
		c.ToggleCaptureEnabled(enabled)
	case brand.KeepAwakePluginID:
		c.ToggleKeepAwake(enabled)
	case brand.SideChordPluginID:
		c.ToggleLiveCapture(enabled)
	case brand.MouseDPIPluginID:
		c.mu.Lock()
		md := c.appCfg.MouseDPI()
		md.Enabled = enabled
		c.appCfg.SetMouseDPI(md)
		cfgCopy := c.appCfg.Clone()
		c.mu.Unlock()
		c.commitPluginConfig(brand.MouseDPIPluginID, cfgCopy, "鼠标 DPI 引擎已"+boolText(enabled, "启用", "停用"))
	default:
		if !c.IsStorePluginInstalled(pluginID) {
			return
		}
		listing, _ := c.StoreListingByID(pluginID)
		c.mu.Lock()
		vals := c.appCfg.PluginConfigMap(pluginID, listing.DefaultConfig)
		c.appCfg.SetPluginConfigMap(pluginID, enabled, vals)
		rec := c.appCfg.Plugins[pluginID].Clone()
		cfgCopy := c.appCfg.Clone()
		c.mu.Unlock()

		if c.manager != nil {
			_ = c.manager.ApplyPluginConfig(pluginID, rec)
		}
		c.saveConfigSync(cfgCopy)
		c.refreshPlugins()
		name := listing.Name
		if name == "" {
			name = pluginID
		}
		msg := fmt.Sprintf("「%s」已%s", name, boolText(enabled, "启用", "停用"))
		c.StoreToast.Set(msg)
		c.appendLog(msg)
	}
	c.StoreConfigRev.Set(c.StoreConfigRev.Get() + 1)
}

// StoreFieldValue reads the live value of a declarative config field for any plugin.
func (c *Controller) StoreFieldValue(pluginID, key string) any {
	_ = c.StoreConfigRev.Get()
	switch pluginID {
	case brand.MenuBarPluginID:
		mc := c.MenuBarConfig.Get()
		switch key {
		case "expand_mode":
			return mc.ExpandMode
		case "separator_style":
			return mc.SeparatorStyle
		case "expand_trigger":
			return mc.ExpandTrigger
		case "auto_collapse":
			return mc.AutoCollapse
		case "auto_collapse_sec":
			return float64(mc.AutoCollapseSec)
		case "always_hidden_enabled":
			return mc.AlwaysHiddenEnabled
		}
	case brand.CapturePluginID:
		cc := c.CaptureConfig.Get()
		switch key {
		case "default_tool":
			return cc.DefaultTool
		case "default_color":
			return cc.DefaultColor
		case "region_hotkey":
			return cc.RegionHotkey
		case "pin_hotkey":
			return cc.PinHotkey
		case "save_format":
			return cc.SaveFormat
		case "auto_window_snap":
			return cc.AutoWindowSnap
		}
	case brand.KeepAwakePluginID:
		kc := c.KeepAwakeConfig.Get()
		switch key {
		case "default_duration_min":
			return float64(kc.DefaultDurationMin)
		case "allow_display_sleep":
			return kc.AllowDisplaySleep
		case "low_battery_disable":
			return kc.LowBatteryDisable
		case "low_battery_threshold":
			return float64(kc.LowBatteryThreshold)
		case "auto_enable_on_ac":
			return kc.AutoEnableOnAC
		case "lid_close_policy":
			return kc.LidClosePolicy
		}
	case brand.SideChordPluginID:
		sc := c.SideConfig.Get()
		switch key {
		case "live_capture":
			return sc.LiveCapture
		case "up_hold_ms":
			return float64(sc.UpHoldMs)
		case "down_hold_ms":
			return float64(sc.DownHoldMs)
		case "repeat_interval_ms":
			return float64(sc.RepeatIntervalMs)
		case "chord_hold_ms":
			return float64(sc.ChordHoldMs)
		}
	case brand.MouseDPIPluginID:
		md := c.DPIConfig.Get()
		switch key {
		case "auto_apply_on_launch":
			return md.AutoApplyOnLaunch
		case "auto_restore_on_reconnect":
			return md.AutoRestoreOnReconnect
		}
	}

	listing, _ := c.StoreListingByID(pluginID)
	c.mu.Lock()
	vals := c.appCfg.PluginConfigMap(pluginID, listing.DefaultConfig)
	c.mu.Unlock()
	return vals[key]
}

// StoreFieldBool reads a boolean field with a safe fallback.
func (c *Controller) StoreFieldBool(pluginID, key string) bool {
	if v, ok := c.StoreFieldValue(pluginID, key).(bool); ok {
		return v
	}
	return false
}

// StoreFieldString reads a string field with a safe fallback.
func (c *Controller) StoreFieldString(pluginID, key string) string {
	if v, ok := c.StoreFieldValue(pluginID, key).(string); ok {
		return v
	}
	return ""
}

// StoreFieldFloat reads a numeric field with a safe fallback.
func (c *Controller) StoreFieldFloat(pluginID, key string) float64 {
	switch v := c.StoreFieldValue(pluginID, key).(type) {
	case float64:
		return v
	case int:
		return float64(v)
	default:
		return 0
	}
}

// SetStoreFieldValue updates one declarative config parameter live and persists it to config.json.
func (c *Controller) SetStoreFieldValue(pluginID, key string, val any) {
	c.ApplyStoreFields(pluginID, map[string]any{key: val}, "")
}

// ApplyStorePreset applies a one-click configuration profile live and persists to config.json.
func (c *Controller) ApplyStorePreset(pluginID, presetID string) {
	listing, ok := c.StoreListingByID(pluginID)
	if !ok {
		return
	}
	for _, pr := range listing.Presets {
		if pr.ID == presetID {
			c.ApplyStoreFields(pluginID, pr.Values, fmt.Sprintf("已应用预设「%s」并实时生效", pr.Label))
			return
		}
	}
}

// ResetStorePluginDefaults restores factory defaults for a plugin and persists immediately.
func (c *Controller) ResetStorePluginDefaults(pluginID string) {
	listing, ok := c.StoreListingByID(pluginID)
	if !ok {
		return
	}
	switch pluginID {
	case brand.MenuBarPluginID:
		c.mu.Lock()
		cur := c.appCfg.MenuBar()
		def := config.DefaultMenuBarConfig()
		def.Enabled = cur.Enabled
		def.AlwaysVisible = cur.AlwaysVisible
		def.HiddenItems = cur.HiddenItems
		def.AlwaysHiddenItems = cur.AlwaysHiddenItems
		c.appCfg.SetMenuBar(def)
		cfgCopy := c.appCfg.Clone()
		c.mu.Unlock()
		c.commitPluginConfig(brand.MenuBarPluginID, cfgCopy, "已恢复顶栏收纳默认配置")
	case brand.CapturePluginID:
		def := config.DefaultCaptureConfig()
		c.UpdateCaptureConfig(func(cc *config.CaptureConfig) {
			enabled := cc.Enabled
			*cc = def
			cc.Enabled = enabled
		}, "已恢复截图与贴图默认配置")
	case brand.KeepAwakePluginID:
		def := config.DefaultKeepAwakeConfig()
		c.UpdateKeepAwakeConfig(func(kc *config.KeepAwakeConfig) {
			enabled := kc.Enabled
			*kc = def
			kc.Enabled = enabled
		}, "已恢复防休眠默认配置")
	case brand.SideChordPluginID:
		c.ResetAllDefaults()
	case brand.MouseDPIPluginID:
		c.mu.Lock()
		cur := c.appCfg.MouseDPI()
		def := config.DefaultMouseDPIConfig()
		def.Enabled = cur.Enabled
		def.PreferredDPI = cur.PreferredDPI
		c.appCfg.SetMouseDPI(def)
		cfgCopy := c.appCfg.Clone()
		c.mu.Unlock()
		c.commitPluginConfig(brand.MouseDPIPluginID, cfgCopy, "已恢复鼠标 DPI 默认恢复策略")
	default:
		c.ApplyStoreFields(pluginID, listing.DefaultConfig, fmt.Sprintf("已恢复「%s」默认配置", listing.Name))
		return
	}
	c.StoreConfigRev.Set(c.StoreConfigRev.Get() + 1)
	c.StoreToast.Set(fmt.Sprintf("已恢复「%s」默认配置", listing.Name))
}

// ApplyStoreFields merges one or more field updates into the target plugin's live runtime & persisted config.
func (c *Controller) ApplyStoreFields(pluginID string, updates map[string]any, toastNote string) {
	if len(updates) == 0 {
		return
	}
	listing, _ := c.StoreListingByID(pluginID)
	asBool := func(v any) (bool, bool) { b, ok := v.(bool); return b, ok }
	asStr := func(v any) (string, bool) { s, ok := v.(string); return s, ok }
	asInt := func(v any) (int, bool) {
		switch n := v.(type) {
		case float64:
			return int(n + 0.5), true
		case int:
			return n, true
		default:
			return 0, false
		}
	}

	switch pluginID {
	case brand.MenuBarPluginID:
		c.mu.Lock()
		mc := c.appCfg.MenuBar()
		for k, v := range updates {
			switch k {
			case "expand_mode":
				if s, ok := asStr(v); ok {
					mc.ExpandMode = s
				}
			case "separator_style":
				if s, ok := asStr(v); ok {
					mc.SeparatorStyle = s
				}
			case "expand_trigger":
				if s, ok := asStr(v); ok {
					mc.ExpandTrigger = s
				}
			case "auto_collapse":
				if b, ok := asBool(v); ok {
					mc.AutoCollapse = b
				}
			case "auto_collapse_sec":
				if n, ok := asInt(v); ok {
					mc.AutoCollapseSec = n
				}
			case "always_hidden_enabled":
				if b, ok := asBool(v); ok {
					mc.AlwaysHiddenEnabled = b
				}
			}
		}
		c.appCfg.SetMenuBar(mc)
		cfgCopy := c.appCfg.Clone()
		c.mu.Unlock()
		note := toastNote
		if note == "" {
			note = "顶栏收纳配置已实时生效"
		}
		c.commitPluginConfig(brand.MenuBarPluginID, cfgCopy, note)

	case brand.CapturePluginID:
		note := toastNote
		if note == "" {
			note = "截图与贴图配置已实时生效"
		}
		c.UpdateCaptureConfig(func(cc *config.CaptureConfig) {
			for k, v := range updates {
				switch k {
				case "default_tool":
					if s, ok := asStr(v); ok {
						cc.DefaultTool = s
					}
				case "default_color":
					if s, ok := asStr(v); ok {
						cc.DefaultColor = s
					}
				case "region_hotkey":
					if s, ok := asStr(v); ok {
						cc.RegionHotkey = s
					}
				case "pin_hotkey":
					if s, ok := asStr(v); ok {
						cc.PinHotkey = s
					}
				case "save_format":
					if s, ok := asStr(v); ok {
						cc.SaveFormat = s
					}
				case "auto_window_snap":
					if b, ok := asBool(v); ok {
						cc.AutoWindowSnap = b
					}
				}
			}
		}, note)

	case brand.KeepAwakePluginID:
		note := toastNote
		if note == "" {
			note = "防休眠策略已实时生效"
		}
		c.UpdateKeepAwakeConfig(func(kc *config.KeepAwakeConfig) {
			for k, v := range updates {
				switch k {
				case "default_duration_min":
					if n, ok := asInt(v); ok {
						kc.DefaultDurationMin = n
					}
				case "allow_display_sleep":
					if b, ok := asBool(v); ok {
						kc.AllowDisplaySleep = b
					}
				case "low_battery_disable":
					if b, ok := asBool(v); ok {
						kc.LowBatteryDisable = b
					}
				case "low_battery_threshold":
					if n, ok := asInt(v); ok {
						kc.LowBatteryThreshold = n
					}
				case "auto_enable_on_ac":
					if b, ok := asBool(v); ok {
						kc.AutoEnableOnAC = b
					}
				case "lid_close_policy":
					if s, ok := asStr(v); ok {
						kc.LidClosePolicy = s
					}
				}
			}
		}, note)

	case brand.SideChordPluginID:
		if liveVal, hasLive := updates["live_capture"]; hasLive {
			if b, ok := asBool(liveVal); ok {
				c.ToggleLiveCapture(b)
			}
		}
		c.mu.Lock()
		sc := c.appCfg.SideChord()
		otherChanged := false
		for k, v := range updates {
			switch k {
			case "up_hold_ms":
				if n, ok := asInt(v); ok {
					sc.UpHoldMs = n
					otherChanged = true
				}
			case "down_hold_ms":
				if n, ok := asInt(v); ok {
					sc.DownHoldMs = n
					otherChanged = true
				}
			case "repeat_interval_ms":
				if n, ok := asInt(v); ok {
					sc.RepeatIntervalMs = n
					otherChanged = true
				}
			case "chord_hold_ms":
				if n, ok := asInt(v); ok {
					sc.ChordHoldMs = n
					otherChanged = true
				}
			}
		}
		if otherChanged {
			sc.Normalize()
			c.appCfg.SetSideChord(sc)
		}
		cfgCopy := c.appCfg.Clone()
		c.mu.Unlock()
		if otherChanged {
			note := toastNote
			if note == "" {
				note = "鼠标侧键手感已实时生效"
			}
			c.commitPluginConfig(brand.SideChordPluginID, cfgCopy, note)
		}

	case brand.MouseDPIPluginID:
		c.mu.Lock()
		md := c.appCfg.MouseDPI()
		for k, v := range updates {
			switch k {
			case "auto_apply_on_launch":
				if b, ok := asBool(v); ok {
					md.AutoApplyOnLaunch = b
				}
			case "auto_restore_on_reconnect":
				if b, ok := asBool(v); ok {
					md.AutoRestoreOnReconnect = b
				}
			}
		}
		c.appCfg.SetMouseDPI(md)
		cfgCopy := c.appCfg.Clone()
		c.mu.Unlock()
		note := toastNote
		if note == "" {
			note = "鼠标 DPI 恢复策略已实时生效"
		}
		c.commitPluginConfig(brand.MouseDPIPluginID, cfgCopy, note)

	default:
		// Optional Store plugin or generic external plugin JSON config.
		c.mu.Lock()
		vals := c.appCfg.PluginConfigMap(pluginID, listing.DefaultConfig)
		for k, v := range updates {
			vals[k] = v
		}
		enabled := true
		if curRec, ok := c.appCfg.Plugins[pluginID]; ok {
			enabled = curRec.Enabled
		}
		c.appCfg.SetPluginConfigMap(pluginID, enabled, vals)
		rec := c.appCfg.Plugins[pluginID].Clone()
		cfgCopy := c.appCfg.Clone()
		c.mu.Unlock()

		if c.manager != nil && c.manager.Instance(pluginID) != nil {
			_ = c.manager.ApplyPluginConfig(pluginID, rec)
		}
		c.saveConfigSync(cfgCopy)
		note := toastNote
		if note == "" {
			name := listing.Name
			if name == "" {
				name = pluginID
			}
			note = fmt.Sprintf("「%s」配置已实时生效并持久化", name)
		}
		c.ConfigReloadNote.Set(fmt.Sprintf("%s（%s）", note, time.Now().Format("15:04:05")))
		c.appendLog(note)
	}

	c.StoreConfigRev.Set(c.StoreConfigRev.Get() + 1)
	if toastNote != "" {
		c.StoreToast.Set(toastNote)
	} else if listing.Name != "" {
		c.StoreToast.Set(fmt.Sprintf("「%s」已实时生效并自动保存", listing.Name))
	}
}

// StartFocusTide starts or resumes the installed Focus Tide countdown timer.
func (c *Controller) StartFocusTide() {
	c.mu.Lock()
	ft := c.focusTidePlugin
	c.mu.Unlock()
	if ft == nil {
		c.InstallStorePlugin(brand.FocusTidePluginID)
		c.mu.Lock()
		ft = c.focusTidePlugin
		c.mu.Unlock()
	}
	if ft == nil {
		return
	}
	st := ft.Start()
	c.FocusTideStatus.Set(st)
	if st.AutoKeepAwake && !c.KeepAwakeStatus.Get().Active {
		c.StartKeepAwakeDuration(st.FocusMinutes)
	}
	c.StoreToast.Set(fmt.Sprintf("潮汐专注已开始（%d 分钟）", st.FocusMinutes))
}

// PauseFocusTide pauses the installed Focus Tide timer.
func (c *Controller) PauseFocusTide() {
	c.mu.Lock()
	ft := c.focusTidePlugin
	c.mu.Unlock()
	if ft == nil {
		return
	}
	c.FocusTideStatus.Set(ft.Pause())
	c.StoreToast.Set("潮汐专注已暂停")
}

// ResetFocusTide resets the installed Focus Tide timer back to configured duration.
func (c *Controller) ResetFocusTide() {
	c.mu.Lock()
	ft := c.focusTidePlugin
	c.mu.Unlock()
	if ft == nil {
		return
	}
	c.FocusTideStatus.Set(ft.Reset())
	c.StoreToast.Set("潮汐专注已重置")
}
