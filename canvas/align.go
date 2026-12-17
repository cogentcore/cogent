// Copyright (c) 2021, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package canvas

import (
	"cmp"
	"slices"

	"cogentcore.org/cogent/canvas/cicons"
	"cogentcore.org/core/base/reflectx"
	"cogentcore.org/core/core"
	"cogentcore.org/core/events"
	"cogentcore.org/core/icons"
	"cogentcore.org/core/math32"
	"cogentcore.org/core/styles"
	"cogentcore.org/core/svg"
	"cogentcore.org/core/tree"
)

// AlignView provides a range of alignment actions on selected objects.
type AlignView struct {
	core.Frame

	// Anchor is the alignment anchor
	Anchor AlignAnchors

	// the parent [Canvas]
	Canvas *Canvas `copier:"-" json:"-" xml:"-" display:"-"`
}

func (av *AlignView) Init() {
	av.Frame.Init()
	av.Styler(func(s *styles.Style) {
		s.Direction = styles.Column
	})

	tree.AddChild(av, func(w *core.Frame) {
		w.Styler(func(s *styles.Style) {
			s.Direction = styles.Row
		})

		tree.AddChild(w, func(w *core.Text) {
			w.SetText("<b>Align:  </b>")
		})

		tree.AddChild(w, func(w *core.Switches) {
			core.Bind(&av.Anchor, w)
		})
	})

	tree.AddChild(av, func(w *core.Frame) {
		w.Styler(func(s *styles.Style) {
			s.Display = styles.Grid
			s.Columns = 6
		})

		for _, al := range AlignsValues() {
			tree.AddChildAt(w, al.String(), func(w *core.Button) {
				w.SetIcon(AlignIcons[al]).SetType(core.ButtonTonal).SetTooltip(al.Desc())
				w.OnClick(func(e events.Event) {
					av.Canvas.SVG.Align(av.Anchor, al)
				})
			})
		}
	})

	tree.AddChild(av, func(w *core.Text) {
		w.SetText("<b>Distribute:</b>")
	})

	tree.AddChild(av, func(w *core.Frame) {
		w.Styler(func(s *styles.Style) {
			s.Display = styles.Grid
			s.Columns = 4
		})

		for _, d := range DistributesValues() {
			tree.AddChildAt(w, d.String(), func(w *core.Button) {
				w.SetIcon(DistributeIcons[d]).SetType(core.ButtonTonal).SetTooltip(d.Desc())
				w.OnClick(func(e events.Event) {
					av.Canvas.SVG.Distribute(d)
				})
			})
		}
	})
}

////////  Actions

func (sv *SVG) Align(aa AlignAnchors, al Aligns) {
	astr := al.String()
	switch al {
	case AlignRightAnchor:
		sv.AlignMaxAnchor(aa, math32.X, astr)
	case AlignLeft:
		sv.AlignMin(aa, math32.X, astr)
	case AlignCenter:
		sv.AlignCenter(aa, math32.X, astr)
	case AlignRight:
		sv.AlignMax(aa, math32.X, astr)
	case AlignLeftAnchor:
		sv.AlignMinAnchor(aa, math32.X, astr)
	case AlignBaselineHoriz:
		sv.AlignMin(aa, math32.X, astr) // todo: should be baseline, not min

	case AlignBottomAnchor:
		sv.AlignMaxAnchor(aa, math32.Y, astr)
	case AlignTop:
		sv.AlignMin(aa, math32.Y, astr)
	case AlignMiddle:
		sv.AlignCenter(aa, math32.Y, astr)
	case AlignBottom:
		sv.AlignMax(aa, math32.Y, astr)
	case AlignTopAnchor:
		sv.AlignMinAnchor(aa, math32.Y, astr)
	case AlignBaselineVert:
		sv.AlignMin(aa, math32.Y, astr) // todo: should be baseline, not min
	}
	sv.Canvas.ChangeMade()
	sv.UpdateView()
}

// alignAnchorBBox returns the bounding box for given type of align anchor
// and the anchor node if non-nil
func (sv *SVG) alignAnchorBBox(aa AlignAnchors) (math32.Box2, svg.Node) {
	es := sv.EditState()
	// svoff := sv.Root().BBox.Min
	var an svg.Node
	var bb math32.Box2
	switch aa {
	case AlignFirst:
		sl := es.SelectedList(reflectx.Ascending)
		an = sl[0]
		bb = an.AsNodeBase().BBox
	case AlignLast:
		sl := es.SelectedList(reflectx.Descending)
		an = sl[0]
		bb = an.AsNodeBase().BBox
	case AlignDrawing: // the page, in the coordinates of the bounding boxes
		root := sv.Root()
		vb := root.ViewBox
		bb = math32.Box2{Min: vb.Min, Max: vb.Min.Add(vb.Size)}.MulMatrix2(root.Paint.Transform)
	case AlignSelectBox:
		bb = es.DragBBox
	}
	// bb = bb.Sub(svoff)
	return bb, an
}

