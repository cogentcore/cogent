// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package canvas

import (
	"cogentcore.org/core/math32"
	"cogentcore.org/core/paint/ppath"
	"cogentcore.org/core/paint/ppath/intersect"
	"cogentcore.org/core/svg"
)

// simplifyCorner is the least turn at a point of a path, in radians, that
// [simplifyPath] keeps as a corner, which the curves it fits do not round.
const simplifyCorner = 0.6 // about 35°

// simplifyPath returns the given path with its subpaths made of as few
// segments as fit them within the given tolerance: cubic curves fitted to
// its points (its curves flattened), as Schneider's algorithm does,
// between its corners, which stay corners; a straight run between them is
// a line.
func simplifyPath(p ppath.Path, tolerance float32) ppath.Path {
	q := p.Clone()
	q = q.ReplaceArcs()
	flat := intersect.Flatten(q, tolerance/4)
	out := ppath.Path{}
	for _, sub := range flat.Split() {
		var pts []math32.Vector2
		for s := sub.Scanner(); s.Scan(); {
			if s.Cmd() == ppath.Close {
				continue
			}
			pt := s.End()
			if len(pts) == 0 || pt.Sub(pts[len(pts)-1]).Length() > tolerance*1e-3 {
				pts = append(pts, pt)
			}
		}
		closed := sub.Closed()
		if closed && len(pts) > 1 && pts[0].Sub(pts[len(pts)-1]).Length() <= tolerance*1e-3 {
			pts = pts[:len(pts)-1]
		}
		if len(pts) < 2 {
			continue
		}
		out = appendSimplified(out, pts, closed, tolerance)
	}
	return out
}

// turn returns the angle that a path through a, b and c turns at b.
func turn(a, b, c math32.Vector2) float32 {
	u, v := b.Sub(a), c.Sub(b)
	if u.Length() == 0 || v.Length() == 0 {
		return 0
	}
	return math32.Abs(math32.Atan2(u.X*v.Y-u.Y*v.X, u.Dot(v)))
}

// appendSimplified appends the subpath through the given points (closed if
// closed) simplified within the given tolerance to the given path.
func appendSimplified(out ppath.Path, pts []math32.Vector2, closed bool, tolerance float32) ppath.Path {
	n := len(pts)
	at := func(i int) math32.Vector2 { return pts[((i%n)+n)%n] }
	corner := make([]bool, n)
	for i := range n {
		if !closed && (i == 0 || i == n-1) {
			corner[i] = true
			continue
		}
		corner[i] = turn(at(i-1), at(i), at(i+1)) > simplifyCorner
	}
	start := 0
	if closed { // start at a corner, if there is one
		for i := range n {
			if corner[i] {
				start = i
				break
			}
		}
	}
	// the points from the start around, back to it if closed
	m := n
	if closed {
		m = n + 1
	}
	seq := make([]math32.Vector2, m)
	isCorner := make([]bool, m)
	for k := range m {
		seq[k] = at(start + k)
		isCorner[k] = corner[(start+k)%n]
	}
	smoothLoop := closed && !corner[start] // a loop without corners
	out.MoveTo(seq[0].X, seq[0].Y)
	i0 := 0
	for i := 1; i < m; i++ {
		if !isCorner[i] && i < m-1 {
			continue
		}
		run := seq[i0 : i+1]
		// the tangents at the ends: of the run at a corner, across it otherwise
		t1 := run[1].Sub(run[0]).Normal()
		t2 := run[len(run)-2].Sub(run[len(run)-1]).Normal()
		if smoothLoop && i0 == 0 {
			t1 = seq[1].Sub(seq[m-2]).Normal()
		}
		if smoothLoop && i == m-1 {
			t2 = seq[m-2].Sub(seq[1]).Normal()
		}
		out = fitCubics(out, run, t1, t2, tolerance)
		i0 = i
	}
	if closed {
		out.Close()
	}
	return out
}

// fitCubics appends cubic curves fitted to the given points, from the
// first (the end of the path) to the last, with the given unit tangents at
// them (pointing into the run), within the given tolerance, to the path;
// points on a line make a line.
func fitCubics(out ppath.Path, pts []math32.Vector2, t1, t2 math32.Vector2, tolerance float32) ppath.Path {
	first, last := pts[0], pts[len(pts)-1]
	if len(pts) == 2 || onLine(pts, tolerance) {
		return append(out, ppath.LineTo, last.X, last.Y, ppath.LineTo)
	}
	u := chordParams(pts)
	cp1, cp2 := fitCubic(pts, u, t1, t2)
	maxErr, split := cubicError(pts, u, first, cp1, cp2, last)
	for range 4 { // reparameterize, while it is near
		if maxErr <= tolerance || maxErr > 4*tolerance {
			break
		}
		u = reparameterize(pts, u, first, cp1, cp2, last)
		cp1, cp2 = fitCubic(pts, u, t1, t2)
		maxErr, split = cubicError(pts, u, first, cp1, cp2, last)
	}
	if maxErr <= tolerance {
		return cubeTo(out, cp1, cp2, last)
	}
	// split at the point of the largest error, smooth there
	tc := pts[split-1].Sub(pts[split+1]).Normal()
	out = fitCubics(out, pts[:split+1], t1, tc, tolerance)
	return fitCubics(out, pts[split:], tc.Negate(), t2, tolerance)
}

