// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package canvas2d

import (
	"image"
	"image/color"
	"math"
	"slices"
	"strings"
	"sync"
	"unicode"

	"cogentcore.org/core/math32"
	"cogentcore.org/core/paint/render"
	"cogentcore.org/core/paint/renderers/rasterx"
	"cogentcore.org/core/text/rich"
	"cogentcore.org/core/text/shaped"
	_ "cogentcore.org/core/text/shaped/shapers" // the shaper of the platform
	"cogentcore.org/core/text/shaped/shapers/shapedgt"
	"cogentcore.org/core/text/text"
	"github.com/cogentcore/typesetting/font/opentype"
	"github.com/cogentcore/typesetting/shaping"
	"golang.org/x/image/math/fixed"
)

// Font is a font of a canvas.
type Font struct {
	// Style has the family, weight and slant.
	Style *rich.Style

	// Custom has the names of the font for the custom family.
	Custom rich.FontName

	// Size is the size in px.
	Size float64
}

// TextStyle is the part of the state of a canvas for its text.
type TextStyle struct {
	Font Font

	// Align is the textAlign: start, end, left, right or center.
	Align string

	// Baseline is the textBaseline: alphabetic, top, hanging, middle,
	// ideographic or bottom.
	Baseline string

	// RTL is whether the direction is from right to left.
	RTL bool

	// LetterSpacing and WordSpacing are added between letters and words,
	// in px.
	LetterSpacing, WordSpacing float64
}

// DefaultTextStyle returns the style of text of a new canvas.
func DefaultTextStyle() TextStyle {
	return TextStyle{Font: Font{Style: rich.NewStyle(), Size: 10}, Align: "start", Baseline: "alphabetic"}
}

// TextMetrics are the sizes of a text in px, relative to the point that it
// is drawn at, as those of the measureText function.
type TextMetrics struct {
	Width                                        float64
	Left, Right, Ascent, Descent                 float64 // of its glyphs
	FontAscent, FontDescent, EmAscent, EmDescent float64
	Alphabetic, Hanging, Ideographic             float64 // baselines
}

// The shaper of the text of canvases, and its lock, which is held as text
// is drawn, as its fonts are not safe for several goroutines (as the
// scripts of several pages).
var (
	textMu     sync.Mutex
	textShaper shaped.Shaper
)

// textRun is a text that is shaped.
type textRun struct {
	runs  []*shapedgt.Run // in visual order
	scale float64         // of the px of the canvas to the size they are shaped at
	TextMetrics

	// dx and dy are the offset of the start of its baseline from the point
	// that the text is drawn at.
	dx, dy float64
}

