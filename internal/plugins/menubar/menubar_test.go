package menubar_test

import (
	"slices"
	"testing"

	"github.com/GrinZero/tuck/internal/config"
	"github.com/GrinZero/tuck/internal/plugin"
	"github.com/GrinZero/tuck/internal/plugins/menubar"
)

func TestMenuBarZoneMovesAndToggle(t *testing.T) {
	cfg := config.DefaultMenuBarConfig()
	if !cfg.Enabled || !cfg.Collapsed || len(cfg.AlwaysVisible) == 0 || len(cfg.HiddenItems) == 0 {
		t.Fatalf("unexpected default MenuBarConfig: %+v", cfg)
	}

	// Move "Docker" from hidden to visible
	moved := menubar.MoveItemBetweenZones(cfg, "Docker", false)
	if !slices.Contains(moved.AlwaysVisible, "Docker") || slices.Contains(moved.HiddenItems, "Docker") {
		t.Fatalf("expected Docker in AlwaysVisible only: vis=%v hid=%v", moved.AlwaysVisible, moved.HiddenItems)
	}

	// Move "Wi-Fi" from visible to hidden
	moved = menubar.MoveItemBetweenZones(moved, "Wi-Fi", true)
	if slices.Contains(moved.AlwaysVisible, "Wi-Fi") || !slices.Contains(moved.HiddenItems, "Wi-Fi") {
		t.Fatalf("expected Wi-Fi in HiddenItems only: vis=%v hid=%v", moved.AlwaysVisible, moved.HiddenItems)
	}

	// Headless plugin lifecycle (enableNativeItems=false avoids mutating system NSStatusBar in tests)
	p := menubar.New(plugin.HostCallbacks{}, false)
	defer func() { _ = p.Close() }()
	if err := p.Activate(); err != nil {
		t.Fatalf("Activate: %v", err)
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
