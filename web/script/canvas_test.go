// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package script

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/net/html"
)

// pngFile returns a PNG file of the given size and color.
func pngFile(w, h int, clr color.Color) []byte {
	im := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			im.Set(x, y, clr)
		}
	}
	var b bytes.Buffer
	png.Encode(&b, im)
	return b.Bytes()
}

// canvasEngine returns an engine for the given document, with images of
// this site and another, and the frames of its canvases, by their id.
func canvasEngine(t *testing.T, doc string) (*Engine, func(id string) *image.RGBA) {
	n, err := html.Parse(strings.NewReader(doc))
	require.NoError(t, err)
	var mu sync.Mutex
	frames := map[string]*image.RGBA{}
	e, err := New(n, Options{
		PageURL: "https://example.com/",
		GetURL: func(u string) (*http.Response, error) {
			resp := &http.Response{StatusCode: 200, Status: "200 OK", Header: http.Header{}}
			var b []byte
			switch {
			case strings.HasSuffix(u, "/red.png"):
				b = pngFile(20, 10, color.NRGBA{255, 0, 0, 255})
			case strings.HasSuffix(u, "/bad.png"):
				b = []byte("not an image")
			default:
				resp.StatusCode, resp.Status = 404, "404 Not Found"
			}
			if strings.Contains(u, "cors.example") {
				resp.Header.Set("Access-Control-Allow-Origin", "*")
			}
			resp.Body = io.NopCloser(bytes.NewReader(b))
			return resp, nil
		},
		Canvas: func(n *html.Node, frame *image.RGBA) {
			mu.Lock()
			defer mu.Unlock()
			for _, a := range n.Attr {
				if a.Key == "id" {
					frames[a.Val] = frame
				}
			}
		},
	})
	require.NoError(t, err)
	t.Cleanup(e.Close)
	return e, func(id string) *image.RGBA {
		mu.Lock()
		defer mu.Unlock()
		return frames[id]
	}
}

// evalCanvas runs the given script, which is the body of an async function,
// and returns the string of its result once it is done.
func evalCanvas(t *testing.T, e *Engine, src string) string {
	t.Helper()
	res := make(chan string, 1)
	e.Post(func() {
		e.vm.Set("__result", func(s string) { res <- s })
		_, err := e.vm.RunString(`(async () => {` + src + `})().then(v => __result(String(v)), e => __result("error " + (e && e.name) + ": " + (e && e.message)))`)
		if err != nil {
			res <- "error " + err.Error()
		}
	})
	select {
	case s := <-res:
		return s
	case <-time.After(5 * time.Second):
		t.Fatal("timeout: " + src)
		return ""
	}
}

// canvasSetup makes a canvas c with its context x, and functions for it.
const canvasSetup = `
	const c = document.createElement("canvas"); c.width = 40; c.height = 30;
	const x = c.getContext("2d");
	const px = (a, b, ctx = x) => Array.from(ctx.getImageData(a, b, 1, 1).data).join();
	const throws = f => { try { f(); return "nothing"; } catch (e) { return e.name; } };
	const load = (src, cross) => new Promise((ok, no) => { const i = new Image(); if (cross) i.crossOrigin = cross; i.onload = () => ok(i); i.onerror = () => no(new Error("failed")); i.src = src; });
`

