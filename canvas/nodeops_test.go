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
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestSplitSegment tests splitting each kind of segment in two of the
// same shape.
func TestSplitSegment(t *testing.T) {
	runCanvas(t, "nodeops.svg", func(cv *Canvas) {
		editPath(t, cv, "path801")
		require.Equal(t, []Sprites{SpMoveTo, SpLineTo, SpCubeTo, SpQuadTo, SpArcTo}, cmds(cv))
		p := cv.EditState.ActivePath
		data := p.Data.Clone()
		for i := 1; i < 5; i++ {
			p.Data = data.Clone()
			pn := cv.EditState.PathNodes[i]
			orig := *pn
			const at = 0.3
			sp := splitSegment(pn, at)
			p.Data = append(append(p.Data[:pn.Index:pn.Index], sp...), p.Data[pn.EndIndex():]...)
			pns := cv.SVG.PathNodes(p)
			require.Len(t, pns, 6, "%v split in two", orig.Cmd)
			assert.Equal(t, orig.Cmd, pns[i].Cmd)
			assert.Equal(t, orig.Cmd, pns[i+1].Cmd)
			for _, u := range []float32{0, 0.5, 1} {
				near(t, segPoint(&orig, at*u), segPoint(pns[i], u), orig.Cmd.String()+" first half")
				near(t, segPoint(&orig, at+(1-at)*u), segPoint(pns[i+1], u), orig.Cmd.String()+" second half")
			}
		}
	})
}

// TestNodeOps tests adding a node with a double click on a segment,
// selecting nodes with a box, clicking on the path and off it, and making
// a segment a line.
func TestNodeOps(t *testing.T) {
	var on, from, to, off image.Point
	runCanvas(t, "nodeops.svg", func(cv *Canvas) {
		editPath(t, cv, "path801")
		pn := cv.EditState.PathNodes[2] // the curve
		on = cv.SVG.windowPoint(cv.EditState.ActivePath, segPoint(pn, 0.5))
	}, unlocked(func(b *core.Body, cv *Canvas) {
		click(b, on)
		waitHandled(b)
		click(b, on) // a double click
		waitHandled(b)
	}), func(cv *Canvas) {
		es := &cv.EditState
		require.Equal(t, []Sprites{SpMoveTo, SpLineTo, SpCubeTo, SpCubeTo, SpQuadTo, SpArcTo}, cmds(cv), "split")
		assert.Equal(t, []int{2}, es.NodeSelectedList(), "the new node selected")
		near(t, math32.FromPoint(on), es.PathNodes[2].TEnd.Add(math32.FromPoint(cv.Scene.SceneGeom.Pos)), "where clicked")
		assert.Equal(t, "NodeAdd", cv.Undo())
		cv.SVG.UpdateView()

		editPath(t, cv, "path801")
		pns := es.PathNodes
		p := es.ActivePath
		from = cv.SVG.windowPoint(p, pns[1].End.Sub(math32.Vec2(3, 8)))
		to = cv.SVG.windowPoint(p, pns[2].End.Add(math32.Vec2(3, 3)))
	}, unlocked(func(b *core.Body, cv *Canvas) {
		dragMods(b, from, to)
		waitHandled(b)
	}), func(cv *Canvas) {
		es := &cv.EditState
		assert.Equal(t, []int{1, 2}, es.NodeSelectedList(), "the nodes in the box")
		assert.NotNil(t, es.ActivePath, "still edited")

		cv.NodeToLine()
		assert.Equal(t, []Sprites{SpMoveTo, SpLineTo, SpLineTo, SpQuadTo, SpArcTo}, cmds(cv), "a line")
		on = cv.SVG.windowPoint(es.ActivePath, segPoint(es.PathNodes[3], 0.5))
		off = cv.SVG.windowPoint(es.ActivePath, math32.Vec2(100, 140))
	}, unlocked(func(b *core.Body, cv *Canvas) {
		click(b, on) // on the path: its nodes unselected
		waitHandled(b)
	}), func(cv *Canvas) {
		assert.NotNil(t, cv.EditState.ActivePath, "still edited")
		assert.False(t, cv.EditState.HasNodeSelected())
	}, unlocked(func(b *core.Body, cv *Canvas) {
		click(b, off)
		waitHandled(b)
	}), func(cv *Canvas) {
		assert.Nil(t, cv.EditState.ActivePath, "a click off it ends its editing")
	})
}

// subpaths returns the commands of each subpath of the edited path.
func subpaths(cv *Canvas) [][]Sprites {
	var ss [][]Sprites
	for _, c := range cmds(cv) {
		if c == SpMoveTo {
			ss = append(ss, nil)
		}
		ss[len(ss)-1] = append(ss[len(ss)-1], c)
	}
	return ss
}

// TestJoinNodes tests joining the ends of two subpaths, into one node and
// with a line, in either direction, and the ends of one, which closes it.
func TestJoinNodes(t *testing.T) {
	runCanvas(t, "nodeops.svg", func(cv *Canvas) {
		es := &cv.EditState
		sel := func(name string, nodes ...int) {
			editPath(t, cv, name)
			for _, i := range nodes {
				es.NodeSelectAction(i, events.ExtendOne)
			}
		}
		sel("path802", 0)
		assert.False(t, cv.joinEnabled(), "one node")
		sel("path802", 1, 2) // the end of one, the start of the other
		require.True(t, cv.joinEnabled())
		cv.JoinNodes()
		assert.Equal(t, [][]Sprites{{SpMoveTo, SpLineTo, SpLineTo}}, subpaths(cv), "one")
		pns := es.PathNodes
		near(t, math32.Vec2(55, 80), pns[1].End, "halfway")
		assert.Equal(t, []int{1}, es.NodeSelectedList(), "the joined node")
		cv.Undo()

		sel("path802", 1, 2)
		cv.JoinWithSegment()
		assert.Equal(t, [][]Sprites{{SpMoveTo, SpLineTo, SpLineTo, SpLineTo}}, subpaths(cv), "with a line")
		near(t, math32.Vec2(60, 80), es.PathNodes[2].End, "to the start of the other")
		cv.Undo()

		sel("path802", 0, 2) // both starts: one is reversed
		cv.JoinNodes()
		require.Equal(t, [][]Sprites{{SpMoveTo, SpLineTo, SpLineTo}}, subpaths(cv))
		pns = es.PathNodes
		near(t, math32.Vec2(50, 80), pns[0].End, "from the end of the first")
		near(t, math32.Vec2(35, 80), pns[1].End, "halfway")
		near(t, math32.Vec2(100, 80), pns[2].End, "to the end of the other")
		cv.Undo()

		sel("path803", 0, 2) // the ends of one: closed
		cv.JoinNodes()
		pns = es.PathNodes
		assert.Equal(t, SpClose, pns[len(pns)-1].Cmd, "closed")
		near(t, math32.Vec2(130, 100), pns[0].End, "the start halfway")
		assert.Equal(t, 2, cv.SVG.pathNodeCount(es.ActivePath), "two nodes, joined by the close")
		assert.Equal(t, []int{0}, es.NodeSelectedList(), "the joined node")
		assert.False(t, cv.joinEnabled(), "closed: no ends")
		cv.Undo()

		sel("path803", 0, 1)
		assert.False(t, cv.joinEnabled(), "not both ends")
	})
}
