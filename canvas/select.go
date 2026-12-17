// Copyright (c) 2021, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package canvas

import (
	"fmt"
	"html"
	"image"
	"maps"
	"slices"
	"strings"

	"cogentcore.org/cogent/canvas/cicons"
	"cogentcore.org/core/base/reflectx"
	"cogentcore.org/core/base/slicesx"
	"cogentcore.org/core/core"
	"cogentcore.org/core/events"
	"cogentcore.org/core/events/key"
	"cogentcore.org/core/icons"
	"cogentcore.org/core/math32"
	"cogentcore.org/core/styles"
	"cogentcore.org/core/svg"
	"cogentcore.org/core/tree"
)

// selectEnabledStyler sets the given widget to only be enabled when
// there is an item selected.
func (cv *Canvas) selectEnabledStyler(w core.Widget) {
	w.AsWidget().FirstStyler(func(s *styles.Style) {
		s.SetEnabled(cv.EditState.HasSelected())
	})
}

// MakeSelectToolbar adds the select toolbar to the given plan.
func (cv *Canvas) MakeSelectToolbar(p *tree.Plan) {
	if cv.EditState.Tool == TextTool || cv.EditState.SelectIsText {
		cv.MakeTextToolbar(p)
		tree.Add(p, func(w *core.Separator) {})
	}

	tree.Add(p, func(w *core.Switch) {
		core.Bind(&Settings.SnapAlign, w)
		w.SetText("Snap align")
		w.SetTooltip("Snap to align with other elements in the scene, as indicated")
	})
	tree.Add(p, func(w *core.Switch) {
		core.Bind(&Settings.SnapGrid, w)
		w.SetText("Snap grid")
		w.SetTooltip("Snap to the grid (edit grid in settings)")
	})
	tree.Add(p, func(w *core.Spinner) {
		if cv.SVG != nil {
			core.Bind(&cv.SVG.Grid, w)
		}
		w.Min = 0.01
		w.Step = 1
		w.Styler(func(s *styles.Style) {
			s.Max.X.Ch(5)
		})
		w.Updater(func() {
			if cv.SVG == nil {
				return
			}
			if w.ValueUpdate == nil {
				core.Bind(&cv.SVG.Grid, w) // was nil before
			}
		})
		w.OnChange(func(e events.Event) {
			cv.SVG.UpdateView()
		})
		w.SetTooltip("Grid spacing in the ViewBox units of the drawing. Saved if metadata is on.")
	})
	tree.Add(p, func(w *core.Separator) {})
	tree.Add(p, func(w *core.FuncButton) {
		cv.selectEnabledStyler(w)
		w.SetFunc(cv.SelectGroup).SetText("Group").SetIcon(cicons.SelGroup).SetShortcut("Command+G")
	})
	tree.Add(p, func(w *core.FuncButton) {
		w.FirstStyler(func(s *styles.Style) {
			s.SetEnabled(cv.EditState.HasSelectedGroup())
		})
		w.SetFunc(cv.SelectUnGroup).SetText("Ungroup").SetIcon(cicons.SelUngroup).SetShortcut("Command+Shift+G")
	})
	tree.Add(p, func(w *core.Separator) {})
	tree.Add(p, func(w *core.FuncButton) {
		cv.selectEnabledStyler(w)
		w.SetFunc(cv.SelectRotateLeft).SetText("").SetIcon(cicons.SelRotateLeft).SetShortcut("Command+[")
	})
	tree.Add(p, func(w *core.FuncButton) {
		cv.selectEnabledStyler(w)
		w.SetFunc(cv.SelectRotateRight).SetText("").SetIcon(cicons.SelRotateRight).SetShortcut("Command+]")
	})
	tree.Add(p, func(w *core.FuncButton) {
		cv.selectEnabledStyler(w)
		w.SetFunc(cv.SelectFlipHorizontal).SetText("").SetIcon(cicons.SelFlipHoriz)
	})
	tree.Add(p, func(w *core.FuncButton) {
		cv.selectEnabledStyler(w)
		w.SetFunc(cv.SelectFlipVertical).SetText("").SetIcon(cicons.SelFlipVert)
	})
	tree.Add(p, func(w *core.Separator) {})
	tree.Add(p, func(w *core.FuncButton) {
		cv.selectEnabledStyler(w)
		w.SetFunc(cv.SelectRaiseTop).SetText("").SetIcon(cicons.SelRaiseTop)
	})
	tree.Add(p, func(w *core.FuncButton) {
		cv.selectEnabledStyler(w)
		w.SetFunc(cv.SelectRaise).SetText("").SetIcon(cicons.SelRaise)
	})
	tree.Add(p, func(w *core.FuncButton) {
		cv.selectEnabledStyler(w)
		w.SetFunc(cv.SelectLower).SetText("").SetIcon(cicons.SelLower)
	})
	tree.Add(p, func(w *core.FuncButton) {
		cv.selectEnabledStyler(w)
		w.SetFunc(cv.SelectLowerBottom).SetText("").SetIcon(cicons.SelLowerBottom)
	})
	tree.Add(p, func(w *core.Separator) {})
	tree.Add(p, func(w *core.Button) {
		cv.selectEnabledStyler(w)
		w.SetText("Path").SetIcon(icons.Shapes).SetMenu(cv.makePathMenu)
		w.SetTooltip("Path operations on the selected shapes: union, difference, intersection and exclusion; combine and break apart; reverse, simplify and stroke to path")
	})
	tree.Add(p, func(w *core.Separator) {})
	// tree.Add(p, func(w *core.Text) {
	// 	w.SetText("X: ")
	// })
	// TODO(config):
	// core.NewValue(tb, &gv.EditState.DragSnapBBox.Min.X).SetDoc("Horizontal coordinate of selection, in document units").OnChange(func(e events.Event) {
	// 	gv.SelectSetXPos(gv.EditState.DragSnapBBox.Min.X)
	// })

	// tree.Add(p, func(w *core.Text) {
	// 	w.SetText("Y: ")
	// })
	// py := core.NewSpinner(tb).SetStep(1).SetTooltip("Vertical coordinate of selection, in document units")
	// py.OnChange(func(e events.Event) {
	// 	// gv.SelectSetYPos(py.Value)
	// })

	// core.NewText(tb).SetText("W: ")
	// wd := core.NewSpinner(tb).SetStep(1).SetTooltip("Width of selection, in document units")
	// wd.OnChange(func(e events.Event) {
	// 	// gv.SelectSetWidth(wd.Value)
	// })

	// core.NewText(tb).SetText("H: ")
	// ht := core.NewSpinner(tb).SetStep(1).SetTooltip("Height of selection, in document units")
	// ht.OnChange(func(e events.Event) {
	// 	// gv.SelectSetHeight(ht.Value)
	// })
}

