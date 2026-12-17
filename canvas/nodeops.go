// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package canvas

import (
	"image"
	"slices"

	"cogentcore.org/core/math32"
	"cogentcore.org/core/paint/ppath"
	"cogentcore.org/core/svg"
)

// nodeBoxPress handles a press with the node tool off the nodes of the
// active path: a drag from it selects the nodes in its box (with Control
// or Meta, in addition to those selected), and a click without a drag
// off the path ends its editing (see [SVG.nodeBoxRelease]).
func (sv *SVG) nodeBoxPress(pos image.Point, extend bool) {
	es := sv.EditState()
	es.DragStartPos = pos
	es.nodeBox = true
	es.BoxExtend = extend
}

// nodeBoxRelease handles a release with the node tool after a press off
// the nodes of the active path, without a drag: on the path, it unselects
// its nodes, and off it, it ends its editing.
func (sv *SVG) nodeBoxRelease(pos image.Point) {
	es := sv.EditState()
	es.nodeBox = false
	es.ResetSelectedNodes()
	if p := es.ActivePath; p != nil && svg.ContainsPoint(p, math32.FromPoint(pos), SelectTolerance) {
		sv.UpdateView()
		return
	}
	es.ResetSelected()
	sv.RemoveNodeSprites()
	sv.UpdateSelect()
}

// segPoint returns the point at t (0 at its start, 1 at its end) of the
// segment of the given node (the command that ends at it), in the
// coordinates of its path.
func segPoint(pn *PathNode, t float32) math32.Vector2 {
	lerp := func(a, b math32.Vector2, t float32) math32.Vector2 { return a.Add(b.Sub(a).MulScalar(t)) }
	switch pn.Cmd {
	case SpCubeTo:
		a, b, c := lerp(pn.Start, pn.Cp1, t), lerp(pn.Cp1, pn.Cp2, t), lerp(pn.Cp2, pn.End, t)
		d, e := lerp(a, b, t), lerp(b, c, t)
		return lerp(d, e, t)
	case SpQuadTo:
		return lerp(lerp(pn.Start, pn.Cp1, t), lerp(pn.Cp1, pn.End, t), t)
	case SpArcTo:
		ctr, rx, ry, t0, t1 := pn.Arc.center()
		return ppath.EllipsePos(rx, ry, pn.Arc.Phi, ctr.X, ctr.Y, t0+t*(t1-t0))
	}
	return lerp(pn.Start, pn.End, t)
}

// splitSegment returns the commands of the segment of the given node split
// in two at t (0 at its start, 1 at its end), of the same shape: two
// lines, curves or arcs.
func splitSegment(pn *PathNode, t float32) ppath.Path {
	lerp := func(a, b math32.Vector2) math32.Vector2 { return a.Add(b.Sub(a).MulScalar(t)) }
	m := segPoint(pn, t)
	p := ppath.Path{}
	switch pn.Cmd {
	case SpCubeTo: // de Casteljau
		a, b, c := lerp(pn.Start, pn.Cp1), lerp(pn.Cp1, pn.Cp2), lerp(pn.Cp2, pn.End)
		d, e := lerp(a, b), lerp(b, c)
		p = cubeTo(p, a, d, m)
		p = cubeTo(p, e, c, pn.End)
	case SpQuadTo:
		a, b := lerp(pn.Start, pn.Cp1), lerp(pn.Cp1, pn.End)
		p = append(p, ppath.QuadTo, a.X, a.Y, m.X, m.Y, ppath.QuadTo)
		p = append(p, ppath.QuadTo, b.X, b.Y, pn.End.X, pn.End.Y, ppath.QuadTo)
	case SpArcTo:
		_, rx, ry, t0, t1 := pn.Arc.center()
		h1 := pn.Arc
		h1.Rx, h1.Ry, h1.End = rx, ry, m
		h1.Large = ppath.ArcSize(math32.Abs(t*(t1-t0)) > math32.Pi)
		h2 := h1
		h2.Start, h2.End = m, pn.Arc.End
		h2.Large = ppath.ArcSize(math32.Abs((1-t)*(t1-t0)) > math32.Pi)
		p = h2.appendTo(h1.appendTo(p))
	default: // a line, or the line of a close
		p = append(p, ppath.LineTo, m.X, m.Y, ppath.LineTo)
		if pn.Cmd == SpClose {
			p.Close()
		} else {
			p = append(p, ppath.LineTo, pn.End.X, pn.End.Y, ppath.LineTo)
		}
	}
	return p
}

