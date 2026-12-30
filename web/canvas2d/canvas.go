// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

// Package canvas2d draws the 2D canvases of web pages: a [Canvas] has the
// state and the functions of the CanvasRenderingContext2D of browsers, for
// the scripts of pages (see the script package), and draws onto an image.
//
// A shape (a path that is filled or stroked, an image, or a text) is
// rasterized as spans of pixels with their coverage, by the scanner of the
// rasterx renderer, which are composed with the colors of a source (a
// color, a gradient, a pattern or an image) onto the image, by the
// composite operation, through the clip. A shape with a shadow, or an
// operation that changes all of the canvas, is drawn onto a layer first.
package canvas2d

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math"

	"cogentcore.org/core/math32"
	"cogentcore.org/core/paint/renderers/rasterx"
)

// Cap is a lineCap.
type Cap uint8

const (
	Butt Cap = iota
	RoundCap
	Square
)

// Join is a lineJoin.
type Join uint8

const (
	Miter Join = iota
	RoundJoin
	Bevel
)

// maxPixels is the number of pixels of the largest canvas, as larger ones
// draw nothing (as in browsers, for which it is as many or more).
const maxPixels = 1 << 26

// Canvas is a canvas with its 2D context. Its functions are not safe for
// use by several goroutines.
type Canvas struct {
	// State is the current state, which [Canvas.Save] saves.
	State

	// Tainted is whether scripts can not read the pixels, as an image of
	// another site was drawn on it.
	Tainted bool

	// Changes counts the changes of the pixels.
	Changes int

	w, h   int
	opaque bool
	stack  []State
	path   Path // the current path, in pixels

	// render has the image, once something is drawn, and draws text on it.
	render *rasterx.Renderer
	img    *image.RGBA
	raster *raster
	buf    []uint8 // a row of colors
}

// State is the state of a canvas that is saved and restored.
type State struct {
	Transform                    Matrix
	Fill, Stroke                 Paint
	LineWidth, MiterLimit        float64
	LineCap                      Cap
	LineJoin                     Join
	Dash                         []float64
	DashOffset                   float64
	Alpha                        float64
	Op                           CompositeOp
	Shadow                       color.RGBA
	ShadowBlur, ShadowX, ShadowY float64
	Smoothing                    bool
	Text                         TextStyle

	// clip is the part of the canvas that is drawn on, and mask the
	// coverage of the pixels in it, if it is not all of them (of at least
	// the bounds of clip).
	clip image.Rectangle
	mask *image.Alpha
}

// New returns a new canvas of the given size, which is black for opaque,
// and transparent otherwise.
func New(w, h int, opaque bool) *Canvas {
	c := &Canvas{opaque: opaque}
	c.Resize(w, h)
	return c
}

// Size returns the size of the canvas.
func (c *Canvas) Size() (w, h int) { return c.w, c.h }

// Resize sets the size of the canvas, which resets it.
func (c *Canvas) Resize(w, h int) {
	if w, h = max(w, 0), max(h, 0); w != c.w || h != c.h {
		c.w, c.h = w, h
		c.render, c.img, c.raster = nil, nil, nil
	}
	c.Tainted = false
	c.Reset()
}

// Reset clears the canvas, and resets its state.
func (c *Canvas) Reset() {
	c.stack = nil
	c.path.Reset()
	c.State = State{Transform: Identity, Fill: Solid{A: 255}, Stroke: Solid{A: 255}, LineWidth: 1, MiterLimit: 10,
		Alpha: 1, Smoothing: true, Text: DefaultTextStyle(), clip: image.Rect(0, 0, c.w, c.h)}
	if c.img != nil {
		clear(c.img.Pix)
	}
	if c.opaque && c.image() != nil {
		for i := 3; i < len(c.img.Pix); i += 4 {
			c.img.Pix[i] = 255
		}
	}
	c.Changes++
}

// image returns the image to draw on, or nil if it has no pixels.
func (c *Canvas) image() *image.RGBA {
	if c.img == nil && c.w > 0 && c.h > 0 && c.w <= maxPixels/c.h {
		c.render = rasterx.New(math32.Vec2(float32(c.w), float32(c.h))).(*rasterx.Renderer)
		c.img = c.render.Image().(*image.RGBA)
	}
	return c.img
}

// Snapshot returns a copy of the pixels, or nil if there are none.
func (c *Canvas) Snapshot() *image.RGBA {
	if c.w == 0 || c.h == 0 || c.w > maxPixels/c.h {
		return nil
	}
	r := image.NewRGBA(image.Rect(0, 0, c.w, c.h))
	if c.img != nil {
		copy(r.Pix, c.img.Pix)
	}
	return r
}

