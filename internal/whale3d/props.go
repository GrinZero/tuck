package whale3d

import "math"

// SceneMode selects which 3D prop set sits beneath the Tuck Whale.
type SceneMode string

const (
	SceneOverview  SceneMode = "overview"
	SceneMenuBar   SceneMode = "menubar"
	SceneCapture   SceneMode = "capture"
	SceneKeepAwake SceneMode = "keepawake"
	SceneSideChord SceneMode = "sidechord"
	SceneStore     SceneMode = "store"
)

// PropPart defines one procedurally generated 3D mesh piece belonging to a SceneMode.
type PropPart struct {
	Scene       SceneMode
	Tag         string // semantic tag for dynamic lighting / theme tweaks (e.g. "menubar_hidden_dot", "steam")
	Prim        Primitive
	Mat         Material
	LightMat    *Material // optional Light-mode material override (e.g. higher contrast MenuBar hidden dots)
	InactiveMat *Material // optional inactive-state material (e.g. KeepAwake resting mood)
	Transform   Mat4
}

func srgb(r, g, b float32) [3]float32 {
	lin := func(v float32) float32 {
		if v <= 0 {
			return 0
		}
		return float32(math.Pow(float64(v), 2.2))
	}
	return [3]float32{lin(r), lin(g), lin(b)}
}

// buildSphere generates a UV sphere with interleaved [px,py,pz,nx,ny,nz].
func buildSphere(radius float32, latSegs, lonSegs int) Primitive {
	verts := make([]float32, 0, (latSegs+1)*(lonSegs+1)*6)
	indices := make([]uint32, 0, latSegs*lonSegs*6)
	cosPhi := make([]float64, lonSegs+1)
	sinPhi := make([]float64, lonSegs+1)
	invLon := 2.0 * math.Pi / float64(lonSegs)
	for x := 0; x <= lonSegs; x++ {
		phi := float64(x) * invLon
		cosPhi[x] = math.Cos(phi)
		sinPhi[x] = math.Sin(phi)
	}
	invLat := math.Pi / float64(latSegs)
	for y := 0; y <= latSegs; y++ {
		theta := float64(y) * invLat
		sinT := math.Sin(theta)
		cosT := math.Cos(theta)
		ny := float32(cosT)
		py := ny * radius
		for x := 0; x <= lonSegs; x++ {
			nx := float32(cosPhi[x] * sinT)
			nz := float32(sinPhi[x] * sinT)
			verts = append(verts, nx*radius, py, nz*radius, nx, ny, nz)
		}
	}
	stride := uint32(lonSegs + 1)
	for y := 0; y < latSegs; y++ {
		for x := 0; x < lonSegs; x++ {
			a := uint32(y)*stride + uint32(x)
			b := a + stride
			c := b + 1
			d := a + 1
			indices = append(indices, a, b, d, b, c, d)
		}
	}
	return Primitive{Vertices: verts, Indices: indices}
}