// UpdateSelect should be called whenever selection changes
func (sv *SVG) UpdateSelect() {
	es := sv.EditState()
	sv.Canvas.UpdateTabs()
	sv.Canvas.UpdateModalToolbar()
	switch es.Tool {
	case NodeTool:
		sv.UpdateNodeSprites()
		sv.RemoveSelSprites()
	case GradientTool, ArcTool: // the handles of the gradients or arcs, not of the selection
		sv.RemoveNodeSprites()
		sv.RemoveSelSprites()
	default:
		sv.RemoveNodeSprites()
		sv.UpdateSelSprites()
	}
	sv.UpdateGradSprite()
	sv.UpdateArcSprite()
	sv.Canvas.ReportSelection()
	sv.NeedsRender()
}

// maxSelectReport is the most selected items that the status bar names.
const maxSelectReport = 5

// ReportSelection shows in the status bar what is selected: the name and type
// of each selected item, after any notice (see [Canvas.Notice]), as
// whether a group or an item within it was selected is not always clear
// in the drawing. It shows the help of the current tool when nothing is
// selected. It changes the status bar only when the report changes, so that
// the help of a tool stays until the selection changes.
func (cv *Canvas) ReportSelection() {
	es := &cv.EditState
	report := ""
	if sels := es.SelectedList(reflectx.Ascending); len(sels) > 0 {
		names := make([]string, 0, maxSelectReport+1)
		for i, n := range sels {
			if i == maxSelectReport {
				names = append(names, "…")
				break
			}
			names = append(names, cv.itemReport(n))
		}
		report = "Selected: " + strings.Join(names, ", ")
		if len(sels) > 1 {
			report = fmt.Sprintf("Selected %d: %s", len(sels), strings.Join(names, ", "))
		}
	}
	if cv.notice != "" {
		if report == "" {
			report = cv.notice
		} else {
			report = cv.notice + ". " + report
		}
	}
	if report == cv.selectReport {
		return
	}
	cv.selectReport = report
	if report == "" {
		cv.SetStatus(" " + ToolHelpMap[es.Tool])
		return
	}
	cv.SetStatus(report)
}

