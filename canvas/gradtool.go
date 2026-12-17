// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package canvas

import (
	"fmt"
	"html"
	"image"
	"image/color"
	"slices"

	"cogentcore.org/core/base/reflectx"
	"cogentcore.org/core/colors"
	"cogentcore.org/core/colors/gradient"
	"cogentcore.org/core/core"
	"cogentcore.org/core/events"
	"cogentcore.org/core/events/key"
	"cogentcore.org/core/math32"
	"cogentcore.org/core/paint"
	"cogentcore.org/core/svg"
)

// GradHandles are the handles of a gradient that the gradient tool shows on
// an item, which move its geometry or its stops.
type GradHandles int32 //enums:enum -trim-prefix Grad -transform lower

const (
	// GradStart is the start of the axis of a linear gradient,
	// where its first stop is.
	GradStart GradHandles = iota

	// GradEnd is the end of the axis of a linear gradient,
	// where its last stop is.
	GradEnd

	// GradCenter is the center of a radial gradient, where its first stop
	// is. Dragging it moves the whole gradient, and with Shift only its focus.
	GradCenter

	// GradRadiusX is the end of the horizontal radius of a radial gradient,
	// where its last stop is.
	GradRadiusX

	// GradRadiusY is the end of the vertical radius of a radial gradient.
	GradRadiusY

	// GradFocal is the focus of a radial gradient, when it is not its center.
	GradFocal

	// GradStop is a stop between the ends of a gradient.
	GradStop
)

// gradEdit is a gradient of an item that the gradient tool edits: the
// gradient of its own of the fill or the stroke of an item.
type gradEdit struct {

	// node is the item.
	node svg.Node

	// prop is the property of the item with the gradient: fill or stroke.
	prop string

	// gr is the gradient of the item.
	gr *svg.Gradient

	// xf transforms the points of the gradient to the scene: the transform
	// of the item and of the gradient.
	xf math32.Matrix2
}

// gradHandle is a handle of a gradient of an item.
type gradHandle struct {

	// ge is the gradient of the handle.
	ge *gradEdit

	// kind is the kind of handle.
	kind GradHandles

	// stop is the index of the stop that the handle is on,
	// or -1 if none (the vertical radius and the focus).
	stop int

	// pos is the position of the handle in the scene.
	pos math32.Vector2
}

// gradStopSel is the stop of a gradient that the gradient tool selected,
// whose color the Paint panel edits.
type gradStopSel struct {

	// node is the item with the gradient.
	node svg.Node

	// prop is the property of the item with the gradient: fill or stroke.
	prop string

	// index is the index of the stop.
	index int
}

// gradDrag is a drag of the gradient tool.
type gradDrag struct {

	// handle is the handle dragged, if one is.
	handle *gradHandle

	// node is the item that a new gradient is drawn across, if not a handle.
	node svg.Node

	// prop is the property that a new gradient is drawn for.
	prop string

	// start is where the drag started.
	start image.Point

	// moved is whether the drag moved anything (and saved an undo state).
	moved bool

	// center and focal are the center and focus of a radial gradient when
	// its center started to be dragged.
	center, focal math32.Vector2
}

// gradPropName is the name of the gradient of a property for the status bar.
func gradPropName(prop string, n svg.Node) string {
	return fmt.Sprintf("the %s gradient of <b>%s</b>", prop, html.EscapeString(n.AsTree().Name))
}

// gradOf returns the gradient of the given property (fill or stroke) of
// the given item, or nil if it has none.
func (sv *SVG) gradOf(n svg.Node, prop string) *gradEdit {
	nm := svg.NodePropURL(n, prop)
	if nm == "" {
		return nil
	}
	gr := sv.SVG.GradientByName(n, nm)
	if gr == nil || gr.Grad == nil {
		return nil
	}
	ge := &gradEdit{node: n, prop: prop, gr: gr}
	sv.gradTransform(ge)
	return ge
}

