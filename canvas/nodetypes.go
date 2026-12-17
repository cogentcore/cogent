// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package canvas

import (
	"cogentcore.org/core/math32"
	"cogentcore.org/core/svg"
)

// NodeTypes are the types of the nodes of a path, which constrain the
// handles of their curves when they are moved, as Inkscape has them (in
// the sodipodi:nodetypes attribute of a path, one letter for each command
// of its data).
type NodeTypes byte

const (
	// NodeCusp is a corner: its handles move apart.
	NodeCusp NodeTypes = 'c'

	// NodeSmooth is smooth: its handles stay on a line through it, on
	// either side of it, each of its own length.
	NodeSmooth NodeTypes = 's'

	// NodeSymmetric is smooth, with handles of the same length.
	NodeSymmetric NodeTypes = 'z'
)

// nodeTypesProperty is the property of a path with the types of its
// nodes, as Inkscape has it.
const nodeTypesProperty = "sodipodi:nodetypes"

// pathNodeTypes returns the types of the given nodes of the given path:
// those of its nodetypes property if it has one for each of them, and
// otherwise as its handles are (see [inferNodeType]), which then replace
// those of its property if it has one, so that it is never stale.
func pathNodeTypes(p *svg.Path, pns []*PathNode) []NodeTypes {
	ts := make([]NodeTypes, len(pns))
	prop, has := p.Properties[nodeTypesProperty].(string)
	if has && len(prop) == len(pns) {
		for i := range ts {
			switch NodeTypes(prop[i]) {
			case NodeSmooth, NodeSymmetric, 'a': // (auto-smooth is smooth)
				ts[i] = NodeTypes(prop[i])
				if ts[i] == 'a' {
					ts[i] = NodeSmooth
				}
			default:
				ts[i] = NodeCusp
			}
		}
		return ts
	}
	for i := range ts {
		ts[i] = inferNodeType(pns, i)
	}
	if has {
		setPathNodeTypes(p, ts)
	}
	return ts
}

// setPathNodeTypes sets the nodetypes property of the given path to the
// given types.
func setPathNodeTypes(p *svg.Path, ts []NodeTypes) {
	b := make([]byte, len(ts))
	for i, t := range ts {
		b[i] = byte(t)
	}
	p.SetProperty(nodeTypesProperty, string(b))
}

// nodeHandles returns the handles of the node at index i of the given
// nodes, in the coordinates of the path: the one before it (the second
// control point of the curve to it) and the one after it (the first of the
// curve from it), each with the node of the curve it is a control point
// of, whether it has it, and the node itself. A node that closes its
// subpath on its start (the same node) has the handles of the start.
func nodeHandles(pns []*PathNode, i int) (in, out handleRef, pt math32.Vector2) {
	if st := closingStart(pns, i); st >= 0 {
		i = st
	}
	pn := pns[i]
	pt = pn.End
	inNode := i
	if pn.Cmd == SpMoveTo {
		inNode = closingNode(pns, i)
	}
	if inNode >= 0 && pns[inNode].Cmd == SpCubeTo {
		in = handleRef{node: inNode, typ: SpCube2, ok: true, pos: pns[inNode].Cp2}
	}
	if i+1 < len(pns) && pns[i+1].Cmd == SpCubeTo {
		out = handleRef{node: i + 1, typ: SpCube1, ok: true, pos: pns[i+1].Cp1}
	}
	return
}

// handleRef refers to a handle of a node: a control point of a curve.
type handleRef struct {
	// node is the index of the node of the curve, whose control point it is.
	node int

	// typ is which control point of the curve it is: SpCube1 or SpCube2.
	typ Sprites

	// ok is whether there is such a handle.
	ok bool

	// pos is where it is, in the coordinates of the path.
	pos math32.Vector2
}

// handleOwner returns the index of the node that the given handle (a
// control point of the curve of the node at index i) is a handle of: the
// start of the curve for its first control point, and its end for its
// second; a node that closes its subpath on its start is the start.
func handleOwner(pns []*PathNode, i int, typ Sprites) int {
	o := i
	if typ == SpCube1 {
		o = i - 1
	}
	if st := closingStart(pns, o); st >= 0 {
		o = st
	}
	return o
}

