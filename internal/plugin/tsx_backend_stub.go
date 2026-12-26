package plugin

import (
	"context"
	"errors"
	"os"
	"path/filepath"
)

// ErrTSXTrackPlanned is returned when a phase-2 nsgo-tsx bundle is discovered
// before the signed sandboxed TSX runtime is enabled in phase 2.
var ErrTSXTrackPlanned = errors.New("nsgo-tsx sandboxed plugin track is reserved for phase 2")

// TSXBackendStub reserves the second plugin runtime track (signed sandboxed
// nsgo-tsx bundles) behind the exact same PluginBackend interface used by
// NativeExtBackend. Phase 2 only needs to swap Load() with the nsgo-tsx runtime.
type TSXBackendStub struct{}

// NewTSXBackendStub constructs the phase-2 nsgo-tsx placeholder backend.
func NewTSXBackendStub() *TSXBackendStub {
	return &TSXBackendStub{}
}

func (s *TSXBackendStub) Track() RuntimeTrack {
	return TrackTSX
}

// Discover looks for phase-2 nsgo-tsx plugin manifests (toolkit-tsx-plugin.yaml).
func (s *TSXBackendStub) Discover(dirs []string) ([]DiscoveredPlugin, error) {
	var found []DiscoveredPlugin
	for _, root := range dirs {
		if root == "" {
			continue
		}
		entries, err := os.ReadDir(root)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if !entry.IsDir() {
				continue
			}
			manifestPath := filepath.Join(root, entry.Name(), "toolkit-tsx-plugin.yaml")
			if _, err := os.Stat(manifestPath); err != nil {
				continue
			}
			found = append(found, DiscoveredPlugin{
				ID:           "tsx." + entry.Name(),
				Name:         entry.Name(),
				Version:      "0.0.0-planned",
				Track:        TrackTSX,
				ManifestPath: manifestPath,
				Dir:          filepath.Dir(manifestPath),
			})
		}
	}
	return found, nil
}

// Load returns ErrTSXTrackPlanned until phase-2 TSX sandboxing lands.
func (s *TSXBackendStub) Load(_ context.Context, _ DiscoveredPlugin, _ HostCallbacks) (PluginInstance, error) {
	return nil, ErrTSXTrackPlanned
}
