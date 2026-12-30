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

	"cogentcore.org/core/core"
	"cogentcore.org/core/htmlcore/htmlengine"
	"cogentcore.org/core/styles"
	"cogentcore.org/core/tree"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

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