// segmentAt returns the index of the node of the segment of the active
// path at the given point of the scene, within the given distance, and
// where on it (0 at its start, 1 at its end), or -1.
func (sv *SVG) segmentAt(pt math32.Vector2, dist float32) (int, float32) {
	es := sv.EditState()
	if es.ActivePath == nil {
		return -1, 0
	}
	xf := es.ActivePath.ParentTransform(true)
	best, bi, bt := dist, -1, float32(0)
	for i, pn := range es.PathNodes {
		if pn.Cmd == SpMoveTo || (pn.Cmd == SpClose && pn.Start == pn.End) {
			continue
		}
		const n = 100
		for k := 1; k < n; k++ {
			t := float32(k) / n
			if d := xf.MulPoint(segPoint(pn, t)).DistanceTo(pt); d <= best {
				best, bi, bt = d, i, t
			}
		}
	}
	if bi < 0 {
		return -1, 0
	}
	pn := es.PathNodes[bi] // refined on either side
	lo, hi := max(bt-0.01, 0), min(bt+0.01, 1)
	for range 20 {
		a, b := lo+(hi-lo)/3, hi-(hi-lo)/3
		if xf.MulPoint(segPoint(pn, a)).DistanceTo(pt) < xf.MulPoint(segPoint(pn, b)).DistanceTo(pt) {
			hi = b
		} else {
			lo = a
		}
	}
	return bi, 0.5 * (lo + hi)
}

// NodeAddAt adds a node to the active path where its segment at the given
// point of the scene is, splitting it in two of the same shape, and selects
// it; it returns whether there was a segment there.
func (sv *SVG) NodeAddAt(pos image.Point) bool {
	es := sv.EditState()
	i, t := sv.segmentAt(math32.FromPoint(pos), sv.gradHandleRadius()+2)
	if i < 0 {
		return false
	}
	sv.UndoSave("NodeAdd", "")
	p := es.ActivePath
	pn := es.PathNodes[i]
	sp := splitSegment(pn, t)
	p.Data = slices.Replace(p.Data, pn.Index, pn.EndIndex(), sp...)
	es.ResetSelectedNodes()
	es.SelectNode(i) // the first half ends at the new node
	sv.Canvas.ChangeMade()
	sv.UpdateView()
	return true
}

// NodeToLine makes the segments to the selected nodes lines.
func (cv *Canvas) NodeToLine() { //types:add
	cv.NodeReplace(SpLineTo)
}

// selectNodesInBox selects the nodes of the active path within the given
// box of the scene, in addition to those selected if extend.
func (sv *SVG) selectNodesInBox(bbox math32.Box2, extend bool) {
	es := sv.EditState()
	if !extend {
		es.ResetSelectedNodes()
	}
	for i, pn := range es.PathNodes {
		if pn.Cmd == SpClose || closingStart(es.PathNodes, i) >= 0 {
			continue
		}
		if bbox.ContainsPoint(pn.TEnd) {
			es.SelectNode(i)
		}
	}
}

////////  Join

// subpathEnd is an end of an open subpath of a path.
type subpathEnd struct {
	// sub is the index of the subpath, in the order of [ppath.Path.Split].
	sub int

	// start is whether it is its start, and otherwise its end.
	start bool
}

// subpathEndOf returns the end of an open subpath that the node at index i
// of the given nodes is, if it is one.
func subpathEndOf(pns []*PathNode, i int) (subpathEnd, bool) {
	sub := -1
	start := 0
	for j := 0; j <= i; j++ {
		if pns[j].Cmd == SpMoveTo {
			sub++
			start = j
		}
	}
	if sub < 0 {
		return subpathEnd{}, false
	}
	end := start
	for end+1 < len(pns) && pns[end+1].Cmd != SpMoveTo {
		end++
	}
	if pns[end].Cmd == SpClose || end == start { // closed, or a lone move
		return subpathEnd{}, false
	}
	switch i {
	case start:
		return subpathEnd{sub: sub, start: true}, true
	case end:
		return subpathEnd{sub: sub}, true
	}
	return subpathEnd{}, false
}