// itemReport returns the name and type of the given item for the status
// bar, as "<b>name</b> (group of 3)", with its layer if it is not the
// current one.
func (cv *Canvas) itemReport(n svg.Node) string {
	nb := n.AsTree()
	typ := strings.ToLower(strings.TrimPrefix(fmt.Sprintf("%T", n), "*svg."))
	switch {
	case NodeIsLayer(n):
		typ = "layer"
	case typ == "group":
		typ = fmt.Sprintf("group of %d", nb.NumChildren())
	}
	s := "<b>" + html.EscapeString(nb.Name) + "</b> (" + typ
	if nl := NodeParentLayer(n); nl != nil && nl.AsTree().Name != cv.EditState.CurLayer {
		s += " in layer " + html.EscapeString(nl.AsTree().Name)
	}
	return s + ")"
}

// Notice says in the status bar what a selection or a layer change could
// not do, before the report of the selection (see [Canvas.ReportSelection]),
// until the next press in the drawing.
func (cv *Canvas) Notice(msg string) {
	cv.notice = msg
	cv.ReportSelection()
}

func (sv *SVG) RemoveSelSprites() {
	sv.NeedsRender()
	sprites := sv.SpritesLock()
	sv.InactivateSprites(SpReshapeBBox)
	sv.InactivateSprites(SpSelBBox)
	es := sv.EditState()
	es.NSelectSprites = 0
	sprites.Unlock()
}

func (sv *SVG) UpdateSelSprites() {
	sv.NeedsRender()
	es := sv.EditState()
	es.UpdateSelectBBox()
	if !es.HasSelected() || es.Tool == GradientTool || es.Tool == ArcTool { // which show their handles instead
		sv.RemoveSelSprites()
		return
	}
	sprites := sv.SpritesLock()
	sv.setSelSpritePos()
	for i := SpUpL; i <= SpRtM; i++ {
		sv.Sprite(SpReshapeBBox, i, 0, image.Point{}, func(sp *core.Sprite) {
			sp.OnSlideStart(func(e events.Event) {
				es.DragSelStart(e.Pos())
				e.SetHandled()
			})
			sp.OnSlideMove(func(e events.Event) {
				if e.HasAnyModifier(key.Alt) {
					sv.SpriteRotateDrag(i, e)
				} else {
					sv.SpriteReshapeDrag(i, e)
				}
				e.SetHandled()
			})
			sp.OnSlideStop(func(e events.Event) {
				sv.ManipDone()
				e.SetHandled()
			})
		})
	}
	sv.SetBBoxSpritePos(SpReshapeBBox, 0, es.SelectBBox)
	sprites.Unlock()
}

// setSelSpritePos sets the selection sprites positions.
// only called by SetBBoxSpritePos.
func (sv *SVG) setSelSpritePos() {
	es := sv.EditState()
	nsel := es.NSelectSprites

	es.NSelectSprites = 0
	if len(es.Selected) > 1 {
		nbox := 0
		sl := es.SelectedList(reflectx.Ascending)
		for si, sii := range sl {
			sn := sii.AsNodeBase()
			if sn.BBox.Size() == (math32.Vector2{}) {
				continue
			}
			bb := sn.BBox
			sv.SetBBoxSpritePos(SpSelBBox, si, bb)
			nbox++
		}
		es.NSelectSprites = nbox
		return
	}

	sprites := sv.SpritesNoLock()
	for si := es.NSelectSprites; si < nsel; si++ {
		for i := SpUpL; i <= SpRtM; i++ {
			spnm := SpriteName(SpSelBBox, i, si)
			sprites.InactivateSpriteNoLock(spnm)
		}
	}
}

