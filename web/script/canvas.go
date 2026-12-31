// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package script

import (
	"errors"
	"image"
	"image/color"
	"io"
	"log/slog"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"cogentcore.org/cogent/web/canvas2d"
	"cogentcore.org/core/htmlcore/css"
	"cogentcore.org/core/htmlcore/htmlengine"
	"cogentcore.org/core/text/rich"
	"github.com/dop251/goja"
	"golang.org/x/net/html"
)

// The 2D canvases of pages are drawn by the canvas2d package. The objects
// of the scripts (contexts, paths, gradients, patterns and images) have
// their Go value in a property of the symbol canvasRef, and most of the
// methods and properties of the prototypes of contexts and paths are Go
// functions that use it (see defineCanvas), as pages call them thousands
// of times for each frame; the others are in the prelude.
//
// What is drawn on the canvas elements of the document is given to the app
// after the tasks that draw on them, at most once each canvasInterval (see
// presentCanvases and [Options.Canvas]).

// canvasInterval is the shortest time between the frames of canvases that
// are shown.
const canvasInterval = 15 * time.Millisecond

// context2D is the 2D context of a canvas.
type context2D struct {
	*canvas2d.Canvas

	// node is the canvas element, or nil for an OffscreenCanvas.
	node *html.Node

	// shown is the number of changes of the canvas that were shown.
	shown int

	contextValues
	saved []contextValues
}

// contextValues are the values of the properties of a context as scripts
// get them, which are saved with its state.
type contextValues struct {
	fill, stroke                                  goja.Value
	font, shadowColor, letterSpacing, wordSpacing string
	direction, smoothingQuality, fontKerning      string
}

func defaultContextValues(vm *goja.Runtime) contextValues {
	black := vm.ToValue("#000000")
	return contextValues{fill: black, stroke: black, font: "10px sans-serif", shadowColor: "rgba(0, 0, 0, 0)",
		letterSpacing: "0px", wordSpacing: "0px", direction: "ltr", smoothingQuality: "low", fontKerning: "auto"}
}

// scriptCanvas has the state of the canvases of an engine, used in tasks.
type scriptCanvas struct {
	ref      *goja.Symbol // the property of objects with their Go value
	contexts map[*html.Node]*context2D
	lastShow time.Time
	timer    bool // whether a task to show canvases is pending
	fonts    map[string]parsedFont
	fontsAt  time.Time
	colors   map[string]parsedColor
	images   map[string]*pageImage
	bytes    int // of images
}

type parsedFont struct {
	font canvas2d.Font
	css  string // as scripts get it
	ok   bool
}

type parsedColor struct {
	clr color.NRGBA
	ok  bool
}

// pageImage is an image that was gotten for canvases, or nil if it failed.
type pageImage struct {
	img *canvas2d.Image
}

// throwDOM throws a DOMException of the given name.
func (e *Engine) throwDOM(name, msg string) {
	panic(e.domError(e.vm.NewGoError(&domException{name: name, msg: msg})))
}

// throwCanvas throws the given error of a canvas, if any.
func (e *Engine) throwCanvas(err error) {
	switch {
	case err == nil:
	case errors.Is(err, canvas2d.ErrSecurity):
		e.throwDOM("SecurityError", "the canvas has been tainted by cross-origin data")
	default:
		e.throwDOM(err.Error(), "invalid value for the canvas")
	}
}

// refOf returns the Go value of the given object of canvases, or nil.
func (e *Engine) refOf(v goja.Value) any {
	o, ok := v.(*goja.Object)
	if !ok {
		return nil
	}
	r := o.GetSymbol(e.canvas.ref)
	if r == nil {
		return nil
	}
	return r.Export()
}

// setRef sets the Go value of the given object.
func (e *Engine) setRef(v goja.Value, ref any) goja.Value {
	o := v.ToObject(e.vm)
	o.DefineDataPropertySymbol(e.canvas.ref, e.vm.ToValue(ref), goja.FLAG_TRUE, goja.FLAG_TRUE, goja.FLAG_FALSE)
	return o
}

// contextOf returns the context of the given object, or throws.
func (e *Engine) contextOf(v goja.Value) *context2D {
	c, ok := e.refOf(v).(*context2D)
	if !ok {
		panic(e.vm.NewTypeError("Illegal invocation"))
	}
	return c
}

// elementContext returns the context of the given canvas element, which is
// made if it has none.
func (e *Engine) elementContext(n *html.Node, opaque bool) *context2D {
	if c := e.canvas.contexts[n]; c != nil {
		return c
	}
	w, h := htmlengine.CanvasSize(n)
	c := &context2D{Canvas: canvas2d.New(w, h, opaque), node: n, contextValues: defaultContextValues(e.vm)}
	c.shown = c.Changes // (nothing to show yet)
	e.canvas.contexts[n] = c
	return c
}

// canvasResized resets the canvas of the given element, if it is one with
// a context, as its given attribute was set (also to the same value).
func (e *Engine) canvasResized(n *html.Node, attr string) {
	if n.Data != "canvas" || (attr != "width" && attr != "height") {
		return
	}
	if c := e.canvas.contexts[n]; c != nil {
		w, h := htmlengine.CanvasSize(n)
		e.resizeContext(c, w, h)
	}
	e.gpuResized(n)
}

func (e *Engine) resizeContext(c *context2D, w, h int) {
	c.Resize(w, h)
	c.contextValues, c.saved = defaultContextValues(e.vm), nil
}

