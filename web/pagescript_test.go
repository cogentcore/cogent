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
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"cogentcore.org/core/styles/units"

	"cogentcore.org/core/colors"
	"cogentcore.org/core/core"
	"cogentcore.org/core/events"
	"cogentcore.org/core/events/key"
	"cogentcore.org/core/htmlcore/htmlengine"
	"cogentcore.org/core/math32"
	"cogentcore.org/core/styles"
	"cogentcore.org/core/styles/states"
	"cogentcore.org/core/tree"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// newScriptPage returns a body with a page that serves the given pages
// and resources by path (of https://example.com/), opening "/".
func newScriptPage(t *testing.T, pages map[string]string) (*core.Body, *Page) {
	return newScriptPageWith(t, pages, nil)
}

// newScriptPageWith returns a body with a page as [newScriptPage] does,
// calling setup (if not nil) on the page before it opens.
func newScriptPageWith(t *testing.T, pages map[string]string, setup func(pg *Page)) (*core.Body, *Page) {
	b := core.NewBody()
	b.Styler(func(s *styles.Style) { s.Min.X.Dp(800); s.Min.Y.Dp(600) })
	pg := NewPage(b)
	if setup != nil {
		setup(pg)
	}
	pg.Context.GetURL = getPages(pages)

	pg.OpenURL("https://example.com/", nil)
	return b, pg
}

// getPages returns a function that gets the given pages, by their paths.
func getPages(pages map[string]string) func(u string) (*http.Response, error) {
	return func(u string) (*http.Response, error) {
		pu, _ := url.Parse(u)
		body, ok := pages[pu.Path]
		if !ok {
			return &http.Response{StatusCode: 404, Status: "404 Not Found", Request: &http.Request{URL: pu}, Body: io.NopCloser(strings.NewReader(""))}, nil
		}
		return &http.Response{StatusCode: 200, Status: "200 OK", Request: &http.Request{URL: pu}, Body: io.NopCloser(strings.NewReader(body))}, nil
	}
}

// pageTexts returns the texts of the widgets of the page.
func pageTexts(b *core.Body, pg *Page) string {
	b.AsyncLock()
	defer b.AsyncUnlock()
	var ts []string
	pg.WalkDown(func(n tree.Node) bool {
		if tx, ok := n.(*core.Text); ok {
			ts = append(ts, tx.Text)
		}
		return tree.Continue
	})
	return strings.Join(ts, "|")
}

// settle waits for the page to open and its scripts to be idle.
func settle(pg *Page) {
	pg.wait()
	if ps := pg.scripts; ps != nil {
		ps.engine.Wait()
	}
}

// eventually returns whether the given condition becomes true soon.
func eventually(cond func() bool) bool {
	for range 200 {
		if cond() {
			return true
		}
		time.Sleep(10 * time.Millisecond)
	}
	return false
}

// TestScriptsBuildPage tests a page whose content is made by its script,
// and that it is updated by a timer and by a list that it fetches.
func TestScriptsBuildPage(t *testing.T) {
	b, pg := newScriptPage(t, map[string]string{
		"/": `<html><body><div id="app"></div><p id="later">waiting</p><ul id="list"></ul>
			<noscript><p>Please enable JavaScript</p></noscript>
			<script>
				const h = document.createElement("h1");
				h.textContent = "Made by a script";
				document.getElementById("app").appendChild(h);
				setTimeout(() => { document.getElementById("later").textContent = "timer fired"; }, 30);
				fetch("/items.json").then(r => r.json()).then(items => {
					document.getElementById("list").innerHTML = items.map(i => "<li>" + i + "</li>").join("");
				});
			</script></body></html>`,
		"/items.json": `["first item", "second item"]`,
	})
	var texts string
	core.RenderImage(b, func() { settle(pg) }, func() {
		assert.True(t, eventually(func() bool {
			texts = pageTexts(b, pg)
			return strings.Contains(texts, "timer fired") && strings.Contains(texts, "second item")
		}), "the page is updated: %s", texts)
	})
	assert.Contains(t, texts, "Made by a script")
	assert.Contains(t, texts, "first item")
	assert.NotContains(t, texts, "Please enable JavaScript", "noscript is not shown")
}

// TestScriptsClick tests that clicking an element with a click handler
// runs it, and that the page shows what it changes.
func TestScriptsClick(t *testing.T) {
	b, pg := newScriptPage(t, map[string]string{
		"/": `<html><body>
			<button id="b" onclick="this.textContent = 'Clicked ' + (++window.n) + ' times'">Click me</button>
			<div id="d">Div</div>
			<script>
				window.n = 0;
				document.getElementById("d").addEventListener("click", e => { e.target.textContent = "Div clicked"; });
			</script></body></html>`,
	})
	// clickNode sends a click to the widget of the element of the given id
	clickNode := func(id string) {
		b.AsyncLock()
		var target core.Widget
		pg.WidgetWalkDown(func(cw core.Widget, cwb *core.WidgetBase) bool {
			if cwb.Property("id") == id && target == nil {
				target = cw
			}
			return tree.Continue
		})
		if assert.NotNil(t, target, id) {
			target.AsWidget().Send(events.Click) // as the event loop does, with the lock held
		}
		b.AsyncUnlock()
	}
	core.RenderImage(b, func() { settle(pg) }, func() {
		clickNode("b")
		clickNode("b")
		clickNode("d")
	}, func() {
		assert.True(t, eventually(func() bool {
			s := pageTexts(b, pg)
			return strings.Contains(s, "Clicked 2 times") && strings.Contains(s, "Div clicked")
		}), pageTexts(b, pg))
	})
}

// TestScriptsLinks tests that a link whose click a script prevents does
// not open its page, and that one that it does not prevent does.
func TestScriptsLinks(t *testing.T) {
	b, pg := newScriptPage(t, map[string]string{
		"/": `<html><body><p><a id="stay" href="/other">Stay</a> <a id="go" href="/other">Go</a></p>
			<script>
				document.getElementById("stay").addEventListener("click", e => { e.preventDefault(); e.target.textContent = "Stayed"; });
			</script></body></html>`,
		"/other": `<html><body><p>The other page</p></body></html>`,
	})
	core.RenderImage(b, func() { settle(pg) }, func() {
		b.AsyncLock()
		pg.scripts.openURL("https://example.com/other", nil) // the first link
		b.AsyncUnlock()
	}, func() {
		settle(pg)
		assert.True(t, eventually(func() bool { return strings.Contains(pageTexts(b, pg), "Stayed") }))
		assert.Equal(t, 1, len(pg.History), "the page is not opened")
		// a script navigates to the other page
		pg.scripts.engine.Eval(`location.href = "/other"`)
	}, func() {
		assert.True(t, eventually(func() bool { return strings.Contains(pageTexts(b, pg), "The other page") }), pageTexts(b, pg))
	})
	assert.Equal(t, "https://example.com/other", pg.currentURL())
}

// TestScriptsLayout tests that scripts get the sizes of the boxes of the
// elements of the page as it is laid out.
func TestScriptsLayout(t *testing.T) {
	b, pg := newScriptPage(t, map[string]string{
		"/": `<html><body style="margin: 0"><div id="box" style="width: 300px; height: 50px">box</div></body></html>`,
	})
	core.RenderImage(b, func() { settle(pg) }, func() {
		v, err := pg.scripts.engine.RunString(`const r = document.getElementById("box").getBoundingClientRect(); [Math.round(r.width), Math.round(r.height), innerWidth > 0, document.documentElement.clientWidth === innerWidth].join(",")`)
		assert.NoError(t, err)
		assert.Equal(t, "300,50,true,true", v, "the client width of the root element is that of the viewport")
	})
}

// TestScriptsComputedStyle tests that the computed styles of scripts have
// the values of the style sheets of the page (as the text-align that
// github.com copies to the lines of its heading), as browsers report them.
func TestScriptsComputedStyle(t *testing.T) {
	b, pg := newScriptPage(t, map[string]string{
		"/": `<html><head><style>:root{--accent: #0f0} h1{text-align:center;color:#0000ff;font-size:32px} .faded{color:rgba(255,0,0,0.5)}</style></head>` +
			`<body><h1 id="h">Heading <span id="s">x</span></h1><p id="p" class="faded">p</p></body></html>`,
	})
	core.RenderImage(b, func() { settle(pg) }, func() {
		v, err := pg.scripts.engine.RunString(`const h = getComputedStyle(document.getElementById("h")), s = getComputedStyle(document.getElementById("s")), p = getComputedStyle(document.getElementById("p"));
			[h.textAlign, h.color, s.textAlign, s.color, h.fontSize, s.getPropertyValue("--accent"), p.color, p.textAlign, p.backgroundColor].join(";")`)
		assert.NoError(t, err)
		assert.Equal(t, "center;rgb(0, 0, 255);center;rgb(0, 0, 255);32px;#0f0;rgba(255, 0, 0, 0.5);;", v)
	})
}

// TestScriptsOff tests that the scripts of pages do not run when the
// scripts are turned off, and that noscript content is then shown.
func TestScriptsOff(t *testing.T) {
	b := core.NewBody()
	pg := NewPage(b)
	pg.Scripts = false
	pg.Context.GetURL = func(u string) (*http.Response, error) {
		pu, _ := url.Parse(u)
		return &http.Response{StatusCode: 200, Status: "200 OK", Request: &http.Request{URL: pu}, Body: io.NopCloser(strings.NewReader(
			`<html><body><p id="p">static</p><noscript><p>No scripts here</p></noscript><script>document.getElementById("p").textContent = "changed";</script></body></html>`))}, nil
	}
	pg.OpenURL("https://example.com/", nil)
	core.RenderImage(b, func() { settle(pg) }, func() {
		s := pageTexts(b, pg)
		assert.Contains(t, s, "static")
		assert.NotContains(t, s, "changed")
		assert.Contains(t, s, "No scripts here")
		assert.Nil(t, pg.scripts)
	})
}

// TestScriptsForms tests that the scripts get the submit event of a form
// with a submit listener, which can prevent it (as to send it themselves),
// and that a form without listeners is submitted as in HTML.
func TestScriptsForms(t *testing.T) {
	b, pg := newScriptPage(t, map[string]string{
		"/": `<html><body>
			<form id="js" action="/search"><input name="q" value="first"><button id="go">Go</button></form>
			<p id="out">none</p>
			<form id="plain" action="/search"><input name="q" value="second"><button id="plaingo">Search</button></form>
			<script>
				const f = document.getElementById("js");
				f.addEventListener("submit", e => {
					e.preventDefault();
					document.getElementById("out").textContent = "submitted " + new FormData(f).get("q");
				});
			</script></body></html>`,
		"/search": `<html><body><p>Results</p></body></html>`,
	})
	clickID := func(id string) {
		b.AsyncLock()
		defer b.AsyncUnlock()
		var target core.Widget
		pg.WidgetWalkDown(func(cw core.Widget, cwb *core.WidgetBase) bool {
			if cwb.Property("id") == id && target == nil {
				target = cw
			}
			return tree.Continue
		})
		if assert.NotNil(t, target, id) {
			target.AsWidget().Send(events.Click)
		}
	}
	core.RenderImage(b, func() { settle(pg) }, func() {
		clickID("go")
	}, func() {
		assert.True(t, eventually(func() bool { return strings.Contains(pageTexts(b, pg), "submitted first") }), pageTexts(b, pg))
		assert.Equal(t, 1, len(pg.History), "the form with a listener is not submitted")
		clickID("plaingo")
	}, func() {
		assert.True(t, eventually(func() bool { return strings.Contains(pageTexts(b, pg), "Results") }), pageTexts(b, pg))
	})
	assert.Equal(t, "https://example.com/search?q=second", pg.currentURL())
}

