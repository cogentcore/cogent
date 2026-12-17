// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package canvas

import (
	"testing"

	"cogentcore.org/core/core"
	"cogentcore.org/core/events"
	"cogentcore.org/core/events/key"
	"cogentcore.org/core/keymap"
	"cogentcore.org/core/math32"
	"cogentcore.org/core/paint/ppath/intersect"
	"cogentcore.org/core/svg"
	"github.com/stretchr/testify/assert"
)

// vecNear asserts that the given vectors are the same, within 0.01.
func vecNear(t *testing.T, want, got math32.Vector2, msg string) {
	t.Helper()
	assert.InDelta(t, want.X, got.X, 0.01, "%s: want %v, got %v", msg, want, got)
	assert.InDelta(t, want.Y, got.Y, 0.01, "%s: want %v, got %v", msg, want, got)
}

// TestArrowMoves tests moving the selection by the arrow keys: one unit of
// the drawing, Shift: a step of the grid, and undoing it.
func TestArrowMoves(t *testing.T) {
	runCanvas(t, "pathops.svg", func(cv *Canvas) {
		sv := cv.SVG
		selectNodes(t, cv, "rect501", "rect502")
		min := func(name string) math32.Vector2 { return drawingBBox(t, cv, node(t, cv, name)).Min }
		r1, r2 := "rect501", "rect502"
		p1, p2 := min(r1), min(r2)
		core.SendKeyFunction(sv, keymap.MoveRight)
		vecNear(t, p1.Add(math32.Vec2(1, 0)), min(r1), "right")
		vecNear(t, p2.Add(math32.Vec2(1, 0)), min(r2), "right, with its transform")
		core.SendKeyFunction(sv, keymap.MoveUp)
		vecNear(t, p1.Add(math32.Vec2(1, -1)), min(r1), "up")

		_, _, _, sx, _, _ := sv.Root().Paint.Transform.Decompose()
		grid := sv.GridPixels.X / sx // in drawing units, as shown
		assert.GreaterOrEqual(t, grid, sv.Grid)
		core.SendKey(sv, 0, key.CodeDownArrow, key.Shift)
		vecNear(t, p1.Add(math32.Vec2(1, grid-1)), min(r1), "a grid step down")
		core.SendKey(sv, 0, key.CodeLeftArrow, key.Shift)
		vecNear(t, p1.Add(math32.Vec2(1-grid, grid-1)), min(r1), "a grid step left")

		assert.Equal(t, "Move", cv.Undo())
		cv.SSVG().Style()
		vecNear(t, p1.Add(math32.Vec2(1, grid-1)), min(r1), "undone")
		assert.True(t, cv.EditState.Changed)
	})
}

// TestArrowMovesNodes tests moving the selected nodes of the path being
// edited by the arrow keys, which leaves the others.
func TestArrowMovesNodes(t *testing.T) {
	runCanvas(t, "nodeops.svg", func(cv *Canvas) {
		p := editPath(t, cv, "path803")
		es := &cv.EditState
		es.SelectNode(1)
		es.SelectNode(2)
		cv.SVG.UpdateView()
		core.SendKeyFunction(cv.SVG, keymap.MoveDown)
		core.SendKeyFunction(cv.SVG, keymap.MoveLeft)
		assert.Equal(t, "M120 80L159 81L139 121", p.Data.String())
		assert.Same(t, p, es.ActivePath, "still edited")
		assert.Len(t, es.NodeSelect, 2, "still selected")
		assert.Equal(t, "NodeMove", cv.Undo())
		assert.Equal(t, "M120 80L160 81L140 121", node(t, cv, "path803").(*svg.Path).Data.String())
	})
}

// TestDistribute tests spacing items evenly: by their left edges, centers
// and gaps, between the first and last of them, which stay.
func TestDistribute(t *testing.T) {
	runCanvas(t, "distribute.svg", func(cv *Canvas) {
		names := []string{"rect601", "rect602", "rect603", "rect604"}
		var ns []svg.Node
		for _, n := range names {
			ns = append(ns, node(t, cv, n))
		}
		bbs := func() []math32.Box2 {
			var bs []math32.Box2
			for _, n := range ns {
				bs = append(bs, intersect.Bounds(pathIn(n, node(t, cv, "g600"))))
			}
			return bs
		}
		selectNodes(t, cv, names...)
		orig := bbs()

		cv.SVG.Distribute(DistributeLefts)
		bs := bbs()
		for i, x := range []float32{10, 40, 70, 100} { // in the order of their left edges
			assert.InDelta(t, x, bs[i].Min.X, 0.01, "left %d", i)
			assert.InDelta(t, orig[i].Min.Y, bs[i].Min.Y, 0.01, "only horizontally")
		}
		assert.Equal(t, "distribute-lefts", cv.Undo())
		cv.SSVG().Style()
		ns = nil
		for _, n := range names {
			ns = append(ns, node(t, cv, n))
		}
		selectNodes(t, cv, names...)

		cv.SVG.Distribute(DistributeGapsHoriz)
		bs = bbs()
		gap := (bs[3].Max.X - bs[0].Min.X - 10 - 20 - 5 - 30) / 3
		for i := range 3 {
			assert.InDelta(t, gap, bs[i+1].Min.X-bs[i].Max.X, 0.01, "gap %d", i)
		}
		boxNear(t, orig[0], bs[0], "the first stays")
		boxNear(t, orig[3], bs[3], "the last stays")
		cv.Undo()
		cv.SSVG().Style()
		ns = nil
		for _, n := range names {
			ns = append(ns, node(t, cv, n))
		}
		selectNodes(t, cv, names...)

		cv.SVG.Distribute(DistributeMiddles)
		bs = bbs()
		mid := func(b math32.Box2) float32 { return 0.5 * (b.Min.Y + b.Max.Y) }
		// in the order of their middles: rect604 (30), 601 (35), 603 (55), 602 (75)
		ord := []int{3, 0, 2, 1}
		step := (mid(bs[1]) - mid(bs[3])) / 3
		for k, i := range ord {
			assert.InDelta(t, mid(bs[3])+float32(k)*step, mid(bs[i]), 0.01, "middle %d", i)
		}
		assert.InDelta(t, 30, mid(bs[3]), 0.01)
		assert.InDelta(t, 75, mid(bs[1]), 0.01)
		assert.Equal(t, "distribute-middles", cv.Undo())
		cv.SSVG().Style()
		selectNodes(t, cv, names...)

		cv.tabs.SelectTabByName("Align") // by its button
	}, func(cv *Canvas) {
		av := cv.Tab("Align").Child(0).(*AlignView)
		bt := av.Child(3).AsTree().ChildByName(DistributeRights.String()).(*core.Button)
		bt.Send(events.Click)
		assert.Equal(t, DistributeRights.String(), cv.Undo())
	})
}
