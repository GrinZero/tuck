package whale3d

import (
	"encoding/binary"
	"math"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"

	"github.com/pocketlake/tuck/assets"
)

var (
	parsedOnce  sync.Once
	parsedScene *Scene
	parsedErr   error

	propsOnce sync.Once
	propParts []PropPart
)

func loadEmbeddedScene() (*Scene, error) {
	parsedOnce.Do(func() {
		parsedScene, parsedErr = ParseGLB(assets.WhaleGLB)
	})
	return parsedScene, parsedErr
}

func loadSceneProps() []PropPart {
	propsOnce.Do(func() {
		propParts = BuildSceneProps()
	})
	return propParts
}

// StageProps drives the real-time 3D Tuck Whale & multi-plugin prop Metal view.
type StageProps struct {
	IsDark          func() bool
	SceneMode       func() SceneMode
	KeepAwakeActive func() bool
	HoverMask       func() int // bit 0 = up key, bit 1 = down key (used in SceneSideChord)
	SelectedMask    func() int // bit 0 = up key, bit 1 = down key (used in SceneSideChord)
	Style           core.Style
	Children        []core.Node
	TestID          string
}

type gpuDrawItem struct {
	nodeIdx    int
	meshIdx    int
	primIdx    int
	isKeyNode  bool
	isEyeNode  bool
	vbuf       *gpu.Buffer
	ibuf       *gpu.Buffer
	indexCount uint32
	mat        Material
	ubo        *gpu.Buffer
	bindGroup  *gpu.BindGroup
}

