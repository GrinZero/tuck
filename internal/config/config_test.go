package config

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pocketlake/tuck/internal/brand"
)

func TestDefaultsAndSlotParsing(t *testing.T) {
	cfg := DefaultAppConfig()
	sc := cfg.SideChord()

	if cfg.ShowTrayTitle {
		t.Fatal("new configurations should show only the tray icon by default")
	}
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

	// Check that MarkSaved suppresses redundant host-save reload and Stop() returns immediately.
	sc2 := cfg.SideChord()
	sc2.UpHoldMs = 230
	cfg.SetSideChord(sc2)
	w.MarkSaved(cfg)
	if err := SaveAtomic(cfgPath, cfg); err != nil {
		t.Fatalf("SaveAtomic self-save failed: %v", err)
	}
	select {
	case unexpected := <-reloadedCh:
		t.Fatalf("MarkSaved failed to suppress host self-save reload: %+v", unexpected.SideChord())
	case <-time.After(60 * time.Millisecond):
	}
}

func TestMouseDPIConfigDefaultsNormalizeAndPersist(t *testing.T) {
	cfg := DefaultAppConfig()
	md := cfg.MouseDPI()
	if !md.Enabled {
		t.Fatalf("MouseDPI should be enabled by default")
	}
	if !md.AutoApplyOnLaunch {
		t.Fatalf("AutoApplyOnLaunch should default to true (safe because PreferredDPI starts empty)")
	}
	if !md.AutoRestoreOnReconnect {
		t.Fatalf("AutoRestoreOnReconnect should default to true (safe because PreferredDPI starts empty)")
	}
	if len(md.PreferredDPI) != 0 {
		t.Fatalf("PreferredDPI must start empty so fresh runs never mutate hardware DPI: %+v", md.PreferredDPI)
	}

	md.AutoApplyOnLaunch = false
	md.AutoRestoreOnReconnect = false
	md.PreferredDPI = map[string]int{
		" 046D:B027 ": 1100,
		"invalid-low": 10,
		"invalid-hi":  99999,
		"":            800,
	}
	md.SetPreferredDPI("046D:B027:SERIAL1", "046D:B027", 1150)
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
	if got.AutoApplyOnLaunch || got.AutoRestoreOnReconnect {
		t.Fatalf("expected explicit false toggles preserved after reload: %+v", got)
	}
	if v, ok := got.PreferredDPIFor("046D:B027:SERIAL1", "046D:B027"); !ok || v != 1150 {
		t.Fatalf("PreferredDPIFor exact match = (%d, %v), want (1150, true)", v, ok)
	}
	if v, ok := got.PreferredDPIFor("046D:B027:NEWLOC", "046D:B027"); !ok || v != 1150 {
		t.Fatalf("PreferredDPIFor model fallback = (%d, %v), want (1150, true)", v, ok)
	}

	// Legacy config JSON lacking auto_restore_on_reconnect inherits true while keeping explicit auto_apply_on_launch=false.
	legacyPath := filepath.Join(t.TempDir(), "legacy-dpi.json")
	rawLegacy := `{"schema_version":3,"launch_hidden":true,"show_tray_title":true,"plugins":{"dev.pocketlake.tuck.mouse-dpi":{"enabled":true,"config":{"enabled":true,"auto_apply_on_launch":false,"preferred_dpi":{"046D:B027":1100}}}}}`
	if err := os.WriteFile(legacyPath, []byte(rawLegacy), 0o600); err != nil {
		t.Fatalf("write legacy dpi config: %v", err)
	}
	upgraded, err := EnsureAndLoad(legacyPath)
	if err != nil {
		t.Fatalf("EnsureAndLoad legacy dpi config: %v", err)
	}
	umd := upgraded.MouseDPI()
	if umd.AutoApplyOnLaunch {
		t.Fatalf("expected explicit legacy auto_apply_on_launch=false to be preserved")
	}
	if !umd.AutoRestoreOnReconnect {
		t.Fatalf("expected missing auto_restore_on_reconnect to default to true")
	}
}

