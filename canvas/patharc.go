// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package canvas

import (
	"cogentcore.org/core/math32"
	"cogentcore.org/core/paint/ppath"
)

func init() {
	// arcs are kept as arcs, to be edited as arcs and saved as they are
	ppath.ArcToCubeImmediate = false
}

// arcSeg is an elliptical arc segment of a path (an SVG A command), from
// its start to its end, in the coordinates of the path.
type arcSeg struct {
	Start, End math32.Vector2

	// Rx and Ry are the radii of its ellipse, and Phi the rotation of the
	// ellipse, in radians.
	Rx, Ry, Phi float32

	Large ppath.ArcSize
	Sweep ppath.ArcSweep
}

// center returns the center of the ellipse of the arc and the angles of its
// start and end (before the ellipse is stretched and rotated), with its
// radii made large enough to reach from its start to its end, as SVG does.
func (a arcSeg) center() (ctr math32.Vector2, rx, ry, theta0, theta1 float32) {
	rx, ry = math32.Abs(a.Rx), math32.Abs(a.Ry)
	if lambda := ppath.EllipseRadiiCorrection(a.Start, rx, ry, a.Phi, a.End); lambda > 1 {
		rx *= lambda
		ry *= lambda
	}
	cx, cy, t0, t1 := ppath.EllipseToCenter(a.Start.X, a.Start.Y, rx, ry, a.Phi, a.Large, a.Sweep, a.End.X, a.End.Y)
	return math32.Vec2(cx, cy), rx, ry, t0, t1
}

// mid returns the point of the arc halfway along its angle.
func (a arcSeg) mid() math32.Vector2 {
	ctr, rx, ry, t0, t1 := a.center()
	return ppath.EllipsePos(rx, ry, a.Phi, ctr.X, ctr.Y, 0.5*(t0+t1))
}

// split returns the two halves of the arc, at its point halfway along its
// angle, as arcs of the same ellipse.
func (a arcSeg) split() (arcSeg, arcSeg) {
	ctr, rx, ry, t0, t1 := a.center()
	m := ppath.EllipsePos(rx, ry, a.Phi, ctr.X, ctr.Y, 0.5*(t0+t1))
	large := ppath.ArcSize(math32.Abs(t1-t0)/2 > math32.Pi)
	h1 := arcSeg{Start: a.Start, End: m, Rx: rx, Ry: ry, Phi: a.Phi, Large: large, Sweep: a.Sweep}
	h2 := arcSeg{Start: m, End: a.End, Rx: rx, Ry: ry, Phi: a.Phi, Large: large, Sweep: a.Sweep}
	return h1, h2
}

// through returns the arc from the start to the end of the arc that passes
// through the given point, on an ellipse of the same proportions and
// rotation, or false if the three points are on a line.
func (a arcSeg) through(p math32.Vector2) (arcSeg, bool) {
	if a.Ry == 0 || a.Rx == 0 {
		return a, false
	}
	// in the frame of the ellipse, scaled to a circle
	k := math32.Abs(a.Rx / a.Ry)
	sin, cos := math32.Sincos(-a.Phi)
	to := func(v math32.Vector2) math32.Vector2 {
		r := math32.Vec2(cos*v.X-sin*v.Y, sin*v.X+cos*v.Y)
		r.Y *= k
		return r
	}
	s, m, e := to(a.Start), to(p), to(a.End)
	d := 2 * (s.X*(m.Y-e.Y) + m.X*(e.Y-s.Y) + e.X*(s.Y-m.Y))
	scale := max(s.Sub(e).Length(), s.Sub(m).Length(), 1e-6)
	if math32.Abs(d) < 1e-6*scale*scale {
		return a, false
	}
	s2, m2, e2 := s.LengthSquared(), m.LengthSquared(), e.LengthSquared()
	ctr := math32.Vec2((s2*(m.Y-e.Y)+m2*(e.Y-s.Y)+e2*(s.Y-m.Y))/d,
		(s2*(e.X-m.X)+m2*(s.X-e.X)+e2*(m.X-s.X))/d)
	r := ctr.Sub(s).Length()
	side := func(v math32.Vector2) float32 { // which side of the chord v is on
		ch := e.Sub(s)
		w := v.Sub(s)
		return ch.X*w.Y - ch.Y*w.X
	}
	turn := m.Sub(s).X*e.Sub(m).Y - m.Sub(s).Y*e.Sub(m).X
	na := a
	na.Rx, na.Ry = r, r/k
	na.Large = ppath.ArcSize(side(ctr)*side(m) > 0)
	na.Sweep = ppath.ArcSweep(turn > 0)
	return na, true
}

// setData sets the radii and flags of the arc command at index i of the
// given path data to those of the arc.
func (a arcSeg) setData(p ppath.Path, i int) {
	p[i+1], p[i+2], p[i+3] = a.Rx, a.Ry, a.Phi
	p[i+4] = ppath.FromArcFlags(a.Large, a.Sweep)
	p[i+5], p[i+6] = a.End.X, a.End.Y
}

// appendTo appends the arc to the given path data, as an arc command,
// as it is (not as [ppath.Path.ArcTo] makes it, which can make a line).
func (a arcSeg) appendTo(p ppath.Path) ppath.Path {
	return append(p, ppath.ArcTo, a.Rx, a.Ry, a.Phi, ppath.FromArcFlags(a.Large, a.Sweep), a.End.X, a.End.Y, ppath.ArcTo)
}

// cubics returns the arc as cubic Bezier curves, the same shape, without
// the move to its start.
func (a arcSeg) cubics() ppath.Path {
	_, rx, ry, _, _ := a.center()
	p := ppath.ArcToCube(a.Start, rx, ry, a.Phi, a.Large, a.Sweep, a.End)
	return p[ppath.CmdLen(ppath.MoveTo):]
}