type gpuPropItem struct {
	part       PropPart
	vbuf       *gpu.Buffer
	ibuf       *gpu.Buffer
	indexCount uint32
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
	props      []gpuPropItem
	uboScratch [44 * 4]byte

	progress    [2]float32
	pressed     [2]float32
	lastMode    SceneMode
	propPop     float32
	lastAt      time.Time
	encodeSRGB  float32
	stopRAF     func()
	scheduled   bool
	suspended   bool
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

func packFloat32Into(dst []byte, vals []float32) []byte {
	n := len(vals) * 4
	if cap(dst) < n {
		dst = make([]byte, n)
	} else {
		dst = dst[:n]
	}
	for i, v := range vals {
		binary.LittleEndian.PutUint32(dst[i*4:], math.Float32bits(v))
	}
	return dst
}

func (st *rendererState) releaseResources() {
	for i := range st.draws {
		if st.draws[i].bindGroup != nil {
			_ = st.draws[i].bindGroup.Close()
		}
		if st.draws[i].ubo != nil {
			_ = st.draws[i].ubo.Close()
		}
		if st.draws[i].ibuf != nil {
			_ = st.draws[i].ibuf.Close()
		}
		if st.draws[i].vbuf != nil {
			_ = st.draws[i].vbuf.Close()
		}
	}
	st.draws = nil
	for i := range st.props {
		if st.props[i].bindGroup != nil {
			_ = st.props[i].bindGroup.Close()
		}
		if st.props[i].ubo != nil {
			_ = st.props[i].ubo.Close()
		}
		if st.props[i].ibuf != nil {
			_ = st.props[i].ibuf.Close()
		}
		if st.props[i].vbuf != nil {
			_ = st.props[i].vbuf.Close()
		}
	}
	st.props = nil
	if st.meshPipe != nil {
		_ = st.meshPipe.Close()
		st.meshPipe = nil
	}
	if st.meshLayout != nil {
		_ = st.meshLayout.Close()
		st.meshLayout = nil
	}
	if st.bgGroup != nil {
		_ = st.bgGroup.Close()
		st.bgGroup = nil
	}
	if st.bgUBO != nil {
		_ = st.bgUBO.Close()
		st.bgUBO = nil
	}
	if st.bgPipe != nil {
		_ = st.bgPipe.Close()
		st.bgPipe = nil
	}
	if st.bgLayout != nil {
		_ = st.bgLayout.Close()
		st.bgLayout = nil
	}
}

func isSRGBSurfaceFormat(f gpu.TextureFormat) bool {
	return f == gpu.FormatRGBA8UnormSRGB || f == gpu.FormatBGRA8UnormSRGB
}

// StageView mounts the native NSGo gpu.View hosting the 3D Tuck Whale and 5 in-place plugin prop sets.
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
		propPop:    1.0,
	}

	// Compute square 3D viewport inside the 324pt x 606pt stage column.
	computeViewportNDC := func(w, h int) [4]float32 {
		if w <= 0 || h <= 0 {
			return [4]float32{0, 0.02, 1, 0.56}
		}
		fw, fh := float32(w), float32(h)
		side := fw * 1.02
		if side > fh*0.66 {
			side = fh * 0.66
		}
		topPx := fh * 0.175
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
		if st.dev == nil || st.suspended || cx.Disposed() || st.bgPipe == nil || st.meshPipe == nil || st.bgUBO == nil || st.bgGroup == nil || st.scene == nil {
			return
		}
		w, h := st.dev.SurfaceSize()
		if w <= 0 || h <= 0 {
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

		mode := SceneOverview
		if props.SceneMode != nil {
			if m := props.SceneMode(); m != "" {
				mode = m
			}
		}
		if st.lastMode != "" && st.lastMode != mode {
			st.propPop = 0.84
		}
		st.lastMode = mode

		keepAwakeOn := false
		if props.KeepAwakeActive != nil {
			keepAwakeOn = props.KeepAwakeActive()
		}

		hover := 0
		held := 0
		if mode == SceneSideChord {
			if props.HoverMask != nil {
				hover = props.HoverMask()
			}
			if props.SelectedMask != nil {
				held = props.SelectedMask()
			}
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
		// Smooth pop-in animation when switching props
		if st.propPop < 0.999 {
			stepPop := float32(1.0 - math.Exp(float64(-16.0*dt)))
			st.propPop += (1.0 - st.propPop) * stepPop
			if 1.0-st.propPop < 0.002 {
				st.propPop = 1.0
			} else {
				moving = true
			}
		}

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

		vp := computeViewportNDC(w, h)

		accent := SceneAccentRGB(mode, keepAwakeOn)
		sideChordFlag := float32(0.0)
		if mode == SceneSideChord {
			sideChordFlag = 1.0
		}
		bgData := []float32{
			lightMode, st.progress[0], st.progress[1], st.encodeSRGB,
			float32(w), float32(h), sideChordFlag, 1.0,
			accent[0], accent[1], accent[2], 1.0,
		}
		st.dev.WriteBuffer(st.bgUBO, 0, packFloat32Into(st.uboScratch[:0], bgData))

		// Traverse glTF node hierarchy and compute world matrices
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

		// Slight upward lift in KeepAwake so steam pearls below have extra breathing room.
		whaleLiftY := float32(0.0)
		if mode == SceneKeepAwake {
			whaleLiftY = 0.06
		}

		visiting := make([]bool, len(st.scene.Nodes))
		var traverse func(idx int, parent Mat4, depth int)
		traverse = func(idx int, parent Mat4, depth int) {
			if idx < 0 || idx >= len(st.scene.Nodes) || depth > 128 || visiting[idx] {
				return
			}
			visiting[idx] = true
			defer func() { visiting[idx] = false }()
			n := st.scene.Nodes[idx]
			m := Mat4Mul(parent, n.LocalMatrix)
			switch n.Name {
			case "Whale":
				m[12] += 0.105 * (a1 - a0)
				m[13] += whaleLiftY - 0.064*maxA
				m = Mat4Mul(m, Mat4RotateZDeg(8.0*(a0-a1)))
			case "Jet":
				boost := float32(0.0)
				if mode == SceneKeepAwake && keepAwakeOn {
					boost = 0.08
				}
				m = Mat4Mul(m, Mat4Scale(1.0+0.19*maxP+boost, 1.0+0.22*maxP+boost, 1.0+0.19*maxP+boost))
			case "UpCap":
				m = Mat4Mul(m, Mat4Translate(0, 0.043*a0-0.144*st.pressed[0], 0))
			case "DownCap":
				m = Mat4Mul(m, Mat4Translate(0, 0.043*a1-0.144*st.pressed[1], 0))
			}
			worldMats[idx] = m
			for _, child := range n.Children {
				traverse(child, m, depth+1)
			}
		}
		for _, rootIdx := range st.scene.RootNodes {
			traverse(rootIdx, Mat4Identity(), 0)
		}

		// Upload whale + keycap uniforms
		var ubuf [44]float32
		for i := range st.draws {
			d := &st.draws[i]
			if d.isKeyNode && mode != SceneSideChord {
				continue
			}
			if d.nodeIdx < 0 || d.nodeIdx >= len(worldMats) || d.ubo == nil {
				continue
			}
			m := worldMats[d.nodeIdx]
			copy(ubuf[0:16], m[:])
			nm := NormalMatrixCols(m)
			copy(ubuf[16:28], nm[:])
			ubuf[28], ubuf[29], ubuf[30], ubuf[31] = d.mat.BaseColor[0], d.mat.BaseColor[1], d.mat.BaseColor[2], d.mat.Roughness
			em := d.mat.Emissive
			shine := float32(0.0)
			if d.isEyeNode && mode == SceneKeepAwake && keepAwakeOn {
				// Subtle awake sparkle in the whale's eyes when KeepAwake is active
				shine = 0.35
				em = [3]float32{em[0] + 0.12, em[1] + 0.22, em[2] + 0.28}
			}
			if d.mat.Name == "Up" {
				shine = a0 * 0.45
			} else if d.mat.Name == "Down" {
				shine = a1 * 0.45
			}
			ubuf[32], ubuf[33], ubuf[34], ubuf[35] = em[0], em[1], em[2], lightMode
			ubuf[36], ubuf[37], ubuf[38], ubuf[39] = shine, st.encodeSRGB, 0, 0
			ubuf[40], ubuf[41], ubuf[42], ubuf[43] = vp[0], vp[1], vp[2], vp[3]
			st.dev.WriteBuffer(d.ubo, 0, packFloat32Into(st.uboScratch[:0], ubuf[:]))
		}

		// Upload active scene's procedural prop uniforms
		popPivot := Mat4Mul(
			Mat4Translate(0, -1.28, 0.82),
			Mat4Mul(Mat4Scale(st.propPop, st.propPop, st.propPop), Mat4Translate(0, 1.28, -0.82)),
		)
		for i := range st.props {
			pr := &st.props[i]
			if pr.part.Scene != mode {
				continue
			}
			mat := pr.part.Mat
			if !dark && pr.part.LightMat != nil {
				mat = *pr.part.LightMat
			}
			if mode == SceneKeepAwake && !keepAwakeOn && pr.part.InactiveMat != nil {
				mat = *pr.part.InactiveMat
			}
			m := Mat4Mul(popPivot, pr.part.Transform)
			copy(ubuf[0:16], m[:])
			nm := NormalMatrixCols(m)
			copy(ubuf[16:28], nm[:])
			ubuf[28], ubuf[29], ubuf[30], ubuf[31] = mat.BaseColor[0], mat.BaseColor[1], mat.BaseColor[2], mat.Roughness
			ubuf[32], ubuf[33], ubuf[34], ubuf[35] = mat.Emissive[0], mat.Emissive[1], mat.Emissive[2], lightMode
			ubuf[36], ubuf[37], ubuf[38], ubuf[39] = 0, st.encodeSRGB, 0, 0
			ubuf[40], ubuf[41], ubuf[42], ubuf[43] = vp[0], vp[1], vp[2], vp[3]
			st.dev.WriteBuffer(pr.ubo, 0, packFloat32Into(st.uboScratch[:0], ubuf[:]))
		}

		frame := st.dev.BeginFrame(at)
		if frame == nil {
			return
		}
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
		if pass == nil {
			st.dev.EndFrame(frame)
			return
		}

		// Pass 1: radial gradient + scene mood halo + soft ground shadow
		pass.SetPipeline(st.bgPipe)
		pass.SetBindGroup(0, st.bgGroup)
		pass.Draw(3, 0)

		// Pass 2: Tuck Whale + active scene props
		pass.SetPipeline(st.meshPipe)
		for i := range st.draws {
			d := &st.draws[i]
			if d.isKeyNode && mode != SceneSideChord {
				continue
			}
			pass.SetBindGroup(0, d.bindGroup)
			pass.SetVertexBuffer(0, d.vbuf, 0)
			pass.SetIndexBuffer(d.ibuf, gpu.IndexUint32, 0)
			pass.DrawIndexed(d.indexCount, 0, 0)
		}
		for i := range st.props {
			pr := &st.props[i]
			if pr.part.Scene != mode {
				continue
			}
			pass.SetBindGroup(0, pr.bindGroup)
			pass.SetVertexBuffer(0, pr.vbuf, 0)
			pass.SetIndexBuffer(pr.ibuf, gpu.IndexUint32, 0)
			pass.DrawIndexed(pr.indexCount, 0, 0)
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
		st.releaseResources()
		if dev == nil || st.scene == nil {
			st.dev = nil
			return
		}
		st.dev = dev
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
			st.releaseResources()
			return
		}
		bgMod, bErr := compileWGSL(bgWGSL)
		if bErr != nil {
			st.releaseResources()
			return
		}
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
			st.releaseResources()
			return
		}
		st.bgUBO, bErr = dev.CreateBuffer(nil, gpu.BufferDesc{
			Usage: gpu.UsageUniform | gpu.UsageCopyDst,
			Size:  48, // 3 x vec4<f32>
		})
		if bErr != nil {
			st.releaseResources()
			return
		}
		st.bgGroup, bErr = dev.CreateBindGroup(nil, st.bgLayout, []gpu.BindGroupEntry{
			{Binding: 0, Buffer: st.bgUBO},
		})
		if bErr != nil {
			st.releaseResources()
			return
		}

		st.meshLayout, bErr = dev.CreateBindGroupLayout(nil, []gpu.BindGroupLayoutEntry{
			{Binding: 0, Visibility: gpu.StageVertex | gpu.StageFragment, Type: gpu.BindingUniform},
		})
		if bErr != nil {
			st.releaseResources()
			return
		}
		whaleMod, bErr := compileWGSL(whaleWGSL)
		if bErr != nil {
			st.releaseResources()
			return
		}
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
			st.releaseResources()
			return
		}

		closePartial := func(vb, ib, ubo *gpu.Buffer) {
			if ubo != nil {
				_ = ubo.Close()
			}
			if ib != nil {
				_ = ib.Close()
			}
			if vb != nil {
				_ = vb.Close()
			}
		}

		// Upload glTF whale + side-keycap meshes, tagging keycap subtree so it renders only in SceneSideChord.
		visiting := make([]bool, len(st.scene.Nodes))
		var collect func(idx int, underKey bool, depth int)
		collect = func(idx int, underKey bool, depth int) {
			if idx < 0 || idx >= len(st.scene.Nodes) || depth > 128 || visiting[idx] {
				return
			}
			visiting[idx] = true
			defer func() { visiting[idx] = false }()
			n := st.scene.Nodes[idx]
			inKey := underKey || n.Name == "UpKey" || n.Name == "DownKey"
			isEye := n.Name == "EyeL" || n.Name == "EyeR"
			if n.MeshIndex >= 0 && n.MeshIndex < len(st.scene.Meshes) {
				mesh := st.scene.Meshes[n.MeshIndex]
				for pIdx, prim := range mesh.Primitives {
					if len(prim.Vertices) == 0 || len(prim.Indices) == 0 {
						continue
					}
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
						closePartial(vb, ib, ubo)
						continue
					}
					bg, err4 := dev.CreateBindGroup(nil, st.meshLayout, []gpu.BindGroupEntry{
						{Binding: 0, Buffer: ubo},
					})
					if err4 != nil {
						closePartial(vb, ib, ubo)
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
						isKeyNode:  inKey,
						isEyeNode:  isEye,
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
				collect(child, inKey, depth+1)
			}
		}
		for _, rootIdx := range st.scene.RootNodes {
			collect(rootIdx, false, 0)
		}

		// Upload procedural 3D props for Overview, MenuBar, Capture, KeepAwake.
		for _, part := range loadSceneProps() {
			if len(part.Prim.Vertices) == 0 || len(part.Prim.Indices) == 0 {
				continue
			}
			vb, err1 := dev.CreateBuffer(nil, gpu.BufferDesc{
				Usage: gpu.UsageVertex,
				Data:  packFloat32Slice(part.Prim.Vertices),
			})
			ib, err2 := dev.CreateBuffer(nil, gpu.BufferDesc{
				Usage: gpu.UsageIndex,
				Data:  packUint32Slice(part.Prim.Indices),
			})
			ubo, err3 := dev.CreateBuffer(nil, gpu.BufferDesc{
				Usage: gpu.UsageUniform | gpu.UsageCopyDst,
				Size:  44 * 4,
			})
			if err1 != nil || err2 != nil || err3 != nil {
				closePartial(vb, ib, ubo)
				continue
			}
			bg, err4 := dev.CreateBindGroup(nil, st.meshLayout, []gpu.BindGroupEntry{
				{Binding: 0, Buffer: ubo},
			})
			if err4 != nil {
				closePartial(vb, ib, ubo)
				continue
			}
			st.props = append(st.props, gpuPropItem{
				part:       part,
				vbuf:       vb,
				ibuf:       ib,
				indexCount: uint32(len(part.Prim.Indices)),
				ubo:        ubo,
				bindGroup:  bg,
			})
		}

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

	cx.Effect(func() {
		if props.IsDark != nil {
			_ = props.IsDark()
		}
		if props.SceneMode != nil {
			_ = props.SceneMode()
		}
		if props.KeepAwakeActive != nil {
			_ = props.KeepAwakeActive()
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
		st.releaseResources()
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
			st.releaseResources()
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
