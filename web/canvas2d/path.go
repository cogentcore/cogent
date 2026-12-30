// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package canvas2d

import (
	"errors"
	"math"

	"cogentcore.org/core/paint/ppath"
	"cogentcore.org/core/paint/renderers/rasterx"
	"golang.org/x/image/math/fixed"
)

type point struct{ x, y float64 }

type pathOp uint8

const (
	opMove  pathOp = iota // 1 point
	opLine                // 1 point
	opQuad                // 2 points
	opCube                // 3 points
	opClose               // no points
)

// Path is a path of a canvas, or a Path2D. The functions that add to it
// have the transform of their points: that of the canvas, for its current
// path, whose points are those of its pixels.
type Path struct {
	ops []pathOp
	pts []point

	// start is the start of the current subpath, and cur its last point.
	start, cur point
}

// Errors of the functions of paths and canvases, which are those of the
// DOM exceptions that their messages start with.
var (
	ErrIndexSize    = errors.New("IndexSizeError")
	ErrInvalidState = errors.New("InvalidStateError")
	ErrSecurity     = errors.New("SecurityError")
)

// Reset removes all of the path.
func (p *Path) Reset() {
	p.ops, p.pts = p.ops[:0], p.pts[:0]
	p.start, p.cur = point{}, point{}
}

// Clone returns a copy of the path.
func (p *Path) Clone() *Path {
	c := *p
	c.ops = append([]pathOp(nil), p.ops...)
	c.pts = append([]point(nil), p.pts...)
	return &c
}

func (p *Path) add(op pathOp, pts ...point) {
	p.ops = append(p.ops, op)
	p.pts = append(p.pts, pts...)
	if n := len(pts); n > 0 {
		p.cur = pts[n-1]
	}
}

func (m Matrix) pt(x, y float64) point {
	x, y = m.Apply(x, y)
	return point{x, y}
}

// ensure starts a subpath at the given point if there is none, returning
// whether there was.
func (p *Path) ensure(pt point) bool {
	if len(p.ops) == 0 {
		p.moveTo(pt)
		return false
	}
	return true
}

func (p *Path) moveTo(pt point) {
	if n := len(p.ops); n > 0 && p.ops[n-1] == opMove { // (it replaces it)
		p.pts[len(p.pts)-1] = pt
	} else {
		p.add(opMove, pt)
	}
	p.start, p.cur = pt, pt
}

func (p *Path) lineTo(pt point) {
	p.ensure(pt)
	p.add(opLine, pt)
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
		p.ensure(m.pt(cx, cy))
		p.add(opQuad, m.pt(cx, cy), m.pt(x, y))
	}
}

// CubeTo adds a cubic Bézier curve to x, y.
func (p *Path) CubeTo(m Matrix, c1x, c1y, c2x, c2y, x, y float64) {
	if finite(c1x, c1y, c2x, c2y, x, y) {
		p.ensure(m.pt(c1x, c1y))
		p.add(opCube, m.pt(c1x, c1y), m.pt(c2x, c2y), m.pt(x, y))
	}
}

// Close closes the current subpath, and starts one at its start.
func (p *Path) Close() {
	if n := len(p.ops); n > 0 && p.ops[n-1] != opClose {
		p.add(opClose)
		p.cur = p.start
	}
}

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
		p.add(opCube, m.pt(c-k*s, s+k*c), m.pt(c1+k*s1, s1-k*c1), m.pt(c1, s1))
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
	p0 := inv.pt(p.cur.x, p.cur.y)
	ax, ay := p0.x-x1, p0.y-y1
	bx, by := x2-x1, y2-y1
	la, lb := math.Hypot(ax, ay), math.Hypot(bx, by)
	cross := ax*by - ay*bx
	if r == 0 || la == 0 || lb == 0 || math.Abs(cross) < 1e-9*la*lb {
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
	if o == p {
		o = o.Clone()
	}
	pts := o.pts
	for _, op := range o.ops {
		n := opPoints[op]
		tp := make([]point, n)
		for i := range tp {
			tp[i] = m.pt(pts[i].x, pts[i].y)
		}
		pts = pts[n:]
		switch op {
		case opMove:
			p.moveTo(tp[0])
		case opClose:
			p.Close()
		default:
			p.ensure(tp[0])
			p.add(op, tp...)
		}
	}
}

var opPoints = [...]int{opMove: 1, opLine: 1, opQuad: 2, opCube: 3, opClose: 0}

// ParsePath returns the path of the given data of an SVG path, up to its
// first error.
func ParsePath(d string) *Path {
	p := &Path{}
	sp, err := ppath.ParseSVGPath(d)
	if err != nil {
		return p
	}
	sp = sp.ReplaceArcs()
	for s := sp.Scanner(); s.Scan(); {
		e := s.End()
		x, y := float64(e.X), float64(e.Y)
		switch s.Cmd() {
		case ppath.MoveTo:
			p.MoveTo(Identity, x, y)
		case ppath.LineTo:
			p.LineTo(Identity, x, y)
		case ppath.QuadTo:
			c := s.CP1()
			p.QuadTo(Identity, float64(c.X), float64(c.Y), x, y)
		case ppath.CubeTo:
			c1, c2 := s.CP1(), s.CP2()
			p.CubeTo(Identity, float64(c1.X), float64(c1.Y), float64(c2.X), float64(c2.Y), x, y)
		case ppath.Close:
			p.Close()
		}
	}
	return p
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

// raster adds the path, transformed, to a path of the rasterizer.
func (p *Path) raster(m Matrix, out *rasterx.Path) {
	pts := p.pts
	closed := false
	var start point
	for i, op := range p.ops {
		if closed && op != opMove && op != opClose {
			out.Start(toFixed(start)) // from the start of the closed subpath
		}
		closed = false
		n := opPoints[op]
		var t [3]point
		for j := range n {
			t[j] = m.pt(pts[j].x, pts[j].y)
		}
		pts = pts[n:]
		switch op {
		case opMove:
			start = t[0]
			if i+1 < len(p.ops) && p.ops[i+1] != opMove {
				out.Start(toFixed(t[0]))
			}
		case opLine:
			out.Line(toFixed(t[0]))
		case opQuad:
			out.QuadBezier(toFixed(t[0]), toFixed(t[1]))
		case opCube:
			out.CubeBezier(toFixed(t[0]), toFixed(t[1]), toFixed(t[2]))
		case opClose:
			out.Stop(true)
			closed = true
		}
	}
}

// pixelRect returns the rectangle that the path is, if it is one of whole
// pixels along the axes (as most of those that are clips).
func (p *Path) pixelRect() (x0, y0, x1, y1 int, ok bool) {
	n := len(p.ops)
	if n > 0 && p.ops[n-1] == opClose {
		n--
	}
	if (n != 4 && n != 5) || len(p.pts) != n || p.ops[0] != opMove {
		return
	}
	for _, op := range p.ops[1:n] {
		if op != opLine {
			return
		}
	}
	if n == 5 && p.pts[4] != p.pts[0] {
		return
	}
	var xs, ys [4]int
	for i, pt := range p.pts[:4] {
		rx, ry := math.Round(pt.x), math.Round(pt.y)
		if math.Abs(pt.x-rx) > 1.0/256 || math.Abs(pt.y-ry) > 1.0/256 || math.Abs(rx) > 1<<30 || math.Abs(ry) > 1<<30 {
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
