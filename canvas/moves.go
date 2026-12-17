// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package canvas

import (
	"cogentcore.org/core/events"
	"cogentcore.org/core/events/key"
	"cogentcore.org/core/keymap"
	"cogentcore.org/core/math32"
)

// arrowMove returns the direction of a move by the arrow key of the given
// event (a unit step), and whether it is a large one (Shift: a step of the
// grid), and false if it is not an arrow key move.
func arrowMove(e events.Event) (math32.Vector2, bool, bool) {
	// Shift+arrows (which the keymap has for other uses): a large step
	var shift key.Modifiers
	shift.SetFlag(true, key.Shift)
	if e.Modifiers() == shift {
		switch e.KeyCode() {
		case key.CodeUpArrow:
			return math32.Vec2(0, -1), true, true
		case key.CodeDownArrow:
			return math32.Vec2(0, 1), true, true
		case key.CodeLeftArrow:
			return math32.Vec2(-1, 0), true, true
		case key.CodeRightArrow:
			return math32.Vec2(1, 0), true, true
		}
	}
	switch keymap.Of(e.KeyChord()) {
	case keymap.MoveUp:
		return math32.Vec2(0, -1), false, true
	case keymap.MoveDown:
		return math32.Vec2(0, 1), false, true
	case keymap.MoveLeft:
		return math32.Vec2(-1, 0), false, true
	case keymap.MoveRight:
		return math32.Vec2(1, 0), false, true
	}
	return math32.Vector2{}, false, false
}

// arrowStep returns the step of an arrow key move, in window coordinates:
// one unit of the drawing, or for a large one, a step of the grid as it is
// shown.
func (sv *SVG) arrowStep(large bool) math32.Vector2 {
	if large {
		sv.UpdateGridPixels()
		return sv.GridPixels
	}
	_, _, _, sx, sy, _ := sv.Root().Paint.Transform.Decompose()
	return math32.Vec2(sx, sy)
}

// ArrowKeyMove moves the selected nodes of the path being edited with the
// node tool, or else the selection, by an arrow key, in the direction of
// the given unit vector: one unit of the drawing, or a step of the grid
// if large (Shift). It returns whether it moved anything.
func (sv *SVG) ArrowKeyMove(dir math32.Vector2, large bool) bool {
	es := sv.EditState()
	dv := dir.Mul(sv.arrowStep(large))
	switch {
	case es.Tool == BezierTool || es.InAction():
		return false
	case es.Tool == NodeTool:
		return sv.moveNodesBy(dv)
	case es.HasSelected():
		sv.moveSelectedBy(dv)
		return true
	}
	return false
}

// moveSelectedBy moves the selected items by the given delta, in window
// coordinates.
func (sv *SVG) moveSelectedBy(dv math32.Vector2) {
	es := sv.EditState()
	sv.UndoSave("Move", es.SelectedNamesString())
	for n := range es.Selected {
		nb := n.AsNodeBase()
		n.ApplyTransform(sv.SVG, nb.DeltaTransform(dv, math32.Vec2(1, 1), 0, nb.BBox.Min))
	}
	sv.Canvas.ChangeMade()
	sv.UpdateView()
	es.DragSelStart(es.DragStartPos) // the selection as it is now, for a drag
}

// moveNodesBy moves the selected nodes of the active path by the given
// delta, in window coordinates, with their handles, as a drag does.
// It returns false if there are none.
func (sv *SVG) moveNodesBy(dv math32.Vector2) bool {
	es := sv.EditState()
	if es.ActivePath == nil || len(es.NodeSelect) == 0 {
		return false
	}
	sv.UndoSave("NodeMove", es.ActivePath.Name)
	es.PathNodesOrig = sv.PathNodes(es.ActivePath)
	dxf := es.ActivePath.DeltaTransform(dv, math32.Vec2(1, 1), 0, math32.Vector2{})
	sprites := sv.SpritesLock()
	for i := range es.NodeSelect {
		sv.PathNodeMove(i, false, dv, dxf)
	}
	fitArcRadii(es.ActivePath.Data, es.PathNodesOrig)
	sprites.Unlock()
	es.PathNodesOrig = nil
	sv.Canvas.ChangeMade()
	sv.UpdateView()
	return true
}