// gradTransform sets the transform of the given gradient to the scene.
func (sv *SVG) gradTransform(ge *gradEdit) {
	gb := ge.gr.Grad.AsBase()
	xf := ge.node.AsNodeBase().ParentTransform(true)
	if gb.Units == gradient.ObjectBoundingBox {
		xf = xf.Mul(sv.gradBoxTransform(ge.node))
	}
	ge.xf = xf.Mul(gb.Transform)
}

// gradBoxTransform returns the transform from the bounding box units of
// a gradient to the coordinates of the given item.
func (sv *SVG) gradBoxTransform(n svg.Node) math32.Matrix2 {
	lbb := n.LocalBBox(sv.SVG)
	sz := lbb.Size()
	return math32.Translate2D(lbb.Min.X, lbb.Min.Y).Scale(sz.X, sz.Y)
}

// gradEdits returns the gradients of the selected items (the items within
// selected groups), whose handles the gradient tool shows.
func (sv *SVG) gradEdits() []*gradEdit {
	es := sv.EditState()
	var ges []*gradEdit
	for _, sn := range es.SelectedList(reflectx.Ascending) {
		setPropsNode(sn, func(n svg.Node) {
			for _, prop := range []string{"fill", "stroke"} {
				if ge := sv.gradOf(n, prop); ge != nil {
					ges = append(ges, ge)
				}
			}
		})
	}
	return ges
}

// gradStops returns the stops of the given gradient.
func gradStops(ge *gradEdit) []gradient.Stop {
	return ge.gr.Grad.AsBase().Stops
}

// gradAxes returns the lines of the given gradient in the scene, along
// which its stops are: the axis of a linear gradient, and the horizontal
// and vertical radii of a radial one.
func gradAxes(ge *gradEdit) [][2]math32.Vector2 {
	switch g := ge.gr.Grad.(type) {
	case *gradient.Linear:
		return [][2]math32.Vector2{{ge.xf.MulPoint(g.Start), ge.xf.MulPoint(g.End)}}
	case *gradient.Radial:
		c := ge.xf.MulPoint(g.Center)
		rx := ge.xf.MulPoint(g.Center.Add(math32.Vec2(g.Radius.X, 0)))
		ry := ge.xf.MulPoint(g.Center.Add(math32.Vec2(0, g.Radius.Y)))
		return [][2]math32.Vector2{{c, rx}, {c, ry}}
	}
	return nil
}

// gradHandles returns the handles of the given gradient, the stops last.
func gradHandles(ge *gradEdit) []*gradHandle {
	stops := gradStops(ge)
	first, last := -1, -1
	if n := len(stops); n > 0 {
		first, last = 0, n-1
	}
	var hs []*gradHandle
	add := func(kind GradHandles, stop int, pos math32.Vector2) {
		hs = append(hs, &gradHandle{ge: ge, kind: kind, stop: stop, pos: pos})
	}
	axes := gradAxes(ge)
	switch g := ge.gr.Grad.(type) {
	case *gradient.Linear:
		add(GradStart, first, axes[0][0])
		add(GradEnd, last, axes[0][1])
	case *gradient.Radial:
		add(GradCenter, first, axes[0][0])
		add(GradRadiusX, last, axes[0][1])
		add(GradRadiusY, -1, axes[1][1])
		if g.Focal != g.Center {
			add(GradFocal, -1, ge.xf.MulPoint(g.Focal))
		}
	default:
		return nil
	}
	a := axes[0]
	for i, st := range stops {
		if (i == first && st.Pos <= 0) || (i == last && st.Pos >= 1) {
			continue // at an end, whose handle it is
		}
		add(GradStop, i, a[0].Lerp(a[1], st.Pos))
	}
	return hs
}

// gradHandleRadius returns the distance from a handle within which a
// point is on it, in the scene.
func (sv *SVG) gradHandleRadius() float32 {
	bb, _ := sv.HandleSpriteSize(1, image.Point{})
	return 0.5*float32(bb.Dx()) + 1
}

