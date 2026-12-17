// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package canvas

import (
	"image"

	"cogentcore.org/core/base/reflectx"
	"cogentcore.org/core/colors"
	"cogentcore.org/core/core"
	"cogentcore.org/core/events"
	"cogentcore.org/core/events/key"
	"cogentcore.org/core/icons"
	"cogentcore.org/core/math32"
	"cogentcore.org/core/paint"
	"cogentcore.org/core/styles"
	"cogentcore.org/core/svg"
	"cogentcore.org/core/tree"
)

// ArcSettings are the settings of the arcs that the arc tool draws, which
// its toolbar also sets for the selected arcs.
type ArcSettings struct {

	// Type is how the ends of an arc are joined: open, a slice (to its
	// center), or a chord.
	Type svg.ArcTypes

	// Start is the angle of the start of an arc, in degrees, from the x
	// axis toward the y axis (down), on its ellipse.
	Start float32 `min:"0" max:"360" step:"15"`

	// End is the angle of the end of an arc, in degrees; the arc goes from
	// its start to its end in the direction of increasing angles. It is
	// the whole ellipse when they are the same.
	End float32 `min:"0" max:"360" step:"15"`
}

// Defaults sets the default settings: an open arc of three quarters of
// its ellipse.
func (as *ArcSettings) Defaults() {
	as.Type = svg.ArcOpen
	as.Start = 0
	as.End = 270
}

// arcEnd is an end of an arc being dragged with the arc tool.
type arcEnd int

const (
	arcStart arcEnd = iota
	arcEndAngle
)

// arcDrag is the state of a drag with the arc tool.
type arcDrag struct {
	// path is the arc whose end is dragged, or that is drawn.
	path *svg.Path

	// end is the end of the arc that is dragged.
	end arcEnd

	// drawing is whether a new arc is drawn, from start.
	drawing bool

	// start is where the drag started, in the scene.
	start image.Point

	// moved is whether it has moved (and the state was saved for undo).
	moved bool

	// node is the item under the press, which a click selects.
	node svg.Node
}

// isArc returns whether the given node is a path that draws an arc of an
// ellipse (see [svg.PathArc]), which the arc tool edits, and its arc.
func isArc(n svg.Node) (*svg.Path, svg.EllipseArc, bool) {
	p, ok := n.(*svg.Path)
	if !ok {
		return nil, svg.EllipseArc{}, false
	}
	a, ok := svg.PathArc(p.Data)
	if !ok {
		return nil, a, false
	}
	if a.Whole() { // its type is the one it had
		if at, ok := p.Properties["sodipodi:arc-type"].(string); ok {
			switch at {
			case "slice":
				a.Type = svg.ArcSlice
			case "chord":
				a.Type = svg.ArcChord
			}
		}
	}
	return p, a, true
}

// selectedArcs returns the selected arcs.
func (sv *SVG) selectedArcs() []*svg.Path {
	var ps []*svg.Path
	for _, n := range sv.EditState().SelectedList(reflectx.Ascending) {
		if p, _, ok := isArc(n); ok {
			ps = append(ps, p)
		}
	}
	return ps
}

// setArc sets the data of the given path to that of the given arc, and
// marks it as an arc (for Inkscape), of its type.
func setArc(p *svg.Path, a svg.EllipseArc) {
	p.Data = a.Path()
	p.SetProperty("sodipodi:type", "arc")
	p.SetProperty("sodipodi:arc-type", map[svg.ArcTypes]string{svg.ArcOpen: "arc", svg.ArcSlice: "slice", svg.ArcChord: "chord"}[a.Type])
}

// arcEndPos returns the position of the given end of the given arc of the
// given path, in the scene.
func arcEndPos(p *svg.Path, a *svg.EllipseArc, end arcEnd) math32.Vector2 {
	t := a.Start
	if end == arcEndAngle {
		t = a.End
	}
	return p.ParentTransform(true).MulPoint(a.Point(t))
}

