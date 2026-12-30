// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package canvas2d

import (
	"image"
	"image/color"
	"image/draw"
	"math"
	"slices"
	"sync"
)

// Paint is what shapes are filled or stroked with: a [Solid] color, a
// [Gradient] or a [Pattern].
type Paint interface {
	// source returns the colors of the paint for the given transform of
	// the canvas, or nil if it paints nothing.
	source(m Matrix, smooth bool) source
}

// source has the colors of the pixels of a canvas.
type source interface {
	// row sets the premultiplied colors of the pixels of the row y from x.
	row(out []uint8, x, y int)
}

// Solid is a color, with premultiplied alpha.
type Solid color.RGBA

func (s Solid) source(m Matrix, smooth bool) source {
	if s.A == 0 {
		return nil
	}
	return s
}

func (s Solid) row(out []uint8, x, y int) {
	for i := 0; i+3 < len(out); i += 4 {
		out[i], out[i+1], out[i+2], out[i+3] = s.R, s.G, s.B, s.A
	}
}

func (s Solid) uint32s() [4]uint32 {
	return [4]uint32{uint32(s.R), uint32(s.G), uint32(s.B), uint32(s.A)}
}

// GradientType is a type of [Gradient].
type GradientType uint8

const (
	Linear GradientType = iota // from X0, Y0 to X1, Y1
	Radial                     // from the circle of X0, Y0, R0 to that of X1, Y1, R1
	Conic                      // around X0, Y0 from the angle R0
)

// Gradient is a gradient of canvases, in the coordinates of the canvas
// that is painted with it.
type Gradient struct {
	Type                   GradientType
	X0, Y0, R0, X1, Y1, R1 float64

	stops []stop
	table []uint8 // the colors, premultiplied, for gradientSteps positions
}

type stop struct {
	pos float64
	clr color.NRGBA
}

const gradientSteps = 1024

// AddStop adds a color stop at the given position (0-1).
func (g *Gradient) AddStop(pos float64, clr color.NRGBA) error {
	if !(pos >= 0 && pos <= 1) {
		return ErrIndexSize
	}
	i := len(g.stops)
	for i > 0 && g.stops[i-1].pos > pos {
		i--
	}
	g.stops = slices.Insert(g.stops, i, stop{pos, clr})
	g.table = nil
	return nil
}

// makeTable makes the table of colors: they are interpolated without
// premultiplied alpha, as for canvases.
func (g *Gradient) makeTable() {
	g.table = make([]uint8, gradientSteps*4)
	j := 0
	for i := range gradientSteps {
		t := float64(i) / (gradientSteps - 1)
		for j < len(g.stops) && g.stops[j].pos <= t {
			j++
		}
		a, b, f := max(j-1, 0), min(j, len(g.stops)-1), 0.0
		if d := g.stops[b].pos - g.stops[a].pos; d > 0 {
			f = (t - g.stops[a].pos) / d
		}
		ca, cb := g.stops[a].clr, g.stops[b].clr
		mix := func(a, b uint8) float64 { return float64(a) + (float64(b)-float64(a))*f }
		alpha := mix(ca.A, cb.A)
		for k, v := range [3]float64{mix(ca.R, cb.R), mix(ca.G, cb.G), mix(ca.B, cb.B)} {
			g.table[i*4+k] = uint8(v*alpha/255 + 0.5)
		}
		g.table[i*4+3] = uint8(alpha + 0.5)
	}
}

func (g *Gradient) source(m Matrix, smooth bool) source {
	inv, ok := m.Inverse()
	if len(g.stops) == 0 || !ok {
		return nil
	}
	switch g.Type {
	case Linear:
		if g.X0 == g.X1 && g.Y0 == g.Y1 {
			return nil
		}
	case Radial:
		if g.X0 == g.X1 && g.Y0 == g.Y1 && g.R0 == g.R1 {
			return nil
		}
	}
	if g.table == nil {
		g.makeTable()
	}
	return &gradientSource{g: g, inv: inv}
}

type gradientSource struct {
	g   *Gradient
	inv Matrix
}

