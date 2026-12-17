// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package canvas

import (
	"image"
	"image/color"
	"strings"
	"testing"

	"cogentcore.org/core/base/reflectx"
	"cogentcore.org/core/colors"
	"cogentcore.org/core/colors/gradient"
	"cogentcore.org/core/core"
	"cogentcore.org/core/events/key"
	"cogentcore.org/core/math32"
	"cogentcore.org/core/svg"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// gradHandlePoint returns the point in the window of the handle of the
// given kind (and stop, for a stop) of the gradient of the given property
// of the given item, which must be selected.
func gradHandlePoint(t *testing.T, cv *Canvas, name, prop string, kind GradHandles, stop int) image.Point {
	t.Helper()
	ge := cv.SVG.gradOf(node(t, cv, name), prop)
	require.NotNil(t, ge, name)
	for _, h := range gradHandles(ge) {
		if h.kind == kind && (kind != GradStop || h.stop == stop) {
			return h.pos.Add(math32.FromPoint(cv.Scene.SceneGeom.Pos)).ToPointRound()
		}
	}
	t.Fatalf("no %s handle of %s", kind, name)
	return image.Point{}
}

// sharedStops returns the stops of the shared gradient with the given name.
func sharedStops(t *testing.T, cv *Canvas, name string) []gradient.Stop {
	t.Helper()
	gr, ok := cv.SSVG().FindDefByName(name).(*svg.Gradient)
	require.True(t, ok, name)
	return gr.Grad.AsBase().Stops
}

// near asserts that the given points are within 2 pixels.
func near(t *testing.T, want, got math32.Vector2, msg string) {
	t.Helper()
	assert.LessOrEqual(t, want.DistanceTo(got), float32(2), "%s: want %v, got %v", msg, want, got)
}

// TestGradientHandles tests the handles of the gradient tool: shown for the
// gradients of the selection, moving the end of an axis with a drag (and
// with Control in 15° steps), adding a stop on the axis with the color of
// the gradient there, moving it, setting its color in the shared stops
// (for all their items), applying the picked color to a stop with Alt,
// deleting stops but the last two, and undoing.
func TestGradientHandles(t *testing.T) {
	var start, end, target, mid, threeq image.Point
	runCanvas(t, "picker.svg", func(cv *Canvas) {
		cv.SetTool(GradientTool)
		assert.Contains(t, status(cv), ToolHelpMap[GradientTool])
		selectNodes(t, cv, "rect105")
		sp, ok := SpriteByName(cv.SVG, SpGradient, SpNone, 0)
		require.True(t, ok, "the handles are shown")
		assert.True(t, sp.Active)
		ges := cv.SVG.gradEdits()
		require.Len(t, ges, 1)
		start = gradHandlePoint(t, cv, "rect105", "fill", GradStart, 0)
		end = gradHandlePoint(t, cv, "rect105", "fill", GradEnd, 1)
		target = end.Add(image.Pt(-10, 60))
		assert.Equal(t, start.Y, end.Y, "a horizontal axis")
	}, unlocked(func(b *core.Body, cv *Canvas) {
		dragMods(b, end, target)
		waitHandled(b)
	}), func(cv *Canvas) {
		near(t, math32.FromPoint(target), math32.FromPoint(gradHandlePoint(t, cv, "rect105", "fill", GradEnd, 1)), "the end moved")
		near(t, math32.FromPoint(start), math32.FromPoint(gradHandlePoint(t, cv, "rect105", "fill", GradStart, 0)), "the start stays")
		assert.Contains(t, status(cv), "Moved the end of the fill gradient of <b>rect105</b>")
		cv.Undo()
		selectNodes(t, cv, "rect105")
		near(t, math32.FromPoint(end), math32.FromPoint(gradHandlePoint(t, cv, "rect105", "fill", GradEnd, 1)), "undone")
	}, unlocked(func(b *core.Body, cv *Canvas) {
		dragMods(b, end, end.Add(image.Pt(-30, 33)), key.Control) // close to 45°
		waitHandled(b)
	}), func(cv *Canvas) {
		e := math32.FromPoint(gradHandlePoint(t, cv, "rect105", "fill", GradEnd, 1))
		d := e.Sub(math32.FromPoint(start))
		deg := math32.RadToDeg(math32.Atan2(d.Y, d.X))
		assert.InDelta(t, 15, deg, 0.5, "constrained to 15°: %v", d) // (at about 13°)
		cv.Undo()
		selectNodes(t, cv, "rect105")

		mid = start.Add(end).Div(2)
		threeq = start.Add(end.Sub(start).Mul(3).Div(4))
		require.True(t, cv.SVG.GradientAddStop(mid))
		stops := sharedStops(t, cv, "linearGradient59")
		require.Len(t, stops, 3, "added to the shared stops")
		assert.InDelta(t, 0.5, stops[1].Pos, 0.02)
		c := colors.AsRGBA(stops[1].Color)
		assert.InDelta(t, 128, int(c.R), 3, "blended blue and white: %v", c)
		assert.InDelta(t, 255, int(c.B), 3)
		require.NotNil(t, cv.gradStop)
		assert.Equal(t, 1, cv.gradStop.index, "the new stop is selected")
		assert.Contains(t, status(cv), "Stop 2 of 3 of the fill gradient of <b>rect105</b>")
		assert.Len(t, gradStops(cv.SVG.gradOf(node(t, cv, "rect105"), "fill")), 3, "the item has them")
		for _, g := range cv.EditState.Gradients {
			if g.Name == "linearGradient59" {
				assert.Len(t, g.Stops, 3, "the gradients of the Paint panel have them")
			}
		}
		assert.False(t, cv.SVG.GradientAddStop(math32.Vec2(5, 5).ToPoint()), "not on an axis")
	}, unlocked(func(b *core.Body, cv *Canvas) {
		pickerClick(b, mid) // selects it, without moving it
		dragMods(b, mid, threeq)
		waitHandled(b)
	}), func(cv *Canvas) {
		stops := sharedStops(t, cv, "linearGradient59")
		assert.InDelta(t, 0.75, stops[1].Pos, 0.03, "moved along the axis")
		assert.Contains(t, status(cv), "Moved stop 2 of the fill gradient of <b>rect105</b>")

		cv.SetGradStopColor(color.RGBA{255, 0, 0, 255}, true)
		stops = sharedStops(t, cv, "linearGradient59")
		assert.Equal(t, color.RGBA{255, 0, 0, 255}, colors.AsRGBA(stops[1].Color))
		own := gradStops(cv.SVG.gradOf(node(t, cv, "rect105"), "fill"))
		assert.Equal(t, color.RGBA{255, 0, 0, 255}, colors.AsRGBA(own[1].Color), "the items with the stops have it")
		pv := cv.PaintSetter()
		assert.Equal(t, color.RGBA{255, 0, 0, 255}, colors.AsRGBA(pv.fillStop), "the Paint panel shows it")

		cv.picked = &PickedPaint{Type: PaintSolid, Color: color.RGBA{0, 255, 0, 255}, Opacity: 0.5}
	}, unlocked(func(b *core.Body, cv *Canvas) {
		pickerClick(b, start, key.Alt) // the first stop
	}), func(cv *Canvas) {
		stops := sharedStops(t, cv, "linearGradient59")
		assert.Equal(t, color.RGBA{0, 255, 0, 255}, colors.AsRGBA(stops[0].Color), "the picked color")
		assert.InDelta(t, 0.5, stops[0].Opacity, 0.01)
		near(t, math32.FromPoint(start), math32.FromPoint(gradHandlePoint(t, cv, "rect105", "fill", GradStart, 0)), "not moved")

		cv.SelectGradStop(node(t, cv, "rect105"), "fill", 1)
		require.True(t, cv.SVG.GradientDeleteStop())
		assert.Len(t, sharedStops(t, cv, "linearGradient59"), 2, "deleted")
		cv.SelectGradStop(node(t, cv, "rect105"), "fill", 1)
		cv.SVG.GradientDeleteStop()
		assert.Len(t, sharedStops(t, cv, "linearGradient59"), 2, "kept")
		assert.Contains(t, status(cv), "at least two stops")

		cv.Undo()
		assert.Len(t, sharedStops(t, cv, "linearGradient59"), 3, "undone")

		selectNodes(t, cv, "rect105")
		cv.SetTool(SelectTool)
		sp, _ := SpriteByName(cv.SVG, SpGradient, SpNone, 0)
		assert.False(t, sp.Active, "hidden with another tool")
		assert.Equal(t, []string{"rect105"}, cv.EditState.SelectedNames(), "the selection is kept")
	})
}

// TestGradientDraw tests drawing new gradients across items with the
// gradient tool: a linear fill of an item's own, with the stops of the
// Paint panel, a stroke with Shift, a radial one when the Paint panel is
// set to radial, drawing again the axis of an item's gradient, and that a
// click selects the item clicked.
func TestGradientDraw(t *testing.T) {
	var plainL, plainR, inner, innerR, boxedL, boxedR image.Point
	var fill102 string
	runCanvas(t, "picker.svg", func(cv *Canvas) {
		cv.SetTool(GradientTool)
		bb := node(t, cv, "rect102").AsNodeBase().BBox
		plainL = image.Pt(int(bb.Min.X)+20, int(bb.Center().Y))
		plainR = image.Pt(int(bb.Max.X)-20, int(bb.Center().Y))
		inner = center(node(t, cv, "rect103"))
		innerR = inner.Add(image.Pt(30, 0))
		bb = node(t, cv, "rect101").AsNodeBase().BBox
		boxedL = image.Pt(int(bb.Min.X)+40, int(bb.Center().Y))
		boxedR = image.Pt(int(bb.Max.X)-40, int(bb.Center().Y))
	}, unlocked(func(b *core.Body, cv *Canvas) {
		pickerClick(b, inner)
	}), func(cv *Canvas) {
		assert.Equal(t, []string{"rect103"}, cv.EditState.SelectedNames(), "a click selects")
		selectNodes(t, cv, "rect102") // already selected, as a new item is
	}, unlocked(func(b *core.Body, cv *Canvas) {
		dragMods(b, plainL, plainR)
		waitHandled(b)
	}), func(cv *Canvas) {
		fill := prop(t, cv, "rect102", "fill")
		fill102 = fill
		assert.True(t, strings.HasPrefix(fill, "url(#linearGradient"), fill)
		assert.Equal(t, []string{"rect102"}, cv.EditState.SelectedNames(), "selected")
		ge := cv.SVG.gradOf(node(t, cv, "rect102"), "fill")
		require.NotNil(t, ge)
		assert.Equal(t, cv.PaintSetter().FillStops, ge.gr.StopsName, "the stops of the Paint panel")
		near(t, math32.FromPoint(plainL), math32.FromPoint(gradHandlePoint(t, cv, "rect102", "fill", GradStart, 0)), "start")
		near(t, math32.FromPoint(plainR), math32.FromPoint(gradHandlePoint(t, cv, "rect102", "fill", GradEnd, 1)), "end")
		assert.Contains(t, status(cv), "Drew the fill gradient of <b>rect102</b>")
		pv := cv.PaintSetter()
		assert.Equal(t, PaintLinear, pv.FillType, "the Paint panel shows the gradient")
		assert.Equal(t, PaintLinear, paintSwitches(pv, "fill-lab").SelectedItem().Value, "its switches")
	}, unlocked(func(b *core.Body, cv *Canvas) {
		dragMods(b, plainR.Add(image.Pt(0, -30)), plainL.Add(image.Pt(0, -30))) // drawn again, reversed (off the handles)
		waitHandled(b)
	}), func(cv *Canvas) {
		near(t, math32.FromPoint(plainR.Add(image.Pt(0, -30))), math32.FromPoint(gradHandlePoint(t, cv, "rect102", "fill", GradStart, 0)), "start again")
		assert.Equal(t, fill102, prop(t, cv, "rect102", "fill"), "the same gradient")
	}, unlocked(func(b *core.Body, cv *Canvas) {
		dragMods(b, boxedL, boxedR, key.Shift)
		waitHandled(b)
	}), func(cv *Canvas) {
		stroke := prop(t, cv, "rect101", "stroke")
		assert.True(t, strings.HasPrefix(stroke, "url(#linearGradient"), stroke)
		assert.Equal(t, "#ff0000", strings.ToLower(prop(t, cv, "rect101", "fill")), "the fill is kept")
		pv := cv.PaintSetter()
		pv.FillType = PaintRadial
	}, unlocked(func(b *core.Body, cv *Canvas) {
		dragMods(b, inner, innerR)
		waitHandled(b)
	}), func(cv *Canvas) {
		fill := prop(t, cv, "rect103", "fill")
		assert.True(t, strings.HasPrefix(fill, "url(#radialGradient"), fill)
		near(t, math32.FromPoint(inner), math32.FromPoint(gradHandlePoint(t, cv, "rect103", "fill", GradCenter, 0)), "center")
		near(t, math32.FromPoint(innerR), math32.FromPoint(gradHandlePoint(t, cv, "rect103", "fill", GradRadiusX, 1)), "radius")
		assert.Equal(t, "#888888", strings.ToLower(prop(t, cv, "rect104", "fill")), "the other item of the group is kept")
	})
}

// TestGradientShared tests that moving the handles of a gradient that
// another item uses too gives the item a gradient of its own, with the
// same stops, and that a gradient in bounding box units is converted to
// the coordinates of the item, where it stays.
func TestGradientShared(t *testing.T) {
	var end, target image.Point
	runCanvas(t, "picker.svg", func(cv *Canvas) {
		cv.SetTool(GradientTool)
		node(t, cv, "rect104").AsNodeBase().SetProperty("fill", "url(#linearGradient318)")
		cv.SVG.UpdateView()
		selectNodes(t, cv, "rect105")
		end = gradHandlePoint(t, cv, "rect105", "fill", GradEnd, 1)
		target = end.Add(image.Pt(0, 40))
	}, unlocked(func(b *core.Body, cv *Canvas) {
		dragMods(b, end, target)
		waitHandled(b)
	}), func(cv *Canvas) {
		f105 := prop(t, cv, "rect105", "fill")
		assert.NotEqual(t, "url(#linearGradient318)", f105, "a gradient of its own")
		assert.Equal(t, "url(#linearGradient318)", prop(t, cv, "rect104", "fill"), "the other keeps it")
		ge := cv.SVG.gradOf(node(t, cv, "rect105"), "fill")
		assert.Equal(t, "linearGradient59", ge.gr.StopsName, "the same stops")
		near(t, math32.FromPoint(target), math32.FromPoint(gradHandlePoint(t, cv, "rect105", "fill", GradEnd, 1)), "moved")
		g318 := cv.SSVG().FindDefByName("linearGradient318").(*svg.Gradient).Grad.(*gradient.Linear)
		assert.Equal(t, math32.Vec2(1100, 400), g318.End, "the shared one is kept")

		// a gradient in bounding box units, converted in place
		n := node(t, cv, "rect102")
		ssv := cv.SSVG()
		gr, url := ssv.GradientNew(false)
		gr.StopsName = "linearGradient59"
		lg := gr.Grad.(*gradient.Linear)
		lg.Units = gradient.ObjectBoundingBox
		lg.Start, lg.End = math32.Vec2(0, 0.5), math32.Vec2(1, 0.5)
		ssv.GradientUpdateStops(gr)
		n.AsNodeBase().SetProperty("fill", url)
		selectNodes(t, cv, "rect102")
		ge = cv.SVG.gradOf(n, "fill")
		before := gradHandles(ge)
		cv.SVG.gradOwn(ge)
		assert.Equal(t, gradient.UserSpaceOnUse, lg.Units)
		assert.Equal(t, math32.Vec2(100, 475), lg.Start, "in the coordinates of the item")
		assert.Equal(t, math32.Vec2(250, 475), lg.End)
		after := gradHandles(ge)
		for i := range before {
			near(t, before[i].pos, after[i].pos, "the handles stay")
		}
	})
}

// TestGradientNewItem tests drawing a gradient across a new rectangle, as
// drawn with the rectangle tool, after choosing the gradient tool by its
// key: the Paint panel shows its fill as linear right away.
func TestGradientNewItem(t *testing.T) {
	var a, z image.Point
	runCanvas(t, "picker.svg", func(cv *Canvas) {
		cv.SetTool(RectTool)
		a = emptyPoint(t, cv)
		z = a.Add(image.Pt(120, 80))
	}, unlocked(func(b *core.Body, cv *Canvas) {
		dragMods(b, a, z)
		waitHandled(b)
		sysEvents(b).KeyChord('g', 0, 0)
		waitHandled(b)
		dragMods(b, a.Add(image.Pt(20, 40)), z.Add(image.Pt(-20, -40)))
		waitHandled(b)
	}), func(cv *Canvas) {
		es := &cv.EditState
		assert.Equal(t, GradientTool, es.Tool)
		sels := es.SelectedList(reflectx.Ascending)
		require.Len(t, sels, 1)
		fill := prop(t, cv, sels[0].AsTree().Name, "fill")
		assert.True(t, strings.HasPrefix(fill, "url(#linearGradient"), fill)
		pv := cv.PaintSetter()
		assert.Equal(t, PaintLinear, pv.FillType)
		assert.Equal(t, PaintLinear, paintSwitches(pv, "fill-lab").SelectedItem().Value)
		assert.Nil(t, cv.SVG.gradDrag, "the drag is done")
	})
}

// TestNewItemGradient tests that an item drawn with a gradient in the
// Paint panel gets the gradient over its whole box, at its end: radial
// at its center with half its larger size as its radius, linear from its
// left to its right.
func TestNewItemGradient(t *testing.T) {
	var a, z, a2, z2 image.Point
	var rect string
	runCanvas(t, "picker.svg", func(cv *Canvas) {
		pv := cv.PaintSetter()
		pv.FillType = PaintRadial
		pv.FillStops = cv.DefaultGradient()
		cv.SetTool(RectTool)
		a = emptyPoint(t, cv)
		z = a.Add(image.Pt(120, 80))
	}, unlocked(func(b *core.Body, cv *Canvas) {
		dragMods(b, a, z)
		waitHandled(b)
	}), func(cv *Canvas) {
		sels := cv.EditState.SelectedList(reflectx.Ascending)
		require.Len(t, sels, 1)
		rect = sels[0].AsTree().Name
		fill := prop(t, cv, rect, "fill")
		assert.True(t, strings.HasPrefix(fill, "url(#radialGradient"), fill)
		bb := sels[0].AsNodeBase().BBox.Translate(math32.FromPoint(cv.Scene.SceneGeom.Pos))
		near(t, bb.Center(), math32.FromPoint(gradHandlePoint(t, cv, rect, "fill", GradCenter, 0)), "center")
		near(t, math32.Vec2(bb.Max.X, bb.Center().Y), math32.FromPoint(gradHandlePoint(t, cv, rect, "fill", GradRadiusX, 1)), "radius")
		pv := cv.PaintSetter()
		pv.FillType = PaintLinear
		cv.SetTool(EllipseTool)
		a2 = a.Add(image.Pt(0, 100))
		z2 = a2.Add(image.Pt(100, 60))
	}, unlocked(func(b *core.Body, cv *Canvas) {
		dragMods(b, a2, z2)
		waitHandled(b)
	}), func(cv *Canvas) {
		sels := cv.EditState.SelectedList(reflectx.Ascending)
		require.Len(t, sels, 1)
		name := sels[0].AsTree().Name
		assert.NotEqual(t, rect, name)
		fill := prop(t, cv, name, "fill")
		assert.True(t, strings.HasPrefix(fill, "url(#linearGradient"), fill)
		bb := sels[0].AsNodeBase().BBox.Translate(math32.FromPoint(cv.Scene.SceneGeom.Pos))
		near(t, bb.Min, math32.FromPoint(gradHandlePoint(t, cv, name, "fill", GradStart, 0)), "start")
		near(t, math32.Vec2(bb.Max.X, bb.Min.Y), math32.FromPoint(gradHandlePoint(t, cv, name, "fill", GradEnd, 1)), "end")
	})
}
