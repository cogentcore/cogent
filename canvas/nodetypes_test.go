// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package canvas

import (
	"image"
	"testing"

	"cogentcore.org/core/core"
	"cogentcore.org/core/events"
	"cogentcore.org/core/math32"
	"cogentcore.org/core/svg"
	"cogentcore.org/core/tree"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ctrlPoint returns the point in the window of the given control point of
// the curve of the node at index i of the edited path.
func ctrlPoint(cv *Canvas, i int, typ Sprites) image.Point {
	pn := cv.EditState.PathNodes[i]
	p := pn.TCp1
	if typ == SpCube2 {
		p = pn.TCp2
	}
	return p.Add(math32.FromPoint(cv.Scene.SceneGeom.Pos)).ToPointRound()
}

// cross returns the cross product of the handles of a node from it: zero
// when they are on a line.
func cross(pt, a, b math32.Vector2) float32 {
	da, db := a.Sub(pt), b.Sub(pt)
	return (da.X*db.Y - da.Y*db.X) / (da.Length() * db.Length())
}

// TestNodeTypes tests the types of the nodes of a path: inferred from
// their handles, or read from its nodetypes; set with the toolbar, which
// makes their handles smooth or symmetric; and keeping them so when a
// handle is dragged, a cusp not.
func TestNodeTypes(t *testing.T) {
	var cp image.Point
	var inLen float32
	runCanvas(t, "node_paths.svg", func(cv *Canvas) {
		p := editPath(t, cv, "path236")
		es := &cv.EditState
		require.Len(t, es.NodeTypes, 5)
		assert.Equal(t, NodeCusp, es.NodeTypes[2], "inferred: a corner")
		smooth := func() *core.FuncButton {
			var bt *core.FuncButton
			cv.modalTools.WalkDown(func(n tree.Node) bool {
				if fb, ok := n.(*core.FuncButton); ok && fb.Text == "Smooth" {
					bt = fb
				}
				return tree.Continue
			})
			require.NotNil(t, bt)
			return bt
		}
		assert.True(t, smooth().IsDisabled(), "no node selected")
		es.NodeSelectAction(2, events.SelectOne)
		cv.SVG.UpdateView()
		assert.False(t, smooth().IsDisabled(), "a node selected: enabled")
		cv.NodeSmooth()
		pns := es.PathNodes
		assert.Equal(t, NodeSmooth, es.NodeTypes[2])
		assert.Equal(t, "ccscc", p.Properties[nodeTypesProperty], "saved as Inkscape has them")
		assert.InDelta(t, 0, cross(pns[2].End, pns[2].Cp2, pns[3].Cp1), 0.001, "on a line")
		assert.Less(t, pns[2].Cp2.Sub(pns[2].End).Dot(pns[3].Cp1.Sub(pns[2].End)), float32(0), "on either side")
		inLen = pns[2].Cp2.Sub(pns[2].End).Length()
		cv.SVG.UpdateView()
		cp = ctrlPoint(cv, 3, SpCube1) // the handle after the selected node
		_, shown := SpriteByName(cv.SVG, SpNodeCtrl, SpCube1, 3)
		assert.True(t, shown, "the handle after a selected node is shown")
	}, unlocked(func(b *core.Body, cv *Canvas) {
		dragMods(b, cp, cp.Add(image.Pt(0, 30)))
		waitHandled(b)
	}), func(cv *Canvas) {
		pns := cv.EditState.PathNodes
		assert.InDelta(t, 0, cross(pns[2].End, pns[2].Cp2, pns[3].Cp1), 0.001, "kept on a line")
		assert.InDelta(t, inLen, pns[2].Cp2.Sub(pns[2].End).Length(), 0.01, "the other at its own length")

		cv.NodeSymmetric()
		pns = cv.EditState.PathNodes
		assert.Equal(t, NodeSymmetric, cv.EditState.NodeTypes[2])
		assert.InDelta(t, pns[2].Cp2.Sub(pns[2].End).Length(), pns[3].Cp1.Sub(pns[2].End).Length(), 0.01, "the same length")
		cv.SVG.UpdateView()
		cp = ctrlPoint(cv, 2, SpCube2)
	}, unlocked(func(b *core.Body, cv *Canvas) {
		dragMods(b, cp, cp.Add(image.Pt(-20, 0)))
		waitHandled(b)
	}), func(cv *Canvas) {
		pns := cv.EditState.PathNodes
		assert.InDelta(t, pns[2].Cp2.Sub(pns[2].End).Length(), pns[3].Cp1.Sub(pns[2].End).Length(), 0.01, "kept the same length")
		assert.InDelta(t, 0, cross(pns[2].End, pns[2].Cp2, pns[3].Cp1), 0.001)

		cv.NodeCusp()
		assert.Equal(t, NodeCusp, cv.EditState.NodeTypes[2])
		cv.SVG.UpdateView()
		cp = ctrlPoint(cv, 3, SpCube1)
	}, unlocked(func(b *core.Body, cv *Canvas) {
		dragMods(b, cp, cp.Add(image.Pt(0, 30)))
		waitHandled(b)
	}), func(cv *Canvas) {
		pns := cv.EditState.PathNodes
		assert.Greater(t, math32.Abs(cross(pns[2].End, pns[2].Cp2, pns[3].Cp1)), float32(0.05), "a corner: apart")
		assert.Equal(t, "CtrlMove", cv.Undo())
	})
}

// TestNodeTypesLines tests smooth nodes next to lines, which their handle
// continues, and the start of a closed path, whose handles are those of
// its close, and node types read from a file.
func TestNodeTypesLines(t *testing.T) {
	var cp image.Point
	runCanvas(t, "nodetypes.svg", func(cv *Canvas) {
		editPath(t, cv, "path701")
		es := &cv.EditState
		assert.Equal(t, NodeSmooth, es.NodeTypes[1], "the curve continues the line")
		es.NodeSelectAction(1, events.SelectOne)
		cv.SVG.UpdateView()
		cp = ctrlPoint(cv, 2, SpCube1)
	}, unlocked(func(b *core.Body, cv *Canvas) {
		dragMods(b, cp, cp.Add(image.Pt(20, 25)))
		waitHandled(b)
	}), func(cv *Canvas) {
		pns := cv.EditState.PathNodes
		assert.InDelta(t, pns[1].End.Y, pns[2].Cp1.Y, 0.01, "stays on the line")
		assert.Greater(t, pns[2].Cp1.X, pns[1].End.X, "beyond its end")

		editPath(t, cv, "path702")
		es := &cv.EditState
		assert.Equal(t, NodeSymmetric, es.NodeTypes[0], "the start, with the handles of its close")
		es.NodeSelectAction(0, events.SelectOne)
		cv.NodeCusp()
		assert.Equal(t, byte(NodeCusp), es.ActivePath.Properties[nodeTypesProperty].(string)[0])
		assert.Equal(t, byte(NodeCusp), es.ActivePath.Properties[nodeTypesProperty].(string)[2], "and its close: the same node")

		editPath(t, cv, "path703")
		assert.Equal(t, []NodeTypes{NodeCusp, NodeSmooth, NodeCusp}, cv.EditState.NodeTypes, "read from the file")
		p := node(t, cv, "path703").(*svg.Path)
		p.Data = p.Data[:len(p.Data)-8] // a node less: stale
		cv.SVG.UpdateView()
		assert.Len(t, p.Properties[nodeTypesProperty], 2, "never stale")
	})
}