// moveFirst moves the start of the given subpath by d, with the first
// control point of its first segment.
func moveFirst(p ppath.Path, d math32.Vector2) {
	p[1] += d.X
	p[2] += d.Y
	if len(p) > 4 && (p[4] == ppath.CubeTo || p[4] == ppath.QuadTo) {
		p[5] += d.X
		p[6] += d.Y
	}
}

// moveLast moves the end of the given subpath by d, with the last control
// point of its last segment.
func moveLast(p ppath.Path, d math32.Vector2) {
	n := len(p)
	p[n-3] += d.X
	p[n-2] += d.Y
	if (p[n-1] == ppath.CubeTo || p[n-1] == ppath.QuadTo) && n >= 8 {
		p[n-5] += d.X
		p[n-4] += d.Y
	}
}

// JoinNodes joins the two selected ends of open subpaths of the active
// path into one node, halfway between them: the ends of one subpath close
// it, and those of two make them one.
func (cv *Canvas) JoinNodes() { //types:add
	cv.joinNodes(false)
}

// JoinWithSegment joins the two selected ends of open subpaths of the
// active path with a line: the ends of one subpath close it, and those of
// two make them one.
func (cv *Canvas) JoinWithSegment() { //types:add
	cv.joinNodes(true)
}

// canJoinNodes returns whether the two selected nodes of the active path
// are the ends of open subpaths, which can be joined, and which ends.
func (es *EditState) canJoinNodes() (a, b subpathEnd, ok bool) {
	sls := es.NodeSelectedList()
	if es.ActivePath == nil || len(sls) != 2 {
		return
	}
	a, oka := subpathEndOf(es.PathNodes, sls[0])
	b, okb := subpathEndOf(es.PathNodes, sls[1])
	return a, b, oka && okb
}

// joinNodes joins the two selected ends of open subpaths of the active
// path, with a line if segment, and otherwise into one node halfway
// between them, which it selects.
func (cv *Canvas) joinNodes(segment bool) {
	es := &cv.EditState
	sv := cv.SVG
	a, b, ok := es.canJoinNodes()
	if !ok {
		return
	}
	sv.UndoSave("JoinNodes", "")
	p := es.ActivePath
	subs := p.Data.Split()
	var mid math32.Vector2
	if a.sub == b.sub { // its ends: closed
		s := subs[a.sub]
		if !segment {
			st, en := s.StartPos(), s.Pos()
			mid = st.Add(en).MulScalar(0.5)
			moveFirst(s, mid.Sub(st))
			moveLast(s, mid.Sub(en))
		}
		s.Close()
		subs[a.sub] = s
	} else {
		sa, sb := subs[a.sub], subs[b.sub]
		if a.start { // a ends it, b starts the other
			sa = sa.Reverse()
		}
		if !b.start {
			sb = sb.Reverse()
		}
		if segment { // (not merged with a line before it, as LineTo does)
			st := sb.StartPos()
			sa = append(sa, ppath.LineTo, st.X, st.Y, ppath.LineTo)
		} else {
			ea, sbp := sa.Pos(), sb.StartPos()
			mid = ea.Add(sbp).MulScalar(0.5)
			moveLast(sa, mid.Sub(ea))
			moveFirst(sb, mid.Sub(sbp))
		}
		joined := append(sa, sb[ppath.CmdLen(ppath.MoveTo):]...)
		first, second := min(a.sub, b.sub), max(a.sub, b.sub)
		subs[first] = joined
		subs = slices.Delete(subs, second, second+1)
	}
	p.Data = ppath.Path{}.Append(subs...)
	es.ResetSelectedNodes()
	pns := sv.PathNodes(p)
	es.PathNodes = pns
	if !segment {
		for i, pn := range pns {
			if pn.Cmd != SpClose && closingStart(pns, i) < 0 && pn.End.Sub(mid).Length() < 1e-3 {
				es.SelectNode(i)
				break
			}
		}
	}
	cv.ChangeMade()
	sv.UpdateView()
}

// joinEnabled returns whether the selected nodes can be joined.
func (cv *Canvas) joinEnabled() bool {
	_, _, ok := cv.EditState.canJoinNodes()
	return ok
}
