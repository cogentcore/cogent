// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package canvas

import (
	"testing"

	"cogentcore.org/core/base/reflectx"
	"cogentcore.org/core/math32"
	"cogentcore.org/core/paint/ppath"
	"cogentcore.org/core/paint/ppath/intersect"
	"cogentcore.org/core/svg"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// drawingBBox returns the bounding box of the given node in the drawing:
// that of its path in the coordinates of its layer.
func drawingBBox(t *testing.T, cv *Canvas, n svg.Node) math32.Box2 {
	t.Helper()
	return intersect.Bounds(pathIn(n, node(t, cv, "g500")))
}

// boxNear asserts that the given boxes are the same, within 0.5.
func boxNear(t *testing.T, want, got math32.Box2, msg string) {
	t.Helper()
	for _, d := range []float32{want.Min.X - got.Min.X, want.Min.Y - got.Min.Y, want.Max.X - got.Max.X, want.Max.Y - got.Max.Y} {
		assert.InDelta(t, 0, d, 0.5, "%s: want %v, got %v", msg, want, got)
	}
}

// selectedPath returns the one selected item, a path.
func selectedPath(t *testing.T, cv *Canvas) *svg.Path {
	t.Helper()
	sl := cv.EditState.SelectedList(reflectx.Ascending)
	require.Len(t, sl, 1)
	p, ok := sl[0].(*svg.Path)
	require.True(t, ok)
	return p
}

// TestPathBooleans tests the union, difference, intersection and
// exclusion of two rectangles, one with a transform, which make a path in
// the place and style of the bottom one, and undoing them.
func TestPathBooleans(t *testing.T) {
	runCanvas(t, "pathops.svg", func(cv *Canvas) {
		check := func(name string, op func(), want math32.Box2, in, out math32.Vector2) {
			cv.SSVG().Style() // (after an undo, as rendering does)
			lay := node(t, cv, "g500")
			selectNodes(t, cv, "rect501", "rect502")
			op()
			p := selectedPath(t, cv)
			assert.Equal(t, 0, count[*svg.Rect](cv), name+": replaced")
			assert.Equal(t, 0, p.IndexInParent(), name+": in the place of the bottom one")
			assert.Equal(t, lay, p.Parent, name)
			assert.Equal(t, "#ff0000", p.Properties["fill"], name+": its style")
			boxNear(t, want, drawingBBox(t, cv, p), name)
			cv.SVG.UpdateView()
			xf := lay.AsNodeBase().ParentTransform(true)
			assert.True(t, svg.ContainsPoint(p, xf.MulPoint(in), 0), name+": in")
			assert.False(t, svg.ContainsPoint(p, xf.MulPoint(out), 0), name+": out")
			assert.Equal(t, name, cv.Undo())
			cv.SVG.UpdateView()
			assert.Equal(t, 2, count[*svg.Rect](cv), name+": undone")
		}
		overlap, left, right := math32.Vec2(35, 30), math32.Vec2(15, 30), math32.Vec2(65, 30)
		check("Union", cv.PathUnion, math32.B2(10, 10, 70, 50), left, math32.Vec2(5, 5))
		check("Union", cv.PathUnion, math32.B2(10, 10, 70, 50), right, math32.Vec2(5, 5))
		check("Union", cv.PathUnion, math32.B2(10, 10, 70, 50), overlap, math32.Vec2(5, 5))
		check("Difference", cv.PathDifference, math32.B2(10, 10, 30, 50), left, overlap)
		check("Intersection", cv.PathIntersection, math32.B2(30, 10, 50, 50), overlap, left)
		check("Exclusion", cv.PathExclusion, math32.B2(10, 10, 70, 50), right, overlap)
	})
}

// TestPathCombine tests combining shapes into one path, and breaking it
// apart, and reversing a path.
func TestPathCombine(t *testing.T) {
	runCanvas(t, "pathops.svg", func(cv *Canvas) {
		selectNodes(t, cv, "rect502", "path503")
		cv.PathCombine()
		p := selectedPath(t, cv)
		assert.Len(t, p.Data.Split(), 3, "all of their subpaths")
		assert.Equal(t, "#0000ff", p.Properties["fill"], "the style of the bottom one")
		boxNear(t, math32.B2(30, 10, 190, 50), drawingBBox(t, cv, p), "all of them")
		assert.Equal(t, 1, count[*svg.Rect](cv))

		cv.PathBreakApart()
		sl := cv.EditState.SelectedListDepth(cv.SVG, reflectx.Ascending)
		require.Len(t, sl, 3, "a path for each")
		boxNear(t, math32.B2(30, 10, 70, 50), drawingBBox(t, cv, sl[0]), "the rectangle, in its place")
		boxNear(t, math32.B2(150, 10, 190, 50), drawingBBox(t, cv, sl[2]), "the last triangle")
		for _, n := range sl {
			assert.Equal(t, "#0000ff", n.AsTree().Properties["fill"])
		}
		assert.Equal(t, "BreakApart", cv.Undo())
		cv.SSVG().Style()

		selectNodes(t, cv, "path504")
		cv.PathReverse()
		p = node(t, cv, "path504").(*svg.Path)
		assert.Equal(t, math32.Vec2(120, 100), p.Data.StartPos(), "reversed")
		assert.Equal(t, math32.Vec2(20, 100), p.Data.Pos())
	})
}

// TestStrokeToPath tests making paths of the strokes of a line, which is
// replaced, and of a filled circle, which keeps its fill.
func TestStrokeToPath(t *testing.T) {
	runCanvas(t, "pathops.svg", func(cv *Canvas) {
		selectNodes(t, cv, "path504", "circle505")
		cv.PathStrokeToPath()
		assert.Nil(t, cv.SSVG().FindNamedElement("path504"), "the line, replaced")
		circ := node(t, cv, "circle505")
		assert.Equal(t, "none", circ.AsTree().Properties["stroke"], "the circle keeps its fill, without its stroke")
		sl := cv.EditState.SelectedListDepth(cv.SVG, reflectx.Ascending)
		require.Len(t, sl, 3)
		line := sl[0].(*svg.Path)
		assert.Equal(t, "#008000", line.Properties["fill"], "filled with its stroke color")
		assert.Equal(t, 0.5, toFloat(line.Properties["fill-opacity"]), "and opacity")
		assert.Equal(t, "none", line.Properties["stroke"])
		boxNear(t, math32.B2(20, 95, 120, 105), drawingBBox(t, cv, line), "its outline")
		ring := sl[2].(*svg.Path)
		assert.Equal(t, circ.AsTree().IndexInParent()+1, ring.IndexInParent(), "over the circle")
		boxNear(t, math32.B2(138, 78, 182, 122), drawingBBox(t, cv, ring), "the ring")
		cv.SVG.UpdateView()
		xf := node(t, cv, "g500").AsNodeBase().ParentTransform(true)
		assert.False(t, svg.ContainsPoint(ring, xf.MulPoint(math32.Vec2(160, 100)), 0), "a ring: not its middle")
		assert.True(t, svg.ContainsPoint(ring, xf.MulPoint(math32.Vec2(180, 100)), 0), "its stroke")
	})
}

// toFloat returns the given property value as a number.
func toFloat(v any) float64 {
	f, _ := reflectx.ToFloat(v)
	return f
}

// TestSimplify tests that the union of two circles, which the boolean
// operations flatten, is made of curves again, close to the circles, and
// that the corners of a polygon stay corners, its sides lines.
func TestSimplify(t *testing.T) {
	a, b := ppath.New(), ppath.New()
	a.Circle(50, 50, 40)
	b.Circle(90, 50, 40)
	u := intersect.Or(*a, *b)
	s := simplifyPath(u, simplifyTolerance(u, 1e-3))
	n, curves := 0, 0
	for sc := s.Scanner(); sc.Scan(); {
		n++
		if sc.Cmd() == ppath.CubeTo {
			curves++
		}
		if sc.Cmd() == ppath.Close {
			continue
		}
		for i := range 9 { // along it: near the circles
			pt := sc.End()
			if sc.Cmd() == ppath.CubeTo {
				pt = bezier(sc.Start(), sc.CP1(), sc.CP2(), sc.End(), float32(i)/8)
			}
			d := min(pt.Sub(math32.Vec2(50, 50)).Length(), pt.Sub(math32.Vec2(90, 50)).Length())
			assert.InDelta(t, 40, d, 0.3, "near a circle: %v", pt)
		}
	}
	assert.Less(t, n, len(u)/16, "far fewer segments")
	assert.Greater(t, curves, 4)

	r := ppath.New()
	r.Polygon(math32.Vec2(0, 0), math32.Vec2(40, 0), math32.Vec2(40, 40), math32.Vec2(20, 50), math32.Vec2(0, 40))
	s = simplifyPath(*r, 0.1)
	assert.Equal(t, "M0 0L40 0L40 40L20 50L0 40z", s.String())
}
