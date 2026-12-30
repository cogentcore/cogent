// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package canvas2d

import (
	"errors"
	"math"

	"cogentcore.org/core/math32"
	"cogentcore.org/core/paint/ppath"
	"cogentcore.org/core/paint/renderers/rasterx"
	"golang.org/x/image/math/fixed"
)

type point struct{ x, y float64 }

// Path is a path of a canvas, or a Path2D. The functions that add to it
// have the transform of their points: that of the canvas, for its current
// path, whose points are those of its pixels. They add raw commands (see
// [ppath.Path.RawLineTo]), as a line without a length is drawn, by its caps.
type Path struct {
	path ppath.Path
}

// Errors of the functions of paths and canvases, which are those of the
// DOM exceptions that their messages start with.
var (
	ErrIndexSize    = errors.New("IndexSizeError")
	ErrInvalidState = errors.New("InvalidStateError")
	ErrSecurity     = errors.New("SecurityError")
)

// Reset removes all of the path.
func (p *Path) Reset() { p.path.Reset() }

// Clone returns a copy of the path.
func (p *Path) Clone() *Path { return &Path{p.path.Clone()} }

func (m Matrix) pt(x, y float64) point {
	x, y = m.Apply(x, y)
	return point{x, y}
}

// ensure starts a subpath at the given point if there is none, returning
// whether there was.
func (p *Path) ensure(pt point) bool {
	if len(p.path) == 0 {
		p.moveTo(pt)
		return false
	}
	return true
}

func (p *Path) moveTo(pt point) { p.path.MoveTo(float32(pt.x), float32(pt.y)) }

func (p *Path) lineTo(pt point) {
	p.ensure(pt)
	p.path.RawLineTo(float32(pt.x), float32(pt.y))
}

func (p *Path) cubeTo(c1, c2, pt point) {
	p.path.RawCubeTo(float32(c1.x), float32(c1.y), float32(c2.x), float32(c2.y), float32(pt.x), float32(pt.y))
}

// MoveTo starts a subpath at the given point.
func (p *Path) MoveTo(m Matrix, x, y float64) {
	if finite(x, y) {
		p.moveTo(m.pt(x, y))
	}
}

// LineTo adds a line to the given point.
func (p *Path) LineTo(m Matrix, x, y float64) {
	if finite(x, y) {
		p.lineTo(m.pt(x, y))
	}
}

// QuadTo adds a quadratic Bézier curve to x, y.
func (p *Path) QuadTo(m Matrix, cx, cy, x, y float64) {
	if finite(cx, cy, x, y) {
		c, pt := m.pt(cx, cy), m.pt(x, y)
		p.ensure(c)
		p.path.RawQuadTo(float32(c.x), float32(c.y), float32(pt.x), float32(pt.y))
	}
}

// CubeTo adds a cubic Bézier curve to x, y.
func (p *Path) CubeTo(m Matrix, c1x, c1y, c2x, c2y, x, y float64) {
	if finite(c1x, c1y, c2x, c2y, x, y) {
		p.ensure(m.pt(c1x, c1y))
		p.cubeTo(m.pt(c1x, c1y), m.pt(c2x, c2y), m.pt(x, y))
	}
}

// Close closes the current subpath, and starts one at its start.
func (p *Path) Close() { p.path.RawClose() }

// Rect adds a rectangle.
func (p *Path) Rect(m Matrix, x, y, w, h float64) {
	if !finite(x, y, w, h) {
		return
	}
	p.moveTo(m.pt(x, y))
	p.lineTo(m.pt(x+w, y))
	p.lineTo(m.pt(x+w, y+h))
	p.lineTo(m.pt(x, y+h))
	p.Close()
}

