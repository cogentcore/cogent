// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package web

import (
	"fmt"
	"image"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"cogentcore.org/core/base/errors"
	"cogentcore.org/core/core"
	"cogentcore.org/core/events"
	"cogentcore.org/core/htmlcore/htmlengine"
	"cogentcore.org/core/math32"
	"cogentcore.org/core/styles"
	"cogentcore.org/core/tree"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/net/html"
)

// TestFrameCaptcha tests a page that a site blocks with a captcha in a
// frame from another origin, as the bot checks of DataDome (as of
// nytimes.com): the script of the page writes the iframe, the page in it
// is shown in its box, and when it is solved (by a click on its button),
// it posts a cookie to the page, which sets it and reloads, and the site
// then serves the page.
func TestFrameCaptcha(t *testing.T) {
	// the cookie is of this run, as cookies are of hosts, not ports
	token := fmt.Sprintf("solved%d", time.Now().UnixNano())
	captcha := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `<html><body><p>slide to solve</p><button id="solve">solve</button>
			<script>
				document.getElementById("solve").addEventListener("click", () => {
					window.parent.postMessage(JSON.stringify({ cookie: "dd=`+token+`; path=/" }), "*");
				});
			</script></body></html>`)
	}))
	defer captcha.Close()
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if c, err := r.Cookie("dd"); err == nil && c.Value == token {
			io.WriteString(w, `<html><body><p>the news</p></body></html>`)
			return
		}
		w.WriteHeader(http.StatusForbidden)
		io.WriteString(w, `<html><body><p id="msg">please wait</p>
			<script>
				window.addEventListener("message", e => {
					if (e.origin !== "`+captcha.URL+`") return;
					document.cookie = JSON.parse(e.data).cookie;
					location.reload();
				});
				const f = document.createElement("div");
				f.innerHTML = '<iframe src="`+captcha.URL+`/c" width="100%" height="200" frameborder="0"></iframe>';
				document.body.appendChild(f);
				f.firstChild.addEventListener("load", () => { document.getElementById("msg").textContent = "frame loaded"; });
			</script></body></html>`)
	}))
	defer site.Close()

	b := core.NewBody()
	b.Styler(func(s *styles.Style) { s.Min.X.Dp(800); s.Min.Y.Dp(600) })
	pg := NewPage(b)
	pg.OpenURL(site.URL+"/", nil)
	core.RenderImage(b, func() { settle(pg) }, func() {
		// the captcha is shown in the frame of the page, which is told that
		// it loaded
		require.True(t, eventually(func() bool {
			txt := pageTexts(b, pg)
			return strings.Contains(txt, "slide to solve") && strings.Contains(txt, "frame loaded")
		}), pageTexts(b, pg))
		b.AsyncLock()
		var fp *Page
		for _, f := range pg.frames {
			fp = f
		}
		b.AsyncUnlock()
		require.NotNil(t, fp)
		assert.Equal(t, captcha.URL+"/c", fp.currentURL())
		require.True(t, eventually(func() bool {
			b.AsyncLock()
			defer b.AsyncUnlock()
			return fp.scripts != nil
		}))
		_, err := fp.scripts.engine.RunString(`document.getElementById("solve").click()`)
		require.NoError(t, err)
		// the page sets the cookie from the captcha, and reloads
		assert.True(t, eventually(func() bool { return strings.Contains(pageTexts(b, pg), "the news") }), pageTexts(b, pg))
		b.AsyncLock()
		assert.Empty(t, pg.frames, "the frame is closed with its page")
		b.AsyncUnlock()
	})
}

