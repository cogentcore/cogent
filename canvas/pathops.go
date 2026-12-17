// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package canvas

import (
	"image"
	"maps"
	"slices"

	"cogentcore.org/core/base/reflectx"
	"cogentcore.org/core/colors"
	"cogentcore.org/core/core"
	"cogentcore.org/core/icons"
	"cogentcore.org/core/paint/ppath"
	"cogentcore.org/core/paint/ppath/intersect"
	"cogentcore.org/core/paint/ppath/stroke"
	"cogentcore.org/core/svg"
	"cogentcore.org/core/tree"
)

// shapesOf returns the shapes (not groups or texts) of the given selected
// items, in their order, those of groups in them.
func shapesOf(sl []svg.Node) []svg.Node {
	var ss []svg.Node
	for _, n := range sl {
		svg.SVGWalkDownNoDefs(n, func(k svg.Node, kb *svg.NodeBase) bool {
			if _, isGroup := k.(*svg.Group); isGroup {
				return tree.Continue
			}
			if svg.NodePath(k) != nil {
				ss = append(ss, k)
			}
			return tree.Break
		})
	}
	return ss
}

// pathIn returns the path of the given shape in the coordinates of the
// given one (of its parent, with its own transform): as it is drawn.
func pathIn(n, base svg.Node) ppath.Path {
	p := svg.NodePath(n).Clone()
	p = p.ReplaceArcs()
	xf := base.AsNodeBase().ParentTransform(true).Inverse().Mul(n.AsNodeBase().ParentTransform(true))
	if !xf.IsIdentity() {
		p = p.Transform(xf)
	}
	return p
}

// selectedShapes returns the shapes of the selection, ordered from the
// bottom up, for the path operations, or nil if there are fewer than min.
func (cv *Canvas) selectedShapes(min int) []svg.Node {
	ss := shapesOf(cv.EditState.SelectedListDepth(cv.SVG, reflectx.Ascending))
	if len(ss) < min {
		return nil
	}
	return ss
}

// replaceWithPath replaces the given shapes with a new path of the given
// data, in the coordinates of the first one, whose place, style and
// transform it gets, and selects it.
func (cv *Canvas) replaceWithPath(ss []svg.Node, data ppath.Path) *svg.Path {
	sv := cv.SVG
	es := &cv.EditState
	base := ss[0].AsNodeBase()
	p := svg.NewPath()
	base.Parent.AsTree().InsertChild(p, base.IndexInParent())
	p.Properties = maps.Clone(base.Properties) // style, transform
	maps.DeleteFunc(p.Properties, func(k string, v any) bool { return k == nodeTypesProperty || inkscapeArcKey(k) })
	p.Class = base.Class
	p.Data = data
	sv.SetSVGName(p)
	for _, n := range ss {
		n.AsTree().Delete()
	}
	es.ResetSelected()
	es.Select(p)
	return p
}

// inkscapeArcKey returns whether the given property is one of those of an
// Inkscape arc, which a path made from another does not keep.
func inkscapeArcKey(k string) bool {
	switch k {
	case "sodipodi:type", "sodipodi:arc-type":
		return true
	}
	return false
}

// pathOpDone updates the views after a path operation.
func (cv *Canvas) pathOpDone() {
	cv.SSVG().Style() // the new paths, with their transforms, for their boxes
	cv.UpdateTree()
	cv.SVG.UpdateSelect()
	cv.SVG.UpdateView()
	cv.ChangeMade()
}

// PathCombine combines the selected shapes into one path, of all of their
// subpaths, with the style of the bottom one, in its place.
func (cv *Canvas) PathCombine() { //types:add
	ss := cv.selectedShapes(2)
	if ss == nil {
		return
	}
	cv.SVG.UndoSave("Combine", cv.EditState.SelectedNamesString())
	var data ppath.Path
	for _, n := range ss {
		data = data.Append(pathIn(n, ss[0]))
	}
	cv.replaceWithPath(ss, data)
	cv.pathOpDone()
}

