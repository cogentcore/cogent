// Copyright (c) 2021, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package canvas

import (
	"cogentcore.org/cogent/canvas/cicons"
	"cogentcore.org/core/base/reflectx"
	"cogentcore.org/core/core"
	"cogentcore.org/core/events"
	"cogentcore.org/core/icons"
	"cogentcore.org/core/styles"
	"cogentcore.org/core/styles/states"
	"cogentcore.org/core/styles/units"
	"cogentcore.org/core/svg"
	"cogentcore.org/core/tree"
)

// Tools are the drawing tools
type Tools int //enums:enum

const (
	SelectTool Tools = iota
	SelBoxTool
	NodeTool
	RectTool
	EllipseTool
	BezierTool
	TextTool

	// PickerTool picks the fill or stroke of an item, which it applies as
	// a fill or stroke to others (see [Canvas.PickPaint]).
	PickerTool

	// GradientTool edits the gradients of the selection with handles on
	// them: their axes, radii and stops (see [SVG.GradientPress]).
	GradientTool

	// ArcTool draws arcs of ellipses, and edits the ends of the selected
	// arcs with handles on them (see [SVG.ArcPress]).
	ArcTool
)

// ToolDoesBasicSelect returns true if tool should do select for clicks
func ToolDoesBasicSelect(tl Tools) bool {
	return tl != SelectTool && tl != NodeTool && tl != SelBoxTool && tl != PickerTool && tl != GradientTool && tl != ArcTool
}

// toolKeepsSelection returns whether the given tool keeps the selection
// when another tool is chosen, and whether choosing it keeps the selection:
// the select tools, the color picker, which applies to the selection, and
// the gradient tool, which edits the gradients of the selection, and the
// arc tool, which edits the selected arcs.
func toolKeepsSelection(tl Tools) bool {
	return tl == SelectTool || tl == SelBoxTool || tl == PickerTool || tl == GradientTool || tl == ArcTool
}

// ToolDrawsByDrag returns whether the given tool draws a new element by
// dragging: a press with it does not select what is under it, which a
// click without a drag does instead.
func ToolDrawsByDrag(tl Tools) bool {
	return tl == RectTool || tl == EllipseTool || tl == TextTool
}

// ToolHelpMap contains a set of help strings for different tools.
var ToolHelpMap = map[Tools]string{
	SelectTool:   "Click to select items: keep clicking to go deeper",
	SelBoxTool:   "Drag a box to select elements within",
	NodeTool:     "Click to select a path to edit <b>Alt</b> = only move node, not control points, <b>Ctrl</b> = constrain to axis with smallest delta",
	RectTool:     "Drag to add a new rectangle <b>Ctrl</b> = square",
	EllipseTool:  "Drag to add a new ellipse <b>Ctrl</b> = circle",
	ArcTool:      "Drag to add a new arc of an ellipse (<b>Ctrl</b> = of a circle), with the angles and type of the toolbar; drag the ends of the selected arcs to change their angles (<b>Ctrl</b> = in 15° steps), onto each other for the whole ellipse",
	PickerTool:   "Click to pick the fill or stroke of an item (its stroke if you click on it): <b>Alt</b>+click applies it as a fill, <b>Shift</b>+click as a stroke, to the selection if within it",
	GradientTool: "Drag across an item to give it a gradient (<b>Shift</b> = its stroke, <b>Ctrl</b> = angles in 15° steps); drag the handles of the selection to move its axis, radii and stops; click a stop to edit its color in the Paint panel (<b>Alt</b>+click applies the color picked with the picker); double-click the line to add a stop, <b>Delete</b> deletes the selected one",
	BezierTool:   "Click to add points (don't drag) <b>Alt</b> = add curve nodes, otherwise lines; click the first point to close (<b>Alt</b> = by a curve), <b>Enter</b> or click the last point when done, <b>Esc</b> to erase",
}

// SetTool sets the current active tool
func (cv *Canvas) SetTool(tl Tools) {
	es := &cv.EditState
	if es.Tool == tl {
		cv.tools.Restyle()
		return
	}
	if es.Tool == BezierTool {
		cv.SVG.EndActivePath()
	}
	switch {
	case es.Tool == NodeTool && toolKeepsSelection(tl): // keeps the selected object
		es.ResetSelectedNodes()
	case toolKeepsSelection(es.Tool) && tl == NodeTool:
		cv.keepFirstSelected()
	case !toolKeepsSelection(es.Tool):
		es.ResetSelected()
		es.ResetSelectedNodes()
	}
	cv.EditState.Tool = tl
	cv.gradStop = nil
	cv.SetStatus(" " + ToolHelpMap[tl])
	cv.tools.Restyle()
	cv.tools.Restyle() // needs 2 for some reason
	cv.SVG.UpdateSelect()
	cv.SVG.InactivateAlignSprites()
	if tl == TextTool {
		cv.tabs.SelectTabByName("Text")
	}
	cv.modalTools.Update()
}

