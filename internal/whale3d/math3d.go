package whale3d

import "math"

// Mat4 is a column-major 4x4 float32 matrix matching WGSL mat4x4<f32>.
type Mat4 [16]float32

func Mat4Identity() Mat4 {
	return Mat4{
		1, 0, 0, 0,
		0, 1, 0, 0,
		0, 0, 1, 0,
		0, 0, 0, 1,
	}
}

func Mat4Mul(a, b Mat4) Mat4 {
	var out Mat4
	for col := 0; col < 4; col++ {
		b0, b1, b2, b3 := b[col*4+0], b[col*4+1], b[col*4+2], b[col*4+3]
		out[col*4+0] = a[0]*b0 + a[4]*b1 + a[8]*b2 + a[12]*b3
		out[col*4+1] = a[1]*b0 + a[5]*b1 + a[9]*b2 + a[13]*b3
		out[col*4+2] = a[2]*b0 + a[6]*b1 + a[10]*b2 + a[14]*b3
		out[col*4+3] = a[3]*b0 + a[7]*b1 + a[11]*b2 + a[15]*b3
	}
	return out
}

func Mat4Translate(x, y, z float32) Mat4 {
	m := Mat4Identity()
	m[12], m[13], m[14] = x, y, z
	return m
}

func Mat4Scale(x, y, z float32) Mat4 {
	return Mat4{
		x, 0, 0, 0,
		0, y, 0, 0,
		0, 0, z, 0,
		0, 0, 0, 1,
	}
}

func Mat4RotateXDeg(deg float32) Mat4 {
	rad := float64(deg) * math.Pi / 180.0
	c := float32(math.Cos(rad))
	s := float32(math.Sin(rad))
	return Mat4{
		1, 0, 0, 0,
		0, c, s, 0,
		0, -s, c, 0,
		0, 0, 0, 1,
	}
}

func Mat4RotateYDeg(deg float32) Mat4 {
	rad := float64(deg) * math.Pi / 180.0
	c := float32(math.Cos(rad))
	s := float32(math.Sin(rad))
	return Mat4{
		c, 0, -s, 0,
		0, 1, 0, 0,
		s, 0, c, 0,
		0, 0, 0, 1,
	}
}

func Mat4RotateZDeg(deg float32) Mat4 {
	rad := float64(deg) * math.Pi / 180.0
	c := float32(math.Cos(rad))
	s := float32(math.Sin(rad))
	return Mat4{
		c, s, 0, 0,
		-s, c, 0, 0,
		0, 0, 1, 0,
		0, 0, 0, 1,
	}
}

func Mat4RotateQuat(x, y, z, w float32) Mat4 {
	norm := float32(math.Sqrt(float64(x*x + y*y + z*z + w*w)))
	if norm > 1e-6 {
		x /= norm
		y /= norm
		z /= norm
		w /= norm
	} else {
		return Mat4Identity()
	}
	xx, yy, zz := x*x, y*y, z*z
	xy, xz, yz := x*y, x*z, y*z
	wx, wy, wz := w*x, w*y, w*z
	return Mat4{
		1 - 2*(yy+zz), 2 * (xy + wz), 2 * (xz - wy), 0,
		2 * (xy - wz), 1 - 2*(xx+zz), 2 * (yz + wx), 0,
		2 * (xz + wy), 2 * (yz - wx), 1 - 2*(xx+yy), 0,
		0, 0, 0, 1,
	}
}

func Mat4ComposeTRS(t [3]float32, q [4]float32, s [3]float32) Mat4 {
	return Mat4Mul(Mat4Mul(Mat4Translate(t[0], t[1], t[2]), Mat4RotateQuat(q[0], q[1], q[2], q[3])), Mat4Scale(s[0], s[1], s[2]))
}

// NormalMatrixCols computes transpose(inverse(mat3(m))) packed as 3 vec4 columns
// for WGSL uniform buffer alignment.
func NormalMatrixCols(m Mat4) [12]float32 {
	a00, a10, a20 := m[0], m[1], m[2]
	a01, a11, a21 := m[4], m[5], m[6]
	a02, a12, a22 := m[8], m[9], m[10]

	c00 := a11*a22 - a12*a21
	c10 := -(a01*a22 - a02*a21)
	c20 := a01*a12 - a02*a11

	c01 := -(a10*a22 - a12*a20)
	c11 := a00*a22 - a02*a20
	c21 := -(a00*a12 - a02*a10)

	c02 := a10*a21 - a11*a20
	c12 := -(a00*a21 - a01*a20)
	c22 := a00*a11 - a01*a10

	det := a00*c00 + a01*c01 + a02*c02
	if math.Abs(float64(det)) < 1e-8 {
		return [12]float32{
			1, 0, 0, 0,
			0, 1, 0, 0,
			0, 0, 1, 0,
		}
	}
	invDet := 1.0 / det
	return [12]float32{
		c00 * invDet, c10 * invDet, c20 * invDet, 0,
		c01 * invDet, c11 * invDet, c21 * invDet, 0,
		c02 * invDet, c12 * invDet, c22 * invDet, 0,
	}
}