// gradHandleAt returns the handle of the gradients of the selection at the
// given point of the scene, or nil if none. The ends of the gradients come
// before their stops, and later items before earlier ones.
func (sv *SVG) gradHandleAt(pt math32.Vector2) *gradHandle {
	r := sv.gradHandleRadius()
	ges := sv.gradEdits()
	var hs []*gradHandle
	for i := len(ges) - 1; i >= 0; i-- {
		hs = append(hs, gradHandles(ges[i])...)
	}
	slices.SortStableFunc(hs, func(a, b *gradHandle) int {
		return min(int(a.kind), int(GradStop)) - min(int(b.kind), int(GradStop))
	})
	for _, h := range hs {
		if h.pos.DistanceTo(pt) <= r {
			return h
		}
	}
	return nil
}

// gradAxisAt returns the gradient of the selection with an axis on which
// the given point of the scene is, and the position of the point along
// it (0 at its start, 1 at its end), or nil if none.
func (sv *SVG) gradAxisAt(pt math32.Vector2) (*gradEdit, float32) {
	r := sv.gradHandleRadius()
	ges := sv.gradEdits()
	for i := len(ges) - 1; i >= 0; i-- {
		for _, a := range gradAxes(ges[i]) {
			t := axisPos(a, pt)
			if t <= 0 || t >= 1 {
				continue
			}
			if a[0].Lerp(a[1], t).DistanceTo(pt) <= r {
				return ges[i], t
			}
		}
	}
	return nil, 0
}

// axisPos returns the position of the projection of the given point on
// the given line, 0 at its start and 1 at its end.
func axisPos(a [2]math32.Vector2, pt math32.Vector2) float32 {
	d := a[1].Sub(a[0])
	l2 := d.Dot(d)
	if l2 == 0 {
		return 0
	}
	return pt.Sub(a[0]).Dot(d) / l2
}

// gradStopsGradient returns the gradient that has the stops of the given
// gradient: the shared one that it takes its stops from, or itself if it
// has its stops.
func (sv *SVG) gradStopsGradient(ge *gradEdit) *svg.Gradient {
	if ge.gr.StopsName != "" {
		if sg := sv.SVG.GradientByName(ge.gr, ge.gr.StopsName); sg != nil && sg.Grad != nil {
			return sg
		}
	}
	return ge.gr
}

// gradSetStops sets the stops of the given gradient by the given function,
// in the shared gradient that has them, so that all the items that use
// those stops get them, as the gradients of the Paint panel do.
func (sv *SVG) gradSetStops(ge *gradEdit, fun func(stops []gradient.Stop) []gradient.Stop) {
	sg := sv.gradStopsGradient(ge)
	sb := sg.Grad.AsBase()
	sb.Stops = fun(sb.Stops)
	sv.SVG.GradientUpdateAllStops()
	for _, g := range sv.EditState().Gradients {
		if g.Name == sg.Name {
			g.UpdateFromGrad(sg)
		}
	}
}

// gradUsers returns the number of times that items use the gradient with
// the given name, as a fill or a stroke.
func (sv *SVG) gradUsers(name string) int {
	users := 0
	svg.SVGWalkDownNoDefs(sv.Root(), func(n svg.Node, nb *svg.NodeBase) bool {
		for _, prop := range []string{"fill", "stroke"} {
			if svg.NodePropURL(n, prop) == name {
				users++
			}
		}
		return true
	})
	return users
}