func (cv *Canvas) MakeTools(p *tree.Plan) {
	tree.Add(p, func(w *core.Button) {
		w.SetIcon(icons.ArrowSelectorTool).SetShortcut("S")
		w.SetTooltip("Select, move, and resize objects")
		w.OnClick(func(e events.Event) {
			cv.SetTool(SelectTool)
		})
		w.Styler(func(s *styles.Style) {
			s.IconSize.Set(units.Em(1.3))
			s.SetState(cv.EditState.Tool == SelectTool, states.Selected)
		})
	})
	tree.Add(p, func(w *core.Button) {
		w.SetIcon(icons.Select).SetShortcut("B")
		w.SetTooltip("Select by dragging a box around items")
		w.OnClick(func(e events.Event) {
			cv.SetTool(SelBoxTool)
		})
		w.Styler(func(s *styles.Style) {
			s.IconSize.Set(units.Em(1.3))
			s.SetState(cv.EditState.Tool == SelBoxTool, states.Selected)
		})
	})
	tree.Add(p, func(w *core.Button) {
		w.SetIcon(cicons.ToolNode).SetShortcut("N")
		w.SetTooltip("Select and move node points within paths")
		w.OnClick(func(e events.Event) {
			cv.SetTool(NodeTool)
		})
		w.Styler(func(s *styles.Style) {
			s.IconSize.Set(units.Em(1.3))
			s.SetState(cv.EditState.Tool == NodeTool, states.Selected)
		})
	})
	tree.Add(p, func(w *core.Button) {
		w.SetIcon(icons.Rectangle).SetShortcut("R")
		w.SetTooltip("Create rectangles and squares")
		w.OnClick(func(e events.Event) {
			cv.SetTool(RectTool)
		})
		w.Styler(func(s *styles.Style) {
			s.IconSize.Set(units.Em(1.3))
			s.SetState(cv.EditState.Tool == RectTool, states.Selected)
		})
	})
	tree.Add(p, func(w *core.Button) {
		w.SetIcon(icons.Circle).SetShortcut("E")
		w.SetTooltip("Create circles and ellipses")
		w.OnClick(func(e events.Event) {
			cv.SetTool(EllipseTool)
		})
		w.Styler(func(s *styles.Style) {
			s.IconSize.Set(units.Em(1.3))
			s.SetState(cv.EditState.Tool == EllipseTool, states.Selected)
		})
	})
	tree.Add(p, func(w *core.Button) {
		w.SetIcon(cicons.ToolArc).SetShortcut("A")
		w.SetTooltip("Create arcs of circles and ellipses (open, slices or chords), and change the angles of their ends")
		w.OnClick(func(e events.Event) {
			cv.SetTool(ArcTool)
		})
		w.Styler(func(s *styles.Style) {
			s.IconSize.Set(units.Em(1.3))
			s.SetState(cv.EditState.Tool == ArcTool, states.Selected)
		})
	})
	tree.Add(p, func(w *core.Button) {
		w.SetIcon(icons.LineCurve).SetShortcut("D")
		w.SetTooltip("Draw using bezier curves (straight lines and curves with control points)")
		w.OnClick(func(e events.Event) {
			cv.SetTool(BezierTool)
		})
		w.Styler(func(s *styles.Style) {
			s.IconSize.Set(units.Em(1.3))
			s.SetState(cv.EditState.Tool == BezierTool, states.Selected)
		})
	})
	tree.Add(p, func(w *core.Button) {
		w.SetIcon(cicons.ToolText).SetShortcut("T")
		w.SetTooltip("Add and edit text")
		w.OnClick(func(e events.Event) {
			cv.SetTool(TextTool)
		})
		w.Styler(func(s *styles.Style) {
			s.IconSize.Set(units.Em(1.3))
			s.SetState(cv.EditState.Tool == TextTool, states.Selected)
		})
	})
	tree.Add(p, func(w *core.Button) {
		w.SetIcon(icons.Colorize).SetShortcut("I")
		w.SetTooltip("Pick the fill or stroke of an item, and apply it to others: Alt+click as a fill, Shift+click as a stroke")
		w.OnClick(func(e events.Event) {
			cv.SetTool(PickerTool)
		})
		w.Styler(func(s *styles.Style) {
			s.IconSize.Set(units.Em(1.3))
			s.SetState(cv.EditState.Tool == PickerTool, states.Selected)
		})
	})
	tree.Add(p, func(w *core.Button) {
		w.SetIcon(icons.Gradient).SetShortcut("G")
		w.SetTooltip("Edit the gradients of the selection: drag across an item for a new one (Shift: its stroke), drag the handles to move the axis, radii and stops, click a stop to set its color, double-click the line to add one")
		w.OnClick(func(e events.Event) {
			cv.SetTool(GradientTool)
		})
		w.Styler(func(s *styles.Style) {
			s.IconSize.Set(units.Em(1.3))
			s.SetState(cv.EditState.Tool == GradientTool, states.Selected)
		})
	})
}

// keepFirstSelected keeps only the first selected object selected, for the
// node tool, and makes it the path whose nodes are edited, if it is one.
func (cv *Canvas) keepFirstSelected() {
	es := &cv.EditState
	es.ResetSelectedNodes()
	es.ActivePath = nil
	sls := es.SelectedList(reflectx.Ascending)
	if len(sls) == 0 {
		return
	}
	first := sls[0]
	es.ResetSelected()
	es.Select(first)
	if fsn := svg.FirstNonGroupNode(first); fsn != nil {
		if p, ok := fsn.(*svg.Path); ok {
			es.ActivePath = p
		}
	}
}
