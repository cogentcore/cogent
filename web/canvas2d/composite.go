// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package canvas2d

import "math"

// CompositeOp is a globalCompositeOperation of canvases.
type CompositeOp uint8

const (
	SourceOver CompositeOp = iota
	SourceAtop
	DestinationOver
	DestinationOut
	Xor
	Lighter

	// those that change all of the canvas, also outside of what is drawn
	Copy
	SourceIn
	SourceOut
	DestinationIn
	DestinationAtop

	// blend modes, of each component
	Multiply
	Screen
	Overlay
	Darken
	Lighten
	ColorDodge
	ColorBurn
	HardLight
	SoftLight
	Difference
	Exclusion

	// blend modes, of the whole color
	Hue
	Saturation
	Color
	Luminosity
)

var opNames = [...]string{"source-over", "source-atop", "destination-over", "destination-out", "xor", "lighter",
	"copy", "source-in", "source-out", "destination-in", "destination-atop",
	"multiply", "screen", "overlay", "darken", "lighten", "color-dodge", "color-burn", "hard-light", "soft-light", "difference", "exclusion",
	"hue", "saturation", "color", "luminosity"}

// String returns the name of the operation in CSS.
func (op CompositeOp) String() string { return opNames[op] }

// ParseCompositeOp returns the operation of the given name, and whether
// there is one.
func ParseCompositeOp(name string) (CompositeOp, bool) {
	for i, n := range opNames {
		if n == name {
			return CompositeOp(i), true
		}
	}
	return SourceOver, false
}

// unbounded returns whether the operation changes the canvas also outside
// of what is drawn.
func (op CompositeOp) unbounded() bool { return op >= Copy && op <= DestinationAtop }

// div255 returns v / 255, rounded.
func div255(v uint32) uint32 {
	v += 128
	return (v + v>>8) >> 8
}

// composeRow composes a row of pixels onto dst, both with premultiplied
// alpha, with the given coverage of 0-255, and that of mask, if not nil.
func composeRow(op CompositeOp, dst, src []uint8, cov uint32, mask []uint8) {
	src = src[:len(dst)]
	for i := 0; i+3 < len(dst); i += 4 {
		c := cov
		if mask != nil {
			c = div255(c * uint32(mask[i/4]))
		}
		sa := uint32(src[i+3])
		if c == 0 || (sa == 0 && !op.unbounded()) {
			continue
		}
		d := dst[i : i+4 : i+4]
		if op == SourceOver {
			if c == 255 && sa == 255 {
				copy(d, src[i:i+4])
				continue
			}
			s := src[i : i+4 : i+4]
			inv := 255 - div255(sa*c)
			for k := range d {
				d[k] = uint8(min(div255(uint32(s[k])*c)+div255(uint32(d[k])*inv), 255))
			}
			continue
		}
		s := [4]uint32{uint32(src[i]), uint32(src[i+1]), uint32(src[i+2]), sa}
		b := [4]uint32{uint32(d[0]), uint32(d[1]), uint32(d[2]), uint32(d[3])}
		r := compose(op, s, b)
		for k := range d {
			d[k] = uint8(min(div255(r[k]*c+b[k]*(255-c)), 255))
		}
	}
}

// solidRow composes the given premultiplied color over the row of pixels.
func solidRow(dst []uint8, clr [4]uint32, cov uint32) {
	if cov != 255 {
		for k := range clr {
			clr[k] = div255(clr[k] * cov)
		}
	}
	switch clr[3] {
	case 0:
	case 255:
		r, g, b := uint8(clr[0]), uint8(clr[1]), uint8(clr[2])
		for i := 0; i+3 < len(dst); i += 4 {
			d := dst[i : i+4 : i+4]
			d[0], d[1], d[2], d[3] = r, g, b, 255
		}
	default:
		inv := 255 - clr[3]
		for i := 0; i+3 < len(dst); i += 4 {
			d := dst[i : i+4 : i+4]
			d[0] = uint8(min(clr[0]+div255(uint32(d[0])*inv), 255))
			d[1] = uint8(min(clr[1]+div255(uint32(d[1])*inv), 255))
			d[2] = uint8(min(clr[2]+div255(uint32(d[2])*inv), 255))
			d[3] = uint8(min(clr[3]+div255(uint32(d[3])*inv), 255))
		}
	}
}

// compose returns the composition of the source s onto the backdrop b, as
// in the Compositing and Blending specification of CSS.
func compose(op CompositeOp, s, b [4]uint32) (r [4]uint32) {
	sa, ba := s[3], b[3]
	var fs, fb uint32 // of the Porter-Duff operators
	switch op {
	case SourceOver:
		fs, fb = 255, 255-sa
	case SourceAtop:
		fs, fb = ba, 255-sa
	case DestinationOver:
		fs, fb = 255-ba, 255
	case DestinationOut:
		fs, fb = 0, 255-sa
	case Xor:
		fs, fb = 255-ba, 255-sa
	case Lighter:
		fs, fb = 255, 255
	case Copy:
		return s
	case SourceIn:
		fs, fb = ba, 0
	case SourceOut:
		fs, fb = 255-ba, 0
	case DestinationIn:
		fs, fb = 0, sa
	case DestinationAtop:
		fs, fb = 255-ba, sa
	default:
		return blend(op, s, b)
	}
	for k := range r {
		r[k] = min(div255(s[k]*fs+b[k]*fb), 255)
	}
	return r
}