// RoundRect adds a rectangle with the given radii (x and y) of its corners,
// from the top left one, clockwise.
func (p *Path) RoundRect(m Matrix, x, y, w, h float64, radii [4][2]float64) {
	if !finite(x, y, w, h) {
		return
	}
	if w < 0 {
		x, w = x+w, -w
		radii[0], radii[1], radii[2], radii[3] = radii[1], radii[0], radii[3], radii[2]
	}
	if h < 0 {
		y, h = y+h, -h
		radii[0], radii[1], radii[2], radii[3] = radii[3], radii[2], radii[1], radii[0]
	}
	// the radii are scaled for those of each side to fit in it
	scale := 1.0
	fit := func(size, a, b float64) {
		if a+b > size && a+b > 0 {
			scale = min(scale, size/(a+b))
		}
	}
	fit(w, radii[0][0], radii[1][0])
	fit(h, radii[1][1], radii[2][1])
	fit(w, radii[2][0], radii[3][0])
	fit(h, radii[3][1], radii[0][1])
	for i := range radii {
		radii[i][0] *= scale
		radii[i][1] *= scale
	}
	corner := func(cx, cy float64, r [2]float64, from float64) {
		p.ellipse(m, cx, cy, r[0], r[1], 0, from, math.Pi/2)
	}
	p.moveTo(m.pt(x+radii[0][0], y))
	corner(x+w-radii[1][0], y+radii[1][1], radii[1], -math.Pi/2)
	corner(x+w-radii[2][0], y+h-radii[2][1], radii[2], 0)
	corner(x+radii[3][0], y+h-radii[3][1], radii[3], math.Pi/2)
	corner(x+radii[0][0], y+radii[0][1], radii[0], math.Pi)
	p.Close()
	p.moveTo(m.pt(x, y))
}

// Ellipse adds an arc of an ellipse, with a line to its start.
func (p *Path) Ellipse(m Matrix, x, y, rx, ry, rot, from, to float64, ccw bool) error {
	if !finite(x, y, rx, ry, rot, from, to) {
		return nil
	}
	if rx < 0 || ry < 0 {
		return ErrIndexSize
	}
	sweep := to - from
	const full = 2 * math.Pi
	switch {
	case !ccw && sweep >= full:
		sweep = full
	case ccw && -sweep >= full:
		sweep = -full
	case !ccw:
		if sweep = math.Mod(sweep, full); sweep < 0 {
			sweep += full
		}
	default:
		if sweep = math.Mod(sweep, full); sweep > 0 {
			sweep -= full
		}
	}
	p.ellipse(m, x, y, rx, ry, rot, from, sweep)
	return nil
}

// ellipse adds an arc as Bézier curves, of at most a quarter turn each.
func (p *Path) ellipse(m Matrix, x, y, rx, ry, rot, from, sweep float64) {
	sin, cos := math.Sincos(rot)
	// the unit circle to the ellipse
	m = m.Mul(Matrix{A: rx * cos, B: rx * sin, C: -ry * sin, D: ry * cos, E: x, F: y})
	s, c := math.Sincos(from)
	p.lineTo(m.pt(c, s))
	n := int(math.Ceil(math.Abs(sweep)/(math.Pi/2) - 1e-9))
	if n <= 0 {
		return
	}
	step := sweep / float64(n)
	k := 4.0 / 3 * math.Tan(step/4)
	for i := 1; i <= n; i++ {
		s1, c1 := math.Sincos(from + step*float64(i))
		p.cubeTo(m.pt(c-k*s, s+k*c), m.pt(c1+k*s1, s1-k*c1), m.pt(c1, s1))
		s, c = s1, c1
	}
}

// ArcTo adds an arc of the given radius that is tangent to the lines from
// the current point to the first point, and from it to the second.
func (p *Path) ArcTo(m Matrix, x1, y1, x2, y2, r float64) error {
	if !finite(x1, y1, x2, y2, r) {
		return nil
	}
	if r < 0 {
		return ErrIndexSize
	}
	inv, ok := m.Inverse()
	if !p.ensure(m.pt(x1, y1)) || !ok {
		return nil
	}
	cur := p.path.Pos()
	p0 := inv.pt(float64(cur.X), float64(cur.Y))
	ax, ay := p0.x-x1, p0.y-y1
	bx, by := x2-x1, y2-y1
	la, lb := math.Hypot(ax, ay), math.Hypot(bx, by)
	cross := ax*by - ay*bx
	if r == 0 || la == 0 || lb == 0 || math.Abs(cross) < 1e-6*la*lb {
		// (also if they are in line but for the precision of the path)
		p.lineTo(m.pt(x1, y1))
		return nil
	}
	ax, ay, bx, by = ax/la, ay/la, bx/lb, by/lb
	half := math.Acos(max(-1, min(1, ax*bx+ay*by))) / 2
	d := r / math.Tan(half) // from the corner to the tangent points
	hx, hy := ax+bx, ay+by
	hl := math.Hypot(hx, hy)
	ch := r / math.Sin(half) // from the corner to the center
	cx, cy := x1+hx/hl*ch, y1+hy/hl*ch
	from := math.Atan2(y1+ay*d-cy, x1+ax*d-cx)
	sweep := math.Remainder(math.Atan2(y1+by*d-cy, x1+bx*d-cx)-from, 2*math.Pi)
	p.ellipse(m, cx, cy, r, r, 0, from, sweep)
	return nil
}