// TestFrameMouseEvents tests the events of the mouse in a page in a frame,
// of a zoomed page: the element under the mouse gets pointerdown,
// mousedown, mouseup and click (in that order) at the position of the mouse
// in its box (its clientX and clientY in the coordinates of its bounding
// rect), and the page around the frame sees the iframe hovered, not the
// elements of the other page. The checkbox of reCAPTCHA acts on mousedown
// and mouseup, which were not dispatched, and the zoom was applied twice
// to the positions of the mouse in frames, so that it was hovered to the
// right of it.
func TestFrameMouseEvents(t *testing.T) {
	tempSites(t)
	inner := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `<html><body style="margin: 0"><div style="padding: 10px 0 0 30px"><span id="box" style="display: inline-block; width: 40px; height: 40px"></span></div><p id="out">events</p>
			<script>
				const b = document.getElementById("box"), o = document.getElementById("out");
				for (const ty of ["pointerdown", "mousedown", "mouseup", "click"]) b.addEventListener(ty, e => {
					const r = b.getBoundingClientRect(), in_ = e.clientX > r.left && e.clientX < r.right && e.clientY > r.top && e.clientY < r.bottom;
					o.textContent += " " + ty + (in_ ? ":in" : ":out");
				});
				o.textContent = "ready";
			</script></body></html>`)
	}))
	defer inner.Close()
	outer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `<html><body style="margin: 0"><div style="padding: 80px 0 0 120px"><iframe src="`+inner.URL+`/" width="300" height="150" frameborder="0"></iframe></div><p id="pout">parent</p>
			<script>document.addEventListener("mouseover", e => { document.getElementById("pout").textContent += " over:" + (e.target.id || e.target.localName); });</script></body></html>`)
	}))
	defer outer.Close()
	SetSite(outer.URL+"/", func(ss *SiteSettings) { ss.Zoom = 1.25 })

	b := core.NewBody()
	b.Styler(func(s *styles.Style) { s.Min.X.Dp(800); s.Min.Y.Dp(600) })
	pg := NewPage(b)
	pg.OpenURL(outer.URL+"/", nil)
	core.RenderImage(b, func() {
		settle(pg)
		var box *core.WidgetBase
		require.True(t, eventually(func() bool {
			if !strings.Contains(pageTexts(b, pg), "ready") {
				return false
			}
			b.AsyncLock()
			defer b.AsyncUnlock()
			pg.WidgetWalkDown(func(cw core.Widget, cwb *core.WidgetBase) bool {
				if cwb.Property("id") == "box" && cwb.Geom.TotalBBox.Dx() > 0 {
					box = cwb
				}
				return tree.Continue
			})
			return box != nil
		}))
		b.AsyncLock()
		bb := box.Geom.TotalBBox
		b.AsyncUnlock()
		c := bb.Min.Add(bb.Size().Div(2))
		ev := b.Scene.RenderWindow().SystemWindow.Events()
		ev.MouseMove(c)
		ev.MouseButton(events.MouseDown, events.Left, c, 0)
		ev.MouseButton(events.MouseUp, events.Left, c, 0)
		assert.True(t, eventually(func() bool {
			return strings.Contains(pageTexts(b, pg), "ready pointerdown:in mousedown:in mouseup:in click:in")
		}), pageTexts(b, pg))
		assert.Contains(t, pageTexts(b, pg), "parent over:iframe")
		assert.NotContains(t, pageTexts(b, pg), "over:box")
	})
}

// TestFrameNotNested tests that the page of a frame does not open the
// iframe of the page that it is in again, in a frame of its own: the
// element of the content of the page of a frame (of NodeOf) is that iframe,
// which was opened again in it, in frames in frames (as the challenge of
// reCAPTCHA, which then failed, as it had no name).
func TestFrameNotNested(t *testing.T) {
	inner := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `<html><body><p>in the</p><script>setTimeout(() => document.body.append("frame"), 50)</script></body></html>`)
	}))
	defer inner.Close()
	b := core.NewBody()
	b.Styler(func(s *styles.Style) { s.Min.X.Dp(800); s.Min.Y.Dp(600) })
	pg := NewPage(b)
	pg.Scripts = true
	pg.Context.GetURL = func(u string) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Status: "200 OK", Request: &http.Request{URL: errors.Log1(url.Parse(u))},
			Body: io.NopCloser(strings.NewReader(`<html><body><iframe name="f" src="` + inner.URL + `/f"></iframe></body></html>`))}, nil
	}
	pg.OpenURL("https://example.com/", nil)
	core.RenderImage(b, func() { settle(pg) }, func() {
		require.True(t, eventually(func() bool { return strings.Contains(pageTexts(b, pg), "frame") }), pageTexts(b, pg))
		time.Sleep(300 * time.Millisecond) // (for a frame in the frame, if any)
		b.AsyncLock()
		defer b.AsyncUnlock()
		require.Len(t, pg.frames, 1)
		for _, fp := range pg.frames {
			assert.Empty(t, fp.frames, "the page of the frame has no frames")
		}
	})
}