// arcEndAt returns the selected arc with an end at the given point of the
// scene, and which end, or nil. The end of a whole ellipse is its start.
func (sv *SVG) arcEndAt(pt math32.Vector2) (*svg.Path, arcEnd) {
	r := sv.gradHandleRadius()
	arcs := sv.selectedArcs()
	for i := len(arcs) - 1; i >= 0; i-- {
		p := arcs[i]
		_, a, _ := isArc(p)
		for _, end := range []arcEnd{arcEndAngle, arcStart} {
			if arcEndPos(p, &a, end).DistanceTo(pt) <= r {
				return p, end
			}
		}
	}
	return nil, arcStart
}

// ArcPress handles a press of the mouse with the arc tool: on an end of a
// selected arc, it starts dragging it; elsewhere, it starts drawing a new
// arc, or selects the item there if it is not dragged.
func (sv *SVG) ArcPress(e events.Event) {
	pt := math32.FromPoint(e.Pos())
	sv.arcDrag = &arcDrag{start: e.Pos()}
	if p, end := sv.arcEndAt(pt); p != nil {
		sv.arcDrag.path, sv.arcDrag.end = p, end
		return
	}
	sv.arcDrag.drawing = true
	sv.arcDrag.node = sv.pickNodeAt(pt, true)
	sv.GatherAlignPoints()
}

// ArcDragMove handles a move of a drag with the arc tool: it moves the end
// of an arc that is dragged, around its ellipse (Control: in steps of 15
// degrees; it is the whole ellipse when it is on the other end), or draws
// a new arc in the box of the drag (Control: of a circle).
func (sv *SVG) ArcDragMove(e events.Event) {
	ad := sv.arcDrag
	if ad == nil {
		return
	}
	ctrl := e.HasAnyModifier(key.Control)
	if ad.drawing {
		sv.arcDraw(ad, e.Pos(), ctrl)
	} else {
		sv.arcMoveEnd(ad, math32.FromPoint(e.Pos()), ctrl)
	}
	sv.UpdateArcSprite()
	sv.UpdateView()
}

// arcMoveEnd moves the end of the arc of the given drag to the angle of
// the given point of the scene.
func (sv *SVG) arcMoveEnd(ad *arcDrag, pt math32.Vector2, ctrl bool) {
	p, a, ok := isArc(ad.path)
	if !ok {
		return
	}
	if !ad.moved {
		ad.moved = true
		sv.UndoSave("ArcEnd", p.Name)
	}
	lpt := p.ParentTransform(true).Inverse().MulPoint(pt)
	t := a.Angle(lpt)
	if ctrl {
		step := float32(math32.Pi / 12)
		t = math32.Round(t/step) * step
	}
	if a.Whole() { // it opens at its start: its end moves
		ad.end = arcEndAngle
	}
	other, op := a.End, arcEndPos(p, &a, arcEndAngle)
	if ad.end == arcEndAngle {
		other, op = a.Start, arcEndPos(p, &a, arcStart)
	}
	np := p.ParentTransform(true).MulPoint(a.Point(t))
	if np.DistanceTo(op) <= sv.gradHandleRadius() { // on the other end: whole
		t = other
	}
	if ad.end == arcStart {
		a.SetAngles(t, other)
	} else {
		a.SetAngles(other, t)
	}
	setArc(p, a)
	sv.Canvas.arcSettingsFrom(&a)
}