func (gs *gradientSource) row(out []uint8, x, y int) {
	g := gs.g
	px, py := gs.inv.Apply(float64(x)+0.5, float64(y)+0.5)
	dx, dy := gs.inv.A, gs.inv.B // for each pixel
	set := func(i int, t float64) {
		k := int(max(0, min(1, t))*(gradientSteps-1)+0.5) * 4
		copy(out[i:i+4], g.table[k:k+4])
	}
	switch g.Type {
	case Linear:
		vx, vy := g.X1-g.X0, g.Y1-g.Y0
		l2 := vx*vx + vy*vy
		t, dt := ((px-g.X0)*vx+(py-g.Y0)*vy)/l2, (dx*vx+dy*vy)/l2
		for i := 0; i+3 < len(out); i += 4 {
			set(i, t)
			t += dt
		}
	case Conic:
		for i := 0; i+3 < len(out); i += 4 {
			t := (math.Atan2(py-g.Y0, px-g.X0) - g.R0) / (2 * math.Pi)
			set(i, t-math.Floor(t))
			px, py = px+dx, py+dy
		}
	case Radial:
		// the largest w for which the point is on the circle of w, of a
		// radius that is not negative
		cx, cy, cr := g.X1-g.X0, g.Y1-g.Y0, g.R1-g.R0
		a := cx*cx + cy*cy - cr*cr
		for i := 0; i+3 < len(out); i += 4 {
			qx, qy := px-g.X0, py-g.Y0
			px, py = px+dx, py+dy
			b := qx*cx + qy*cy + g.R0*cr
			c := qx*qx + qy*qy - g.R0*g.R0
			w, ok := 0.0, false
			if math.Abs(a) < 1e-9 {
				if b != 0 {
					w = c / (2 * b)
					ok = g.R0+w*cr >= 0
				}
			} else if disc := b*b - a*c; disc >= 0 {
				sq := math.Sqrt(disc)
				w1, w2 := (b+sq)/a, (b-sq)/a
				if w1 < w2 {
					w1, w2 = w2, w1
				}
				if w, ok = w1, g.R0+w1*cr >= 0; !ok {
					w, ok = w2, g.R0+w2*cr >= 0
				}
			}
			if ok {
				set(i, w)
			} else {
				out[i], out[i+1], out[i+2], out[i+3] = 0, 0, 0, 0
			}
		}
	}
}

// Image is an image that can be drawn on canvases, which does not change.
type Image struct {
	// RGBA has the pixels, with its bounds from 0, 0.
	RGBA *image.RGBA

	// Tainted is whether scripts can not read its pixels, as it is of
	// another site.
	Tainted bool

	// half is the image at half its size, once it is needed, for drawing
	// it much smaller.
	mu   sync.Mutex
	half *Image
}

// NewImage returns an [Image] of the given one.
func NewImage(img image.Image) *Image {
	b := img.Bounds()
	if r, ok := img.(*image.RGBA); ok && b.Min == (image.Point{}) {
		return &Image{RGBA: r}
	}
	r := image.NewRGBA(image.Rectangle{Max: b.Size()})
	draw.Draw(r, r.Rect, img, b.Min, draw.Src)
	return &Image{RGBA: r}
}

// Size returns the size of the image.
func (im *Image) Size() (w, h int) { return im.RGBA.Rect.Dx(), im.RGBA.Rect.Dy() }

// halved returns the image at half its size.
func (im *Image) halved() *Image {
	im.mu.Lock()
	defer im.mu.Unlock()
	if im.half != nil {
		return im.half
	}
	w, h := im.Size()
	hw, hh := max(w/2, 1), max(h/2, 1)
	r := image.NewRGBA(image.Rect(0, 0, hw, hh))
	for y := range hh {
		y0, y1 := y*h/hh, max((y+1)*h/hh, y*h/hh+1)
		for x := range hw {
			x0, x1 := x*w/hw, max((x+1)*w/hw, x*w/hw+1)
			var sum [4]uint32
			for sy := y0; sy < y1; sy++ {
				for sx := x0; sx < x1; sx++ {
					i := sy*im.RGBA.Stride + sx*4
					for k := range sum {
						sum[k] += uint32(im.RGBA.Pix[i+k])
					}
				}
			}
			n := uint32((y1 - y0) * (x1 - x0))
			o := y*r.Stride + x*4
			for k := range sum {
				r.Pix[o+k] = uint8((sum[k] + n/2) / n)
			}
		}
	}
	im.half = &Image{RGBA: r}
	return im.half
}

// imageSource has the colors of an image that is transformed.
type imageSource struct {
	img  *image.RGBA
	inv  Matrix // to the pixels of the image
	crop image.Rectangle

	// repeatX and repeatY are whether the image is repeated; otherwise
	// there is nothing outside of it if pattern, or else its edge.
	repeatX, repeatY, pattern bool

	smooth bool
}