// inDocument returns whether the given node is in the document (also in
// its shadow roots).
func (e *Engine) inDocument(n *html.Node) bool {
	for n != nil && n != e.doc {
		if p := n.Parent; p != nil {
			n = p
		} else {
			n = e.shadowHosts[n]
		}
	}
	return n != nil
}

// presentCanvases shows the canvases of the document that were drawn on
// (see [Options.Canvas]), or later if others were shown just before. It is
// called after each task, without the lock of the page.
func (e *Engine) presentCanvases() {
	if e.opts.Canvas == nil || e.canvas.timer || len(e.canvas.contexts) == 0 {
		return
	}
	var frames []*context2D
	for n, c := range e.canvas.contexts {
		if c.shown != c.Changes && e.inDocument(n) {
			frames = append(frames, c)
		}
	}
	if len(frames) == 0 {
		return
	}
	if wait := canvasInterval - time.Since(e.canvas.lastShow); wait > 0 {
		e.canvas.timer = true
		time.AfterFunc(wait, func() {
			e.Post(func() { e.canvas.timer = false }) // shows them at its end
		})
		return
	}
	for _, c := range frames {
		c.shown = c.Changes
		e.opts.Canvas(c.node, c.Snapshot())
	}
	e.canvas.lastShow = time.Now()
}

// canvasColor returns the given CSS color, as of a fillStyle.
func (e *Engine) canvasColor(v string) (color.NRGBA, bool) {
	if p, ok := e.canvas.colors[v]; ok {
		return p.clr, p.ok
	}
	p := parsedColor{}
	s := strings.ToLower(strings.TrimSpace(v))
	switch {
	case s == "currentcolor":
		p.clr, p.ok = color.NRGBA{A: 255}, true
	case strings.Contains(s, "gradient(") || strings.Contains(s, "url("):
	default:
		if _, err := strconv.ParseUint(s, 16, 32); err == nil {
			break // (a color without its #, which is for old attributes of HTML)
		}
		if u, ok := css.ParseColor(s).(*image.Uniform); ok && u != nil {
			p.clr, p.ok = color.NRGBAModel.Convert(u.C).(color.NRGBA), true
		}
	}
	if len(e.canvas.colors) > 4096 {
		clear(e.canvas.colors)
	}
	e.canvas.colors[v] = p
	return p.clr, p.ok
}

// cssColor returns the given color as scripts get it.
func cssColor(c color.NRGBA) string {
	const hex = "0123456789abcdef"
	if c.A == 255 {
		return string([]byte{'#', hex[c.R>>4], hex[c.R&15], hex[c.G>>4], hex[c.G&15], hex[c.B>>4], hex[c.B&15]})
	}
	// the alpha with the digits that it needs
	a := math.Round(float64(c.A)/255*100) / 100
	if uint8(math.Round(a*255)) != c.A {
		a = math.Round(float64(c.A)/255*1000) / 1000
	}
	return "rgba(" + strconv.Itoa(int(c.R)) + ", " + strconv.Itoa(int(c.G)) + ", " + strconv.Itoa(int(c.B)) + ", " + strconv.FormatFloat(a, 'g', -1, 64) + ")"
}

func premultiplied(c color.NRGBA) color.RGBA { return color.RGBAModel.Convert(c).(color.RGBA) }

// canvasFont returns the given font of a canvas.
func (e *Engine) canvasFont(v string) parsedFont {
	// (for some time only, as a web font of it can be loaded meanwhile)
	if time.Since(e.canvas.fontsAt) > time.Second {
		clear(e.canvas.fonts)
		e.canvas.fontsAt = time.Now()
	}
	if p, ok := e.canvas.fonts[v]; ok {
		return p
	}
	p := parsedFont{}
	if sty, custom, size, ok := htmlengine.ParseFont(v, 16, true); ok {
		p.ok, p.font = true, canvas2d.Font{Style: sty, Custom: custom, Size: float64(size)}
		// the family is after the size
		family, seen := "", false
		fs := strings.Fields(v)
		for i, f := range fs {
			lf := strings.ToLower(f)
			if !seen && (lf[0] >= '0' && lf[0] <= '9' && !isWeight(lf) || lf[0] == '.' || css.FontSizes[lf] > 0) {
				seen, family = true, strings.Join(fs[i+1:], " ")
			}
		}
		if sty.Slant == rich.Italic {
			p.css = "italic "
		}
		switch w := int(sty.Weight.ToFloat32()); w {
		case int(rich.Normal.ToFloat32()):
		case int(rich.Bold.ToFloat32()):
			p.css += "bold "
		default:
			p.css += strconv.Itoa(w) + " "
		}
		p.css += strconv.FormatFloat(math.Round(float64(size)*1e4)/1e4, 'g', -1, 64) + "px " + family
	}
	if len(e.canvas.fonts) > 1024 {
		clear(e.canvas.fonts)
	}
	e.canvas.fonts[v] = p
	return p
}

func isWeight(s string) bool {
	_, err := strconv.Atoi(s)
	return err == nil && len(s) == 3
}

// floats returns the given arguments as numbers (NaN for those missing).
func floats(args []goja.Value, n int) []float64 {
	out := make([]float64, n)
	for i := range out {
		if i < len(args) {
			out[i] = args[i].ToFloat()
		} else {
			out[i] = math.NaN()
		}
	}
	return out
}