func TestCaptureHotkeysDefaultF1F3AndMigration(t *testing.T) {
	cfg := DefaultAppConfig()
	cc := cfg.Capture()
	if cc.RegionHotkey != "f1" {
		t.Fatalf("default RegionHotkey = %q, want f1", cc.RegionHotkey)
	}
	if cc.PinHotkey != "f3" {
		t.Fatalf("default PinHotkey = %q, want f3", cc.PinHotkey)
	}
	if cc.TogglePinsHotkey != "cmd+shift+h" {
		t.Fatalf("default TogglePinsHotkey = %q, want cmd+shift+h", cc.TogglePinsHotkey)
	}

	// Normalize recovers empty hotkey fields to F1 / F3.
	empty := CaptureConfig{RegionHotkey: "  ", PinHotkey: "", TogglePinsHotkey: ""}
	empty.Normalize()
	if empty.RegionHotkey != "f1" || empty.PinHotkey != "f3" || empty.TogglePinsHotkey != "cmd+shift+h" {
		t.Fatalf("Normalize failed to restore F1/F3 defaults: %+v", empty)
	}

	// Legacy v2 untouched defaults (cmd+shift+a / cmd+shift+p) migrate cleanly to f1 / f3.
	dir := t.TempDir()
	legacyPath := filepath.Join(dir, "legacy.json")
	legacyCfg := DefaultAppConfig()
	legacyCfg.SchemaVersion = 2
	legacyCap := DefaultCaptureConfig()
	legacyCap.RegionHotkey = "cmd+shift+a"
	legacyCap.PinHotkey = "cmd+shift+p"
	legacyCfg.SetCapture(legacyCap)
	if err := SaveAtomic(legacyPath, legacyCfg); err != nil {
		t.Fatalf("SaveAtomic legacy failed: %v", err)
	}
	migrated, err := EnsureAndLoad(legacyPath)
	if err != nil {
		t.Fatalf("EnsureAndLoad legacy failed: %v", err)
	}
	if migrated.SchemaVersion != 3 {
		t.Fatalf("migrated SchemaVersion = %d, want 3", migrated.SchemaVersion)
	}
	if got := migrated.Capture(); got.RegionHotkey != "f1" || got.PinHotkey != "f3" {
		t.Fatalf("legacy default hotkeys did not migrate to f1/f3: %+v", got)
	}

	// Explicit custom hotkeys are preserved across migration.
	customPath := filepath.Join(dir, "custom.json")
	customCfg := DefaultAppConfig()
	customCfg.SchemaVersion = 2
	customCap := DefaultCaptureConfig()
	customCap.RegionHotkey = "alt+f2"
	customCap.PinHotkey = "alt+f4"
	customCfg.SetCapture(customCap)
	if err := SaveAtomic(customPath, customCfg); err != nil {
		t.Fatalf("SaveAtomic custom failed: %v", err)
	}
	loadedCustom, err := EnsureAndLoad(customPath)
	if err != nil {
		t.Fatalf("EnsureAndLoad custom failed: %v", err)
	}
	if got := loadedCustom.Capture(); got.RegionHotkey != "alt+f2" || got.PinHotkey != "alt+f4" {
		t.Fatalf("custom hotkeys were overwritten during migration: %+v", got)
	}
}

func TestLegacyOrgPluginKeysMigrateToPocketlakeIDs(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")

	sc := DefaultSideChordConfig()
	sc.Slots.UpTap = "cmd+k"
	scRaw, err := json.Marshal(sc)
	if err != nil {
		t.Fatalf("marshal side-chord config: %v", err)
	}

	legacy := AppConfig{
		SchemaVersion: 3,
		LaunchHidden:  true,
		ShowTrayTitle: true,
		Plugins: map[string]PluginRecord{
			"dev.legacyorg.tuck.side-chord": {
				Enabled: true,
				Config:  scRaw,
			},
		},
	}
	data, err := json.MarshalIndent(legacy, "", "  ")
	if err != nil {
		t.Fatalf("marshal legacy app config: %v", err)
	}
	if err := os.WriteFile(cfgPath, data, 0o600); err != nil {
		t.Fatalf("write legacy config: %v", err)
	}

	loaded, err := EnsureAndLoad(cfgPath)
	if err != nil {
		t.Fatalf("EnsureAndLoad failed: %v", err)
	}
	if _, exists := loaded.Plugins["dev.legacyorg.tuck.side-chord"]; exists {
		t.Fatalf("legacy plugin key was not cleaned up: %+v", loaded.Plugins)
	}
	if _, exists := loaded.Plugins[brand.SideChordPluginID]; !exists {
		t.Fatalf("expected migrated key %q in plugins map", brand.SideChordPluginID)
	}
	if got := loaded.SideChord(); got.Slots.UpTap != "cmd+k" {
		t.Fatalf("migrated side-chord UpTap = %q, want cmd+k", got.Slots.UpTap)
	}
}

