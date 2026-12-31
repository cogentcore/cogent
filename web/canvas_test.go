// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package web

import (
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"cogentcore.org/core/core"
	"cogentcore.org/core/events"
	"cogentcore.org/core/events/key"
	"cogentcore.org/core/htmlcore/htmlengine"
	"cogentcore.org/core/math32"
	"cogentcore.org/core/styles"
	"cogentcore.org/core/tree"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestCanvasKeys tests that a canvas gets the focus when it is clicked, so
// that the scripts of the page get the keys as they are pressed and released
// (as the WASD controls of threejs.org), and the click, that it keeps it when
// it is made again, and that the keys are released when it loses it.
func TestCanvasKeys(t *testing.T) {
	b, pg := newScriptPage(t, map[string]string{"/": `<html><body style="margin:0">
<canvas id="c" width="200" height="100" style="display:block"></canvas><input id="f" style="display:block;width:200px;height:40px"><div id="d"></div><script>
const c = document.getElementById("c"), log = [];
c.getContext("2d").fillRect(0, 0, 50, 50);
for (const k of ["keydown", "keyup"]) window.addEventListener(k, e => log.push(k + ":" + e.key + ":" + e.code + ":" + (e.repeat ? "repeat" : e.target.localName)));
c.addEventListener("click", () => log.push("click"));
</script></body></html>`})
	core.RenderImage(b, func() { settle(pg) }, func() {
		src := b.Scene.RenderWindow().SystemWindow.Events()
		click := func(x, y float32) {
			b.AsyncLock()
			pt := pg.viewportPos().Add(math32.Vec2(x, y).MulScalar(pg.pxDots())).ToPoint()
			b.AsyncUnlock()
			src.MouseMove(pt)
			src.MouseButton(events.MouseDown, events.Left, pt, 0)
			src.MouseButton(events.MouseUp, events.Left, pt, 0)
		}
		logged := func(want string) {
			t.Helper()
			var got any
			ok := eventually(func() bool {
				got, _ = pg.scripts.engine.RunString(`log.join(" ")`)
				return got == want
			})
			assert.True(t, ok, "%v, not %v", got, want)
			pg.scripts.engine.RunString(`log.length = 0`)
		}
		click(20, 20)
		logged("click")
		var shift key.Modifiers
		shift.SetFlag(true, key.Shift)
		src.Key(events.KeyDown, 'w', key.CodeW, 0)
		src.Key(events.KeyDown, 'w', key.CodeW, 0)
		src.Key(events.KeyUp, 'w', key.CodeW, 0)
		src.Key(events.KeyDown, 0, key.CodeLeftShift, shift)
		src.Key(events.KeyDown, 'a', key.CodeA, shift)
		logged("keydown:w:KeyW:body keydown:w:KeyW:repeat keyup:w:KeyW:body keydown:Shift:ShiftLeft:body keydown:A:KeyA:body")
		src.Key(events.KeyUp, 'a', key.CodeA, shift)
		src.Key(events.KeyUp, 0, key.CodeLeftShift, 0)
		logged("keyup:A:KeyA:body keyup:Shift:ShiftLeft:body")

		// it keeps the focus in the new widgets
		pg.scripts.engine.RunString(`document.getElementById("d").innerHTML = "<p>more</p>"; c.tabIndex = 0; c.parentNode.insertBefore(document.createElement("hr"), c); 0`)
		settle(pg)
		src.Key(events.KeyDown, 0, key.CodeUpArrow, 0)
		logged("keydown:ArrowUp:ArrowUp:body")
		src.Key(events.KeyUp, 0, key.CodeUpArrow, 0)
		logged("keyup:ArrowUp:ArrowUp:body")

		// a key that is held is released as the text field gets the focus
		click(20, 40)
		logged("click")
		src.Key(events.KeyDown, 's', key.CodeS, 0)
		logged("keydown:s:KeyS:canvas")
		click(20, 130)
		logged("keyup:s:KeyS:canvas")
		src.KeyChord('q', 0, 0)
		logged("keydown:q:KeyQ:input keyup:q:KeyQ:input")
	})
}

// TestPageCanvas tests that the canvases of a page show what its scripts
// draw on them: as the page loads, in an animation, and after the page is
// read again and the canvas is resized; and that they draw its images.
func TestPageCanvas(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/tiny.png" {
			w.Header().Set("Content-Type", "image/png")
			im := image.NewRGBA(image.Rect(0, 0, 4, 4))
			draw.Draw(im, im.Rect, image.NewUniform(color.RGBA{0, 255, 0, 255}), image.Point{}, draw.Src)
			png.Encode(w, im)
			return
		}
		io.WriteString(w, `<html><body style="margin:0;background:white">
<canvas id="a" width="100" height="50" style="width:200px;height:100px"></canvas>
<p id="p">text</p><canvas id="b" width="60" height="40"></canvas><img id="i" src="/tiny.png">
<script>
const a = document.getElementById("a").getContext("2d");
a.fillStyle = "red"; a.fillRect(0, 0, 100, 50);
const b = document.getElementById("b").getContext("2d");
let i = 0;
(function step() { b.fillStyle = "blue"; b.fillRect(i++, 0, 1, 40); if (i < 60) requestAnimationFrame(step); })();
window.addEventListener("load", () => { document.getElementById("p").innerHTML = "<b>other</b> text"; });
</script></body></html>`)
	}))
	defer srv.Close()

	b := core.NewBody()
	b.Styler(func(s *styles.Style) { s.Min.X.Dp(800); s.Min.Y.Dp(600) })
	pg := NewPage(b)
	pg.OpenURL(srv.URL+"/", nil)
	core.RenderImage(b, func() { settle(pg) }, func() {
		box := func(id string) (found *htmlengine.CanvasBox) {
			pg.WidgetWalkDown(func(cw core.Widget, cwb *core.WidgetBase) bool {
				if cb, ok := cw.(*htmlengine.CanvasBox); ok && htmlengine.GetAttr(htmlengine.NodeOf(cb), "id") == id {
					found = cb
				}
				return tree.Continue
			})
			return found
		}
		// shows returns whether the canvas shows the color at x, y
		shows := func(id string, x, y int, want color.RGBA) bool {
			return eventually(func() bool {
				b.AsyncLock()
				defer b.AsyncUnlock()
				cb := box(id)
				if cb == nil {
					return false
				}
				f := cb.VideoFrame()
				return f != nil && f.RGBAAt(x, y) == want
			})
		}
		red, blue := color.RGBA{255, 0, 0, 255}, color.RGBA{0, 0, 255, 255}
		require.True(t, shows("a", 99, 49, red))
		require.True(t, shows("b", 59, 39, blue), "the last frame of the animation")
		b.AsyncLock()
		sz := box("a").Geom.Size.Actual.Content
		assert.InDelta(t, 2, sz.X/sz.Y, 0.01)
		e := pg.scripts.engine
		b.AsyncUnlock()
		run := func(src string) {
			_, err := e.RunString(src)
			require.NoError(t, err)
		}

		run(`document.body.append(document.getElementById("a"))`)
		require.True(t, shows("a", 99, 49, red), "after it is moved")
		run(`document.getElementById("a").width = 20; a.fillStyle = "blue"; a.fillRect(0, 0, 9, 9)`)
		require.True(t, shows("a", 5, 5, blue), "after it is resized")
		assert.True(t, shows("a", 15, 5, color.RGBA{}))
		b.AsyncLock()
		assert.Equal(t, 20, box("a").VideoFrame().Rect.Dx())
		b.AsyncUnlock()
		run(`b.drawImage(document.getElementById("i"), 0, 0, 60, 40)`)
		require.True(t, shows("b", 30, 20, color.RGBA{0, 255, 0, 255}), "an image of the page")
	})
}