// Save saves the state.
func (c *Canvas) Save() { c.stack = append(c.stack, c.State) }

// Restore restores the state last saved, if any.
func (c *Canvas) Restore() {
	if n := len(c.stack); n > 0 {
		c.State = c.stack[n-1]
		c.stack = c.stack[:n-1]
	}
}

// Path returns the current path, whose points are added with the
// Transform of the canvas.
func (c *Canvas) Path() *Path { return &c.path }

// pathShape returns the shape of the given path, or of the current one if
// it is nil.
func (c *Canvas) pathShape(p *Path) *shape {
	if p != nil {
		return &shape{path: p, m: c.Transform}
	}
	return &shape{path: &c.path, m: Identity}
}

// strokeShape is as pathShape, for the stroke of the path.
func (c *Canvas) strokeShape(p *Path) *shape {
	st := &strokeStyle{width: c.LineWidth, miter: c.MiterLimit, cap: c.LineCap, join: c.LineJoin, dash: c.Dash, dashOffset: c.DashOffset}
	if p == nil {
		// the pen has the transform of the canvas now, so the path is that
		// for which this gives its pixels
		inv, ok := c.Transform.Inverse()
		if !ok {
			return nil
		}
		p = &Path{}
		if c.Transform.conformal() { // (the same for the pen)
			st.scale(c.Transform.meanScale())
			return &shape{path: &c.path, m: Identity, stroke: st}
		}
		p.AddPath(inv, &c.path)
	}
	return &shape{path: p, m: c.Transform, stroke: st}
}

// scale scales the lengths of the stroke.
func (st *strokeStyle) scale(s float64) {
	st.width *= s
	st.dashOffset *= s
	d := make([]float64, len(st.dash))
	for i, v := range st.dash {
		d[i] = v * s
	}
	st.dash = d
}

// FillPath fills the given path, or the current one if it is nil.
func (c *Canvas) FillPath(p *Path, evenOdd bool) {
	sh := c.pathShape(p)
	sh.evenOdd = evenOdd
	c.paint(sh, c.Fill)
}

// StrokePath strokes the given path, or the current one if it is nil.
func (c *Canvas) StrokePath(p *Path) {
	if sh := c.strokeShape(p); sh != nil {
		c.paint(sh, c.Stroke)
	}
}

// InPath returns whether the given point (of the canvas) is in the given
// path, or the current one if it is nil.
func (c *Canvas) InPath(p *Path, x, y float64, evenOdd bool) bool {
	sh := c.pathShape(p)
	sh.evenOdd = evenOdd
	return finite(x, y) && sh.hit(x, y)
}

// InStroke is as [Canvas.InPath], for the stroke of the path.
func (c *Canvas) InStroke(p *Path, x, y float64) bool {
	sh := c.strokeShape(p)
	return finite(x, y) && sh != nil && sh.hit(x, y)
}

// Clip limits what is drawn to the given path (or the current one).
func (c *Canvas) Clip(p *Path, evenOdd bool) {
	dev := p
	if dev == nil {
		dev = &c.path
	} else {
		dev = &Path{}
		dev.AddPath(c.Transform, p)
	}
	if len(dev.path) == 0 {
		c.clip = image.Rectangle{}
		return
	}
	if x0, y0, x1, y1, ok := dev.pixelRect(); ok {
		c.clip = c.clip.Intersect(image.Rect(x0, y0, x1, y1))
		return
	}
	if c.image() == nil {
		return
	}
	sh := &shape{path: dev, m: Identity, evenOdd: evenOdd}
	r := c.rasterizer()
	c.clip = r.extent(sh, c.clip)
	if c.clip.Empty() {
		return
	}
	mask := image.NewAlpha(c.clip)
	r.spans(sh, image.Point{}, c.clip, func(y, x0, x1 int, alpha uint32) {
		out := mask.Pix[mask.PixOffset(x0, y):][:x1-x0]
		for i := range out {
			out[i] = uint8(alpha >> 8)
		}
		if c.mask != nil {
			for i, a := range c.mask.Pix[c.mask.PixOffset(x0, y):][:x1-x0] {
				out[i] = uint8(div255(uint32(out[i]) * uint32(a)))
			}
		}
	})
	c.mask = mask
}

func (c *Canvas) rasterizer() *raster {
	if c.raster == nil {
		c.raster = newRaster(c.w, c.h)
	}
	return c.raster
}