// TestFrameViewportScrollbar tests that the viewport of the page of a frame
// whose content is higher than it (which has a scrollbar) is as wide as the
// frame, as in browsers (whose innerWidth includes the scrollbar), so that
// scrolling it fires no resize event (on which reCAPTCHA served the images
// of its challenge again, each time that its frame was scrolled).
func TestFrameViewportScrollbar(t *testing.T) {
	inner := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `<html><body style="margin: 0"><div style="height: 2000px">tall</div><script>
			window.resizes = 0;
			window.addEventListener("resize", () => resizes++);
			window.widths = [innerWidth];
			</script></body></html>`)
	}))
	defer inner.Close()
	b := core.NewBody()
	b.Styler(func(s *styles.Style) { s.Min.X.Dp(800); s.Min.Y.Dp(600) })
	pg := NewPage(b)
	pg.Scripts = true
	pg.Context.GetURL = func(u string) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Status: "200 OK", Request: &http.Request{URL: errors.Log1(url.Parse(u))},
			Body: io.NopCloser(strings.NewReader(`<html><body><iframe src="` + inner.URL + `/f" width="300" height="100" frameborder="0"></iframe></body></html>`))}, nil
	}
	pg.OpenURL("https://example.com/", nil)
	core.RenderImage(b, func() { settle(pg) }, func() {
		require.True(t, eventually(func() bool { return strings.Contains(pageTexts(b, pg), "tall") }), pageTexts(b, pg))
		time.Sleep(300 * time.Millisecond)
		var fp *Page
		b.AsyncLock()
		for _, f := range pg.frames {
			fp = f
		}
		b.AsyncUnlock()
		require.NotNil(t, fp)
		require.True(t, eventually(func() bool { b.AsyncLock(); defer b.AsyncUnlock(); return fp.scripts != nil }))
		b.AsyncLock()
		assert.InDelta(t, 300, fp.viewportWidth(), 1, "the width of the frame, with its scrollbar")
		// scrolling the frame
		fp.Geom.Scroll.Y = -500
		fp.ScrollUpdateFromGeom(math32.Y)
		fp.NeedsLayout()
		b.AsyncUnlock()
	}, func() {
		time.Sleep(300 * time.Millisecond)
		var fp *Page
		b.AsyncLock()
		for _, f := range pg.frames {
			fp = f
		}
		b.AsyncUnlock()
		fp.scripts.engine.Wait()
		v, err := fp.scripts.engine.RunString(`resizes + " " + innerWidth`)
		require.NoError(t, err)
		assert.Equal(t, "0 300", v, "no resize events, and innerWidth is that of the frame")
	})
}

// TestFrameScrollingNo tests that a frame with scrolling="no" does not
// scroll, and that another does.
func TestFrameScrollingNo(t *testing.T) {
	inner := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `<html><body style="margin: 0"><div style="height: 200px">tall</div></body></html>`)
	}))
	defer inner.Close()
	b := core.NewBody()
	b.Styler(func(s *styles.Style) { s.Min.X.Dp(800); s.Min.Y.Dp(600) })
	pg := NewPage(b)
	pg.Scripts = true
	pg.Context.GetURL = func(u string) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Status: "200 OK", Request: &http.Request{URL: errors.Log1(url.Parse(u))},
			Body: io.NopCloser(strings.NewReader(`<html><body><iframe id="a" src="` + inner.URL + `/a" width="300" height="100" frameborder="0"></iframe>` +
				`<iframe id="b" src="` + inner.URL + `/b" width="300" height="100" frameborder="0" scrolling="no"></iframe></body></html>`))}, nil
	}
	pg.OpenURL("https://example.com/", nil)
	core.RenderImage(b, func() { settle(pg) }, func() {
		require.True(t, eventually(func() bool { return strings.Count(pageTexts(b, pg), "tall") == 2 }), pageTexts(b, pg))
		time.Sleep(300 * time.Millisecond)
	}, func() {
		b.AsyncLock()
		defer b.AsyncUnlock()
		require.Len(t, pg.frames, 2)
		for n, fp := range pg.frames {
			if htmlengine.GetAttr(n, "id") == "a" {
				assert.True(t, fp.HasScroll[math32.Y], "the frame scrolls")
			} else {
				assert.False(t, fp.HasScroll[math32.Y], "scrolling=no")
			}
		}
	})
}