// lineNeighbor returns the other end of the line on the given side (out
// or not) of the node at index i, and whether the segment there is a line
// (or the close of its subpath, which is one).
func lineNeighbor(pns []*PathNode, i int, out bool) (math32.Vector2, bool) {
	if st := closingStart(pns, i); st >= 0 {
		i = st
	}
	if out {
		if i+1 < len(pns) {
			switch pns[i+1].Cmd {
			case SpLineTo:
				return pns[i+1].End, true
			case SpClose:
				return pns[i+1].End, pns[i+1].End != pns[i].End
			}
		}
		return math32.Vector2{}, false
	}
	pn := pns[i]
	if pn.Cmd == SpLineTo {
		return pn.Start, true
	}
	if pn.Cmd == SpMoveTo { // the close of its subpath
		if j := closingNode(pns, i); j >= 0 && pns[j].Cmd == SpLineTo {
			return pns[j].Start, true
		}
		for j := i + 1; j < len(pns) && pns[j].Cmd != SpMoveTo; j++ {
			if pns[j].Cmd == SpClose && closingNode(pns, i) < 0 {
				return pns[j].Start, pns[j].Start != pn.End
			}
		}
	}
	return math32.Vector2{}, false
}

// inferNodeType returns the type of the node at index i as its handles
// are: smooth if they are on a line through it, on either side of it,
// symmetric if they are also of the same length, and a cusp otherwise;
// with a handle on one side and a line on the other, smooth if the handle
// continues the line.
func inferNodeType(pns []*PathNode, i int) NodeTypes {
	pn := pns[i]
	if pn.Cmd == SpClose {
		return NodeCusp
	}
	in, out, pt := nodeHandles(pns, i)
	din, dout := in.pos.Sub(pt), out.pos.Sub(pt)
	collinear := func(a, b math32.Vector2) bool { // opposite directions
		la, lb := a.Length(), b.Length()
		if la == 0 || lb == 0 {
			return false
		}
		return a.Dot(b)/(la*lb) < -0.9998 // within about 1°
	}
	switch {
	case in.ok && out.ok:
		if !collinear(din, dout) {
			return NodeCusp
		}
		if math32.Abs(din.Length()-dout.Length()) <= 0.01*max(din.Length(), dout.Length()) {
			return NodeSymmetric
		}
		return NodeSmooth
	case in.ok:
		if q, ok := lineNeighbor(pns, i, true); ok && collinear(din, q.Sub(pt)) {
			return NodeSmooth
		}
	case out.ok:
		if q, ok := lineNeighbor(pns, i, false); ok && collinear(dout, q.Sub(pt)) {
			return NodeSmooth
		}
	}
	return NodeCusp
}

// setHandle sets the position of the given handle in the data of the given
// path, in its coordinates.
func setHandle(p *svg.Path, pns []*PathNode, h handleRef, pos math32.Vector2) {
	idx := pns[h.node].Index
	if h.typ == SpCube1 {
		p.Data[idx+1], p.Data[idx+2] = pos.X, pos.Y
	} else {
		p.Data[idx+3], p.Data[idx+4] = pos.X, pos.Y
	}
}

// handlePos returns the position of the given handle in the data of the
// given path, as it is now, in its coordinates.
func handlePos(p *svg.Path, pns []*PathNode, h handleRef) math32.Vector2 {
	idx := pns[h.node].Index
	if h.typ == SpCube1 {
		return math32.Vec2(p.Data[idx+1], p.Data[idx+2])
	}
	return math32.Vec2(p.Data[idx+3], p.Data[idx+4])
}

