package config

import (
	"path/filepath"
	"testing"
	"time"
)

func TestDefaultsAndSlotParsing(t *testing.T) {
	cfg := DefaultAppConfig()
	sc := cfg.SideChord()

	if sc.LiveCapture {
		t.Fatalf("LiveCapture must default to false for safe isolation")
	}
	if sc.UpButton != 4 || sc.DownButton != 3 {
		t.Fatalf("unexpected default buttons: up=%d down=%d", sc.UpButton, sc.DownButton)
	}
	if sc.UpHoldMs != 190 || sc.DownHoldMs != 240 || sc.RepeatIntervalMs != 45 || sc.ChordHoldMs != 240 {
		t.Fatalf("unexpected default timings: %+v", sc)
	}
	if sc.Slots.UpTap != "return" || sc.Slots.UpHold != "hold:fn" ||
		sc.Slots.DownTap != "delete" || sc.Slots.DownHold != "repeat:delete" ||
		sc.Slots.ChordTap != "f1" || sc.Slots.ChordHold != "escape" {
		t.Fatalf("unexpected default 6-slot preset: %+v", sc.Slots)
	}

	cases := []struct {
		in   string
		kind SlotKind
		key  string
		out  string
	}{
		{"return", SlotKindKey, "return", "return"},
		{"Cmd+Shift+P", SlotKindKey, "cmd+shift+p", "cmd+shift+p"},
		{"hold:fn", SlotKindHold, "fn", "hold:fn"},
		{"repeat:delete", SlotKindRepeat, "delete", "repeat:delete"},
		{"passthrough", SlotKindPassthrough, "", "passthrough"},
		{"", SlotKindPassthrough, "", "passthrough"},
	}
	for _, tc := range cases {
		sp := ParseSlotSpec(tc.in)
		if sp.Kind != tc.kind || sp.Key != tc.key {
			t.Errorf("ParseSlotSpec(%q) = %+v, want kind=%q key=%q", tc.in, sp, tc.kind, tc.key)
		}
		if got := FormatSlotSpec(sp); got != tc.out {
			t.Errorf("FormatSlotSpec(%+v) = %q, want %q", sp, got, tc.out)
		}
	}
}

func TestNormalizeProtectsMiddleButton(t *testing.T) {
	sc := DefaultSideChordConfig()
	sc.UpButton = 2
	sc.DownButton = 2
	sc.Normalize()
	if sc.UpButton == 2 || sc.DownButton == 2 {
		t.Fatalf("Normalize allowed middle click button 2: %+v", sc)
	}
}

func TestEnsureSaveAndHotReloadWatcher(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	cfg, err := EnsureAndLoad(cfgPath)
	if err != nil {
		t.Fatalf("EnsureAndLoad failed: %v", err)
	}

	reloadedCh := make(chan AppConfig, 1)
	w := NewWatcher(cfgPath, 40*time.Millisecond, func(c AppConfig) {
		select {
		case reloadedCh <- c:
		default:
		}
	}, nil)
	w.Start()
	defer w.Stop()

	// Modify file externally and verify watcher hot-reloads it.
	sc := cfg.SideChord()
	sc.Slots.UpTap = "cmd+k"
	sc.UpHoldMs = 210
	cfg.SetSideChord(sc)
	if err := SaveAtomic(cfgPath, cfg); err != nil {
		t.Fatalf("SaveAtomic failed: %v", err)
	}

	select {
	case updated := <-reloadedCh:
		got := updated.SideChord()
		if got.Slots.UpTap != "cmd+k" || got.UpHoldMs != 210 {
			t.Fatalf("hot-reloaded config mismatch: %+v", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for config.json hot reload")
	}
}

func TestMouseDPIConfigDefaultsNormalizeAndPersist(t *testing.T) {
	cfg := DefaultAppConfig()
	md := cfg.MouseDPI()
	if !md.Enabled {
		t.Fatalf("MouseDPI should be enabled by default")
	}
	if md.AutoApplyOnLaunch {
		t.Fatalf("AutoApplyOnLaunch must default to false for safe isolation")
	}

	md.AutoApplyOnLaunch = true
	md.PreferredDPI = map[string]int{
		" 046D:B027 ": 1100,
		"invalid-low": 10,
		"invalid-hi":  99999,
		"":            800,
	}
	cfg.SetMouseDPI(md)

	cfgPath := filepath.Join(t.TempDir(), "config.json")
	if err := SaveAtomic(cfgPath, cfg); err != nil {
		t.Fatalf("SaveAtomic failed: %v", err)
	}
	reloaded, err := EnsureAndLoad(cfgPath)
	if err != nil {
		t.Fatalf("EnsureAndLoad failed: %v", err)
	}
	got := reloaded.MouseDPI()
	if !got.AutoApplyOnLaunch {
		t.Fatalf("expected AutoApplyOnLaunch=true after reload")
	}
	if len(got.PreferredDPI) != 1 || got.PreferredDPI["046D:B027"] != 1100 {
		t.Fatalf("unexpected normalized PreferredDPI: %+v", got.PreferredDPI)
	}
}