// rectShape returns the shape of a rectangle: one of pixels, if it is.
func (c *Canvas) rectShape(x, y, w, h float64) *shape {
	p := &Path{}
	p.Rect(c.Transform, x, y, w, h)
	if x0, y0, x1, y1, ok := p.pixelRect(); ok {
		return &shape{rect: &image.Rectangle{Min: image.Pt(x0, y0), Max: image.Pt(x1, y1)}}
	}
	return &shape{path: p, m: Identity}
}

// FillRect fills the given rectangle.
func (c *Canvas) FillRect(x, y, w, h float64) {
	if finite(x, y, w, h) && w != 0 && h != 0 {
		c.paint(c.rectShape(x, y, w, h), c.Fill)
	}
}

// StrokeRect strokes the given rectangle.
func (c *Canvas) StrokeRect(x, y, w, h float64) {
	if !finite(x, y, w, h) || (w == 0 && h == 0) {
		return
	}
	p := &Path{}
	if w == 0 || h == 0 { // a line
		p.MoveTo(Identity, x, y)
		p.LineTo(Identity, x+w, y+h)
	} else {
		p.Rect(Identity, x, y, w, h)
	}
	c.StrokePath(p)
}

// ClearRect clears the given rectangle.
func (c *Canvas) ClearRect(x, y, w, h float64) {
	if !finite(x, y, w, h) || w == 0 || h == 0 || c.image() == nil {
		return
	}
	if r, ok := c.pixelRect(x, y, w, h); ok && c.mask == nil {
		c.clearPixels(r.Intersect(c.clip))
		return
	}
	op, src := DestinationOut, Solid{A: 255}
	if c.opaque {
		op = SourceOver
	}
	c.compose(c.rectShape(x, y, w, h), src, op, 1)
}

// pixelRect returns the pixels of the canvas in the given rectangle, and
// whether these are whole pixels, by the current transform.
func (c *Canvas) pixelRect(x, y, w, h float64) (image.Rectangle, bool) {
	m := c.Transform
	if m.B != 0 || m.C != 0 {
		return image.Rectangle{}, false
	}
	// the range from a to b in the size of the canvas
	side := func(a, b float64, size int) (int, int, bool) {
		a, b = min(a, b), max(a, b)
		a, b = min(max(a, 0), float64(size)), min(max(b, 0), float64(size))
		return int(a), int(b), a == math.Trunc(a) && b == math.Trunc(b)
	}
	x0, x1, okx := side(m.A*x+m.E, m.A*(x+w)+m.E, c.w)
	y0, y1, oky := side(m.D*y+m.F, m.D*(y+h)+m.F, c.h)
	return image.Rect(x0, y0, x1, y1), okx && oky
}

// clearPixels clears the given pixels of the canvas, as scripts do with all
// of them for each frame of an animation.
func (c *Canvas) clearPixels(r image.Rectangle) {
	if r.Empty() {
		return
	}
	c.Changes++
	for y := r.Min.Y; y < r.Max.Y; y++ {
		row := c.img.Pix[c.img.PixOffset(r.Min.X, y):c.img.PixOffset(r.Max.X, y)]
		clear(row)
		if c.opaque {
			for i := 3; i < len(row); i += 4 {
				row[i] = 255
			}
		}
	}
}

// paint draws the shape with the given paint, and its shadow.
func (c *Canvas) paint(sh *shape, p Paint) {
	src := p.source(c.Transform, c.Smoothing)
	if src == nil && !c.Op.unbounded() {
		return
	}
	if pt, ok := p.(*Pattern); ok && pt.Image.Tainted {
		c.Tainted = true
	}
	c.draw(sh, src)
}

// draw draws the shape with the given source (nil for none), and its
// shadow, by the state of the canvas.
func (c *Canvas) draw(sh *shape, src source) {
	if c.image() == nil || c.clip.Empty() {
		return
	}
	shadow := c.Shadow.A > 0 && (c.ShadowBlur > 0 || c.ShadowX != 0 || c.ShadowY != 0) && c.Op != Copy
	if !shadow && !c.Op.unbounded() {
		c.compose(sh, src, c.Op, c.Alpha)
		return
	}
	if shadow && src != nil {
		c.drawShadow(sh, src)
	}
	if !c.Op.unbounded() {
		c.compose(sh, src, c.Op, c.Alpha)
		return
	}
	c.composeLayer(c.layer(sh, src, c.clip), c.Op)
}