// TestCanvasDrawing tests the drawing functions and state of 2D contexts.
func TestCanvasDrawing(t *testing.T) {
	e, _ := canvasEngine(t, `<canvas id="a"></canvas>`)
	for _, tt := range []struct{ src, want string }{
		{`return [c.getContext("2d") === x, x.canvas === c, c.getContext("webgl"), x instanceof CanvasRenderingContext2D]`, "true,true,,true"},
		{`return throws(() => new CanvasRenderingContext2D())`, "TypeError"},
		{`const a = document.getElementById("a"); return [a.width, a.height]`, "300,150"},
		{`x.fillStyle = "red"; x.fillRect(5, 5, 10, 10); return px(6, 6) + "|" + px(20, 6)`, "255,0,0,255|0,0,0,0"},
		{`x.fillStyle = "rgba(0, 0, 255, 0.5)"; x.fillRect(0, 0, 9, 9); return px(1, 1) + "|" + x.fillStyle`, "0,0,255,128|rgba(0, 0, 255, 0.5)"},
		{`x.fillStyle = "#0F0"; const a = x.fillStyle; x.fillStyle = "nonsense"; x.fillStyle = "ff0000"; x.fillStyle = "linear-gradient(red, blue)"; return [a, x.fillStyle]`, "#00ff00,#00ff00"},
		{`x.fillStyle = "hsl(120 100% 50%)"; return x.fillStyle`, "#00ff00"},
		{`x.lineWidth = 5; x.lineWidth = -1; x.lineWidth = NaN; x.globalAlpha = 2; x.lineCap = "bad"; x.lineJoin = "round"; return [x.lineWidth, x.globalAlpha, x.lineCap, x.lineJoin]`, "5,1,butt,round"},
		{`x.save(); x.fillStyle = "red"; x.font = "bold 20px serif"; x.lineWidth = 3; x.translate(5, 5); x.restore(); x.restore(); return [x.fillStyle, x.font, x.lineWidth, x.getTransform().e]`, "#000000,10px sans-serif,1,0"},
		{`x.font = "italic 600 1.5em/2 'My Font', Arial"; const f = x.font; x.font = "bad"; return f + "|" + x.font`, "italic 600 24px 'My Font', Arial|italic 600 24px 'My Font', Arial"},
		{`x.setLineDash([1, 2, 3]); const a = x.getLineDash(); x.setLineDash([1, -1]); return a + "|" + x.getLineDash()`, "1,2,3,1,2,3|1,2,3,1,2,3"},
		{`x.beginPath(); x.arc(20, 15, 10, 0, 7); x.fill(); return [px(20, 15), px(11, 6), x.isPointInPath(20, 15), x.isPointInPath(11, 6)].join("|")`, "0,0,0,255|0,0,0,0|true|false"},
		{`return throws(() => x.arc(0, 0, -1, 0, 1))`, "IndexSizeError"},
		{`return throws(() => x.arc(0, 0))`, "TypeError"},
		{`const p = new Path2D("M0 0h10v10h-10z"); const q = new Path2D(p); q.addPath(p, { e: 20 }); x.fill(q); return [px(5, 5), px(15, 5), px(25, 5), x.isPointInPath(q, 25, 5)].join("|")`, "0,0,0,255|0,0,0,0|0,0,0,255|true"},
		{`x.rect(0, 0, 20, 20); x.rect(5, 5, 10, 10); x.fill("evenodd"); return px(2, 2) + "|" + px(8, 8)`, "0,0,0,255|0,0,0,0"},
		{`x.roundRect(0, 0, 20, 20, [10, 0]); x.fill(); return px(0, 0) + "|" + px(19, 0) + "|" + throws(() => x.roundRect(0, 0, 1, 1, -1))`, "0,0,0,0|0,0,0,255|RangeError"},
		{`x.beginPath(); x.rect(0, 0, 10, 10); x.clip(); x.fillRect(0, 0, 40, 30); return px(5, 5) + "|" + px(15, 5)`, "0,0,0,255|0,0,0,0"},
		{`x.setTransform(2, 0, 0, 2, 4, 0); x.fillRect(0, 0, 2, 2); x.setTransform(new DOMMatrix([1, 0, 0, 1, 20, 0])); x.fillRect(0, 0, 2, 2); x.setTransform(); return [px(7, 3), px(9, 3), px(21, 1), x.getTransform().isIdentity].join("|")`, "0,0,0,255|0,0,0,0|0,0,0,255|true"},
		{`x.rotate(Math.PI / 2); x.fillRect(0, -10, 5, 10); return px(9, 4) + "|" + px(9, 6)`, "0,0,0,255|0,0,0,0"},
		{`const g = x.createLinearGradient(0, 0, 40, 0); g.addColorStop(0, "red"); g.addColorStop(1, "blue"); x.fillStyle = g; x.fillRect(0, 0, 40, 30);
			const [r, , b] = x.getImageData(0, 0, 1, 1).data, [r2, , b2] = x.getImageData(39, 0, 1, 1).data; return [x.fillStyle === g, r > 240, b < 15, r2 < 15, b2 > 240, throws(() => g.addColorStop(2, "red")), throws(() => g.addColorStop(0, "bad"))]`, "true,true,true,true,true,IndexSizeError,SyntaxError"},
		{`return throws(() => x.createRadialGradient(0, 0, -1, 0, 0, 1)) + throws(() => x.createLinearGradient(0, 0, 0, Infinity))`, "IndexSizeErrorTypeError"},
		{`x.fillRect(0, 0, 40, 30); x.globalCompositeOperation = "destination-out"; x.globalCompositeOperation = "bad"; x.fillRect(0, 0, 5, 5); return x.globalCompositeOperation + "|" + px(1, 1)`, "destination-out|0,0,0,0"},
		{`x.shadowColor = "red"; x.shadowOffsetX = 10; x.fillRect(0, 0, 5, 5); return px(12, 2) + "|" + x.shadowColor`, "255,0,0,255|#ff0000"},
		{`x.font = "20px sans-serif"; const m = x.measureText("Hello"); x.fillText("H", 0, 20); let n = 0; for (const v of x.getImageData(0, 0, 40, 30).data) if (v) n++;
			return [m instanceof TextMetrics, m.width > 30 && m.width < 60, m.actualBoundingBoxAscent > 10, m.fontBoundingBoxDescent > 0, n > 20]`, "true,true,true,true,true"},
		{`const m = x.measureText("abc").width; x.letterSpacing = "2px"; return [Math.round((x.measureText("abc").width - m) * 10) / 10, x.letterSpacing]`, "6,2px"},
		{`x.fillRect(0, 0, 40, 30); c.width = 40; return px(1, 1)`, "0,0,0,0"}, // (which clears it)
		{`x.fillStyle = "red"; x.fillRect(0, 0, 40, 30); c.setAttribute("height", 20); return px(1, 1) + x.fillStyle + c.height`, "0,0,0,0#00000020"},
		{`x.fillRect(0, 0, 40, 30); x.reset(); return px(1, 1)`, "0,0,0,0"},
		{`const o = document.createElement("canvas").getContext("2d", { alpha: false }); return px(1, 1, o) + o.getContextAttributes().alpha`, "0,0,0,255false"},
	} {
		assert.Equal(t, tt.want, evalCanvas(t, e, canvasSetup+tt.src), tt.src)
	}
}