// TestScriptsTyping tests that typing in a field whose input listener
// changes the page (as a search as you type) keeps what is typed in the
// field, and its focus, when the page is rendered again.
func TestScriptsTyping(t *testing.T) {
	b, pg := newScriptPage(t, map[string]string{
		"/": `<html><body><input id="q" value=""><p id="out">nothing</p>
			<script>
				document.getElementById("q").addEventListener("input", e => {
					document.getElementById("out").textContent = "typed " + e.target.value;
				});
			</script></body></html>`,
	})
	field := func() *core.TextField {
		var tf *core.TextField
		pg.WidgetWalkDown(func(cw core.Widget, cwb *core.WidgetBase) bool {
			if x, ok := cw.(*core.TextField); ok && tf == nil {
				tf = x
			}
			return tree.Continue
		})
		return tf
	}
	var first *core.TextField
	core.RenderImage(b, func() { settle(pg) }, func() {
		b.AsyncLock()
		first = field()
		if assert.NotNil(t, first) {
			first.SetFocus()
			first.SetText("abc")
			first.Send(events.Input)
		}
		b.AsyncUnlock()
	}, func() {
		assert.True(t, eventually(func() bool { return strings.Contains(pageTexts(b, pg), "typed abc") }), pageTexts(b, pg))
		b.AsyncLock()
		defer b.AsyncUnlock()
		tf := field()
		if assert.NotNil(t, tf) {
			assert.Same(t, first, tf, "the field is kept, as only the output is read again")
			assert.Equal(t, "abc", tf.Text(), "the field keeps what was typed")
			assert.True(t, tf.StateIs(states.Focused), "the field keeps the focus")
		}
	})
}

// TestScriptsPost tests a form with the POST method that a script fills in
// and submits (as the challenge page of Reddit does), and that the cookie
// that the response sets is sent with the request of the page that it
// redirects to.
func TestScriptsPost(t *testing.T) {
	var posted string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			io.WriteString(w, `<html><body><p>checking</p>
				<form method="post" action="/check"><input type="hidden" name="solution"></form>
				<script>
					document.addEventListener("DOMContentLoaded", () => {
						const f = document.forms[0];
						f.elements.namedItem("solution").value = "a b&c";
						f.requestSubmit();
					});
				</script></body></html>`)
		case "/check":
			r.ParseForm()
			posted = r.Method + " " + r.Header.Get("Content-Type") + " " + r.PostForm.Get("solution")
			http.SetCookie(w, &http.Cookie{Name: "pass", Value: "granted", Path: "/"})
			http.Redirect(w, r, "/content", http.StatusSeeOther)
		case "/content":
			c, err := r.Cookie("pass")
			if err != nil {
				io.WriteString(w, `<html><body><p>no cookie</p></body></html>`)
				return
			}
			io.WriteString(w, `<html><body><p>content with `+c.Value+`</p></body></html>`)
		}
	}))
	defer srv.Close()
	b := core.NewBody()
	pg := NewPage(b)
	pg.OpenURL(srv.URL+"/", nil)
	core.RenderImage(b, func() { settle(pg) }, func() {
		assert.True(t, eventually(func() bool { return strings.Contains(pageTexts(b, pg), "content with granted") }), pageTexts(b, pg))
	})
	assert.Equal(t, "POST application/x-www-form-urlencoded a b&c", posted)
	assert.Equal(t, srv.URL+"/content", pg.currentURL())
}

// TestFormPost tests that a form with the POST method and no listeners
// (as the cookie consent of google.com) is submitted when its button is
// clicked, with scripts and without.
func TestFormPost(t *testing.T) {
	for _, scripts := range []bool{true, false} {
		var posted string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/":
				io.WriteString(w, `<html><body><form method="post" action="/save">
					<input type="hidden" name="set_eom" value="true"><button id="reject">Reject all</button></form></body></html>`)
			case "/save":
				r.ParseForm()
				posted = r.Method + " " + r.PostForm.Get("set_eom")
				http.Redirect(w, r, "/search", http.StatusSeeOther)
			case "/search":
				io.WriteString(w, `<html><body><p>Results</p></body></html>`)
			}
		}))
		b := core.NewBody()
		pg := NewPage(b)
		pg.Scripts = scripts
		pg.OpenURL(srv.URL+"/", nil)
		core.RenderImage(b, func() { settle(pg) }, func() {
			b.AsyncLock()
			defer b.AsyncUnlock()
			var target core.Widget
			pg.WidgetWalkDown(func(cw core.Widget, cwb *core.WidgetBase) bool {
				if cwb.Property("id") == "reject" && target == nil {
					target = cw
				}
				return tree.Continue
			})
			if assert.NotNil(t, target) {
				target.AsWidget().Send(events.Click)
			}
		}, func() {
			assert.True(t, eventually(func() bool { return strings.Contains(pageTexts(b, pg), "Results") }), pageTexts(b, pg))
		})
		assert.Equal(t, "POST true", posted, "scripts %v", scripts)
		assert.Equal(t, srv.URL+"/search", pg.currentURL())
		srv.Close()
	}
}

// TestScriptsStyleLinkLoad tests that a style sheet link that a script
// inserts fires its load event (or error event, if it can not be gotten),
// as craigslist waits for it before it shows its pages, and that the
// style sheet is applied.
func TestScriptsStyleLinkLoad(t *testing.T) {
	b, pg := newScriptPage(t, map[string]string{
		"/": `<html><body><p id="out" class="hidden">waiting</p>
			<script>
				// the two loads end in either order
				const p = document.getElementById("out");
				let loaded = false, failed = false;
				const show = () => { p.textContent = (loaded ? "loaded" : "waiting") + (failed ? " and failed" : ""); };
				const ok = document.createElement("link");
				ok.rel = "stylesheet";
				ok.href = "/style.css";
				ok.onload = () => { loaded = true; p.className = ""; show(); };
				document.head.appendChild(ok);
				const bad = document.createElement("link");
				bad.rel = "stylesheet";
				bad.href = "/missing.css";
				bad.addEventListener("error", () => { failed = true; show(); });
				document.head.appendChild(bad);
			</script></body></html>`,
		"/style.css": `.hidden { display: none }`,
	})
	core.RenderImage(b, func() { settle(pg) }, func() {
		assert.True(t, eventually(func() bool { return strings.Contains(pageTexts(b, pg), "loaded and failed") }), pageTexts(b, pg))
	})
}

// narrowPage makes the page 500 px wide, as in a narrower window.
func narrowPage(b *core.Body, pg *Page) {
	b.AsyncLock()
	defer b.AsyncUnlock()
	pg.Styler(func(s *styles.Style) { s.Min.X.Dp(500); s.Max.X.Dp(500) })
	pg.Restyle()
	pg.NeedsLayout()
}

// TestScriptsResize tests that the scripts get a resize event when the
// viewport has another width than they got, as craigslist switches
// between its mobile and desktop layouts by them.
func TestScriptsResize(t *testing.T) {
	b, pg := newScriptPage(t, map[string]string{
		"/": `<html><body><p id="out">none</p><script>
			const start = innerWidth;
			addEventListener("resize", () => { document.getElementById("out").textContent = start + " to " + innerWidth; });
		</script></body></html>`,
	})
	core.RenderImage(b, func() { settle(pg) }, func() {
		narrowPage(b, pg)
		assert.True(t, eventually(func() bool { return strings.Contains(pageTexts(b, pg), " to 50") }), pageTexts(b, pg))
	})
}

// TestScriptsMediaChange tests that a media query list gets a change event
// when the size of the viewport makes it match, and link.disabled.
func TestScriptsMediaChange(t *testing.T) {
	b, pg := newScriptPage(t, map[string]string{
		"/": `<html><body><p id="out">none</p><link id="l"><script>
			let n = 0;
			const mq = matchMedia("(max-width: 600px)"), was = mq.matches;
			mq.onchange = e => { n++; document.getElementById("out").textContent = "changed " + was + " to " + e.matches + " " + n; };
			const l = document.getElementById("l");
			l.disabled = true;
		</script></body></html>`,
	})
	core.RenderImage(b, func() { settle(pg) }, func() {
		b.AsyncLock()
		ps := pg.scripts
		b.AsyncUnlock()
		v, err := ps.engine.RunString(`l.disabled + " " + l.hasAttribute("disabled")`)
		assert.NoError(t, err)
		assert.Equal(t, "true true", v)
		narrowPage(b, pg)
		assert.True(t, eventually(func() bool { return strings.Contains(pageTexts(b, pg), "changed false to true 1") }), pageTexts(b, pg))
	})
}

// TestScriptsMediaChangeRead tests that a media query list gets its change
// event also when the page is read again for the same query in its style
// sheet (as Wikipedia, which hid its panels in a narrow window, and did not
// show them again).
func TestScriptsMediaChangeRead(t *testing.T) {
	b, pg := newScriptPage(t, map[string]string{
		"/": `<html><head><style>@media (max-width: 600px) { p { color: red } }</style></head><body><p id="out">none</p><script>
			const out = document.getElementById("out"), mq = matchMedia("(max-width: 600px)");
			mq.addEventListener("change", e => { out.textContent = "changed to " + e.matches + " " + mq.matches + " at " + (innerWidth < 600); });
		</script></body></html>`,
	})
	core.RenderImage(b, func() { settle(pg) }, func() {
		narrowPage(b, pg)
		assert.True(t, eventually(func() bool { return strings.Contains(pageTexts(b, pg), "changed to true true at true") }), pageTexts(b, pg))
	})
}

// TestScriptsResizeOnce tests that the scripts get one resize event for a
// change of the size of the viewport, also when their resize listener does
// not read it and changes the page (as that of pkg.go.dev), which got a
// resize event at each render, rendering the page again, endlessly.
func TestScriptsResizeOnce(t *testing.T) {
	b, pg := newScriptPage(t, map[string]string{
		"/": `<html><body><p id="out">none</p><script>
			const start = innerWidth;
			let n = 0;
			addEventListener("resize", () => { document.getElementById("out").textContent = "resized " + (++n); });
		</script></body></html>`,
	})
	core.RenderImage(b, func() { settle(pg) }, func() {
		narrowPage(b, pg)
		// (one more if the scripts first got the width before the layout)
		assert.True(t, eventually(func() bool { return strings.Contains(pageTexts(b, pg), "resized") }), pageTexts(b, pg))
		time.Sleep(500 * time.Millisecond)
		settle(pg)
		texts := pageTexts(b, pg)
		assert.True(t, strings.Contains(texts, "resized 1") || strings.Contains(texts, "resized 2"), texts)
		time.Sleep(300 * time.Millisecond)
		settle(pg)
		assert.Equal(t, texts, pageTexts(b, pg), "no more resize events")
	})
}