// layer returns an image of the given region of the canvas with the shape.
func (c *Canvas) layer(sh *shape, src source, region image.Rectangle) *image.RGBA {
	img := image.NewRGBA(region)
	if src == nil {
		return img
	}
	r := c.rasterizer()
	off := image.Point{}
	if !region.In(c.img.Rect) {
		r, off = newRaster(region.Dx(), region.Dy()), region.Min
	}
	composeSpans(img, r, off, sh, src, SourceOver, c.Alpha, region, nil, &c.buf)
	return img
}

// drawShadow draws the shadow of the shape.
func (c *Canvas) drawShadow(sh *shape, src source) {
	sigma := c.ShadowBlur / 2
	margin := int(math.Ceil(3*sigma)) + 1
	off := image.Pt(int(math.Round(max(-1<<20, min(1<<20, c.ShadowX)))), int(math.Round(max(-1<<20, min(1<<20, c.ShadowY)))))
	// the part of the canvas whose shadow can be seen
	region := c.clip.Sub(off).Inset(-margin)
	if region.Dx() > maxPixels/region.Dy() {
		return
	}
	img := c.layer(sh, src, region)
	a := make([]uint8, region.Dx()*region.Dy())
	for i := range a {
		a[i] = img.Pix[i*4+3]
	}
	blurAlpha(a, region.Dx(), sigma)
	clr := Solid(c.Shadow).uint32s()
	for i, v := range a {
		for k := range clr {
			img.Pix[i*4+k] = uint8(div255(clr[k] * uint32(v)))
		}
	}
	img.Rect = img.Rect.Add(off)
	c.composeLayer(img, c.Op)
}

// composeLayer composes the layer onto the canvas, in the clip.
func (c *Canvas) composeLayer(img *image.RGBA, op CompositeOp) {
	b := img.Rect.Intersect(c.clip)
	c.compose(&shape{rect: &b}, layerSource{img}, op, 1)
}

// compose composes the shape onto the canvas, in the clip.
func (c *Canvas) compose(sh *shape, src source, op CompositeOp, alpha float64) {
	if src == nil || c.image() == nil || c.clip.Empty() {
		return
	}
	c.Changes++
	composeSpans(c.img, c.rasterizer(), image.Point{}, sh, src, op, alpha, c.clip, c.mask, &c.buf)
}

// composeSpans composes the spans of the shape in the region onto the
// image, through the mask, if any.
func composeSpans(img *image.RGBA, r *raster, off image.Point, sh *shape, src source, op CompositeOp, alpha float64, region image.Rectangle, mask *image.Alpha, buf *[]uint8) {
	a := uint32(alpha*255 + 0.5)
	if a == 0 && !op.unbounded() {
		return
	}
	solid, isSolid := src.(Solid)
	clr := solid.uint32s()
	r.spans(sh, off, region, func(y, x0, x1 int, cov uint32) {
		cov = div255((cov >> 8) * a)
		n := (x1 - x0) * 4
		dst := img.Pix[img.PixOffset(x0, y):][:n]
		if isSolid && op == SourceOver && mask == nil {
			solidRow(dst, clr, cov)
			return
		}
		var m []uint8
		if mask != nil {
			m = mask.Pix[mask.PixOffset(x0, y):][:x1-x0]
		}
		if cap(*buf) < n {
			*buf = make([]uint8, max(n, 4*img.Rect.Dx()))
		}
		row := (*buf)[:n]
		src.row(row, x0, y)
		composeRow(op, dst, row, cov, m)
	})
}

// DrawImage draws the part of the image at sx, sy of the size sw, sh in the
// rectangle at x, y of the size w, h.
func (c *Canvas) DrawImage(im *Image, sx, sy, sw, sh, x, y, w, h float64) {
	if !finite(sx, sy, sw, sh, x, y, w, h) || sw == 0 || sh == 0 || w == 0 || h == 0 {
		return
	}
	if sw < 0 {
		sx, sw = sx+sw, -sw
	}
	if sh < 0 {
		sy, sh = sy+sh, -sh
	}
	if w < 0 {
		x, w = x+w, -w
	}
	if h < 0 {
		y, h = y+h, -h
	}
	iw, ih := im.Size()
	m := c.Transform.Mul(Matrix{A: w / sw, D: h / sh, E: x - sx*w/sw, F: y - sy*h/sh}) // of the image
	// the part of it that is in the image is drawn
	x0, y0, x1, y1 := max(sx, 0), max(sy, 0), min(sx+sw, float64(iw)), min(sy+sh, float64(ih))
	if x0 >= x1 || y0 >= y1 {
		return
	}
	crop := image.Rect(int(math.Floor(x0)), int(math.Floor(y0)), int(math.Ceil(x1)), int(math.Ceil(y1)))
	src := newImageSource(im, m, crop, c.Smoothing)
	if src == nil {
		return
	}
	if im.Tainted {
		c.Tainted = true
	}
	p := &Path{}
	p.Rect(m, x0, y0, x1-x0, y1-y0)
	s := &shape{path: p, m: Identity}
	if px0, py0, px1, py1, ok := p.pixelRect(); ok {
		s = &shape{rect: &image.Rectangle{Min: image.Pt(px0, py0), Max: image.Pt(px1, py1)}}
	}
	c.draw(s, src)
}