// shape shapes the given text in the style of the canvas, with textMu held.
func (c *Canvas) shape(txt string) *textRun {
	ts := &c.Text
	// all white space is spaces, on one line
	txt = strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) && r != 0xA0 {
			return ' '
		}
		return r
	}, txt)
	if textShaper == nil {
		textShaper = shaped.NewShaper()
	}
	size := max(math.Round(ts.Font.Size), 1) // (fonts are shaped at whole sizes)
	tr := &textRun{scale: ts.Font.Size / size}
	tsty := text.NewStyle()
	tsty.FontSize.Dots = float32(size)
	tsty.CustomFont = ts.Font.Custom
	if ts.RTL {
		tsty.Direction = rich.RTL
	}
	empty := txt == ""
	if empty { // (for the metrics of the font)
		txt = " "
	}
	runes := []rune(txt)
	asc, desc := 0.0, 0.0
	for _, r := range textShaper.Shape(rich.NewText(ts.Font.Style, runes), tsty) {
		run, ok := r.(*shapedgt.Run)
		if !ok {
			continue
		}
		cp := *run
		cp.Glyphs = slices.Clone(run.Glyphs)
		asc = max(asc, fromFixed(run.Output.LineBounds.Ascent))
		desc = max(desc, -fromFixed(run.Output.LineBounds.Descent))
		if ts.LetterSpacing != 0 || ts.WordSpacing != 0 {
			for i := range cp.Glyphs {
				g := &cp.Glyphs[i]
				add := ts.LetterSpacing
				if ci := g.ClusterIndex; ci >= 0 && ci < len(runes) && runes[ci] == ' ' {
					add += ts.WordSpacing
				}
				f := fixed.Int26_6(math.Round(add / tr.scale * 64))
				g.Advance += f
				cp.Output.Advance += f
			}
		}
		tr.runs = append(tr.runs, &cp)
	}
	if empty {
		tr.runs = nil
	}
	visualOrder(tr.runs, ts.RTL)
	x := 0.0
	left, right, top, bottom := math.Inf(1), math.Inf(-1), math.Inf(1), math.Inf(-1)
	for _, run := range tr.runs {
		for i := range run.Glyphs {
			g := &run.Glyphs[i]
			if g.Width != 0 && g.Height != 0 {
				gx, gy := x+fromFixed(g.XOffset+g.XBearing), -fromFixed(g.YOffset+g.YBearing)
				left, right = min(left, gx), max(right, gx+fromFixed(g.Width))
				top, bottom = min(top, gy), max(bottom, gy-fromFixed(g.Height))
			}
			x += fromFixed(g.Advance)
		}
	}
	if left > right {
		left, right, top, bottom = 0, 0, 0, 0
	}
	s := tr.scale
	tr.Width = x * s
	em := ts.Font.Size
	tr.FontAscent, tr.FontDescent = asc*s, desc*s
	tr.EmAscent, tr.EmDescent = em, 0
	if asc+desc > 0 {
		tr.EmAscent, tr.EmDescent = em*asc/(asc+desc), em*desc/(asc+desc)
	}
	switch ts.Align {
	case "center":
		tr.dx = -tr.Width / 2
	case "right":
		tr.dx = -tr.Width
	case "start":
		if ts.RTL {
			tr.dx = -tr.Width
		}
	case "end":
		if !ts.RTL {
			tr.dx = -tr.Width
		}
	}
	hanging := tr.FontAscent * 0.8
	switch ts.Baseline {
	case "top":
		tr.dy = tr.EmAscent
	case "hanging":
		tr.dy = hanging
	case "middle":
		tr.dy = (tr.EmAscent - tr.EmDescent) / 2
	case "ideographic":
		tr.dy = -tr.FontDescent
	case "bottom":
		tr.dy = -tr.EmDescent
	}
	tr.Left, tr.Right = -(left*s + tr.dx), right*s+tr.dx
	tr.Ascent, tr.Descent = -(top*s + tr.dy), bottom*s+tr.dy
	tr.Alphabetic, tr.Hanging, tr.Ideographic = -tr.dy, hanging-tr.dy, -tr.FontDescent-tr.dy
	tr.FontAscent -= tr.dy
	tr.FontDescent += tr.dy
	tr.EmAscent -= tr.dy
	tr.EmDescent += tr.dy
	return tr
}

func fromFixed(v fixed.Int26_6) float64 { return float64(v) / 64 }

// visualOrder puts the runs of a line in the order that they are drawn in,
// from the left, for the given direction of the line.
func visualOrder(runs []*shapedgt.Run, rtl bool) {
	if rtl {
		slices.Reverse(runs)
	}
	for i := 0; i < len(runs); {
		j := i
		for j < len(runs) && runs[j].Direction.Progression() == runs[i].Direction.Progression() {
			j++
		}
		if (runs[i].Direction.Progression() == rich.RTL.ToGoText().Progression()) != rtl {
			slices.Reverse(runs[i:j])
		}
		i = j
	}
}

// MeasureText returns the sizes of the given text.
func (c *Canvas) MeasureText(txt string) TextMetrics {
	textMu.Lock()
	defer textMu.Unlock()
	return c.shape(txt).TextMetrics
}

