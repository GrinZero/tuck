package whale3d

import (
	"encoding/binary"
	"math"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"

	"github.com/GrinZero/tuck/assets"
)

var (
	parsedOnce  sync.Once
	parsedScene *Scene
	parsedErr   error
)

func loadEmbeddedScene() (*Scene, error) {
	parsedOnce.Do(func() {
		parsedScene, parsedErr = ParseGLB(assets.WhaleGLB)
	})
	return parsedScene, parsedErr
}

// StageProps drives the real-time 3D Tuck Whale & dual side-keycap Metal view.
type StageProps struct {
	IsDark       func() bool
	HoverMask    func() int // bit 0 = up key, bit 1 = down key
	SelectedMask func() int // bit 0 = up key, bit 1 = down key
	Style        core.Style
	Children     []core.Node
	TestID       string
}

type gpuDrawItem struct {
	nodeIdx    int
	meshIdx    int
	primIdx    int
	vbuf       *gpu.Buffer
	ibuf       *gpu.Buffer
	indexCount uint32
	mat        Material
	ubo        *gpu.Buffer
	bindGroup  *gpu.BindGroup
}

type rendererState struct {
	dev      *gpu.Device
	scene    *Scene
	bgLayout *gpu.BindGroupLayout
	bgPipe   *gpu.Pipeline
	bgUBO    *gpu.Buffer
	bgGroup  *gpu.BindGroup

	meshLayout *gpu.BindGroupLayout
	meshPipe   *gpu.Pipeline
	draws      []gpuDrawItem

	progress [2]float32
	pressed  [2]float32
	lastAt   time.Time

	encodeSRGB float32
	stopRAF    func()
	scheduled  bool
	suspended  bool
}

func packFloat32Slice(vals []float32) []byte {
	b := make([]byte, len(vals)*4)
	for i, v := range vals {
		binary.LittleEndian.PutUint32(b[i*4:], math.Float32bits(v))
	}
	return b
}

func packUint32Slice(vals []uint32) []byte {
	b := make([]byte, len(vals)*4)
	for i, v := range vals {
		binary.LittleEndian.PutUint32(b[i*4:], v)
	}
	return b
}

func compileWGSL(src string) (*gpu.ShaderModule, error) {
	return gpu.CompileWGSL(src)
}

func isSRGBSurfaceFormat(f gpu.TextureFormat) bool {
	return f == gpu.FormatRGBA8UnormSRGB || f == gpu.FormatBGRA8UnormSRGB
}

