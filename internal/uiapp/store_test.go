package uiapp_test

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nativeext"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"github.com/pocketlake/tuck/internal/brand"
	"github.com/pocketlake/tuck/internal/config"
	"github.com/pocketlake/tuck/internal/plugin"
	"github.com/pocketlake/tuck/internal/uiapp"
)

func TestPluginStoreBrowseInstallConfigurePersistAndUninstall(t *testing.T) {
	if !nativeext.Supported {
		t.Skip("desktop nativeext required")
	}

	pluginsDir, err := filepath.Abs(filepath.Join("..", "..", "plugins"))
	if err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(t.TempDir(), "config.json")

	var ctrl *uiapp.Controller
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		ctrl = uiapp.NewController(cx, uiapp.LaunchOptions{
			ConfigPath:        cfgPath,
			PluginDirs:        []string{pluginsDir},
			SkipTray:          true,
			InitialAppearance: core.AppearanceDark,
			InitialPage:       uiapp.PageOverview,
		})
		return uiapp.SettingsRootView(cx, ctrl)
	}, nsgotest.Size(1040, 660))

	// 1. Open graphical Plugin Store via left rail bottom button
	app.Press("id:btn-open-plugin-hub")
	if ctrl.ActivePage.Get() != uiapp.PageStore {
		t.Fatalf("expected ActivePage=PageStore, got %q", ctrl.ActivePage.Get())
	}
	if app.Find("id:plugin-hub-modal") == nil {
		t.Fatalf("expected plugin-hub-modal container inside PageStore")
	}
	if app.Find("id:store-hero-featured") == nil {
		t.Fatalf("expected featured hero banner on default Store Discover view")
	}
	if ctrl.StoreCatalogCount() < 8 || ctrl.StoreInstalledCount() != 5 {
		t.Fatalf("unexpected initial store counts: installed=%d catalog=%d", ctrl.StoreInstalledCount(), ctrl.StoreCatalogCount())
	}

	// 2. Category & search filtering
	app.Press("id:store-cat-focus")
	if got := len(ctrl.FilteredStoreListings()); got != 2 {
		t.Fatalf("expected 2 focus plugins (Focus Tide + KeepAwake), got %d", got)
	}
	app.Press("id:store-cat-all")
	app.PostTest(func() { ctrl.StoreQuery.Set("色温") })
	app.Settle()
	if got := len(ctrl.FilteredStoreListings()); got != 1 || ctrl.FilteredStoreListings()[0].ID != brand.WarmTidePluginID {
		t.Fatalf("expected search '色温' to match Warm Tide only, got %+v", ctrl.FilteredStoreListings())
	}
	app.Press("id:store-search-clear")
	if got := ctrl.StoreQuery.Get(); got != "" {
		t.Fatalf("expected search cleared, got %q", got)
	}

	// 3. Install Focus Tide from Store -> mounts in Manager, appears in Left Rail, persists to config.json
	if len(app.Query("id:store-hero-preview-btn")) != 1 {
		t.Fatalf("expected Hero preview button visible before installing Focus Tide")
	}
	app.Press("id:store-install-focus_tide")
	if !ctrl.IsStorePluginInstalled(brand.FocusTidePluginID) {
		t.Fatalf("expected Focus Tide installed")
	}
	if len(app.Query("id:store-hero-preview-btn")) != 0 {
		t.Fatalf("expected Hero preview button hidden after installing Focus Tide to avoid duplicate CTA")
	}
	if app.Find("id:store-configure-focus_tide") == nil {
		t.Fatalf("expected Hero single primary configure CTA visible after installing Focus Tide")
	}
	if toast := app.Find("id:store-toast-text"); toast == nil || !strings.Contains(toast.Text, "潮汐专注") {
		t.Fatalf("expected install toast mentioning 潮汐专注, got %v", toast)
	}
	if app.Find("id:rail-store-focus_tide") == nil {
		t.Fatalf("expected installed Focus Tide tile to appear dynamically in left rail")
	}
	if ctrl.StoreInstalledCount() != 6 {
		t.Fatalf("expected 6 installed plugins, got %d", ctrl.StoreInstalledCount())
	}

	// 4. Enter Focus Tide Graphical Config Studio from left rail -> apply preset -> progressive disclosure -> live timer
	app.Press("id:rail-store-focus_tide")
	if got := app.Find("id:store-config-title").Text; got != "潮汐专注" {
		t.Fatalf("store-config-title = %q, want 潮汐专注", got)
	}
	app.Press("id:store-preset-deep_flow")
	if got := app.Find("id:focus-tide-live-timer").Text; got != "50:00" {
		t.Fatalf("expected live timer 50:00 after deep_flow preset, got %q", got)
	}
	if got := ctrl.StoreFieldFloat(brand.FocusTidePluginID, "focus_minutes"); got != 50 {
		t.Fatalf("focus_minutes = %v, want 50", got)
	}
	// Progressive disclosure: advanced section starts collapsed, expands on click
	if len(app.Query("id:store-toggle-auto_keep_awake")) != 0 {
		t.Fatalf("expected advanced section collapsed by default")
	}
	app.Press("id:store-advanced-toggle")
	if app.Find("id:store-toggle-auto_keep_awake") == nil {
		t.Fatalf("expected advanced toggle visible after expanding disclosure")
	}
	// Disable auto-keepawake before starting timer so we don't acquire macOS IOKit assertion in test
	app.PostTest(func() { ctrl.SetStoreFieldValue(brand.FocusTidePluginID, "auto_keep_awake", false) })
	app.Settle()
	app.Press("id:btn-focus-tide-toggle")
	if !ctrl.FocusTideStatus.Get().Running {
		t.Fatalf("expected Focus Tide live timer running")
	}
	app.Press("id:btn-focus-tide-toggle")
	if ctrl.FocusTideStatus.Get().Running {
		t.Fatalf("expected Focus Tide live timer paused")
	}
	app.Press("id:btn-focus-tide-reset")

	// 5. Return to Store Grid -> Install Warm Tide -> change Kelvin -> verify live artwork & disk persistence
	app.Press("id:btn-store-back")
	app.Press("id:store-install-warm_tide")
	app.Press("id:store-configure-warm_tide")
	app.Press("id:store-chip-color_temp_k-3200")
	if got := app.Find("id:warm-tide-live-kelvin").Text; got != "3200 K" {
		t.Fatalf("warm-tide-live-kelvin = %q, want 3200 K", got)
	}

	persisted, err := config.EnsureAndLoad(cfgPath)
	if err != nil {
		t.Fatalf("reload config.json: %v", err)
	}
	if !persisted.IsStorePluginInstalled(brand.FocusTidePluginID) || !persisted.IsStorePluginInstalled(brand.WarmTidePluginID) {
		t.Fatalf("expected both store plugins persisted in installed_store_plugins: %v", persisted.InstalledStorePlugins)
	}
	warmListing, _ := plugin.FindStoreListing(brand.WarmTidePluginID)
	warmVals := persisted.PluginConfigMap(brand.WarmTidePluginID, warmListing.DefaultConfig)
	if got, _ := warmVals["color_temp_k"].(float64); got != 3200 {
		t.Fatalf("persisted warm-tide color_temp_k = %v, want 3200", warmVals["color_temp_k"])
	}

	// 6. Configure core built-in MenuBar directly inside Store Config Studio -> real-time sync across Tuck
	app.Press("id:btn-store-back")
	app.Press("id:store-configure-menubar")
	app.Press("id:store-seg-separator_style-chevron")
	if got := ctrl.MenuBarConfig.Get().SeparatorStyle; got != "chevron" {
		t.Fatalf("MenuBar SeparatorStyle = %q, want chevron", got)
	}

	// 7. External config.json hot-reload syncs Warm Tide kelvin live
	app.Press("id:btn-store-back")
	app.Press("id:store-configure-warm_tide")
	persisted, _ = config.EnsureAndLoad(cfgPath)
	warmVals = persisted.PluginConfigMap(brand.WarmTidePluginID, warmListing.DefaultConfig)
	warmVals["color_temp_k"] = 5200.0
	persisted.SetPluginConfigMap(brand.WarmTidePluginID, true, warmVals)
	if err := config.SaveAtomic(cfgPath, persisted); err != nil {
		t.Fatalf("SaveAtomic external edit: %v", err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		app.Settle()
		if app.Find("id:warm-tide-live-kelvin").Text == "5200 K" {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if got := app.Find("id:warm-tide-live-kelvin").Text; got != "5200 K" {
		t.Fatalf("expected external config reload to update warm-tide kelvin to 5200 K, got %q", got)
	}

	// 8. Uninstall Warm Tide -> removed from rail, manager, and persisted config.json
	app.Press("id:btn-store-uninstall")
	if ctrl.IsStorePluginInstalled(brand.WarmTidePluginID) {
		t.Fatalf("expected Warm Tide uninstalled")
	}
	if len(app.Query("id:rail-store-warm_tide")) != 0 {
		t.Fatalf("expected Warm Tide removed from left rail")
	}
	persisted, err = config.EnsureAndLoad(cfgPath)
	if err != nil {
		t.Fatalf("reload config after uninstall: %v", err)
	}
	if persisted.IsStorePluginInstalled(brand.WarmTidePluginID) {
		t.Fatalf("expected Warm Tide removed from persisted installed_store_plugins")
	}

	// 9. Dark/Light toggle inside Store & clean close back to Overview
	app.Press("id:btn-store-back")
	app.Press("id:btn-toggle-appearance")
	if ctrl.IsDark.Get() {
		t.Fatalf("expected Light mode inside Store")
	}
	app.Press("id:btn-toggle-appearance")
	if !ctrl.IsDark.Get() {
		t.Fatalf("expected Dark mode restored")
	}
	app.Press("id:btn-close-plugin-hub")
	if ctrl.ActivePage.Get() != uiapp.PageOverview {
		t.Fatalf("expected return to PageOverview after closing Store, got %q", ctrl.ActivePage.Get())
	}
}