func TestHotkeyNormalizationAndLegacyMigration(t *testing.T) {
	if brand.DefaultRescueHotkey != "cmd+alt+t" {
		t.Fatalf("DefaultRescueHotkey = %q, want cmd+alt+t (nsgo requires alt, not opt)", brand.DefaultRescueHotkey)
	}

	cases := map[string]string{
		"cmd+opt+t":         "cmd+alt+t",
		"ctrl+opt+t":        "ctrl+alt+t",
		"Command+Option+T":  "cmd+alt+t",
		"Control + Opt + H": "ctrl+alt+h",
		"cmd+shift+t":       "cmd+shift+t",
		"  ":                "",
	}
	for in, want := range cases {
		if got := NormalizeHotkey(in); got != want {
			t.Errorf("NormalizeHotkey(%q) = %q, want %q", in, got, want)
		}
	}

	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "legacy-opt-hidden-apps.json")
	raw := `{
		"schema_version": 3,
		"launch_hidden": true,
		"show_tray_title": true,
		"rescue_hotkey": "cmd+opt+t",
		"plugins": {
			"dev.pocketlake.tuck.menubar": {
				"enabled": true,
				"config": {
					"enabled": true,
					"collapsed": true,
					"hidden_apps": ["飞书", "Docker"],
					"hidden_items": ["Docker", "Raycast"]
				}
			},
			"dev.pocketlake.tuck.capture": {
				"enabled": true,
				"config": {
					"enabled": true,
					"region_hotkey": "cmd+opt+a",
					"pin_hotkey": "f3",
					"toggle_pins_hotkey": "ctrl+opt+h"
				}
			}
		}
	}`
	if err := os.WriteFile(cfgPath, []byte(raw), 0o600); err != nil {
		t.Fatalf("write legacy config: %v", err)
	}

	loaded, err := EnsureAndLoad(cfgPath)
	if err != nil {
		t.Fatalf("EnsureAndLoad failed: %v", err)
	}
	if loaded.RescueHotkey != "cmd+alt+t" {
		t.Fatalf("loaded RescueHotkey = %q, want cmd+alt+t", loaded.RescueHotkey)
	}
	cc := loaded.Capture()
	if cc.RegionHotkey != "cmd+alt+a" || cc.TogglePinsHotkey != "ctrl+alt+h" {
		t.Fatalf("loaded Capture hotkeys not normalized: %+v", cc)
	}
	mc := loaded.MenuBar()
	wantHidden := map[string]bool{"Docker": true, "Raycast": true, "飞书": true}
	if len(mc.HiddenItems) != len(wantHidden) {
		t.Fatalf("merged HiddenItems = %v, want 3 unique items", mc.HiddenItems)
	}
	for _, item := range mc.HiddenItems {
		if !wantHidden[item] {
			t.Fatalf("unexpected merged HiddenItem %q in %v", item, mc.HiddenItems)
		}
	}
}