// newImageSource returns the source of the given part of an image, of
// which m is the transform.
func newImageSource(im *Image, m Matrix, crop image.Rectangle, smooth bool) *imageSource {
	inv, ok := m.Inverse()
	if !ok || crop.Empty() {
		return nil
	}
	if smooth {
		// a smaller image, for which more than its nearest pixels are used
		for crop.Dx() > 1 && crop.Dy() > 1 && inv.meanScale() >= 2 {
			w, h := im.Size()
			im = im.halved()
			hw, hh := im.Size()
			sx, sy := float64(hw)/float64(w), float64(hh)/float64(h)
			inv = Matrix{A: sx, D: sy}.Mul(inv)
			crop = image.Rect(int(float64(crop.Min.X)*sx), int(float64(crop.Min.Y)*sy),
				int(math.Ceil(float64(crop.Max.X)*sx)), int(math.Ceil(float64(crop.Max.Y)*sy))).Intersect(im.RGBA.Rect)
		}
	}
	if inv.translation() && inv.E == math.Trunc(inv.E) && inv.F == math.Trunc(inv.F) {
		smooth = false // (the same pixels)
	}
	return &imageSource{img: im.RGBA, inv: inv, crop: crop, smooth: smooth}
}

// wrap returns the index of a pixel of an image for the given one, from
// lo up to hi, or false if there is none.
func wrap(v, lo, hi int, repeat, pattern bool) (int, bool) {
	if v >= lo && v < hi {
		return v, true
	}
	if repeat {
		n := hi - lo
		return lo + ((v-lo)%n+n)%n, true
	}
	if pattern {
		return 0, false
	}
	return max(lo, min(v, hi-1)), true
}

func (is *imageSource) row(out []uint8, x, y int) {
	px, py := is.inv.Apply(float64(x)+0.5, float64(y)+0.5)
	pix, stride, crop := is.img.Pix, is.img.Stride, is.crop
	if !is.smooth {
		if is.inv.translation() && !is.repeatX && !is.repeatY {
			sx, sy := int(math.Floor(px)), int(math.Floor(py))
			if n := len(out) / 4; sx >= crop.Min.X && sx+n <= crop.Max.X && sy >= crop.Min.Y && sy < crop.Max.Y {
				copy(out, pix[sy*stride+sx*4:])
				return
			}
		}
		for i := 0; i+3 < len(out); i += 4 {
			sx, okx := wrap(int(math.Floor(px)), crop.Min.X, crop.Max.X, is.repeatX, is.pattern)
			sy, oky := wrap(int(math.Floor(py)), crop.Min.Y, crop.Max.Y, is.repeatY, is.pattern)
			px, py = px+is.inv.A, py+is.inv.B
			if !okx || !oky {
				out[i], out[i+1], out[i+2], out[i+3] = 0, 0, 0, 0
				continue
			}
			copy(out[i:i+4], pix[sy*stride+sx*4:])
		}
		return
	}
	px, py = px-0.5, py-0.5
	for i := 0; i+3 < len(out); i += 4 {
		fx, fy := math.Floor(px), math.Floor(py)
		wx, wy := uint32((px-fx)*256), uint32((py-fy)*256)
		px, py = px+is.inv.A, py+is.inv.B
		x0, okx0 := wrap(int(fx), crop.Min.X, crop.Max.X, is.repeatX, is.pattern)
		x1, okx1 := wrap(int(fx)+1, crop.Min.X, crop.Max.X, is.repeatX, is.pattern)
		y0, oky0 := wrap(int(fy), crop.Min.Y, crop.Max.Y, is.repeatY, is.pattern)
		y1, oky1 := wrap(int(fy)+1, crop.Min.Y, crop.Max.Y, is.repeatY, is.pattern)
		var sum [4]uint32
		add := func(ok bool, sx, sy int, w uint32) {
			if !ok || w == 0 {
				return
			}
			p := pix[sy*stride+sx*4:]
			_ = p[3]
			sum[0] += uint32(p[0]) * w
			sum[1] += uint32(p[1]) * w
			sum[2] += uint32(p[2]) * w
			sum[3] += uint32(p[3]) * w
		}
		add(okx0 && oky0, x0, y0, (256-wx)*(256-wy))
		add(okx1 && oky0, x1, y0, wx*(256-wy))
		add(okx0 && oky1, x0, y1, (256-wx)*wy)
		add(okx1 && oky1, x1, y1, wx*wy)
		for k := range sum {
			out[i+k] = uint8((sum[k] + 1<<15) >> 16)
		}
	}
}

// Pattern is an image that is repeated, in the coordinates of the canvas
// that is painted with it.
type Pattern struct {
	Image            *Image
	RepeatX, RepeatY bool

	// Transform is that of the image (as set with setTransform).
	Transform Matrix
}

func (p *Pattern) source(m Matrix, smooth bool) source {
	is := newImageSource(p.Image, m.Mul(p.Transform), p.Image.RGBA.Rect, smooth)
	if is == nil {
		return nil
	}
	is.repeatX, is.repeatY, is.pattern = p.RepeatX, p.RepeatY, true
	return is
}

// layerSource has the colors of a layer: an image that is at its origin on
// the canvas.
type layerSource struct{ img *image.RGBA }

func (ls layerSource) row(out []uint8, x, y int) {
	copy(out, ls.img.Pix[ls.img.PixOffset(x, y):])
}