// SetBBoxSpritePos sets positions of given type of sprites.
func (sv *SVG) SetBBoxSpritePos(typ Sprites, idx int, bbox math32.Box2) {
	spbb, _ := sv.HandleSpriteSize(1, image.Point{})
	midX := int(0.5 * (bbox.Min.X + bbox.Max.X - float32(spbb.Dx())))
	midY := int(0.5 * (bbox.Min.Y + bbox.Max.Y - float32(spbb.Dy())))
	bbi := bbox.ToRect()
	for i := SpUpL; i <= SpRtM; i++ {
		sp := sv.Sprite(typ, i, idx, image.ZP, nil)
		switch i {
		case SpUpL:
			sv.SetSpritePos(sp, bbi.Min.X, bbi.Min.Y)
		case SpUpC:
			sv.SetSpritePos(sp, midX, bbi.Min.Y)
		case SpUpR:
			sv.SetSpritePos(sp, bbi.Max.X, bbi.Min.Y)
		case SpDnL:
			sv.SetSpritePos(sp, bbi.Min.X, bbi.Max.Y)
		case SpDnC:
			sv.SetSpritePos(sp, midX, bbi.Max.Y)
		case SpDnR:
			sv.SetSpritePos(sp, bbi.Max.X, bbi.Max.Y)
		case SpLfM:
			sv.SetSpritePos(sp, bbi.Min.X, midY)
		case SpRtM:
			sv.SetSpritePos(sp, bbi.Max.X, midY)
		}
	}
}

// SetRubberBand updates the rubber band position.
func (sv *SVG) SetRubberBand(cur image.Point) {
	es := sv.EditState()
	sprites := sv.SpritesLock()

	if !es.InAction() {
		es.ActStart(BoxSelect, fmt.Sprintf("%v", es.DragStartPos))
		es.ActUnlock()
	}
	es.DragPos = cur

	bbox := image.Rectangle{Min: es.DragStartPos, Max: es.DragPos}
	bbox = bbox.Canon()

	sz := bbox.Size()
	if sz.X < 4 {
		sz.X = 4
	}
	if sz.Y < 4 {
		sz.Y = 4
	}
	sp := sv.Sprite(SpRubberBand, SpNone, 0, sz, nil)
	sp.Properties["size"] = sz
	sv.SetSpritePos(sp, bbox.Min.X, bbox.Min.Y)

	sprites.Unlock()
	sv.NeedsRender()
}

////////   Actions

// SelectGroup groups items together
func (cv *Canvas) SelectGroup() { //types:add
	es := &cv.EditState
	if !es.HasSelected() {
		return
	}
	sv := cv.SVG
	sv.UndoSave("Group", es.SelectedNamesString())

	sl := es.SelectedListDepth(sv, reflectx.Ascending) // ascending depth order

	fsel := sl[len(sl)-1] // first selected -- use parent of this for new group

	fidx := fsel.AsTree().IndexInParent()

	ng := svg.NewGroup()
	fsel.AsTree().Parent.AsTree().InsertChild(ng, fidx)
	sv.SetSVGName(ng)

	for _, se := range sl {
		tree.MoveToParent(se, ng)
	}

	es.ResetSelected()
	es.Select(ng)

	cv.UpdateAll()
	cv.ChangeMade()
}

// SelectToPath converts the selected rectangles, ellipses and circles to
// paths of the same shape, style and transform, in their place, whose
// nodes can then be edited with the node tool. The curves of rounded
// corners and ellipses are cubic beziers, which the node tool edits.
func (cv *Canvas) SelectToPath() { //types:add
	es := &cv.EditState
	sl := es.SelectedList(reflectx.Ascending)
	if !slices.ContainsFunc(sl, canToPath) {
		return
	}
	sv := cv.SVG
	sv.UndoSave("ToPath", es.SelectedNamesString())
	es.ResetSelected()
	for _, n := range sl {
		if p := sv.nodeToPath(n); p != nil {
			es.Select(p)
		} else {
			es.Select(n)
		}
	}
	cv.UpdateAll()
	cv.ChangeMade()
}

// HasSelectedToPath returns whether any of the selected items can be
// converted to a path by [Canvas.SelectToPath].
func (es *EditState) HasSelectedToPath() bool {
	return slices.ContainsFunc(es.SelectedList(reflectx.Ascending), canToPath)
}

// canToPath returns whether the given node is a shape that
// [Canvas.SelectToPath] converts to a path.
func canToPath(n svg.Node) bool {
	switch n.(type) {
	case *svg.Rect, *svg.Ellipse, *svg.Circle:
		return true
	}
	return false
}