// DrawText fills or strokes the given text at the given point, condensed
// to fit in maxWidth, if it is not negative.
func (c *Canvas) DrawText(txt string, x, y, maxWidth float64, stroke bool) {
	if !finite(x, y) || math.IsNaN(maxWidth) || maxWidth == 0 || c.image() == nil || c.clip.Empty() {
		return
	}
	textMu.Lock()
	defer textMu.Unlock()
	tr := c.shape(txt)
	if len(tr.runs) == 0 {
		return
	}
	condense := 1.0
	if maxWidth > 0 && tr.Width > maxWidth {
		condense = maxWidth / tr.Width
	}
	m := c.Transform.Mul(Matrix{A: condense * tr.scale, D: tr.scale, E: x + tr.dx*condense, F: y + tr.dy})
	p := c.Fill
	if stroke {
		p = c.Stroke
	}
	solid, isSolid := p.(Solid)
	shadow := c.Shadow.A > 0 && (c.ShadowBlur > 0 || c.ShadowX != 0 || c.ShadowY != 0)
	if !stroke && isSolid && c.Op == SourceOver && c.mask == nil && !shadow && m.translation() {
		// directly, with the cache of glyphs, as most text is
		a := uint32(c.Alpha*255 + 0.5)
		clr := solid.uint32s()
		c.Changes++
		drawRuns(c.render, tr.runs, Identity, m.E, m.F,
			color.RGBA{uint8(div255(clr[0] * a)), uint8(div255(clr[1] * a)), uint8(div255(clr[2] * a)), uint8(div255(clr[3] * a))}, c.clip)
		return
	}
	if !stroke && hasColorGlyphs(tr.runs) { // (as emoji)
		b := c.clip
		if shadow { // (what is out of the clip can have a shadow in it)
			b = c.img.Rect
		}
		rd := rasterx.New(math32.Vec2(float32(c.w), float32(c.h))).(*rasterx.Renderer)
		clr := color.RGBA{A: 255}
		if isSolid {
			clr = color.RGBA(solid)
		}
		drawRuns(rd, tr.runs, m, 0, 0, clr, b)
		c.draw(&shape{rect: &b}, layerSource{rd.Image().(*image.RGBA)})
		return
	}
	path := &Path{}
	gx := 0.0
	for _, run := range tr.runs {
		for i := range run.Glyphs {
			g := &run.Glyphs[i]
			addGlyph(path, m, run, g, gx+fromFixed(g.XOffset), -fromFixed(g.YOffset))
			gx += fromFixed(g.Advance)
		}
	}
	sh := &shape{path: path, m: Identity}
	if stroke {
		c2 := &Canvas{State: c.State}
		c2.path = *path
		if sh = c2.strokeShape(nil); sh == nil {
			return
		}
	}
	c.paint(sh, p)
}

// drawRuns draws the runs with the given renderer, transformed, at x, y.
func drawRuns(rd *rasterx.Renderer, runs []*shapedgt.Run, m Matrix, x, y float64, clr color.RGBA, clip image.Rectangle) {
	ctx := &render.Context{Cumulative: math32.Matrix2{XX: float32(m.A), YX: float32(m.B), XY: float32(m.C), YY: float32(m.D), X0: float32(m.E), Y0: float32(m.F)}}
	ctx.Bounds.Rect = math32.B2FromRect(clip)
	ln := shaped.Line{}
	for _, run := range runs {
		ln.Runs = append(ln.Runs, run)
	}
	rd.TextLines(ctx, &shaped.Lines{Lines: []shaped.Line{ln}, Color: clr}, math32.Vec2(float32(x), float32(y)))
}

// hasColorGlyphs returns whether any glyph has colors of its own, or no
// outline.
func hasColorGlyphs(runs []*shapedgt.Run) bool {
	for _, run := range runs {
		for i := range run.Glyphs {
			id := run.Glyphs[i].GlyphID
			if _, ok := run.Face.GlyphDataColor(id); ok && len(run.Face.CPAL) > 0 {
				return true
			}
			if _, ok := run.Face.GlyphDataSVG(id); ok {
				return true
			}
			if _, ok := run.Face.GlyphDataBitmap(id); ok {
				return true
			}
		}
	}
	return false
}

// addGlyph adds the outline of the glyph at x, y to the path.
func addGlyph(p *Path, m Matrix, run *shapedgt.Run, g *shaping.Glyph, x, y float64) {
	o, ok := run.Face.GlyphDataOutline(g.GlyphID)
	if !ok {
		return
	}
	s := fromFixed(run.Size) / float64(run.Face.Upem())
	m = m.Mul(Matrix{A: s, D: -s, E: x, F: y})
	pt := func(a opentype.SegmentPoint) (float64, float64) { return float64(a.X), float64(a.Y) }
	open := false
	for _, seg := range o.Segments {
		x0, y0 := pt(seg.Args[0])
		x1, y1 := pt(seg.Args[1])
		x2, y2 := pt(seg.Args[2])
		switch seg.Op {
		case opentype.SegmentOpMoveTo:
			if open {
				p.Close()
			}
			open = true
			p.MoveTo(m, x0, y0)
		case opentype.SegmentOpLineTo:
			p.LineTo(m, x0, y0)
		case opentype.SegmentOpQuadTo:
			p.QuadTo(m, x0, y0, x1, y1)
		case opentype.SegmentOpCubeTo:
			p.CubeTo(m, x0, y0, x1, y1, x2, y2)
		}
	}
	if open {
		p.Close()
	}
}