// alignImpl does alignment
func (sv *SVG) alignImpl(apos math32.Vector2, an svg.Node, useMax bool, dim math32.Dims, act string) {
	es := sv.EditState()
	if !es.HasSelected() {
		return
	}
	sv.UndoSave(act, es.SelectedNamesString())
	sc := math32.Vec2(1, 1)
	odim := math32.OtherDim(dim)
	for sn := range es.Selected {
		if sn == an {
			continue
		}
		sng := sn.AsNodeBase()
		bb := sng.BBox
		var del math32.Vector2
		if useMax {
			del = apos.Sub(bb.Max)
		} else {
			del = apos.Sub(bb.Min)
		}
		del.SetDim(odim, 0)
		sn.ApplyTransform(sv.SVG, sng.DeltaTransform(del, sc, 0, bb.Min))
	}
}

// AlignMin aligns to min coordinate (Left, Top) in bbox
func (sv *SVG) AlignMin(aa AlignAnchors, dim math32.Dims, act string) {
	if !sv.EditState().HasSelected() {
		return
	}
	abb, an := sv.alignAnchorBBox(aa)
	sv.alignImpl(abb.Min, an, false, dim, act)
}

func (sv *SVG) AlignMinAnchor(aa AlignAnchors, dim math32.Dims, act string) {
	if !sv.EditState().HasSelected() {
		return
	}
	abb, an := sv.alignAnchorBBox(aa)
	sv.alignImpl(abb.Max, an, false, dim, act)
}

func (sv *SVG) AlignMax(aa AlignAnchors, dim math32.Dims, act string) {
	if !sv.EditState().HasSelected() {
		return
	}
	abb, an := sv.alignAnchorBBox(aa)
	sv.alignImpl(abb.Max, an, true, dim, act)
}

func (sv *SVG) AlignMaxAnchor(aa AlignAnchors, dim math32.Dims, act string) {
	if !sv.EditState().HasSelected() {
		return
	}
	abb, an := sv.alignAnchorBBox(aa)
	sv.alignImpl(abb.Min, an, true, dim, act)
}

func (sv *SVG) AlignCenter(aa AlignAnchors, dim math32.Dims, act string) {
	es := sv.EditState()
	if !es.HasSelected() {
		return
	}
	abb, an := sv.alignAnchorBBox(aa)
	ctr := abb.Min.Add(abb.Max).MulScalar(0.5)
	sc := math32.Vec2(1, 1)
	odim := math32.OtherDim(dim)
	for sn := range es.Selected {
		if sn == an {
			continue
		}
		sng := sn.AsNodeBase()
		bb := sng.BBox // .Sub(svoff)
		nctr := bb.Min.Add(bb.Max).MulScalar(0.5)
		del := ctr.Sub(nctr)
		del.SetDim(odim, 0)
		sn.ApplyTransform(sv.SVG, sng.DeltaTransform(del, sc, 0, bb.Min))
	}
	sv.UpdateView()
	sv.Canvas.ChangeMade()
}

// GatherAlignPoints gets all the potential points of alignment for objects not
// in selection group
func (sv *SVG) GatherAlignPoints() {
	es := sv.EditState()
	for ap := range BBoxPointsN {
		es.AlignPoints[ap] = make([]math32.Vector2, 0)
	}
	svg.SVGWalkDownNoDefs(sv.Root(), func(n svg.Node, nb *svg.NodeBase) bool {
		if n == sv.Root() || NodeIsLayer(n) {
			return tree.Continue
		}
		if _, issel := es.Selected[n]; issel {
			return tree.Break // go no further into kids
		}
		for ap := range BBoxPointsN {
			es.AlignPoints[ap] = append(es.AlignPoints[ap], ap.PointBox(nb.BBox))
		}
		return tree.Continue
	})
}

