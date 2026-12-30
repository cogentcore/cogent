// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package canvas

import (
	"image"
	"image/color"
	"strings"
	"testing"
	"time"

	"cogentcore.org/core/core"
	"cogentcore.org/core/events/key"
	"cogentcore.org/core/math32"
	"cogentcore.org/core/svg"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// strokePoint returns a point in the window on the stroke of the given
// node, at the middle of its left side.
func strokePoint(t *testing.T, n svg.Node) image.Point {
	t.Helper()
	bb := n.AsNodeBase().BBox
	y := (bb.Min.Y + bb.Max.Y) / 2
	for x := bb.Min.X; x < bb.Max.X; x++ {
		pt := math32.Vec2(x, y)
		if svg.StrokeContainsPoint(n, pt, 0) && svg.StrokeContainsPoint(n, pt.Add(math32.Vec2(1, 0)), 0) {
			return pt.ToPoint()
		}
	}
	t.Fatalf("no stroke point on %s", n.AsTree().Name)
	return image.Point{}
}

// pickerClick clicks the given point with the given modifier keys, after
// the double click interval, so that clicks are not double clicks.
func pickerClick(b *core.Body, pt image.Point, mods ...key.Modifiers) {
	time.Sleep(core.DynamicsSettings.DoubleClickInterval)
	click(b, pt, mods...)
}

// TestColorPicker tests picking the stroke and fill of items with the
// color picker tool, applying them as fills and strokes with Alt and Shift
// clicks, to an item or to all of the selection, a gradient as a gradient
// of each item's own, without changing the selection, and undoing it.
func TestColorPicker(t *testing.T) {
	var stroke, boxed, plain, grad, inner1 image.Point
	var gp1 string
	runCanvas(t, "picker.svg", func(cv *Canvas) {
		cv.SetTool(PickerTool)
		stroke = strokePoint(t, node(t, cv, "rect101"))
		boxed = center(node(t, cv, "rect101"))
		plain = center(node(t, cv, "rect102"))
		grad = center(node(t, cv, "rect105"))
		inner1 = center(node(t, cv, "rect103"))
		assert.Contains(t, status(cv), ToolHelpMap[PickerTool])
	}, unlocked(func(b *core.Body, cv *Canvas) {
		pickerClick(b, stroke) // picks the stroke
		pickerClick(b, plain, key.Alt)
	}), func(cv *Canvas) {
		require.NotNil(t, cv.picked)
		assert.Equal(t, PickedPaint{Type: PaintSolid, Color: color.RGBA{0, 0, 255, 255}, Opacity: 1}, *cv.picked)
		assert.Equal(t, "#0000ff", strings.ToLower(prop(t, cv, "rect102", "fill")), "applied as the fill")
		assert.Contains(t, status(cv), "as the fill of <b>rect102</b>")
		assert.False(t, cv.EditState.HasSelected(), "the picker does not select")
	}, unlocked(func(b *core.Body, cv *Canvas) {
		pickerClick(b, boxed) // picks the fill, of half opacity
		pickerClick(b, plain, key.Shift)
	}), func(cv *Canvas) {
		assert.Equal(t, PickedPaint{Type: PaintSolid, Color: color.RGBA{255, 0, 0, 255}, Opacity: 0.5}, *cv.picked)
		assert.Contains(t, status(cv), "as the stroke of <b>rect102</b>")
		assert.Equal(t, "#ff0000", strings.ToLower(prop(t, cv, "rect102", "stroke")))
		assert.Equal(t, "0.5", prop(t, cv, "rect102", "stroke-opacity"))
		assert.Equal(t, "#0000ff", strings.ToLower(prop(t, cv, "rect102", "fill")), "the fill is kept")
		assert.Equal(t, PaintSolid, cv.PaintSetter().StrokeType, "the paint panel takes the stroke")
		selectNodes(t, cv, "rect103", "rect104")
	}, unlocked(func(b *core.Body, cv *Canvas) {
		pickerClick(b, grad) // picks the gradient
		pickerClick(b, inner1, key.Alt)
	}), func(cv *Canvas) {
		assert.Equal(t, PaintLinear, cv.picked.Type)
		assert.Equal(t, []string{"rect103", "rect104"}, cv.EditState.SelectedNames(), "the selection is kept")
		assert.Contains(t, status(cv), "as the fill of 2 items")
		gp1 = prop(t, cv, "rect103", "fill")
		gp2 := prop(t, cv, "rect104", "fill")
		assert.True(t, strings.HasPrefix(gp1, "url(#linearGradient"), gp1)
		assert.True(t, strings.HasPrefix(gp2, "url(#linearGradient"), gp2)
		assert.NotEqual(t, gp1, gp2, "each has a gradient of its own")
		assert.NotEqual(t, prop(t, cv, "rect105", "fill"), gp1)
		assert.Equal(t, PaintLinear, cv.PaintSetter().FillType, "the paint panel takes the fill")
		assert.Equal(t, "none", prop(t, cv, "rect103", "stroke"), "the stroke is kept")

		cv.Undo()
		assert.Equal(t, "#888888", strings.ToLower(prop(t, cv, "rect103", "fill")), "undone in one step")
		assert.Equal(t, "#888888", strings.ToLower(prop(t, cv, "rect104", "fill")))
	})
}

// TestColorPickerNothing tests that applying before picking, and picking
// where there is nothing, says so in the status bar and changes nothing.
func TestColorPickerNothing(t *testing.T) {
	var plain, empty image.Point
	runCanvas(t, "picker.svg", func(cv *Canvas) {
		cv.SetTool(PickerTool)
		plain = center(node(t, cv, "rect102"))
		empty = emptyPoint(t, cv)
	}, unlocked(func(b *core.Body, cv *Canvas) {
		pickerClick(b, plain, key.Alt)
	}), func(cv *Canvas) {
		assert.Contains(t, status(cv), "Click an item first to pick its color")
		assert.Equal(t, "#00ff00", strings.ToLower(prop(t, cv, "rect102", "fill")))
	}, unlocked(func(b *core.Body, cv *Canvas) {
		pickerClick(b, empty)
	}), func(cv *Canvas) {
		assert.Nil(t, cv.picked)
		assert.Contains(t, status(cv), "Nothing here to pick a color from")
	})
}