// TestCanvasImages tests the images of canvases: those that are drawn,
// their pixels, and those that they are saved as.
func TestCanvasImages(t *testing.T) {
	e, _ := canvasEngine(t, `<img id="shown" src="/red.png"><img id="lazy" src="/bad.png">`)
	svg := "data:image/svg+xml," + `%3Csvg xmlns='http://www.w3.org/2000/svg' width='20' height='10'%3E%3Crect width='20' height='10' fill='lime'/%3E%3C/svg%3E`
	data := "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngFile(4, 4, color.NRGBA{0, 0, 255, 255}))
	for _, tt := range []struct{ src, want string }{
		{`const d = x.createImageData(2, 1); d.data.set([1, 2, 3, 255, 300, -5, 6, 255]); x.putImageData(d, 3, 3); return px(3, 3) + "|" + px(4, 3) + "|" + d.data.length`, "1,2,3,255|255,0,6,255|8"},
		{`x.fillRect(0, 0, 9, 9); const d = x.getImageData(0, 0, 2, 2); for (let i = 0; i < 16; i += 4) d.data[i] = 200; x.putImageData(d, 10, 10, 1, 1, 1, 1); return px(10, 10) + "|" + px(11, 11)`, "0,0,0,0|200,0,0,255"},
		{`return [throws(() => new ImageData(0, 1)), throws(() => x.getImageData(0, 0, 0, 1)), new ImageData(new Uint8ClampedArray(16), 2).height]`, "IndexSizeError,IndexSizeError,2"},
		{`const i = await load("/red.png"); x.drawImage(i, 5, 5); return [i.width, i.naturalHeight, i.complete, px(6, 6), px(26, 6)].join("|")`, "20|10|true|255,0,0,255|0,0,0,0"},
		{`const i = await load("` + data + `"); x.drawImage(i, 0, 0, 40, 30); return px(39, 29)`, "0,0,255,255"},
		{`const i = await load("` + svg + `"); x.drawImage(i, 0, 0); return [i.naturalWidth, px(1, 1)].join("|")`, "20|0,255,0,255"},
		{`return load("/bad.png")`, "error Error: failed"},
		{`const i = new Image(); i.src = "/red.png?decode"; const before = i.complete; return before`, "false"},
		{`const i = new Image(); i.src = "/bad.png"; return i.decode().catch(e => e.name)`, "EncodingError"},
		{`x.drawImage(document.getElementById("shown"), 0, 0); return px(1, 1)`, "255,0,0,255"},
		{`return throws(() => x.drawImage(document.getElementById("lazy"), 0, 0)) + throws(() => x.drawImage({}, 0, 0))`, "InvalidStateErrorTypeError"},
		// the pixels of other sites
		{`const i = await load("https://other.example/red.png"); x.drawImage(i, 0, 0); return throws(() => px(1, 1)) + throws(() => c.toDataURL()) + throws(() => c.toBlob(() => {}))`, "SecurityErrorSecurityErrorSecurityError"},
		{`const i = await load("https://cors.example/red.png", "anonymous"); x.drawImage(i, 0, 0); return px(1, 1)`, "255,0,0,255"},
		{`return load("https://other.example/red.png", "anonymous")`, "error Error: failed"},
		// canvases on canvases
		{`const o = new OffscreenCanvas(10, 10), y = o.getContext("2d"); y.fillStyle = "red"; y.fillRect(0, 0, 10, 10); x.drawImage(o, 5, 5); y.clearRect(0, 0, 10, 10); return [px(6, 6), px(16, 16), y instanceof OffscreenCanvasRenderingContext2D].join("|")`, "255,0,0,255|0,0,0,0|true"},
		{`x.fillRect(0, 0, 10, 10); x.drawImage(c, 20, 0); return px(25, 5)`, "0,0,0,255"},
		{`const o = new OffscreenCanvas(2, 2); o.getContext("2d").fillRect(0, 0, 1, 1); x.fillStyle = x.createPattern(o, "repeat"); x.fillRect(0, 0, 40, 30); return [px(10, 10), px(11, 10), x.fillStyle instanceof CanvasPattern].join("|")`, "0,0,0,255|0,0,0,0|true"},
		{`const o = new OffscreenCanvas(5, 5); o.getContext("2d").fillRect(0, 0, 5, 5); const b = o.transferToImageBitmap(); x.drawImage(b, 0, 0); b.close(); return [px(1, 1), px(1, 1, o.getContext("2d")), b.width, throws(() => x.drawImage(b, 0, 0))].join("|")`, "0,0,0,255|0,0,0,0|0|InvalidStateError"},
		{`const o = new OffscreenCanvas(5, 5); o.width = 8; return [o.width, o.height, throws(() => x.drawImage(new OffscreenCanvas(0, 1), 0, 0))]`, "8,5,InvalidStateError"},
		// files
		{`x.fillStyle = "red"; x.fillRect(0, 0, 40, 30); const i = await load(c.toDataURL()); const w = i.naturalWidth; x.clearRect(0, 0, 40, 30); x.drawImage(i, 0, 0); return w + "|" + px(1, 1)`, "40|255,0,0,255"},
		{`return c.toDataURL("image/jpeg", 0.5).slice(0, 27) + c.toDataURL("image/webp").slice(0, 22)`, "data:image/jpeg;base64,/9j/data:image/png;base64,"},
		{`const b = await new Promise(f => c.toBlob(f)); const m = await createImageBitmap(b); return [b.type, b.size > 50, m.width, m.height, m instanceof ImageBitmap]`, "image/png,true,40,30,true"},
		{`x.fillStyle = "red"; x.fillRect(10, 10, 10, 10); const m = await createImageBitmap(c, 10, 10, 10, 10, { resizeWidth: 20 }); x.clearRect(0, 0, 40, 30); x.drawImage(m, 0, 0); return [m.width, m.height, px(19, 19)].join("|")`, "20|20|255,0,0,255"},
		{`const d = new ImageData(1, 2); d.data.set([1, 2, 3, 255, 4, 5, 6, 255]); x.drawImage(await createImageBitmap(d, { imageOrientation: "flipY" }), 0, 0); return px(0, 0)`, "4,5,6,255"},
		{`return createImageBitmap(new Blob(["x"]))`, "error InvalidStateError: the image is not loaded"},
		{`const b = await new OffscreenCanvas(3, 3).convertToBlob({ type: "image/jpeg" }); return b.type`, "image/jpeg"},
		{`const o = document.createElement("canvas"); o.width = 0; return o.toDataURL()`, "data:,"},
		// matrices
		{`const m = new DOMMatrix("translate(10px, 5px) scale(2)"); return [m.toString(), m.inverse().transformPoint({ x: 12, y: 9 }).y, m.m41, m.is2D].join("|")`, "matrix(2, 0, 0, 2, 10, 5)|2|10|true"},
		{`return new DOMMatrix().rotate(90).transformPoint(new DOMPoint(1, 0)).y + throws(() => new DOMMatrix("bad"))`, "1SyntaxError"},
	} {
		assert.Equal(t, tt.want, evalCanvas(t, e, canvasSetup+tt.src), tt.src)
	}
}