// TestScriptsClickInLink tests that a click on a box in a link (as the
// results of craigslist), which gets the click as the page has a click
// listener, opens the link unless a listener prevents its default, and
// that it opens it after the scripts are stopped.
func TestScriptsClickInLink(t *testing.T) {
	for _, mode := range []string{"open", "prevented", "stopped"} {
		t.Run(mode, func(t *testing.T) {
			prevent := ""
			if mode == "prevented" {
				prevent = "e.preventDefault();"
			}
			b, pg := newScriptPage(t, map[string]string{
				"/": `<html><body><a href="/item"><div id="card" style="height: 40px">card</div></a>
					<script>document.addEventListener("click", e => { ` + prevent + ` });</script></body></html>`,
				"/item": `<html><body><p>the item</p></body></html>`,
			})
			core.RenderImage(b, func() { settle(pg) }, func() {
				if mode == "stopped" {
					b.AsyncLock()
					ps := pg.scripts
					b.AsyncUnlock()
					ps.engine.Close()
				}
				b.AsyncLock()
				var card core.Widget
				pg.WidgetWalkDown(func(cw core.Widget, cwb *core.WidgetBase) bool {
					if cwb.Property("id") == "card" {
						card = cw
					}
					return tree.Continue
				})
				if assert.NotNil(t, card) {
					card.AsWidget().Send(events.Click)
				}
				b.AsyncUnlock()
			}, func() {
				if mode == "prevented" {
					settle(pg)
					assert.Equal(t, "https://example.com/", pg.currentURL())
					return
				}
				assert.True(t, eventually(func() bool { return strings.Contains(pageTexts(b, pg), "the item") }), pageTexts(b, pg))
			})
		})
	}
}

// TestScriptsCheckedMenu tests a menu that CSS shows when a hidden
// checkbox is checked (as the menus of Wikipedia): checking it shows the
// menu (the page is read again for the :checked selector), and a click on
// text outside of it goes to a listener of the document, which unchecks it.
func TestScriptsCheckedMenu(t *testing.T) {
	b, pg := newScriptPage(t, map[string]string{
		"/": `<html><head><style>.menu { display: none } .cb:checked ~ .menu { display: block }</style></head><body>
			<div><input type="checkbox" class="cb" id="cb"><div class="menu"><p>Menu item</p></div></div>
			<p>Outside text</p>
			<script>
				document.addEventListener("click", e => {
					if (e.target.id !== "cb") document.getElementById("cb").checked = false;
				});
			</script></body></html>`,
	})
	// send sends a click to the first widget that the given function selects
	send := func(sel func(w core.Widget) bool) {
		b.AsyncLock()
		defer b.AsyncUnlock()
		var target core.Widget
		pg.WidgetWalkDown(func(cw core.Widget, cwb *core.WidgetBase) bool {
			if target == nil && sel(cw) {
				target = cw
			}
			return tree.Continue
		})
		if assert.NotNil(t, target) {
			target.AsWidget().Send(events.Click)
		}
	}
	core.RenderImage(b, func() { settle(pg) }, func() {
		assert.NotContains(t, pageTexts(b, pg), "Menu item")
		send(func(w core.Widget) bool { _, ok := w.(*core.Switch); return ok })
	}, func() {
		assert.True(t, eventually(func() bool { return strings.Contains(pageTexts(b, pg), "Menu item") }), pageTexts(b, pg))
		send(func(w core.Widget) bool { tx, ok := w.(*core.Text); return ok && strings.Contains(tx.Text, "Outside") })
	}, func() {
		assert.True(t, eventually(func() bool { return !strings.Contains(pageTexts(b, pg), "Menu item") }), pageTexts(b, pg))
	})
}

// TestScriptsTransparentControlHover tests that the label after a
// transparent checkbox shows its hover in a page whose document has a
// click listener (as the menu buttons of Wikipedia): the state layer of
// the label, which is clickable for the listener, is kept when hovered.
func TestScriptsTransparentControlHover(t *testing.T) {
	b, pg := newScriptPage(t, map[string]string{
		"/": `<html><body><div style="position: relative"><input type="checkbox" id="cb" style="opacity: 0; position: absolute">` +
			`<label for="cb" id="lb" style="display: inline-block">Menu</label></div>` +
			`<script>document.addEventListener("click", e => {});</script></body></html>`,
	})
	core.RenderImage(b, func() { settle(pg) }, func() {
		b.AsyncLock()
		defer b.AsyncUnlock()
		var sw *core.Switch
		var label *core.WidgetBase
		pg.WalkDown(func(n tree.Node) bool {
			if s, ok := n.(*core.Switch); ok {
				sw = s
			}
			if wb := core.AsWidget(n); wb != nil && wb.Property("id") == "lb" && label == nil {
				label = wb
			}
			return tree.Continue
		})
		if !assert.NotNil(t, sw) || !assert.NotNil(t, label) {
			return
		}
		sw.Send(events.MouseEnter)
		label.Style()
		assert.Greater(t, label.Styles.StateLayer, float32(0), "the hover of the label")
	})
}

// TestScriptsSummaryTextClick tests that a click on the text of a summary
// (in a span, which gets the click, on a page with a click listener, as
// the sidebar of MDN) opens its details, in the document.
func TestScriptsSummaryTextClick(t *testing.T) {
	b, pg := newScriptPage(t, map[string]string{
		"/": `<html><body><details id="d"><summary><span id="s">Modules</span></summary><p>Anchor positioning</p></details>` +
			`<script>document.addEventListener("click", e => {});</script></body></html>`,
	})
	var text *core.Text
	core.RenderImage(b, func() { settle(pg) }, func() {
		b.AsyncLock()
		pg.WalkDown(func(n tree.Node) bool {
			if tx, ok := n.(*core.Text); ok && strings.Contains(tx.Text, "Modules") {
				text = tx
			}
			return tree.Continue
		})
		b.AsyncUnlock()
		if !assert.NotNil(t, text) {
			return
		}
		bb := text.Geom.TotalBBox
		c := bb.Min.Add(bb.Size().Div(2))
		ev := b.Scene.RenderWindow().SystemWindow.Events()
		ev.MouseButton(events.MouseDown, events.Left, c, 0)
		ev.MouseButton(events.MouseUp, events.Left, c, 0)
	}, func() {
		settle(pg)
		assert.Eventually(t, func() bool {
			v, _ := pg.scripts.engine.RunString(`document.getElementById("d").open`)
			return v == true
		}, 3*time.Second, 20*time.Millisecond, "opened")
	})
}

// TestScriptsSummaryClickStopped tests that a click on the text of a
// summary opens its details in place when the scripts were stopped (as
// after timeouts), as the document is not read again then.
func TestScriptsSummaryClickStopped(t *testing.T) {
	b, pg := newScriptPage(t, map[string]string{
		"/": `<html><body><details id="d"><summary><span id="s">Modules</span></summary><p>Anchor positioning</p></details>` +
			`<script>document.addEventListener("click", e => {});</script></body></html>`,
	})
	find := func(s string) *core.Text {
		var tx *core.Text
		pg.WalkDown(func(n tree.Node) bool {
			if t, ok := n.(*core.Text); ok && strings.Contains(t.Text, s) {
				tx = t
			}
			return tree.Continue
		})
		return tx
	}
	shown := func(tx *core.Text) bool {
		for w := tx.AsWidget(); w != nil; w = core.AsWidget(w.Parent) {
			if w.Styles.Display == styles.DisplayNone {
				return false
			}
		}
		return true
	}
	core.RenderImage(b, func() { settle(pg) }, func() {
		pg.scripts.engine.Close()
		b.AsyncLock()
		text := find("Modules")
		b.AsyncUnlock()
		if !assert.NotNil(t, text) {
			return
		}
		bb := text.Geom.TotalBBox
		c := bb.Min.Add(bb.Size().Div(2))
		ev := b.Scene.RenderWindow().SystemWindow.Events()
		ev.MouseButton(events.MouseDown, events.Left, c, 0)
		ev.MouseButton(events.MouseUp, events.Left, c, 0)
	}, func() {
		b.AsyncLock()
		defer b.AsyncUnlock()
		if p := find("Anchor positioning"); assert.NotNil(t, p) {
			assert.True(t, shown(p), "opened in place")
		}
	})
}

// TestScriptsScrollKept tests that an element that scrolls keeps its
// scroll position when the page is read again after a change by the
// scripts (as the sidebar of MDN, which scrolled to its top when an item
// in it opened).
func TestScriptsScrollKept(t *testing.T) {
	items := strings.Repeat(`<p style="height: 40px">item</p>`, 30)
	b, pg := newScriptPage(t, map[string]string{
		"/": `<html><body><div id="side" style="height: 200px; overflow: auto">` + items +
			`<details id="d"><summary><span>Modules</span></summary><p>Anchor positioning</p></details>` + items + `</div>` +
			`<script>document.addEventListener("click", e => {});</script></body></html>`,
	})
	side := func() *core.Frame {
		var fr *core.Frame
		pg.WalkDown(func(n tree.Node) bool {
			if f := core.AsFrame(n); f != nil && f.Property("id") == "side" {
				fr = f
			}
			return tree.Continue
		})
		return fr
	}
	core.RenderImage(b, func() { settle(pg) }, func() {
		b.AsyncLock()
		fr := side()
		if assert.NotNil(t, fr) && assert.True(t, fr.HasScroll[math32.Y]) {
			fr.Geom.Scroll.Y = -600
			fr.ScrollUpdateFromGeom(math32.Y)
		}
		b.AsyncUnlock()
		pg.scripts.engine.RunString(`document.getElementById("d").open = true`)
	}, func() {
		settle(pg)
		time.Sleep(300 * time.Millisecond)
	}, func() {
		v, _ := pg.scripts.engine.RunString(`document.getElementById("d").open`)
		assert.Equal(t, true, v)
		b.AsyncLock()
		defer b.AsyncUnlock()
		if fr := side(); assert.NotNil(t, fr) {
			assert.InDelta(t, -600, fr.Geom.Scroll.Y, 2, "kept its scroll")
		}
	})
}

// TestScriptsHoverEvents tests that the scripts get the events of the
// mouse moving over the elements (as the onPointerEnter of React, with
// which the repository grid of github.com reveals its panels).
func TestScriptsHoverEvents(t *testing.T) {
	b, pg := newScriptPage(t, map[string]string{
		"/": `<html><body><div id="a" style="height: 50px">a</div><div id="b" style="height: 50px">b</div>` +
			`<script>window.got = []; for (const id of ["a", "b"]) { const el = document.getElementById(id);` +
			` el.addEventListener("pointerenter", () => got.push("enter " + id)); el.addEventListener("pointerleave", () => got.push("leave " + id)); }</script></body></html>`,
	})
	center := func(id string) image.Point {
		var p image.Point
		pg.WalkDown(func(n tree.Node) bool {
			if wb := core.AsWidget(n); wb != nil && wb.Property("id") == id {
				bb := wb.Geom.TotalBBox
				p = bb.Min.Add(bb.Size().Div(2))
			}
			return tree.Continue
		})
		return p
	}
	core.RenderImage(b, func() { settle(pg) }, func() {
		b.AsyncLock()
		a, bp := center("a"), center("b")
		b.AsyncUnlock()
		ev := b.Scene.RenderWindow().SystemWindow.Events()
		ev.MouseMove(a)
		time.Sleep(50 * time.Millisecond)
		ev.MouseMove(bp)
	}, func() {
		assert.Eventually(t, func() bool {
			v, _ := pg.scripts.engine.RunString(`got.join(", ")`)
			return v == "enter a, leave a, enter b"
		}, 3*time.Second, 20*time.Millisecond)
	})
}