// Distribute spaces the selected items (at least three) evenly, as given,
// between the first and the last of them in that direction, which stay.
func (sv *SVG) Distribute(d Distributes) {
	es := sv.EditState()
	if len(es.Selected) < 3 {
		return
	}
	dim := math32.X
	if d >= DistributeTops {
		dim = math32.Y
	}
	// the position of an item to space evenly: an edge or the center
	pos := func(bb math32.Box2) float32 {
		switch d {
		case DistributeLefts, DistributeTops:
			return bb.Min.Dim(dim)
		case DistributeRights, DistributeBottoms:
			return bb.Max.Dim(dim)
		}
		return 0.5 * (bb.Min.Dim(dim) + bb.Max.Dim(dim))
	}
	type item struct {
		n  svg.Node
		bb math32.Box2
	}
	var its []item
	for n := range es.Selected {
		its = append(its, item{n, n.AsNodeBase().BBox})
	}
	slices.SortStableFunc(its, func(a, b item) int {
		if c := cmp.Compare(pos(a.bb), pos(b.bb)); c != 0 {
			return c
		}
		return cmp.Compare(a.n.AsTree().Name, b.n.AsTree().Name)
	})
	sv.UndoSave(d.String(), es.SelectedNamesString())
	n := len(its)
	first, last := its[0], its[n-1]
	gaps := d == DistributeGapsHoriz || d == DistributeGapsVert
	var step, at float32
	if gaps { // the space between them, of which there is the same
		total := float32(0)
		for _, it := range its {
			total += it.bb.Size().Dim(dim)
		}
		step = (last.bb.Max.Dim(dim) - first.bb.Min.Dim(dim) - total) / float32(n-1)
		at = first.bb.Max.Dim(dim) + step
	} else {
		step = (pos(last.bb) - pos(first.bb)) / float32(n-1)
	}
	for i, it := range its[1 : n-1] {
		var del math32.Vector2
		if gaps {
			del.SetDim(dim, at-it.bb.Min.Dim(dim))
			at += it.bb.Size().Dim(dim) + step
		} else {
			del.SetDim(dim, pos(first.bb)+float32(i+1)*step-pos(it.bb))
		}
		nb := it.n.AsNodeBase()
		it.n.ApplyTransform(sv.SVG, nb.DeltaTransform(del, math32.Vec2(1, 1), 0, it.bb.Min))
	}
	sv.Canvas.ChangeMade()
	sv.UpdateView()
}

// Distributes are ways of spacing items evenly.
type Distributes int32 //enums:enum -transform kebab

const (
	// distribute left edges evenly
	DistributeLefts Distributes = iota

	// distribute horizontal centers evenly
	DistributeCenters

	// distribute right edges evenly
	DistributeRights

	// make the horizontal gaps between items the same
	DistributeGapsHoriz

	// distribute top edges evenly
	DistributeTops

	// distribute vertical centers evenly
	DistributeMiddles

	// distribute bottom edges evenly
	DistributeBottoms

	// make the vertical gaps between items the same
	DistributeGapsVert
)

// DistributeIcons are the icons of the ways of distributing items.
var DistributeIcons = map[Distributes]icons.Icon{DistributeLefts: cicons.DistributeLeft, DistributeCenters: cicons.DistributeCenter, DistributeRights: cicons.DistributeRight, DistributeGapsHoriz: cicons.DistributeGapsHoriz, DistributeTops: cicons.DistributeTop, DistributeMiddles: cicons.DistributeMiddle, DistributeBottoms: cicons.DistributeBottom, DistributeGapsVert: cicons.DistributeGapsVert}

// AlignAnchors are ways of anchoring alignment
type AlignAnchors int32 //enums:enum -trim-prefix Align

const (
	// AlignFirst aligns to the first selected item.
	AlignFirst AlignAnchors = iota

	// AlignLast aligns to the last selected item.
	AlignLast

	// AlignDrawing aligns to the drawing (the page).
	AlignDrawing

	// AlignSelectBox aligns to the bounding box of the selection.
	AlignSelectBox
)

// Aligns are ways of aligning items
type Aligns int32 //enums:enum -transform kebab

const (
	// align right edges to left edge of anchor item
	AlignRightAnchor Aligns = iota

	// align left edges
	AlignLeft

	// align horizontal centers
	AlignCenter

	// align right edges
	AlignRight

	// align left edges to right edge of anchor item
	AlignLeftAnchor

	// align left text baseline edges
	AlignBaselineHoriz

	// align bottom edges to top edge of anchor item
	AlignBottomAnchor

	// align top edges
	AlignTop

	// align middle vertical point
	AlignMiddle

	// align bottom edges
	AlignBottom

	// align top edges to bottom edge of anchor item
	AlignTopAnchor

	// align baseline points vertically
	AlignBaselineVert
)

var AlignIcons = map[Aligns]icons.Icon{AlignRightAnchor: cicons.AlignRightAnchor, AlignLeft: cicons.AlignLeft, AlignCenter: cicons.AlignCenter, AlignRight: cicons.AlignRight, AlignLeftAnchor: cicons.AlignLeftAnchor, AlignBaselineHoriz: cicons.AlignBaselineHoriz, AlignBottomAnchor: cicons.AlignBottomAnchor, AlignTop: cicons.AlignTop, AlignMiddle: cicons.AlignMiddle, AlignBottom: cicons.AlignBottom, AlignTopAnchor: cicons.AlignTopAnchor, AlignBaselineVert: cicons.AlignBaselineVert}
