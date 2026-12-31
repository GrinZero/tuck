package whale3d_test

import (
	"encoding/binary"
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

func makeTestGLB(jsonChunk, binChunk []byte) []byte {
	pad4 := func(b []byte, fill byte) []byte {
		out := append([]byte(nil), b...)
		for len(out)%4 != 0 {
			out = append(out, fill)
		}
		return out
	}
	jc := pad4(jsonChunk, ' ')
	bc := pad4(binChunk, 0)
	totalLen := 12 + 8 + len(jc)
	if len(bc) > 0 {
		totalLen += 8 + len(bc)
	}
	buf := make([]byte, 0, totalLen)
	hdr := make([]byte, 12)
	binary.LittleEndian.PutUint32(hdr[0:4], 0x46546C67)
	binary.LittleEndian.PutUint32(hdr[4:8], 2)
	binary.LittleEndian.PutUint32(hdr[8:12], uint32(totalLen))
	buf = append(buf, hdr...)

	ch := make([]byte, 8)
	binary.LittleEndian.PutUint32(ch[0:4], uint32(len(jc)))
	binary.LittleEndian.PutUint32(ch[4:8], 0x4E4F534A)
	buf = append(buf, ch...)
	buf = append(buf, jc...)
	if len(bc) > 0 {
		binary.LittleEndian.PutUint32(ch[0:4], uint32(len(bc)))
		binary.LittleEndian.PutUint32(ch[4:8], 0x004E4942)
		buf = append(buf, ch...)
		buf = append(buf, bc...)
	}
	return buf
}

func TestParseGLBMalformedInputsNeverPanic(t *testing.T) {
	// 1. Overflowing uint32 jsonLen chunk header (previously caused int(20+jsonLen) wrap/panic on 32-bit or OOB slice).
	overflowJSON := make([]byte, 24)
	binary.LittleEndian.PutUint32(overflowJSON[0:4], 0x46546C67)
	binary.LittleEndian.PutUint32(overflowJSON[4:8], 2)
	binary.LittleEndian.PutUint32(overflowJSON[8:12], 24)
	binary.LittleEndian.PutUint32(overflowJSON[12:16], 0xFFFFFFFF)
	binary.LittleEndian.PutUint32(overflowJSON[16:20], 0x4E4F534A)

	// 2. Overflowing uint32 binLen chunk header.
	validTinyJSON := []byte(`{"nodes":[]}`)
	overflowBin := makeTestGLB(validTinyJSON, nil)
	binHdr := make([]byte, 8)
	binary.LittleEndian.PutUint32(binHdr[0:4], 0xFFFFFFFF)
	binary.LittleEndian.PutUint32(binHdr[4:8], 0x004E4942)
	overflowBin = append(overflowBin, binHdr...)

	// 3. Out-of-range bufferView / negative offsets / absurd count / small byteStride / out-of-bounds indices.
	cases := []struct {
		name string
		data []byte
	}{
		{"nil", nil},
		{"short", []byte("glTF")},
		{"bad_magic", make([]byte, 32)},
		{"overflow_json_len", overflowJSON},
		{"overflow_bin_len", overflowBin},
		{"invalid_json", makeTestGLB([]byte(`{broken`), nil)},
		{
			"bad_buffer_view_index",
			makeTestGLB([]byte(`{
				"accessors":[
					{"bufferView":99,"componentType":5126,"count":3,"type":"VEC3"},
					{"bufferView":0,"componentType":5125,"count":3,"type":"SCALAR"}
				],
				"meshes":[{"primitives":[{"attributes":{"POSITION":0,"NORMAL":0},"indices":1}]}]
			}`), make([]byte, 64)),
		},
		{
			"negative_offset_and_absurd_count",
			makeTestGLB([]byte(`{
				"bufferViews":[{"byteOffset":-16,"byteLength":64}],
				"accessors":[
					{"bufferView":0,"byteOffset":-4,"componentType":5126,"count":99999999,"type":"VEC3"},
					{"bufferView":0,"componentType":5125,"count":3,"type":"SCALAR"}
				],
				"meshes":[{"primitives":[{"attributes":{"POSITION":0,"NORMAL":0},"indices":1}]}]
			}`), make([]byte, 64)),
		},
		{
			"stride_smaller_than_element",
			makeTestGLB([]byte(`{
				"bufferViews":[{"byteOffset":0,"byteLength":64,"byteStride":2}],
				"accessors":[
					{"bufferView":0,"componentType":5126,"count":3,"type":"VEC3"},
					{"bufferView":0,"componentType":5125,"count":3,"type":"SCALAR"}
				],
				"meshes":[{"primitives":[{"attributes":{"POSITION":0,"NORMAL":0},"indices":1}]}]
			}`), make([]byte, 64)),
		},
		{
			"mul_overflow_stride_1_shl_62",
			makeTestGLB([]byte(`{
				"bufferViews":[{"byteOffset":0,"byteLength":64,"byteStride":4611686018427387904}],
				"accessors":[
					{"bufferView":0,"componentType":5126,"count":5,"type":"VEC3"},
					{"bufferView":0,"componentType":5125,"count":3,"type":"SCALAR"}
				],
				"meshes":[{"primitives":[{"attributes":{"POSITION":0,"NORMAL":0},"indices":1}]}]
			}`), make([]byte, 64)),
		},
		{
			"out_of_bounds_vertex_index",
			makeTestGLB([]byte(`{
				"bufferViews":[{"byteOffset":0,"byteLength":36},{"byteOffset":36,"byteLength":12}],
				"accessors":[
					{"bufferView":0,"componentType":5126,"count":3,"type":"VEC3"},
					{"bufferView":1,"componentType":5125,"count":3,"type":"SCALAR"}
				],
				"meshes":[{"primitives":[{"attributes":{"POSITION":0,"NORMAL":0},"indices":1}]}]
			}`), func() []byte {
				b := make([]byte, 48)
				binary.LittleEndian.PutUint32(b[36:40], 0)
				binary.LittleEndian.PutUint32(b[40:44], 1)
				binary.LittleEndian.PutUint32(b[44:48], 999) // OOB vertex index
				return b
			}()),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := whale3d.ParseGLB(tc.data); err == nil {
				t.Fatalf("expected error for malformed GLB %q, got nil", tc.name)
			}
		})
	}
}
