// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package canvas

import (
	"image"
	"testing"
	"time"

	"cogentcore.org/core/core"
	"cogentcore.org/core/events"
	"cogentcore.org/core/events/key"
	"cogentcore.org/core/math32"
	"cogentcore.org/core/svg"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// treeNode returns the tree node of the canvas for the given svg node.
func treeNode(t *testing.T, cv *Canvas, name string) *Tree {
	t.Helper()
	tn := cv.tree.FindSyncNode(node(t, cv, name))
	require.NotNil(t, tn, name)
	return tn.This.(*Tree)
}

// TestLayers tests the layers of a drawing: the list of them, setting the
// current one, locking them, hiding them, and adding them.
func TestLayers(t *testing.T) {
	runCanvas(t, "seplays.svg", func(cv *Canvas) {
		es := &cv.EditState
		require.Len(t, es.Layers, 2)
		assert.Equal(t, "LayerBG", es.Layers[0].Name)
		assert.True(t, es.Layers[0].Vis)
		assert.Equal(t, 1, cv.FirstLayerIndex(), "after the metadata")
		assert.True(t, NodeIsLayer(node(t, cv, "Layer1")))
		assert.Equal(t, node(t, cv, "Layer1"), NodeParentLayer(node(t, cv, "ellipse318")))
		assert.Nil(t, NodeParentLayer(cv.SVG.Root()))

		bg := treeNode(t, cv, "LayerBG")
		bg.LayerSetCurrent()
		assert.Equal(t, "LayerBG", es.CurLayer)
		assert.True(t, bg.LayerIsCurrent())
		treeNode(t, cv, "Layer1").LayerSetCurrent()
		assert.Equal(t, "Layer1", es.CurLayer, "the current layer changes")

		l1 := treeNode(t, cv, "Layer1")
		l1.LayerToggleLock()
		l1.LayerToggleVis()
		assert.False(t, LayerIsLocked(l1.SyncNode), "the current layer can not be locked")
		assert.True(t, LayerIsVisible(l1.SyncNode), "or hidden")
		assert.Equal(t, "Layer1", es.CurLayer)

		bg.LayerSetCurrent()
		l1.LayerToggleLock()
		assert.True(t, LayerIsLocked(l1.SyncNode))
		ebb := node(t, cv, "ellipse318").AsNodeBase().BBox // outside of the rectangle
		assert.Nil(t, cv.SVG.SelectContainsPoint(image.Pt(int(ebb.Center().X), int(ebb.Max.Y)-5), false, false), "a locked layer can not be selected")
		l1.LayerToggleVis()
		assert.False(t, LayerIsVisible(l1.SyncNode))
		l1.LayerSetCurrent()
		assert.False(t, LayerIsLocked(l1.SyncNode), "the current layer is unlocked")
		assert.True(t, LayerIsVisible(l1.SyncNode), "and visible")

		es.Layers[1].Vis = false
		es.Layers[1].Lock = true
		cv.SyncLayers()
		assert.True(t, LayerIsVisible(node(t, cv, "Layer1")), "the current layer, from the layer list")
		assert.False(t, LayerIsLocked(node(t, cv, "Layer1")))
		assert.True(t, es.Layers[1].Vis)
		es.Layers[0].Vis = false
		es.Layers[0].Lock = true
		cv.SyncLayers()
		assert.False(t, LayerIsVisible(node(t, cv, "LayerBG")), "another layer, from the layer list")
		assert.True(t, LayerIsLocked(node(t, cv, "LayerBG")))
		cv.SetCurLayerIndex(0)
		assert.Equal(t, "LayerBG", es.CurLayer)
		assert.True(t, LayerIsVisible(node(t, cv, "LayerBG")), "made current: shown")
		assert.False(t, LayerIsLocked(node(t, cv, "LayerBG")), "and unlocked")
		cv.SetCurLayerIndex(1)

		es.Layers[1].Name = "Renamed"
		cv.SyncLayers()
		assert.Equal(t, "Renamed", es.CurLayer, "the current layer renamed")
		es.Layers[1].Name = "Layer1"
		cv.SyncLayers()

		cv.AddLayer()
		assert.Len(t, es.Layers, 3)
		assert.Equal(t, "Layer2", es.CurLayer)
		cv.SVG.NewParent(false)
		el := NewSVGElement[svg.Rect](cv.SVG, false)
		assert.Equal(t, "Layer2", el.AsTree().Parent.AsTree().Name, "new elements go in the current layer")
	})
}

// TestAddLayerFirst tests adding a layer to a drawing without layers,
// which puts its items in a new layer.
func TestAddLayerFirst(t *testing.T) {
	runCanvas(t, "shapes.svg", func(cv *Canvas) {
		es := &cv.EditState
		assert.Empty(t, es.Layers)
		cv.AddLayer()
		require.Len(t, es.Layers, 2)
		assert.Equal(t, "Layer1", es.CurLayer)
		assert.True(t, NodeIsLayer(node(t, cv, "rect847").AsTree().Parent), "the items are in the layer")
	})
}

// TestLayersUnique tests making the names of layers unique.
func TestLayersUnique(t *testing.T) {
	ly := Layers{{Name: "a"}, {Name: "b"}, {Name: "a"}}
	ly.UniqueNames()
	assert.Equal(t, "Layer0", ly[0].Name)
	assert.Equal(t, "b", ly[1].Name)
	assert.Equal(t, "Layer2", ly[2].Name)
	assert.Equal(t, 1, ly.LayerIndexByName("b"))
	assert.Equal(t, -1, ly.LayerIndexByName("x"))
}

// TestAlign tests aligning the selection in each way.
func TestAlign(t *testing.T) {
	runCanvas(t, "shapes.svg", func(cv *Canvas) {
		sv := cv.SVG
		bb := func(nm string) math32.Box2 { return node(t, cv, nm).AsNodeBase().BBox }
		sel := func() {
			cv.EditState.ResetSelected()
			cv.EditState.Select(node(t, cv, "rect847")) // first: the anchor
			cv.EditState.Select(node(t, cv, "rect59"))
			sv.UpdateView()
		}
		for _, al := range AlignsValues() {
			sel()
			anc := bb("rect847")
			sv.Align(AlignFirst, al)
			sv.UpdateView()
			b := bb("rect59")
			switch al {
			case AlignLeft:
				assert.InDelta(t, anc.Min.X, b.Min.X, 1, al.String())
			case AlignRight:
				assert.InDelta(t, anc.Max.X, b.Max.X, 1, al.String())
			case AlignCenter:
				assert.InDelta(t, anc.Center().X, b.Center().X, 1, al.String())
			case AlignTop:
				assert.InDelta(t, anc.Min.Y, b.Min.Y, 1, al.String())
			case AlignBottom:
				assert.InDelta(t, anc.Max.Y, b.Max.Y, 1, al.String())
			case AlignMiddle:
				assert.InDelta(t, anc.Center().Y, b.Center().Y, 1, al.String())
			case AlignRightAnchor:
				assert.InDelta(t, anc.Min.X, b.Max.X, 1, al.String())
			case AlignLeftAnchor:
				assert.InDelta(t, anc.Max.X, b.Min.X, 1, al.String())
			case AlignBottomAnchor:
				assert.InDelta(t, anc.Min.Y, b.Max.Y, 1, al.String())
			case AlignTopAnchor:
				assert.InDelta(t, anc.Max.Y, b.Min.Y, 1, al.String())
			}
			assert.Equal(t, anc, bb("rect847"), "the anchor does not move")
			cv.Undo()
		}
		sel()
		last := bb("rect59")
		sv.Align(AlignLast, AlignLeft)
		sv.UpdateView()
		assert.InDelta(t, last.Min.X, bb("rect847").Min.X, 1, "the last selected is the anchor")
		sel()
		sv.Align(AlignDrawing, AlignLeft)
		sv.UpdateView()
		root := sv.Root()
		assert.InDelta(t, root.Paint.Transform.X0, bb("rect59").Min.X, 1, "the left of the page")
		sv.Align(AlignDrawing, AlignBottom)
		sv.UpdateView()
		assert.InDelta(t, root.Paint.Transform.MulPoint(root.ViewBox.Size).Y, bb("rect59").Max.Y, 1, "the bottom of the page")
		sel()
		sv.Align(AlignSelectBox, AlignTop)
		cv.EditState.ResetSelected()
		sv.Align(AlignFirst, AlignTop) // none selected
	})
}

// TestTree tests the functions of the tree of the drawing.
func TestTree(t *testing.T) {
	runCanvas(t, "shapes.svg", func(cv *Canvas) {
		tn := treeNode(t, cv, "rect59")
		tn.SelectSVG()
		assert.Equal(t, []string{"rect59"}, cv.EditState.SelectedNames())
		cv.SelectNodeInTree(node(t, cv, "rect318"), events.SelectOne)
		assert.Len(t, cv.AnySelectedNodes(), 1)
		assert.Equal(t, "rect318", cv.AnySelectedNodes()[0].AsTree().Name, "the tree selection first")
		n0 := len(cv.SVG.Root().Children)
		treeNode(t, cv, "rect318").NewGroup()
		assert.Len(t, cv.SVG.Root().Children, n0+1)
		assert.True(t, NodeIsMetaData(cv.SVG.Root().Child(0)))
		cv.UpdateAll()
	})
}

// TestSelectPainted tests that clicking selects by what an element paints,
// not by its bounding box.
func TestSelectPainted(t *testing.T) {
	runCanvas(t, "seplays.svg", func(cv *Canvas) {
		el := node(t, cv, "ellipse318")
		ebb := el.AsNodeBase().BBox
		c := ebb.Center()
		assert.Equal(t, el, cv.SVG.SelectContainsPoint(c.ToPoint(), true, false), "in the fill")
		assert.Equal(t, el, cv.SVG.SelectContainsPoint(image.Pt(int(c.X), int(ebb.Max.Y)-1), true, false), "on the stroke")
		corner := ebb.Min.Add(ebb.Size().MulScalar(0.05)).ToPoint() // in the bbox, outside the ellipse
		assert.NotEqual(t, el, cv.SVG.SelectContainsPoint(corner, true, false), "the corner of its bbox is not painted")
	})
}

// TestSelectClickOffInBBox tests that a click within the bounding box of
// the selection, on nothing, unselects it.
func TestSelectClickOffInBBox(t *testing.T) {
	var center, corner image.Point
	runCanvas(t, "seplays.svg", func(cv *Canvas) {
		cv.SetTool(SelectTool)
		ebb := node(t, cv, "ellipse318").AsNodeBase().BBox
		center = ebb.Center().ToPoint()
		corner = math32.Vec2(ebb.Max.X-4, ebb.Min.Y+4).ToPoint() // upper right: outside the ellipse and the rect
		require.Nil(t, cv.SVG.SelectContainsPoint(corner, false, false))
	}, unlocked(func(b *core.Body, cv *Canvas) {
		click(b, center)
	}), func(cv *Canvas) {
		assert.Equal(t, []string{"ellipse318"}, cv.EditState.SelectedNames())
		assert.True(t, cv.EditState.SelectBBox.ContainsPoint(math32.FromPoint(corner)))
	}, unlocked(func(b *core.Body, cv *Canvas) {
		click(b, corner, key.Meta)
	}), func(cv *Canvas) {
		assert.Equal(t, []string{"ellipse318"}, cv.EditState.SelectedNames(), "kept with a modifier")
	}, unlocked(func(b *core.Body, cv *Canvas) {
		click(b, corner)
	}), func(cv *Canvas) {
		assert.False(t, cv.EditState.HasSelected(), "unselected")
	})
}

// TestSelectOtherLayer tests clicking an object in a layer other than that
// of the selection: a plain click selects it, but with a modifier key, it is
// not added to the selection (which is reported).
func TestSelectOtherLayer(t *testing.T) {
	var center, rc image.Point
	runCanvas(t, "seplays.svg", func(cv *Canvas) {
		cv.SetTool(SelectTool)
		center = node(t, cv, "ellipse318").AsNodeBase().BBox.Center().ToPoint()
		rc = node(t, cv, "rect847").AsNodeBase().BBox.Center().ToPoint() // outside of the ellipse bbox
	}, unlocked(func(b *core.Body, cv *Canvas) {
		click(b, center)
	}), func(cv *Canvas) {
		assert.Equal(t, []string{"ellipse318"}, cv.EditState.SelectedNames())
		n, other := cv.SVG.selectContainsPoint(rc, false, true, true)
		assert.Nil(t, n, "not added to the selection")
		assert.Equal(t, node(t, cv, "rect847"), other)
		n, other = cv.SVG.selectContainsPoint(rc, false, true, false)
		assert.Equal(t, node(t, cv, "rect847"), n, "selected by itself")
		assert.Nil(t, other)
	}, unlocked(func(b *core.Body, cv *Canvas) {
		click(b, rc, key.Meta)
	}), func(cv *Canvas) {
		assert.Equal(t, []string{"ellipse318"}, cv.EditState.SelectedNames(), "not added")
	}, unlocked(func(b *core.Body, cv *Canvas) {
		time.Sleep(core.TimingSettings.DoubleClickInterval) // not a double click
		click(b, rc)
	}), func(cv *Canvas) {
		assert.Equal(t, []string{"rect847"}, cv.EditState.SelectedNames(), "a plain click selects it")
	})
}

// TestLayerSwitches tests that clicking the Vis and Lock switches of a
// layer in the layers table, or beside them, does not make it current,
// which clicking its name does, showing and unlocking it, and that the
// current layer can not be hidden or locked.
func TestLayerSwitches(t *testing.T) {
	var vis, lock, beside, name image.Point
	runCanvas(t, "seplays.svg", func(cv *Canvas) {
		cv.SVG.Parent.(*core.Splits).SetSplits(0.4, 0.4, 0.2).NeedsLayout() // all of the layers table
	}, func(cv *Canvas) {
		require.Equal(t, "Layer1", cv.EditState.CurLayer)
		// row 0 is LayerBG: index, name, vis, lock
		cell := func(i int) math32.Box2 {
			return math32.B2FromRect(cv.layers.ListGrid.Child(i).(core.Widget).AsWidget().Geom.TotalBBox)
		}
		name, vis, lock = cell(1).Center().ToPoint(), cell(2).Center().ToPoint(), cell(3).Center().ToPoint()
		require.Greater(t, lock.X, vis.X, "the lock column is shown")
		beside = image.Pt(int(cell(2).Max.X)+2, vis.Y) // between the switches: the grid gets it
	}, unlocked(func(b *core.Body, cv *Canvas) {
		click(b, vis)
	}), func(cv *Canvas) {
		assert.False(t, cv.EditState.Layers[0].Vis, "LayerBG hidden")
		assert.Equal(t, "Layer1", cv.EditState.CurLayer, "still current")
		assert.Equal(t, 1, cv.layers.SelectedIndex)
		assert.Len(t, cv.layers.SelectedIndexes, 1)
	}, unlocked(func(b *core.Body, cv *Canvas) {
		click(b, lock)
		waitHandled(b)
		click(b, beside)
	}), func(cv *Canvas) {
		assert.True(t, cv.EditState.Layers[0].Lock, "LayerBG locked")
		assert.Equal(t, "Layer1", cv.EditState.CurLayer, "still current")
		assert.Equal(t, 1, cv.layers.SelectedIndex)
	}, unlocked(func(b *core.Body, cv *Canvas) {
		time.Sleep(core.TimingSettings.DoubleClickInterval) // not a double click
		click(b, name)
	}), func(cv *Canvas) {
		assert.Equal(t, "LayerBG", cv.EditState.CurLayer, "the name makes it current")
		assert.Equal(t, 0, cv.layers.SelectedIndex)
		assert.True(t, cv.EditState.Layers[0].Vis, "which shows it")
		assert.False(t, cv.EditState.Layers[0].Lock, "and unlocks it")
		assert.True(t, LayerIsVisible(node(t, cv, "LayerBG")))
		assert.False(t, LayerIsLocked(node(t, cv, "LayerBG")))
	}, unlocked(func(b *core.Body, cv *Canvas) {
		time.Sleep(core.TimingSettings.DoubleClickInterval)
		click(b, lock)
		waitHandled(b)
		time.Sleep(core.TimingSettings.DoubleClickInterval)
		click(b, vis)
	}), func(cv *Canvas) {
		assert.False(t, cv.EditState.Layers[0].Lock, "the current layer can not be locked")
		assert.True(t, cv.EditState.Layers[0].Vis, "or hidden")
		assert.Equal(t, "LayerBG", cv.EditState.CurLayer)
	})
}

// TestTreeSelectLayers tests that selecting an element in the tree does not
// select it in the drawing if its layer is hidden or locked.
func TestTreeSelectLayers(t *testing.T) {
	runCanvas(t, "seplays.svg", func(cv *Canvas) {
		es := &cv.EditState
		treeNode(t, cv, "LayerBG").LayerSetCurrent()
		el := treeNode(t, cv, "ellipse318")
		assert.True(t, el.selectSVG())
		assert.Equal(t, []string{"ellipse318"}, es.SelectedNames())
		es.ResetSelected()

		l1 := treeNode(t, cv, "Layer1")
		l1.LayerToggleLock()
		require.True(t, LayerIsLocked(l1.SyncNode))
		assert.False(t, el.selectSVG(), "locked")
		assert.False(t, es.HasSelected())
		l1.LayerToggleLock()
		l1.LayerToggleVis()
		require.False(t, LayerIsVisible(l1.SyncNode))
		el.SelectSVG()
		assert.False(t, es.HasSelected(), "hidden")
	})
}

// TestGroupKeepsDepth tests that grouping keeps the depth order of the
// grouped items, whatever the order of their selection.
func TestGroupKeepsDepth(t *testing.T) {
	runCanvas(t, "shapes.svg", func(cv *Canvas) {
		names := []string{"rect847", "rect59", "rect318", "text425"}
		par := node(t, cv, names[0]).AsTree().Parent
		// the group takes the place of the frontmost item
		at := node(t, cv, names[len(names)-1]).AsTree().IndexInParent() - (len(names) - 1)
		selectNodes(t, cv, "text425", "rect59", "rect847", "rect318") // not in depth order
		cv.SelectGroup()
		gp := node(t, cv, names[0]).AsTree().Parent
		require.NotEqual(t, par, gp, "grouped")
		var got []string
		for _, k := range gp.AsTree().Children {
			got = append(got, k.AsTree().Name)
		}
		assert.Equal(t, names, got, "the depth order is kept")
		assert.Equal(t, par, gp.AsTree().Parent)
		assert.Equal(t, at, gp.AsTree().IndexInParent(), "the group is where the frontmost item was")
	})
}
