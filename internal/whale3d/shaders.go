package whale3d

// ValidateShaders compiles both WGSL modules so tests can verify shader validity.
func ValidateShaders() error {
	if _, err := compileWGSL(bgWGSL); err != nil {
		return err
	}
	if _, err := compileWGSL(whaleWGSL); err != nil {
		return err
	}
	return nil
}

// bgWGSL renders the full-stage elliptical radial gradient background plus the
// soft ground shadow under the active 3D prop and subtle scene mood halo (uAccent).
const bgWGSL = `
struct BgUniforms {
	// x: lightMode (0 dark, 1 light), y: upProgress, z: downProgress, w: encodeSRGB
	params: vec4<f32>,
	// xy: stage size in pixels, z: sideChordMode (1 = dual shadow, 0 = centered prop shadow), w: accentStrength
	stageSize: vec4<f32>,
	// rgb: scene mood accent color (linear/srgb tint), a: unused
	accent: vec4<f32>,
}

@group(0) @binding(0) var<uniform> bg: BgUniforms;

struct BgOut {
	@builtin(position) pos: vec4<f32>,
	@location(0) uv: vec2<f32>,
}

@vertex
fn vs_bg(@builtin(vertex_index) vid: u32) -> BgOut {
	var p = array<vec2<f32>, 3>(
		vec2<f32>(-1.0, -1.0),
		vec2<f32>(3.0, -1.0),
		vec2<f32>(-1.0, 3.0),
	);
	let clip = p[vid];
	var out: BgOut;
	out.pos = vec4<f32>(clip, 0.9999, 1.0);
	out.uv = vec2<f32>(clip.x * 0.5 + 0.5, 0.5 - clip.y * 0.5);
	return out;
}

fn srgbToLinear(c: vec3<f32>) -> vec3<f32> {
	return pow(clamp(c, vec3<f32>(0.0), vec3<f32>(1.0)), vec3<f32>(2.2));
}

fn evalStop3(t: f32, p1: f32, p2: f32, c0: vec3<f32>, c1: vec3<f32>, c2: vec3<f32>, c3: vec3<f32>) -> vec3<f32> {
	if (t <= p1) {
		return mix(c0, c1, clamp(t / p1, 0.0, 1.0));
	}
	if (t <= p2) {
		return mix(c1, c2, clamp((t - p1) / (p2 - p1), 0.0, 1.0));
	}
	return mix(c2, c3, clamp((t - p2) / (1.0 - p2), 0.0, 1.0));
}

@fragment
fn fs_bg(in: BgOut) -> @location(0) vec4<f32> {
	let uv = in.uv;
	let lightMode = bg.params.x;

	// Dark deep-ocean gradient
	let dDark = length((uv - vec2<f32>(0.51, 0.46)) / vec2<f32>(0.97, 0.65));
	let darkCol = evalStop3(
		clamp(dDark, 0.0, 1.0), 0.44, 0.79,
		vec3<f32>(0.1333, 0.3020, 0.5137), // #224D83
		vec3<f32>(0.0980, 0.1843, 0.3412), // #192F57
		vec3<f32>(0.0745, 0.1216, 0.2314), // #131F3B
		vec3<f32>(0.0824, 0.1216, 0.2235), // #151F39
	);

	// Light crisp-snow gradient
	let dLight = length((uv - vec2<f32>(0.46, 0.40)) / vec2<f32>(1.01, 0.66));
	let lightCol = evalStop3(
		clamp(dLight, 0.0, 1.0), 0.47, 0.81,
		vec3<f32>(0.9647, 0.9922, 1.0000), // #F6FDFF
		vec3<f32>(0.8706, 0.9490, 1.0000), // #DEF2FF
		vec3<f32>(0.9098, 0.9294, 1.0000), // #E8EDFF
		vec3<f32>(0.9412, 0.9529, 1.0000), // #F0F3FF
	);

	var col = mix(darkCol, lightCol, lightMode);

	// Soft scene mood ambient halo around the prop zone
	let accentStr = bg.stageSize.w;
	if (accentStr > 0.001) {
		let dMood = (uv - vec2<f32>(0.50, 0.60)) / vec2<f32>(0.55, 0.36);
		let gMood = exp(-1.8 * dot(dMood, dMood)) * accentStr * mix(0.22, 0.12, lightMode);
		col = mix(col, bg.accent.xyz, clamp(gMood, 0.0, 0.35));
	}

	// Ground shadow: dual shadow in sidechord mode, centered wide shadow for other 4 prop sets
	let shCol = mix(vec3<f32>(0.0118, 0.0471, 0.1961), vec3<f32>(0.2431, 0.3529, 0.7137), lightMode);
	let shAlpha = mix(0.60, 0.28, lightMode);
	if (bg.stageSize.z > 0.5) {
		let shCenterL = vec2<f32>(0.34, 0.76);
		let shCenterR = vec2<f32>(0.66, 0.76);
		let shRadii = vec2<f32>(0.19, 0.032);
		let shL = exp(-2.2 * dot((uv - shCenterL) / shRadii, (uv - shCenterL) / shRadii));
		let shR = exp(-2.2 * dot((uv - shCenterR) / shRadii, (uv - shCenterR) / shRadii));
		col = mix(col, shCol, clamp((shL + shR) * shAlpha, 0.0, 0.75));
	} else {
		let shCenter = vec2<f32>(0.50, 0.77);
		let shRadii = vec2<f32>(0.34, 0.036);
		let shC = exp(-2.0 * dot((uv - shCenter) / shRadii, (uv - shCenter) / shRadii));
		col = mix(col, shCol, clamp(shC * shAlpha, 0.0, 0.70));
	}

	// Subtle glow halo behind active keycaps in sidechord mode
	let haloRadii = vec2<f32>(0.20, 0.09);
	let upA = bg.params.y;
	let dnA = bg.params.z;
	if (upA > 0.001) {
		let dU = (uv - vec2<f32>(0.34, 0.68)) / haloRadii;
		let gU = exp(-1.9 * dot(dU, dU)) * upA * mix(0.45, 0.22, lightMode);
		col = mix(col, vec3<f32>(0.1608, 0.7059, 1.0), clamp(gU, 0.0, 0.6));
	}
	if (dnA > 0.001) {
		let dD = (uv - vec2<f32>(0.66, 0.68)) / haloRadii;
		let gD = exp(-1.9 * dot(dD, dD)) * dnA * mix(0.42, 0.20, lightMode);
		col = mix(col, vec3<f32>(0.5804, 0.4392, 1.0), clamp(gD, 0.0, 0.6));
	}

	if (bg.params.w < 0.5) {
		return vec4<f32>(srgbToLinear(col), 1.0);
	}
	return vec4<f32>(col, 1.0);
}
`