// nodeToPath replaces the given shape with a path of the same shape,
// style and transform, with a new name, and returns it, or nil if it
// is not a shape that can be converted.
func (sv *SVG) nodeToPath(n svg.Node) *svg.Path {
	if !canToPath(n) {
		return nil
	}
	d := svg.NodePath(n)
	if d == nil { // (an empty shape)
		return nil
	}
	nb := n.AsNodeBase()
	p := svg.NewPath()
	nb.Parent.AsTree().InsertChild(p, nb.IndexInParent())
	p.Properties = maps.Clone(nb.Properties) // style, transform
	p.Class = nb.Class
	p.Data = d.ReplaceArcs() // (the node tool edits lines and beziers)
	sv.SetSVGName(p)
	nb.Delete()
	return p
}

// SelectUnGroup ungroups items from each other
func (cv *Canvas) SelectUnGroup() { //types:add
	es := &cv.EditState
	if !es.HasSelected() {
		return
	}
	sv := cv.SVG
	sv.UndoSave("UnGroup", es.SelectedNamesString())

	sl := es.SelectedList(reflectx.Descending)
	for _, se := range sl {
		gp, isgp := se.(*svg.Group)
		if !isgp {
			continue
		}
		klist := make([]tree.Node, len(gp.Children)) // make a temp copy of list of kids
		copy(klist, gp.Children)
		moveInPlaceOf(gp, klist...)
		for _, k := range klist {
			se := k.(svg.Node)
			if !gp.Paint.Transform.IsIdentity() {
				sv.applyParentTransform(se, gp.Paint.Transform) // group no longer there!
			}
		}
	}
	sv.RemoveEmptyGroups()
	cv.UpdateAll()
	cv.ChangeMade()
}

func (cv *Canvas) SelectRotate(deg float32) {
	es := &cv.EditState
	if !es.HasSelected() {
		return
	}
	sv := cv.SVG
	sv.UndoSave("Rotate", fmt.Sprintf("%g", deg))

	del := math32.Vector2{}
	sc := math32.Vec2(1, 1)
	rot := math32.DegToRad(deg)
	for sn := range es.Selected {
		sng := sn.AsNodeBase()
		sz := sng.BBox.Size()
		ctr := sng.BBox.Min.Add(sz.MulScalar(.5))
		sn.ApplyTransform(sv.SVG, sng.DeltaTransform(del, sc, rot, ctr))
	}
	sv.UpdateView()
	cv.ChangeMade()
}

func (cv *Canvas) SelectScale(scx, scy float32) {
	es := &cv.EditState
	if !es.HasSelected() {
		return
	}
	sv := cv.SVG
	sv.UndoSave("Scale", fmt.Sprintf("%g,%g", scx, scy))

	del := math32.Vector2{}
	sc := math32.Vec2(scx, scy)
	for sn := range es.Selected {
		sng := sn.AsNodeBase()
		sz := sng.BBox.Size()
		ctr := sng.BBox.Min.Add(sz.MulScalar(.5))
		sn.ApplyTransform(sv.SVG, sng.DeltaTransform(del, sc, 0, ctr))
	}
	sv.UpdateView()
	cv.ChangeMade()
}

// SelectRotateLeft rotates the selection 90 degrees counter-clockwise
func (cv *Canvas) SelectRotateLeft() { //types:add
	cv.SelectRotate(-90)
}

// SelectRotateRight rotates the selection 90 degrees clockwise
func (cv *Canvas) SelectRotateRight() { //types:add
	cv.SelectRotate(90)
}

// SelectFlipHorizontal flips the selection horizontally
func (cv *Canvas) SelectFlipHorizontal() { //types:add
	cv.SelectScale(-1, 1)
}

// SelectFlipVertical flips the selection vertically
func (cv *Canvas) SelectFlipVertical() { //types:add
	cv.SelectScale(1, -1)
}

// SelectRaiseTop raises the selection to the top of the layer
func (cv *Canvas) SelectRaiseTop() { //types:add
	es := &cv.EditState
	if !es.HasSelected() {
		return
	}
	sv := cv.SVG
	sv.UndoSave("RaiseTop", es.SelectedNamesString())

	sl := es.SelectedList(reflectx.Descending)
	for _, se := range sl {
		parent := se.AsTree().Parent
		ci := se.AsTree().IndexInParent()
		pt := parent.AsTree()
		pt.Children = slicesx.Move(pt.Children, ci, len(pt.Children)-1)
	}
	cv.UpdateSVG()
	cv.UpdateTree()
	cv.ChangeMade()
}

