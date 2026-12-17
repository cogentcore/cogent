// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package canvas

import (
	"image"
	"testing"

	"cogentcore.org/core/core"
	"cogentcore.org/core/events"
	"cogentcore.org/core/styles/states"
	"cogentcore.org/core/svg"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// layerOrder returns the names of the items of the given layer, in order.
func layerOrder(cv *Canvas, layer string) []string {
	var names []string
	for _, k := range cv.SVG.SVG.FindNamedElement(layer).AsTree().Children {
		names = append(names, k.AsTree().Name)
	}
	return names
}

// TestGroupOrder tests that the item of a group of one, which is ungrouped
// when a drawing is opened, and the items of an ungrouped group, take the
// place of their group, so that they are drawn as they were; and that the
// items of a layer do not get the properties of the layer (its label).
func TestGroupOrder(t *testing.T) {
	runCanvas(t, "groups.svg", func(cv *Canvas) {
		assert.Equal(t, []string{"rect100", "circle120", "rect130", "g140", "rect170"}, layerOrder(cv, "layer1"))
		assert.Equal(t, "#ff0000", prop(t, cv, "circle120", "fill"), "the style of its group")
		svg.SVGWalkDownNoDefs(cv.SVG.Root(), func(n svg.Node, nb *svg.NodeBase) bool {
			if !NodeIsLayer(n) {
				assert.NotContains(t, nb.Properties, "label", nb.Name)
			}
			return true
		})
		selectNodes(t, cv, "g140")
		cv.SelectUnGroup()
		assert.Equal(t, []string{"rect100", "circle120", "rect130", "rect150", "rect160", "rect170"}, layerOrder(cv, "layer1"))
	})
}

// clicks clicks at the center of the box of the given node n times,
// as the select tool does, and returns the names of what each selects.
func clicks(t *testing.T, cv *Canvas, name string, n int) []string {
	sv := cv.SVG
	sv.SVG.Style()
	sv.SVG.UpdateBBoxes()
	c := node(t, cv, name).AsNodeBase().BBox.Center()
	pt := image.Pt(int(c.X), int(c.Y))
	es := &cv.EditState
	var names []string
	for range n {
		sob, _ := sv.selectContainsPoint(pt, false, true, false)
		if sob == nil { // as on release, without excluding the selection
			sob, _ = sv.selectContainsPoint(pt, false, false, false)
		}
		es.SelectAction(sob, events.SelectOne, pt)
		names = append(names, sob.AsTree().Name)
	}
	return names
}

// TestSelectCycle tests that a click on a text selects it before the shapes
// at the point, even one drawn over it, and that further clicks there cycle
// through those shapes, around again, and into a group and below it.
func TestSelectCycle(t *testing.T) {
	runCanvas(t, "picktext.svg", func(cv *Canvas) {
		assert.Equal(t, []string{"text110", "rect120", "rect100", "text110", "rect120"}, clicks(t, cv, "text110", 5))
		cv.EditState.ResetSelected()
		// the group first, then into it, then what is under it, then around
		assert.Equal(t, []string{"g130", "text150", "rect140", "rect120", "rect100", "g130"}, clicks(t, cv, "text150", 6))
	})
}

// TestSelectInTreeScrolls tests that selecting an item in the tree, as the
// Select in tree menu item does, opens its group and scrolls the tree to it.
func TestSelectInTreeScrolls(t *testing.T) {
	var tvn *core.Tree
	runCanvas(t, "many.svg", func(cv *Canvas) {
		nd := node(t, cv, "rect890")
		cv.SelectNodeInTree(nd, events.SelectOne)
		tvn = cv.tree.FindSyncNode(nd)
		require.NotNil(t, tvn)
	}, func(cv *Canvas) {
		assert.True(t, tvn.StateIs(states.Selected))
		assert.False(t, tvn.Geom.TotalBBox.Empty(), "scrolled to: %v", tvn.Geom.TotalBBox)
	})
}
