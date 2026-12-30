// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package canvas2d

import (
	"image/color"
	"math"
	"testing"

	"cogentcore.org/core/text/rich"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var (
	red    = Solid{R: 255, A: 255}
	blue   = Solid{B: 255, A: 255}
	green  = Solid{G: 255, A: 255}
	clear0 = Solid{}
)

// at returns the color of the given pixel.
func at(c *Canvas, x, y int) Solid {
	if c.image() == nil {
		return clear0
	}
	return Solid(c.img.RGBAAt(x, y))
}

// near asserts that the pixel has about the given color.
func near(t *testing.T, want Solid, c *Canvas, x, y int, tol int, msg ...string) {
	t.Helper()
	got := at(c, x, y)
	for _, d := range []int{int(want.R) - int(got.R), int(want.G) - int(got.G), int(want.B) - int(got.B), int(want.A) - int(got.A)} {
		if d > tol || d < -tol {
			assert.Equal(t, want, got, "%v at %d, %d", msg, x, y)
			return
		}
	}
}

func TestRects(t *testing.T) {
	c := New(20, 20, false)
	assert.Equal(t, clear0, at(c, 5, 5))
	c.Fill = red
	c.FillRect(2, 2, 10, 10)
	near(t, red, c, 2, 2, 0)
	near(t, red, c, 11, 11, 0)
	near(t, clear0, c, 12, 12, 0)
	near(t, clear0, c, 1, 1, 0)
	c.ClearRect(4, 4, 2, 2)
	near(t, clear0, c, 5, 5, 0)
	near(t, red, c, 6, 6, 0)
	c.Fill = blue
	c.FillRect(12, 18, 8, -4.5) // half of a row
	near(t, blue, c, 13, 17, 0)
	near(t, Solid{B: 128, A: 128}, c, 13, 13, 1)
	c.Alpha = 0.5
	c.FillRect(2, 2, 1, 1)
	near(t, Solid{R: 127, B: 128, A: 255}, c, 2, 2, 1)

	c.Alpha = 1
	c.Reset()
	c.Stroke = green
	c.LineWidth = 2
	c.StrokeRect(5, 5, 10, 10)
	near(t, green, c, 4, 4, 0)
	near(t, green, c, 5, 9, 0)
	near(t, clear0, c, 6, 6, 0)
	near(t, clear0, c, 3, 3, 0)

	o := New(4, 4, true)
	near(t, Solid{A: 255}, o, 1, 1, 0)
	o.Fill = red
	o.FillRect(0, 0, 4, 4)
	o.ClearRect(0, 0, 2, 2)
	near(t, Solid{A: 255}, o, 1, 1, 0)

	New(0, 5, false).FillRect(0, 0, 5, 5) // (nothing to draw on)
	New(1<<20, 1<<20, false).FillRect(0, 0, 5, 5)
}

func TestPaths(t *testing.T) {
	c := New(40, 40, false)
	c.Fill = red
	p := c.Path()
	require.NoError(t, p.Ellipse(Identity, 20, 20, 10, 10, 0, 0, 2*math.Pi, false))
	c.FillPath(nil, false)
	near(t, red, c, 20, 20, 0)
	near(t, red, c, 20, 11, 0)
	near(t, clear0, c, 11, 11, 0) // (out of the circle, in its box)
	assert.True(t, c.InPath(nil, 20, 29, false))
	assert.False(t, c.InPath(nil, 28, 28, false))
	assert.Equal(t, ErrIndexSize, p.Ellipse(Identity, 0, 0, -1, 1, 0, 0, 1, false))

	// a hole, by the evenodd rule only
	c.Reset()
	c.Fill = red
	p.Rect(Identity, 0, 0, 30, 30)
	p.Rect(Identity, 10, 10, 10, 10)
	c.FillPath(nil, true)
	near(t, clear0, c, 15, 15, 0)
	assert.False(t, c.InPath(nil, 15, 15, true))
	assert.True(t, c.InPath(nil, 15, 15, false))
	c.FillPath(nil, false)
	near(t, red, c, 15, 15, 0)

	// the point after closing is the start
	c.Reset()
	c.Stroke, c.LineWidth = blue, 2
	p.MoveTo(Identity, 10, 10)
	p.LineTo(Identity, 20, 10)
	p.LineTo(Identity, 20, 20)
	p.Close()
	p.LineTo(Identity, 10, 30)
	c.StrokePath(nil)
	near(t, blue, c, 10, 25, 0)
	near(t, blue, c, 15, 10, 0)

	// the path keeps its place when the transform changes
	c.Reset()
	c.Fill = green
	p.Rect(Matrix{A: 2, D: 2, E: 10}, 0, 0, 5, 5)
	c.Transform = Matrix{A: 9, D: 9}
	c.FillPath(nil, false)
	near(t, green, c, 19, 9, 0)
	near(t, clear0, c, 21, 5, 0)
	near(t, clear0, c, 9, 5, 0)

	// a Path2D is transformed as it is drawn
	c.Reset()
	c.Fill = green
	c.Transform = Matrix{A: 2, D: 2, E: 10}
	d := ParsePath("M0 0h5v5h-5z")
	c.FillPath(d, false)
	near(t, green, c, 19, 9, 0)
	near(t, clear0, c, 21, 5, 0)
	assert.True(t, c.InPath(d, 15, 5, false))

	// the arc of a corner
	c.Reset()
	c.Stroke, c.LineWidth = red, 2
	p.MoveTo(Identity, 5, 5)
	require.NoError(t, p.ArcTo(Identity, 35, 5, 35, 35, 20))
	p.LineTo(Identity, 35, 35)
	c.StrokePath(nil)
	near(t, red, c, 10, 5, 0)
	near(t, red, c, 34, 30, 0)
	near(t, clear0, c, 34, 5, 0)
	near(t, red, c, 29, 10, 20) // (at 45 degrees of the circle around 15, 25)

	// round corners
	c.Reset()
	c.Fill = red
	r := [2]float64{8, 8}
	p.RoundRect(Identity, 5, 5, 30, 30, [4][2]float64{r, {}, r, r})
	c.FillPath(nil, false)
	near(t, clear0, c, 5, 5, 0)
	near(t, red, c, 34, 5, 0)
	near(t, clear0, c, 34, 34, 0)
	near(t, red, c, 20, 5, 0)
}

func TestStrokes(t *testing.T) {
	c := New(60, 40, false)
	c.Stroke, c.LineWidth = red, 6
	p := c.Path()
	line := func(caps Cap) {
		c.Reset()
		c.Stroke, c.LineWidth, c.LineCap = red, 6, caps
		p.MoveTo(Identity, 10, 20)
		p.LineTo(Identity, 40, 20)
		c.StrokePath(nil)
	}
	line(Butt)
	near(t, red, c, 10, 18, 0)
	near(t, clear0, c, 9, 20, 0)
	line(Square)
	near(t, red, c, 7, 17, 0)
	near(t, clear0, c, 6, 20, 0)
	line(RoundCap)
	near(t, red, c, 8, 20, 0)
	near(t, clear0, c, 7, 17, 10)

	// dashes, with an offset that can be negative
	for _, off := range []float64{0, -20, 40} {
		c.Reset()
		c.Stroke, c.LineWidth, c.Dash, c.DashOffset = red, 4, []float64{5, 5, 5, 5}, off
		p.MoveTo(Identity, 0, 20)
		p.LineTo(Identity, 60, 20)
		c.StrokePath(nil)
		near(t, red, c, 2, 20, 0)
		near(t, clear0, c, 7, 20, 0)
		near(t, red, c, 12, 20, 0)
		assert.True(t, c.InStroke(nil, 12, 20.5))
		assert.False(t, c.InStroke(nil, 7, 20.5))
	}

	// the pen is transformed: 2 wide across, and 10 high
	c.Reset()
	c.Stroke, c.LineWidth = red, 2
	c.Transform = Matrix{A: 1, D: 5}
	p.Rect(c.Transform, 20, 2, 20, 5)
	c.StrokePath(nil)
	near(t, red, c, 19, 20, 5)
	near(t, clear0, c, 18, 20, 5)
	near(t, clear0, c, 21, 20, 5)
	near(t, red, c, 30, 14, 5)
	near(t, clear0, c, 30, 15, 5)
	near(t, red, c, 30, 5, 5)
	near(t, clear0, c, 30, 4, 5)

	// joins
	corner := func(j Join) {
		c.Reset()
		c.Stroke, c.LineWidth, c.LineJoin = red, 10, j
		p.MoveTo(Identity, 10, 35)
		p.LineTo(Identity, 10, 10)
		p.LineTo(Identity, 40, 10)
		c.StrokePath(nil)
	}
	corner(Miter)
	near(t, red, c, 5, 5, 0)
	corner(Bevel)
	near(t, clear0, c, 5, 5, 0)
	near(t, clear0, c, 6, 6, 0)
	corner(RoundJoin)
	near(t, clear0, c, 5, 5, 0)
	near(t, red, c, 7, 7, 0)
}

func TestClip(t *testing.T) {
	c := New(40, 40, false)
	c.Save()
	c.Path().Rect(Identity, 10, 10, 20, 20)
	c.Clip(nil, false)
	assert.Nil(t, c.mask) // (whole pixels)
	c.Save()
	c.Path().Reset()
	require.NoError(t, c.Path().Ellipse(Identity, 30, 20, 10, 10, 0, 0, 7, false))
	c.Clip(nil, false)
	c.Fill = red
	c.FillRect(0, 0, 40, 40)
	near(t, red, c, 25, 20, 0)
	near(t, clear0, c, 32, 20, 0)
	near(t, clear0, c, 15, 20, 0)
	near(t, clear0, c, 21, 11, 0)
	c.Restore()
	c.Fill = blue
	c.FillRect(0, 0, 40, 40)
	near(t, blue, c, 15, 20, 0)
	near(t, clear0, c, 5, 20, 0)
	c.Restore()
	c.FillRect(0, 0, 40, 40)
	near(t, Solid{A: 255}, c, 5, 20, 0)
	c.Restore() // (nothing more)
	c.Path().Reset()
	c.Clip(nil, false)
	c.Fill = green
	c.FillRect(0, 0, 40, 40)
	near(t, Solid{A: 255}, c, 5, 20, 0)
}

func TestGradients(t *testing.T) {
	c := New(100, 20, false)
	g := &Gradient{Type: Linear, X0: 10, X1: 90}
	c.Fill = g
	c.FillRect(0, 0, 100, 20) // (nothing, without stops)
	near(t, clear0, c, 50, 10, 0)
	assert.Equal(t, ErrIndexSize, g.AddStop(2, color.NRGBA(red)))
	require.NoError(t, g.AddStop(1, color.NRGBA(blue)))
	require.NoError(t, g.AddStop(0, color.NRGBA(red)))
	c.FillRect(0, 0, 100, 20)
	near(t, red, c, 5, 10, 0)
	near(t, blue, c, 95, 10, 0)
	near(t, Solid{R: 128, B: 127, A: 255}, c, 50, 10, 3)

	// to a transparent color, without going through black
	f := &Gradient{Type: Linear, X1: 100}
	f.AddStop(0, color.NRGBA{R: 255, A: 255})
	f.AddStop(1, color.NRGBA{R: 255})
	c.Reset()
	c.Fill = f
	c.FillRect(0, 0, 100, 20)
	near(t, Solid{R: 127, A: 127}, c, 50, 10, 3)

	r := &Gradient{Type: Radial, X0: 50, Y0: 10, X1: 50, Y1: 10, R1: 10}
	r.AddStop(0, color.NRGBA(red))
	r.AddStop(1, color.NRGBA(blue))
	c.Reset()
	c.Fill = r
	c.FillRect(0, 0, 100, 20)
	near(t, red, c, 50, 10, 20)
	near(t, blue, c, 70, 10, 0)
	near(t, Solid{R: 128, B: 127, A: 255}, c, 55, 10, 20)

	// a cone, which paints nothing on the other side
	r = &Gradient{Type: Radial, X0: 30, Y0: 10, R0: 2, X1: 50, Y1: 10, R1: 6}
	r.AddStop(0, color.NRGBA(red))
	r.AddStop(1, color.NRGBA(blue))
	c.Reset()
	c.Fill = r
	c.FillRect(0, 0, 100, 20)
	near(t, clear0, c, 5, 10, 0)
	near(t, blue, c, 70, 10, 0)

	k := &Gradient{Type: Conic, X0: 50, Y0: 10}
	k.AddStop(0, color.NRGBA(red))
	k.AddStop(0.5, color.NRGBA(blue))
	k.AddStop(0.5, color.NRGBA(green))
	k.AddStop(1, color.NRGBA(green))
	c.Reset()
	c.Fill = k
	c.FillRect(0, 0, 100, 20)
	near(t, red, c, 95, 10, 5)
	near(t, blue, c, 5, 10, 5)
	near(t, green, c, 50, 2, 0)
}

func testImage() *Image {
	src := New(4, 2, false)
	src.Fill = red
	src.FillRect(0, 0, 2, 2)
	src.Fill = blue
	src.FillRect(2, 0, 2, 2)
	return NewImage(src.Snapshot())
}

func TestImages(t *testing.T) {
	im := testImage()
	c := New(40, 40, false)
	c.DrawImage(im, 0, 0, 4, 2, 5, 5, 4, 2)
	near(t, red, c, 5, 5, 0)
	near(t, blue, c, 8, 6, 0)
	near(t, clear0, c, 9, 6, 0)
	c.Reset()
	c.Smoothing = false
	c.DrawImage(im, 0, 0, 4, 2, 0, 0, 40, 20)
	near(t, red, c, 19, 10, 0)
	near(t, blue, c, 20, 10, 0)
	c.Reset()
	c.DrawImage(im, 0, 0, 4, 2, 0, 0, 40, 20)
	near(t, red, c, 0, 10, 0) // (its edges are not faded)
	near(t, Solid{R: 128, B: 128, A: 255}, c, 20, 10, 15)
	c.Reset()
	c.DrawImage(im, 2, 0, 2, 2, 0, 0, 40, 20) // (only its part)
	near(t, blue, c, 0, 10, 0)
	c.Reset()
	c.DrawImage(im, -4, 0, 8, 2, 0, 0, 40, 20) // (partly out of it)
	near(t, clear0, c, 10, 10, 0)
	near(t, red, c, 25, 10, 5)
	c.Reset()
	c.Transform = Matrix{A: 0, B: 1, C: -1, D: 0, E: 20} // a quarter turn
	c.DrawImage(im, 0, 0, 4, 2, 0, 0, 40, 20)
	near(t, red, c, 10, 5, 0)
	near(t, blue, c, 10, 35, 0)

	// much smaller: all of its pixels count
	big := New(64, 64, false)
	for i := range 32 {
		big.FillRect(float64(i*2), 0, 1, 64)
	}
	c.Reset()
	c.DrawImage(NewImage(big.Snapshot()), 0, 0, 64, 64, 0, 0, 4, 4)
	near(t, Solid{A: 128}, c, 2, 2, 2)

	c.Reset()
	c.Fill = &Pattern{Image: im, RepeatX: true, Transform: Identity}
	c.FillRect(0, 0, 40, 40)
	near(t, red, c, 36, 1, 0)
	near(t, blue, c, 38, 1, 0)
	near(t, clear0, c, 36, 3, 0)
	assert.False(t, c.Tainted)
	im.Tainted = true
	c.FillRect(0, 0, 1, 1)
	assert.True(t, c.Tainted)
	_, err := c.Pixels(0, 0, 1, 1)
	assert.Equal(t, ErrSecurity, err)
}

func TestComposite(t *testing.T) {
	for _, tt := range []struct {
		op                 string
		both, src, dst, no Solid
	}{
		{"source-over", blue, blue, red, clear0},
		{"source-atop", blue, clear0, red, clear0},
		{"destination-over", red, blue, red, clear0},
		{"destination-out", clear0, clear0, red, clear0},
		{"xor", clear0, blue, red, clear0},
		{"lighter", Solid{R: 255, B: 255, A: 255}, blue, red, clear0},
		{"copy", blue, blue, clear0, clear0},
		{"source-in", blue, clear0, clear0, clear0},
		{"source-out", clear0, blue, clear0, clear0},
		{"destination-in", red, clear0, clear0, clear0},
		{"destination-atop", red, blue, clear0, clear0},
		{"multiply", Solid{A: 255}, blue, red, clear0},
		{"screen", Solid{R: 255, B: 255, A: 255}, blue, red, clear0},
		{"darken", Solid{A: 255}, blue, red, clear0},
		{"difference", Solid{R: 255, B: 255, A: 255}, blue, red, clear0},
		{"luminosity", Solid{R: 94, A: 255}, blue, red, clear0},
	} {
		op, ok := ParseCompositeOp(tt.op)
		require.True(t, ok, tt.op)
		assert.Equal(t, tt.op, op.String())
		c := New(40, 40, false)
		c.Fill = red
		c.FillRect(0, 0, 20, 40)
		c.Op = op
		c.Fill = blue
		c.FillRect(10, 0, 20, 40)
		near(t, tt.both, c, 15, 5, 1, tt.op)
		near(t, tt.src, c, 25, 5, 1, tt.op)
		near(t, tt.dst, c, 5, 5, 1, tt.op)
		near(t, tt.no, c, 35, 5, 1, tt.op)
	}
	_, ok := ParseCompositeOp("bad")
	assert.False(t, ok)
}

func TestShadow(t *testing.T) {
	c := New(60, 40, false)
	c.Fill, c.Shadow = red, color.RGBA(blue)
	c.ShadowX, c.ShadowY = 20, 5
	c.Transform = Matrix{A: 2, D: 2} // (which shadows do not have)
	c.FillRect(2, 2, 5, 5)
	near(t, red, c, 5, 5, 0)
	near(t, blue, c, 25, 10, 0)
	near(t, clear0, c, 20, 10, 0)
	c.Reset()
	c.Fill, c.Shadow = red, color.RGBA(blue)
	c.ShadowX = 1000
	c.FillRect(-990, 5, 10, 10) // (only its shadow is seen)
	near(t, blue, c, 12, 10, 0)
	c.Reset()
	c.Fill, c.Shadow, c.ShadowBlur = red, color.RGBA(blue), 10
	c.FillRect(20, 10, 20, 20)
	near(t, red, c, 30, 20, 0)
	near(t, Solid{B: 115, A: 115}, c, 19, 20, 15) // (about half at the edge)
	near(t, Solid{B: 20, A: 20}, c, 12, 20, 15)
}

func TestText(t *testing.T) {
	c := New(200, 60, false)
	c.Text.Font.Size = 30
	c.Text.Font.Style = rich.NewStyle().SetFamily(rich.SansSerif)
	count := func() (n, left, right, top, bottom int) {
		left, top = 1000, 1000
		for y := range 60 {
			for x := range 200 {
				if at(c, x, y).A > 100 {
					n++
					left, right, top, bottom = min(left, x), max(right, x), min(top, y), max(bottom, y)
				}
			}
		}
		return
	}
	m := c.MeasureText("Hxg")
	assert.Greater(t, m.Width, 35.0)
	assert.Less(t, m.Width, 65.0)
	assert.InDelta(t, 21, m.Ascent, 3)
	assert.InDelta(t, 6, m.Descent, 3)
	assert.Greater(t, c.MeasureText("Hxg ").Width, m.Width+4)
	assert.Zero(t, c.MeasureText("").Width)
	c.Text.LetterSpacing = 10
	assert.InDelta(t, m.Width+30, c.MeasureText("Hxg").Width, 0.1)
	c.Text.LetterSpacing = 0

	c.DrawText("Hxg", 20, 40, -1, false)
	n, left, right, top, bottom := count()
	assert.InDelta(t, 20-m.Left, left, 2)
	assert.InDelta(t, 20+m.Right, right, 2)
	assert.InDelta(t, 40-m.Ascent, top, 2)
	assert.InDelta(t, 40+m.Descent, bottom, 2)

	// the same through the path of the glyphs, as with a gradient
	c.ClearRect(0, 0, 200, 60)
	g := &Gradient{Type: Linear, X1: 200}
	g.AddStop(0, color.NRGBA(red))
	g.AddStop(1, color.NRGBA(blue))
	c.Fill = g
	c.DrawText("Hxg", 20, 40, -1, false)
	n2, left2, right2, top2, bottom2 := count()
	assert.InEpsilon(t, n, n2, 0.08)
	assert.InDeltaSlice(t, []int{left, right, top, bottom}, []int{left2, right2, top2, bottom2}, 1)

	c.ClearRect(0, 0, 200, 60)
	c.Fill = red
	c.Text.Align = "right"
	c.DrawText("Hxg", 150, 40, 25, false) // (condensed)
	_, left, right, _, _ = count()
	assert.InDelta(t, 125, left, 4)
	assert.InDelta(t, 150, right, 4)

	c.ClearRect(0, 0, 200, 60)
	c.Text.Align = "left"
	c.Text.Baseline = "top"
	c.Stroke, c.LineWidth = blue, 1
	c.DrawText("H", 20, 10, -1, true)
	n3, _, _, top, _ := count()
	assert.NotZero(t, n3)
	assert.InDelta(t, 15, top, 5)
}

func TestPixels(t *testing.T) {
	c := New(10, 10, false)
	c.Fill = Solid{R: 128, A: 128}
	c.FillRect(0, 0, 5, 10)
	px, err := c.Pixels(4, 0, 2, 1)
	require.NoError(t, err)
	assert.Equal(t, []uint8{255, 0, 0, 128, 0, 0, 0, 0}, px)
	px, err = c.Pixels(-1, -1, 2, 2)
	require.NoError(t, err)
	assert.Equal(t, []uint8{0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 255, 0, 0, 128}, px)
	_, err = c.Pixels(0, 0, 0, 1)
	assert.Equal(t, ErrIndexSize, err)
	c.Fill = blue
	c.SetPixels(px, 2, 8, 8, c.img.Rect)
	near(t, clear0, c, 8, 8, 0)
	near(t, Solid{R: 128, A: 128}, c, 9, 9, 0)
	c.SetPixels(px, 2, 9, 9, c.img.Rect) // (partly out of it)
	near(t, clear0, c, 9, 9, 0)
}

func BenchmarkFillRect(b *testing.B) {
	c := New(800, 600, false)
	c.Fill = Solid{R: 100, A: 200}
	for b.Loop() {
		c.FillRect(10, 10, 100, 100)
	}
}

func BenchmarkCircle(b *testing.B) {
	c := New(800, 600, false)
	for b.Loop() {
		c.Path().Reset()
		c.Path().Ellipse(Identity, 100.5, 100.5, 5, 5, 0, 0, 7, false)
		c.FillPath(nil, false)
	}
}

func BenchmarkText(b *testing.B) {
	c := New(800, 600, false)
	for b.Loop() {
		c.DrawText("Hello, world", 100, 100, -1, false)
	}
}

func BenchmarkImage(b *testing.B) {
	c := New(800, 600, false)
	im := NewImage(New(400, 300, true).Snapshot())
	for b.Loop() {
		c.DrawImage(im, 0, 0, 400, 300, 0, 0, 800, 600)
	}
}

// TestClearPixels tests that clearing a rectangle of whole pixels, which is
// done directly, is the same as by its shape, with a transform, a clip, and
// for an opaque canvas, and that parts of pixels are still cleared in part.
func TestClearPixels(t *testing.T) {
	for _, opaque := range []bool{false, true} {
		for _, r := range [][4]float64{{0, 0, 20, 20}, {-5, -5, 100, 100}, {2, 3, 4, 5}, {8, 8, -3, -4}, {30, 30, 5, 5}, {1.5, 2, 3, 3}} {
			fill := func() *Canvas {
				c := New(20, 20, opaque)
				c.Fill = Solid{R: 200, G: 100, B: 50, A: 255}
				c.FillRect(0, 0, 20, 20)
				c.Transform = Matrix{A: 2, D: 1, E: 1, F: -1}
				p := &Path{}
				p.Rect(Identity, 1, 1, 15, 18)
				c.Clip(p, false)
				return c
			}
			a, b := fill(), fill()
			a.ClearRect(r[0], r[1], r[2], r[3])
			op := DestinationOut
			if opaque {
				op = SourceOver
			}
			b.compose(b.rectShape(r[0], r[1], r[2], r[3]), Solid{A: 255}, op, 1)
			assert.Equal(t, b.image().Pix, a.image().Pix, "opaque %v, %v", opaque, r)
		}
	}
}

// TestArcToInLine tests that an arc between lines that go back on each other
// is only a line to the corner, also if the points, which the path has with
// less precision, are transformed, as the arc would be very far away.
func TestArcToInLine(t *testing.T) {
	for i := range 200 {
		sin, cos := math.Sincos(float64(i) * 0.1)
		m := Matrix{A: 3 * cos, B: 3 * sin, C: -2 * sin, D: 2 * cos, E: 700.3, F: 411.7}
		p := &Path{}
		p.MoveTo(m, 10, 10)
		assert.NoError(t, p.ArcTo(m, 110, 60, 30, 20, 5))
		want := &Path{}
		want.MoveTo(m, 10, 10)
		want.LineTo(m, 110, 60)
		assert.Equal(t, want, p, i)
	}
}
