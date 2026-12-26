package whale3d

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
)

// Material holds linear PBR material parameters extracted from glTF 2.0.
type Material struct {
	Name      string
	BaseColor [3]float32
	Emissive  [3]float32
	Roughness float32
}

// Primitive holds interleaved [px, py, pz, nx, ny, nz] vertex data and uint32 indices.
type Primitive struct {
	Vertices   []float32 // 6 floats per vertex (pos.xyz, normal.xyz)
	Indices    []uint32
	MaterialID int
}

// Mesh holds one or more material primitives.
type Mesh struct {
	Name       string
	Primitives []Primitive
}

// Node represents a scene graph node in Tuck-Whale.glb.
type Node struct {
	Name        string
	MeshIndex   int // -1 if none
	Children    []int
	LocalMatrix Mat4
}

// Scene is the parsed multi-part glTF 2.0 model.
type Scene struct {
	RootNodes []int
	Nodes     []Node
	Meshes    []Mesh
	Materials []Material
}

// TriangleCount returns total triangles across all mesh primitives referenced by nodes.
func (s *Scene) TriangleCount() int {
	total := 0
	for _, n := range s.Nodes {
		if n.MeshIndex < 0 || n.MeshIndex >= len(s.Meshes) {
			continue
		}
		for _, p := range s.Meshes[n.MeshIndex].Primitives {
			total += len(p.Indices) / 3
		}
	}
	return total
}

type gltfDoc struct {
	Scene       int            `json:"scene"`
	Scenes      []gltfScene    `json:"scenes"`
	Nodes       []gltfNode     `json:"nodes"`
	Meshes      []gltfMesh     `json:"meshes"`
	Materials   []gltfMaterial `json:"materials"`
	Accessors   []gltfAccessor `json:"accessors"`
	BufferViews []gltfBufView  `json:"bufferViews"`
}

type gltfScene struct {
	Nodes []int `json:"nodes"`
}

type gltfNode struct {
	Name        string     `json:"name"`
	Mesh        *int       `json:"mesh"`
	Children    []int      `json:"children"`
	Translation []float32  `json:"translation"`
	Rotation    []float32  `json:"rotation"`
	Scale       []float32  `json:"scale"`
	Matrix      []float32  `json:"matrix"`
}

type gltfMesh struct {
	Name       string          `json:"name"`
	Primitives []gltfPrimitive `json:"primitives"`
}

type gltfPrimitive struct {
	Attributes map[string]int `json:"attributes"`
	Indices    *int           `json:"indices"`
	Material   *int           `json:"material"`
}

type gltfMaterial struct {
	Name           string               `json:"name"`
	EmissiveFactor []float32            `json:"emissiveFactor"`
	PBR            gltfPBR              `json:"pbrMetallicRoughness"`
	Extensions     gltfMaterialExt      `json:"extensions"`
}

type gltfPBR struct {
	BaseColorFactor []float32 `json:"baseColorFactor"`
	RoughnessFactor *float32  `json:"roughnessFactor"`
}

type gltfMaterialExt struct {
	EmissiveStrength *struct {
		EmissiveStrength float32 `json:"emissiveStrength"`
	} `json:"KHR_materials_emissive_strength"`
}

type gltfAccessor struct {
	BufferView    int    `json:"bufferView"`
	ByteOffset    int    `json:"byteOffset"`
	ComponentType int    `json:"componentType"`
	Count         int    `json:"count"`
	Type          string `json:"type"`
}

type gltfBufView struct {
	Buffer     int `json:"buffer"`
	ByteOffset int `json:"byteOffset"`
	ByteLength int `json:"byteLength"`
	ByteStride int `json:"byteStride"`
}