// TestCanvasShown tests that the canvases of the document are shown after
// they are drawn on, and not those that are not in it until they are.
func TestCanvasShown(t *testing.T) {
	e, frame := canvasEngine(t, `<body><canvas id="a" width="10" height="10"></canvas></body>`)
	shown := func(id string, x int, want color.RGBA) {
		t.Helper()
		assert.Eventually(t, func() bool {
			f := frame(id)
			return f != nil && f.RGBAAt(x, 5) == want
		}, 3*time.Second, 2*time.Millisecond, id)
	}
	red, blue := color.RGBA{255, 0, 0, 255}, color.RGBA{0, 0, 255, 255}
	evalCanvas(t, e, `globalThis.x = document.getElementById("a").getContext("2d");`)
	time.Sleep(30 * time.Millisecond)
	assert.Nil(t, frame("a"), "nothing was drawn")
	evalCanvas(t, e, `x.fillStyle = "red"; x.fillRect(0, 0, 10, 10); globalThis.b = document.createElement("canvas"); b.id = "b"; b.getContext("2d").fillRect(0, 0, 9, 9);`)
	shown("a", 5, red)
	assert.Nil(t, frame("b"))
	evalCanvas(t, e, `document.body.append(b)`)
	shown("b", 5, color.RGBA{0, 0, 0, 255})
	first := frame("a")
	// an animation shows its last frame
	evalCanvas(t, e, `let i = 0; x.fillStyle = "blue"; const f = () => { x.fillRect(i++, 0, 1, 10); if (i < 10) requestAnimationFrame(f); }; f();`)
	shown("a", 9, blue)
	assert.Equal(t, red, first.RGBAAt(5, 5), "a frame does not change")
	evalCanvas(t, e, `x.canvas.width = 20`)
	assert.Eventually(t, func() bool { return frame("a").Rect.Dx() == 20 }, 3*time.Second, 2*time.Millisecond)
	shown("a", 5, color.RGBA{})
}

// BenchmarkCanvasCalls measures the calls of the functions of a context.
func BenchmarkCanvasCalls(b *testing.B) {
	n, _ := html.Parse(strings.NewReader(`<canvas id="a" width="100" height="100"></canvas>`))
	e, err := New(n, Options{PageURL: "https://example.com/"})
	require.NoError(b, err)
	defer e.Close()
	for b.Loop() {
		e.Post(func() {
			_, err := e.vm.RunString(`{ const x = document.getElementById("a").getContext("2d"); for (let i = 0; i < 1000; i++) { x.fillStyle = "red"; x.fillRect(i % 90, 5, 4, 4); } }`)
			if err != nil {
				b.Error(err)
			}
		})
		e.Wait()
	}
}
