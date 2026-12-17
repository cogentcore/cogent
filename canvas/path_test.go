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
	"cogentcore.org/core/events"
	"cogentcore.org/core/math32"
	"cogentcore.org/core/paint/ppath"
	"cogentcore.org/core/svg"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// editPath makes the path with the given name the one edited with the
// node tool.
func editPath(t *testing.T, cv *Canvas, name string) *svg.Path {
	t.Helper()
	cv.SetTool(NodeTool)
	p := node(t, cv, name).(*svg.Path)
	es := &cv.EditState
	es.ResetSelectedNodes()
	es.ActivePath = p
	cv.SVG.UpdateView()
	return p
}

// cmds returns the commands of the nodes of the edited path.
func cmds(cv *Canvas) []Sprites {
	var cs []Sprites
	for _, pn := range cv.EditState.PathNodes {
		cs = append(cs, pn.Cmd)
	}
	return cs
}

// TestPathNodes tests inserting, replacing, and deleting the nodes of a
// path.
func TestPathNodes(t *testing.T) {
	runCanvas(t, "node_paths.svg", func(cv *Canvas) {
		editPath(t, cv, "path236")
		es := &cv.EditState
		require.Equal(t, []Sprites{SpMoveTo, SpLineTo, SpCubeTo, SpCubeTo, SpLineTo}, cmds(cv))
		assert.Equal(t, 8, es.PathNodes[1].EndIndex(), "the command and its points and command")

		cv.InsertLineNode() // at the end
		cv.SVG.UpdateView()
		assert.Equal(t, SpLineTo, cmds(cv)[5])
		cv.InsertCubicNode()
		cv.SVG.UpdateView()
		assert.Equal(t, SpCubeTo, cmds(cv)[6])

		es.NodeSelectAction(1, events.SelectOne)
		assert.True(t, es.HasNodeSelected())
		assert.Equal(t, []int{1}, es.NodeSelectedList())
		cv.InsertBreak() // after the selected one
		assert.Equal(t, SpMoveTo, cmds(cv)[2])
		cv.NodeReplaceCubic()
		assert.Equal(t, SpCubeTo, cmds(cv)[1], "replaced")
		n := len(cmds(cv))
		cv.NodeDelete()
		assert.Len(t, cmds(cv), n-1, "deleted")
		cv.SVG.NodeDeleteLast()
		assert.Len(t, cmds(cv), n-2)

		es.NodeSelectAction(0, events.SelectOne)
		es.NodeSelectAction(1, events.ExtendOne)
		assert.Len(t, es.NodeSelectedList(), 2)
		es.NodeSelectAction(1, events.ExtendOne)
		assert.Len(t, es.NodeSelectedList(), 1, "unselected")
		es.NodeSelectAction(0, events.Unselect)
		assert.False(t, es.HasNodeSelected())
		cv.NodeDelete() // none selected
		cv.NodeReplaceCubic()

		cv.SetTool(SelectTool)
		cv.InsertLineNode() // no path
	})
}

// TestPathQuad tests the nodes of a path with quadratic curves.
func TestPathQuad(t *testing.T) {
	runCanvas(t, "node_paths.svg", func(cv *Canvas) {
		editPath(t, cv, "path346")
		assert.Contains(t, cmds(cv), SpQuadTo)
		assert.Contains(t, cmds(cv), SpClose)
		cv.EditState.NodeSelectAction(2, events.SelectOne) // a quad
		cv.SVG.UpdateView()
		cv.NodeInsert(SpQuadTo)
		assert.Equal(t, SpQuadTo, cmds(cv)[3])
	})
}