// PathBreakApart breaks the selected paths apart into a path for each of
// their subpaths, with their style, in their place.
func (cv *Canvas) PathBreakApart() { //types:add
	es := &cv.EditState
	var paths []*svg.Path
	for _, n := range cv.selectedShapes(1) {
		if p, ok := n.(*svg.Path); ok && len(p.Data.Split()) > 1 {
			paths = append(paths, p)
		}
	}
	if len(paths) == 0 {
		return
	}
	sv := cv.SVG
	sv.UndoSave("BreakApart", es.SelectedNamesString())
	es.ResetSelected()
	for _, p := range paths {
		par := p.Parent
		idx := p.IndexInParent()
		for i, sub := range p.Data.Split() {
			np := svg.NewPath()
			par.AsTree().InsertChild(np, idx+i)
			np.Properties = maps.Clone(p.Properties)
			delete(np.Properties, nodeTypesProperty)
			np.Class = p.Class
			np.Data = sub
			sv.SetSVGName(np)
			es.Select(np)
		}
		p.Delete()
	}
	cv.pathOpDone()
}

// PathUnion replaces the selected shapes with the path of their union:
// the area of any of them, with the style of the bottom one.
func (cv *Canvas) PathUnion() { //types:add
	cv.pathBoolean("Union", 1, func(p ppath.Paths, q ppath.Paths) ppath.Path { return intersect.OrPaths(p, q) })
}

// PathDifference replaces the selected shapes with the path of the bottom
// one minus the others: its area outside of theirs.
func (cv *Canvas) PathDifference() { //types:add
	cv.pathBoolean("Difference", 2, func(p ppath.Paths, q ppath.Paths) ppath.Path { return intersect.NotPaths(p, q) })
}

// PathIntersection replaces the selected shapes with the path of their
// intersection: the area of all of them, with the style of the bottom one.
func (cv *Canvas) PathIntersection() { //types:add
	cv.pathBoolean("Intersection", 2, func(p ppath.Paths, q ppath.Paths) ppath.Path { return intersect.AndPaths(p, q) })
}

// PathExclusion replaces the selected shapes with the path of their
// exclusion: the area of an odd number of them (of one of two), with the
// style of the bottom one.
func (cv *Canvas) PathExclusion() { //types:add
	cv.pathBoolean("Exclusion", 2, func(p ppath.Paths, q ppath.Paths) ppath.Path { return intersect.XorPaths(p, q) })
}

// pathBoolean replaces the selected shapes (at least min of them) with the
// path of the given boolean operation of them, from the bottom one up:
// with difference, the bottom one minus all of the others.
func (cv *Canvas) pathBoolean(name string, min int, op func(p ppath.Paths, q ppath.Paths) ppath.Path) {
	ss := cv.selectedShapes(min)
	if ss == nil {
		return
	}
	cv.SVG.UndoSave(name, cv.EditState.SelectedNamesString())
	data := pathIn(ss[0], ss[0])
	curved := hasCurves(data)
	if len(ss) == 1 { // the union of one: its area, settled
		data = intersect.Settle(data, ppath.NonZero)
	}
	for _, n := range ss[1:] {
		q := pathIn(n, ss[0])
		curved = curved || hasCurves(q)
		data = op(data.Split(), q.Split())
	}
	if curved { // curves again, of the lines of their flattening
		data = simplifyPath(data, simplifyTolerance(data, 1e-3))
	}
	cv.replaceWithPath(ss, data)
	cv.pathOpDone()
}

// hasCurves returns whether the given path has curves.
func hasCurves(p ppath.Path) bool {
	for s := p.Scanner(); s.Scan(); {
		switch s.Cmd() {
		case ppath.QuadTo, ppath.CubeTo, ppath.ArcTo:
			return true
		}
	}
	return false
}

// PathReverse reverses the direction of the selected paths, which their
// markers show, and their nodes are in.
func (cv *Canvas) PathReverse() { //types:add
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
	cv.SVG.UndoSave("Reverse", es.SelectedNamesString())
	for _, p := range paths {
		p.Data = p.Data.Reverse()
		if nt, ok := p.Properties[nodeTypesProperty].(string); ok {
			b := []byte(nt)
			slices.Reverse(b)
			p.SetProperty(nodeTypesProperty, string(b))
		}
	}
	cv.pathOpDone()
}