// gradOwn makes the given gradient one of the item's own, in the
// coordinates of the item (user space), so that moving its geometry moves
// only that of this item: a gradient that other items use is copied for
// it, taking its stops from the same stops.
func (sv *SVG) gradOwn(ge *gradEdit) {
	ssv := sv.SVG
	nb := ge.node.AsNodeBase()
	if sv.gradUsers(ge.gr.Name) > 1 {
		stops := ge.gr.StopsName
		if stops == "" {
			stops = ge.gr.Name
		}
		ngr, url := ssv.GradientNew(ge.gr.IsRadial())
		ngr.StopsName = stops
		ngr.Grad = gradient.CopyOf(ge.gr.Grad)
		nb.SetProperty(ge.prop, url)
		ge.gr = ngr
		ssv.GradientUpdateStops(ngr)
	}
	gb := ge.gr.Grad.AsBase()
	if gb.Units == gradient.ObjectBoundingBox {
		bxf := sv.gradBoxTransform(ge.node)
		switch g := ge.gr.Grad.(type) {
		case *gradient.Linear:
			g.Start = bxf.MulPoint(g.Start)
			g.End = bxf.MulPoint(g.End)
		case *gradient.Radial:
			sz := ge.node.LocalBBox(ssv).Size()
			g.Center = bxf.MulPoint(g.Center)
			g.Focal = bxf.MulPoint(g.Focal)
			g.Radius = g.Radius.Mul(sz)
		}
		gb.Transform = bxf.Mul(gb.Transform).Mul(bxf.Inverse())
		gb.Units = gradient.UserSpaceOnUse
	}
	if ge.prop == "fill" {
		nb.GradientFill = gb.Transform
	} else {
		nb.GradientStroke = gb.Transform
	}
	sv.gradTransform(ge)
}

// constrainAngle returns the given point moved to the nearest line from
// the given anchor at a multiple of 15 degrees.
func constrainAngle(anchor, pt math32.Vector2) math32.Vector2 {
	d := pt.Sub(anchor)
	l := d.Length()
	if l == 0 {
		return pt
	}
	step := float32(math32.Pi / 12)
	ang := math32.Round(math32.Atan2(d.Y, d.X)/step) * step
	return anchor.Add(math32.Vec2(math32.Cos(ang), math32.Sin(ang)).MulScalar(l))
}

// GradientPress handles a press of the mouse with the gradient tool at the
// given point: on a handle, it selects its stop and starts dragging it
// (with Alt, it applies the color that the color picker picked to the
// stop); elsewhere, it starts drawing a gradient across the item there
// (for its stroke with Shift).
func (sv *SVG) GradientPress(e events.Event) {
	cv := sv.Canvas
	pt := math32.FromPoint(e.Pos())
	sv.gradDrag = nil
	if h := sv.gradHandleAt(pt); h != nil {
		if h.stop >= 0 {
			cv.SelectGradStop(h.ge.node, h.ge.prop, h.stop)
			if e.HasAnyModifier(key.Alt) {
				cv.ApplyPickedToStop()
				return
			}
		}
		sv.gradDrag = &gradDrag{handle: h, start: e.Pos()}
		if g, ok := h.ge.gr.Grad.(*gradient.Radial); ok {
			sv.gradDrag.center, sv.gradDrag.focal = g.Center, g.Focal
		}
		return
	}
	prop := "fill"
	if e.HasAnyModifier(key.Shift) {
		prop = "stroke"
	}
	sv.gradDrag = &gradDrag{node: sv.pickNodeAt(pt, true), prop: prop, start: e.Pos()}
}

// GradientDragMove handles a move of a drag with the gradient tool: it
// moves the handle dragged, or draws a new gradient across an item.
// Control constrains the angle of an axis or radius to steps of 15 degrees.
func (sv *SVG) GradientDragMove(e events.Event) {
	gd := sv.gradDrag
	if gd == nil {
		return
	}
	pt := math32.FromPoint(e.Pos())
	ctrl := e.HasAnyModifier(key.Control)
	if gd.handle != nil {
		sv.gradMoveHandle(gd, pt, ctrl, e.HasAnyModifier(key.Shift))
	} else {
		sv.gradDraw(gd, pt, ctrl)
	}
	sv.UpdateGradSprite()
	sv.UpdateView()
}