// TestPathDrag tests moving a node and a control point of a path by
// dragging them with the node tool.
func TestPathDrag(t *testing.T) {
	var p *svg.Path
	var end, cp image.Point
	var orig []float32
	runCanvas(t, "node_paths.svg", func(cv *Canvas) {
		p = editPath(t, cv, "path236")
		cv.EditState.NodeSelectAction(2, events.SelectOne) // the first curve
		cv.SVG.UpdateView()
		end = cv.EditState.PathNodes[1].TEnd.ToPoint()
		cp = cv.EditState.PathNodes[2].TCp2.ToPoint()
		orig = p.Data.Clone()
	}, unlocked(func(b *core.Body, cv *Canvas) {
		dragMods(b, cp, cp.Add(image.Pt(30, 30)))
	}), func(cv *Canvas) {
		assert.NotEqual(t, orig, []float32(p.Data), "the control point moved")
		pn := cv.EditState.PathNodes[2]
		assert.InDelta(t, float32(cp.X+30), pn.TCp2.X, 10)
		orig = p.Data.Clone()
		cv.EditState.ResetSelectedNodes()
		cv.SVG.UpdateView()
	}, unlocked(func(b *core.Body, cv *Canvas) {
		dragMods(b, end, end.Add(image.Pt(40, 0)))
	}), func(cv *Canvas) {
		pn := cv.EditState.PathNodes[1]
		assert.InDelta(t, float32(end.X+40), pn.TEnd.X, 10, "the node moved")
		assert.Equal(t, "NodeMove", cv.Undo())
		cv.SVG.UpdateView()
		assert.InDeltaSlice(t, orig, []float32(node(t, cv, "path236").(*svg.Path).Data), 0.001, "undo")
	})
}

// TestSelectPath tests selecting a path with the node tool by clicking it.
func TestSelectPath(t *testing.T) {
	var pt, inside image.Point
	runCanvas(t, "node_paths.svg", func(cv *Canvas) {
		cv.SetTool(NodeTool)
		// on the line of the closed path of a Q, which has no fill:
		// only its stroke is painted, so within its ring is not on it
		p := node(t, cv, "path346").(*svg.Path)
		xf := p.ParentTransform(true)
		pt = xf.MulPoint(math32.Vec2(153.9231, 135.6275)).ToPoint()
		inside = xf.MulPoint(math32.Vec2(167, 135)).ToPoint()
		assert.Nil(t, cv.SVG.SelectContainsPoint(inside, true, false), "not painted within the ring")
	}, unlocked(func(b *core.Body, cv *Canvas) {
		click(b, pt)
	}), func(cv *Canvas) {
		require.NotNil(t, cv.EditState.ActivePath)
		assert.Equal(t, "path346", cv.EditState.ActivePath.Name)
		assert.Contains(t, cmds(cv), SpQuadTo)
	})
}

// TestDeleteFirstNode tests that deleting the first node of a path makes
// the next one its start, and that a path is deleted when fewer than two
// nodes are left.
func TestDeleteFirstNode(t *testing.T) {
	runCanvas(t, "node_paths.svg", func(cv *Canvas) {
		npath := count[*svg.Path](cv)
		editPath(t, cv, "path236")
		es := &cv.EditState
		second := es.PathNodes[1].End
		es.SelectNode(0)
		cv.NodeDelete()
		require.Equal(t, []Sprites{SpMoveTo, SpCubeTo, SpCubeTo, SpLineTo}, cmds(cv))
		assert.Equal(t, second, es.PathNodes[0].End, "the second node starts the path")
		es.SelectNode(0)
		es.SelectNode(1)
		es.SelectNode(2)
		cv.NodeDelete()
		assert.Nil(t, es.ActivePath, "a path of one node is deleted")
		assert.Equal(t, npath-1, count[*svg.Path](cv), "deleted")
		assert.Equal(t, "NodeDelete", cv.Undo())
	})
}

// TestNodeSpriteBBox tests that a node sprite gets its events where it is
// drawn as soon as it is positioned, before it is drawn.
func TestNodeSpriteBBox(t *testing.T) {
	runCanvas(t, "node_paths.svg", func(cv *Canvas) {
		cv.SVG.RemoveNodeSprites()
		editPath(t, cv, "path236") // no render after this
		sprites := cv.SVG.SpritesLock()
		defer sprites.Unlock()
		sp, ok := sprites.SpriteByNameNoLock(SpriteName(SpNodePoint, SpMoveTo, 0))
		require.True(t, ok)
		size, _ := cv.SVG.HandleSpriteSize(1, image.Point{})
		assert.Equal(t, size.Size(), sp.EventBBox.Size())
		assert.True(t, cv.EditState.PathNodes[0].TEnd.ToPoint().Add(cv.SVG.Scene.SceneGeom.Pos).In(sp.EventBBox), "at the node")
	})
}