// buildRoundedBox generates a smooth superellipsoid / pillowed rounded block matching Tuck's soft 3D keycap look.
func buildRoundedBox(hx, hy, hz float32, p float64, latSegs, lonSegs int) Primitive {
	signPow := func(v, exp float64) float64 {
		if v == 0 {
			return 0
		}
		if v < 0 {
			return -math.Pow(-v, exp)
		}
		return math.Pow(v, exp)
	}
	verts := make([]float32, 0, (latSegs+1)*(lonSegs+1)*6)
	indices := make([]uint32, 0, latSegs*lonSegs*6)
	// Hoist all longitude trig & pow calls out of the nested loop (~15x fewer pow/trig calls).
	cuP := make([]float64, lonSegs+1)
	suP := make([]float64, lonSegs+1)
	cuN := make([]float64, lonSegs+1)
	suN := make([]float64, lonSegs+1)
	invLon := 2.0 * math.Pi / float64(lonSegs)
	expN := 2.0 - p
	for x := 0; x <= lonSegs; x++ {
		u := -math.Pi + float64(x)*invLon
		cu := math.Cos(u)
		su := math.Sin(u)
		cuP[x] = signPow(cu, p)
		suP[x] = signPow(su, p)
		cuN[x] = signPow(cu, expN)
		suN[x] = signPow(su, expN)
	}
	invHx := 1.0 / maxFloat32(hx, 0.05)
	invHy := 1.0 / maxFloat32(hy, 0.05)
	invHz := 1.0 / maxFloat32(hz, 0.05)
	invLat := math.Pi / float64(latSegs)
	for y := 0; y <= latSegs; y++ {
		v := -math.Pi/2 + float64(y)*invLat
		cv := math.Cos(v)
		sv := math.Sin(v)
		cvP := signPow(cv, p)
		py := float32(signPow(sv, p)) * hy
		cvN := signPow(cv, expN)
		nyBase := float32(signPow(sv, expN)) * invHy
		for x := 0; x <= lonSegs; x++ {
			px := float32(cvP*cuP[x]) * hx
			pz := float32(cvP*suP[x]) * hz

			nx := float32(cvN*cuN[x]) * invHx
			ny := nyBase
			nz := float32(cvN*suN[x]) * invHz
			nlen := float32(math.Sqrt(float64(nx*nx + ny*ny + nz*nz)))
			if nlen > 1e-5 {
				invL := 1.0 / nlen
				nx *= invL
				ny *= invL
				nz *= invL
			} else {
				ny = 1
			}
			verts = append(verts, px, py, pz, nx, ny, nz)
		}
	}
	stride := uint32(lonSegs + 1)
	for y := 0; y < latSegs; y++ {
		for x := 0; x < lonSegs; x++ {
			a := uint32(y)*stride + uint32(x)
			b := a + stride
			c := b + 1
			d := a + 1
			indices = append(indices, a, d, b, b, d, c)
		}
	}
	return Primitive{Vertices: verts, Indices: indices}
}

// buildTorus generates a smooth torus (used for saucer rings, coffee cup handle, and Pin ring).
func buildTorus(majorR, minorR float32, majSegs, minSegs int, arc float64) Primitive {
	verts := make([]float32, 0, (majSegs+1)*(minSegs+1)*6)
	indices := make([]uint32, 0, majSegs*minSegs*6)
	cvTab := make([]float64, minSegs+1)
	svTab := make([]float64, minSegs+1)
	invMin := 2.0 * math.Pi / float64(minSegs)
	for j := 0; j <= minSegs; j++ {
		v := float64(j) * invMin
		cvTab[j] = math.Cos(v)
		svTab[j] = math.Sin(v)
	}
	invMaj := arc / float64(majSegs)
	for i := 0; i <= majSegs; i++ {
		u := float64(i) * invMaj
		cu, su := math.Cos(u), math.Sin(u)
		for j := 0; j <= minSegs; j++ {
			cv, sv := cvTab[j], svTab[j]
			rr := float64(majorR) + float64(minorR)*cv
			px := float32(rr * cu)
			py := float32(float64(minorR) * sv)
			pz := float32(rr * su)
			nx := float32(cv * cu)
			ny := float32(sv)
			nz := float32(cv * su)
			verts = append(verts, px, py, pz, nx, ny, nz)
		}
	}
	stride := uint32(minSegs + 1)
	for i := 0; i < majSegs; i++ {
		for j := 0; j < minSegs; j++ {
			a := uint32(i)*stride + uint32(j)
			b := a + stride
			c := b + 1
			d := a + 1
			indices = append(indices, a, b, d, b, c, d)
		}
	}
	return Primitive{Vertices: verts, Indices: indices}
}