// gradMoveHandle moves the handle of the given drag to the given point.
func (sv *SVG) gradMoveHandle(gd *gradDrag, pt math32.Vector2, ctrl, shift bool) {
	cv := sv.Canvas
	h := gd.handle
	ge := h.ge
	if !gd.moved {
		gd.moved = true
		sv.UndoSave("Move gradient "+h.kind.String(), ge.node.AsTree().Name)
		if h.kind != GradStop {
			sv.gradOwn(ge)
		}
	}
	if h.kind == GradStop {
		a := gradAxes(ge)[0]
		t := axisPos(a, pt)
		sv.gradSetStops(ge, func(stops []gradient.Stop) []gradient.Stop {
			lo, hi := float32(0), float32(1)
			if h.stop > 0 {
				lo = stops[h.stop-1].Pos
			}
			if h.stop < len(stops)-1 {
				hi = stops[h.stop+1].Pos
			}
			stops[h.stop].Pos = math32.Clamp(t, lo, hi)
			return stops
		})
		st := gradStops(ge)[h.stop]
		cv.SetStatus(fmt.Sprintf("Moved stop %d of %s to %d%%", h.stop+1, gradPropName(ge.prop, ge.node), int(math32.Round(st.Pos*100))))
		return
	}
	inv := ge.xf.Inverse()
	switch g := ge.gr.Grad.(type) {
	case *gradient.Linear:
		switch h.kind {
		case GradStart:
			if ctrl {
				pt = constrainAngle(ge.xf.MulPoint(g.End), pt)
			}
			g.Start = inv.MulPoint(pt)
		case GradEnd:
			if ctrl {
				pt = constrainAngle(ge.xf.MulPoint(g.Start), pt)
			}
			g.End = inv.MulPoint(pt)
		}
	case *gradient.Radial:
		p := inv.MulPoint(pt)
		switch h.kind {
		case GradCenter:
			if shift { // only the focus
				g.Focal = p
				break
			}
			d := p.Sub(gd.center)
			g.Center = p
			g.Focal = gd.focal.Add(d)
		case GradFocal:
			g.Focal = p
		case GradRadiusX:
			g.Radius.X = p.DistanceTo(g.Center)
			if ctrl {
				g.Radius.Y = g.Radius.X
			}
		case GradRadiusY:
			g.Radius.Y = p.DistanceTo(g.Center)
			if ctrl {
				g.Radius.X = g.Radius.Y
			}
		}
	}
	cv.SetStatus(fmt.Sprintf("Moved the %s of %s", h.kind.String(), gradPropName(ge.prop, ge.node)))
}

// gradDraw draws a new gradient across the item of the given drag, from
// its start to the given point: a gradient of its own for the item, with
// the stops of the Paint panel, radial if the panel is set to radial
// for it, or the gradient it has, whose axis the drag sets again.
func (sv *SVG) gradDraw(gd *gradDrag, pt math32.Vector2, ctrl bool) {
	cv := sv.Canvas
	es := sv.EditState()
	n := gd.node
	if n == nil {
		cv.SetStatus("Drag across an item to give it a gradient")
		return
	}
	spt := math32.FromPoint(gd.start)
	if ctrl {
		pt = constrainAngle(spt, pt)
	}
	ge := sv.gradOf(n, gd.prop)
	if !gd.moved {
		gd.moved = true
		sv.UndoSave("New gradient", n.AsTree().Name)
		// the paint of the Paint panel, before selecting the item sets it
		pv := cv.PaintSetter()
		typ, stops := pv.FillType, pv.FillStops
		if gd.prop == "stroke" {
			typ, stops = pv.StrokeType, pv.StrokeStops
		}
		if !es.IsSelected(n) {
			es.ResetSelected()
			es.Select(n)
			sv.UpdateSelect()
		}
		if ge == nil {
			if stops == "" || sv.SVG.FindDefByName(stops) == nil {
				stops = cv.DefaultGradient()
			}
			sv.SVG.GradientUpdateNodeProp(n, gd.prop, typ == PaintRadial, stops)
			ge = sv.gradOf(n, gd.prop)
			if ge == nil {
				return
			}
		}
		sv.gradOwn(ge)
		cv.UpdateTabs() // the Paint panel shows the gradient now
	}
	inv := ge.xf.Inverse()
	p0, p1 := inv.MulPoint(spt), inv.MulPoint(pt)
	switch g := ge.gr.Grad.(type) {
	case *gradient.Linear:
		g.Start, g.End = p0, p1
	case *gradient.Radial:
		r := p1.DistanceTo(p0)
		g.Center, g.Focal = p0, p0
		g.Radius.Set(r, r)
	}
	cv.SetStatus("Drew " + gradPropName(gd.prop, n))
}