// StageView mounts the native NSGo gpu.View hosting the 3D whale scene.
// When GPU is unavailable (e.g. headless nsgotest), Children still render cleanly.
func StageView(cx *core.Scope, props StageProps) core.Node {
	scene, err := loadEmbeddedScene()
	if err != nil {
		return core.View{
			TestID:   props.TestID,
			Style:    props.Style,
			Children: props.Children,
		}
	}

	st := &rendererState{
		scene:      scene,
		encodeSRGB: 1.0,
	}

	// Compute square 3D viewport transform matching DESIGN_SPEC_V2.md:
	// Left stage is 388 x 592; square 3D viewport sits at (0, 89, 388, 388).
	computeViewportNDC := func(w, h int) [4]float32 {
		if w <= 0 || h <= 0 {
			return [4]float32{0, 0.04, 1, 0.655}
		}
		fw, fh := float32(w), float32(h)
		// Square side fills stage width (or height if abnormally short).
		side := fw
		if side > fh*0.72 {
			side = fh * 0.72
		}
		// Top offset proportional to 89 / 592 = 0.150338
		topPx := fh * (89.0 / 592.0)
		centerX := fw * 0.5
		centerY := topPx + side*0.5

		ndcCenterX := (centerX/fw)*2.0 - 1.0
		ndcCenterY := 1.0 - (centerY/fh)*2.0
		ndcScaleX := side / fw
		ndcScaleY := side / fh
		return [4]float32{ndcCenterX, ndcCenterY, ndcScaleX, ndcScaleY}
	}

	var drawFrame func(at time.Time)
	var wake func()

	wake = func() {
		if st.dev == nil || st.suspended || st.scheduled || cx.Disposed() {
			return
		}
		st.scheduled = true
		st.stopRAF = cx.RequestAnimationFrame(func(at time.Time) {
			st.scheduled = false
			st.stopRAF = nil
			drawFrame(at)
		})
	}

	drawFrame = func(at time.Time) {
		if st.dev == nil || st.suspended || cx.Disposed() || st.bgPipe == nil || st.meshPipe == nil {
			return
		}
		dt := float32(0.016)
		if !st.lastAt.IsZero() && at.After(st.lastAt) {
			dt = float32(at.Sub(st.lastAt).Seconds())
			if dt > 0.04 {
				dt = 0.04
			}
			if dt <= 0 {
				dt = 0.016
			}
		}
		st.lastAt = at

		hover := 0
		if props.HoverMask != nil {
			hover = props.HoverMask()
		}
		held := 0
		if props.SelectedMask != nil {
			held = props.SelectedMask()
		}
		dark := true
		if props.IsDark != nil {
			dark = props.IsDark()
		}
		lightMode := float32(0.0)
		if !dark {
			lightMode = 1.0
		}

		moving := false
		for j := 0; j < 2; j++ {
			bit := 1 << j
			goalA := float32(0.0)
			if (held & bit) != 0 {
				goalA = 1.0
			} else if (hover & bit) != 0 {
				goalA = 0.53
			}
			goalP := float32(0.0)
			if (held & bit) != 0 {
				goalP = 1.0
			}

			stepA := float32(1.0 - math.Exp(float64(-18.0*dt)))
			st.progress[j] += (goalA - st.progress[j]) * stepA
			if math.Abs(float64(goalA-st.progress[j])) < 0.001 {
				st.progress[j] = goalA
			} else {
				moving = true
			}

			stepP := float32(1.0 - math.Exp(float64(-35.0*dt)))
			st.pressed[j] += (goalP - st.pressed[j]) * stepP
			if math.Abs(float64(goalP-st.pressed[j])) < 0.001 {
				st.pressed[j] = goalP
			} else {
				moving = true
			}
		}

		w, h := st.dev.SurfaceSize()
		vp := computeViewportNDC(w, h)

		// Update background uniform buffer
		bgData := []float32{
			lightMode, st.progress[0], st.progress[1], st.encodeSRGB,
			float32(w), float32(h), 0, 0,
		}
		st.dev.WriteBuffer(st.bgUBO, 0, packFloat32Slice(bgData))

		// Traverse glTF node hierarchy and compute world matrices with live spring offsets
		worldMats := make([]Mat4, len(st.scene.Nodes))
		a0, a1 := st.progress[0], st.progress[1]
		maxA := a0
		if a1 > maxA {
			maxA = a1
		}
		maxP := st.pressed[0]
		if st.pressed[1] > maxP {
			maxP = st.pressed[1]
		}

		var traverse func(idx int, parent Mat4)
		traverse = func(idx int, parent Mat4) {
			n := st.scene.Nodes[idx]
			m := Mat4Mul(parent, n.LocalMatrix)
			switch n.Name {
			case "Whale":
				m[12] += 0.105 * (a1 - a0)
				m[13] -= 0.064 * maxA
				m = Mat4Mul(m, Mat4RotateZDeg(8.0*(a0-a1)))
			case "Jet":
				m = Mat4Mul(m, Mat4Scale(1.0+0.19*maxP, 1.0+0.22*maxP, 1.0+0.19*maxP))
			case "UpCap":
				m = Mat4Mul(m, Mat4Translate(0, 0.043*a0-0.144*st.pressed[0], 0))
			case "DownCap":
				m = Mat4Mul(m, Mat4Translate(0, 0.043*a1-0.144*st.pressed[1], 0))
			}
			worldMats[idx] = m
			for _, child := range n.Children {
				traverse(child, m)
			}
		}
		for _, rootIdx := range st.scene.RootNodes {
			traverse(rootIdx, Mat4Identity())
		}

		// Upload per-primitive uniforms (44 float32 = 176 bytes each)
		var ubuf [44]float32
		for i := range st.draws {
			d := &st.draws[i]
			m := worldMats[d.nodeIdx]
			copy(ubuf[0:16], m[:])
			nm := NormalMatrixCols(m)
			copy(ubuf[16:28], nm[:])
			ubuf[28], ubuf[29], ubuf[30], ubuf[31] = d.mat.BaseColor[0], d.mat.BaseColor[1], d.mat.BaseColor[2], d.mat.Roughness
			ubuf[32], ubuf[33], ubuf[34], ubuf[35] = d.mat.Emissive[0], d.mat.Emissive[1], d.mat.Emissive[2], lightMode

			shine := float32(0.0)
			if d.mat.Name == "Up" {
				shine = a0 * 0.45
			} else if d.mat.Name == "Down" {
				shine = a1 * 0.45
			}
			ubuf[36], ubuf[37], ubuf[38], ubuf[39] = shine, st.encodeSRGB, 0, 0
			ubuf[40], ubuf[41], ubuf[42], ubuf[43] = vp[0], vp[1], vp[2], vp[3]
			st.dev.WriteBuffer(d.ubo, 0, packFloat32Slice(ubuf[:]))
		}

		frame := st.dev.BeginFrame(at)
		pass := frame.BeginRenderPass(gpu.RenderPassDesc{
			Label: "tuck-whale-stage",
			ColorAttachments: []gpu.ColorAttachment{{
				LoadOp:     gpu.LoadClear,
				StoreOp:    gpu.StoreStore,
				ClearColor: core.RGB(0x131929),
			}},
			DepthStencil: &gpu.DepthStencilAttachment{
				DepthLoadOp:  gpu.LoadClear,
				DepthStoreOp: gpu.StoreDiscard,
				ClearDepth:   1.0,
			},
		})

		// Pass 1: seamless radial gradient + keycap shadows + active halo
		pass.SetPipeline(st.bgPipe)
		pass.SetBindGroup(0, st.bgGroup)
		pass.Draw(3, 0)

		// Pass 2: multi-part 3D whale + floating keycaps with depth test
		pass.SetPipeline(st.meshPipe)
		for i := range st.draws {
			d := &st.draws[i]
			pass.SetBindGroup(0, d.bindGroup)
			pass.SetVertexBuffer(0, d.vbuf, 0)
			pass.SetIndexBuffer(d.ibuf, gpu.IndexUint32, 0)
			pass.DrawIndexed(d.indexCount, 0, 0)
		}

		pass.End()
		st.dev.EndFrame(frame)

		if moving {
			wake()
		} else {
			st.lastAt = time.Time{}
		}
	}

	buildResources := func(dev *gpu.Device) {
		st.dev = dev
		st.draws = nil
		st.lastAt = time.Time{}
		if isSRGBSurfaceFormat(dev.SurfaceFormat()) {
			st.encodeSRGB = 0.0
		} else {
			st.encodeSRGB = 1.0
		}

		samples := 1
		if dev.Features().MSAA4x {
			samples = 4
		}

		var bErr error
		st.bgLayout, bErr = dev.CreateBindGroupLayout(nil, []gpu.BindGroupLayoutEntry{
			{Binding: 0, Visibility: gpu.StageVertex | gpu.StageFragment, Type: gpu.BindingUniform},
		})
		if bErr != nil {
			return
		}
		bgMod := gpu.MustCompileWGSL(bgWGSL)
		st.bgPipe, bErr = dev.CreatePipeline(nil, gpu.PipelineDesc{
			Label:       "tuck-stage-bg",
			Vertex:      gpu.ShaderStage{Module: bgMod, EntryPoint: "vs_bg"},
			Fragment:    gpu.ShaderStage{Module: bgMod, EntryPoint: "fs_bg"},
			Layouts:     []*gpu.BindGroupLayout{st.bgLayout},
			Primitive:   gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, CullMode: gpu.CullNone},
			SampleCount: samples,
			DepthStencil: &gpu.DepthStencilState{
				Format:       gpu.FormatDepth24Plus,
				DepthWrite:   false,
				DepthCompare: gpu.CompareAlways,
			},
			Targets: []gpu.ColorTargetState{{Format: dev.SurfaceFormat()}},
		})
		if bErr != nil {
			return
		}
		st.bgUBO, bErr = dev.CreateBuffer(nil, gpu.BufferDesc{
			Usage: gpu.UsageUniform | gpu.UsageCopyDst,
			Size:  32,
		})
		if bErr != nil {
			return
		}
		st.bgGroup, bErr = dev.CreateBindGroup(nil, st.bgLayout, []gpu.BindGroupEntry{
			{Binding: 0, Buffer: st.bgUBO},
		})
		if bErr != nil {
			return
		}

		st.meshLayout, bErr = dev.CreateBindGroupLayout(nil, []gpu.BindGroupLayoutEntry{
			{Binding: 0, Visibility: gpu.StageVertex | gpu.StageFragment, Type: gpu.BindingUniform},
		})
		if bErr != nil {
			return
		}
		whaleMod := gpu.MustCompileWGSL(whaleWGSL)
		st.meshPipe, bErr = dev.CreatePipeline(nil, gpu.PipelineDesc{
			Label:    "tuck-whale-mesh",
			Vertex:   gpu.ShaderStage{Module: whaleMod, EntryPoint: "vs_main"},
			Fragment: gpu.ShaderStage{Module: whaleMod, EntryPoint: "fs_main"},
			Layouts:  []*gpu.BindGroupLayout{st.meshLayout},
			VertexBuffers: []gpu.VertexBufferLayout{{
				Stride: 6 * 4,
				Attributes: []gpu.VertexAttribute{
					{Location: 0, Offset: 0, Format: gpu.VertexFloat32x3},
					{Location: 1, Offset: 3 * 4, Format: gpu.VertexFloat32x3},
				},
			}},
			Primitive: gpu.PrimitiveState{
				Topology:  gpu.TopologyTriangleList,
				FrontFace: gpu.FrontCCW,
				CullMode:  gpu.CullNone,
			},
			SampleCount: samples,
			DepthStencil: &gpu.DepthStencilState{
				Format:       gpu.FormatDepth24Plus,
				DepthWrite:   true,
				DepthCompare: gpu.CompareLessEqual,
			},
			Targets: []gpu.ColorTargetState{{Format: dev.SurfaceFormat()}},
		})
		if bErr != nil {
			return
		}

		// Upload all mesh primitives once and bind a dedicated uniform buffer per draw.
		var collect func(idx int)
		collect = func(idx int) {
			n := st.scene.Nodes[idx]
			if n.MeshIndex >= 0 && n.MeshIndex < len(st.scene.Meshes) {
				mesh := st.scene.Meshes[n.MeshIndex]
				for pIdx, prim := range mesh.Primitives {
					vb, err1 := dev.CreateBuffer(nil, gpu.BufferDesc{
						Usage: gpu.UsageVertex,
						Data:  packFloat32Slice(prim.Vertices),
					})
					ib, err2 := dev.CreateBuffer(nil, gpu.BufferDesc{
						Usage: gpu.UsageIndex,
						Data:  packUint32Slice(prim.Indices),
					})
					ubo, err3 := dev.CreateBuffer(nil, gpu.BufferDesc{
						Usage: gpu.UsageUniform | gpu.UsageCopyDst,
						Size:  44 * 4,
					})
					if err1 != nil || err2 != nil || err3 != nil {
						continue
					}
					bg, err4 := dev.CreateBindGroup(nil, st.meshLayout, []gpu.BindGroupEntry{
						{Binding: 0, Buffer: ubo},
					})
					if err4 != nil {
						continue
					}
					mat := Material{BaseColor: [3]float32{1, 1, 1}, Roughness: 0.4}
					if prim.MaterialID >= 0 && prim.MaterialID < len(st.scene.Materials) {
						mat = st.scene.Materials[prim.MaterialID]
					}
					st.draws = append(st.draws, gpuDrawItem{
						nodeIdx:    idx,
						meshIdx:    n.MeshIndex,
						primIdx:    pIdx,
						vbuf:       vb,
						ibuf:       ib,
						indexCount: uint32(len(prim.Indices)),
						mat:        mat,
						ubo:        ubo,
						bindGroup:  bg,
					})
				}
			}
			for _, child := range n.Children {
				collect(child)
			}
		}
		for _, rootIdx := range st.scene.RootNodes {
			collect(rootIdx)
		}

		// Snap initial spring values to current selected state so first frame is exact.
		if props.SelectedMask != nil {
			sel := props.SelectedMask()
			for j := 0; j < 2; j++ {
				if (sel & (1 << j)) != 0 {
					st.progress[j] = 1.0
					st.pressed[j] = 1.0
				}
			}
		}
		wake()
	}

	// Reactively wake animation loop whenever theme, hover, or selection changes.
	cx.Effect(func() {
		if props.IsDark != nil {
			_ = props.IsDark()
		}
		if props.HoverMask != nil {
			_ = props.HoverMask()
		}
		if props.SelectedMask != nil {
			_ = props.SelectedMask()
		}
		wake()
	})

	cx.Cleanup(func() {
		if st.stopRAF != nil {
			st.stopRAF()
			st.stopRAF = nil
		}
		st.scheduled = false
		st.dev = nil
	})

	return gpu.View(cx, gpu.ViewProps{
		TestID:      props.TestID,
		DepthFormat: gpu.FormatDepth24Plus,
		SampleCount: 4,
		Style:       props.Style,
		Children:    props.Children,
		OnReady: func(dev *gpu.Device) {
			buildResources(dev)
		},
		OnDeviceRestored: func(dev *gpu.Device) {
			buildResources(dev)
		},
		OnDeviceLost: func(gpu.DeviceLostEvent) {
			if st.stopRAF != nil {
				st.stopRAF()
				st.stopRAF = nil
			}
			st.scheduled = false
			st.dev = nil
		},
		OnResize: func(_, _ int) {
			wake()
		},
		OnSuspend: func() {
			st.suspended = true
			if st.stopRAF != nil {
				st.stopRAF()
				st.stopRAF = nil
			}
			st.scheduled = false
		},
		OnResume: func() {
			st.suspended = false
			wake()
		},
	})
}
