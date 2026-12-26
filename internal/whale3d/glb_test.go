package whale3d_test

import (
	"testing"

	"github.com/GrinZero/tuck/assets"
	"github.com/GrinZero/tuck/internal/whale3d"
)

func TestParseWhaleGLB(t *testing.T) {
	sc, err := whale3d.ParseGLB(assets.WhaleGLB)
	if err != nil {
		t.Fatalf("ParseGLB failed: %v", err)
	}
	if len(sc.Nodes) != 37 {
		t.Fatalf("nodes = %d, want 37", len(sc.Nodes))
	}
	if len(sc.Meshes) != 29 {
		t.Fatalf("meshes = %d, want 29", len(sc.Meshes))
	}
	if len(sc.Materials) != 13 {
		t.Fatalf("materials = %d, want 13", len(sc.Materials))
	}
	if tris := sc.TriangleCount(); tris != 63524 {
		t.Fatalf("triangles = %d, want 63524", tris)
	}

	required := map[string]bool{"Whale": false, "Jet": false, "UpKey": false, "UpCap": false, "DownKey": false, "DownCap": false}
	for _, n := range sc.Nodes {
		if _, ok := required[n.Name]; ok {
			required[n.Name] = true
		}
	}
	for name, seen := range required {
		if !seen {
			t.Errorf("missing expected GLB node %q", name)
		}
	}
}

func TestWGSLShadersCompile(t *testing.T) {
	if err := whale3d.ValidateShaders(); err != nil {
		t.Fatalf("WGSL shader compilation failed: %v", err)
	}
}