func allFinite(vs []float64) bool {
	for _, v := range vs {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return false
		}
	}
	return true
}

// maxImageBytes is the size of the images that are kept for canvases.
const maxImageBytes = 256 << 20

// canvasImage returns the image at the given URL for a canvas, or nil if
// there is none; cors is whether it was requested for scripts to read its
// pixels (with the crossOrigin attribute), and get whether to get it if it
// is not loaded. The second result is whether it is loaded, or failed.
func (e *Engine) canvasImage(u string, cors, get bool) (*canvas2d.Image, bool) {
	key := u
	if cors {
		key = "cors " + u
	}
	if p := e.canvas.images[key]; p != nil {
		return p.img, true
	}
	if !cors && e.opts.Image != nil {
		if im := e.opts.Image(u); im != nil { // (that the page shows)
			return e.addImage(key, im, !e.sameOrigin(u)), true
		}
	}
	if !get {
		return nil, false
	}
	im, readable, err := e.getImage(u, cors)
	if err != nil {
		e.tracef("canvas image %s: %v", logURL(u), err)
		e.canvas.images[key] = &pageImage{}
		return nil, true
	}
	return e.addImage(key, im, !readable), true
}

// addImage keeps the given image for canvases.
func (e *Engine) addImage(key string, im image.Image, tainted bool) *canvas2d.Image {
	ci := canvas2d.NewImage(im)
	ci.Tainted = tainted
	size := len(ci.RGBA.Pix)
	if e.canvas.bytes+size > maxImageBytes {
		clear(e.canvas.images)
		e.canvas.bytes = 0
	}
	e.canvas.bytes += size
	e.canvas.images[key] = &pageImage{ci}
	return ci
}

// sameOrigin returns whether scripts can read what is at the given URL.
func (e *Engine) sameOrigin(u string) bool {
	return strings.HasPrefix(u, "data:") || strings.HasPrefix(u, "blob:") || origin(u) == origin(e.opts.PageURL)
}

// getImage gets and decodes the image at the given URL (in any goroutine),
// returning whether scripts can read its pixels.
func (e *Engine) getImage(u string, cors bool) (im image.Image, readable bool, err error) {
	defer func() { // (as a bad image must not stop the scripts)
		if r := recover(); r != nil {
			slog.Error("decoding an image of a canvas", "url", logURL(u), "err", r)
			im, err = nil, errors.New("the image cannot be decoded")
		}
	}()
	var resp *http.Response
	readable = strings.HasPrefix(u, "data:") || strings.HasPrefix(u, "blob:")
	switch {
	case strings.HasPrefix(u, "data:"):
		s, err := dataURL(u)
		if err != nil {
			return nil, false, err
		}
		im, err = htmlengine.DecodeImage([]byte(s))
		return im, true, err
	case strings.HasPrefix(u, "blob:"):
		resp, err = e.blobResponse(u)
	case e.opts.GetURL == nil:
		return nil, false, errors.New("no GetURL")
	default:
		resp, err = e.opts.GetURL(u)
	}
	if err != nil {
		return nil, false, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, false, errors.New(resp.Status)
	}
	if !readable {
		page := origin(e.opts.PageURL)
		readable = origin(u) == page
		if allow := resp.Header.Get("Access-Control-Allow-Origin"); cors && !readable {
			if readable = allow == "*" || allow == page; !readable {
				return nil, false, errors.New("blocked by the cross-origin policy")
			}
		}
	}
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, false, err
	}
	im, err = htmlengine.DecodeImage(b)
	return im, readable, err
}

// videoFramer is implemented by a [MediaPlayer] that can return the frame
// of a video element that is shown, for drawing it on canvases.
type videoFramer interface {
	MediaFrame(n *html.Node) *image.RGBA
}

