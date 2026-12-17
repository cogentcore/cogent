// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package canvas

import (
	"image"
	"strings"
	"testing"

	"cogentcore.org/core/base/reflectx"
	"cogentcore.org/core/core"
	"cogentcore.org/core/events/key"
	"cogentcore.org/core/math32"
	"cogentcore.org/core/paint/ppath"
	"cogentcore.org/core/svg"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// drawingPoint returns the point in the window of the given point of the
// drawing (in the coordinates of its layers).
func drawingPoint(t *testing.T, cv *Canvas, pt math32.Vector2) image.Point {
	t.Helper()
	xf := node(t, cv, "g900").AsNodeBase().ParentTransform(true)
	return xf.MulPoint(pt).Add(math32.FromPoint(cv.Scene.SceneGeom.Pos)).ToPointRound()
}

// arcEndPoint returns the point in the window of the given end of the
// given arc.
func arcEndPoint(t *testing.T, cv *Canvas, p *svg.Path, end arcEnd) image.Point {
	t.Helper()
	_, a, ok := isArc(p)
	require.True(t, ok, "an arc: %s", p.Data.ToSVG())
	return arcEndPos(p, &a, end).Add(math32.FromPoint(cv.Scene.SceneGeom.Pos)).ToPointRound()
}

// windowPoint returns the point in the window of the given point in the
// coordinates of the given node.
func (sv *SVG) windowPoint(n svg.Node, pt math32.Vector2) image.Point {
	return n.AsNodeBase().ParentTransform(true).MulPoint(pt).Add(math32.FromPoint(sv.Scene.SceneGeom.Pos)).ToPointRound()
}

// newArc returns the path that the arc tool drew last: the selected one.
func newArc(t *testing.T, cv *Canvas) *svg.Path {
	t.Helper()
	sl := cv.EditState.SelectedList(reflectx.Ascending)
	require.Len(t, sl, 1)
	p, ok := sl[0].(*svg.Path)
	require.True(t, ok)
	return p
}

// TestArcTool tests drawing arcs with the arc tool, with the settings of
// its toolbar, and of circles with Control; dragging their ends, onto each
// other for the whole ellipse, and from there open again; changing their
// type and angles with the toolbar; saving them as Inkscape arcs; the
// ellipse tool, which draws ellipses still; and undoing.
func TestArcTool(t *testing.T) {
	var from, to, end, start, quarter image.Point
	var p *svg.Path
	npaths := 0
	runCanvas(t, "arcs.svg", func(cv *Canvas) {
		cv.SetTool(ArcTool)
		assert.Contains(t, status(cv), ToolHelpMap[ArcTool])
		npaths = count[*svg.Path](cv)
		from = drawingPoint(t, cv, math32.Vec2(270, 170))
		to = drawingPoint(t, cv, math32.Vec2(370, 230))
	}, unlocked(func(b *core.Body, cv *Canvas) {
		dragMods(b, from, to)
		waitHandled(b)
	}), func(cv *Canvas) {
		assert.Equal(t, npaths+1, count[*svg.Path](cv), "a new path")
		p = newArc(t, cv)
		_, a, ok := isArc(p)
		require.True(t, ok)
		assert.Equal(t, svg.ArcOpen, a.Type)
		assert.InDelta(t, 0, a.Start, 0.001, "the angles of the toolbar")
		assert.InDelta(t, 1.5*math32.Pi, a.End, 0.001)
		assert.InDelta(t, 320, a.Center.X, 2, "in the box of the drag")
		assert.InDelta(t, 200, a.Center.Y, 2)
		assert.InDelta(t, 50, a.Radius.X, 2)
		assert.InDelta(t, 30, a.Radius.Y, 2)
		assert.Equal(t, "arc", p.Properties["sodipodi:type"])
		sp, ok := SpriteByName(cv.SVG, SpArc, SpNone, 0)
		require.True(t, ok, "the handles are shown")
		assert.True(t, sp.Active)
		assert.Equal(t, cv.SVG.selectedArcs(), []*svg.Path{p})

		end = arcEndPoint(t, cv, p, arcEndAngle)
		start = arcEndPoint(t, cv, p, arcStart)
	}, unlocked(func(b *core.Body, cv *Canvas) {
		dragMods(b, end, start) // onto the start: whole
		waitHandled(b)
	}), func(cv *Canvas) {
		_, a, ok := isArc(p)
		require.True(t, ok)
		assert.True(t, a.Whole(), "the whole ellipse: %s", p.Data.ToSVG())
		assert.Equal(t, as(cv).Start, as(cv).End, "the toolbar shows it")
		quarter = cv.SVG.windowPoint(p, a.Point(math32.Pi/2+0.05)) // near 90°
		start = arcEndPoint(t, cv, p, arcStart)
	}, unlocked(func(b *core.Body, cv *Canvas) {
		dragMods(b, start, quarter, key.Control) // its end opens it
		waitHandled(b)
	}), func(cv *Canvas) {
		_, a, ok := isArc(p)
		require.True(t, ok)
		assert.False(t, a.Whole(), "open again")
		assert.InDelta(t, 0, a.Start, 0.001)
		assert.InDelta(t, math32.Pi/2, a.End, 0.001, "a quarter, in 15° steps")

		as(cv).Type = svg.ArcSlice // with the toolbar
		cv.ApplyArcSettings()
		_, a, ok = isArc(p)
		require.True(t, ok)
		assert.Equal(t, svg.ArcSlice, a.Type)
		assert.Equal(t, "slice", p.Properties["sodipodi:arc-type"])
		as(cv).Start, as(cv).End = 90, 180
		cv.ApplyArcSettings()
		_, a, _ = isArc(p)
		assert.InDelta(t, math32.Pi/2, a.Start, 0.001)
		assert.InDelta(t, math32.Pi, a.End, 0.001)
		assert.Equal(t, svg.ArcSlice, a.Type)

		out := cv.SSVG().XMLString()
		el := out[strings.Index(out, `id="`+p.Name+`"`):]
		el = el[:strings.Index(el, ">")]
		assert.Contains(t, el, `sodipodi:type="arc"`, "an Inkscape arc")
		assert.Contains(t, el, `sodipodi:arc-type="slice"`)
		assert.Regexp(t, `sodipodi:cx="3(19\.9|20\.0)`, el, "its center")
		assert.Regexp(t, `d="[^"]*A[0-9]`, el, "of arcs")
		assert.NotContains(t, el, "sodipodi:type:", "not in its style")

		cv.ArcWhole()
		_, a, _ = isArc(p)
		assert.True(t, a.Whole())
		assert.Equal(t, svg.ArcSlice, a.Type, "a whole slice is one still")
		cv.SVG.UpdateView()
		assert.Equal(t, "ArcSettings", cv.Undo())
		cv.SVG.UpdateView()
		_, a, _ = isArc(node(t, cv, p.Name).(*svg.Path))
		assert.False(t, a.Whole(), "undone")
		cv.EditState.ResetSelected()
		cv.SVG.UpdateSelect()
		from = drawingPoint(t, cv, math32.Vec2(270, 20))
		to = drawingPoint(t, cv, math32.Vec2(300, 40))
	}, unlocked(func(b *core.Body, cv *Canvas) {
		dragMods(b, from, to, key.Control) // a circle
		waitHandled(b)
	}), func(cv *Canvas) {
		_, a, ok := isArc(newArc(t, cv))
		require.True(t, ok)
		assert.InDelta(t, a.Radius.X, a.Radius.Y, 0.01, "a circle")
		assert.Equal(t, svg.ArcSlice, a.Type, "as the toolbar is")
		for s := newArc(t, cv).Data.Scanner(); s.Scan(); {
			assert.NotEqual(t, ppath.CubeTo, s.Cmd(), "arcs, not curves")
		}
		cv.SetTool(EllipseTool)
		from = drawingPoint(t, cv, math32.Vec2(30, 20))
		to = drawingPoint(t, cv, math32.Vec2(80, 40))
		npaths = count[*svg.Path](cv)
	}, unlocked(func(b *core.Body, cv *Canvas) {
		dragMods(b, from, to)
		waitHandled(b)
	}), func(cv *Canvas) {
		assert.Equal(t, 1, count[*svg.Ellipse](cv), "the ellipse tool draws an ellipse")
		assert.Equal(t, npaths, count[*svg.Path](cv))
	})
}

// as returns the arc settings of the canvas.
func as(cv *Canvas) *ArcSettings {
	return &cv.ArcSettings
}

// TestArcDoubleClick tests that a double click on an arc with the select
// tool edits it with the arc tool.
func TestArcDoubleClick(t *testing.T) {
	runCanvas(t, "arcs.svg", func(cv *Canvas) {
		cv.SetTool(SelectTool)
		p := node(t, cv, "path902").(*svg.Path)
		cv.EditState.ResetSelected()
		cv.EditState.Select(p)
		cv.SVG.UpdateSelect()
		_, _, ok := isArc(p)
		require.True(t, ok, "a slice of a file is an arc")
	}, unlocked(func(b *core.Body, cv *Canvas) {
		p := node(t, cv, "path902").(*svg.Path)
		pt := cv.SVG.windowPoint(p, math32.Vec2(280, 120)) // inside the slice
		click(b, pt)
		waitHandled(b)
		click(b, pt)
		waitHandled(b)
	}), func(cv *Canvas) {
		assert.Equal(t, ArcTool, cv.EditState.Tool)
		assert.Equal(t, []*svg.Path{node(t, cv, "path902").(*svg.Path)}, cv.SVG.selectedArcs())
	})
}

// TestArcNodeDragReach tests that the radii of an arc whose start is
// dragged with the node tool beyond their reach are scaled up, as SVG
// does: the data of a path must have arcs that reach, or they are drawn
// wrongly (with a line to their end).
func TestArcNodeDragReach(t *testing.T) {
	var from, to, start image.Point
	var name string
	var rx, ry float32
	runCanvas(t, "arcs.svg", func(cv *Canvas) {
		cv.SetTool(ArcTool)
		from = drawingPoint(t, cv, math32.Vec2(270, 170))
		to = drawingPoint(t, cv, math32.Vec2(370, 230))
	}, unlocked(func(b *core.Body, cv *Canvas) {
		dragMods(b, from, to)
		waitHandled(b)
	}), func(cv *Canvas) {
		p := newArc(t, cv)
		name = p.Name
		_, a, ok := isArc(p)
		require.True(t, ok)
		rx, ry = a.Radius.X, a.Radius.Y
		editPath(t, cv, name)
		start = cv.SVG.windowPoint(p, cv.EditState.PathNodes[0].End)
	}, unlocked(func(b *core.Body, cv *Canvas) {
		dragMods(b, start, start.Add(image.Pt(300, 120)))
		waitHandled(b)
	}), func(cv *Canvas) {
		p := node(t, cv, name).(*svg.Path)
		pns := cv.SVG.PathNodes(p)
		require.Len(t, pns, 2, p.Data.ToSVG())
		arc := pns[1].Arc
		assert.LessOrEqual(t, ppath.EllipseRadiiCorrection(arc.Start, arc.Rx, arc.Ry, arc.Phi, arc.End), float32(1.0001), "it reaches: %s", p.Data.ToSVG())
		assert.Greater(t, arc.Rx, rx, "scaled up")
		assert.InDelta(t, rx/ry, arc.Rx/arc.Ry, 0.01, "in proportion")
	})
}

// TestArcToolClick tests that a click with the arc tool on an arc that is
// not selected selects it, to edit it: its handles are shown.
func TestArcToolClick(t *testing.T) {
	runCanvas(t, "arcs.svg", func(cv *Canvas) {
		cv.SetTool(ArcTool)
		cv.EditState.ResetSelected()
		cv.SVG.UpdateSelect()
	}, unlocked(func(b *core.Body, cv *Canvas) {
		p := node(t, cv, "path902").(*svg.Path)
		click(b, cv.SVG.windowPoint(p, math32.Vec2(280, 120))) // inside the slice
		waitHandled(b)
	}), func(cv *Canvas) {
		assert.Equal(t, ArcTool, cv.EditState.Tool)
		assert.Equal(t, []*svg.Path{node(t, cv, "path902").(*svg.Path)}, cv.SVG.selectedArcs())
		sp, ok := SpriteByName(cv.SVG, SpArc, SpNone, 0)
		require.True(t, ok, "the handles")
		assert.True(t, sp.Active, "shown")
	})
}