// arcDraw draws a new arc in the box from the start of the given drag to
// the given point of the scene, snapped, a square with ctrl.
func (sv *SVG) arcDraw(ad *arcDrag, pos image.Point, ctrl bool) {
	es := sv.EditState()
	st := math32.FromPoint(ad.start)
	sprites := sv.SpritesLock()
	sv.InactivateSprites(SpAlignMatch)
	st = sv.SnapPoint(st)
	ed := sv.SnapPoint(math32.FromPoint(pos))
	sprites.Unlock()
	d := ed.Sub(st)
	if ctrl {
		m := max(math32.Abs(d.X), math32.Abs(d.Y))
		d = math32.Vec2(math32.Copysign(m, d.X), math32.Copysign(m, d.Y))
		ed = st.Add(d)
	}
	if !ad.moved {
		if math32.Abs(d.X) < 5 && math32.Abs(d.Y) < 5 {
			return
		}
		ad.moved = true
		sv.UndoSave("NewArc", "")
		ad.path = NewSVGElement[svg.Path](sv, false)
		es.ResetSelected()
		es.Select(ad.path)
	}
	xf := ad.path.ParentTransform(true).Inverse()
	b := math32.Box2{Min: xf.MulPoint(st), Max: xf.MulPoint(ed)}.Canon()
	as := &sv.Canvas.ArcSettings
	a := svg.EllipseArc{Center: b.Center(), Radius: b.Size().MulScalar(0.5).Max(math32.Vec2(0.5, 0.5)), Type: as.Type}
	a.SetAngles(math32.DegToRad(as.Start), math32.DegToRad(as.End))
	setArc(ad.path, a)
	sv.gradientsGeomDefault(ad.path)
}

// ArcRelease handles the release of the mouse with the arc tool: it ends a
// drag, and after a click without a drag, it selects the item clicked.
func (sv *SVG) ArcRelease(e events.Event) {
	cv := sv.Canvas
	es := sv.EditState()
	ad := sv.arcDrag
	sv.arcDrag = nil
	sv.InactivateAlignSprites()
	if ad == nil {
		return
	}
	if ad.moved {
		if ad.drawing {
			cv.UpdateTree()
		}
		cv.ChangeMade()
		sv.UpdateSelect()
		sv.UpdateView()
		return
	}
	if !ad.drawing {
		return
	}
	if ad.node == nil {
		if e.SelectMode() == events.SelectOne {
			es.ResetSelected()
		}
	} else {
		mode := events.SelectOne
		if e.HasAnyModifier(key.Meta, key.Control) {
			mode = events.ExtendOne
		}
		es.SelectAction(ad.node, mode, e.Pos())
	}
	sv.UpdateSelect()
}

// arcSettingsFrom sets the arc settings from the given arc, so that the
// toolbar shows them, and new arcs are drawn the same.
func (cv *Canvas) arcSettingsFrom(a *svg.EllipseArc) {
	as := &cv.ArcSettings
	as.Type = a.Type
	as.Start = math32.Round(math32.RadToDeg(a.Start)*100) / 100
	as.End = math32.Round(math32.RadToDeg(math32.Mod(a.End, 2*math32.Pi))*100) / 100
	if a.Whole() {
		as.End = as.Start
	}
}

// ApplyArcSettings applies the arc settings to the selected arcs.
func (cv *Canvas) ApplyArcSettings() {
	sv := cv.SVG
	arcs := sv.selectedArcs()
	if len(arcs) == 0 {
		return
	}
	sv.UndoSave("ArcSettings", cv.EditState.SelectedNamesString())
	as := &cv.ArcSettings
	for _, p := range arcs {
		_, a, _ := isArc(p)
		a.Type = as.Type
		a.SetAngles(math32.DegToRad(as.Start), math32.DegToRad(as.End))
		setArc(p, a)
	}
	cv.ChangeMade()
	sv.UpdateArcSprite()
	sv.UpdateView()
}

// ArcWhole makes the selected arcs whole ellipses, and new ones too.
func (cv *Canvas) ArcWhole() { //types:add
	cv.ArcSettings.End = cv.ArcSettings.Start
	cv.ApplyArcSettings()
	cv.modalTools.Update()
}

