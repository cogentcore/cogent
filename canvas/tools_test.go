// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package canvas

import (
	"image"
	"testing"
	"time"

	"cogentcore.org/core/base/reflectx"
	"cogentcore.org/core/core"
	"cogentcore.org/core/events"
	"cogentcore.org/core/events/key"
	"cogentcore.org/core/keymap"
	"cogentcore.org/core/math32"
	"cogentcore.org/core/svg"
	"cogentcore.org/core/tree"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestToolKeys tests choosing the tools with their keys in the drawing.
func TestToolKeys(t *testing.T) {
	runCanvas(t, "shapes.svg", func(cv *Canvas) {
		keys := map[rune]Tools{'b': SelBoxTool, 'n': NodeTool, 'r': RectTool, 'e': EllipseTool, 'd': BezierTool, 't': TextTool, 's': SelectTool}
		for _, k := range "bnredts" {
			core.SendKey(cv.SVG, k, 0)
			assert.Equal(t, keys[k], cv.EditState.Tool, string(k))
		}
		cv.SetTool(SelectTool) // same tool
		cv.SetTool(RectTool)
		core.SendKeyFunction(cv.SVG, keymap.Abort)
		assert.Equal(t, SelectTool, cv.EditState.Tool, "abort goes back to select")
	})
}

// TestDrawShapes tests drawing a rectangle, an ellipse, and text by
// dragging with their tools.
func TestDrawShapes(t *testing.T) {
	var nrect, ntext int
	from, to := image.Pt(600, 800), image.Pt(700, 900)
	drag := func(tool Tools) []any {
		from, to := from, to
		return []any{
			func(cv *Canvas) { cv.SetTool(tool) },
			unlocked(func(b *core.Body, cv *Canvas) { dragMods(b, from, to) }),
		}
	}
	fs := []any{func(cv *Canvas) { nrect, ntext = count[*svg.Rect](cv), count[*svg.Text](cv) }}
	fs = append(fs, drag(RectTool)...)
	fs = append(fs, func(cv *Canvas) {
		assert.Equal(t, nrect+1, count[*svg.Rect](cv), "a new rectangle")
		rc, ok := cv.EditState.FirstSelected().(*svg.Rect)
		require.True(t, ok, "the new rectangle is selected")
		assert.InDelta(t, 100, rc.BBox.Size().X, 2, "the size of the drag")
	})
	fs = append(fs, func(cv *Canvas) {
		assert.Equal(t, "NewElement", cv.Undo(), "one undo for a new element")
		assert.Equal(t, nrect, count[*svg.Rect](cv))
		assert.NotEmpty(t, cv.Redo())
	})
	from, to = image.Pt(800, 800), image.Pt(900, 900)
	fs = append(fs, drag(EllipseTool)...)
	fs = append(fs, func(cv *Canvas) {
		assert.Equal(t, 1, count[*svg.Ellipse](cv), "a new ellipse")
	})
	from, to = image.Pt(600, 600), image.Pt(700, 650)
	fs = append(fs, drag(TextTool)...)
	fs = append(fs, func(cv *Canvas) {
		assert.Equal(t, ntext+1, count[*svg.Text](cv), "a new text")
		assert.Equal(t, "NewText", cv.Undo())
		assert.Equal(t, ntext, count[*svg.Text](cv), "undo of the new text")
	})
	runCanvas(t, "shapes.svg", fs...)
}

// TestDrawSquare tests drawing a square with the rectangle tool and Control.
func TestDrawSquare(t *testing.T) {
	runCanvas(t, "shapes.svg", func(cv *Canvas) {
		cv.SetTool(RectTool)
	}, unlocked(func(b *core.Body, cv *Canvas) {
		dragMods(b, image.Pt(600, 800), image.Pt(700, 850), key.Control)
	}), func(cv *Canvas) {
		rc, ok := cv.EditState.FirstSelected().(*svg.Rect)
		require.True(t, ok, "the new rectangle is selected")
		sz := rc.BBox.Size()
		assert.InDelta(t, 100, sz.X, 3, "the larger size of the drag")
		assert.InDelta(t, sz.X, sz.Y, 1, "a square")
	})
}

// TestDrawOnTop tests that dragging with a drawing tool on an element draws
// a new one, even when that element is selected, while a click selects it.
func TestDrawOnTop(t *testing.T) {
	var p, off image.Point
	var bb math32.Box2
	var nrect int
	runCanvas(t, "shapes.svg", func(cv *Canvas) {
		cv.SetTool(RectTool)
		off = emptyPoint(t, cv)
		n := node(t, cv, "rect318")
		p, bb = center(n), n.AsNodeBase().BBox
		nrect = count[*svg.Rect](cv)
	}, unlocked(func(b *core.Body, cv *Canvas) {
		click(b, p)
	}), func(cv *Canvas) {
		assert.Equal(t, []string{"rect318"}, cv.EditState.SelectedNames(), "a click selects")
		assert.Equal(t, RectTool, cv.EditState.Tool)
	}, unlocked(func(b *core.Body, cv *Canvas) {
		time.Sleep(core.DynamicsSettings.DoubleClickInterval) // not a double click
		dragMods(b, p, p.Add(image.Pt(80, 60)))
	}), func(cv *Canvas) {
		assert.Equal(t, nrect+1, count[*svg.Rect](cv), "a new rectangle")
		assert.Equal(t, bb, node(t, cv, "rect318").AsNodeBase().BBox, "not moved")
		rc, ok := cv.EditState.FirstSelected().(*svg.Rect)
		require.True(t, ok)
		assert.NotEqual(t, "rect318", rc.Name, "the new one is selected")
		assert.InDelta(t, 80, rc.BBox.Size().X, 10, "the size of the drag (snapped)")
	}, unlocked(func(b *core.Body, cv *Canvas) {
		time.Sleep(core.DynamicsSettings.DoubleClickInterval)
		click(b, off)
	}), func(cv *Canvas) {
		assert.False(t, cv.EditState.HasSelected(), "a click on nothing unselects")
		assert.Equal(t, RectTool, cv.EditState.Tool, "and keeps the tool")
	})
}

// TestDrawBezierCurves tests that Alt-clicks with the bezier tool add cubic
// curves, even along a straight line, with smooth nodes: the control
// points on both sides of a node are on a line parallel to the one from
// the node before it to the node after it.
func TestDrawBezierCurves(t *testing.T) {
	pts := []image.Point{{600, 800}, {700, 800}, {800, 800}, {850, 900}, {750, 950}}
	runCanvas(t, "shapes.svg", func(cv *Canvas) {
		cv.SetTool(BezierTool)
	}, unlocked(func(b *core.Body, cv *Canvas) {
		for _, p := range pts {
			click(b, p, key.Alt)
			time.Sleep(core.DynamicsSettings.DoubleClickInterval) // not a double click
		}
	}), func(cv *Canvas) {
		require.NotNil(t, cv.EditState.ActivePath)
		pns := cv.SVG.PathNodes(cv.EditState.ActivePath)
		var cs []Sprites
		for _, pn := range pns {
			cs = append(cs, pn.Cmd)
		}
		require.Equal(t, []Sprites{SpMoveTo, SpCubeTo, SpCubeTo, SpCubeTo, SpCubeTo}, cs)
		for i := 1; i < len(pns)-1; i++ { // the node at the end of pns[i]
			in := pns[i].End.Sub(pns[i].Cp2).Normal()
			out := pns[i+1].Cp1.Sub(pns[i+1].Start).Normal()
			tangent := pns[i+1].End.Sub(pns[i-1].End).Normal()
			assert.InDelta(t, 1, in.Dot(out), 0.001, "smooth at node %d", i)
			assert.InDelta(t, 1, out.Dot(tangent), 0.001, "tangent at node %d", i)
		}
	})
}

// TestCloseBezierSmooth tests closing a path drawn with Alt-clicks by an
// Alt-click on its first node: a curve closes it, smooth at both ends.
func TestCloseBezierSmooth(t *testing.T) {
	pts := []image.Point{{600, 800}, {700, 760}, {800, 820}, {760, 920}, {640, 930}, {600, 800}}
	var np int
	runCanvas(t, "shapes.svg", func(cv *Canvas) {
		np = count[*svg.Path](cv)
		cv.SetTool(BezierTool)
	}, unlocked(func(b *core.Body, cv *Canvas) {
		for _, p := range pts {
			click(b, p, key.Alt)
			time.Sleep(core.DynamicsSettings.DoubleClickInterval) // not a double click
		}
	}), func(cv *Canvas) {
		assert.Nil(t, cv.EditState.ActivePath, "done")
		require.Equal(t, np+1, count[*svg.Path](cv))
		var path *svg.Path
		cv.SVG.SVG.Root.WalkDown(func(n tree.Node) bool {
			if p, ok := n.(*svg.Path); ok {
				path = p // the last one
			}
			return tree.Continue
		})
		pns := cv.SVG.PathNodes(path)
		var cs []Sprites
		for _, pn := range pns {
			cs = append(cs, pn.Cmd)
		}
		require.Equal(t, []Sprites{SpMoveTo, SpCubeTo, SpCubeTo, SpCubeTo, SpCubeTo, SpCubeTo, SpClose}, cs)
		closing := pns[len(pns)-2]
		assert.Equal(t, pns[0].End, closing.End, "the curve closes the path")
		smooth := func(in, out *PathNode, msg string) {
			din := in.End.Sub(in.Cp2).Normal()
			dout := out.Cp1.Sub(out.Start).Normal()
			assert.InDelta(t, 1, din.Dot(dout), 0.001, msg)
		}
		smooth(pns[len(pns)-3], closing, "smooth at the last node")
		smooth(closing, pns[1], "smooth at the first node")
	})
}

// TestBezierOnePoint tests that a path of only one point, which draws
// nothing, is not kept when it is closed or the tool is changed.
func TestBezierOnePoint(t *testing.T) {
	var np int
	runCanvas(t, "shapes.svg", func(cv *Canvas) {
		np = count[*svg.Path](cv)
		cv.SetTool(BezierTool)
	}, unlocked(func(b *core.Body, cv *Canvas) {
		click(b, image.Pt(600, 800))
		time.Sleep(core.DynamicsSettings.DoubleClickInterval)
		click(b, image.Pt(600, 800)) // on the first node: close
	}), func(cv *Canvas) {
		assert.Nil(t, cv.EditState.ActivePath)
		assert.Equal(t, np, count[*svg.Path](cv), "a closed path of one point is deleted")
	}, unlocked(func(b *core.Body, cv *Canvas) {
		time.Sleep(core.DynamicsSettings.DoubleClickInterval)
		click(b, image.Pt(700, 800), key.Alt)
	}), func(cv *Canvas) {
		assert.Equal(t, np+1, count[*svg.Path](cv))
		cv.SetTool(SelectTool)
		assert.Equal(t, np, count[*svg.Path](cv), "a path of one point is deleted on a tool change")
	})
}

// TestDrawBezier tests drawing a path by clicking with the bezier tool.
func TestDrawBezier(t *testing.T) {
	var npath int
	runCanvas(t, "shapes.svg", func(cv *Canvas) {
		npath = count[*svg.Path](cv)
		cv.SetTool(BezierTool)
	}, unlocked(func(b *core.Body, cv *Canvas) {
		click(b, image.Pt(600, 800))
		sysEvents(b).MouseMove(image.Pt(650, 820))
		click(b, image.Pt(700, 800))
		click(b, image.Pt(700, 900), key.Alt)
	}), func(cv *Canvas) {
		assert.Equal(t, npath+1, count[*svg.Path](cv), "a new path")
		require.NotNil(t, cv.EditState.ActivePath)
		assert.Len(t, cv.SVG.PathNodes(cv.EditState.ActivePath), 3)
		core.SendKeyFunction(cv.SVG, keymap.Backspace)
		assert.Len(t, cv.SVG.PathNodes(cv.EditState.ActivePath), 2, "the last node deleted")
		core.SendKeyFunction(cv.SVG, keymap.Enter)
		assert.Nil(t, cv.EditState.ActivePath, "done")
	}, unlocked(func(b *core.Body, cv *Canvas) {
		click(b, image.Pt(800, 800))
		click(b, image.Pt(900, 800))
	}), func(cv *Canvas) {
		core.SendKey(cv.SVG, '\r', key.CodeReturnEnter, key.Alt)
		assert.Nil(t, cv.EditState.ActivePath, "closed")
		assert.Equal(t, npath+2, count[*svg.Path](cv))
	}, unlocked(func(b *core.Body, cv *Canvas) {
		click(b, image.Pt(800, 900))
	}), func(cv *Canvas) {
		core.SendKeyFunction(cv.SVG, keymap.Abort)
		assert.Equal(t, npath+2, count[*svg.Path](cv), "a path of one point is deleted on abort")
		assert.Equal(t, BezierTool, cv.EditState.Tool, "the tool is kept")
	})
}

// TestSelectMouse tests selecting with the mouse: clicking an item,
// extending the selection, dragging a box around items, and moving and
// resizing the selection by dragging.
func TestSelectMouse(t *testing.T) {
	var p318, p847 image.Point
	var bb318 image.Rectangle
	runCanvas(t, "shapes.svg", func(cv *Canvas) {
		p318 = center(node(t, cv, "rect318"))
		bb318 = node(t, cv, "rect318").AsNodeBase().BBox.ToRect()
		p847 = node(t, cv, "rect847").AsNodeBase().BBox.Min.ToPoint().Add(image.Pt(10, 10))
	}, unlocked(func(b *core.Body, cv *Canvas) {
		click(b, p318)
	}), func(cv *Canvas) {
		assert.Equal(t, []string{"rect318"}, cv.EditState.SelectedNames())
	}, unlocked(func(b *core.Body, cv *Canvas) {
		click(b, p847, key.Shift)
	}), func(cv *Canvas) {
		assert.Len(t, cv.EditState.SelectedNames(), 2, "extended")
	}, unlocked(func(b *core.Body, cv *Canvas) {
		click(b, image.Pt(450, 900)) // off
	}), func(cv *Canvas) {
		assert.False(t, cv.EditState.HasSelected())
	}, unlocked(func(b *core.Body, cv *Canvas) {
		dragMods(b, image.Pt(850, 700), image.Pt(600, 290)) // rubber band
	}), func(cv *Canvas) {
		assert.Contains(t, cv.EditState.SelectedNames(), "rect318", "box selected")
		cv.SetTool(SelBoxTool)
	}, unlocked(func(b *core.Body, cv *Canvas) {
		dragMods(b, image.Pt(850, 700), image.Pt(600, 290))
	}), func(cv *Canvas) {
		assert.Contains(t, cv.EditState.SelectedNames(), "rect318", "box tool selected")
		assert.Equal(t, SelectTool, cv.EditState.Tool, "back to the select tool")
		selectNodes(t, cv, "rect318")
	}, unlocked(func(b *core.Body, cv *Canvas) {
		dragMods(b, p318, p318.Add(image.Pt(100, 0)))
	}), func(cv *Canvas) {
		bb := node(t, cv, "rect318").AsNodeBase().BBox.ToRect()
		assert.InDelta(t, bb318.Min.X+100, bb.Min.X, 15, "moved")
		bb318 = bb
	}, unlocked(func(b *core.Body, cv *Canvas) {
		pt := bb318.Max.Add(image.Pt(4, 4)) // the reshape handle at the lower right
		dragMods(b, pt, pt.Add(image.Pt(50, 50)))
	}), func(cv *Canvas) {
		bb := node(t, cv, "rect318").AsNodeBase().BBox.ToRect()
		assert.Greater(t, bb.Dx(), bb318.Dx()+20, "resized")
	})
}

// TestClosePolygonNearFirst tests that a plain click near the first node,
// but not within its handle, closes a polygon by a line, instead of adding
// a node on top of the first one. So does a click on the first node
// (on its handle, with Shift held, which does nothing more).
func TestClosePolygonNearFirst(t *testing.T) {
	testClosePolygon(t, image.Pt(606, 806))
	testClosePolygon(t, image.Pt(600, 800), key.Shift)
}

func testClosePolygon(t *testing.T, last image.Point, mods ...key.Modifiers) {
	pts := []image.Point{{600, 800}, {700, 760}, {800, 820}, {760, 920}}
	var np int
	runCanvas(t, "shapes.svg", func(cv *Canvas) {
		np = count[*svg.Path](cv)
		cv.SetTool(BezierTool)
	}, unlocked(func(b *core.Body, cv *Canvas) {
		for _, p := range pts {
			click(b, p)
			time.Sleep(core.DynamicsSettings.DoubleClickInterval) // not a double click
		}
		click(b, last, mods...)
	}), func(cv *Canvas) {
		assert.Nil(t, cv.EditState.ActivePath, "done")
		require.Equal(t, np+1, count[*svg.Path](cv))
		var path *svg.Path
		cv.SVG.SVG.Root.WalkDown(func(n tree.Node) bool {
			if p, ok := n.(*svg.Path); ok {
				path = p // the last one
			}
			return tree.Continue
		})
		var cs []Sprites
		for _, pn := range cv.SVG.PathNodes(path) {
			cs = append(cs, pn.Cmd)
		}
		assert.Equal(t, []Sprites{SpMoveTo, SpLineTo, SpLineTo, SpLineTo, SpClose}, cs)
	})
}

// TestDragClosedFirstNode tests that dragging the first node of a closed
// polygon moves its close with it, which has no node handle of its own,
// so that no node is left behind where it was.
func TestDragClosedFirstNode(t *testing.T) {
	pts := []image.Point{{600, 800}, {700, 760}, {800, 820}, {760, 920}, {600, 800}}
	var path *svg.Path
	var start math32.Vector2
	runCanvas(t, "shapes.svg", func(cv *Canvas) {
		cv.SetTool(BezierTool)
	}, unlocked(func(b *core.Body, cv *Canvas) {
		for _, p := range pts {
			click(b, p)
			time.Sleep(core.DynamicsSettings.DoubleClickInterval) // not a double click
		}
	}), func(cv *Canvas) {
		cv.SVG.SVG.Root.WalkDown(func(n tree.Node) bool {
			if p, ok := n.(*svg.Path); ok {
				path = p // the last one
			}
			return tree.Continue
		})
		editPath(t, cv, path.Name)
		require.Equal(t, []Sprites{SpMoveTo, SpLineTo, SpLineTo, SpLineTo, SpClose}, cmds(cv))
		start = cv.EditState.PathNodes[0].End
		sprites := cv.SVG.SpritesLock()
		sp, ok := sprites.SpriteByNameNoLock(SpriteName(SpNodePoint, SpNone, 4))
		sprites.Unlock()
		assert.False(t, ok && sp.Active, "no handle for the close")
	}, unlocked(func(b *core.Body, cv *Canvas) {
		dragMods(b, pts[0], image.Pt(560, 740))
	}), func(cv *Canvas) {
		pns := cv.SVG.PathNodes(path)
		require.Len(t, pns, 5)
		assert.Greater(t, pns[0].End.Sub(start).Length(), float32(20), "the first node moved")
		assert.Equal(t, pns[0].End, pns[4].End, "the close moved with the first node")
		cv.SVG.UpdateView()
		sprites := cv.SVG.SpritesLock()
		sp, ok := sprites.SpriteByNameNoLock(SpriteName(SpNodePoint, SpNone, 4))
		sprites.Unlock()
		assert.False(t, ok && sp.Active, "no handle left behind")
	})
}

// TestSelectNodeToolSwitch tests that switching from the select tool to the
// node tool keeps the first selected object, whose nodes are edited, and
// that switching back keeps it selected.
func TestSelectNodeToolSwitch(t *testing.T) {
	runCanvas(t, "node_paths.svg", func(cv *Canvas) {
		es := &cv.EditState
		a, b := node(t, cv, "path346"), node(t, cv, "path236")
		cv.SetTool(SelectTool)
		es.SelectAction(a, events.SelectOne, image.Point{})
		es.SelectAction(b, events.ExtendOne, image.Point{})
		cv.SVG.UpdateSelect()
		cv.SetTool(NodeTool)
		assert.Equal(t, []svg.Node{a}, es.SelectedList(reflectx.Ascending), "the first selected is kept")
		assert.Equal(t, a, svg.Node(es.ActivePath), "its nodes are edited")
		assert.NotEmpty(t, es.PathNodes)
		cv.SetTool(SelectTool)
		assert.Equal(t, []svg.Node{a}, es.SelectedList(reflectx.Ascending), "kept selected")
		cv.SetTool(NodeTool)
		assert.Equal(t, a, svg.Node(es.ActivePath), "back to its nodes")
	})
}

// TestBezierEscape tests that Esc erases the path being drawn with the
// bezier tool, which stays the tool.
func TestBezierEscape(t *testing.T) {
	var np int
	runCanvas(t, "shapes.svg", func(cv *Canvas) {
		np = count[*svg.Path](cv)
		cv.SetTool(BezierTool)
	}, unlocked(func(b *core.Body, cv *Canvas) {
		for _, p := range []image.Point{{600, 800}, {700, 760}, {800, 820}} {
			click(b, p)
			time.Sleep(core.DynamicsSettings.DoubleClickInterval) // not a double click
		}
	}), func(cv *Canvas) {
		require.Equal(t, np+1, count[*svg.Path](cv))
		core.SendKey(cv.SVG, 0, key.CodeEscape)
		assert.Nil(t, cv.EditState.ActivePath)
		assert.Equal(t, np, count[*svg.Path](cv), "erased")
		assert.Equal(t, BezierTool, cv.EditState.Tool)
		sprites := cv.SVG.SpritesLock()
		sp, ok := sprites.SpriteByNameNoLock(SpriteName(SpLineAdd, SpNone, 0))
		sprites.Unlock()
		assert.False(t, ok && sp.Active, "no line to a next node")
	})
}

// TestDragSmoothClosedFirstNode tests that the node that ends a path closed
// by a curve, on its first node, is the same node as the first one: it has
// no handle of its own, moves with it, and is deleted with it.
func TestDragSmoothClosedFirstNode(t *testing.T) {
	pts := []image.Point{{600, 800}, {700, 760}, {800, 820}, {760, 920}, {640, 930}, {600, 800}}
	var path *svg.Path
	var start math32.Vector2
	runCanvas(t, "shapes.svg", func(cv *Canvas) {
		cv.SetTool(BezierTool)
	}, unlocked(func(b *core.Body, cv *Canvas) {
		for _, p := range pts {
			click(b, p, key.Alt)
			time.Sleep(core.DynamicsSettings.DoubleClickInterval) // not a double click
		}
	}), func(cv *Canvas) {
		cv.SVG.SVG.Root.WalkDown(func(n tree.Node) bool {
			if p, ok := n.(*svg.Path); ok {
				path = p // the last one
			}
			return tree.Continue
		})
		editPath(t, cv, path.Name)
		require.Equal(t, []Sprites{SpMoveTo, SpCubeTo, SpCubeTo, SpCubeTo, SpCubeTo, SpCubeTo, SpClose}, cmds(cv))
		pns := cv.EditState.PathNodes
		start = pns[0].End
		require.Equal(t, start, pns[5].End, "closed by a curve on the first node")
		sprites := cv.SVG.SpritesLock()
		sp, ok := sprites.SpriteByNameNoLock(SpriteName(SpNodePoint, SpNone, 5))
		sprites.Unlock()
		assert.False(t, ok && sp.Active, "no handle for the node on the first one")
	}, unlocked(func(b *core.Body, cv *Canvas) {
		dragMods(b, pts[0], image.Pt(560, 740))
	}), func(cv *Canvas) {
		pns := cv.SVG.PathNodes(path)
		require.Len(t, pns, 7)
		assert.Greater(t, pns[0].End.Sub(start).Length(), float32(20), "the first node moved")
		assert.Equal(t, pns[0].End, pns[5].End, "the closing node moved with it")
		assert.Equal(t, pns[0].End, pns[6].End, "and the close")
		cv.EditState.PathNodes = pns
		cv.SVG.NodeDelete(0)
		assert.Equal(t, []Sprites{SpMoveTo, SpCubeTo, SpCubeTo, SpCubeTo, SpClose}, cmds(cv), "deleted with the first node")
		assert.Equal(t, 4, cv.SVG.pathNodeCount(path))
	})
}
