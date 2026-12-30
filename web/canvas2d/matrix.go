// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package canvas2d

import "math"

// Matrix is a transform, with the elements of the setTransform function of
// canvases: x' = A x + C y + E, y' = B x + D y + F.
type Matrix struct {
	A, B, C, D, E, F float64
}

// Identity is the identity transform.
var Identity = Matrix{A: 1, D: 1}

// Mul returns the transform that applies o, and then m.
func (m Matrix) Mul(o Matrix) Matrix {
	return Matrix{
		A: m.A*o.A + m.C*o.B, B: m.B*o.A + m.D*o.B,
		C: m.A*o.C + m.C*o.D, D: m.B*o.C + m.D*o.D,
		E: m.A*o.E + m.C*o.F + m.E, F: m.B*o.E + m.D*o.F + m.F,
	}
}

// Apply returns the given point transformed.
func (m Matrix) Apply(x, y float64) (float64, float64) {
	return m.A*x + m.C*y + m.E, m.B*x + m.D*y + m.F
}

// Inverse returns the inverse of the transform, and whether it has one.
func (m Matrix) Inverse() (Matrix, bool) {
	det := m.A*m.D - m.B*m.C
	if det == 0 || !finite(det, m.E, m.F) {
		return Matrix{}, false
	}
	i := Matrix{A: m.D / det, B: -m.B / det, C: -m.C / det, D: m.A / det}
	i.E = -(i.A*m.E + i.C*m.F)
	i.F = -(i.B*m.E + i.D*m.F)
	return i, finite(i.A, i.B, i.C, i.D, i.E, i.F)
}

// meanScale returns the scale of the transform: the square root of that of
// areas.
func (m Matrix) meanScale() float64 {
	return math.Sqrt(math.Abs(m.A*m.D - m.B*m.C))
}

// conformal returns whether the transform scales all directions the same.
func (m Matrix) conformal() bool {
	tol := 1e-6 * (math.Abs(m.A) + math.Abs(m.B) + math.Abs(m.C) + math.Abs(m.D))
	return (math.Abs(m.A-m.D) <= tol && math.Abs(m.B+m.C) <= tol) || (math.Abs(m.A+m.D) <= tol && math.Abs(m.B-m.C) <= tol)
}

// translation returns whether the transform is only a translation.
func (m Matrix) translation() bool {
	return m.A == 1 && m.B == 0 && m.C == 0 && m.D == 1
}

// finite returns whether all of the given numbers are.
func finite(vs ...float64) bool {
	for _, v := range vs {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return false
		}
	}
	return true
}