// TestScriptsHoverMenu tests a submenu that shows on the :hover of its menu
// item (as the header menus of pkg.go.dev): the page is read again when the
// mouse moves over the item, and again when it moves out.
func TestScriptsHoverMenu(t *testing.T) {
	b, pg := newScriptPage(t, map[string]string{
		"/": `<html><head><style>.sub { display: none } .item:hover > .label ~ .sub { display: block }</style></head><body>` +
			`<div class="item" id="item" style="height: 50px"><span class="label">Why Go</span><div class="sub"><p>Case studies</p></div></div>` +
			`<div id="other" style="height: 200px">other</div><script>window.x = 1</script></body></html>`,
	})
	find := func(id, text string) (image.Point, bool) {
		var p image.Point
		shown := false
		pg.WalkDown(func(n tree.Node) bool {
			if wb := core.AsWidget(n); wb != nil && id != "" && wb.Property("id") == id {
				bb := wb.Geom.TotalBBox
				p = bb.Min.Add(image.Pt(5, 5))
			}
			if tx, ok := n.(*core.Text); ok && tx.Text == text {
				shown = true
			}
			return tree.Continue
		})
		return p, shown
	}
	shownNow := func() bool {
		b.AsyncLock()
		defer b.AsyncUnlock()
		_, shown := find("", "Case studies")
		return shown
	}
	core.RenderImage(b, func() { settle(pg) }, func() {
		b.AsyncLock()
		item, shown := find("item", "Case studies")
		before, _ := find("other", "")
		b.AsyncUnlock()
		assert.False(t, shown, "hidden before the hover")
		ev := b.Scene.RenderWindow().SystemWindow.Events()
		ev.MouseMove(item)
		assert.Eventually(t, shownNow, 3*time.Second, 20*time.Millisecond, "shown on the hover")
		// the element after it moves down when the submenu is laid out, which
		// is after its text is there: its old position is in the submenu
		var other image.Point
		assert.Eventually(t, func() bool {
			b.AsyncLock()
			defer b.AsyncUnlock()
			other, _ = find("other", "")
			return other.Y > before.Y
		}, 3*time.Second, 20*time.Millisecond, "moved below the submenu")
		ev.MouseMove(other)
		assert.Eventually(t, func() bool { return !shownNow() }, 3*time.Second, 20*time.Millisecond, "hidden after")
	}, func() {})
}

// TestScriptsFocusAndKeys tests a text input that a script focuses (as the
// input of the jump dialog of pkg.go.dev): its text field gets the focus,
// and the keys typed in it are dispatched to the scripts, keydown before
// it gets them and keyup after (with its value), on which pages filter.
func TestScriptsFocusAndKeys(t *testing.T) {
	b, pg := newScriptPage(t, map[string]string{
		"/": `<html><body><input id="in" type="text"><script>window.keys = [];
			const i = document.getElementById("in");
			i.addEventListener("keydown", e => keys.push("down " + e.key + " " + e.keyCode));
			i.addEventListener("keyup", e => keys.push("up " + i.value));
			setTimeout(() => i.focus(), 0);</script></body></html>`,
	})
	var tf *core.TextField
	core.RenderImage(b, func() { settle(pg) }, func() {
		b.AsyncLock()
		pg.WalkDown(func(n tree.Node) bool {
			if f, ok := n.(*core.TextField); ok {
				tf = f
			}
			return tree.Continue
		})
		focused := tf != nil && tf.StateIs(states.Focused)
		b.AsyncUnlock()
		require.True(t, focused, "the text field has the focus")
		ev := b.Scene.RenderWindow().SystemWindow.Events()
		ev.KeyChord('h', 0, 0)
		time.Sleep(200 * time.Millisecond) // as typed by a person
		ev.KeyChord('i', 0, 0)
	}, func() {
		var got any
		assert.Eventually(t, func() bool {
			got, _ = pg.scripts.engine.RunString(`keys.join(", ")`)
			return got == "down h 72, up h, down i 73, up hi"
		}, 3*time.Second, 20*time.Millisecond, "the keys")
		t.Logf("got %v", got)
	})
}

// TestScriptsSearchDialog tests a menu and a search dialog as those of MDN:
// the menu is in a slot of a component that is hidden until it is opened,
// with a rule for the host without an attribute, and the first key typed
// after a click opens the dialog goes to its field.
func TestScriptsSearchDialog(t *testing.T) {
	b, pg := newScriptPage(t, map[string]string{
		"/": `<html><body><x-d><template shadowrootmode="open"><style>:host { display: contents } :host(:not([loaded], :focus-within)) slot[name=menu] { display: none }</style>
			<slot></slot><slot name="menu" hidden></slot></template><button id="b">menu</button><div slot="menu">the panel</div></x-d>
			<button id="open" style="display:block">search</button><x-s><template shadowrootmode="open"><dialog closedby="any"><input type="search" autofocus></dialog></template></x-s><script>
			const x = document.querySelector("x-d"), d = document.querySelector("x-s").shadowRoot.querySelector("dialog");
			x.setAttribute("loaded", "");
			document.getElementById("open").addEventListener("click", () => { x.shadowRoot.querySelector("[name=menu]").hidden = false; d.showModal(); });</script></body></html>`,
	})
	core.RenderImage(b, func() { settle(pg) }, func() {
		assert.NotContains(t, pageTexts(b, pg), "the panel")
		b.AsyncLock()
		var c image.Point
		pg.WidgetWalkDown(func(cw core.Widget, cwb *core.WidgetBase) bool {
			if cwb.Property("id") == "open" {
				c = cwb.Geom.TotalBBox.Min.Add(cwb.Geom.TotalBBox.Size().Div(2))
			}
			return tree.Continue
		})
		b.AsyncUnlock()
		ev := b.Scene.RenderWindow().SystemWindow.Events()
		ev.MouseButton(events.MouseDown, events.Left, c, 0)
		ev.MouseButton(events.MouseUp, events.Left, c, 0)
		assert.True(t, eventually(func() bool { return strings.Contains(pageTexts(b, pg), "the panel") }))
		settle(pg)
		for _, r := range "abc" {
			ev.KeyChord(r, 0, 0)
			time.Sleep(100 * time.Millisecond) // as typed by a person
		}
		assert.True(t, eventually(func() bool {
			got, _ := pg.scripts.engine.RunString(`d.open + " " + d.querySelector("input").value`)
			return got == "true abc"
		}), "the text typed")
		ev.Key(events.KeyDown, 0, key.CodeEscape, 0)
		ev.Key(events.KeyUp, 0, key.CodeEscape, 0)
		assert.True(t, eventually(func() bool {
			got, _ := pg.scripts.engine.RunString(`d.open`)
			return got == false
		}), "closed by Escape")
	})
}

// TestScriptsTypeWithSuggestions tests typing in a text input whose script
// adds suggestions beside it as it is typed in (as the search box of
// google.com), so that it is read again with its container at each key:
// its new text field keeps the place of the cursor, which was at the start
// of the text, so that the text was typed backwards.
func TestScriptsTypeWithSuggestions(t *testing.T) {
	b, pg := newScriptPage(t, map[string]string{
		"/": `<html><body><div id="box"><input id="in" type="text"></div><script>
			const i = document.getElementById("in");
			i.addEventListener("input", () => {
				const box = document.getElementById("box");
				let s = document.getElementById("sugs");
				if (s) s.remove();
				s = document.createElement("ul");
				s.id = "sugs";
				for (const x of ["one", "two"]) { const li = document.createElement("li"); li.textContent = i.value + x; s.appendChild(li); }
				box.appendChild(s);
			});
			setTimeout(() => i.focus(), 0);</script></body></html>`,
	})
	core.RenderImage(b, func() { settle(pg) }, func() {
		ev := b.Scene.RenderWindow().SystemWindow.Events()
		for _, r := range "abc" {
			ev.KeyChord(r, 0, 0)
			time.Sleep(200 * time.Millisecond) // as typed by a person
			settle(pg)
		}
	}, func() {
		var got any
		assert.Eventually(t, func() bool {
			got, _ = pg.scripts.engine.RunString(`document.getElementById("in").value`)
			return got == "abc"
		}, 3*time.Second, 20*time.Millisecond, "the text typed")
		t.Logf("got %v", got)
	})
}

// TestScriptsPointerCapture tests that a splitter that a script drags with
// the capture of the pointer (as that of the sites made with Cogent Core
// content) gets the moves of the mouse, also off of it, and its release,
// after which the capture is released.
func TestScriptsPointerCapture(t *testing.T) {
	b, pg := newScriptPage(t, map[string]string{
		"/": `<html><body style="margin: 0"><div style="display: flex; height: 200px">` +
			`<nav style="width: 100px">nav</nav><div id="split" style="width: 16px; background: gray"></div><main style="flex: 1">page</main></div><script>
			window.got = { moves: 0, x: 0, up: false, lost: false };
			const s = document.getElementById("split");
			s.addEventListener("pointerdown", e => {
				e.preventDefault();
				s.setPointerCapture(e.pointerId);
				const move = e => { got.moves++; got.x = e.clientX; };
				s.addEventListener("pointermove", move);
				s.addEventListener("pointerup", () => { got.up = true; got.captured = s.hasPointerCapture(1); s.removeEventListener("pointermove", move); });
				s.addEventListener("lostpointercapture", () => { got.lost = true; });
			});</script></body></html>`,
	})
	var split image.Rectangle
	core.RenderImage(b, func() { settle(pg) }, func() {
		b.AsyncLock()
		pg.WidgetWalkDown(func(cw core.Widget, cwb *core.WidgetBase) bool {
			if n := htmlengine.NodeOf(cw); n != nil && htmlengine.GetAttr(n, "id") == "split" {
				split = cwb.Geom.TotalBBox
			}
			return tree.Continue
		})
		b.AsyncUnlock()
		require.False(t, split.Empty())
		ev := b.Scene.RenderWindow().SystemWindow.Events()
		from := split.Min.Add(split.Size().Div(2))
		ev.MouseMove(from)
		time.Sleep(50 * time.Millisecond)
		ev.MouseButton(events.MouseDown, events.Left, from, 0)
		time.Sleep(50 * time.Millisecond)
		for i := 1; i <= 5; i++ {
			ev.MouseMove(from.Add(image.Pt(30*i, 0))) // (off of the splitter)
			time.Sleep(30 * time.Millisecond)
		}
		ev.MouseButton(events.MouseUp, events.Left, from.Add(image.Pt(150, 0)), 0)
	}, func() {
		var got any
		assert.Eventually(t, func() bool {
			got, _ = pg.scripts.engine.RunString(`JSON.stringify(got)`)
			s, _ := got.(string)
			return strings.Contains(s, `"up":true`)
		}, 3*time.Second, 20*time.Millisecond)
		s, _ := got.(string)
		assert.NotContains(t, s, `"moves":0,`, "it got moves")
		assert.Contains(t, s, `"lost":true`, "the capture is released")
		assert.Contains(t, s, `"captured":true`, "captured at the release")
		x, _ := pg.scripts.engine.RunString(`got.x`)
		assert.Greater(t, toFloat(x), float64(200), "the moves off of it: %v", s)
	})
}