// GradientRelease handles the release of the mouse with the gradient tool:
// it ends a drag, and after a click without a drag that was not on a
// handle, it selects the item clicked, or nothing.
func (sv *SVG) GradientRelease(e events.Event) {
	cv := sv.Canvas
	es := sv.EditState()
	gd := sv.gradDrag
	sv.gradDrag = nil
	if gd == nil {
		return
	}
	if gd.moved {
		cv.ChangeMade()
		cv.UpdateTabs()
		sv.UpdateGradSprite()
		sv.UpdateView()
		return
	}
	if gd.handle != nil {
		return
	}
	cv.gradStop = nil
	if gd.node == nil {
		if e.SelectMode() == events.SelectOne {
			es.ResetSelected()
		}
	} else {
		mode := events.SelectOne
		if e.HasAnyModifier(key.Meta, key.Control) {
			mode = events.ExtendOne
		}
		es.SelectAction(gd.node, mode, e.Pos())
	}
	sv.UpdateSelect()
}

// GradientAddStop adds a stop to the gradient of the selection with an
// axis at the given point, with the color of the gradient there, in its
// shared stops, and selects it. It returns whether it added one.
func (sv *SVG) GradientAddStop(pos image.Point) bool {
	cv := sv.Canvas
	ge, t := sv.gradAxisAt(math32.FromPoint(pos))
	if ge == nil {
		return false
	}
	sv.UndoSave("Add gradient stop", ge.node.AsTree().Name)
	idx := 0
	sv.gradSetStops(ge, func(stops []gradient.Stop) []gradient.Stop {
		idx = len(stops)
		for i, st := range stops {
			if st.Pos > t {
				idx = i
				break
			}
		}
		st := gradient.Stop{Pos: t, Opacity: 1, Color: colors.Black}
		switch {
		case len(stops) == 0:
		case idx == 0:
			st.Color, st.Opacity = stops[0].Color, stops[0].Opacity
		case idx == len(stops):
			st.Color, st.Opacity = stops[idx-1].Color, stops[idx-1].Opacity
		default:
			a, b := stops[idx-1], stops[idx]
			f := float32(0)
			if b.Pos > a.Pos {
				f = (t - a.Pos) / (b.Pos - a.Pos)
			}
			st.Color = colors.Blend(colors.RGB, 100*(1-f), a.Color, b.Color)
			st.Opacity = a.Opacity + f*(b.Opacity-a.Opacity)
		}
		return slices.Insert(stops, idx, st)
	})
	cv.ChangeMade()
	cv.SelectGradStop(ge.node, ge.prop, idx)
	sv.UpdateView()
	return true
}

