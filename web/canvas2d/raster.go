// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package canvas2d

import (
	"image"
	"math"

	"cogentcore.org/core/paint/renderers/rasterx"
	"cogentcore.org/core/paint/renderers/rasterx/scan"
	"golang.org/x/image/math/fixed"
)

// raster rasterizes the shapes of a canvas, or of a layer of it.
type raster struct {
	w, h    int
	scanner *scan.Scanner
	dasher  *rasterx.Dasher
	path    rasterx.Path
	span    scan.SpanFunc
}

func newRaster(w, h int) *raster {
	r := &raster{w: w, h: h}
	r.scanner = scan.NewScanner(r, w, h)
	r.dasher = rasterx.NewDasher(w, h, r.scanner)
	return r
}

// SetColor does nothing, as the colors are those of the composition (part
// of [scan.Spanner]).
func (r *raster) SetColor(c image.Image) {}

// GetSpanFunc returns the function that gets the spans of the shape (part
// of [scan.Spanner]).
func (r *raster) GetSpanFunc() scan.SpanFunc { return r.span }

// strokeStyle is how a path is stroked, in the coordinates of its
// transform.
type strokeStyle struct {
	width, miter float64
	cap          Cap
	join         Join
	dash         []float64
	dashOffset   float64
}

// shape is something that is drawn: a path that is filled or stroked, or a
// rectangle of pixels.
type shape struct {
	path    *Path
	m       Matrix // of the path
	evenOdd bool
	stroke  *strokeStyle     // nil to fill it
	rect    *image.Rectangle // of the canvas, instead of the path
}

// lead adds the outline of the shape to the given scanner (through the
// given dasher), offset to that of the raster.
func (sh *shape) lead(d *rasterx.Dasher, path *rasterx.Path, off image.Point) {
	m := sh.m
	m.E -= float64(off.X)
	m.F -= float64(off.Y)
	path.Clear()
	d.Clear()
	st := sh.stroke
	if st == nil {
		sh.path.raster(m, path)
		d.SetWinding(!sh.evenOdd)
		path.AddTo(&d.Filler)
		return
	}
	d.SetWinding(true)
	// The path is stroked in its own coordinates, scaled to about the
	// size of the pixels, as the pen is transformed with it (as an
	// ellipse, for a transform that scales the axes differently).
	scale := m.meanScale()
	if scale == 0 || !finite(scale) {
		return
	}
	sm := m
	under := d.Scanner
	if !m.conformal() {
		sm = Matrix{A: scale, D: scale}
		tm := m
		tm.A, tm.B, tm.C, tm.D = m.A/scale, m.B/scale, m.C/scale, m.D/scale
		inv, ok := tm.Inverse()
		if !ok {
			return
		}
		d.Scanner = &transformScanner{Scanner: under, m: tm, inv: inv}
		defer func() { d.Scanner = under }()
	}
	dash := make([]float32, len(st.dash))
	total := 0.0
	for i, v := range st.dash {
		dash[i] = float32(v * scale)
		total += v
	}
	offset := 0.0
	if total*scale < 1.0/16 { // (none, or too small to see)
		dash = nil
	} else if offset = math.Mod(st.dashOffset, total); offset < 0 {
		offset += total
	}
	d.SetStroke(fixed.Int26_6(max(st.width*scale*64, 1)), fixed.Int26_6(min(st.miter, 1<<20)*64),
		capFuncs[st.cap], nil, nil, joinModes[st.join], dash, float32(offset*scale))
	sh.path.raster(sm, path)
	path.AddTo(d)
}

var (
	capFuncs  = map[Cap]rasterx.CapFunc{Butt: rasterx.ButtCap, RoundCap: rasterx.RoundCap, Square: rasterx.SquareCap}
	joinModes = map[Join]rasterx.JoinMode{Miter: rasterx.Miter, RoundJoin: rasterx.Round, Bevel: rasterx.Bevel}
)

// spans calls the given function with the spans of the shape in the given
// region of the canvas, whose coordinates they have. The point of the
// canvas at the origin of the raster is off.
func (r *raster) spans(sh *shape, off image.Point, region image.Rectangle, f scan.SpanFunc) {
	region = region.Intersect(image.Rectangle{Max: image.Pt(r.w, r.h)}.Add(off))
	if sh.rect != nil {
		b := sh.rect.Intersect(region)
		for y := b.Min.Y; y < b.Max.Y && b.Min.X < b.Max.X; y++ {
			f(y, b.Min.X, b.Max.X, 0xffff)
		}
		return
	}
	clip := region.Sub(off)
	if clip.Empty() || len(sh.path.path) == 0 {
		return
	}
	r.scanner.SetClip(clip)
	sh.lead(r.dasher, &r.path, off)
	ext := r.scanner.GetPathExtent()
	clip = clip.Intersect(image.Rect(ext.Min.X.Floor(), ext.Min.Y.Floor(), ext.Max.X.Ceil()+1, ext.Max.Y.Ceil()+1))
	if clip.Empty() { // (an empty clip would be none)
		return
	}
	r.scanner.SetClip(clip)
	r.span = func(y, x0, x1 int, alpha uint32) { f(y+off.Y, x0+off.X, x1+off.X, alpha) }
	r.scanner.Draw()
}

