// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package web

import (
	"image"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"cogentcore.org/core/core"
	"cogentcore.org/core/events"
	"cogentcore.org/core/math32"
	"github.com/stretchr/testify/assert"
)

// inputPage tests the given page with the given function, which gets
// functions for the events of the mouse at a position in CSS px, and for
// comparing the log of its scripts, which it clears.
func inputPage(t *testing.T, src string, test func(pg *Page, at func(x, y float32) image.Point, ev *events.Source, logged func(want string))) {
	b, pg := newScriptPage(t, map[string]string{"/": `<html><body style="margin:0"><script>
const log = [], $ = id => document.getElementById(id);
const add = (t, type, prevent, opts) => t.addEventListener(type, e => { log.push([type, e.deltaY || e.button, e.buttons, e.target.id].join(":")); if (prevent) e.preventDefault(); }, opts);
</script>` + src + `</body></html>`})
	core.RenderImage(b, func() { settle(pg) }, func() {
		at := func(x, y float32) image.Point {
			b.AsyncLock()
			defer b.AsyncUnlock()
			return pg.viewportPos().Add(math32.Vec2(x, y).MulScalar(pg.pxDots())).ToPoint()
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
		test(pg, at, b.Scene.RenderWindow().SystemWindow.Events(), logged)
	})
}

// scrolledTo returns whether the page gets to be scrolled down, or not
// within a while.
func scrolledTo(pg *Page, down bool) bool {
	is := func() bool {
		pg.AsyncLock()
		defer pg.AsyncUnlock()
		_, y, _, _ := pg.scripts.scroll()
		return y > 0
	}
	if down {
		return eventually(is)
	}
	time.Sleep(3 * wheelWait)
	return !is()
}

const tallPage = `<div id="a" style="height:200px"></div><div id="b" style="height:4000px"></div>`

// TestWheelPrevented tests that an element whose script prevents the default
// of wheel events gets all of the scrolling over it, and the page does not
// scroll, but does elsewhere.
func TestWheelPrevented(t *testing.T) {
	inputPage(t, tallPage+`<script>add($("a"), "wheel", true)</script>`, func(pg *Page, at func(x, y float32) image.Point, ev *events.Source, logged func(want string)) {
		dp := pg.pxDots()
		ev.MouseMove(at(20, 20))
		ev.Scroll(at(20, 20), math32.Vec2(0, 30*dp), 0)
		logged("wheel:30:0:a")
		ev.Scroll(at(20, 20), math32.Vec2(0, 40*dp), 0)
		logged("wheel:40:0:a")
		assert.True(t, scrolledTo(pg, false))
		time.Sleep(2 * wheelGap)
		ev.MouseMove(at(20, 300))
		ev.Scroll(at(20, 300), math32.Vec2(0, 50*dp), 0)
		assert.True(t, scrolledTo(pg, true))
	})
}

// TestWheelBusy tests that the page scrolls when its scripts are too busy to
// say whether they prevent it.
func TestWheelBusy(t *testing.T) {
	inputPage(t, tallPage+`<script>add($("b"), "wheel", false)</script>`, func(pg *Page, at func(x, y float32) image.Point, ev *events.Source, logged func(want string)) {
		var done atomic.Bool
		release := make(chan struct{})
		pg.scripts.engine.Post(func() { <-release; done.Store(true) })
		ev.MouseMove(at(20, 300))
		ev.Scroll(at(20, 300), math32.Vec2(0, 50*pg.pxDots()), 0)
		assert.True(t, eventually(func() bool { return pg.scrolled.Load() != nil && pg.scrolled.Load().pos.Y > 0 }))
		assert.False(t, done.Load())
		close(release)
		logged("wheel:50:0:b")
	})
}

// TestWheelPassive tests that a listener of the window does not prevent the
// page from scrolling, as it is passive by default, but one that is not can.
func TestWheelPassive(t *testing.T) {
	scroll := func(pg *Page, at func(x, y float32) image.Point, ev *events.Source, logged func(want string)) {
		ev.MouseMove(at(20, 300))
		ev.Scroll(at(20, 300), math32.Vec2(0, 50*pg.pxDots()), 0)
		logged("wheel:50:0:b")
	}
	inputPage(t, tallPage+`<script>add(window, "wheel", true)</script>`, func(pg *Page, at func(x, y float32) image.Point, ev *events.Source, logged func(want string)) {
		scroll(pg, at, ev, logged)
		assert.True(t, scrolledTo(pg, true))
		assert.False(t, pg.scripts.engine.WheelBlocks())
	})
	inputPage(t, tallPage+`<script>add(window, "wheel", true, {passive: false})</script>`, func(pg *Page, at func(x, y float32) image.Point, ev *events.Source, logged func(want string)) {
		scroll(pg, at, ev, logged)
		assert.True(t, scrolledTo(pg, false))
	})
}

// TestContextMenu tests that the scripts get right clicks as such, and that
// the app only shows its context menu if they do not prevent it.
func TestContextMenu(t *testing.T) {
	const page = `<canvas id="a" width="200" height="100" style="display:block"></canvas><p id="b">Some text</p>
<div id="c" oncontextmenu="log.push('c'); return false" style="width:200px;height:100px;background:red"></div>`
	run := func(script string, test func(click func(x, y float32), menus func(n int32), logged func(want string))) {
		inputPage(t, page+script, func(pg *Page, at func(x, y float32) image.Point, ev *events.Source, logged func(want string)) {
			var n atomic.Int32
			pg.AsyncLock()
			pg.Scene.AddContextMenu(func(m *core.Scene, pos image.Point) { n.Add(1) })
			pg.AsyncUnlock()
			click := func(x, y float32) {
				ev.MouseMove(at(x, y))
				ev.MouseButton(events.MouseDown, events.Right, at(x, y), 0)
				ev.MouseButton(events.MouseUp, events.Right, at(x, y), 0)
			}
			test(click, func(want int32) {
				t.Helper()
				if want > 0 {
					eventually(func() bool { return n.Load() > 0 })
				} else {
					time.Sleep(200 * time.Millisecond)
				}
				assert.Equal(t, want, n.Load())
			}, logged)
		})
	}
	listen := `<script>for (const k of ["mousedown", "mouseup", "click"]) add(window, k); add(window, "contextmenu", %)</script>`
	run(strings.Replace(listen, "%", "true", 1), func(click func(x, y float32), menus func(n int32), logged func(want string)) {
		click(20, 20)
		logged("mousedown:2:2:a mouseup:2:0:a contextmenu:2:0:a")
		click(30, 125)
		logged("mousedown:2:2:b mouseup:2:0:b contextmenu:2:0:b")
		menus(0)
	})
	run(strings.Replace(listen, "%", "false", 1), func(click func(x, y float32), menus func(n int32), logged func(want string)) {
		click(20, 20)
		logged("mousedown:2:2:a mouseup:2:0:a contextmenu:2:0:a")
		menus(1)
	})
	run("", func(click func(x, y float32), menus func(n int32), logged func(want string)) {
		click(20, 200)
		logged("c")
		menus(0)
		click(20, 20)
		menus(1)
	})
}