// toFloat returns the given number of a script as a float64.
func toFloat(v any) float64 {
	switch n := v.(type) {
	case int64:
		return float64(n)
	case float64:
		return n
	}
	return 0
}

// TestScriptsLinkOwnClick tests a click on a link to the same URL as an
// earlier link (as an item of the jump dialog of pkg.go.dev, and the link
// of the same identifier in the documentation): the click goes to the link
// that is clicked (whose listener closes the dialog), and then the link is
// followed.
func TestScriptsLinkOwnClick(t *testing.T) {
	b, pg := newScriptPage(t, map[string]string{
		"/": `<html><body><a id="first" href="#x" style="display: block">First</a>` +
			`<a id="second" href="#x" style="display: block">Second <i>item</i></a><div style="height: 2000px"></div><h2 id="x">X</h2>` +
			`<script>window.got = []; for (const id of ["first", "second"]) document.getElementById(id).addEventListener("click", () => got.push(id));</script></body></html>`,
	})
	var pos image.Point
	core.RenderImage(b, func() { settle(pg) }, func() {
		b.AsyncLock()
		pg.WalkDown(func(n tree.Node) bool {
			if wb := core.AsWidget(n); wb != nil && wb.Property("id") == "second" {
				if _, isText := n.(*core.Text); !isText {
					bb := wb.Geom.TotalBBox
					pos = image.Pt(bb.Min.X+5, (bb.Min.Y+bb.Max.Y)/2)
				}
			}
			return tree.Continue
		})
		b.AsyncUnlock()
		ev := b.Scene.RenderWindow().SystemWindow.Events()
		ev.MouseButton(events.MouseDown, events.Left, pos, 0)
		ev.MouseButton(events.MouseUp, events.Left, pos, 0)
	}, func() {
		assert.Eventually(t, func() bool {
			v, _ := pg.scripts.engine.RunString(`got.join()`)
			return v == "second"
		}, 3*time.Second, 20*time.Millisecond, "the clicked link gets the click")
		assert.Eventually(t, func() bool {
			b.AsyncLock()
			defer b.AsyncUnlock()
			return len(pg.History) > 0 && strings.HasSuffix(pg.History[len(pg.History)-1], "#x")
		}, 3*time.Second, 20*time.Millisecond, "the link is followed")
	})
}

// TestScriptsLabelChecksControl tests a click on a label of a hidden
// checkbox (as the [-] labels of the comments of lobste.rs): it checks the
// checkbox, whose :checked style hides the thread after it.
func TestScriptsLabelChecksControl(t *testing.T) {
	for _, label := range []string{`<label for="f" id="lbl" class="lbl">[-]</label>`, `<label for="f" id="lbl" class="lbl pseudo"></label>`} {
		t.Run(label, func(t *testing.T) { testLabelChecksControl(t, label) })
	}
}

// testLabelChecksControl is TestScriptsLabelChecksControl for the given
// label (with a text, or empty with the text in its ::before).
func testLabelChecksControl(t *testing.T, label string) {
	b, pg := newScriptPage(t, map[string]string{
		"/": `<html><head><style>.fold { display: none } .fold:checked ~ .thread { display: none } .lbl { display: block; width: 40px; height: 20px } .pseudo::before { content: "[-]" }</style></head><body>` +
			`<input id="f" class="fold" type="checkbox">` + label + `<div class="thread"><p>Reply text</p></div>` +
			`<script>window.x = 1</script></body></html>`,
	})
	shown := func() bool {
		b.AsyncLock()
		defer b.AsyncUnlock()
		found := false
		pg.WalkDown(func(n tree.Node) bool {
			if tx, ok := n.(*core.Text); ok && tx.Text == "Reply text" {
				found = true
			}
			return tree.Continue
		})
		return found
	}
	core.RenderImage(b, func() { settle(pg) }, func() {
		require.True(t, shown(), "the thread is shown")
		var pos image.Point
		b.AsyncLock()
		pg.WalkDown(func(n tree.Node) bool {
			if wb := core.AsWidget(n); wb != nil && wb.Property("id") == "lbl" {
				bb := wb.Geom.TotalBBox
				pos = bb.Min.Add(bb.Size().Div(2))
			}
			return tree.Continue
		})
		b.AsyncUnlock()
		ev := b.Scene.RenderWindow().SystemWindow.Events()
		ev.MouseButton(events.MouseDown, events.Left, pos, 0)
		ev.MouseButton(events.MouseUp, events.Left, pos, 0)
	}, func() {
		assert.Eventually(t, func() bool { return !shown() }, 3*time.Second, 20*time.Millisecond, "the thread is folded")
		v, _ := pg.scripts.engine.RunString(`document.getElementById("f").checked`)
		assert.Equal(t, true, v)
	})
}

// TestScriptsResizeAfterLayout tests scripts that get the box of an element
// while the page loads, before it has a layout (as the slider of the photos
// of the postings of craigslist.org, which got a width of 0): they get a
// resize event once it has one, on which they get its box again.
func TestScriptsResizeAfterLayout(t *testing.T) {
	b, pg := newScriptPage(t, map[string]string{
		"/": `<html><body><script>
			const box = document.createElement("div"); // made by the script, as the slides
			box.style.cssText = "width: 300px; height: 20px";
			document.body.appendChild(box);
			window.widths = [box.getBoundingClientRect().width];
			window.addEventListener("resize", () => widths.push(box.getBoundingClientRect().width));
			</script></body></html>`,
	})
	core.RenderImage(b, func() { settle(pg) }, func() {
		assert.Eventually(t, func() bool {
			v, _ := pg.scripts.engine.RunString(`widths[widths.length - 1]`)
			w, _ := v.(float64)
			if i, ok := v.(int64); ok {
				w = float64(i)
			}
			return w > 290 && w < 310
		}, 5*time.Second, 50*time.Millisecond, "the width after the resize")
	})
}

// TestScriptsFloatOfFloats tests a header that a script builds (as that of
// the postings of craigslist.org), with a floating nav of a list of
// floating crumbs: the nav is as wide as its crumbs, side by side, so that
// the header has one line, also when the page is laid out again.
func TestScriptsFloatOfFloats(t *testing.T) {
	b, pg := newScriptPage(t, map[string]string{
		"/": `<html><head><style>* { margin: 0; padding: 0 } ul { list-style: none }
			.hd { background: #eee; height: 1.925em; line-height: 1.925em }
			.logo { display: block; float: left }
			.nav { float: left; font-size: 0.9375em; min-height: 1.3em; position: relative }
			.crumb { float: left; line-height: 1.5em; margin: 0 5px 0 0 }
			.links { float: right }</style></head><body><div id="root"></div><script>
			setTimeout(() => {
				document.getElementById("root").innerHTML = '<header class="hd" id="h"><a class="logo" href="/">CL</a>' +
					'<nav class="nav" id="nav"><ul><li class="crumb"><p><a href="/a">boulder</a> <span>&gt;</span></p></li>' +
					'<li class="crumb"><p><a href="/b">for sale by owner</a> <span>&gt;</span></p></li>' +
					'<li class="crumb" id="last"><p><a href="/c">bicycles</a></p></li></ul></nav>' +
					'<div class="links"><a href="/p">post</a></div></header><p>reply</p>';
			}, 10);
			</script></body></html>`,
	})
	core.RenderImage(b, func() { settle(pg); time.Sleep(200 * time.Millisecond); settle(pg) }, func() {
		b.AsyncLock()
		defer b.AsyncUnlock()
		var nav, last, h image.Rectangle
		pg.WalkDown(func(n tree.Node) bool {
			if wb := core.AsWidget(n); wb != nil {
				switch wb.Property("id") {
				case "nav":
					nav = wb.Geom.TotalBBox
				case "last":
					last = wb.Geom.TotalBBox
				case "h":
					h = wb.Geom.TotalBBox
				}
			}
			return tree.Continue
		})
		assert.Greater(t, nav.Dx(), 100, "the nav is as wide as its crumbs")
		assert.GreaterOrEqual(t, nav.Max.X, last.Max.X-1)
		assert.Less(t, h.Dy(), 45, "the header is one line")
	})
}

// TestScriptsMediaOfLaterStyle tests a style sheet that a script adds after
// the page is shown (as of the postings of craigslist.org), whose media
// query matches the width of the viewport but not the width that the page
// was first read for (before it had a size): the page is read again for the
// width of the viewport, so that its rule applies.
func TestScriptsMediaOfLaterStyle(t *testing.T) {
	b, pg := newScriptPage(t, map[string]string{
		"/": `<html><body><div id="box" style="height: 20px">box</div><script>
			setTimeout(() => {
				const s = document.createElement("style");
				s.textContent = "#box { width: 100px } @media (min-width: 795px) { #box { width: 300px } }";
				document.head.appendChild(s);
			}, 20);
			</script></body></html>`,
	})
	core.RenderImage(b, func() { settle(pg); time.Sleep(300 * time.Millisecond); settle(pg) }, func() {
		assert.Eventually(t, func() bool {
			b.AsyncLock()
			defer b.AsyncUnlock()
			w := float32(0)
			pg.WidgetWalkDown(func(cw core.Widget, cwb *core.WidgetBase) bool {
				if cwb.Property("id") == "box" {
					w = cwb.Geom.Size.Actual.Content.X / cwb.Styles.UnitContext.Dots(units.UnitDp)
				}
				return tree.Continue
			})
			return w > 290
		}, 3*time.Second, 50*time.Millisecond, "the rule for the width of the viewport applies")
	})
}

// TestScriptsElementFromPoint tests that elementFromPoint returns the
// element that a click there goes to: one over another, not one that is
// not rendered, and the element of a text (as the audit of pages uses
// to find controls that are covered, as by the consent banner of
// nytimes.com). Inline elements in a text are in the widget of the text,
// so the element there is that of the text.
func TestScriptsElementFromPoint(t *testing.T) {
	b, pg := newScriptPage(t, map[string]string{
		"/": `<html><body style="margin: 0; position: relative">
<div id="box" style="width: 300px; height: 100px"><span id="txt">some text</span></div>
<div id="over" style="position: absolute; top: 0; left: 200px; width: 50px; height: 50px; background: red"></div>
<div id="hidden" style="position: absolute; top: 60px; left: 200px; width: 50px; height: 30px; visibility: hidden"></div>
</body></html>`,
	})
	core.RenderImage(b, func() { settle(pg) }, func() {
		at := func(x, y int) string {
			v, err := pg.scripts.engine.RunString(fmt.Sprintf(`(e => e ? e.id : "none")(document.elementFromPoint(%d, %d))`, x, y))
			assert.NoError(t, err)
			return fmt.Sprint(v)
		}
		assert.Equal(t, "over", at(210, 10), "the element over the box")
		assert.Equal(t, "box", at(210, 70), "not the hidden one")
		assert.Equal(t, "box", at(150, 80))
		assert.Equal(t, "box", at(5, 5), "the element of the text, of the span in it")
		assert.Equal(t, "none", at(5, 2000), "nothing below the page")
	})
}

