package menubar_test

import (
	"slices"
	"testing"

	"github.com/pocketlake/tuck/internal/config"
	"github.com/pocketlake/tuck/internal/plugin"
	"github.com/pocketlake/tuck/internal/plugins/menubar"
)

func TestMenuBarZoneMovesAndToggle(t *testing.T) {
	cfg := config.DefaultMenuBarConfig()
	if !cfg.Enabled || !cfg.Collapsed || len(cfg.AlwaysVisible) == 0 || len(cfg.HiddenItems) == 0 {
		t.Fatalf("unexpected default MenuBarConfig: %+v", cfg)
	}

	moved := menubar.MoveItemBetweenZones(cfg, "Docker", false)
	if !slices.Contains(moved.AlwaysVisible, "Docker") || slices.Contains(moved.HiddenItems, "Docker") {
		t.Fatalf("expected Docker in AlwaysVisible only: vis=%v hid=%v", moved.AlwaysVisible, moved.HiddenItems)
	}

	moved = menubar.MoveItemBetweenZones(moved, "Wi-Fi", true)
	if slices.Contains(moved.AlwaysVisible, "Wi-Fi") || !slices.Contains(moved.HiddenItems, "Wi-Fi") {
		t.Fatalf("expected Wi-Fi in HiddenItems only: vis=%v hid=%v", moved.AlwaysVisible, moved.HiddenItems)
	}

	p := menubar.New(plugin.HostCallbacks{}, false)
	defer func() { _ = p.Close() }()
	if err := p.Activate(); err != nil {
		t.Fatalf("Activate: %v", err)
	}
	st := p.Status()
	vis := st.VisibleLiveItems()
	hid := st.HiddenLiveItems()
	t.Logf("live macOS menu bar items: total=%d visible=%d hidden=%d screenCap=%v ax=%v",
		len(st.LiveItems), len(vis), len(hid), st.ScreenCaptureAccess, st.AccessibilityTrusted)
	for _, it := range st.LiveItems {
		t.Logf("  [%s] wid=%d owner=%q app=%q badge=%q %dx%d realPx=%v pngBytes=%d",
			it.Zone, it.WindowID, it.Owner, it.AppName, it.Badge, it.Width, it.Height, it.HasRealPixels, len(it.PNGData))
	}

	// Verify MoveLiveItem smoothly updates zone for any movable item
	for _, it := range st.LiveItems {
		if !it.Immovable {
			wantHidden := it.Zone != "hidden"
			if _, err := p.MoveLiveItem(it.ID, wantHidden); err != nil {
				t.Fatalf("MoveLiveItem(%s): %v", it.ID, err)
			}
			after := p.Status()
			found := false
			for _, a := range after.LiveItems {
				if a.ID == it.ID {
					found = true
					wantZone := "visible"
					if wantHidden {
						wantZone = "hidden"
					}
					if a.Zone != wantZone {
						t.Fatalf("item %s zone=%s want %s", it.ID, a.Zone, wantZone)
					}
				}
			}
			if !found {
				t.Fatalf("item %s missing after MoveLiveItem", it.ID)
			}
			break
		}
	}

	if !p.Status().Collapsed {
		t.Fatalf("expected initial collapsed=true")
	}
	if collapsed := p.ToggleCollapsed(); collapsed {
		t.Fatalf("expected collapsed=false after toggle")
	}
	if collapsed := p.ToggleCollapsed(); !collapsed {
		t.Fatalf("expected collapsed=true after second toggle")
	}
}