// buildCylinder generates a tapered cylinder with top and bottom caps (for coffee cup body, crema, saucer).
func buildCylinder(rBottom, rTop, height float32, segs int) Primitive {
	verts := make([]float32, 0, (4*(segs+1)+2)*6)
	indices := make([]uint32, 0, segs*12)
	halfH := height * 0.5

	cosA := make([]float32, segs+1)
	sinA := make([]float32, segs+1)
	invSegs := 2.0 * math.Pi / float64(segs)
	for i := 0; i <= segs; i++ {
		ang := float64(i) * invSegs
		cosA[i] = float32(math.Cos(ang))
		sinA[i] = float32(math.Sin(ang))
	}

	// Side wall
	slope := (rBottom - rTop) / maxFloat32(height, 0.01)
	invSlopeNorm := float32(1.0 / math.Sqrt(float64(1.0+slope*slope)))
	nySide := slope * invSlopeNorm
	for y := 0; y <= 1; y++ {
		py := -halfH
		r := rBottom
		if y == 1 {
			py = halfH
			r = rTop
		}
		for i := 0; i <= segs; i++ {
			ca, sa := cosA[i], sinA[i]
			verts = append(verts, ca*r, py, sa*r, ca*invSlopeNorm, nySide, sa*invSlopeNorm)
		}
	}
	stride := uint32(segs + 1)
	for i := 0; i < segs; i++ {
		a := uint32(i)
		b := a + stride
		c := b + 1
		d := a + 1
		indices = append(indices, a, d, b, b, d, c)
	}

	// Top cap
	topCenter := uint32(len(verts) / 6)
	verts = append(verts, 0, halfH, 0, 0, 1, 0)
	for i := 0; i <= segs; i++ {
		verts = append(verts, cosA[i]*rTop, halfH, sinA[i]*rTop, 0, 1, 0)
	}
	for i := 0; i < segs; i++ {
		indices = append(indices, topCenter, topCenter+1+uint32(i+1), topCenter+1+uint32(i))
	}

	// Bottom cap
	botCenter := uint32(len(verts) / 6)
	verts = append(verts, 0, -halfH, 0, 0, -1, 0)
	for i := 0; i <= segs; i++ {
		verts = append(verts, cosA[i]*rBottom, -halfH, sinA[i]*rBottom, 0, -1, 0)
	}
	for i := 0; i < segs; i++ {
		indices = append(indices, botCenter, botCenter+1+uint32(i), botCenter+1+uint32(i+1))
	}

	return Primitive{Vertices: verts, Indices: indices}
}

func maxFloat32(a, b float32) float32 {
	if a > b {
		return a
	}
	return b
}