// Pixels returns the colors of the given rectangle of the canvas, without
// premultiplied alpha, which are transparent outside of it.
func (c *Canvas) Pixels(x, y, w, h int) ([]uint8, error) {
	if w < 0 {
		x, w = x+w, -w
	}
	if h < 0 {
		y, h = y+h, -h
	}
	if w == 0 || h == 0 || w > maxPixels/h {
		return nil, ErrIndexSize
	}
	if c.Tainted {
		return nil, ErrSecurity
	}
	out := make([]uint8, w*h*4)
	if c.img == nil {
		return out, nil
	}
	b := image.Rect(x, y, x+w, y+h).Intersect(c.img.Rect)
	for py := b.Min.Y; py < b.Max.Y; py++ {
		s := c.img.Pix[c.img.PixOffset(b.Min.X, py):][:b.Dx()*4]
		d := out[((py-y)*w+b.Min.X-x)*4:]
		for i := 0; i+3 < len(s); i += 4 {
			switch a := uint32(s[i+3]); a {
			case 0:
			case 255:
				copy(d[i:i+4], s[i:i+4])
			default:
				for k := range 3 {
					d[i+k] = uint8(min((uint32(s[i+k])*255+a/2)/a, 255))
				}
				d[i+3] = uint8(a)
			}
		}
	}
	return out, nil
}

// SetPixels sets the pixels of the canvas at x, y to the given colors, of
// the given width, without premultiplied alpha: those in the dirty
// rectangle of them.
func (c *Canvas) SetPixels(data []uint8, w, x, y int, dirty image.Rectangle) {
	if w <= 0 || c.image() == nil {
		return
	}
	h := len(data) / 4 / w
	b := dirty.Intersect(image.Rect(0, 0, w, h)).Add(image.Pt(x, y)).Intersect(c.img.Rect)
	for py := b.Min.Y; py < b.Max.Y; py++ {
		s := data[((py-y)*w+b.Min.X-x)*4:][:b.Dx()*4]
		d := c.img.Pix[c.img.PixOffset(b.Min.X, py):]
		for i := 0; i+3 < len(s); i += 4 {
			a := uint32(s[i+3])
			if a == 255 {
				copy(d[i:i+4], s[i:i+4])
				continue
			}
			for k := range 3 {
				d[i+k] = uint8(div255(uint32(s[i+k]) * a))
			}
			d[i+3] = uint8(a)
			if c.opaque {
				d[i+3] = 255
			}
		}
	}
	c.Changes++
}

// AsImage returns the image of the canvas, or nil if it has no pixels:
// as it is now if copied, or else only until it is drawn on again.
func (c *Canvas) AsImage(copied bool) *Image {
	im := &Image{Tainted: c.Tainted}
	if im.RGBA = c.img; copied || c.img == nil {
		im.RGBA = c.Snapshot()
	}
	if im.RGBA == nil {
		return nil
	}
	return im
}

// Encode returns the canvas as an image file: a JPEG of the given quality
// (0-100) if jpg, and a PNG otherwise.
func (c *Canvas) Encode(jpg bool, quality int) ([]byte, error) {
	if c.Tainted {
		return nil, ErrSecurity
	}
	var b bytes.Buffer
	if jpg { // (over black, as it is with premultiplied alpha)
		im := c.Snapshot()
		if im == nil {
			return nil, nil
		}
		err := jpeg.Encode(&b, im, &jpeg.Options{Quality: max(1, min(quality, 100))})
		return b.Bytes(), err
	}
	px, err := c.Pixels(0, 0, c.w, c.h)
	if err != nil { // (without pixels)
		return nil, nil
	}
	enc := png.Encoder{CompressionLevel: png.BestSpeed}
	err = enc.Encode(&b, &image.NRGBA{Pix: px, Stride: c.w * 4, Rect: image.Rect(0, 0, c.w, c.h)})
	return b.Bytes(), err
}