func TestAppConfigCloneDeepIsolationAndConcurrentSaveRace(t *testing.T) {
	orig := DefaultAppConfig()
	mc := orig.MenuBar()
	mc.HiddenItems = []string{"Docker", "Lark"}
	orig.SetMenuBar(mc)
	md := orig.MouseDPI()
	md.SetPreferredDPI("046D:B027:S1", "046D:B027", 1200)
	orig.SetMouseDPI(md)

	cloned := orig.Clone()
	// Mutate clone maps and slices aggressively; original must remain untouched.
	clonedRec := cloned.Plugins[brand.MenuBarPluginID]
	clonedRec.Enabled = false
	if len(clonedRec.Config) > 0 {
		clonedRec.Config[0] = 'X'
	}
	cloned.Plugins[brand.MenuBarPluginID] = clonedRec
	cloned.Plugins["extra.plugin"] = PluginRecord{Enabled: true, Config: json.RawMessage(`{}`)}

	if !orig.Plugins[brand.MenuBarPluginID].Enabled {
		t.Fatalf("mutating cloned Plugins record mutated original")
	}
	if _, exists := orig.Plugins["extra.plugin"]; exists {
		t.Fatalf("inserting into cloned Plugins map mutated original")
	}
	if got := orig.MenuBar(); len(got.HiddenItems) != 2 || got.HiddenItems[0] != "Docker" {
		t.Fatalf("mutating cloned raw config bytes corrupted original: %+v", got)
	}

	// Concurrent SaveAtomic + mutation stress test (catches concurrent map read/write under -race).
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	var mu sync.Mutex
	shared := orig.Clone()

	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 20; i++ {
				mu.Lock()
				md := shared.MouseDPI()
				md.SetPreferredDPI("046D:B027:S1", "046D:B027", 800+((id*20+i)%10)*50)
				shared.SetMouseDPI(md)
				snap := shared.Clone()
				mu.Unlock()

				if err := SaveAtomic(cfgPath, snap); err != nil {
					t.Errorf("concurrent SaveAtomic failed: %v", err)
					return
				}
			}
		}(g)
	}
	wg.Wait()

	// Verify final config is valid JSON and no orphan temp files leaked.
	if _, err := EnsureAndLoad(cfgPath); err != nil {
		t.Fatalf("EnsureAndLoad after concurrent saves failed: %v", err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	for _, e := range entries {
		if e.Name() != "config.json" {
			t.Fatalf("orphan temp file leaked after SaveAtomic: %q", e.Name())
		}
	}
}

func TestWatcherIdempotentLifecycleAndPanicRecovery(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "watcher-safe.json")
	cfg, err := EnsureAndLoad(cfgPath)
	if err != nil {
		t.Fatalf("EnsureAndLoad: %v", err)
	}

	// Stop without Start must never panic or block.
	unstarted := NewWatcher(cfgPath, 20*time.Millisecond, nil, nil)
	unstarted.Stop()
	unstarted.Stop()

	// Panicking onReload callback must be recovered and watcher must remain responsive & stoppable.
	var calls atomic.Int32
	w := NewWatcher(cfgPath, 20*time.Millisecond, func(AppConfig) {
		calls.Add(1)
		panic("simulated reload callback panic")
	}, func(error) {
		panic("simulated error callback panic")
	})
	w.Start()
	w.Start() // idempotent second Start

	sc := cfg.SideChord()
	sc.UpHoldMs = 205
	cfg.SetSideChord(sc)
	if err := SaveAtomic(cfgPath, cfg); err != nil {
		t.Fatalf("SaveAtomic: %v", err)
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && calls.Load() == 0 {
		time.Sleep(15 * time.Millisecond)
	}
	if calls.Load() == 0 {
		t.Fatalf("expected panicking reload callback to be invoked at least once")
	}

	// Concurrent Stop calls must all return cleanly without double-close panic.
	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			w.Stop()
		}()
	}
	wg.Wait()
}