// TestToPath tests converting rectangles (with a transform and rounded),
// an ellipse and a circle to paths of the same shape, style and place,
// whose nodes the node tool edits, and undoing it.
func TestToPath(t *testing.T) {
	names := []string{"rect901", "rect902", "ellipse903", "circle904"}
	bboxes := map[int]math32.Box2{}
	var fills []string
	runCanvas(t, "topath.svg", func(cv *Canvas) {
		selectNodes(t, cv, "path905")
		assert.False(t, cv.EditState.HasSelectedToPath(), "a path is not converted")
		selectNodes(t, cv, append(names, "path905")...)
		assert.True(t, cv.EditState.HasSelectedToPath())
		for i, nm := range names {
			n := node(t, cv, nm)
			bboxes[i] = n.AsNodeBase().BBox
			fills = append(fills, reflectx.ToString(n.AsTree().Properties["fill"]))
			assert.NotEmpty(t, fills[i])
			assert.Positive(t, bboxes[i].Size().X*bboxes[i].Size().Y, "drawn")
			assert.Equal(t, i, n.AsTree().IndexInParent())
		}
		cv.SelectToPath()
	}, func(cv *Canvas) {
		assert.Zero(t, count[*svg.Rect](cv))
		assert.Zero(t, count[*svg.Ellipse](cv))
		assert.Zero(t, count[*svg.Circle](cv))
		assert.Equal(t, 5, count[*svg.Path](cv))
		es := &cv.EditState
		assert.Len(t, es.Selected, 5, "the paths are selected")
		lay := node(t, cv, "g12").AsTree()
		seen := map[string]bool{}
		for i := range names {
			p, ok := lay.Children[i].(*svg.Path)
			require.True(t, ok, "%d is a path in the place of the shape", i)
			assert.True(t, es.IsSelected(p))
			nm := p.AsTree().Name
			assert.False(t, seen[nm], "new unique names")
			seen[nm] = true
			assert.True(t, strings.HasPrefix(nm, "path"), nm)
			assert.Equal(t, fills[i], reflectx.ToString(p.Properties["fill"]), "the same style")
			bb := p.BBox
			for _, d := range []float32{bb.Min.X - bboxes[i].Min.X, bb.Min.Y - bboxes[i].Min.Y, bb.Max.X - bboxes[i].Max.X, bb.Max.Y - bboxes[i].Max.Y} {
				assert.InDelta(t, 0, d, 1.5, "the same shape and place: %v (was %v)", bb, bboxes[i])
			}
			for s := p.Data.Scanner(); s.Scan(); {
				assert.NotEqual(t, ppath.ArcTo, s.Cmd(), "arcs are beziers")
			}
		}
		assert.Equal(t, "rotate(10 100 100)", reflectx.ToString(lay.Children[0].AsTree().Properties["transform"]), "the transform")
		assert.Equal(t, "path905", lay.Children[4].AsTree().Name)
		cv.Undo()
	}, func(cv *Canvas) {
		for i, nm := range names {
			assert.Equal(t, i, node(t, cv, nm).AsTree().IndexInParent(), "undone")
		}
		assert.Equal(t, 1, count[*svg.Path](cv))
	})
}