// extent returns the bounds of the pixels of the shape that are in the
// given region.
func (r *raster) extent(sh *shape, region image.Rectangle) image.Rectangle {
	var b image.Rectangle
	r.spans(sh, image.Point{}, region, func(y, x0, x1 int, alpha uint32) {
		b = b.Union(image.Rect(x0, y, x1, y+1))
	})
	return b
}

// transformScanner is a scanner of lines that are transformed.
type transformScanner struct {
	rasterx.Scanner
	m, inv Matrix
}

func (ts *transformScanner) apply(a fixed.Point26_6) fixed.Point26_6 {
	return toFixed(ts.m.pt(float64(a.X)/64, float64(a.Y)/64))
}

func (ts *transformScanner) Start(a fixed.Point26_6) { ts.Scanner.Start(ts.apply(a)) }
func (ts *transformScanner) Line(b fixed.Point26_6)  { ts.Scanner.Line(ts.apply(b)) }

// GetClip returns the bounds of the clip in the coordinates of the lines
// (for the dashes that can be seen).
func (ts *transformScanner) GetClip() image.Rectangle {
	return ts.inv.bounds(ts.Scanner.GetClip())
}

// bounds returns the bounds of the given rectangle, transformed.
func (m Matrix) bounds(r image.Rectangle) image.Rectangle {
	x0, y0, x1, y1 := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	for _, c := range [4]image.Point{r.Min, r.Max, {X: r.Min.X, Y: r.Max.Y}, {X: r.Max.X, Y: r.Min.Y}} {
		x, y := m.Apply(float64(c.X), float64(c.Y))
		x0, y0, x1, y1 = min(x0, x), min(y0, y), max(x1, x), max(y1, y)
	}
	lim := func(v float64) int { return int(max(-1<<22, min(1<<22, v))) }
	return image.Rect(lim(math.Floor(x0)), lim(math.Floor(y0)), lim(math.Ceil(x1)), lim(math.Ceil(y1)))
}

// hitScanner counts the windings of an outline around a point.
type hitScanner struct {
	rasterx.Scanner // (nil, for its other functions, which are not used)
	x, y            float64
	at              fixed.Point26_6
	winding         int
	on              bool // on a line
	nonZero         bool
}

func (hs *hitScanner) Start(a fixed.Point26_6)            { hs.at = a }
func (hs *hitScanner) SetBounds(w, h int)                 {}
func (hs *hitScanner) SetColor(c image.Image)             {}
func (hs *hitScanner) SetWinding(nonZero bool)            { hs.nonZero = nonZero }
func (hs *hitScanner) SetClip(r image.Rectangle)          {}
func (hs *hitScanner) GetClip() image.Rectangle           { return image.Rect(-1<<22, -1<<22, 1<<22, 1<<22) }
func (hs *hitScanner) GetPathExtent() fixed.Rectangle26_6 { return fixed.Rectangle26_6{} }
func (hs *hitScanner) Draw()                              {}
func (hs *hitScanner) Clear()                             { hs.winding, hs.on = 0, false }

func (hs *hitScanner) Line(b fixed.Point26_6) {
	ax, ay, bx, by := float64(hs.at.X)/64, float64(hs.at.Y)/64, float64(b.X)/64, float64(b.Y)/64
	hs.at = b
	side := (bx-ax)*(hs.y-ay) - (hs.x-ax)*(by-ay)
	if math.Abs(side) <= 1e-9 && hs.x >= min(ax, bx) && hs.x <= max(ax, bx) && hs.y >= min(ay, by) && hs.y <= max(ay, by) {
		hs.on = true
	}
	switch {
	case ay <= hs.y && by > hs.y && side < 0:
		hs.winding++
	case by <= hs.y && ay > hs.y && side > 0:
		hs.winding--
	}
}

// hit returns whether the given point of the canvas is in the shape.
func (sh *shape) hit(x, y float64) bool {
	hs := &hitScanner{x: x, y: y}
	d := rasterx.NewDasher(1, 1, hs)
	var path rasterx.Path
	sh.lead(d, &path, image.Point{})
	if sh.stroke == nil && sh.evenOdd {
		return hs.on || hs.winding%2 != 0
	}
	return hs.on || hs.winding != 0
}