// ParseGLB parses a binary glTF 2.0 (.glb) payload into a render-ready Scene.
func ParseGLB(data []byte) (*Scene, error) {
	if len(data) < 20 {
		return nil, fmt.Errorf("glb too short: %d bytes", len(data))
	}
	if string(data[0:4]) != "glTF" {
		return nil, fmt.Errorf("invalid glb magic: %q", string(data[0:4]))
	}
	ver := binary.LittleEndian.Uint32(data[4:8])
	if ver != 2 {
		return nil, fmt.Errorf("unsupported glb version: %d", ver)
	}

	jsonLen := int(binary.LittleEndian.Uint32(data[12:16]))
	jsonType := binary.LittleEndian.Uint32(data[16:20])
	if jsonType != 0x4E4F534A || 20+jsonLen > len(data) {
		return nil, fmt.Errorf("invalid glb JSON chunk")
	}
	var doc gltfDoc
	if err := json.Unmarshal(data[20:20+jsonLen], &doc); err != nil {
		return nil, fmt.Errorf("decode glb JSON: %w", err)
	}

	binOffset := 20 + jsonLen
	if binOffset+8 > len(data) {
		return nil, fmt.Errorf("missing glb BIN chunk")
	}
	binLen := int(binary.LittleEndian.Uint32(data[binOffset : binOffset+4]))
	binType := binary.LittleEndian.Uint32(data[binOffset+4 : binOffset+8])
	if binType != 0x004E4942 || binOffset+8+binLen > len(data) {
		return nil, fmt.Errorf("invalid glb BIN chunk")
	}
	bin := data[binOffset+8 : binOffset+8+binLen]

	out := &Scene{
		Nodes:     make([]Node, len(doc.Nodes)),
		Meshes:    make([]Mesh, len(doc.Meshes)),
		Materials: make([]Material, len(doc.Materials)),
	}
	if doc.Scene >= 0 && doc.Scene < len(doc.Scenes) {
		out.RootNodes = append([]int(nil), doc.Scenes[doc.Scene].Nodes...)
	}

	for i, m := range doc.Materials {
		mat := Material{
			Name:      m.Name,
			BaseColor: [3]float32{1, 1, 1},
			Roughness: 0.5,
		}
		if len(m.PBR.BaseColorFactor) >= 3 {
			mat.BaseColor = [3]float32{m.PBR.BaseColorFactor[0], m.PBR.BaseColorFactor[1], m.PBR.BaseColorFactor[2]}
		}
		if m.PBR.RoughnessFactor != nil {
			mat.Roughness = *m.PBR.RoughnessFactor
		}
		if len(m.EmissiveFactor) >= 3 {
			mat.Emissive = [3]float32{m.EmissiveFactor[0], m.EmissiveFactor[1], m.EmissiveFactor[2]}
			if m.Extensions.EmissiveStrength != nil && m.Extensions.EmissiveStrength.EmissiveStrength > 0 {
				// Keep faithful to WebGL reference (which reads emissiveFactor directly,
				// slightly boosted by *1.25 in fragment shader).
			}
		}
		out.Materials[i] = mat
	}

	for i, n := range doc.Nodes {
		meshIdx := -1
		if n.Mesh != nil {
			meshIdx = *n.Mesh
		}
		local := Mat4Identity()
		if len(n.Matrix) == 16 {
			copy(local[:], n.Matrix)
		} else {
			t := [3]float32{0, 0, 0}
			q := [4]float32{0, 0, 0, 1}
			s := [3]float32{1, 1, 1}
			if len(n.Translation) == 3 {
				copy(t[:], n.Translation)
			}
			if len(n.Rotation) == 4 {
				copy(q[:], n.Rotation)
			}
			if len(n.Scale) == 3 {
				copy(s[:], n.Scale)
			}
			local = Mat4ComposeTRS(t, q, s)
		}
		out.Nodes[i] = Node{
			Name:        n.Name,
			MeshIndex:   meshIdx,
			Children:    append([]int(nil), n.Children...),
			LocalMatrix: local,
		}
	}

	readVec3 := func(accIdx int) ([][3]float32, error) {
		if accIdx < 0 || accIdx >= len(doc.Accessors) {
			return nil, fmt.Errorf("accessor %d out of range", accIdx)
		}
		acc := doc.Accessors[accIdx]
		if acc.ComponentType != 5126 || acc.Type != "VEC3" {
			return nil, fmt.Errorf("accessor %d expected float32 VEC3, got comp=%d type=%s", accIdx, acc.ComponentType, acc.Type)
		}
		bv := doc.BufferViews[acc.BufferView]
		stride := bv.ByteStride
		if stride == 0 {
			stride = 12
		}
		base := bv.ByteOffset + acc.ByteOffset
		res := make([][3]float32, acc.Count)
		for k := 0; k < acc.Count; k++ {
			off := base + k*stride
			if off+12 > len(bin) {
				return nil, fmt.Errorf("accessor %d out of BIN bounds", accIdx)
			}
			res[k][0] = math.Float32frombits(binary.LittleEndian.Uint32(bin[off : off+4]))
			res[k][1] = math.Float32frombits(binary.LittleEndian.Uint32(bin[off+4 : off+8]))
			res[k][2] = math.Float32frombits(binary.LittleEndian.Uint32(bin[off+8 : off+12]))
		}
		return res, nil
	}

	readIndices := func(accIdx int) ([]uint32, error) {
		if accIdx < 0 || accIdx >= len(doc.Accessors) {
			return nil, fmt.Errorf("index accessor %d out of range", accIdx)
		}
		acc := doc.Accessors[accIdx]
		bv := doc.BufferViews[acc.BufferView]
		base := bv.ByteOffset + acc.ByteOffset
		res := make([]uint32, acc.Count)
		switch acc.ComponentType {
		case 5123: // UNSIGNED_SHORT
			stride := bv.ByteStride
			if stride == 0 {
				stride = 2
			}
			for k := 0; k < acc.Count; k++ {
				off := base + k*stride
				if off+2 > len(bin) {
					return nil, fmt.Errorf("uint16 index out of bounds")
				}
				res[k] = uint32(binary.LittleEndian.Uint16(bin[off : off+2]))
			}
		case 5125: // UNSIGNED_INT
			stride := bv.ByteStride
			if stride == 0 {
				stride = 4
			}
			for k := 0; k < acc.Count; k++ {
				off := base + k*stride
				if off+4 > len(bin) {
					return nil, fmt.Errorf("uint32 index out of bounds")
				}
				res[k] = binary.LittleEndian.Uint32(bin[off : off+4])
			}
		case 5121: // UNSIGNED_BYTE
			stride := bv.ByteStride
			if stride == 0 {
				stride = 1
			}
			for k := 0; k < acc.Count; k++ {
				off := base + k*stride
				if off+1 > len(bin) {
					return nil, fmt.Errorf("uint8 index out of bounds")
				}
				res[k] = uint32(bin[off])
			}
		default:
			return nil, fmt.Errorf("unsupported index component type %d", acc.ComponentType)
		}
		return res, nil
	}

	for i, m := range doc.Meshes {
		mesh := Mesh{Name: m.Name, Primitives: make([]Primitive, 0, len(m.Primitives))}
		for _, p := range m.Primitives {
			posIdx, hasPos := p.Attributes["POSITION"]
			normIdx, hasNorm := p.Attributes["NORMAL"]
			if !hasPos || !hasNorm || p.Indices == nil {
				continue
			}
			positions, err := readVec3(posIdx)
			if err != nil {
				return nil, fmt.Errorf("mesh %s positions: %w", m.Name, err)
			}
			normals, err := readVec3(normIdx)
			if err != nil {
				return nil, fmt.Errorf("mesh %s normals: %w", m.Name, err)
			}
			indices, err := readIndices(*p.Indices)
			if err != nil {
				return nil, fmt.Errorf("mesh %s indices: %w", m.Name, err)
			}
			if len(positions) != len(normals) {
				return nil, fmt.Errorf("mesh %s pos/normal length mismatch", m.Name)
			}
			verts := make([]float32, len(positions)*6)
			for v := range positions {
				verts[v*6+0] = positions[v][0]
				verts[v*6+1] = positions[v][1]
				verts[v*6+2] = positions[v][2]
				verts[v*6+3] = normals[v][0]
				verts[v*6+4] = normals[v][1]
				verts[v*6+5] = normals[v][2]
			}
			matID := 0
			if p.Material != nil {
				matID = *p.Material
			}
			mesh.Primitives = append(mesh.Primitives, Primitive{
				Vertices:   verts,
				Indices:    indices,
				MaterialID: matID,
			})
		}
		out.Meshes[i] = mesh
	}

	return out, nil
}
