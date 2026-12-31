// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package web

import (
	"runtime"
	"strings"
	"testing"
	"weak"

	"cogentcore.org/cogent/web/script"
	"cogentcore.org/core/core"
	"github.com/stretchr/testify/assert"
)

// TestClosedTabStops tests that closing a tab stops the scripts of its
// page, which kept running, with all of the page in memory.
func TestClosedTabStops(t *testing.T) {
	b := core.NewBody()
	br := NewBrowser(b)
	br.NewTab("")
	core.RenderImage(b, func() {
		// (in a function, so that no variable of the test holds the page)
		open := func() weak.Pointer[script.Engine] {
			b.AsyncLock()
			pg := br.NewTab("")
			pg.Context.GetURL = getPages(map[string]string{
				"/": `<html><body><p id="n">0</p><script>setInterval(() => { document.getElementById("n").textContent++ }, 5)</script></body></html>`,
			})
			pg.OpenURL("https://example.com/", nil)
			b.AsyncUnlock()
			settle(pg)
			b.AsyncLock()
			defer b.AsyncUnlock()
			if !assert.NotNil(t, pg.scripts) {
				return weak.Pointer[script.Engine]{}
			}
			assert.False(t, pg.scripts.engine.Closed())
			return weak.Make(pg.scripts.engine)
		}
		w := open()
		b.AsyncLock()
		br.Tabs.DeleteTabIndex(1)
		if e := w.Value(); e != nil {
			assert.True(t, e.Closed(), "the scripts of the closed tab")
		}
		b.AsyncUnlock()
		assert.True(t, eventually(func() bool {
			runtime.GC()
			return w.Value() == nil
		}), "the page of the closed tab is still in memory")
	})
}

// TestGPUPageReleased tests that a page with a WebGL context, or a WebGPU
// device, is released from memory when another page is opened in its place
// (each was kept, by the callback of its device).
func TestGPUPageReleased(t *testing.T) {
	for name, src := range map[string]string{
		"webgl": `const gl = document.getElementById("c").getContext("webgl2");
			if (gl) { gl.clearColor(1, 0, 0, 1); gl.clear(gl.COLOR_BUFFER_BIT); gl.bindBuffer(gl.ARRAY_BUFFER, gl.createBuffer()); }
			document.getElementById("n").textContent = gl ? "made" : "none"`,
		"webgpu": `navigator.gpu.requestAdapter().then(a => a ? a.requestDevice() : null).then(d => {
			window.device = d; document.getElementById("n").textContent = d ? "made" : "none" })`,
	} {
		t.Run(name, func(t *testing.T) {
			b := core.NewBody()
			pg := NewPage(b)
			pg.Context.GetURL = getPages(map[string]string{
				"/":     `<html><body><p id="n">0</p><canvas id="c" width="20" height="20"></canvas><script>` + src + `</script></body></html>`,
				"/next": `<html><body><p>next</p></body></html>`,
			})
			pg.OpenURL("https://example.com/", nil)
			core.RenderImage(b, func() {
				made := func() (w weak.Pointer[script.Engine], ok bool) {
					settle(pg)
					eventually(func() bool {
						txt := pageTexts(b, pg)
						ok = strings.Contains(txt, "made")
						return ok || strings.Contains(txt, "none")
					})
					b.AsyncLock()
					defer b.AsyncUnlock()
					return weak.Make(pg.scripts.engine), ok
				}
				w, ok := made()
				if !ok {
					t.Skip("no GPU")
				}
				b.AsyncLock()
				pg.OpenURL("https://example.com/next", nil)
				b.AsyncUnlock()
				settle(pg)
				assert.True(t, eventually(func() bool {
					runtime.GC()
					return w.Value() == nil
				}), "the page is still in memory")
			})
		})
	}
}