// GradientDeleteStop deletes the selected stop of a gradient, from its
// shared stops, which keep at least two. It returns whether it deleted one.
func (sv *SVG) GradientDeleteStop() bool {
	cv := sv.Canvas
	gs := cv.gradStop
	if gs == nil {
		return false
	}
	ge := sv.gradOf(gs.node, gs.prop)
	if ge == nil || gs.index >= len(gradStops(ge)) {
		cv.gradStop = nil
		return false
	}
	if len(gradStops(ge)) <= 2 {
		cv.SetStatus("A gradient keeps at least two stops")
		return true
	}
	sv.UndoSave("Delete gradient stop", ge.node.AsTree().Name)
	sv.gradSetStops(ge, func(stops []gradient.Stop) []gradient.Stop {
		return slices.Delete(stops, gs.index, gs.index+1)
	})
	cv.SetStatus(fmt.Sprintf("Deleted stop %d of %s", gs.index+1, gradPropName(gs.prop, gs.node)))
	cv.gradStop = nil
	cv.ChangeMade()
	cv.UpdateTabs()
	sv.UpdateGradSprite()
	sv.UpdateView()
	return true
}

// selectedStop returns the selected stop of a gradient, and its gradient,
// or nil if none (or it is gone).
func (cv *Canvas) selectedStop() (*gradEdit, *gradient.Stop) {
	gs := cv.gradStop
	if gs == nil || cv.EditState.Tool != GradientTool {
		return nil, nil
	}
	ge := cv.SVG.gradOf(gs.node, gs.prop)
	if ge == nil {
		return nil, nil
	}
	stops := gradStops(ge)
	if gs.index >= len(stops) {
		return nil, nil
	}
	return ge, &stops[gs.index]
}

// SelectGradStop selects the stop of the given index of the gradient of the
// given property (fill or stroke) of the given item, whose color the Paint
// panel then edits, and says which in the status bar.
func (cv *Canvas) SelectGradStop(n svg.Node, prop string, index int) {
	cv.gradStop = &gradStopSel{node: n, prop: prop, index: index}
	ge, st := cv.selectedStop()
	if st == nil {
		cv.gradStop = nil
		return
	}
	cv.SetStatus(fmt.Sprintf("Stop %d of %d of %s, at %d%%: %s", index+1, len(gradStops(ge)), gradPropName(prop, n), int(math32.Round(st.Pos*100)), stopString(st)))
	if pv := cv.PaintSetter(); pv != nil {
		pv.takeStop(prop, st)
	}
	cv.SVG.UpdateGradSprite()
}

// stopString returns a swatch and the hex color of a stop, with its opacity.
func stopString(st *gradient.Stop) string {
	pp := &PickedPaint{Type: PaintSolid, Color: colors.WithA(colors.AsRGBA(st.Color), 255), Opacity: st.Opacity * float32(colors.AsRGBA(st.Color).A) / 255}
	return pp.String()
}

// SetGradStopColor sets the color of the selected stop of a gradient, with
// its opacity, in its shared stops, saving an undo state on the first
// change of a series of them (not final) and at the final one.
func (cv *Canvas) SetGradStopColor(c color.Color, final bool) {
	ge, _ := cv.selectedStop()
	if ge == nil {
		return
	}
	sv := cv.SVG
	if !cv.gradStopInput {
		sv.UndoSave("Gradient stop color", ge.node.AsTree().Name)
	}
	cv.gradStopInput = !final
	idx := cv.gradStop.index
	rgba := color.NRGBAModel.Convert(c).(color.NRGBA)
	sv.gradSetStops(ge, func(stops []gradient.Stop) []gradient.Stop {
		stops[idx].Color = color.RGBA{rgba.R, rgba.G, rgba.B, 255}
		stops[idx].Opacity = float32(rgba.A) / 255
		return stops
	})
	if final {
		cv.ChangeMade()
		cv.SelectGradStop(cv.gradStop.node, cv.gradStop.prop, idx)
	}
	sv.UpdateGradSprite()
	sv.UpdateView()
}

// ApplyPickedToStop applies the color that the color picker picked last
// to the selected stop of a gradient.
func (cv *Canvas) ApplyPickedToStop() {
	pp := cv.picked
	if pp == nil || pp.Type != PaintSolid {
		cv.SetStatus("Pick a color with the color picker tool first, to apply it to a stop")
		return
	}
	cv.gradStopInput = false
	cv.SetGradStopColor(colors.WithA(pp.Color, uint8(math32.Round(255*pp.Opacity))), true)
}