// TestScriptsComputedDisplayInline tests that the computed display of an
// inline element in a text, which has no box of its own, is inline (as the
// link of example.com, which was none), and that of an element in one
// that is not displayed is none.
func TestScriptsComputedDisplayInline(t *testing.T) {
	b, pg := newScriptPage(t, map[string]string{
		"/": `<html><body><p>some text <a id="l" href="#x">a link</a></p><div style="display: none"><span id="h">hidden</span></div></body></html>`,
	})
	core.RenderImage(b, func() { settle(pg) }, func() {
		v, err := pg.scripts.engine.RunString(`[getComputedStyle(document.getElementById("l")).display, getComputedStyle(document.getElementById("h")).display].join(",")`)
		assert.NoError(t, err)
		assert.Equal(t, "inline,none", v)
	})
}

// TestScriptsComputedDisplayRoot tests that the computed display of the
// html and body elements is block, though they have no boxes of their own,
// unless they are styled not to be displayed (the html element was none,
// as scripts that check whether their elements are shown, up to it, saw).
func TestScriptsComputedDisplayRoot(t *testing.T) {
	b, pg := newScriptPage(t, map[string]string{
		"/": `<html><body><div><span id="s">text</span></div></body></html>`,
	})
	core.RenderImage(b, func() { settle(pg) }, func() {
		v, err := pg.scripts.engine.RunString(`[document.documentElement, document.body].map(e => getComputedStyle(e).display).join(",")`)
		assert.NoError(t, err)
		assert.Equal(t, "block,block", v)
		v, err = pg.scripts.engine.RunString(`document.documentElement.style.display = "none"; getComputedStyle(document.documentElement).display`)
		assert.NoError(t, err)
		assert.Equal(t, "none", v)
	})
}

// TestScriptsPreloadStyleSheet tests a style sheet that is preloaded and
// made a style sheet by the load event of its link (as those of
// trekbikes.com, rel="preload" as="style" with
// onload="this.rel='stylesheet'"), which was not applied, as the links of
// the document, and those that preload, had no load events.
func TestScriptsPreloadStyleSheet(t *testing.T) {
	b, pg := newScriptPage(t, map[string]string{
		"/": `<html><head><link href="/style.css" rel="preload" as="style" onload="this.onload=null;this.rel='stylesheet'"></head>` +
			`<body><p class="hidden">not shown</p><p>shown</p></body></html>`,
		"/style.css": `.hidden { display: none }`,
	})
	core.RenderImage(b, func() { settle(pg) }, func() {
		assert.True(t, eventually(func() bool { return !strings.Contains(pageTexts(b, pg), "not shown") }), pageTexts(b, pg))
		assert.Contains(t, pageTexts(b, pg), "shown")
	})
}

// TestScriptsAdoptedStyleSheets tests that the constructed style sheets
// that the document adopts (document.adoptedStyleSheets, as the dialog of
// Cookiebot is styled by, where it is supported) are applied, also as
// they change, which they were not (the dialog was not styled).
func TestScriptsAdoptedStyleSheets(t *testing.T) {
	b, pg := newScriptPage(t, map[string]string{
		"/": `<html><body><p class="hidden">not shown</p><p>shown</p><script>
			window.sheet = new CSSStyleSheet();
			sheet.replaceSync(".hidden { display: none }");
			document.adoptedStyleSheets = [...document.adoptedStyleSheets, sheet];
			</script></body></html>`,
	})
	core.RenderImage(b, func() { settle(pg) }, func() {
		assert.True(t, eventually(func() bool { return !strings.Contains(pageTexts(b, pg), "not shown") }), pageTexts(b, pg))
		_, err := pg.scripts.engine.RunString(`sheet.replaceSync("p { color: red }")`)
		require.NoError(t, err)
		assert.True(t, eventually(func() bool { return strings.Contains(pageTexts(b, pg), "not shown") }), "shown again: "+pageTexts(b, pg))
	})
}

// TestScriptsForcedRenderUnlocked tests that a render that a script forces
// (to get the box of an element after changing the page) reads the page
// without the lock of the page, so that the app is responsive meanwhile:
// the page can be locked while it is read (on theguardian.com, tasks held
// it for seconds, in which nothing responded).
func TestScriptsForcedRenderUnlocked(t *testing.T) {
	var reads, lockable atomic.Int32
	var body atomic.Pointer[core.Body]
	testReadHook = func(ps *pageScripts) {
		b := body.Load()
		if !ps.engine.InTask() || b == nil {
			return
		}
		reads.Add(1)
		got := make(chan bool)
		go func() {
			b.AsyncLock()
			b.AsyncUnlock()
			close(got)
		}()
		select {
		case <-got:
			lockable.Add(1)
		case <-time.After(time.Second):
		}
	}
	defer func() { testReadHook = nil }()
	b, pg := newScriptPage(t, map[string]string{
		"/": `<html><head><style id="sheet">p { margin: 0 }</style></head><body><p>page</p><script>
			setTimeout(() => {
				for (let i = 0; i < 3; i++) {
					const d = document.createElement("div");
					d.textContent = "added " + i;
					document.body.append(d);
					// (a style sheet changed other than by an addition to
					// it, for which all of it is read again)
					document.getElementById("sheet").textContent = "p { margin: " + i + "px }";
					d.getBoundingClientRect();
				}
				window.done = true;
			}, 300);
			</script></body></html>`,
	})
	body.Store(b)
	core.RenderImage(b, func() { settle(pg) }, func() {
		require.True(t, eventually(func() bool {
			v, _ := pg.scripts.engine.RunString(`!!window.done`)
			return v == true
		}))
		assert.Equal(t, int32(3), reads.Load(), "renders that the script forced")
		assert.Equal(t, reads.Load(), lockable.Load(), "the page could be locked while it was read")
	})
}

// TestSaveDOM tests that the document of a page, as its scripts have made
// it, is saved to an HTML file in the Downloads directory, with its
// console messages in a text file.
func TestSaveDOM(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	require.NoError(t, os.MkdirAll(filepath.Join(home, "Downloads"), 0o755))
	b, pg := newScriptPage(t, map[string]string{
		"/": `<html><body><p>static</p><script>document.body.append("made by script"); console.log("logged")</script></body></html>`,
	})
	core.RenderImage(b, func() {
		settle(pg)
		pg.saveDOM()
	})
	logs, err := filepath.Glob(filepath.Join(home, "Downloads", "example.com-*-console.txt"))
	require.NoError(t, err)
	require.Len(t, logs, 1)
	log, err := os.ReadFile(logs[0])
	require.NoError(t, err)
	assert.Contains(t, string(log), "logged")
	files, err := filepath.Glob(filepath.Join(home, "Downloads", "example.com-*.html"))
	require.NoError(t, err)
	require.Len(t, files, 1)
	data, err := os.ReadFile(files[0])
	require.NoError(t, err)
	assert.Contains(t, string(data), "made by script")
	assert.True(t, strings.HasPrefix(string(data), "<!DOCTYPE html>"))
}

// TestSaveDOMStopped tests that the document of a page whose scripts were
// stopped (as those of nytimes.com, which ran too long) is saved, as they
// left it, which failed as the page was closed.
func TestSaveDOMStopped(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	require.NoError(t, os.MkdirAll(filepath.Join(home, "Downloads"), 0o755))
	b, pg := newScriptPage(t, map[string]string{
		"/": `<html><body><p>static</p><script>document.body.append("made by script")</script></body></html>`,
	})
	core.RenderImage(b, func() {
		settle(pg)
		pg.scripts.engine.Close() // (as when they are stopped)
		pg.saveDOM()
	})
	files, err := filepath.Glob(filepath.Join(home, "Downloads", "example.com-*.html"))
	require.NoError(t, err)
	require.Len(t, files, 1)
	data, err := os.ReadFile(files[0])
	require.NoError(t, err)
	assert.Contains(t, string(data), "made by script")
}

// TestPreLayoutContent tests that new content of a page is laid out before
// it is shown, without the lock of the page (see Page.preLayoutContent),
// as it is once the page has been laid out, and that it is in no scene.
func TestPreLayoutContent(t *testing.T) {
	b, pg := newScriptPage(t, map[string]string{"/": `<html><body><p>page</p></body></html>`})
	core.RenderImage(b, func() { settle(pg) }, func() {
		require.NotNil(t, pg.preLayout.Load(), "the page has a pre-layout once laid out")
		content := newPageContent()
		tx := core.NewText(content).SetText("new content of the page, which wraps in its width")
		pg.preLayoutContent(content) // (without the lock)
		assert.Nil(t, content.Parent, "it is in no scene")
		assert.Greater(t, tx.Geom.Size.Actual.Total.X, float32(0), "it is laid out")
		b.AsyncLock()
		defer b.AsyncUnlock()
		assert.InDelta(t, pg.Geom.Size.Alloc.Content.X, content.Geom.Size.Actual.Total.X, 1, "as wide as the page")
	})
}

// TestConsoleOpenedBy tests that the verbose console of a page that a
// script of another page opened says so, with where in the script (as for
// finding why a page was replaced by the widget of the account of Google,
// whose console started with that of the widget).
func TestConsoleOpenedBy(t *testing.T) {
	Settings.VerboseConsole = true
	defer func() { Settings.VerboseConsole = false }()
	b, pg := newScriptPage(t, map[string]string{
		"/":    `<html><body><script>setTimeout(function go() { location.href = "/two"; }, 10)</script></body></html>`,
		"/two": `<html><body><p>two</p><script>1</script></body></html>`,
	})
	console := func() string { // (with the lock, as the page changes)
		b.AsyncLock()
		defer b.AsyncUnlock()
		return strings.Join(pg.ScriptConsole(), "\n")
	}
	core.RenderImage(b, func() {
		settle(pg)
		require.True(t, eventually(func() bool { return strings.Contains(console(), "opened by") }), console())
		all := console()
		assert.Contains(t, all, "opened by a script of https://example.com/")
		assert.Contains(t, all, "at go (")
	})
}

// TestScriptsHoverFixedInPortal tests that the scripts get the events of
// the mouse over a fixed dialog in an empty portal at the end of the body
// (as the dialog of a video of pexels.com, which React renders in a
// portal), not the elements under it.
func TestScriptsHoverFixedInPortal(t *testing.T) {
	b, pg := newScriptPage(t, map[string]string{
		"/": `<html><body><div id="grid" style="height: 400px; background: #ccc">grid</div>` +
			`<div id="portal"><div id="overlay" style="position: fixed; inset: 0; background: rgba(0, 0, 0, 0.5)"></div></div>` +
			`<p id="log"></p><script>document.addEventListener("mouseover", e => { document.getElementById("log").textContent += " " + e.target.id; });</script></body></html>`,
	})
	core.RenderImage(b, func() { settle(pg) }, func() {
		b.AsyncLock()
		var grid *core.WidgetBase
		pg.WalkDown(func(n tree.Node) bool {
			if wb := core.AsWidget(n); wb != nil && wb.Property("id") == "grid" && grid == nil {
				grid = wb
			}
			return tree.Continue
		})
		b.AsyncUnlock()
		require.NotNil(t, grid)
		bb := grid.Geom.TotalBBox
		c := bb.Min.Add(bb.Size().Div(2))
		b.AsyncLock()
		pg.scripts.hoverAt(c)
		b.AsyncUnlock()
	}, func() {
		settle(pg)
		assert.Eventually(t, func() bool {
			v, _ := pg.scripts.engine.RunString(`document.getElementById("log").textContent`)
			return strings.TrimSpace(fmt.Sprint(v)) == "overlay"
		}, 3*time.Second, 20*time.Millisecond, "the overlay gets the mouse over it")
	})
}

