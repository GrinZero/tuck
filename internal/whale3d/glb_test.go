package whale3d_test

import (
	"testing"

	"github.com/pocketlake/tuck/assets"
	"github.com/pocketlake/tuck/internal/whale3d"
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

func TestProceduralScenePropsAndQAInvariants(t *testing.T) {
	parts := whale3d.BuildSceneProps()
	counts := map[whale3d.SceneMode]int{}
	hasLightMenuBarHidden := false
	hasLightMenuBarVis := false
	steamCount := 0
	for _, p := range parts {
		counts[p.Scene]++
		if len(p.Prim.Vertices) == 0 || len(p.Prim.Indices) == 0 {
			t.Fatalf("empty procedural mesh for scene=%s tag=%s", p.Scene, p.Tag)
		}
		if p.Tag == "menubar_hidden_dot" && p.LightMat != nil {
			hasLightMenuBarHidden = true
		}
		if p.Tag == "menubar_vis_dot" && p.LightMat != nil {
			hasLightMenuBarVis = true
		}
		if p.Tag == "coffee_steam" {
			steamCount++
			// QA Fix #5: steam pearls stay comfortably below the whale's chin (y <= -0.80).
			if p.Transform[13] > -0.80 {
				t.Fatalf("coffee steam pearl too high (y=%.3f), must stay <= -0.80 below whale chin", p.Transform[13])
			}
		}
	}
	for _, mode := range []whale3d.SceneMode{whale3d.SceneOverview, whale3d.SceneMenuBar, whale3d.SceneCapture, whale3d.SceneKeepAwake} {
		if counts[mode] == 0 {
			t.Fatalf("missing procedural 3D props for scene %s", mode)
		}
	}
	if !hasLightMenuBarHidden || !hasLightMenuBarVis {
		t.Fatalf("expected Light-mode contrast overrides for both hidden and visible MenuBar 3D beads")
	}
	if steamCount != 3 {
		t.Fatalf("expected 3 steam pearls on KeepAwake coffee cup, got %d", steamCount)
	}
}