// TestFrameFormTarget tests that a form whose target is the name of an
// iframe opens its page in the frame (with its POST request), not in the
// page itself, as Google opens its account menu in a frame, which opened
// in place of the page.
func TestFrameFormTarget(t *testing.T) {
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/menu":
			r.ParseForm()
			io.WriteString(w, `<html><body><p>menu of `+r.Method+` `+r.PostForm.Get("dpi")+`</p></body></html>`)
		case "/blank":
			io.WriteString(w, `<html><body></body></html>`)
		default:
			io.WriteString(w, `<html><body><p>the page</p>
				<script>
					// the iframe is inserted, and the form submitted to it at
					// once, before it has a page (as Google does)
					const f = document.createElement("iframe");
					f.name = "account"; f.style.visibility = "hidden"; f.width = 300; f.height = 100;
					f.src = "about:blank";
					document.body.appendChild(f);
					const form = document.createElement("form");
					form.method = "POST"; form.target = "account"; form.action = "/menu"; form.style.display = "none";
					const i = document.createElement("input");
					i.type = "hidden"; i.name = "dpi"; i.value = "42";
					form.appendChild(i);
					document.body.appendChild(form);
					form.submit();
					document.body.removeChild(form);
				</script></body></html>`)
		}
	}))
	defer site.Close()

	b := core.NewBody()
	b.Styler(func(s *styles.Style) { s.Min.X.Dp(800); s.Min.Y.Dp(600) })
	pg := NewPage(b)
	pg.OpenURL(site.URL+"/", nil)
	core.RenderImage(b, func() { settle(pg) }, func() {
		require.True(t, eventually(func() bool {
			return strings.Contains(pageTexts(b, pg), "menu of POST 42")
		}), pageTexts(b, pg))
		assert.Contains(t, pageTexts(b, pg), "the page", "the page itself stays")
		b.AsyncLock()
		assert.Equal(t, site.URL+"/", pg.currentURL())
		b.AsyncUnlock()
	})
}

// TestFrameLinkTarget tests that a link of a page in a frame with the
// target _top opens its page in the top page, not in the frame (as the
// links of the account menu of Google), and one of _blank in a new tab.
func TestFrameLinkTarget(t *testing.T) {
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/menu":
			io.WriteString(w, `<html><body><a id="top" href="/account" target="_top">account</a><a id="new" href="/other" target="_blank">other</a><script>1</script></body></html>`)
		case "/account":
			io.WriteString(w, `<html><body><p>my account</p></body></html>`)
		default:
			io.WriteString(w, `<html><body><p>the page</p><iframe name="menu" src="/menu" width="300" height="100"></iframe></body></html>`)
		}
	}))
	defer site.Close()

	b := core.NewBody()
	b.Styler(func(s *styles.Style) { s.Min.X.Dp(800); s.Min.Y.Dp(600) })
	pg := NewPage(b)
	var tabs []string
	pg.OpenNewTab = func(u string) { tabs = append(tabs, u) }
	pg.OpenURL(site.URL+"/", nil)
	core.RenderImage(b, func() { settle(pg) }, func() {
		var fp *Page
		require.True(t, eventually(func() bool {
			b.AsyncLock()
			defer b.AsyncUnlock()
			for _, f := range pg.frames {
				fp = f
			}
			return fp != nil && fp.scripts != nil
		}))
		link := func(id string) *html.Node {
			var found *html.Node
			var walk func(n *html.Node)
			walk = func(n *html.Node) {
				if htmlengine.GetAttr(n, "id") == id {
					found = n
				}
				for k := n.FirstChild; k != nil; k = k.NextSibling {
					walk(k)
				}
			}
			walk(fp.scripts.doc)
			return found
		}
		b.AsyncLock()
		fp.scripts.openLink(link("new"), "/other", nil)
		fp.scripts.openLink(link("top"), "/account", nil)
		b.AsyncUnlock()
		require.True(t, eventually(func() bool { return strings.Contains(pageTexts(b, pg), "my account") }), pageTexts(b, pg))
		b.AsyncLock()
		assert.Equal(t, site.URL+"/account", pg.currentURL(), "in the top page")
		assert.Equal(t, []string{site.URL + "/other"}, tabs)
		b.AsyncUnlock()
	})
}