// TestScriptsReleaseLock tests that a task of the scripts of a page that
// got the box of an element (with the lock of the page) does not hold the
// page as it runs on (see script.Engine.lockTask), so that the app
// responds meanwhile: a task of nytimes.com held it for seconds.
func TestScriptsReleaseLock(t *testing.T) {
	b, pg := newScriptPage(t, map[string]string{
		"/": `<html><body><p id="p">page</p><script>
			setTimeout(() => {
				document.getElementById("p").getBoundingClientRect();
				console.log("started");
				const t = Date.now();
				while (Date.now() - t < 1000) {}
				window.done = true;
			}, 50);
			</script></body></html>`,
	})
	core.RenderImage(b, func() { settle(pg) }, func() {
		require.True(t, eventually(func() bool {
			return strings.Contains(strings.Join(pg.ScriptConsole(), "\n"), "started")
		}), "the task started")
		start := time.Now()
		b.AsyncLock()
		got := time.Since(start)
		b.AsyncUnlock()
		assert.Less(t, got, 300*time.Millisecond, "the page could be locked while the task ran on")
		require.True(t, eventually(func() bool {
			v, _ := pg.scripts.engine.RunString(`!!window.done`)
			return v == true
		}))
	})
}

// TestScriptsListenersAlreadyWired tests that click listeners added to the
// document, or to elements in it, once it has one, do not render the page
// again, as the widgets already handle clicks (the scripts of npr.org added
// many, each of which read the page whole).
func TestScriptsListenersAlreadyWired(t *testing.T) {
	b, pg := newScriptPage(t, map[string]string{
		"/": `<html><body><p id="p">page</p><script>document.addEventListener("click", () => {});</script></body></html>`,
	})
	core.RenderImage(b, func() { settle(pg) }, func() {
		ps := pg.scripts
		require.NotNil(t, ps)
		before := ps.renders + ps.rereads + ps.restyles
		_, err := ps.engine.RunString(`document.addEventListener("click", () => {}); window.addEventListener("click", () => {});
			document.getElementById("p").addEventListener("click", () => {}); document.getElementById("p").onclick = () => {};`)
		require.NoError(t, err)
		time.Sleep(300 * time.Millisecond)
		settle(pg)
		assert.Equal(t, before, ps.renders+ps.rereads+ps.restyles, "not rendered again")
	})
}

// TestScriptsYieldLock tests that a task of the scripts of a page that
// gets the boxes of elements without pause (as the slideshows of npr.org
// as they animate, for seconds) lets the app lock the page meanwhile (see
// script.Engine.lockTask).
func TestScriptsYieldLock(t *testing.T) {
	b, pg := newScriptPage(t, map[string]string{
		"/": `<html><body><p id="p">page</p><script>
			setTimeout(() => {
				const p = document.getElementById("p");
				console.log("started");
				const t = Date.now();
				while (Date.now() - t < 1000) { p.getBoundingClientRect(); }
				window.done = true;
			}, 50);
			</script></body></html>`,
	})
	core.RenderImage(b, func() { settle(pg) }, func() {
		require.True(t, eventually(func() bool {
			return strings.Contains(strings.Join(pg.ScriptConsole(), "\n"), "started")
		}), "the task started")
		time.Sleep(100 * time.Millisecond)
		start := time.Now()
		b.AsyncLock()
		got := time.Since(start)
		b.AsyncUnlock()
		assert.Less(t, got, 300*time.Millisecond, "the page could be locked while the task got boxes")
		require.True(t, eventually(func() bool {
			v, _ := pg.scripts.engine.RunString(`!!window.done`)
			return v == true
		}))
	})
}

// TestScriptsMissingGlobalReleasesLock tests that a script that gets a
// property of the window that it does not have (as scripts check for
// features), which looks for a frame of that name, does not hold the page
// as it runs on: the lookup held it to the end of the task (on npr.org).
func TestScriptsMissingGlobalReleasesLock(t *testing.T) {
	b, pg := newScriptPage(t, map[string]string{
		"/": `<html><body><p id="p">page</p><script>
			setTimeout(() => {
				document.getElementById("p").getBoundingClientRect();
				const x = window.noSuchFeature;
				console.log("started");
				const t = Date.now();
				while (Date.now() - t < 1000) {}
				window.done = true;
			}, 50);
			</script></body></html>`,
	})
	core.RenderImage(b, func() { settle(pg) }, func() {
		require.True(t, eventually(func() bool {
			return strings.Contains(strings.Join(pg.ScriptConsole(), "\n"), "started")
		}), "the task started")
		start := time.Now()
		b.AsyncLock()
		got := time.Since(start)
		b.AsyncUnlock()
		assert.Less(t, got, 300*time.Millisecond, "the page could be locked while the task ran on")
		require.True(t, eventually(func() bool {
			v, _ := pg.scripts.engine.RunString(`!!window.done`)
			return v == true
		}))
	})
}

// TestScriptsIntersectionObserverBatch tests that the targets that an
// IntersectionObserver observes at once are reported in one call of its
// callback, without rendering the page for the box of each as the callback
// changes it (as the lazy images of nytimes.com, which took 80s to load).
func TestScriptsIntersectionObserverBatch(t *testing.T) {
	items := strings.Repeat(`<div class="lazy" style="height: 20px">item</div>`, 20)
	b, pg := newScriptPage(t, map[string]string{
		"/": `<html><body>` + items + `<script>
			window.calls = 0; window.entries = 0;
			setTimeout(() => {
				const io = new IntersectionObserver(es => {
					calls++;
					for (const e of es) { entries++; e.target.setAttribute("data-seen", "1"); e.target.textContent = "seen"; }
				});
				for (const el of document.querySelectorAll(".lazy")) io.observe(el);
			}, 50);
			</script></body></html>`,
	})
	core.RenderImage(b, func() { settle(pg) }, func() {
		ps := pg.scripts
		require.True(t, eventually(func() bool {
			v, _ := ps.engine.RunString(`entries`)
			return v == int64(20)
		}), "all reported")
		v, _ := ps.engine.RunString(`calls`)
		assert.Equal(t, int64(1), v, "in one call")
		settle(pg)
		assert.Contains(t, pageTexts(b, pg), "seen")
	})
}

// TestScriptsIntersectionObserverScroll tests that an IntersectionObserver
// reports a target below the viewport as not intersecting, and then as
// intersecting when the page is scrolled to it (as the ends of the feeds of
// reddit.com, which load more posts as they are shown), with entries that
// are IntersectionObserverEntry, which reddit.com checks for.
func TestScriptsIntersectionObserverScroll(t *testing.T) {
	b, pg := newScriptPageWith(t, map[string]string{
		"/": `<html><body><div style="height: 3000px">feed</div><div id="end" style="height: 20px">end</div><script>
			window.log = [];
			window.feature = "IntersectionObserverEntry" in window && "intersectionRatio" in IntersectionObserverEntry.prototype;
			new IntersectionObserver(es => {
				for (const e of es) log.push(e.isIntersecting && e instanceof IntersectionObserverEntry);
			}).observe(document.getElementById("end"));
			</script></body></html>`,
	}, func(pg *Page) { // (the viewport, which the page scrolls in)
		pg.Styler(func(s *styles.Style) {
			s.Max.Y.Dp(600)
			s.Overflow.Set(styles.OverflowAuto)
		})
	})
	core.RenderImage(b, func() { settle(pg) }, func() {
		ps := pg.scripts
		require.True(t, eventually(func() bool {
			v, _ := ps.engine.RunString(`log.join()`)
			return v == "false"
		}), "not intersecting below the viewport")
		v, _ := ps.engine.RunString(`feature`)
		assert.Equal(t, true, v)
		pg.AsyncLock()
		pg.Geom.Scroll.SetDim(math32.Y, -2900*pg.pxDots())
		pg.ScrollUpdateFromGeom(math32.Y)
		pg.AsyncUnlock()
		require.True(t, eventually(func() bool {
			v, _ := ps.engine.RunString(`log.join()`)
			return v == "false,true"
		}), "intersecting when scrolled to")
	})
}

// TestScriptsTitle tests that the title that the scripts of a page set is
// that of the page, without reading the page again whole.
func TestScriptsTitle(t *testing.T) {
	b, pg := newScriptPage(t, map[string]string{
		"/": `<html><head><title>Old</title></head><body><p>page</p></body></html>`,
	})
	core.RenderImage(b, func() { settle(pg) }, func() {
		ps := pg.scripts
		require.NotNil(t, ps)
		renders := ps.renders
		_, err := ps.engine.RunString(`document.title = "New title"`)
		require.NoError(t, err)
		assert.True(t, eventually(func() bool {
			b.AsyncLock()
			defer b.AsyncUnlock()
			return pg.Title == "New title"
		}), "the title of the page")
		assert.Equal(t, renders, ps.renders, "not read whole")
	})
}

// TestScriptsShadowDOM tests that the content of the shadow root of an
// element is rendered in its place (as the votes of the posts of reddit.com,
// in their shadow roots), with the children assigned to its slots in them,
// that the style sheets of the shadow tree apply only to it (with :host for
// the host and ::slotted() for the children in its slots), and that those
// of the page do not apply to it.
func TestScriptsShadowDOM(t *testing.T) {
	b, pg := newScriptPage(t, map[string]string{
		"/": `<html><head><style>p { color: rgb(0, 0, 255) } b { color: rgb(0, 128, 0) }</style></head><body>
			<p id="page">page</p>
			<x-post id="post"><span slot="title">Title</span><div id="body">Body</div><i slot="nowhere">hidden</i></x-post>
			<script>
			const r = document.getElementById("post").attachShadow({ mode: "open" });
			r.innerHTML = '<style>:host { display: block; padding: 7px } p { color: rgb(255, 0, 0) } ::slotted(div) { color: rgb(255, 0, 255) }</style>' +
				'<p>Votes</p><slot name="title"></slot><div><slot></slot></div><p>Share</p>';
			</script></body></html>`,
	})
	core.RenderImage(b, func() { settle(pg) }, func() {
		texts := pageTexts(b, pg)
		assert.Regexp(t, `page.*Votes.*Title.*Body.*Share`, texts, "the shadow content, with the children in its slots")
		assert.NotContains(t, texts, "hidden", "in no slot")
		color := func(text string) string {
			b.AsyncLock()
			defer b.AsyncUnlock()
			c := ""
			pg.WalkDown(func(n tree.Node) bool {
				if tx, ok := n.(*core.Text); ok && strings.Contains(tx.Text, text) && c == "" {
					c = colors.AsHex(colors.ToUniform(tx.Styles.Color))
				}
				return tree.Continue
			})
			return c
		}
		assert.Equal(t, "#0000FF", color("page"), "the rules of the shadow tree do not apply to the page")
		assert.Equal(t, "#FF0000", color("Votes"), "nor those of the page to the shadow tree")
		assert.Equal(t, "#FF00FF", color("Body"), "::slotted()")
		b.AsyncLock()
		defer b.AsyncUnlock()
		var host *core.WidgetBase
		pg.WalkDown(func(n tree.Node) bool {
			if wb := core.AsWidget(n); wb != nil && wb.Property("id") == "post" {
				host = wb
			}
			return tree.Continue
		})
		if assert.NotNil(t, host) {
			assert.InDelta(t, 7*pg.pxDots(), host.Styles.Padding.Top.Dots, 0.5, ":host")
		}
	})
}