// TestPageCanvasUnderLayer tests that a fixed canvas under the text of a page
// with a background of its own (as that of kaioreilly.com, over the lines of
// a grid) is drawn by the GPU, without rendering the text over it for each of
// its frames, at the resolution of the screen, by the pixel ratio.
func TestPageCanvasUnderLayer(t *testing.T) {
	b, pg := newScriptPage(t, map[string]string{"/": `<html><body style="margin:0;background:linear-gradient(#0f0,#0f0)">
<canvas id="c" style="position:fixed;inset:0;z-index:0"></canvas>
<div style="position:relative;z-index:1;height:300px"><div style="width:50px;height:50px;background:#00f"></div></div><script>
const c = document.getElementById("c"), x = c.getContext("2d"), r = devicePixelRatio;
c.width = Math.round(200 * r); c.height = Math.round(100 * r); c.style.width = "200px"; c.style.height = "100px";
function draw(s) { x.setTransform(r, 0, 0, r, 0, 0); x.fillStyle = s; x.fillRect(0, 0, 200, 60); }
draw("#ff0");
</script></body></html>`})
	var box *htmlengine.CanvasBox
	var dp float32
	var at image.Point
	img := core.RenderImage(b, func() { settle(pg) }, func() {
		b.AsyncLock()
		pg.WidgetWalkDown(func(cw core.Widget, cwb *core.WidgetBase) bool {
			if cb, ok := cw.(*htmlengine.CanvasBox); ok {
				box = cb
			}
			return tree.Continue
		})
		require.NotNil(t, box)
		assert.True(t, box.StartsLayer())
		dp, at = pg.pxDots(), pg.viewportPos().ToPoint()
		assert.InDelta(t, 200*dp, box.VideoFrame().Rect.Dx(), 1)
		b.AsyncUnlock()
		_, err := pg.scripts.engine.RunString(`draw("#f00")`)
		require.NoError(t, err)
	}, func() {
		assert.Eventually(t, func() bool {
			b.AsyncLock()
			defer b.AsyncUnlock()
			return box.VideoFrame().RGBAAt(5, 5) == color.RGBA{255, 0, 0, 255} && box.Image.Image == nil
		}, 3*time.Second, 10*time.Millisecond)
	})
	px := func(x, y float32) color.RGBA {
		return color.RGBAModel.Convert(img.At(at.X+int(x*dp), at.Y+int(y*dp))).(color.RGBA)
	}
	assert.Equal(t, color.RGBA{0, 0, 255, 255}, px(20, 20), "over the canvas")
	assert.Equal(t, color.RGBA{255, 0, 0, 255}, px(100, 20), "the last frame")
	assert.Equal(t, color.RGBA{0, 255, 0, 255}, px(100, 80), "seen through the canvas")
	assert.Equal(t, color.RGBA{0, 255, 0, 255}, px(300, 20))
}