// TestPathArc tests editing the arc segments of paths with the node tool:
// their middle handles bend them, inserting a node splits one in two of
// the same shape, Smooth makes curves of the same shape of one, and they
// are saved as arcs.
func TestPathArc(t *testing.T) {
	var p *svg.Path
	var mid image.Point
	runCanvas(t, "arcs.svg", func(cv *Canvas) {
		p = editPath(t, cv, "path901")
		require.Equal(t, []Sprites{SpMoveTo, SpArcTo}, cmds(cv))
		pn := cv.EditState.PathNodes[1]
		assert.InDelta(t, 150, pn.Cp1.X, 0.01, "the middle of the arc")
		assert.InDelta(t, 50, pn.Cp1.Y, 0.01)
		assert.Contains(t, p.Data.ToSVG(), "A", "saved as an arc")

		a := pn.Arc
		same, ok := a.through(pn.Cp1)
		require.True(t, ok)
		assert.InDelta(t, 100, same.Rx, 0.01)
		assert.Equal(t, a.Large, same.Large)
		assert.Equal(t, a.Sweep, same.Sweep)

		flat, ok := a.through(math32.Vec2(150, 100))
		require.True(t, ok)
		assert.InDelta(t, 125, flat.Rx, 0.01)
		assert.Equal(t, ppath.SmallArc, flat.Large)
		assert.Equal(t, a.Sweep, flat.Sweep)
		assert.InDelta(t, 100, flat.mid().Y, 0.01, "through the point")

		big, ok := a.through(math32.Vec2(150, -50))
		require.True(t, ok)
		assert.InDelta(t, 125, big.Rx, 0.01)
		assert.Equal(t, ppath.LargeArc, big.Large, "past the center: the large arc")
		assert.InDelta(t, -50, big.mid().Y, 0.01)

		under, ok := a.through(math32.Vec2(150, 200))
		require.True(t, ok)
		assert.NotEqual(t, a.Sweep, under.Sweep, "on the other side")
		assert.InDelta(t, 200, under.mid().Y, 0.01)

		_, ok = a.through(math32.Vec2(150, 150))
		assert.False(t, ok, "on a line")

		mid = pn.TCp1.ToPoint()
		assert.True(t, svg.ContainsPoint(p, pn.TCp1, 2), "hit on the arc")
		ctr := pn.TStart.Add(pn.TEnd).MulScalar(0.5)
		assert.False(t, svg.ContainsPoint(p, ctr, 2), "not inside: not filled")
		pie := node(t, cv, "path902").(*svg.Path)
		assert.True(t, svg.ContainsPoint(pie, pie.BBox.Center(), 0), "a filled arc")
		assert.Greater(t, pie.BBox.Size().X, float32(90), "the bounding box of the arc")
	}, func(cv *Canvas) {
		// a rotated ellipse keeps its proportions and rotation
		editPath(t, cv, "path903")
		pn := cv.EditState.PathNodes[1]
		require.Equal(t, SpArcTo, pn.Cmd)
		e, ok := pn.Arc.through(pn.Cp1.Add(math32.Vec2(0, 10)))
		require.True(t, ok)
		assert.InDelta(t, pn.Arc.Rx/pn.Arc.Ry, e.Rx/e.Ry, 0.01)
		assert.InDelta(t, pn.Arc.Phi, e.Phi, 0.001)
		pt := pn.Cp1.Add(math32.Vec2(0, 10))
		ctr, rx, ry, _, _ := e.center()
		sin, cos := math32.Sincos(-e.Phi)
		d := pt.Sub(ctr)
		d = math32.Vec2(cos*d.X-sin*d.Y, sin*d.X+cos*d.Y)
		assert.InDelta(t, 1, (d.X*d.X)/(rx*rx)+(d.Y*d.Y)/(ry*ry), 0.01, "through the point")

		editPath(t, cv, "path901")
		cv.EditState.NodeSelectAction(1, events.SelectOne)
		cv.SVG.UpdateView()
	}, unlocked(func(b *core.Body, cv *Canvas) {
		dragMods(b, mid, mid.Add(image.Pt(0, 40)))
	}), func(cv *Canvas) {
		pn := cv.EditState.PathNodes[1]
		assert.Equal(t, SpArcTo, pn.Cmd)
		assert.InDelta(t, float32(mid.Y+40), pn.TCp1.Y, 3, "bent through the drop")
		assert.InDelta(t, 250, pn.End.X, 0.01, "the ends stay")
		assert.Equal(t, "CtrlMove", cv.Undo())

		editPath(t, cv, "path901")
		cv.EditState.NodeSelectAction(0, events.SelectOne)
		cv.InsertLineNode() // after the first: splits the arc
		cv.SVG.UpdateView()
		require.Equal(t, []Sprites{SpMoveTo, SpArcTo, SpArcTo}, cmds(cv))
		pns := cv.EditState.PathNodes
		assert.InDelta(t, 150, pns[1].End.X, 0.01, "at its middle")
		assert.InDelta(t, 50, pns[1].End.Y, 0.01)
		assert.InDelta(t, 100, pns[1].Arc.Rx, 0.01, "the same circle")
		assert.InDelta(t, 100, pns[2].Arc.Rx, 0.01)

		cv.EditState.NodeSelectAction(2, events.SelectOne)
		cv.NodeReplaceCubic()
		cv.SVG.UpdateView()
		cs := cmds(cv)
		assert.Equal(t, []Sprites{SpMoveTo, SpArcTo}, cs[:2])
		assert.Equal(t, SpCubeTo, cs[len(cs)-1], "curves of the same shape")
		last := cv.EditState.PathNodes[len(cs)-1]
		assert.InDelta(t, 250, last.End.X, 0.01)
		assert.InDelta(t, 150, last.End.Y, 0.01)
	})
}