// defineCanvas defines the functions of canvases of the prelude.
func (e *Engine) defineCanvas(set func(name string, f func(call goja.FunctionCall) goja.Value)) {
	vm := e.vm
	e.canvas = scriptCanvas{ref: goja.NewSymbol("canvas"), contexts: map[*html.Node]*context2D{}, fonts: map[string]parsedFont{},
		colors: map[string]parsedColor{}, images: map[string]*pageImage{}}
	undef := goja.Undefined()
	node := func(v goja.Value) *html.Node { return e.nodes.node(int(v.ToInteger())) }
	imageOf := func(v goja.Value) *canvas2d.Image {
		switch x := e.refOf(v).(type) {
		case *canvas2d.Image:
			return x
		case *context2D:
			return x.AsImage(true)
		}
		return nil
	}
	newImage := func(im *canvas2d.Image) goja.Value {
		if im == nil {
			return goja.Null()
		}
		o := vm.NewObject()
		w, h := im.Size()
		o.Set("width", w)
		o.Set("height", h)
		return e.setRef(o, im)
	}

	// canvasContext(object, id, opaque, width, height) makes the object the
	// context of the canvas element, or of an offscreen canvas for no id.
	set("canvasContext", func(call goja.FunctionCall) goja.Value {
		if n := node(call.Argument(1)); n != nil {
			return e.setRef(call.Argument(0), e.elementContext(n, call.Argument(2).ToBoolean()))
		}
		c := &context2D{Canvas: canvas2d.New(int(call.Argument(3).ToInteger()), int(call.Argument(4).ToInteger()), call.Argument(2).ToBoolean()), contextValues: defaultContextValues(vm)}
		return e.setRef(call.Argument(0), c)
	})
	set("canvasResize", func(call goja.FunctionCall) goja.Value {
		e.resizeContext(e.contextOf(call.Argument(0)), int(call.Argument(1).ToInteger()), int(call.Argument(2).ToInteger()))
		return undef
	})
	// canvasEncode(context, jpeg, quality) returns the image file of it.
	set("canvasEncode", func(call goja.FunctionCall) goja.Value {
		q := 92
		if v := call.Argument(2); !goja.IsUndefined(v) {
			if f := v.ToFloat(); f >= 0 && f <= 1 {
				q = int(math.Round(f * 100))
			}
		}
		b, err := e.contextOf(call.Argument(0)).Encode(call.Argument(1).ToBoolean(), q)
		e.throwCanvas(err)
		if b == nil {
			return goja.Null()
		}
		return vm.ToValue(vm.NewArrayBuffer(b))
	})
	set("canvasMatrix", func(call goja.FunctionCall) goja.Value {
		m := e.contextOf(call.Argument(0)).Transform
		return vm.NewArray(m.A, m.B, m.C, m.D, m.E, m.F)
	})
	set("canvasPixels", func(call goja.FunctionCall) goja.Value {
		c := e.contextOf(call.Argument(0))
		px, err := c.Pixels(int(call.Argument(1).ToInteger()), int(call.Argument(2).ToInteger()), int(call.Argument(3).ToInteger()), int(call.Argument(4).ToInteger()))
		e.throwCanvas(err)
		return vm.ToValue(vm.NewArrayBuffer(px))
	})
	// canvasSetPixels(context, data, width, x, y, dirtyX, dirtyY, dirtyWidth, dirtyHeight)
	set("canvasSetPixels", func(call goja.FunctionCall) goja.Value {
		v := make([]int, 7)
		for i := range v {
			v[i] = int(max(-1<<30, min(1<<30, call.Argument(i+2).ToInteger())))
		}
		e.contextOf(call.Argument(0)).SetPixels(bytesOf(call.Argument(1)), v[0], v[1], v[2], image.Rect(v[3], v[4], v[3]+v[5], v[4]+v[6]))
		return undef
	})
	set("canvasMeasure", func(call goja.FunctionCall) goja.Value {
		m := e.contextOf(call.Argument(0)).MeasureText(call.Argument(1).String())
		return vm.NewArray(m.Width, m.Left, m.Right, m.FontAscent, m.FontDescent, m.Ascent, m.Descent, m.EmAscent, m.EmDescent, m.Hanging, m.Alphabetic, m.Ideographic)
	})
	// canvasDraw(context, image, sx, sy, sw, sh, x, y, w, h)
	set("canvasDraw", func(call goja.FunctionCall) goja.Value {
		c := e.contextOf(call.Argument(0))
		var im *canvas2d.Image
		if src, ok := e.refOf(call.Argument(1)).(*context2D); ok {
			im = src.AsImage(src == c)
		} else {
			im = imageOf(call.Argument(1))
		}
		if v := floats(call.Arguments[min(2, len(call.Arguments)):], 8); im != nil {
			c.DrawImage(im, v[0], v[1], v[2], v[3], v[4], v[5], v[6], v[7])
		}
		return undef
	})
	set("canvasGradient", func(call goja.FunctionCall) goja.Value {
		v := floats(call.Arguments[2:], 6)
		if !allFinite(v) {
			panic(vm.NewTypeError("the values of a gradient have to be finite"))
		}
		return e.setRef(call.Argument(0), &canvas2d.Gradient{Type: canvas2d.GradientType(call.Argument(1).ToInteger()), X0: v[0], Y0: v[1], R0: v[2], X1: v[3], Y1: v[4], R1: v[5]})
	})
	set("canvasStop", func(call goja.FunctionCall) goja.Value {
		g, ok := e.refOf(call.Argument(0)).(*canvas2d.Gradient)
		if !ok {
			panic(vm.NewTypeError("Illegal invocation"))
		}
		pos := call.Argument(1).ToFloat()
		if !allFinite([]float64{pos}) {
			panic(vm.NewTypeError("the position of a color stop has to be finite"))
		}
		if pos < 0 || pos > 1 {
			e.throwCanvas(canvas2d.ErrIndexSize)
		}
		clr, ok := e.canvasColor(call.Argument(2).String())
		if !ok {
			e.throwDOM("SyntaxError", "invalid color "+strconv.Quote(call.Argument(2).String()))
		}
		e.throwCanvas(g.AddStop(pos, clr))
		return undef
	})
	// canvasPattern(object, image, repeatX, repeatY)
	set("canvasPattern", func(call goja.FunctionCall) goja.Value {
		im := imageOf(call.Argument(1))
		if im == nil {
			return goja.Null()
		}
		return e.setRef(call.Argument(0), &canvas2d.Pattern{Image: im, RepeatX: call.Argument(2).ToBoolean(), RepeatY: call.Argument(3).ToBoolean(), Transform: canvas2d.Identity})
	})
	set("patternTransform", func(call goja.FunctionCall) goja.Value {
		if p, ok := e.refOf(call.Argument(0)).(*canvas2d.Pattern); ok {
			if v := floats(call.Arguments[1:], 6); allFinite(v) {
				p.Transform = canvas2d.Matrix{A: v[0], B: v[1], C: v[2], D: v[3], E: v[4], F: v[5]}
			}
		}
		return undef
	})
	// canvasImage(url, cors, get) returns the image at the URL, null if it
	// is not loaded (and not to get), and false if it failed.
	set("canvasImage", func(call goja.FunctionCall) goja.Value {
		im, done := e.canvasImage(call.Argument(0).String(), call.Argument(1).ToBoolean(), call.Argument(2).ToBoolean())
		if im == nil && done {
			return vm.ToValue(false)
		}
		return newImage(im)
	})
	// loadImage(callback, url, cors) gets the image in the background, and
	// calls back with whether it was.
	set("loadImage", func(call goja.FunctionCall) goja.Value {
		cb, u, cors := int(call.Argument(0).ToInteger()), call.Argument(1).String(), call.Argument(2).ToBoolean()
		if im, done := e.canvasImage(u, cors, false); done {
			e.callBack(cb, im != nil)
			return undef
		}
		go func() {
			im, readable, err := e.getImage(u, cors)
			key := u
			if cors {
				key = "cors " + u
			}
			e.Post(func() {
				if err == nil {
					e.addImage(key, im, !readable)
				} else {
					e.canvas.images[key] = &pageImage{}
				}
			})
			e.callBack(cb, err == nil)
		}()
		return undef
	})
	// decodeImage(callback, data) decodes the data in the background, and
	// calls back with the image, or null.
	set("decodeImage", func(call goja.FunctionCall) goja.Value {
		cb, data := int(call.Argument(0).ToInteger()), append([]byte(nil), bytesOf(call.Argument(1))...)
		go func() {
			im, err := htmlengine.DecodeImage(data)
			var ci *canvas2d.Image
			if err == nil {
				ci = canvas2d.NewImage(im)
			}
			e.Post(func() {
				_, err := e.callback(undef, vm.ToValue(cb), newImage(ci))
				e.reportError(err)
			})
		}()
		return undef
	})
	set("videoImage", func(call goja.FunctionCall) goja.Value {
		vf, ok := e.opts.Media.(videoFramer)
		n := node(call.Argument(0))
		if !ok || n == nil || !e.lockTask() {
			return goja.Null()
		}
		frame := vf.MediaFrame(n)
		if frame == nil {
			return goja.Null()
		}
		im := canvas2d.NewImage(frame)
		im.Tainted = !e.sameOrigin(call.Argument(1).String())
		return newImage(im)
	})
	// pixelsImage(data, width, height) returns the image of an ImageData.
	set("pixelsImage", func(call goja.FunctionCall) goja.Value {
		w, h := int(call.Argument(1).ToInteger()), int(call.Argument(2).ToInteger())
		c := canvas2d.New(w, h, false)
		c.SetPixels(bytesOf(call.Argument(0)), w, 0, 0, image.Rect(0, 0, w, h))
		return newImage(c.AsImage(false))
	})
	// cropImage(object, image, x, y, w, h, width, height, flip, smooth)
	// makes the object the given part of the image, at the given size.
	set("cropImage", func(call goja.FunctionCall) goja.Value {
		im := imageOf(call.Argument(1))
		if im == nil {
			return goja.Null()
		}
		v := floats(call.Arguments[2:], 6)
		c := canvas2d.New(int(v[4]), int(v[5]), false)
		if call.Argument(8).ToBoolean() {
			c.Transform = canvas2d.Matrix{A: 1, D: -1, F: v[5]}
		}
		c.Smoothing = call.Argument(9).ToBoolean()
		c.DrawImage(im, v[0], v[1], v[2], v[3], 0, 0, v[4], v[5])
		out := c.AsImage(false)
		if out == nil {
			return goja.Null()
		}
		return e.setRef(call.Argument(0), out)
	})
	// pathInit(object, path) makes the object a path: a copy of the given
	// one, or that of the given SVG path data.
	set("pathInit", func(call goja.FunctionCall) goja.Value {
		p := &canvas2d.Path{}
		if v := call.Argument(1); !goja.IsUndefined(v) {
			if o, ok := e.refOf(v).(*canvas2d.Path); ok {
				p = o.Clone()
			} else {
				p = canvas2d.ParsePath(v.String())
			}
		}
		return e.setRef(call.Argument(0), p)
	})
	set("pathAdd", func(call goja.FunctionCall) goja.Value {
		p, ok := e.refOf(call.Argument(0)).(*canvas2d.Path)
		o, ok2 := e.refOf(call.Argument(1)).(*canvas2d.Path)
		if !ok || !ok2 {
			panic(vm.NewTypeError("the argument has to be a Path2D"))
		}
		if v := floats(call.Arguments[2:], 6); allFinite(v) {
			p.AddPath(canvas2d.Matrix{A: v[0], B: v[1], C: v[2], D: v[3], E: v[4], F: v[5]}, o.Clone())
		}
		return undef
	})
	// roundRect(context or path, x, y, w, h, and the radii of each corner)
	set("roundRect", func(call goja.FunctionCall) goja.Value {
		p, m := e.pathOf(call.Argument(0))
		if v := floats(call.Arguments[1:], 12); allFinite(v) {
			p.RoundRect(m, v[0], v[1], v[2], v[3], [4][2]float64{{v[4], v[5]}, {v[6], v[7]}, {v[8], v[9]}, {v[10], v[11]}})
		}
		return undef
	})
	set("canvasProto", func(call goja.FunctionCall) goja.Value {
		e.defineContext(call.Argument(0).ToObject(vm))
		return undef
	})
	set("pathProto", func(call goja.FunctionCall) goja.Value {
		e.definePaths(call.Argument(0).ToObject(vm))
		return undef
	})
}