// Regression test for P1 #2:
// Deleting and recreating the parent config directory while Watcher is running MUST NOT
// permanently detach kqueue; subsequent config updates must still hot-reload automatically.
func TestWatcherSurvivesParentDirDeleteAndRecreate(t *testing.T) {
	cfgDir := filepath.Join(t.TempDir(), "nested", "tuck")
	cfgPath := filepath.Join(cfgDir, "config.json")
	cfg, err := EnsureAndLoad(cfgPath)
	if err != nil {
		t.Fatalf("EnsureAndLoad failed: %v", err)
	}

	reloadedCh := make(chan AppConfig, 4)
	w := NewWatcher(cfgPath, 40*time.Millisecond, func(c AppConfig) {
		select {
		case reloadedCh <- c:
		default:
		}
	}, nil)
	w.Start()
	defer w.Stop()

	// Remove the entire parent directory tree and recreate it.
	if err := os.RemoveAll(cfgDir); err != nil {
		t.Fatalf("RemoveAll(%s): %v", cfgDir, err)
	}
	time.Sleep(120 * time.Millisecond)

	sc := cfg.SideChord()
	sc.Slots.UpTap = "cmd+shift+r"
	sc.UpHoldMs = 260
	cfg.SetSideChord(sc)
	if err := SaveAtomic(cfgPath, cfg); err != nil {
		t.Fatalf("SaveAtomic after parent dir recreate failed: %v", err)
	}

	select {
	case updated := <-reloadedCh:
		got := updated.SideChord()
		if got.Slots.UpTap != "cmd+shift+r" || got.UpHoldMs != 260 {
			t.Fatalf("reloaded config after dir recreate mismatch: %+v", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Watcher lost contact after parent directory delete & recreate")
	}
}

// Regression test for P1 #3:
// Concurrent AppConfig.Clone() + SaveAtomicAndMark while mutating cfg.Plugins under a mutex
// must be 100% free of concurrent map iteration/write races and suppress host self-save reloads.
func TestSaveAtomicAndMarkConcurrentMapSafety(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	cfg, err := EnsureAndLoad(cfgPath)
	if err != nil {
		t.Fatalf("EnsureAndLoad failed: %v", err)
	}

	var unexpectedReloads sync.Mutex
	reloadCount := 0
	w := NewWatcher(cfgPath, 30*time.Millisecond, func(AppConfig) {
		unexpectedReloads.Lock()
		reloadCount++
		unexpectedReloads.Unlock()
	}, nil)
	w.Start()
	defer w.Stop()

	var mu sync.Mutex
	var saveMu sync.Mutex
	var wg sync.WaitGroup
	for g := 0; g < 4; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 25; i++ {
				mu.Lock()
				mc := cfg.MenuBar()
				mc.AutoCollapseSec = 3 + ((id + i) % 10)
				cfg.SetMenuBar(mc)
				sc := cfg.SideChord()
				sc.UpHoldMs = 150 + i
				cfg.SetSideChord(sc)
				snapshot := cfg.Clone()
				mu.Unlock()

				saveMu.Lock()
				if err := SaveAtomicAndMark(cfgPath, snapshot, w); err != nil {
					t.Errorf("SaveAtomicAndMark failed: %v", err)
				}
				saveMu.Unlock()
			}
		}(g)
	}
	wg.Wait()
	time.Sleep(100 * time.Millisecond)

	unexpectedReloads.Lock()
	gotReloads := reloadCount
	unexpectedReloads.Unlock()
	if gotReloads != 0 {
		t.Fatalf("expected 0 self-save reloads with SaveAtomicAndMark, got %d", gotReloads)
	}
}