// SelectRaise raises the selection by one level in the layer
func (cv *Canvas) SelectRaise() { //types:add
	es := &cv.EditState
	if !es.HasSelected() {
		return
	}
	sv := cv.SVG
	sv.UndoSave("Raise", es.SelectedNamesString())

	sl := es.SelectedList(reflectx.Descending)
	for _, se := range sl {
		parent := se.AsTree().Parent
		ci := se.AsTree().IndexInParent()
		if ci < parent.AsTree().NumChildren()-1 {
			pt := parent.AsTree()
			pt.Children = slicesx.Move(pt.Children, ci, ci+1)
		}
	}
	cv.UpdateSVG()
	cv.UpdateTree()
	cv.ChangeMade()
}

// SelectLowerBottom lowers the selection to the bottom of the layer
func (cv *Canvas) SelectLowerBottom() { //types:add
	es := &cv.EditState
	if !es.HasSelected() {
		return
	}
	sv := cv.SVG
	sv.UndoSave("LowerBottom", es.SelectedNamesString())

	sl := es.SelectedList(reflectx.Descending)
	for _, se := range sl {
		parent := se.AsTree().Parent
		ci := se.AsTree().IndexInParent()
		pt := parent.AsTree()
		pt.Children = slicesx.Move(pt.Children, ci, 0)
	}
	cv.UpdateSVG()
	cv.UpdateTree()
	cv.ChangeMade()
}

// SelectLower lowers the selection by one level in the layer
func (cv *Canvas) SelectLower() { //types:add
	es := &cv.EditState
	if !es.HasSelected() {
		return
	}
	sv := cv.SVG
	sv.UndoSave("Lower", es.SelectedNamesString())

	sl := es.SelectedList(reflectx.Descending)
	for _, se := range sl {
		parent := se.AsTree().Parent
		ci := se.AsTree().IndexInParent()
		if ci > 0 {
			pt := parent.AsTree()
			pt.Children = slicesx.Move(pt.Children, ci, ci-1)
		}
	}
	cv.UpdateSVG()
	cv.UpdateTree()
	cv.ChangeMade()
}

func (cv *Canvas) SelectSetXPos(xp float32) {
	es := &cv.EditState
	if !es.HasSelected() {
		return
	}
	sv := cv.SVG
	sv.UndoSave("MoveToX", fmt.Sprintf("%g", xp))
	// todo
	cv.ChangeMade()
}

func (cv *Canvas) SelectSetYPos(yp float32) {
	es := &cv.EditState
	if !es.HasSelected() {
		return
	}
	sv := cv.SVG
	sv.UndoSave("MoveToY", fmt.Sprintf("%g", yp))
	// todo
	cv.ChangeMade()
}

func (cv *Canvas) SelectSetWidth(wd float32) {
	es := &cv.EditState
	if !es.HasSelected() {
		return
	}
	sv := cv.SVG
	sv.UndoSave("SetWidth", fmt.Sprintf("%g", wd))
	// todo
	cv.ChangeMade()
}

func (cv *Canvas) SelectSetHeight(ht float32) {
	es := &cv.EditState
	if !es.HasSelected() {
		return
	}
	sv := cv.SVG
	sv.UndoSave("SetHeight", fmt.Sprintf("%g", ht))
	// todo
	cv.ChangeMade()
}

////////   Select tree traversal

// SelectWithinBBox returns a list of all nodes whose BBox is fully contained
// within the given BBox. SVG version excludes layer groups.
func (sv *SVG) SelectWithinBBox(bbox math32.Box2, leavesOnly bool) []svg.Node {
	var rval []svg.Node
	svg.SVGWalkDownNoDefs(sv.Root(), func(n svg.Node, nb *svg.NodeBase) bool {
		if n == sv.Root().This {
			return tree.Continue
		}
		if leavesOnly && nb.HasChildren() {
			return tree.Continue
		}
		if NodeIsLayer(n) {
			return tree.Continue
		}
		if txt, istxt := n.(*svg.Text); istxt { // no tspans
			if txt.Text != "" {
				if _, istxt := txt.Parent.(*svg.Text); istxt {
					return tree.Break
				}
			}
		}
		nl := NodeParentLayer(n)
		if nl != nil {
			if LayerIsLocked(nl) || !LayerIsVisible(nl) {
				return tree.Break
			}
		}
		if bbox.ContainsBox(nb.BBox) {
			rval = append(rval, n)
			return tree.Break // don't go into groups!
		}
		return tree.Continue
	})
	return rval
}