// PathStrokeToPath replaces the strokes of the selected shapes with paths
// of their outlines, filled with their color: a shape with a fill keeps it,
// without a stroke, under the new path.
func (cv *Canvas) PathStrokeToPath() { //types:add
	es := &cv.EditState
	sv := cv.SVG
	var ss []svg.Node
	for _, n := range cv.selectedShapes(1) {
		pc := &n.AsNodeBase().Paint
		if pc.Stroke.Color != nil && pc.Stroke.Width.Dots > 0 {
			ss = append(ss, n)
		}
	}
	if len(ss) == 0 {
		return
	}
	sv.UndoSave("StrokeToPath", es.SelectedNamesString())
	es.ResetSelected()
	for _, n := range ss {
		nb := n.AsNodeBase()
		pc := &nb.Paint
		sp := svg.NodePath(n).Clone()
		curved := hasCurves(sp)
		data := stroke.Stroke(sp.ReplaceArcs(), pc.Stroke.Width.Dots, stroke.CapFromStyle(pc.Stroke.Cap), stroke.JoinFromStyle(pc.Stroke.Join), 0.01)
		if curved {
			data = simplifyPath(data, simplifyTolerance(data, 1e-3))
		}
		p := svg.NewPath()
		nb.Parent.AsTree().InsertChild(p, nb.IndexInParent()+1)
		p.Properties = maps.Clone(nb.Properties)
		maps.DeleteFunc(p.Properties, func(k string, v any) bool { return k == nodeTypesProperty || inkscapeArcKey(k) })
		p.Class = nb.Class
		p.Data = data
		sc := p.Properties["stroke"]
		if sc == nil {
			sc = colors.AsHex(colors.ToUniform(pc.Stroke.Color))
		}
		p.SetProperty("fill", sc)
		if op, ok := p.Properties["stroke-opacity"]; ok {
			p.SetProperty("fill-opacity", op)
		} else {
			delete(p.Properties, "fill-opacity")
		}
		p.SetProperty("fill-rule", "nonzero")
		p.SetProperty("stroke", "none")
		for _, k := range []string{"stroke-width", "stroke-opacity", "stroke-dasharray", "marker-start", "marker-mid", "marker-end"} {
			delete(p.Properties, k)
		}
		sv.SetSVGName(p)
		if pc.Fill.Color != nil && pc.Fill.Opacity > 0 { // its fill stays, under it
			n.AsTree().SetProperty("stroke", "none")
			es.Select(n)
		} else {
			n.AsTree().Delete()
		}
		es.Select(p)
	}
	cv.pathOpDone()
}

// makePathMenu adds the path operations to the given menu.
func (cv *Canvas) makePathMenu(m *core.Scene, _ image.Point) {
	core.NewFuncButton(m).SetFunc(cv.PathUnion).SetText("Union").SetIcon(icons.Add).
		SetTooltip("Replace the selected shapes with their union: the area of any of them, in the style of the bottom one")
	core.NewFuncButton(m).SetFunc(cv.PathDifference).SetText("Difference").SetIcon(icons.Remove).
		SetTooltip("Replace the selected shapes with the bottom one minus the others")
	core.NewFuncButton(m).SetFunc(cv.PathIntersection).SetText("Intersection").SetIcon(icons.JoinInner).
		SetTooltip("Replace the selected shapes with their intersection: the area of all of them")
	core.NewFuncButton(m).SetFunc(cv.PathExclusion).SetText("Exclusion").SetIcon(icons.Join).
		SetTooltip("Replace the selected shapes with their exclusion: the area of one of two of them (an odd number)")
	core.NewSeparator(m)
	core.NewFuncButton(m).SetFunc(cv.PathCombine).SetText("Combine").SetIcon(icons.Merge).
		SetTooltip("Combine the selected shapes into one path, of all of their subpaths, in the style of the bottom one")
	core.NewFuncButton(m).SetFunc(cv.PathBreakApart).SetText("Break apart").SetIcon(icons.ArrowSplit).
		SetTooltip("Break the selected paths apart into a path for each of their subpaths")
	core.NewSeparator(m)
	core.NewFuncButton(m).SetFunc(cv.PathReverse).SetText("Reverse").SetIcon(icons.SwapHoriz).
		SetTooltip("Reverse the direction of the selected paths, which their markers show")
	core.NewFuncButton(m).SetFunc(cv.PathSimplify).SetText("Simplify").SetIcon(icons.Gesture).
		SetTooltip("Simplify the selected paths: as few segments as fit them closely, curves between their corners")
	core.NewFuncButton(m).SetFunc(cv.PathStrokeToPath).SetText("Stroke to path").SetIcon(icons.StrokeFull).
		SetTooltip("Replace the strokes of the selected shapes with paths of their outlines, filled with their color")
}