// MakeArcToolbar makes the toolbar of the arc tool, with the settings of
// the selected arcs, or of new ones.
func (cv *Canvas) MakeArcToolbar(p *tree.Plan) {
	as := &cv.ArcSettings
	if arcs := cv.SVG.selectedArcs(); len(arcs) > 0 {
		_, a, _ := isArc(arcs[0])
		cv.arcSettingsFrom(&a)
	}
	tree.Add(p, func(w *core.Switches) {
		core.Bind(&as.Type, w)
		w.SetTooltip("How the ends of the arc are joined: open, a slice (to its center), or a chord")
		w.OnChange(func(e events.Event) {
			cv.ApplyArcSettings()
		})
	})
	tree.Add(p, func(w *core.Separator) {})
	angle := func(name string, v *float32, tip string) {
		tree.AddAt(p, name+"-label", func(w *core.Text) {
			w.SetText(name + ":")
		})
		tree.AddAt(p, name, func(w *core.Spinner) {
			core.Bind(v, w)
			w.SetMin(0).SetMax(360).SetStep(15).SetFormat("%g°")
			w.SetTooltip(tip)
			w.Styler(func(s *styles.Style) {
				s.Min.X.Ch(8)
			})
			w.OnChange(func(e events.Event) {
				cv.ApplyArcSettings()
			})
		})
	}
	angle("Start", &as.Start, "The angle of the start of the arc, in degrees, from the right, turning down; drag its square handle to change it (Ctrl: in steps of 15°)")
	angle("End", &as.End, "The angle of the end of the arc, in degrees: the arc goes from its start to its end, turning down from the right; it is the whole ellipse when they are the same; drag its round handle to change it (Ctrl: in steps of 15°), onto the start to make it whole")
	tree.Add(p, func(w *core.FuncButton) {
		w.SetFunc(cv.ArcWhole).SetText("Whole").SetIcon(icons.None)
		w.SetTooltip("Make the selected arcs the whole ellipse (and new ones)")
	})
}

////////  Sprite

// UpdateArcSprite shows the handles of the ends of the selected arcs with
// the arc tool, and hides them otherwise.
func (sv *SVG) UpdateArcSprite() {
	es := sv.EditState()
	sprites := sv.SpritesLock()
	defer sprites.Unlock()
	if es.Tool != ArcTool {
		if sp, ok := sprites.SpriteByNameNoLock(SpriteName(SpArc, SpNone, 0)); ok {
			sp.Active = false
			sprites.SetModifiedNoLock()
		}
		return
	}
	sv.Sprite(SpArc, SpNone, 0, image.Point{}, nil)
	sv.NeedsRender()
}

// DrawArcHandles returns the sprite Draw function for the handles of the
// ends of the selected arcs: a square at the start, and a circle at the
// end, with lines to the center of a slice.
func (sv *SVG) DrawArcHandles(sp *core.Sprite) func(pc *paint.Painter) {
	return func(pc *paint.Painter) {
		sp.EventBBox = image.Rectangle{} // no events
		off := math32.FromPoint(sv.Scene.SceneGeom.Pos)
		cbb := math32.B2FromRect(sv.Geom.ContentBBox)
		hr := sv.gradHandleRadius() - 1
		pc.Stroke.Dashes = nil
		for _, p := range sv.selectedArcs() {
			_, a, _ := isArc(p)
			for _, end := range []arcEnd{arcStart, arcEndAngle} {
				if end == arcEndAngle && a.Whole() {
					continue // the same as the start
				}
				h := arcEndPos(p, &a, end).Add(off)
				if !cbb.ContainsPoint(h) {
					continue
				}
				pc.Fill.Color = colors.Scheme.Surface
				pc.Stroke.Color = colors.Scheme.OnSurface
				pc.Stroke.Width.Dp(1)
				if end == arcStart {
					pc.Fill.Color = colors.Scheme.Primary.Base
					pc.Rectangle(h.X-hr, h.Y-hr, 2*hr, 2*hr)
				} else {
					pc.Circle(h.X, h.Y, hr)
				}
				pc.Draw()
			}
		}
	}
}