// pathOf returns the path of a Path2D, or the current one of a context,
// with the transform of its points.
func (e *Engine) pathOf(v goja.Value) (*canvas2d.Path, canvas2d.Matrix) {
	switch x := e.refOf(v).(type) {
	case *context2D:
		return x.Path(), x.Transform
	case *canvas2d.Path:
		return x, canvas2d.Identity
	}
	panic(e.vm.NewTypeError("Illegal invocation"))
}

// method sets the method of the given name and number of arguments of a
// prototype (as those of classes, which are not enumerable).
func (e *Engine) method(proto *goja.Object, name string, f func(call goja.FunctionCall) goja.Value) {
	proto.DefineDataProperty(name, e.vm.ToValue(f), goja.FLAG_TRUE, goja.FLAG_TRUE, goja.FLAG_TRUE)
}

// definePaths defines the methods of paths, of contexts and of Path2D,
// which do nothing for numbers that are not finite.
func (e *Engine) definePaths(proto *goja.Object) {
	path := func(name string, n int, f func(p *canvas2d.Path, m canvas2d.Matrix, v []float64, call goja.FunctionCall) error) {
		e.method(proto, name, func(call goja.FunctionCall) goja.Value {
			p, m := e.pathOf(call.This)
			if len(call.Arguments) < n {
				panic(e.vm.NewTypeError(strconv.Itoa(n) + " arguments required for " + name))
			}
			if v := floats(call.Arguments, n); allFinite(v) {
				e.throwCanvas(f(p, m, v, call))
			}
			return goja.Undefined()
		})
	}
	type (
		pt   = canvas2d.Path
		mat  = canvas2d.Matrix
		call = goja.FunctionCall
	)
	path("moveTo", 2, func(p *pt, m mat, v []float64, _ call) error { p.MoveTo(m, v[0], v[1]); return nil })
	path("lineTo", 2, func(p *pt, m mat, v []float64, _ call) error { p.LineTo(m, v[0], v[1]); return nil })
	path("quadraticCurveTo", 4, func(p *pt, m mat, v []float64, _ call) error { p.QuadTo(m, v[0], v[1], v[2], v[3]); return nil })
	path("bezierCurveTo", 6, func(p *pt, m mat, v []float64, _ call) error {
		p.CubeTo(m, v[0], v[1], v[2], v[3], v[4], v[5])
		return nil
	})
	path("closePath", 0, func(p *pt, m mat, v []float64, _ call) error { p.Close(); return nil })
	path("rect", 4, func(p *pt, m mat, v []float64, _ call) error { p.Rect(m, v[0], v[1], v[2], v[3]); return nil })
	path("arc", 5, func(p *pt, m mat, v []float64, c call) error {
		return p.Ellipse(m, v[0], v[1], v[2], v[2], 0, v[3], v[4], c.Argument(5).ToBoolean())
	})
	path("ellipse", 7, func(p *pt, m mat, v []float64, c call) error {
		return p.Ellipse(m, v[0], v[1], v[2], v[3], v[4], v[5], v[6], c.Argument(7).ToBoolean())
	})
	path("arcTo", 5, func(p *pt, m mat, v []float64, _ call) error { return p.ArcTo(m, v[0], v[1], v[2], v[3], v[4]) })
}