// SelectTolerance is how close, in pixels, a click must be to what an element
// paints (its fill or stroke) to select it.
var SelectTolerance float32 = 3

// SelectContainsPoint finds the topmost node that paints the given
// point in scene coordinates (see [svg.ContainsPoint]), within
// [SelectTolerance]; nil if none. If leavesOnly is set then only nodes
// that have no nodes (leaves, terminal nodes) will be considered.
// If excludeSel, any leaf nodes that are within the current edit selection are
// excluded. Nodes in locked or hidden layers are never found.
func (sv *SVG) SelectContainsPoint(pt image.Point, leavesOnly, excludeSel bool) svg.Node {
	n, _ := sv.selectContainsPoint(pt, leavesOnly, excludeSel, false)
	return n
}

// selectContainsPoint is [SVG.SelectContainsPoint] for a selection that is
// extended (with a modifier key) if extend is set: only a node in the layer
// of the selection can be added to it, and the topmost node that paints the
// point in another layer is returned as other, if there is no node to add.
// A text has priority over the other nodes at the point, as it is small and
// on top of what it labels. With excludeSel, repeated clicks cycle through
// the nodes at the point: when all of them have been selected recently, the
// cycle starts again, from the topmost one that is not selected.
func (sv *SVG) selectContainsPoint(pt image.Point, leavesOnly, excludeSel, extend bool) (rval, other svg.Node) {
	rval, other = sv.selectContainsPointRecent(pt, leavesOnly, excludeSel, extend)
	es := sv.EditState()
	if rval == nil && other == nil && excludeSel && len(es.RecentlySelected) > 0 {
		es.NewRecents() // around again
		rval, other = sv.selectContainsPointRecent(pt, leavesOnly, excludeSel, extend)
	}
	return rval, other
}

// selectContainsPointRecent is [SVG.selectContainsPoint], excluding the
// recently selected nodes with excludeSel.
func (sv *SVG) selectContainsPointRecent(pt image.Point, leavesOnly, excludeSel, extend bool) (rval, other svg.Node) {
	ptv := math32.FromPoint(pt)
	var rtext svg.Node // the topmost text
	es := sv.EditState()
	var curlay tree.Node
	if fn := es.FirstSelectedNode(); fn != nil && extend {
		curlay = NodeParentLayer(fn)
	}
	svg.SVGWalkDownNoDefs(sv.Root(), func(n svg.Node, nb *svg.NodeBase) bool {
		if n == sv.Root().This {
			return tree.Continue
		}
		if leavesOnly && nb.HasChildren() {
			return tree.Continue
		}
		if NodeIsLayer(n) {
			return tree.Continue
		}
		if txt, istxt := n.(*svg.Text); istxt { // no tspans
			if txt.Text != "" {
				if _, istxt := txt.Parent.(*svg.Text); istxt {
					return tree.Break
				}
			}
		}
		if excludeSel {
			if _, issel := es.Selected[n]; issel {
				return tree.Continue
			}
			if _, issel := es.RecentlySelected[n]; issel {
				return tree.Continue
			}
		}
		nl := NodeParentLayer(n)
		if nl != nil {
			if LayerIsLocked(nl) || !LayerIsVisible(nl) {
				return tree.Break
			}
			if curlay != nil && nl != curlay {
				if svg.ContainsPoint(n, ptv, SelectTolerance) {
					other = n
				}
				return tree.Break
			}
		}
		if svg.ContainsPoint(n, ptv, SelectTolerance) {
			rval = n // later (topmost) nodes replace earlier ones
			if _, istxt := n.(*svg.Text); istxt {
				rtext = n
			}
			return tree.Break
		}
		if nb.HasChildren() { // a group that does not contain the point: neither do its children
			return tree.Break
		}
		return tree.Continue
	})
	if rtext != nil {
		rval = rtext
	}
	if rval != nil {
		other = nil
	}
	return rval, other
}