// alignOppositeHandle moves the handle opposite the given handle (a control
// point of the curve of the node at index i), which was moved, to keep a
// smooth or symmetric node smooth: on the other side of the node, at its
// own length, or at that of the moved one for a symmetric node; with a
// line on the other side, the moved handle stays on its line. It returns
// the handle that it moved, if it moved one.
func (sv *SVG) alignOppositeHandle(i int, typ Sprites) (handleRef, bool) {
	es := sv.EditState()
	p := es.ActivePath
	pns := es.PathNodesOrig
	if typ != SpCube1 && typ != SpCube2 {
		return handleRef{}, false
	}
	o := handleOwner(pns, i, typ)
	if o < 0 || o >= len(es.NodeTypes) {
		return handleRef{}, false
	}
	t := es.NodeTypes[o]
	if t != NodeSmooth && t != NodeSymmetric {
		return handleRef{}, false
	}
	in, out, pt := nodeHandles(pns, o)
	moved, opp := in, out
	if typ == SpCube1 {
		moved, opp = out, in
	}
	d := handlePos(p, pns, moved).Sub(pt)
	l := d.Length()
	if l == 0 {
		return handleRef{}, false
	}
	if !opp.ok { // a line there: the handle continues it
		if q, ok := lineNeighbor(pns, o, typ == SpCube2); ok {
			u := pt.Sub(q).Normal()
			setHandle(p, pns, moved, pt.Add(u.MulScalar(max(d.Dot(u), 0))))
		}
		return handleRef{}, false
	}
	ol := opp.pos.Sub(pt).Length()
	if t == NodeSymmetric {
		ol = l
	}
	opp.pos = pt.Sub(d.MulScalar(ol / l))
	setHandle(p, pns, opp, opp.pos)
	return opp, true
}

// smoothNode makes the handles of the node at index i of the active path
// those of a node of the given type: smooth handles are put on a line
// through it, halfway between their directions, at their own lengths
// (symmetric: at their average length); one with a line on the other side
// continues the line.
func (sv *SVG) smoothNode(i int, t NodeTypes) {
	es := sv.EditState()
	p := es.ActivePath
	pns := es.PathNodes
	in, out, pt := nodeHandles(pns, i)
	din, dout := in.pos.Sub(pt), out.pos.Sub(pt)
	switch {
	case in.ok && out.ok:
		u := dout.Normal().Sub(din.Normal())
		if u.Length() == 0 {
			u = dout
		}
		if u.Length() == 0 {
			return
		}
		u = u.Normal()
		lin, lout := din.Length(), dout.Length()
		if t == NodeSymmetric {
			lin = 0.5 * (lin + lout)
			lout = lin
		}
		setHandle(p, pns, in, pt.Sub(u.MulScalar(lin)))
		setHandle(p, pns, out, pt.Add(u.MulScalar(lout)))
	case in.ok:
		if q, ok := lineNeighbor(pns, i, true); ok {
			setHandle(p, pns, in, pt.Add(pt.Sub(q).Normal().MulScalar(din.Length())))
		}
	case out.ok:
		if q, ok := lineNeighbor(pns, i, false); ok {
			setHandle(p, pns, out, pt.Add(pt.Sub(q).Normal().MulScalar(dout.Length())))
		}
	}
}

// NodeCusp makes the selected nodes corners, whose handles move apart.
func (cv *Canvas) NodeCusp() { //types:add
	cv.setNodeTypes(NodeCusp)
}

// NodeSmooth makes the selected nodes smooth: their handles are put on a
// line through them, and kept there when they are moved.
func (cv *Canvas) NodeSmooth() { //types:add
	cv.setNodeTypes(NodeSmooth)
}

// NodeSymmetric makes the selected nodes smooth, with handles of the same
// length, kept so when they are moved.
func (cv *Canvas) NodeSymmetric() { //types:add
	cv.setNodeTypes(NodeSymmetric)
}

// setNodeTypes sets the types of the selected nodes of the active path to
// the given one, and makes their handles those of that type.
func (cv *Canvas) setNodeTypes(t NodeTypes) {
	es := &cv.EditState
	sv := cv.SVG
	sls := es.NodeSelectedList()
	if es.ActivePath == nil || len(sls) == 0 {
		return
	}
	sv.UndoSave("NodeType", string(rune(t)))
	p := es.ActivePath
	pns := sv.PathNodes(p)
	es.PathNodes = pns
	ts := pathNodeTypes(p, pns)
	for _, i := range sls {
		ts[i] = t
		if j := closingNode(pns, i); j >= 0 { // the same node
			ts[j] = t
		}
		if t != NodeCusp {
			sv.smoothNode(i, t)
		}
	}
	setPathNodeTypes(p, ts)
	cv.ChangeMade()
	sv.UpdateView()
}