// BuildSceneProps constructs all 4 procedural 3D prop sets matching DESIGN_SPEC_V3.md
// (SceneSideChord uses the original UpKey/DownKey nodes inside Tuck-Whale.glb).
func BuildSceneProps() []PropPart {
	var parts []PropPart

	// =========================================================================
	// 1. SceneOverview: 4 floating 3D rounded tool tiles (Mint, Cyan, Amber, Lavender)
	// =========================================================================
	tileColors := [][2][3]float32{
		{srgb(0.29, 0.90, 0.72), srgb(0.14, 0.65, 0.50)}, // Mint (MenuBar)
		{srgb(0.32, 0.80, 1.00), srgb(0.16, 0.56, 0.84)}, // Cyan (Capture)
		{srgb(1.00, 0.78, 0.36), srgb(0.84, 0.54, 0.14)}, // Amber (KeepAwake)
		{srgb(0.76, 0.66, 1.00), srgb(0.55, 0.42, 0.88)}, // Lavender (SideChord)
	}
	tileX := []float32{-1.05, -0.35, 0.35, 1.05}
	tileY := []float32{-1.22, -1.27, -1.27, -1.22}
	tileRotY := []float32{8, 3, -3, -8}
	tileCap := buildRoundedBox(0.26, 0.22, 0.16, 0.34, 14, 24)
	tileBase := buildRoundedBox(0.28, 0.08, 0.18, 0.34, 10, 20)

	for i := 0; i < 4; i++ {
		baseTf := Mat4Mul(
			Mat4Translate(tileX[i], tileY[i], 0.80),
			Mat4Mul(Mat4RotateXDeg(16), Mat4RotateYDeg(tileRotY[i])),
		)
		parts = append(parts,
			PropPart{
				Scene: SceneOverview,
				Tag:   "overview_tile",
				Prim:  tileCap,
				Mat: Material{
					Name:      "OverviewTile",
					BaseColor: tileColors[i][0],
					Emissive:  [3]float32{tileColors[i][0][0] * 0.08, tileColors[i][0][1] * 0.08, tileColors[i][0][2] * 0.08},
					Roughness: 0.26,
				},
				Transform: Mat4Mul(baseTf, Mat4Translate(0, 0.06, 0)),
			},
			PropPart{
				Scene: SceneOverview,
				Tag:   "overview_trim",
				Prim:  tileBase,
				Mat: Material{
					Name:      "OverviewTrim",
					BaseColor: tileColors[i][1],
					Roughness: 0.36,
				},
				Transform: Mat4Mul(baseTf, Mat4Translate(0, -0.14, 0)),
			},
		)
	}

	// =========================================================================
	// 2. SceneMenuBar: 3D glass macOS menu bar capsule + hidden dots + mint '<' pill + visible beads
	//    QA Fix #4: higher contrast left hidden dots in Light mode so they never wash out.
	// =========================================================================
	barBody := buildRoundedBox(1.36, 0.24, 0.16, 0.42, 16, 28)
	barTf := Mat4Mul(Mat4Translate(0, -1.26, 0.82), Mat4RotateXDeg(14))
	parts = append(parts, PropPart{
		Scene: SceneMenuBar,
		Tag:   "menubar_capsule",
		Prim:  barBody,
		Mat: Material{
			Name:      "MenuBarCapsuleDark",
			BaseColor: srgb(0.26, 0.44, 0.72),
			Emissive:  srgb(0.05, 0.10, 0.20),
			Roughness: 0.22,
		},
		LightMat: &Material{
			Name:      "MenuBarCapsuleLight",
			BaseColor: srgb(0.76, 0.86, 0.96),
			Emissive:  srgb(0.06, 0.10, 0.16),
			Roughness: 0.24,
		},
		Transform: barTf,
	})

	// Left 3 hidden dots (subtle in Dark, clearly visible slate-blue in Light!)
	dotSmall := buildSphere(0.052, 12, 18)
	hiddenXs := []float32{-1.02, -0.76, -0.50}
	for _, x := range hiddenXs {
		parts = append(parts, PropPart{
			Scene: SceneMenuBar,
			Tag:   "menubar_hidden_dot",
			Prim:  dotSmall,
			Mat: Material{
				Name:      "MenuBarHiddenDotDark",
				BaseColor: srgb(0.38, 0.50, 0.68),
				Emissive:  srgb(0.05, 0.08, 0.14),
				Roughness: 0.32,
			},
			LightMat: &Material{
				Name:      "MenuBarHiddenDotLight",
				BaseColor: srgb(0.25, 0.37, 0.55),
				Emissive:  srgb(0.02, 0.04, 0.08),
				Roughness: 0.30,
			},
			Transform: Mat4Mul(barTf, Mat4Translate(x, 0, 0.16)),
		})
	}

	// Center glowing mint separator pill
	sepPill := buildRoundedBox(0.13, 0.12, 0.07, 0.36, 12, 18)
	parts = append(parts, PropPart{
		Scene: SceneMenuBar,
		Tag:   "menubar_sep",
		Prim:  sepPill,
		Mat: Material{
			Name:      "MenuBarSep",
			BaseColor: srgb(0.32, 0.92, 0.74),
			Emissive:  srgb(0.10, 0.36, 0.28),
			Roughness: 0.20,
		},
		Transform: Mat4Mul(barTf, Mat4Translate(-0.14, 0, 0.16)),
	})

	// Right 4 bright visible beads (with vivid saturated Light-mode overrides so they stand out cleanly above hidden dots)
	dotBright := buildSphere(0.080, 14, 20)
	visXs := []float32{0.22, 0.50, 0.78, 1.06}
	visCols := [][3]float32{
		srgb(0.76, 0.90, 1.00),
		srgb(0.64, 0.86, 1.00),
		srgb(0.84, 0.80, 1.00),
		srgb(0.46, 0.94, 0.86),
	}
	visLightCols := [][3]float32{
		srgb(0.06, 0.54, 0.94), // Vivid Tide Blue
		srgb(0.04, 0.68, 0.62), // Crisp Teal
		srgb(0.46, 0.34, 0.90), // Rich Lavender
		srgb(0.06, 0.66, 0.48), // Bright Mint
	}
	for i, x := range visXs {
		lcol := visLightCols[i]
		parts = append(parts, PropPart{
			Scene: SceneMenuBar,
			Tag:   "menubar_vis_dot",
			Prim:  dotBright,
			Mat: Material{
				Name:      "MenuBarVisDot",
				BaseColor: visCols[i],
				Emissive:  [3]float32{visCols[i][0] * 0.16, visCols[i][1] * 0.16, visCols[i][2] * 0.16},
				Roughness: 0.22,
			},
			LightMat: &Material{
				Name:      "MenuBarVisDotLight",
				BaseColor: lcol,
				Emissive:  [3]float32{lcol[0] * 0.12, lcol[1] * 0.12, lcol[2] * 0.12},
				Roughness: 0.20,
			},
			Transform: Mat4Mul(barTf, Mat4Translate(x, 0, 0.17)),
		})
	}

	// =========================================================================
	// 3. SceneCapture: 3D cyan 4-corner viewfinder + slightly tilted card + Pin badge
	// =========================================================================
	capCenter := Mat4Mul(Mat4Translate(-0.22, -1.26, 0.78), Mat4RotateXDeg(10))
	cardMesh := buildRoundedBox(0.70, 0.40, 0.10, 0.34, 14, 24)
	parts = append(parts, PropPart{
		Scene: SceneCapture,
		Tag:   "capture_card",
		Prim:  cardMesh,
		Mat: Material{
			Name:      "CaptureCardDark",
			BaseColor: srgb(0.24, 0.50, 0.84),
			Emissive:  srgb(0.05, 0.14, 0.28),
			Roughness: 0.24,
		},
		LightMat: &Material{
			Name:      "CaptureCardLight",
			BaseColor: srgb(0.44, 0.70, 0.96),
			Emissive:  srgb(0.04, 0.10, 0.18),
			Roughness: 0.25,
		},
		Transform: Mat4Mul(capCenter, Mat4RotateYDeg(-7)),
	})

	// 4 cyan L-brackets around the card
	barH := buildRoundedBox(0.22, 0.05, 0.055, 0.35, 8, 14)
	barV := buildRoundedBox(0.05, 0.18, 0.055, 0.35, 8, 14)
	cyanMat := Material{
		Name:      "CaptureBracket",
		BaseColor: srgb(0.38, 0.88, 1.00),
		Emissive:  srgb(0.10, 0.36, 0.45),
		Roughness: 0.20,
	}
	corners := [][2]float32{{-1, 1}, {1, 1}, {-1, -1}, {1, -1}}
	for _, c := range corners {
		sx, sy := c[0], c[1]
		parts = append(parts,
			PropPart{
				Scene:     SceneCapture,
				Tag:       "capture_bracket",
				Prim:      barH,
				Mat:       cyanMat,
				Transform: Mat4Mul(capCenter, Mat4Translate(sx*0.64, sy*0.48, 0.14)),
			},
			PropPart{
				Scene:     SceneCapture,
				Tag:       "capture_bracket",
				Prim:      barV,
				Mat:       cyanMat,
				Transform: Mat4Mul(capCenter, Mat4Translate(sx*0.82, sy*0.35, 0.14)),
			},
		)
	}

	// Right 3D Pin badge (lavender ring + coral center orb)
	pinCenter := Mat4Mul(Mat4Translate(1.06, -1.16, 0.86), Mat4RotateXDeg(88))
	pinRing := buildTorus(0.24, 0.075, 24, 14, 2*math.Pi)
	pinCore := buildSphere(0.20, 16, 22)
	parts = append(parts,
		PropPart{
			Scene: SceneCapture,
			Tag:   "capture_pin_ring",
			Prim:  pinRing,
			Mat: Material{
				Name:      "CapturePinRing",
				BaseColor: srgb(0.82, 0.74, 1.00),
				Emissive:  srgb(0.14, 0.10, 0.28),
				Roughness: 0.24,
			},
			Transform: pinCenter,
		},
		PropPart{
			Scene: SceneCapture,
			Tag:   "capture_pin_core",
			Prim:  pinCore,
			Mat: Material{
				Name:      "CapturePinCore",
				BaseColor: srgb(0.98, 0.56, 0.72),
				Emissive:  srgb(0.22, 0.08, 0.16),
				Roughness: 0.25,
			},
			Transform: Mat4Translate(1.06, -1.16, 0.86),
		},
	)

	// =========================================================================
	// 4. SceneKeepAwake: 3D warm-gold coffee cup + saucer + handle + 3 rising steam pearls
	//    QA Fix #5: placed lower (y=-1.42) with well-spaced steam pearls (top y=-0.82)
	//    so there is comfortable breathing clearance below the whale's chin (y≈-0.58).
	// =========================================================================
	cupBase := Mat4Mul(Mat4Translate(-0.04, -1.44, 0.82), Mat4RotateXDeg(20))

	saucer := buildCylinder(0.54, 0.72, 0.08, 32)
	saucerRing := buildTorus(0.70, 0.036, 32, 12, 2*math.Pi)
	cupBody := buildCylinder(0.36, 0.48, 0.50, 32)
	cupRim := buildTorus(0.475, 0.042, 32, 12, 2*math.Pi)
	crema := buildCylinder(0.42, 0.43, 0.06, 28)
	handle := buildTorus(0.17, 0.056, 20, 12, math.Pi*1.15)

	amberCup := Material{
		Name:      "KeepAwakeCupActive",
		BaseColor: srgb(1.00, 0.80, 0.26),
		Emissive:  srgb(0.22, 0.14, 0.02),
		Roughness: 0.24,
	}
	restingCup := Material{
		Name:      "KeepAwakeCupResting",
		BaseColor: srgb(0.46, 0.56, 0.76),
		Emissive:  srgb(0.04, 0.07, 0.14),
		Roughness: 0.34,
	}
	saucerMat := Material{
		Name:      "KeepAwakeSaucer",
		BaseColor: srgb(0.42, 0.64, 0.88),
		Emissive:  srgb(0.04, 0.09, 0.16),
		Roughness: 0.28,
	}
	rimGoldMat := Material{
		Name:      "KeepAwakeRimActive",
		BaseColor: srgb(1.00, 0.94, 0.72),
		Emissive:  srgb(0.20, 0.16, 0.06),
		Roughness: 0.20,
	}
	rimRestMat := Material{
		Name:      "KeepAwakeRimRest",
		BaseColor: srgb(0.74, 0.82, 0.96),
		Emissive:  srgb(0.06, 0.09, 0.16),
		Roughness: 0.26,
	}
	cremaMat := Material{
		Name:      "KeepAwakeCrema",
		BaseColor: srgb(0.96, 0.90, 0.72),
		Emissive:  srgb(0.16, 0.12, 0.05),
		Roughness: 0.32,
	}

	parts = append(parts,
		PropPart{
			Scene:     SceneKeepAwake,
			Tag:       "coffee_saucer",
			Prim:      saucer,
			Mat:       saucerMat,
			Transform: Mat4Mul(cupBase, Mat4Translate(0, -0.26, 0)),
		},
		PropPart{
			Scene:       SceneKeepAwake,
			Tag:         "coffee_saucer_ring",
			Prim:        saucerRing,
			Mat:         rimGoldMat,
			InactiveMat: &rimRestMat,
			Transform:   Mat4Mul(cupBase, Mat4Translate(0, -0.22, 0)),
		},
		PropPart{
			Scene:       SceneKeepAwake,
			Tag:         "coffee_body",
			Prim:        cupBody,
			Mat:         amberCup,
			InactiveMat: &restingCup,
			Transform:   Mat4Mul(cupBase, Mat4Translate(0, 0.02, 0)),
		},
		PropPart{
			Scene:       SceneKeepAwake,
			Tag:         "coffee_rim",
			Prim:        cupRim,
			Mat:         rimGoldMat,
			InactiveMat: &rimRestMat,
			Transform:   Mat4Mul(cupBase, Mat4Translate(0, 0.27, 0)),
		},
		PropPart{
			Scene:       SceneKeepAwake,
			Tag:         "coffee_crema",
			Prim:        crema,
			Mat:         cremaMat,
			InactiveMat: &rimRestMat,
			Transform:   Mat4Mul(cupBase, Mat4Translate(0, 0.23, 0)),
		},
		PropPart{
			Scene:       SceneKeepAwake,
			Tag:         "coffee_handle",
			Prim:        handle,
			Mat:         amberCup,
			InactiveMat: &restingCup,
			Transform: Mat4Mul(
				cupBase,
				Mat4Mul(
					Mat4Translate(0.44, 0.02, 0),
					Mat4Mul(Mat4RotateXDeg(90), Mat4RotateYDeg(-90)),
				),
			),
		},
	)

	// 3 rising steam pearls with generous clearance below the whale's chin (highest pearl y = -0.86)
	steamSpecs := []struct {
		x, y, z, r float32
	}{
		{-0.16, -1.04, 0.88, 0.062},
		{0.03, -0.94, 0.90, 0.056},
		{0.19, -0.86, 0.88, 0.044},
	}
	steamMat := Material{
		Name:      "CoffeeSteamActive",
		BaseColor: srgb(1.00, 0.96, 0.80),
		Emissive:  srgb(0.32, 0.24, 0.08),
		Roughness: 0.18,
	}
	steamRestMat := Material{
		Name:      "CoffeeSteamRest",
		BaseColor: srgb(0.72, 0.82, 0.98),
		Emissive:  srgb(0.10, 0.14, 0.26),
		Roughness: 0.28,
	}
	for _, sp := range steamSpecs {
		parts = append(parts, PropPart{
			Scene:       SceneKeepAwake,
			Tag:         "coffee_steam",
			Prim:        buildSphere(sp.r, 12, 18),
			Mat:         steamMat,
			InactiveMat: &steamRestMat,
			Transform:   Mat4Translate(sp.x, sp.y, sp.z),
		})
	}

	// =========================================================================
	// 5. SceneStore: 3D Tidal Plugin Store Showcase (orbital ring + 5 glowing plugin modules)
	// =========================================================================
	ringBase := Mat4Mul(Mat4Translate(0, -1.36, 0.80), Mat4RotateXDeg(16))
	storeRing := buildTorus(0.98, 0.042, 36, 14, 2*math.Pi)
	parts = append(parts, PropPart{
		Scene: SceneStore,
		Tag:   "store_ring",
		Prim:  storeRing,
		Mat: Material{
			Name:      "StoreRingDark",
			BaseColor: srgb(0.28, 0.56, 0.88),
			Emissive:  srgb(0.08, 0.20, 0.36),
			Roughness: 0.22,
		},
		LightMat: &Material{
			Name:      "StoreRingLight",
			BaseColor: srgb(0.46, 0.72, 0.96),
			Emissive:  srgb(0.06, 0.14, 0.26),
			Roughness: 0.24,
		},
		Transform: ringBase,
	})

	storeSpecs := []struct {
		tag   string
		x, y  float32
		z     float32
		scale float32
		rotY  float32
		top   [3]float32
		trim  [3]float32
	}{
		{"store_mod_mint", -1.04, -1.24, 0.84, 0.88, 16, srgb(0.29, 0.90, 0.72), srgb(0.14, 0.65, 0.50)},
		{"store_mod_cyan", -0.54, -1.16, 0.96, 0.96, 8, srgb(0.35, 0.84, 1.00), srgb(0.16, 0.56, 0.84)},
		{"store_mod_amber", 0.00, -1.08, 1.04, 1.12, 0, srgb(1.00, 0.78, 0.38), srgb(0.84, 0.54, 0.14)},
		{"store_mod_lavender", 0.54, -1.16, 0.96, 0.96, -8, srgb(0.76, 0.66, 1.00), srgb(0.55, 0.42, 0.88)},
		{"store_mod_coral", 1.04, -1.24, 0.84, 0.88, -16, srgb(1.00, 0.48, 0.56), srgb(0.82, 0.28, 0.38)},
	}
	modCap := buildRoundedBox(0.20, 0.19, 0.16, 0.32, 14, 24)
	modBase := buildRoundedBox(0.22, 0.06, 0.18, 0.34, 10, 20)
	orbPearl := buildSphere(0.055, 12, 18)

	for _, sp := range storeSpecs {
		tf := Mat4Mul(
			Mat4Translate(sp.x, sp.y, sp.z),
			Mat4Mul(Mat4RotateXDeg(16), Mat4Mul(Mat4RotateYDeg(sp.rotY), Mat4Scale(sp.scale, sp.scale, sp.scale))),
		)
		parts = append(parts,
			PropPart{
				Scene: SceneStore,
				Tag:   sp.tag,
				Prim:  modCap,
				Mat: Material{
					Name:      "StoreModCap",
					BaseColor: sp.top,
					Emissive:  [3]float32{sp.top[0] * 0.12, sp.top[1] * 0.12, sp.top[2] * 0.12},
					Roughness: 0.22,
				},
				Transform: Mat4Mul(tf, Mat4Translate(0, 0.05, 0)),
			},
			PropPart{
				Scene: SceneStore,
				Tag:   sp.tag + "_base",
				Prim:  modBase,
				Mat: Material{
					Name:      "StoreModBase",
					BaseColor: sp.trim,
					Roughness: 0.34,
				},
				Transform: Mat4Mul(tf, Mat4Translate(0, -0.12, 0)),
			},
			PropPart{
				Scene: SceneStore,
				Tag:   sp.tag + "_pearl",
				Prim:  orbPearl,
				Mat: Material{
					Name:      "StoreModPearl",
					BaseColor: srgb(0.96, 0.98, 1.00),
					Emissive:  [3]float32{sp.top[0] * 0.26, sp.top[1] * 0.26, sp.top[2] * 0.26},
					Roughness: 0.16,
				},
				Transform: Mat4Mul(tf, Mat4Translate(0, 0.25, 0.04)),
			},
		)
	}

	return parts
}