// whaleWGSL implements the 5-light PBR-lite shader with ACES Filmic tone mapping.
const whaleWGSL = `
struct DrawUniforms {
	model: mat4x4<f32>,
	norm0: vec4<f32>,
	norm1: vec4<f32>,
	norm2: vec4<f32>,
	baseRough: vec4<f32>,   // xyz = linear baseColor, w = roughness
	emitLight: vec4<f32>,   // xyz = linear emissive, w = lightMode (0 dark, 1 light)
	extra: vec4<f32>,       // x = shine, y = encodeSRGB (1 manual pow 1/2.2, 0 hardware sRGB), z/w unused
	viewport: vec4<f32>,    // xy = ndc center offset, zw = ndc half-scale for square viewport
}

@group(0) @binding(0) var<uniform> u: DrawUniforms;

struct VsOut {
	@builtin(position) pos: vec4<f32>,
	@location(0) worldNormal: vec3<f32>,
	@location(1) worldPos: vec3<f32>,
}

@vertex
fn vs_main(@location(0) p: vec3<f32>, @location(1) n: vec3<f32>) -> VsOut {
	var out: VsOut;
	let wp = (u.model * vec4<f32>(p, 1.0)).xyz;
	let nmat = mat3x3<f32>(u.norm0.xyz, u.norm1.xyz, u.norm2.xyz);
	out.worldPos = wp;
	out.worldNormal = nmat * n;

	let ortho = wp.xy / 2.115;
	let clipXY = ortho * u.viewport.zw + u.viewport.xy;
	let clipZ = clamp(0.5 - wp.z / 8.0, 0.0, 1.0);
	out.pos = vec4<f32>(clipXY, clipZ, 1.0);
	return out;
}

fn evalLight(lightPos: vec3<f32>, tint: vec3<f32>, power: f32, width: f32, normal: vec3<f32>, worldPos: vec3<f32>, base: vec3<f32>, rough: f32) -> vec3<f32> {
	let l = normalize(lightPos - worldPos);
	let h = normalize(l + vec3<f32>(0.0, 0.0, 1.0));
	let d = max(0.0, dot(l, normal));
	let sp = pow(max(dot(h, normal), 0.0), width / (rough + 0.12));
	return (base * d + vec3<f32>(sp * 0.168)) * power * tint;
}

@fragment
fn fs_main(in: VsOut) -> @location(0) vec4<f32> {
	let n = normalize(in.worldNormal);
	let base = u.baseRough.xyz;
	let rough = u.baseRough.w;
	let emit = u.emitLight.xyz;
	let lightMode = u.emitLight.w;
	let shine = u.extra.x;

	let rim = pow(1.0 - clamp(dot(n, vec3<f32>(0.0, 0.0, 1.0)), 0.0, 1.0), 2.6);
	var c = base * (vec3<f32>(0.13, 0.17, 0.28) + vec3<f32>(0.15 * lightMode));
	c += evalLight(vec3<f32>(-3.3, 5.7, 4.8), vec3<f32>(1.0, 0.91, 0.82), 1.13, 18.0, n, in.worldPos, base, rough);
	c += evalLight(vec3<f32>(3.5, 1.4, 3.0), vec3<f32>(0.36, 0.44, 1.0), 0.48 + 0.13 * lightMode, 14.0, n, in.worldPos, base, rough);
	c += evalLight(vec3<f32>(2.0, 3.1, -2.6), vec3<f32>(0.12, 0.63, 1.0), 1.16 - 0.26 * lightMode, 13.0, n, in.worldPos, base, rough);
	c += evalLight(vec3<f32>(-3.1, 0.3, -0.8), vec3<f32>(0.20, 0.45, 1.0), 0.67, 21.0, n, in.worldPos, base, rough);
	c += evalLight(vec3<f32>(0.0, -3.6, 2.2), vec3<f32>(0.13, 0.48, 1.0), 0.28, 18.0, n, in.worldPos, base, rough);
	c += vec3<f32>(0.06, 0.32, 0.48) * rim * (0.32 + 0.2 * max(n.y, 0.0)) + emit * 1.25 + base * shine;

	// ACES filmic tone map
	c = clamp((c * (2.51 * c + vec3<f32>(0.03))) / (c * (2.43 * c + vec3<f32>(0.59)) + vec3<f32>(0.14)), vec3<f32>(0.0), vec3<f32>(1.0));

	var srgb = pow(c, vec3<f32>(1.0 / 2.2));
	if (base.b > 0.80 && base.g > 0.10 && base.r < 0.30 && emit.b < 0.25) {
		srgb = mix(srgb, vec3<f32>(0.53, 0.67, 0.97), 0.35);
	}

	if (u.extra.y < 0.5) {
		return vec4<f32>(pow(clamp(srgb, vec3<f32>(0.0), vec3<f32>(1.0)), vec3<f32>(2.2)), 1.0);
	}
	return vec4<f32>(srgb, 1.0);
}
`