// TestAbsoluteNoFlowSpace tests that an absolute element (as a list of links
// to skip to the parts of the page) takes no space from the items of a page
// that is a grid, whose track has a minimum of 0.
func TestAbsoluteNoFlowSpace(t *testing.T) {
	b, pg := newScriptPage(t, map[string]string{
		"/": `<html><body style="display: grid; grid-template-columns: minmax(0, 1fr); margin: 0">` +
			`<ul style="position: absolute; width: 300px"><li>skip</li></ul><div id="main">hello there</div></body></html>`,
	})
	core.RenderImage(b, func() { settle(pg) }, core.Locked(b, func() {
		found := false
		pg.WalkDown(func(n tree.Node) bool {
			wb := core.AsWidget(n)
			if wb == nil || found {
				return tree.Break
			}
			if wb.Property("id") == "main" {
				found = true
				assert.InDelta(t, pg.Geom.Size.Actual.Content.X, wb.Geom.Size.Actual.Total.X, 30)
			}
			return tree.Continue
		})
		assert.True(t, found)
	}))
}

// TestScriptsLiveFetch tests that a page shows the parts of a response that
// it fetches as they come (as an answer of a chat), and that closing the
// page ends the request.
func TestScriptsLiveFetch(t *testing.T) {
	next, ended := make(chan bool), make(chan bool, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/answer" {
			w.Header().Set("Content-Type", "text/html")
			io.WriteString(w, `<html><body><p id="out">none</p><script>
				(async () => {
					const r = await fetch("/answer");
					let s = "";
					for await (const x of r.body.pipeThrough(new TextDecoderStream())) {
						s += x;
						document.getElementById("out").textContent = s;
					}
				})();
			</script></body></html>`)
			return
		}
		for _, s := range []string{"Hello", " there"} {
			io.WriteString(w, s)
			w.(http.Flusher).Flush()
			select {
			case <-next:
			case <-r.Context().Done():
				ended <- true
				return
			}
		}
	}))
	defer srv.Close()
	b := core.NewBody()
	b.Styler(func(s *styles.Style) { s.Min.X.Dp(800); s.Min.Y.Dp(600) })
	pg := NewPage(b)
	pg.OpenURL(srv.URL+"/", nil)
	core.RenderImage(b, func() { settle(pg) }, func() {
		shows := func(want string) bool {
			return eventually(func() bool { return pageTexts(b, pg) == want })
		}
		assert.True(t, shows("Hello"), pageTexts(b, pg))
		next <- true
		assert.True(t, shows("Hello there"), pageTexts(b, pg))
		pg.scripts.engine.Close()
		select {
		case <-ended:
		case <-time.After(3 * time.Second):
			t.Error("the request goes on")
		}
	})
}

// TestScriptsBlobImage tests an image whose source is the object URL of a
// blob of the bytes of an image.
func TestScriptsBlobImage(t *testing.T) {
	b, pg := newScriptPage(t, map[string]string{
		"/": `<html><body><img id="im"><script>
			const s = atob("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==");
			const bytes = Uint8Array.from(s, c => c.charCodeAt(0));
			document.getElementById("im").src = URL.createObjectURL(new Blob([bytes], { type: "image/png" }));
		</script></body></html>`,
	})
	core.RenderImage(b, func() { settle(pg) }, func() {
		assert.True(t, eventually(func() bool {
			b.AsyncLock()
			defer b.AsyncUnlock()
			found := false
			pg.WalkDown(func(n tree.Node) bool {
				if im, ok := n.(*core.Image); ok && im.Image != nil && im.Image.Bounds().Dx() == 1 {
					found = true
				}
				return tree.Continue
			})
			return found
		}), "the image is shown")
	})
}

// TestScriptsScroll tests that scripts get where the page is scrolled to
// and how high it is, that the boxes of elements are in the viewport, and
// that the element at a position of it is found, once it is scrolled (as
// for the fixed canvas of kaioreilly.com, whose lines did not scroll, and
// whose marbles were removed, for a page of no height).
func TestScriptsScroll(t *testing.T) {
	b, pg := newScriptPage(t, map[string]string{
		"/": `<html><body style="margin: 0"><div id="a" style="height: 1000px">a</div><div id="b" style="height: 2000px">b</div>
<script>var got = []; addEventListener("scroll", () => got.push(scrollY));</script></body></html>`,
	})
	run := func(js string) string {
		v, err := pg.scripts.engine.RunString(js)
		assert.NoError(t, err)
		return fmt.Sprint(v)
	}
	const state = `(e => [scrollY, pageYOffset, document.documentElement.scrollTop, Math.abs(document.documentElement.scrollHeight - 3000) <= 1,
		document.scrollingElement.scrollHeight > 2999, Math.round(e.getBoundingClientRect().top), e.offsetTop, document.elementFromPoint(20, 30).id].join())(document.getElementById("b"))`
	core.RenderImage(b, func() { settle(pg) }, func() {
		assert.Equal(t, "0,0,0,true,true,1000,1000,a", run(state))
		b.AsyncLock()
		sb := b.Scrolls[math32.Y] // (the page scrolls in the frame that it is in)
		scroll := func(y float32) {
			sb.Value = y * pg.pxDots()
			b.ScrollChanged(math32.Y, sb)
		}
		scroll(1100)
		b.AsyncUnlock()
		assert.Eventually(t, func() bool { return run("scrollY") != "0" }, 3*time.Second, 20*time.Millisecond)
		assert.Equal(t, "1100,1100,1100,true,true,-100,1000,b", run(state))
		assert.Equal(t, "130", run(`String(new MouseEvent("click", {clientY: 130 - scrollY}).pageY)`))
		b.AsyncLock()
		scroll(500)
		b.AsyncUnlock()
		assert.Eventually(t, func() bool { return run("String(got.at(-1))") == "500" }, 3*time.Second, 20*time.Millisecond, "in the scroll event")
	})
}

// TestScriptsResizeSeen tests that the scripts get a resize event when the
// viewport changes, without the page being rendered again, and also if a
// script has gotten the new size before it.
func TestScriptsResizeSeen(t *testing.T) {
	b, pg := newScriptPage(t, map[string]string{
		"/": `<html><body><script>var width = innerWidth, resizes = 0; addEventListener("resize", () => { width = innerWidth; resizes++; }); var read = innerWidth;
setInterval(() => { read = innerWidth; }, 1);</script></body></html>`,
	})
	run := func(js string) string {
		v, err := pg.scripts.engine.RunString(js)
		assert.NoError(t, err)
		return fmt.Sprint(v)
	}
	core.RenderImage(b, func() { settle(pg) }, func() {
		before := run("String(width)")
		assert.Equal(t, before, run("String(innerWidth)"))
		narrowPage(b, pg)
		assert.Eventually(t, func() bool { return run("String(innerWidth)") != before }, 3*time.Second, 20*time.Millisecond, "the viewport changed")
		assert.Eventually(t, func() bool { return run("String(width === innerWidth && resizes > 0)") == "true" }, 3*time.Second, 20*time.Millisecond)
		n := run("String(resizes)")
		time.Sleep(100 * time.Millisecond)
		assert.Equal(t, n, run("String(resizes)"), "once")
	})
}

// TestScriptsEditableKeys tests an editor that gets the keys by the input
// events of an editable element in its shadow tree, which it focuses when
// it is clicked (as the math fields of MathLive): it gets the keys typed in
// the page, until something else is clicked; and changes in its shadow tree
// are not reported to the observers outside of it.
func TestScriptsEditableKeys(t *testing.T) {
	b, pg := newScriptPage(t, map[string]string{"/": `<html><body style="margin:0">
<div id="ed" style="height:100px;width:200px"></div><div id="other" style="height:100px;width:200px;background:#eee"></div><script>
const ed = document.getElementById("ed"), log = [];
const r = ed.attachShadow({ mode: "open" });
r.innerHTML = '<p id="shown">text</p><span id="sink" contenteditable="true"></span>';
const sink = r.getElementById("sink");
new MutationObserver(() => log.push("mutated")).observe(ed, { childList: true, characterData: true, subtree: true });
sink.addEventListener("keydown", e => { if (e.key === "x") e.preventDefault(); });
sink.addEventListener("input", e => { log.push(e.data || e.inputType); r.getElementById("shown").textContent += e.data; });
for (const k of ["focus", "blur"]) ed.addEventListener(k, () => log.push(k + ":" + document.activeElement.id + ":" + (r.activeElement && r.activeElement.id)));
ed.addEventListener("click", () => sink.focus());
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
		}
		click(20, 20)
		logged("focus:ed:sink")
		settle(pg)
		for _, r := range "ax+" {
			src.KeyChord(r, 0, 0)
		}
		src.KeyChord(0, key.CodeBackspace, 0)
		logged("focus:ed:sink a + deleteContentBackward")
		click(20, 150)
		logged("focus:ed:sink a + deleteContentBackward blur::null")
		src.KeyChord('b', 0, 0)
		time.Sleep(50 * time.Millisecond)
		logged("focus:ed:sink a + deleteContentBackward blur::null")
	})
}

// TestScriptsEnterWhileRunning tests submitting a form with Enter as the
// scripts of the page run, which reads the state of its controls that the
// scripts have changed: it does not run them in the goroutine of the events
// of the window (as for a search of craigslist.org, which crashed).
func TestScriptsEnterWhileRunning(t *testing.T) {
	b, pg := newScriptPage(t, map[string]string{
		"/": `<html><body><form action="/search"><input id="q" name="q" value="desk"><input type="checkbox" name="a" id="a" style="display:none">
<input type="checkbox" name="b" id="b" style="display:none" checked></form><script>
document.getElementById("a").checked = true;
document.getElementById("b").checked = false;
var n = 0;
setInterval(() => { const end = Date.now() + 20; while (Date.now() < end) [1, 2, 3].map(x => { n += x; return Math.max(n, x); }); }, 1);
</script></body></html>`,
		"/search": `<html><body><p>Results</p></body></html>`,
	})
	core.RenderImage(b, func() { pg.wait(); time.Sleep(100 * time.Millisecond) }, func() {
		b.AsyncLock()
		pg.WidgetWalkDown(func(cw core.Widget, cwb *core.WidgetBase) bool {
			if tf, ok := cw.(*core.TextField); ok {
				tf.HandleEvent(events.NewKey(events.KeyChord, '\r', key.CodeReturnEnter, 0))
				return tree.Break
			}
			return tree.Continue
		})
		b.AsyncUnlock()
		assert.True(t, eventually(func() bool { return strings.Contains(pageTexts(b, pg), "Results") }), pageTexts(b, pg))
	})
	assert.Equal(t, "https://example.com/search?q=desk&a=on", pg.currentURL())
}