// TestFrameTargets tests the pages that the targets of links and forms
// are: the page itself, its parent and top pages, and the frames of
// iframes by their names, in which a link of the top page opens.
func TestFrameTargets(t *testing.T) {
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/menu":
			io.WriteString(w, `<html><body><p>menu</p><iframe name="inner" src="/inner" width="100" height="50"></iframe><script>1</script></body></html>`)
		case "/inner":
			io.WriteString(w, `<html><body><p>inner</p><script>1</script></body></html>`)
		case "/next":
			io.WriteString(w, `<html><body><p>next in the frame</p><script>1</script></body></html>`)
		default:
			io.WriteString(w, `<html><body><a id="l" href="/next" target="menu">next</a><iframe name="menu" src="/menu" width="300" height="200"></iframe><script>1</script></body></html>`)
		}
	}))
	defer site.Close()

	b := core.NewBody()
	b.Styler(func(s *styles.Style) { s.Min.X.Dp(800); s.Min.Y.Dp(600) })
	pg := NewPage(b)
	pg.OpenURL(site.URL+"/", nil)
	core.RenderImage(b, func() { settle(pg) }, func() {
		var menu, inner *Page
		require.True(t, eventually(func() bool {
			b.AsyncLock()
			defer b.AsyncUnlock()
			menu = pg.namedFrame("menu")
			inner = pg.namedFrame("inner")
			return menu != nil && inner != nil && menu.scripts != nil
		}), "the frames")
		b.AsyncLock()
		assert.Equal(t, pg, pg.targetPage(""))
		assert.Equal(t, pg, pg.targetPage("_parent"), "no parent")
		assert.Nil(t, pg.targetPage("_blank"))
		assert.Equal(t, menu, pg.targetPage("menu"))
		assert.Equal(t, inner, menu.targetPage("inner"), "nested")
		assert.Equal(t, pg, menu.targetPage("_parent"))
		assert.Equal(t, menu, inner.targetPage("_parent"))
		assert.Equal(t, pg, inner.targetPage("_top"))
		assert.Equal(t, inner, inner.targetPage("unknown"), "itself")
		assert.Nil(t, pg.namedFrame("none"))
		var l *html.Node
		for n := range pg.scripts.doc.Descendants() {
			if htmlengine.GetAttr(n, "id") == "l" {
				l = n
			}
		}
		require.NotNil(t, l)
		pg.scripts.openLink(l, "/next", nil)
		b.AsyncUnlock()
		require.True(t, eventually(func() bool { return strings.Contains(pageTexts(b, pg), "next in the frame") }), pageTexts(b, pg))
		b.AsyncLock()
		assert.Equal(t, site.URL+"/", pg.currentURL(), "the top page stays")
		b.AsyncUnlock()
	})
}

// TestLinkBoxTarget tests that a click on a box in a link, which gets the
// click as it has a listener, opens the page of the link in the frame of its
// target, also when the scripts of the page have stopped (the examples of
// threejs.org opened in place of the page with their list).
func TestLinkBoxTarget(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		switch r.URL.Path {
		case "/":
			io.WriteString(w, `<html><body><a href="/one" target="viewer"><div id="one" style="width: 200px; height: 60px">first</div></a>
<a href="/two" target="viewer"><div id="two" style="width: 200px; height: 60px">second</div></a>
<iframe name="viewer" width="300" height="200"></iframe>
<script>for (const id of ["one", "two"]) document.getElementById(id).addEventListener("click", () => {})</script></body></html>`)
		default:
			io.WriteString(w, `<html><body><p>page `+r.URL.Path+`</p></body></html>`)
		}
	}))
	defer srv.Close()
	b := core.NewBody()
	b.Styler(func(s *styles.Style) { s.Min.X.Dp(800); s.Min.Y.Dp(600) })
	pg := NewPage(b)
	pg.OpenURL(srv.URL+"/", nil)
	core.RenderImage(b, func() {
		settle(pg)
		click := func(id string) {
			var box *core.WidgetBase
			require.True(t, eventually(func() bool {
				b.AsyncLock()
				defer b.AsyncUnlock()
				pg.WidgetWalkDown(func(cw core.Widget, cwb *core.WidgetBase) bool {
					if cwb.Property("id") == id && cwb.Geom.TotalBBox.Dx() > 0 {
						box = cwb
					}
					return tree.Continue
				})
				return box != nil
			}))
			b.AsyncLock()
			c := box.Geom.TotalBBox.Max.Sub(image.Pt(10, 10)) // (not its text)
			b.AsyncUnlock()
			ev := b.Scene.RenderWindow().SystemWindow.Events()
			ev.MouseMove(c)
			ev.MouseButton(events.MouseDown, events.Left, c, 0)
			ev.MouseButton(events.MouseUp, events.Left, c, 0)
			assert.True(t, eventually(func() bool { return strings.Contains(pageTexts(b, pg), "page /"+id) }), pageTexts(b, pg))
			assert.Contains(t, pageTexts(b, pg), "first") // the page with the links is still shown
		}
		click("one")
		pg.scripts.engine.Close()
		click("two")
	})
}