// onLine returns whether the given points are on the line between the
// first and the last, within the given tolerance.
func onLine(pts []math32.Vector2, tolerance float32) bool {
	a, b := pts[0], pts[len(pts)-1]
	d := b.Sub(a)
	l := d.Length()
	if l == 0 {
		return false
	}
	for _, p := range pts[1 : len(pts)-1] {
		w := p.Sub(a)
		if math32.Abs(d.X*w.Y-d.Y*w.X)/l > tolerance {
			return false
		}
		if t := w.Dot(d) / (l * l); t < 0 || t > 1 {
			return false
		}
	}
	return true
}

// chordParams returns the parameters of the given points along a curve
// through them, by the lengths between them, from 0 to 1.
func chordParams(pts []math32.Vector2) []float32 {
	u := make([]float32, len(pts))
	for i := 1; i < len(pts); i++ {
		u[i] = u[i-1] + pts[i].Sub(pts[i-1]).Length()
	}
	if tot := u[len(u)-1]; tot > 0 {
		for i := range u {
			u[i] /= tot
		}
	}
	return u
}

// bezier returns the point at t of the cubic curve of the given points.
func bezier(p0, p1, p2, p3 math32.Vector2, t float32) math32.Vector2 {
	s := 1 - t
	return p0.MulScalar(s * s * s).Add(p1.MulScalar(3 * s * s * t)).Add(p2.MulScalar(3 * s * t * t)).Add(p3.MulScalar(t * t * t))
}

// fitCubic returns the control points of the cubic curve from the first to
// the last of the given points, with the given tangents there, that fits
// them at the given parameters best, by least squares.
func fitCubic(pts []math32.Vector2, u []float32, t1, t2 math32.Vector2) (math32.Vector2, math32.Vector2) {
	first, last := pts[0], pts[len(pts)-1]
	var c00, c01, c11, x0, x1 float32
	for i, p := range pts {
		t := u[i]
		s := 1 - t
		b1, b2 := 3*s*s*t, 3*s*t*t
		a1, a2 := t1.MulScalar(b1), t2.MulScalar(b2)
		c00 += a1.Dot(a1)
		c01 += a1.Dot(a2)
		c11 += a2.Dot(a2)
		tmp := p.Sub(bezier(first, first, last, last, t))
		x0 += a1.Dot(tmp)
		x1 += a2.Dot(tmp)
	}
	det := c00*c11 - c01*c01
	seg := last.Sub(first).Length()
	alpha1, alpha2 := seg/3, seg/3
	if math32.Abs(det) > 1e-12 {
		alpha1 = (x0*c11 - x1*c01) / det
		alpha2 = (c00*x1 - c01*x0) / det
	}
	if alpha1 < 1e-6*seg || alpha2 < 1e-6*seg { // not a good fit: a third
		alpha1, alpha2 = seg/3, seg/3
	}
	return first.Add(t1.MulScalar(alpha1)), last.Add(t2.MulScalar(alpha2))
}

// cubicError returns the largest distance of the given points from the
// given curve at their parameters, and the index of that point.
func cubicError(pts []math32.Vector2, u []float32, p0, p1, p2, p3 math32.Vector2) (float32, int) {
	maxErr, split := float32(0), len(pts)/2
	for i := 1; i < len(pts)-1; i++ {
		if d := bezier(p0, p1, p2, p3, u[i]).Sub(pts[i]).Length(); d > maxErr {
			maxErr, split = d, i
		}
	}
	return maxErr, split
}

// reparameterize returns the parameters of the given points improved by a
// step of Newton's method, toward those of the nearest points of the curve.
func reparameterize(pts []math32.Vector2, u []float32, p0, p1, p2, p3 math32.Vector2) []float32 {
	nu := make([]float32, len(u))
	for i, p := range pts {
		t := u[i]
		s := 1 - t
		q := bezier(p0, p1, p2, p3, t)
		d1 := p1.Sub(p0).MulScalar(3 * s * s).Add(p2.Sub(p1).MulScalar(6 * s * t)).Add(p3.Sub(p2).MulScalar(3 * t * t))
		d2 := p2.Sub(p1.MulScalar(2)).Add(p0).MulScalar(6 * s).Add(p3.Sub(p2.MulScalar(2)).Add(p1).MulScalar(6 * t))
		diff := q.Sub(p)
		den := d1.Dot(d1) + diff.Dot(d2)
		nu[i] = t
		if den != 0 {
			nu[i] = min(max(t-diff.Dot(d1)/den, 0), 1)
		}
	}
	return nu
}

// simplifyTolerance returns the tolerance of simplifying the given path:
// a small part of its size.
func simplifyTolerance(p ppath.Path, part float32) float32 {
	sz := p.FastBounds().Size()
	return max(part*sz.Length(), 1e-3)
}

// PathSimplify simplifies the selected paths: they are made of as few
// segments as fit them closely, curves fitted between their corners,
// which stay corners, and lines where they are straight.
func (cv *Canvas) PathSimplify() { //types:add
	es := &cv.EditState
	var paths []*svg.Path
	for _, n := range cv.selectedShapes(1) {
		if p, ok := n.(*svg.Path); ok {
			paths = append(paths, p)
		}
	}
	if len(paths) == 0 {
		return
	}
	cv.SVG.UndoSave("Simplify", es.SelectedNamesString())
	for _, p := range paths {
		p.Data = simplifyPath(p.Data, simplifyTolerance(p.Data, 2e-3))
		delete(p.Properties, nodeTypesProperty)
	}
	cv.pathOpDone()
}