// blend returns the blend of the source with the backdrop, over it.
func blend(op CompositeOp, s, b [4]uint32) (r [4]uint32) {
	sa, ba := s[3], b[3]
	if ba == 0 {
		return s
	}
	if sa == 0 {
		return b
	}
	var cs, cb, m [3]float32 // not premultiplied
	for k := range cs {
		cs[k] = min(float32(s[k])/float32(sa), 1)
		cb[k] = min(float32(b[k])/float32(ba), 1)
	}
	switch op {
	case Hue:
		m = setLum(setSat(cs, sat(cb)), lum(cb))
	case Saturation:
		m = setLum(setSat(cb, sat(cs)), lum(cb))
	case Color:
		m = setLum(cs, lum(cb))
	case Luminosity:
		m = setLum(cb, lum(cs))
	default:
		for k := range m {
			m[k] = blendComponent(op, cs[k], cb[k])
		}
	}
	both := float32(sa*ba) / 255
	for k := range m {
		r[k] = uint32(max(0, float32(s[k]*(255-ba)+b[k]*(255-sa))/255+both*m[k]) + 0.5)
	}
	r[3] = sa + ba - div255(sa*ba)
	for k := range m {
		r[k] = min(r[k], r[3])
	}
	return r
}

// blendComponent returns the blend of a component of the source and of the
// backdrop.
func blendComponent(op CompositeOp, s, b float32) float32 {
	switch op {
	case Multiply:
		return s * b
	case Screen:
		return s + b - s*b
	case Overlay:
		return blendComponent(HardLight, b, s)
	case Darken:
		return min(s, b)
	case Lighten:
		return max(s, b)
	case ColorDodge:
		switch {
		case b == 0:
			return 0
		case s >= 1:
			return 1
		}
		return min(1, b/(1-s))
	case ColorBurn:
		switch {
		case b >= 1:
			return 1
		case s <= 0:
			return 0
		}
		return 1 - min(1, (1-b)/s)
	case HardLight:
		if s <= 0.5 {
			return b * 2 * s
		}
		return blendComponent(Screen, 2*s-1, b)
	case SoftLight:
		if s <= 0.5 {
			return b - (1-2*s)*b*(1-b)
		}
		d := float32(math.Sqrt(float64(b)))
		if b <= 0.25 {
			d = ((16*b-12)*b + 4) * b
		}
		return b + (2*s-1)*(d-b)
	case Difference:
		return max(s-b, b-s)
	case Exclusion:
		return s + b - 2*s*b
	}
	return s
}

func lum(c [3]float32) float32 { return 0.3*c[0] + 0.59*c[1] + 0.11*c[2] }

func sat(c [3]float32) float32 { return max(c[0], c[1], c[2]) - min(c[0], c[1], c[2]) }

// setLum returns the color with the given luminosity, within its range.
func setLum(c [3]float32, l float32) [3]float32 {
	d := l - lum(c)
	for k := range c {
		c[k] += d
	}
	lo, hi := min(c[0], c[1], c[2]), max(c[0], c[1], c[2])
	l = lum(c)
	for k := range c {
		if lo < 0 {
			c[k] = l + (c[k]-l)*l/(l-lo)
		}
		if hi > 1 {
			c[k] = l + (c[k]-l)*(1-l)/(hi-l)
		}
	}
	return c
}

// setSat returns the color with the given saturation.
func setSat(c [3]float32, s float32) [3]float32 {
	lo, d := min(c[0], c[1], c[2]), sat(c)
	if d == 0 {
		return [3]float32{}
	}
	for k := range c {
		c[k] = (c[k] - lo) * s / d
	}
	return c
}

// blurAlpha blurs the given alpha values, of the given width, as with a
// Gaussian of the given standard deviation (by three box blurs).
func blurAlpha(a []uint8, w int, sigma float64) {
	if w <= 0 || sigma <= 0 {
		return
	}
	h := len(a) / w
	d := int(math.Floor(sigma*3*math.Sqrt(2*math.Pi)/4 + 0.5))
	if d <= 1 {
		if sigma < 0.3 {
			return
		}
		d = 2
	}
	// boxes that are centered together, also of an even size
	boxes := [3][2]int{{d / 2, d / 2}, {d / 2, d / 2}, {d / 2, d / 2}} // before, after
	if d%2 == 0 {
		boxes = [3][2]int{{d / 2, d/2 - 1}, {d/2 - 1, d / 2}, {d / 2, d / 2}}
	}
	line, tmp := make([]uint8, max(w, h)), make([]uint8, max(w, h))
	pass := func(n, start, stride int) {
		for i := range n {
			line[i] = a[start+i*stride]
		}
		for _, b := range boxes {
			size := uint32(b[0] + b[1] + 1)
			sum := uint32(0)
			for i := 0; i < min(b[1], n); i++ {
				sum += uint32(line[i])
			}
			for i := range n {
				if j := i + b[1]; j < n {
					sum += uint32(line[j])
				}
				if j := i - b[0] - 1; j >= 0 {
					sum -= uint32(line[j])
				}
				tmp[i] = uint8((sum + size/2) / size)
			}
			line, tmp = tmp, line
		}
		for i := range n {
			a[start+i*stride] = line[i]
		}
	}
	for y := range h {
		pass(w, y*w, 1)
	}
	for x := range w {
		pass(h, x, w)
	}
}