// AddPath adds the given path, transformed.
func (p *Path) AddPath(m Matrix, o *Path) {
	if len(o.path) == 0 {
		return
	}
	pts := o.path.Clone()
	for i := 0; i < len(pts); {
		n := ppath.CmdLen(pts[i])
		for j := i + 1; j < i+n-1; j += 2 { // (it has no arcs: all are points)
			x, y := m.Apply(float64(pts[j]), float64(pts[j+1]))
			pts[j], pts[j+1] = float32(x), float32(y)
		}
		i += n
	}
	p.path.MoveTo(pts[1], pts[2]) // (it replaces one that p ends with)
	p.path = append(p.path, pts[ppath.CmdLen(ppath.MoveTo):]...)
}

// ParsePath returns the path of the given data of an SVG path, or an empty
// one if it has an error.
func ParsePath(d string) *Path {
	sp, err := ppath.ParseSVGPath(d)
	if err != nil {
		return &Path{}
	}
	return &Path{sp.ReplaceArcs()}
}

// toFixed returns the given point for the rasterizer, limited to what it
// can have.
func toFixed(pt point) fixed.Point26_6 {
	const limit = 1 << 22
	f := func(v float64) fixed.Int26_6 {
		if !(v > -limit) { // (also NaN)
			v = -limit
		}
		return fixed.Int26_6(math.Round(min(v, limit) * 64))
	}
	return fixed.Point26_6{X: f(pt.x), Y: f(pt.y)}
}

// raster adds the path, transformed, to a path of the rasterizer. Unlike
// [rasterx.PathToRasterx], it limits the points to those that it can have.
func (p *Path) raster(m Matrix, out *rasterx.Path) {
	pt := func(v math32.Vector2) fixed.Point26_6 { return toFixed(m.pt(float64(v.X), float64(v.Y))) }
	for s := p.path.Scanner(); s.Scan(); {
		switch s.Cmd() {
		case ppath.MoveTo:
			if s.Index()+ppath.CmdLen(ppath.MoveTo) < len(p.path) { // (else it is not drawn)
				out.Start(pt(s.End()))
			}
		case ppath.LineTo:
			out.Line(pt(s.End()))
		case ppath.QuadTo:
			out.QuadBezier(pt(s.CP1()), pt(s.End()))
		case ppath.CubeTo:
			out.CubeBezier(pt(s.CP1()), pt(s.CP2()), pt(s.End()))
		case ppath.Close:
			out.Stop(true)
		}
	}
}

// pixelRect returns the rectangle that the path is, if it is one of whole
// pixels along the axes (as most of those that are clips).
func (p *Path) pixelRect() (x0, y0, x1, y1 int, ok bool) {
	var pts [5]math32.Vector2
	n := 0
	for s := p.path.Scanner(); s.Scan(); {
		switch s.Cmd() {
		case ppath.MoveTo, ppath.LineTo:
			if n == len(pts) || (s.Cmd() == ppath.MoveTo) != (n == 0) {
				return
			}
			pts[n] = s.End()
			n++
		case ppath.Close:
			if s.Index()+ppath.CmdLen(ppath.Close) != len(p.path) {
				return
			}
		default:
			return
		}
	}
	if n < 4 || n == 5 && pts[4] != pts[0] {
		return
	}
	var xs, ys [4]int
	for i, pt := range pts[:4] {
		x, y := float64(pt.X), float64(pt.Y)
		rx, ry := math.Round(x), math.Round(y)
		if !(math.Abs(x-rx) <= 1.0/256 && math.Abs(y-ry) <= 1.0/256) || math.Abs(rx) > 1<<30 || math.Abs(ry) > 1<<30 {
			return
		}
		xs[i], ys[i] = int(rx), int(ry)
	}
	if !(xs[0] == xs[1] && ys[1] == ys[2] && xs[2] == xs[3] && ys[3] == ys[0]) &&
		!(ys[0] == ys[1] && xs[1] == xs[2] && ys[2] == ys[3] && xs[3] == xs[0]) {
		return
	}
	return min(xs[0], xs[2]), min(ys[0], ys[2]), max(xs[0], xs[2]), max(ys[0], ys[2]), true
}