// defineContext defines the methods and properties of 2D contexts that are
// not in the prelude.
func (e *Engine) defineContext(proto *goja.Object) {
	vm := e.vm
	e.definePaths(proto)
	undef := goja.Undefined()
	method := func(name string, n int, f func(c *context2D, v []float64, args []goja.Value)) {
		e.method(proto, name, func(call goja.FunctionCall) goja.Value {
			c := e.contextOf(call.This)
			if len(call.Arguments) < n {
				panic(vm.NewTypeError(strconv.Itoa(n) + " arguments required for " + name))
			}
			if v := floats(call.Arguments, n); allFinite(v) {
				f(c, v, call.Arguments)
			}
			return undef
		})
	}
	method("beginPath", 0, func(c *context2D, _ []float64, _ []goja.Value) { c.Path().Reset() })
	method("save", 0, func(c *context2D, _ []float64, _ []goja.Value) {
		c.Save()
		c.saved = append(c.saved, c.contextValues)
	})
	method("restore", 0, func(c *context2D, _ []float64, _ []goja.Value) {
		c.Restore()
		if n := len(c.saved); n > 0 {
			c.contextValues, c.saved = c.saved[n-1], c.saved[:n-1]
		}
	})
	method("reset", 0, func(c *context2D, _ []float64, _ []goja.Value) {
		c.Reset()
		c.Tainted = false
		c.contextValues, c.saved = defaultContextValues(vm), nil
	})
	method("fillRect", 4, func(c *context2D, v []float64, _ []goja.Value) { c.FillRect(v[0], v[1], v[2], v[3]) })
	method("strokeRect", 4, func(c *context2D, v []float64, _ []goja.Value) { c.StrokeRect(v[0], v[1], v[2], v[3]) })
	method("clearRect", 4, func(c *context2D, v []float64, _ []goja.Value) { c.ClearRect(v[0], v[1], v[2], v[3]) })
	mul := func(c *context2D, m canvas2d.Matrix) { c.Transform = c.Transform.Mul(m) }
	method("scale", 2, func(c *context2D, v []float64, _ []goja.Value) { mul(c, canvas2d.Matrix{A: v[0], D: v[1]}) })
	method("translate", 2, func(c *context2D, v []float64, _ []goja.Value) { mul(c, canvas2d.Matrix{A: 1, D: 1, E: v[0], F: v[1]}) })
	method("rotate", 1, func(c *context2D, v []float64, _ []goja.Value) {
		s, cs := math.Sincos(v[0])
		mul(c, canvas2d.Matrix{A: cs, B: s, C: -s, D: cs})
	})
	method("transform", 6, func(c *context2D, v []float64, _ []goja.Value) {
		mul(c, canvas2d.Matrix{A: v[0], B: v[1], C: v[2], D: v[3], E: v[4], F: v[5]})
	})
	method("resetTransform", 0, func(c *context2D, _ []float64, _ []goja.Value) { c.Transform = canvas2d.Identity })
	// (of six numbers: that of a matrix is in the prelude)
	method("_setTransform", 6, func(c *context2D, v []float64, _ []goja.Value) {
		c.Transform = canvas2d.Matrix{A: v[0], B: v[1], C: v[2], D: v[3], E: v[4], F: v[5]}
	})
	// pathArg returns the path of the first argument, if it is one, and
	// the arguments after it.
	pathArg := func(args []goja.Value) (*canvas2d.Path, []goja.Value) {
		if len(args) > 0 {
			if p, ok := e.refOf(args[0]).(*canvas2d.Path); ok {
				return p, args[1:]
			}
		}
		return nil, args
	}
	evenOdd := func(args []goja.Value) bool { return len(args) > 0 && args[0].String() == "evenodd" }
	method("fill", 0, func(c *context2D, _ []float64, args []goja.Value) {
		p, args := pathArg(args)
		c.FillPath(p, evenOdd(args))
	})
	method("stroke", 0, func(c *context2D, _ []float64, args []goja.Value) {
		p, _ := pathArg(args)
		c.StrokePath(p)
	})
	method("clip", 0, func(c *context2D, _ []float64, args []goja.Value) {
		p, args := pathArg(args)
		c.Clip(p, evenOdd(args))
	})
	e.method(proto, "isPointInPath", func(call goja.FunctionCall) goja.Value {
		p, args := pathArg(call.Arguments)
		v := floats(args, 2)
		return vm.ToValue(e.contextOf(call.This).InPath(p, v[0], v[1], evenOdd(args[min(2, len(args)):])))
	})
	e.method(proto, "isPointInStroke", func(call goja.FunctionCall) goja.Value {
		p, args := pathArg(call.Arguments)
		v := floats(args, 2)
		return vm.ToValue(e.contextOf(call.This).InStroke(p, v[0], v[1]))
	})
	for name, stroke := range map[string]bool{"fillText": false, "strokeText": true} {
		e.method(proto, name, func(call goja.FunctionCall) goja.Value {
			c := e.contextOf(call.This)
			if len(call.Arguments) < 3 {
				panic(vm.NewTypeError("3 arguments required for " + name))
			}
			v := floats(call.Arguments[1:], 2)
			width := -1.0
			if w := call.Argument(3); !goja.IsUndefined(w) {
				width = max(w.ToFloat(), 0)
			}
			c.DrawText(call.Argument(0).String(), v[0], v[1], width, stroke)
			return undef
		})
	}
	e.method(proto, "setLineDash", func(call goja.FunctionCall) goja.Value {
		c := e.contextOf(call.This)
		var dash []float64
		vm.ForOf(call.Argument(0), func(v goja.Value) bool {
			dash = append(dash, v.ToFloat())
			return true
		})
		if !allFinite(dash) {
			return undef
		}
		for _, d := range dash {
			if d < 0 {
				return undef
			}
		}
		if len(dash)%2 == 1 {
			dash = append(dash, dash...)
		}
		c.Dash = dash
		return undef
	})
	e.method(proto, "getLineDash", func(call goja.FunctionCall) goja.Value {
		vals := []any{}
		for _, d := range e.contextOf(call.This).Dash {
			vals = append(vals, d)
		}
		return vm.NewArray(vals...)
	})

	prop := func(name string, get func(c *context2D) any, set func(c *context2D, v goja.Value)) {
		proto.DefineAccessorProperty(name, vm.ToValue(func(call goja.FunctionCall) goja.Value {
			return vm.ToValue(get(e.contextOf(call.This)))
		}), vm.ToValue(func(call goja.FunctionCall) goja.Value {
			set(e.contextOf(call.This), call.Argument(0))
			return undef
		}), goja.FLAG_TRUE, goja.FLAG_TRUE)
	}
	number := func(name string, field func(c *context2D) *float64, valid func(v float64) bool) {
		prop(name, func(c *context2D) any { return *field(c) }, func(c *context2D, v goja.Value) {
			if f := v.ToFloat(); allFinite([]float64{f}) && valid(f) {
				*field(c) = f
			}
		})
	}
	any_ := func(v float64) bool { return true }
	positive := func(v float64) bool { return v > 0 }
	number("lineWidth", func(c *context2D) *float64 { return &c.LineWidth }, positive)
	number("miterLimit", func(c *context2D) *float64 { return &c.MiterLimit }, positive)
	number("lineDashOffset", func(c *context2D) *float64 { return &c.DashOffset }, any_)
	number("globalAlpha", func(c *context2D) *float64 { return &c.Alpha }, func(v float64) bool { return v >= 0 && v <= 1 })
	number("shadowBlur", func(c *context2D) *float64 { return &c.ShadowBlur }, func(v float64) bool { return v >= 0 })
	number("shadowOffsetX", func(c *context2D) *float64 { return &c.ShadowX }, any_)
	number("shadowOffsetY", func(c *context2D) *float64 { return &c.ShadowY }, any_)

	// one is a property with one of the given values, by its index
	one := func(name string, get func(c *context2D) int, set func(c *context2D, i int), values ...string) {
		prop(name, func(c *context2D) any { return values[get(c)] }, func(c *context2D, v goja.Value) {
			s := v.String()
			for i, k := range values {
				if k == s {
					set(c, i)
				}
			}
		})
	}
	one("lineCap", func(c *context2D) int { return int(c.LineCap) }, func(c *context2D, i int) { c.LineCap = canvas2d.Cap(i) }, "butt", "round", "square")
	one("lineJoin", func(c *context2D) int { return int(c.LineJoin) }, func(c *context2D, i int) { c.LineJoin = canvas2d.Join(i) }, "miter", "round", "bevel")
	name := func(name string, field func(c *context2D) *string, values ...string) {
		prop(name, func(c *context2D) any { return *field(c) }, func(c *context2D, v goja.Value) {
			s := v.String()
			for _, k := range values {
				if k == s {
					*field(c) = s
				}
			}
		})
	}
	name("textAlign", func(c *context2D) *string { return &c.Text.Align }, "start", "end", "left", "right", "center")
	name("textBaseline", func(c *context2D) *string { return &c.Text.Baseline }, "alphabetic", "top", "hanging", "middle", "ideographic", "bottom")
	name("imageSmoothingQuality", func(c *context2D) *string { return &c.smoothingQuality }, "low", "medium", "high")
	name("fontKerning", func(c *context2D) *string { return &c.fontKerning }, "auto", "normal", "none")
	prop("direction", func(c *context2D) any { return c.direction }, func(c *context2D, v goja.Value) {
		switch s := v.String(); s {
		case "ltr", "rtl", "inherit":
			c.direction, c.Text.RTL = s, s == "rtl"
		}
	})
	prop("imageSmoothingEnabled", func(c *context2D) any { return c.Smoothing }, func(c *context2D, v goja.Value) { c.Smoothing = v.ToBoolean() })
	prop("globalCompositeOperation", func(c *context2D) any { return c.Op.String() }, func(c *context2D, v goja.Value) {
		if op, ok := canvas2d.ParseCompositeOp(v.String()); ok {
			c.Op = op
		}
	})
	style := func(name string, paint func(c *context2D) *canvas2d.Paint, value func(c *context2D) *goja.Value) {
		prop(name, func(c *context2D) any { return *value(c) }, func(c *context2D, v goja.Value) {
			if o, ok := v.(*goja.Object); ok {
				if p, ok := e.refOf(o).(canvas2d.Paint); ok {
					*paint(c), *value(c) = p, v
					return
				}
			}
			if clr, ok := e.canvasColor(v.String()); ok {
				*paint(c), *value(c) = canvas2d.Solid(premultiplied(clr)), vm.ToValue(cssColor(clr))
			}
		})
	}
	style("fillStyle", func(c *context2D) *canvas2d.Paint { return &c.Fill }, func(c *context2D) *goja.Value { return &c.fill })
	style("strokeStyle", func(c *context2D) *canvas2d.Paint { return &c.Stroke }, func(c *context2D) *goja.Value { return &c.stroke })
	prop("shadowColor", func(c *context2D) any { return c.shadowColor }, func(c *context2D, v goja.Value) {
		if clr, ok := e.canvasColor(v.String()); ok {
			c.Shadow, c.shadowColor = premultiplied(clr), cssColor(clr)
		}
	})
	prop("font", func(c *context2D) any { return c.font }, func(c *context2D, v goja.Value) {
		if f := e.canvasFont(v.String()); f.ok {
			c.Text.Font, c.font = f.font, f.css
		}
	})
	spacing := func(name string, field func(c *context2D) *float64, value func(c *context2D) *string) {
		prop(name, func(c *context2D) any { return *value(c) }, func(c *context2D, v goja.Value) {
			s := strings.ToLower(strings.TrimSpace(v.String()))
			scale := 1.0
			n, ok := strings.CutSuffix(s, "px")
			if !ok {
				if n, ok = strings.CutSuffix(s, "em"); ok {
					scale = c.Text.Font.Size
				}
			}
			if f, err := strconv.ParseFloat(n, 64); err == nil && ok && allFinite([]float64{f}) {
				*field(c), *value(c) = f*scale, s
			}
		})
	}
	spacing("letterSpacing", func(c *context2D) *float64 { return &c.Text.LetterSpacing }, func(c *context2D) *string { return &c.letterSpacing })
	spacing("wordSpacing", func(c *context2D) *float64 { return &c.Text.WordSpacing }, func(c *context2D) *string { return &c.wordSpacing })
}