////////  Sprite

// UpdateGradSprite shows the handles of the gradients of the selection with
// the gradient tool, and hides them otherwise.
func (sv *SVG) UpdateGradSprite() {
	es := sv.EditState()
	sprites := sv.SpritesLock()
	defer sprites.Unlock()
	if es.Tool != GradientTool {
		if sp, ok := sprites.SpriteByNameNoLock(SpriteName(SpGradient, SpNone, 0)); ok {
			sp.Active = false
			sprites.SetModifiedNoLock()
		}
		return
	}
	sv.Sprite(SpGradient, SpNone, 0, image.Point{}, nil)
	sv.NeedsRender()
}

// DrawGradHandles returns the sprite Draw function for the handles of the
// gradients of the selection: their axes and radii, with a square for the
// start or center, a circle for the end of an axis or radius, a diamond
// for each stop, and a cross for the focus, filled with the color of
// their stops, the selected stop outlined.
func (sv *SVG) DrawGradHandles(sp *core.Sprite) func(pc *paint.Painter) {
	return func(pc *paint.Painter) {
		sp.EventBBox = image.Rectangle{} // no events
		off := math32.FromPoint(sv.Scene.SceneGeom.Pos)
		cbb := math32.B2FromRect(sv.Geom.ContentBBox)
		hr := sv.gradHandleRadius() - 1
		gs := sv.Canvas.gradStop
		pc.Stroke.Dashes = nil
		for _, ge := range sv.gradEdits() {
			for _, a := range gradAxes(ge) {
				p0, p1 := a[0].Add(off), a[1].Add(off)
				pc.Fill.Color = nil
				pc.Stroke.Width.Dp(SpriteLineBorderWidth)
				pc.Stroke.Color = colors.Scheme.Surface
				pc.Line(p0.X, p0.Y, p1.X, p1.Y)
				pc.Draw()
				pc.Stroke.Width.Dp(SpriteLineWidth)
				pc.Stroke.Color = colors.Scheme.Primary.Base
				pc.Line(p0.X, p0.Y, p1.X, p1.Y)
				pc.Draw()
			}
			stops := gradStops(ge)
			for _, h := range gradHandles(ge) {
				p := h.pos.Add(off)
				if !cbb.ContainsPoint(p) {
					continue
				}
				sel := gs != nil && h.stop >= 0 && gs.node == ge.node && gs.prop == ge.prop && gs.index == h.stop
				pc.Fill.Color = colors.Scheme.Surface
				if h.stop >= 0 && h.stop < len(stops) {
					pc.Fill.Color = colors.Uniform(stops[h.stop].Color)
				}
				pc.Stroke.Color = colors.Scheme.OnSurface
				pc.Stroke.Width.Dp(1)
				if sel {
					pc.Stroke.Color = colors.Scheme.Primary.Base
					pc.Stroke.Width.Dp(3)
				}
				switch h.kind {
				case GradStart, GradCenter:
					pc.Rectangle(p.X-hr, p.Y-hr, 2*hr, 2*hr)
				case GradEnd, GradRadiusX, GradRadiusY:
					pc.Circle(p.X, p.Y, hr)
				case GradStop:
					pc.Polygon(math32.Vec2(p.X-hr, p.Y), math32.Vec2(p.X, p.Y-hr), math32.Vec2(p.X+hr, p.Y), math32.Vec2(p.X, p.Y+hr))
				case GradFocal:
					pc.Fill.Color = nil
					pc.Stroke.Width.Dp(2)
					pc.Line(p.X-hr, p.Y-hr, p.X+hr, p.Y+hr)
					pc.Line(p.X-hr, p.Y+hr, p.X+hr, p.Y-hr)
				}
				pc.Draw()
			}
		}
	}
}