// StoreAccentRGB maps a semantic plugin accent key to a stage ambient halo RGB triple.
func StoreAccentRGB(accentKey string) [3]float32 {
	switch accentKey {
	case "mint":
		return [3]float32{0.28, 0.88, 0.71}
	case "amber":
		return [3]float32{1.00, 0.78, 0.42}
	case "lavender":
		return [3]float32{0.70, 0.58, 1.00}
	case "coral":
		return [3]float32{1.00, 0.48, 0.56}
	default:
		return [3]float32{0.39, 0.85, 1.00}
	}
}

// SceneAccentRGB returns the soft ambient background halo RGB color for each scene mode.
func SceneAccentRGB(mode SceneMode, keepAwakeActive bool) [3]float32 {
	switch mode {
	case SceneMenuBar:
		return [3]float32{0.28, 0.88, 0.71} // Mint
	case SceneCapture:
		return [3]float32{0.39, 0.85, 1.00} // Cyan
	case SceneKeepAwake:
		if keepAwakeActive {
			return [3]float32{1.00, 0.78, 0.42} // Warm Amber
		}
		return [3]float32{0.46, 0.62, 0.96} // Calm Night Indigo
	case SceneSideChord:
		return [3]float32{0.62, 0.56, 1.00} // Lavender-Cyan
	case SceneStore:
		return [3]float32{0.42, 0.82, 1.00} // Store Luminous Cyan
	default:
		return [3]float32{0.34, 0.78, 0.98} // Brand Tide Cyan
	}
}