// Regression test for Round-2 P1 #2:
// After host self-saves A and then self-saves B, an immediate external edit reverting
// config.json back to A (within milliseconds) MUST still trigger hot reload instead of
// being swallowed by a historical self-save hash set.
func TestWatcherReloadsExternalRevertToPriorSelfSavedContent(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	cfgA, err := EnsureAndLoad(cfgPath)
	if err != nil {
		t.Fatalf("EnsureAndLoad failed: %v", err)
	}

	reloadedCh := make(chan AppConfig, 4)
	w := NewWatcher(cfgPath, 30*time.Millisecond, func(c AppConfig) {
		select {
		case reloadedCh <- c:
		default:
		}
	}, nil)
	w.Start()
	defer w.Stop()

	// Host self-saves A.
	scA := cfgA.SideChord()
	scA.Slots.UpTap = "cmd+1"
	cfgA.SetSideChord(scA)
	if err := SaveAtomicAndMark(cfgPath, cfgA, w); err != nil {
		t.Fatalf("SaveAtomicAndMark(A): %v", err)
	}

	// Host self-saves B.
	cfgB := cfgA.Clone()
	scB := cfgB.SideChord()
	scB.Slots.UpTap = "cmd+2"
	cfgB.SetSideChord(scB)
	if err := SaveAtomicAndMark(cfgPath, cfgB, w); err != nil {
		t.Fatalf("SaveAtomicAndMark(B): %v", err)
	}

	// Ensure neither host self-save triggered an external reload.
	select {
	case unexpected := <-reloadedCh:
		t.Fatalf("unexpected self-save reload: %+v", unexpected.SideChord())
	case <-time.After(60 * time.Millisecond):
	}

	// Immediately (well inside 2s) revert config.json externally back to exact content A.
	if err := SaveAtomic(cfgPath, cfgA); err != nil {
		t.Fatalf("external SaveAtomic(A): %v", err)
	}

	select {
	case updated := <-reloadedCh:
		if got := updated.SideChord().Slots.UpTap; got != "cmd+1" {
			t.Fatalf("external revert to A reloaded wrong UpTap=%q, want cmd+1", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Watcher swallowed external revert to prior self-saved config A")
	}
}

// Regression test for Final Audit P1 #3:
// While a stale host save has already written & fsynced its temp file and is about to commit
// os.Rename, an external edit + hot-reload (or un-reloaded external write) lands on disk.
// SaveAtomicAndMarkIf MUST abort with ErrSaveSuperseded, remove the stale temp file, keep the
// external edit intact on disk, and never deduplicate/swallow the external change.
func TestSaveAtomicAndMarkIfAbortsStaleRenameAfterExternalEditDuringSync(t *testing.T) {
	t.Run("SupersededByShouldCommitAfterReload", func(t *testing.T) {
		cfgPath := filepath.Join(t.TempDir(), "config.json")
		initial, err := EnsureAndLoad(cfgPath)
		if err != nil {
			t.Fatalf("EnsureAndLoad: %v", err)
		}

		var saveSeq atomic.Uint64
		saveSeq.Store(1)
		reloadedCh := make(chan AppConfig, 2)
		w := NewWatcher(cfgPath, 30*time.Millisecond, func(c AppConfig) {
			saveSeq.Add(1) // mirrors Controller's synchronous saveSeq++ in watcher onChange
			select {
			case reloadedCh <- c:
			default:
			}
		}, nil)
		w.Start()
		defer w.Stop()

		staleCfg := initial.Clone()
		scStale := staleCfg.SideChord()
		scStale.Slots.UpTap = "cmd+1"
		staleCfg.SetSideChord(scStale)

		extCfg := initial.Clone()
		scExt := extCfg.SideChord()
		scExt.Slots.UpTap = "cmd+9"
		extCfg.SetSideChord(scExt)

		var capturedTmp atomic.Value
		entered := make(chan struct{})
		release := make(chan struct{})
		var once sync.Once
		hook := func(tmpPath string) {
			once.Do(func() {
				capturedTmp.Store(tmpPath)
				close(entered)
				<-release
			})
		}
		testBeforeRenameHook.Store(&hook)
		defer testBeforeRenameHook.Store(nil)

		mySeq := saveSeq.Load()
		saveErrCh := make(chan error, 1)
		go func() {
			saveErrCh <- SaveAtomicAndMarkIf(cfgPath, staleCfg, w, func() bool {
				return saveSeq.Load() == mySeq
			})
		}()

		select {
		case <-entered:
		case <-time.After(time.Second):
			t.Fatal("timed out waiting for SaveAtomicAndMarkIf after temp file Sync")
		}

		// External edit lands and hot-reloads while the stale save is paused after Sync.
		if err := SaveAtomic(cfgPath, extCfg); err != nil {
			t.Fatalf("external SaveAtomic: %v", err)
		}
		select {
		case got := <-reloadedCh:
			if got.SideChord().Slots.UpTap != "cmd+9" {
				t.Fatalf("expected external reload cmd+9, got %q", got.SideChord().Slots.UpTap)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for external hot reload")
		}

		// Unblock stale rename -> MUST abort with ErrSaveSuperseded and clean up its temp file!
		close(release)
		err = <-saveErrCh
		if !errors.Is(err, ErrSaveSuperseded) {
			t.Fatalf("expected ErrSaveSuperseded, got %v", err)
		}
		if tmpPath, _ := capturedTmp.Load().(string); tmpPath != "" {
			if _, statErr := os.Stat(tmpPath); !os.IsNotExist(statErr) {
				t.Fatalf("superseded temp file was not removed: %s (err=%v)", tmpPath, statErr)
			}
		}
		onDisk, err := EnsureAndLoad(cfgPath)
		if err != nil {
			t.Fatalf("EnsureAndLoad after superseded save: %v", err)
		}
		if got := onDisk.SideChord().Slots.UpTap; got != "cmd+9" {
			t.Fatalf("stale rename clobbered external config: on-disk UpTap=%q, want cmd+9", got)
		}
	})

	t.Run("SupersededByUnreloadedDiskChangeBeforeCheckOnce", func(t *testing.T) {
		cfgPath := filepath.Join(t.TempDir(), "config.json")
		initial, err := EnsureAndLoad(cfgPath)
		if err != nil {
			t.Fatalf("EnsureAndLoad: %v", err)
		}
		// Watcher NOT started yet so checkOnce cannot run before SaveAtomicAndMarkIf locks ioMu.
		w := NewWatcher(cfgPath, 30*time.Millisecond, nil, nil)

		staleCfg := initial.Clone()
		scStale := staleCfg.SideChord()
		scStale.Slots.UpTap = "cmd+2"
		staleCfg.SetSideChord(scStale)

		extCfg := initial.Clone()
		scExt := extCfg.SideChord()
		scExt.Slots.UpTap = "cmd+8"
		extCfg.SetSideChord(scExt)

		var capturedTmp atomic.Value
		hook := func(tmpPath string) {
			capturedTmp.Store(tmpPath)
			// External edit lands on disk during Sync BEFORE watcher processes it.
			_ = SaveAtomic(cfgPath, extCfg)
		}
		testBeforeRenameHook.Store(&hook)
		defer testBeforeRenameHook.Store(nil)

		err = SaveAtomicAndMarkIf(cfgPath, staleCfg, w, func() bool { return true })
		if !errors.Is(err, ErrSaveSuperseded) {
			t.Fatalf("expected ErrSaveSuperseded when disk changed before ioMu lock, got %v", err)
		}
		if tmpPath, _ := capturedTmp.Load().(string); tmpPath != "" {
			if _, statErr := os.Stat(tmpPath); !os.IsNotExist(statErr) {
				t.Fatalf("superseded temp file leaked: %s", tmpPath)
			}
		}
		onDisk, err := EnsureAndLoad(cfgPath)
		if err != nil {
			t.Fatalf("EnsureAndLoad: %v", err)
		}
		if got := onDisk.SideChord().Slots.UpTap; got != "cmd+8" {
			t.Fatalf("stale rename overwrote un-reloaded external config: UpTap=%q, want cmd+8", got)
		}
	})
}

func TestMenuBarSeparatorStyleDefaultWhaleAndLegacyCompat(t *testing.T) {
	def := DefaultMenuBarConfig()
	if def.SeparatorStyle != "whale" {
		t.Fatalf("DefaultMenuBarConfig().SeparatorStyle = %q, want %q", def.SeparatorStyle, "whale")
	}

	appDef := DefaultAppConfig()
	if got := appDef.MenuBar().SeparatorStyle; got != "whale" {
		t.Fatalf("DefaultAppConfig().MenuBar().SeparatorStyle = %q, want %q", got, "whale")
	}

	// Unknown or empty separator styles normalize cleanly to default "whale".
	for _, raw := range []string{"", "unknown", "classic"} {
		mc := DefaultMenuBarConfig()
		mc.SeparatorStyle = raw
		mc.Normalize()
		if mc.SeparatorStyle != "whale" {
			t.Fatalf("Normalize(%q) = %q, want %q", raw, mc.SeparatorStyle, "whale")
		}
	}

	// Legacy user configs ("chevron" and "dots") deserialize and remain valid without error.
	for _, legacy := range []string{"chevron", "dots", "whale"} {
		cfgPath := filepath.Join(t.TempDir(), "config-"+legacy+".json")
		raw := `{"schema_version":3,"plugins":{"` + brand.MenuBarPluginID + `":{"enabled":true,"config":{"separator_style":"` + legacy + `"}}}}`
		if err := os.WriteFile(cfgPath, []byte(raw), 0o600); err != nil {
			t.Fatalf("write legacy config %q: %v", legacy, err)
		}
		loaded, err := EnsureAndLoad(cfgPath)
		if err != nil {
			t.Fatalf("EnsureAndLoad(%q) failed: %v", legacy, err)
		}
		if got := loaded.MenuBar().SeparatorStyle; got != legacy {
			t.Fatalf("legacy SeparatorStyle=%q normalized to %q, want %q", legacy, got, legacy)
		}
	}
}
