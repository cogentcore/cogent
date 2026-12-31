// Copyright (c) 2023, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

// Package web provides a cross-platform web browser.
package web

//go:generate core generate -add-types

import (
	"bytes"
	"cogentcore.org/cogent/web/script"
	"context"
	"fmt"
	"image"
	"io"
	"log/slog"
	"math"
	"net/http"
	neturl "net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"cogentcore.org/core/core"
	"cogentcore.org/core/events"
	"cogentcore.org/core/events/key"
	"cogentcore.org/core/htmlcore/htmlengine"
	"cogentcore.org/core/icons"
	"cogentcore.org/core/math32"
	"cogentcore.org/core/styles"
	"cogentcore.org/core/styles/abilities"
	"cogentcore.org/core/styles/units"
	"cogentcore.org/core/tree"
	"golang.org/x/net/html"
)

// Page represents one web browser page.
type Page struct {
	core.Frame

	// The history of URLs that have been visited. The oldest page is first.
	History []string `set:"-"`

	// Current is the index in [Page.History] of the page that is shown,
	// which is before the end of it after going back.
	Current int `set:"-"`

	// Context has the settings of the [htmlengine.Context] that each page is
	// read with (a new one for each page, made by [htmlengine.Context.NewPage]).
	Context *htmlengine.Context `set:"-"`

	// OpenNewTab, if set, opens the given (absolute) URL in a new tab, for
	// links that are clicked with the meta or control key.
	OpenNewTab func(url string) `set:"-" display:"-"`

	// Title is the title of the page that is shown (of its title element).
	Title string `set:"-"`

	// OnOpen, if set, is called with the URL of a page when it starts
	// opening and when it is opened (or stopped), as for updating a toolbar.
	OnOpen func(url string) `set:"-" display:"-"`

	// Scripts is whether the scripts (JavaScript) of the pages are run,
	// which they are by default. It applies to the pages opened after it
	// is changed (see [Page.SetScripts]).
	Scripts bool `set:"-"`

	// zoom is the zoom factor of the page that is shown (or being opened),
	// from the settings of its site (see [SiteSettings]), or 0 for none.
	zoom float32

	// loading is the URL of the page that is being opened, if any.
	loading string

	// failed is the URL of the page that last failed to open, if any since
	// a page was opened, which the address field keeps (and Reload opens).
	failed string

	// load is the number of the latest page that has started opening, so
	// that the opening of another one (and stopping) cancels earlier ones.
	load atomic.Int64

	// loads is the opening of pages in progress, for tests.
	loads pendingLoads

	// shown is closed when the page is first shown, which the opening of
	// a page waits for before it updates the page (with AsyncLock).
	shown     chan struct{}
	shownOnce sync.Once

	// media is what is needed to read the page that is shown again when the
	// width of its viewport crosses a boundary of its media (see
	// [Page.SizeFinal]), checkedWidth is the last width checked for that,
	// and mediaTimer is the pending read of it for that width, if any.
	media        *pageMedia
	checkedWidth float32

	// checkedHeight is the last height of the viewport that was checked,
	// for pages that use it (see [htmlengine.Context.ViewportHeightUsed]).
	checkedHeight float32
	mediaTimer    *time.Timer

	// mediaReads are the last sizes of the viewport that the page was
	// read again for (see [Page.checkMedia]), the last last, and
	// mediaReadAt when the last was, for stopping sizes that alternate.
	mediaReads  [2]math32.Vector2
	mediaReadAt time.Time

	// scripts is the state of the scripts of the page that is shown, if
	// it is run with scripts.
	scripts *pageScripts

	// pdf is the PDF document that was last shown as the page, if any (see
	// [Page.shownPDF]).
	pdf *pagePDF

	// frames are the pages in the frames of the iframes of the page that
	// is shown, by their elements (see frames.go).
	frames map[*html.Node]*Page

	// videos are the videos of the video elements of the page that is
	// shown, by their elements (see video.go).
	videos map[*html.Node]*pageVideo

	// mediaEngine is the engine of the scripts of the page, if any, which
	// its videos send the events of their playing to (see video.go), from
	// the goroutines of their playing.
	mediaEngine atomic.Pointer[script.Engine]

	// frameOpens are the pages to open in the frames of iframes that do
	// not have pages yet, by their elements, as for a form submitted to
	// an iframe as soon as it is inserted (see pageScripts.submitFrame).
	frameOpens map[*html.Node]func(fp *Page)

	// frame is the state of the page as the page of a frame of another
	// page, or nil for a page that is not in a frame.
	frame *frame

	// onConsole, if set, is called when the scripts of the page (or of its
	// frames) log a message to the console, from any goroutine (see
	// [ConsolePanel]), and onShowConsole shows the console.
	onConsole func()

	// viewportW and viewportH are the width and height of the viewport of
	// the page in its last layout, in CSS px (as float32 bits), for its
	// scripts, which run without its lock.
	viewportW, viewportH atomic.Uint32

	// dots is the number of pixels of a CSS px in the last layout of the
	// page (as float32 bits), for its scripts (see Page.pixelRatio).
	dots atomic.Uint32

	// scrolled is where the page is scrolled to in its last layout, or
	// after it, for its scripts, which run without its lock.
	scrolled atomic.Pointer[pageScroll]

	// preLayout is the function of [core.Scene.PreLayout] for the content
	// of the page, as of its last layout, with which new content is laid
	// out before it is shown (see [Page.preLayoutContent]).
	preLayout atomic.Pointer[func(core.Widget)]

	// openedBy is how the page that is being opened was opened (by a
	// link, a script or a form of the page before it), for the verbose
	// console (see [SettingsData.VerboseConsole]).
	openedBy      string
	onShowConsole func()

	// browser is the browser that the page is in, if any (see
	// [Browser.adoptPage]).
	browser *Browser
}

// pageMedia is what is needed to read a page that is shown again for
// another width of its viewport: its context, HTML and resources.
type pageMedia struct {
	ctx   *htmlengine.Context
	html  []byte
	url   string // the final URL of the page
	cache *resourceCache
}

// mediaDelay is how long the width of the viewport of a page must stay
// across a boundary of its media before the page is read again for it,
// so that it is not read again for each step of resizing a window.
const mediaDelay = 250 * time.Millisecond

var _ tree.Node = (*Page)(nil)

func (pg *Page) Init() {
	pg.Frame.Init()
	pg.Context = htmlengine.NewContext()
	pg.Context.GetURL = withCookies(pg.Context.GetURL)
	pg.Context.OpenURL = pg.OpenURL
	pg.Context.PostURL = pg.postURL
	pg.Context.WebFonts = true
	pg.Scripts = true
	pg.shown = make(chan struct{})
	pg.OnShow(func(e events.Event) { pg.setShown() })
	// the scripts can scroll and show context menus themselves (input.go);
	// a right click on nothing that can be pressed goes to the scene
	pg.OnFirst(events.Scroll, func(e events.Event) {
		if ps := pg.scripts; ps != nil {
			ps.wheelAt(e)
		}
	})
	var menuScene *core.Scene
	pg.OnShow(func(e events.Event) {
		if pg.Scene == nil || pg.Scene == menuScene {
			return
		}
		sc := pg.Scene
		menuScene = sc
		sc.OnFirst(events.ContextMenu, func(e events.Event) {
			if ps := pg.scripts; ps != nil && pg.This != nil && pg.Scene == sc {
				ps.contextMenuAt(sc, e)
			}
		})
	})
	// the scripts get the events of the mouse moving over the elements
	pg.On(events.MouseMove, func(e events.Event) {
		if ps := pg.scripts; ps != nil {
			ps.hoverAt(e.WindowPos())
			ps.moveAt(e, false)
		}
	})
	// and of it moving with a button pressed (as to drag a splitter)
	pg.On(events.MouseDrag, func(e events.Event) {
		if ps := pg.scripts; ps != nil {
			ps.moveAt(e, true)
		}
	})
	// and of its buttons being pressed and released (see pageScripts.pressAt)
	pg.On(events.MouseDown, func(e events.Event) {
		if ps := pg.scripts; ps != nil {
			ps.pressAt(e, true)
		}
	})
	pg.On(events.MouseUp, func(e events.Event) {
		if ps := pg.scripts; ps != nil {
			ps.pressAt(e, false)
		}
	})
	pg.On(events.MouseLeave, func(e events.Event) {
		if ps := pg.scripts; ps != nil {
			ps.hoverAt(image.Point{-1, -1})
		}
	})
	// and the keys typed in an editable element that they focused, while
	// the page has the focus for it (see focusKeys)
	pg.On(events.KeyChord, func(e events.Event) {
		ps := pg.scripts
		if ps == nil || ps.engine == nil {
			return
		}
		if n := ps.engine.KeyFocus(); n != nil {
			e.SetHandled()
			props := keyProps(e)
			ps.engine.Dispatch(n, "keydown", props, func(bool) { ps.engine.Dispatch(n, "keyup", props, nil) })
		}
	})
	pg.On(events.FocusLost, func(e events.Event) {
		if ps := pg.scripts; ps != nil && ps.engine != nil {
			if n := ps.engine.KeyFocus(); n != nil {
				ps.engine.Blur(n)
			}
		}
	})
	pg.Styler(func(s *styles.Style) {
		s.Grow.Set(1, 1)
		s.Shrink.X = 1 // to the width of the frame it scrolls in, as a viewport
		s.Direction = styles.Column
	})
}

// historyMode is how the opening of a page changes the history.
type historyMode int

const (
	// historyNew adds the page after the current one, removing those
	// after it (that were gone back from).
	historyNew historyMode = iota

	// historyAt makes the page at the given index the current one,
	// as for going back, going forward, and reloading.
	historyAt
)

// errStopped is the error of resources that are not gotten after
// the opening of their page has been stopped. It is a [context.Canceled],
// which htmlcore does not log.
var errStopped = fmt.Errorf("stopped: %w", context.Canceled)

// OpenURL opens the page at the given url, which is added to the history.
func (pg *Page) OpenURL(url string, e events.Event) {
	// a link clicked with the meta or control key opens in a new tab,
	// as in browsers
	if e != nil && pg.OpenNewTab != nil && e.HasAnyModifier(key.Meta, key.Control) {
		if cur := pg.currentURL(); cur != "" {
			if u, err := htmlengine.ParseRelativeURL(url, cur); err == nil {
				url = u.String()
			}
		}
		pg.OpenNewTab(url)
		return
	}
	// a link to a fragment of the page that is shown scrolls to it
	if cur := pg.currentURL(); cur != "" && pg.loading == "" {
		if u, err := htmlengine.ParseRelativeURL(url, cur); err == nil && u.Fragment != "" {
			c, err := neturl.Parse(cur)
			if err == nil && u.Scheme == c.Scheme && u.Host == c.Host && u.Path == c.Path && u.RawQuery == c.RawQuery {
				pg.History = append(pg.History[:min(pg.Current+1, len(pg.History))], u.String())
				pg.Current = len(pg.History) - 1
				pg.scrollToFragment(u.Fragment)
				pg.opened(u.String())
				return
			}
		}
	}
	pg.open(url, historyNew, 0, 0)
}

// scrollToFragment scrolls to the widget of the element with the given id
// (or the a element with the given name), returning whether there is one.
func (pg *Page) scrollToFragment(id string) bool {
	if id == "" {
		return false
	}
	if p := pg.shownPDF(); p != nil {
		return p.view.ScrollToPage(pdfFragmentPage(id) - 1)
	}
	var target core.Widget
	for n := range pg.All() {
		w, ok := n.(core.Widget)
		if !ok {
			continue
		}
		wb := w.AsWidget()
		if pid, _ := wb.Property("id").(string); pid == id {
			target = w
			break
		}
		if name, _ := wb.Property("name").(string); name == id && wb.Property("tag") == "a" {
			target = w
			break
		}
	}
	if target == nil {
		target = pg.fragmentContainer(id)
	}
	if target == nil {
		return false
	}
	target.AsWidget().ScrollThisToTop()
	return true
}

// fragmentContainer returns the innermost widget that the element with
// the given id is in, for an element without a widget of its own (as the
// headings of Wikipedia, which are inline in the text of their parent),
// or nil if there is none.
func (pg *Page) fragmentContainer(id string) core.Widget {
	// the document, from the node of any widget
	var root *html.Node
	for _, cwb := range pg.AllWidgets() {
		if n, ok := cwb.Property("node").(*html.Node); ok && n != nil {
			root = n
			break
		}
	}
	for root != nil && root.Parent != nil {
		root = root.Parent
	}
	el := findElementID(root, id)
	if el == nil {
		return nil
	}
	// the widgets of the element and its ancestors: the last of them in
	// the walk is the innermost
	ancestors := map[*html.Node]bool{}
	for n := el; n != nil; n = n.Parent {
		ancestors[n] = true
	}
	var target core.Widget
	pg.WidgetWalkDown(func(cw core.Widget, cwb *core.WidgetBase) bool {
		n, _ := cwb.Property("node").(*html.Node)
		if n == nil {
			return tree.Continue
		}
		if !ancestors[n] {
			return tree.Break // not in this subtree
		}
		target = cw
		return tree.Continue
	})
	return target
}

// findElementID returns the element in the given tree with the given id
// (or the a element with the given name), or nil if there is none.
func findElementID(n *html.Node, id string) *html.Node {
	if n == nil {
		return nil
	}
	if n.Type == html.ElementNode {
		for _, a := range n.Attr {
			if (a.Key == "id" || a.Key == "name" && n.Data == "a") && a.Val == id {
				return n
			}
		}
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if f := findElementID(c, id); f != nil {
			return f
		}
	}
	return nil
}

// Back opens the previous page in the history, if there is one.
func (pg *Page) Back() {
	if pg.Current > 0 {
		pg.open(pg.History[pg.Current-1], historyAt, pg.Current-1, 0)
	}
}

// Forward opens the next page in the history, after going back.
func (pg *Page) Forward() {
	if pg.Current < len(pg.History)-1 {
		pg.open(pg.History[pg.Current+1], historyAt, pg.Current+1, 0)
	}
}

// Reload opens the current page again, or the page that last failed to
// open, if any.
func (pg *Page) Reload() {
	if pg.failed != "" {
		pg.open(pg.failed, historyNew, 0, 0)
		return
	}
	if pg.Current < len(pg.History) {
		pg.open(pg.History[pg.Current], historyAt, pg.Current, 0)
	}
}

// Stop stops the opening of a page, keeping the page that is shown.
func (pg *Page) Stop() {
	if pg.loading == "" {
		return
	}
	pg.load.Add(1) // cancels it
	pg.loading = ""
	pg.opened(pg.currentURL())
}

// Destroy stops the page, as when its tab is closed: the opening of a page,
// and its scripts, frames and videos, which would otherwise keep running,
// and keep all of the page in memory.
func (pg *Page) Destroy() {
	pg.load.Add(1) // cancels the opening of a page
	if pg.mediaTimer != nil {
		pg.mediaTimer.Stop()
	}
	pg.closeFrames()
	pg.closeVideos()
	pg.showScripts(nil)
	pg.Frame.Destroy()
}

// IsLoading returns whether a page is being opened.
func (pg *Page) IsLoading() bool {
	return pg.loading != ""
}

// currentURL returns the URL of the page that is shown, if any.
func (pg *Page) currentURL() string {
	if pg.Current < len(pg.History) {
		return pg.History[pg.Current]
	}
	return ""
}

// opened calls [Page.OnOpen] with the given url, if it is set.
func (pg *Page) opened(url string) {
	if pg.OnOpen != nil {
		pg.OnOpen(url)
	}
}

// maxRedirects is the largest number of meta refresh redirects
// that are followed from a page.
const maxRedirects = 5

// open opens the given url in another goroutine, with the given change to
// the history (at the given index for [historyAt]), after the given number
// of meta refresh redirects. It is read with a new context into a new frame,
// which replaces the content of the page when it has been read, unless the
// opening of another page has started (or it was stopped) by then.
func (pg *Page) open(url string, mode historyMode, index, redirects int) {
	pg.openPost(url, nil, mode, index, redirects)
}

// postURL opens the page of the given URL with a POST request with the
// given body of the given content type, as for a form that is submitted
// with the POST method.
func (pg *Page) postURL(url, contentType string, body []byte, e events.Event) {
	pg.openPost(url, &postRequest{contentType: contentType, body: body}, historyNew, 0, 0)
}

// openPost is [Page.open] with the given POST request, if not nil (as for
// the submission of a form), instead of a GET request.
func (pg *Page) openPost(url string, post *postRequest, mode historyMode, index, redirects int) {
	// a URL relative to the current page (as of a link that is clicked) is
	// resolved first, for the settings of its site (as its zoom, which the
	// pages of lobste.rs opened from its links did not have) and history
	if cur := pg.currentURL(); cur != "" {
		if u, err := htmlengine.ParseRelativeURL(url, cur); err == nil {
			url = u.String()
		}
	}
	start := time.Now() // of the navigation, for the verbose console
	gen := pg.load.Add(1)
	canceled := func() bool { return pg.load.Load() != gen }
	openedBy := pg.openedBy // (for its console)
	pg.openedBy = ""
	pg.loading = url
	pg.failed = ""
	pg.opened(url)
	ctx := pg.Context.NewPage()
	ctx.DarkMode = Settings.darkPages()
	pg.zoom = Site(url).Zoom
	if pg.frame != nil {
		pg.zoom = pg.topPage().zoom // frames are zoomed with their page
	}
	ctx.Zoom = pg.zoom
	ctx.MediaHeight = pg.viewportHeight()
	ctx.MediaWidth = pg.viewportWidth()
	if ctx.MediaWidth <= 0 { // before the page has a size, as it is read in another goroutine
		ctx.MediaWidth = htmlengine.ScreenMediaWidth() / pg.zoomFactor()
	}
	scripts := pg.Scripts
	cache := &resourceCache{get: ctx.GetURL}
	ctx.GetURL = func(u string) (*http.Response, error) {
		if canceled() {
			return nil, errStopped
		}
		return cache.Get(u)
	}
	pg.loads.Add(1)
	go func() {
		defer pg.loads.Done()
		final := url
		content := newPageContent()
		var page []byte
		var resp *http.Response
		var err error
		if post != nil {
			resp, err = postPage(url, post)
		} else {
			resp, err = getPage(ctx, url)
		}
		if err == nil {
			if resp.Request != nil && resp.Request.URL != nil { // (none for a data: URL)
				final = resp.Request.URL.String()
			}
			ctx.PageURL = final
			page, err = io.ReadAll(resp.Body)
			resp.Body.Close()
			if err == nil && isPDF(resp.Header.Get("Content-Type"), page) {
				pg.openPDF(page, final, mode, index, canceled)
				return
			}
			if err == nil && scripts {
				// the page is shown by its scripts once they have run
				lt := loadTimes{start: start, gotten: time.Since(start), size: len(page)}
				if pg.openScripts(ctx, page, final, mode, index, cache, canceled, openedBy, lt) {
					return
				}
			}
			if err == nil {
				// its resources, in parallel, as it is read
				if doc, perr := html.Parse(bytes.NewReader(page)); perr == nil {
					prefetch(ctx.PrefetchURLs(doc), ctx.GetURL, ctx.WebFonts, ctx.ImageCache, canceled)
				}
				err = htmlengine.ReadHTML(ctx, content, bytes.NewReader(page))
			}
			if err == nil && !canceled() {
				pg.preLayoutContent(content)
			}
		}
		if canceled() {
			return
		}
		<-pg.shown // AsyncLock is not safe before then
		pg.AsyncLock()
		defer pg.AsyncUnlock()
		if canceled() {
			return
		}
		pg.showScripts(nil)
		if err != nil {
			pg.failed = pg.loading
		}
		pg.loading = ""
		if err != nil {
			core.ErrorSnackbar(pg, err, "Error opening page")
			pg.opened(pg.currentURL())
			pg.frameLoaded()
			return
		}
		// a page that redirects (as to a version for browsers without
		// JavaScript) is replaced by the page that it redirects to
		if ref := ctx.RefreshURL; ref != "" && redirects < maxRedirects {
			if u, err := htmlengine.ParseRelativeURL(ref, final); err == nil && u.String() != final {
				pg.open(u.String(), mode, index, redirects+1)
				return
			}
		}
		pg.setHistory(final, mode, index)
		pg.Context.PageURL = final
		pg.Title = ctx.Title
		pg.setMedia(&pageMedia{ctx: ctx, html: page, url: final, cache: cache})
		pg.setContent(content)
		if u, err := neturl.Parse(final); err == nil && u.Fragment != "" {
			// after it is laid out, as for scrolling to its position
			pg.Defer(func() { pg.scrollToFragment(u.Fragment) })
		} else if mode == historyNew {
			pg.scrollToTop()
		}
		pg.opened(final)
		pg.frameLoaded()
	}()
}

// SetScripts sets whether the scripts of the pages are run
// ([Page.Scripts]), and opens the current page again with it.
func (pg *Page) SetScripts(on bool) {
	pg.Scripts = on
	pg.Reload()
}

// zoomFactor returns the zoom factor of the page (1 if it is not zoomed),
// that of the top page for a page in a frame.
func (pg *Page) zoomFactor() float32 {
	if z := pg.topPage().zoom; z > 0 {
		return z
	}
	return 1
}

// pxDots returns the number of dots of a CSS px of the page, with its zoom,
// for the positions and sizes that its scripts get (as of the mouse and of
// the boxes of elements). It is of the top page, whose widget is not zoomed
// (unlike the widget of a page in a frame, which is in the zoomed content
// of its parent, so that the zoom was applied twice to the positions of
// the mouse in frames, as for the checkbox of reCAPTCHA, which was hovered
// to the right of it).
func (pg *Page) pxDots() float32 {
	t := pg.topPage()
	return t.Styles.UnitContext.Dots(units.UnitDp) * t.zoomFactor()
}

// pixelRatio returns the number of pixels of a CSS px in the page, with its
// zoom, as of its last layout, for its scripts (as devicePixelRatio), or
// that of the screen before it has one. It does not need the lock.
func (pg *Page) pixelRatio() float32 {
	if d := math.Float32frombits(pg.dots.Load()); d > 0 {
		return d
	}
	return htmlengine.DevicePixelRatio()
}

// focusKeys gives the page itself the focus, for the keys of an editable
// element that a script focused, which has no widget that gets keys (see
// [script.Engine.KeyFocus]).
func (pg *Page) focusKeys() {
	// (only while it is focused, so that Tab does not stop at the page)
	pg.Styles.SetAbilities(true, abilities.Focusable)
	pg.SetFocusQuiet()
	pg.Styles.SetAbilities(false, abilities.Focusable)
}

// zoomLevels are the zoom factors that zooming in and out steps through,
// as in browsers.
var zoomLevels = []float32{0.25, 0.33, 0.5, 0.67, 0.75, 0.8, 0.9, 1, 1.1, 1.25, 1.5, 1.75, 2, 2.5, 3, 4, 5}

// StepZoom zooms the page in (for a positive step) or out (for a negative
// one) to the next of the zoom levels, or back to 100% for a zero step.
func (pg *Page) StepZoom(step int) {
	z := pg.zoomFactor()
	switch {
	case step == 0:
		z = 1
	case step > 0:
		for _, l := range zoomLevels {
			if l > z+0.001 {
				z = l
				break
			}
		}
	default:
		for i := len(zoomLevels) - 1; i >= 0; i-- {
			if zoomLevels[i] < z-0.001 {
				z = zoomLevels[i]
				break
			}
		}
	}
	pg.SetZoom(z)
}

// SetZoom sets the zoom factor of the page (1 for 100%), and saves it for
// the pages of its site (see [SiteSettings]), as browsers do. The page is
// read again for it (as the scripts have made it, if they run).
func (pg *Page) SetZoom(zoom float32) {
	if zoom == 1 {
		zoom = 0
	}
	if zoom == pg.zoom {
		return
	}
	if cur := pg.currentURL(); cur != "" {
		SetSite(cur, func(ss *SiteSettings) { ss.Zoom = zoom })
	}
	pg.applyZoom(zoom)
	if cur := pg.currentURL(); cur != "" {
		pg.opened(cur) // for the toolbar to show the zoom
	}
}

// applyZoom reads the page again for the given zoom factor (0 for none),
// and the pages of its frames, which are zoomed with it.
func (pg *Page) applyZoom(zoom float32) {
	pg.zoom = zoom
	for _, fp := range pg.frames {
		fp.applyZoom(zoom)
	}
	if p := pg.shownPDF(); p != nil {
		p.view.UpdateZoom(pg.zoomFactor())
		return
	}
	width := pg.viewportWidth()
	pg.checkedWidth = width
	if ps := pg.scripts; ps != nil {
		ps.engine.Post(func() {
			ps.base.Zoom = zoom
			ps.width = width
			ps.engine.ChangedFor("the zoom changed")
		})
		return
	}
	if pg.media != nil {
		pg.readMedia(pg.media, width)
	}
}

// setHistory sets the history for the page of the given URL that is
// opened, with the given change to the history.
func (pg *Page) setHistory(url string, mode historyMode, index int) {
	switch mode {
	case historyNew:
		pg.History = append(pg.History[:min(pg.Current+1, len(pg.History))], url)
		pg.Current = len(pg.History) - 1
	case historyAt:
		pg.Current = index
		pg.History[index] = url
	}
}

// newPageContent returns a new frame for the content of a page.
func newPageContent() *core.Frame {
	content := core.NewFrame()
	content.SetName("content")
	content.Styler(func(s *styles.Style) {
		s.Grow.Set(1, 1)
		s.Direction = styles.Column
		s.Padding.Zero()
		s.Gap.Zero()
	})
	return content
}

// FixedViewport returns the widget that the elements of the page with a
// fixed position are fixed in (see [core.FixedContainer]): its viewport,
// the frame of its tab, which it scrolls in, and not the window, which
// cut off the top of the pages that are all in a fixed element of the
// size of the viewport (as the sites made with Cogent Core content).
func (pg *Page) FixedViewport() core.Widget {
	if fr := core.AsFrame(pg.Parent); fr != nil {
		return fr
	}
	return pg
}

// SizeFinal sizes the page, and checks whether the page needs to be read
// again for the width of its viewport, as when its window is resized:
// when the width crosses a boundary of its media, it is read again (with
// its resources from a cache) once the width has stayed there for
// [mediaDelay], as browsers apply the @media rules of the new width.
func (pg *Page) SizeFinal() {
	pg.Frame.SizeFinal()
	// the size of the viewport, for the scripts, which do not read the
	// widgets without the lock of the page (see pageScripts.viewportSize)
	w, h := math.Float32bits(pg.viewportWidth()), math.Float32bits(pg.viewportHeight())
	lastW, lastH := pg.viewportW.Swap(w), pg.viewportH.Swap(h)
	dots := math.Float32bits(pg.pxDots())
	lastDots := pg.dots.Swap(dots)
	if ps := pg.scripts; (w != lastW || h != lastH || dots != lastDots) && ps != nil && ps.engine != nil {
		ps.engine.Post(func() {
			if ps.shown {
				ps.resizeIfNeeded()
			}
		})
	}
	if pg.Scene != nil {
		if pl := pg.Scene.PreLayout(pg); pl != nil {
			pg.preLayout.Store(&pl)
		}
	}
	pg.checkMedia()
}

// pageScroll is the position that a page is scrolled to, and the size of
// the page, in CSS px.
type pageScroll struct{ pos, size math32.Vector2 }

// ApplyScenePos positions the content of the page, as it does after it is
// laid out and when it is scrolled (in the frame that it is in, or in its
// own), and records where it is scrolled to. When that changes, it tells the
// scripts (see script.Engine.Scrolled), whose scroll handlers and
// IntersectionObservers check what is shown (as the feeds of reddit.com,
// which load more as their ends are shown).
func (pg *Page) ApplyScenePos() {
	pg.Frame.ApplyScenePos()
	dp := pg.pxDots()
	if dp <= 0 {
		return
	}
	fr := core.AsFrame(pg.Parent)
	sc := &pageScroll{pos: pg.Geom.Scroll}
	if fr != nil {
		sc.pos.SetAdd(fr.Geom.Scroll)
	}
	sc.pos = sc.pos.MulScalar(-1 / dp)
	for d := math32.X; d <= math32.Y; d++ {
		size, _, _ := pg.ScrollValues(d)
		if fr != nil {
			psize, _, _ := fr.ScrollValues(d)
			size = max(size, psize)
		}
		sc.size.SetDim(d, size/dp)
	}
	last := pg.scrolled.Swap(sc)
	if last == nil || last.pos == sc.pos {
		return
	}
	if ps := pg.scripts; ps != nil && ps.engine != nil {
		ps.engine.Scrolled()
	}
}

// viewportPos returns the position of the top left of the viewport of the
// page in its scene, which does not move as the page is scrolled.
func (pg *Page) viewportPos() math32.Vector2 {
	pos := pg.Geom.Pos.Content
	if fr := core.AsFrame(pg.Parent); fr != nil {
		pos.SetSub(fr.Geom.Scroll)
	}
	return pos
}

// preLayoutContent lays out the given new content of the page, which is
// not in it yet, as it will be in it (see [core.Scene.PreLayout]), without
// the lock of the page, so that laying it out again once it is shown, with
// the lock held, is quick (as the texts in it are shaped and wrapped from
// the caches of the text shaper): the page stays responsive meanwhile.
func (pg *Page) preLayoutContent(content *core.Frame) {
	if pl := pg.preLayout.Load(); pl != nil {
		(*pl)(content)
	}
}

// checkMedia checks whether the page needs to be read again for the
// width of its viewport (see [Page.SizeFinal]).
func (pg *Page) checkMedia() {
	m := pg.media
	if m == nil || pg.loading != "" {
		return
	}
	// the width, for the media of the page, and the height, if the page
	// used it (as for its height: 100%, of the viewport)
	w, h := pg.viewportWidth(), pg.viewportHeight()
	widthChanged := w > 0 && w != pg.checkedWidth
	heightChanged := h > 0 && h != pg.checkedHeight
	if !widthChanged && !heightChanged {
		return
	}
	if widthChanged {
		pg.checkedWidth = w
	}
	if heightChanged {
		pg.checkedHeight = h
	}
	pg.stopMediaTimer() // for an earlier size
	// (with the styles of its context locked, which its scripts may be
	// changing; see htmlengine.Context.PrepareReread)
	m.ctx.LockStyles()
	heightUsed := m.ctx.ViewportHeightUsed() && pg.checkedHeight > 0 && math32.Abs(pg.checkedHeight-m.ctx.MediaHeight) >= 1
	changed := m.ctx.MediaChanged(pg.checkedWidth)
	m.ctx.UnlockStyles()
	if !changed && !heightUsed {
		if ps := pg.scripts; widthChanged && ps != nil && ps.engine != nil {
			// its scripts still get the new width (as for the width of the
			// canvas of kaioreilly.com)
			ps.engine.Post(func() {
				ps.width = w
				if ps.shown {
					ps.resizeIfNeeded()
				}
			})
		}
		return
	}
	size := math32.Vec2(pg.checkedWidth, pg.checkedHeight)
	if pg.mediaAlternates(size, time.Now()) {
		if ps := pg.scripts; ps != nil && Settings.VerboseConsole {
			ps.log(slog.LevelDebug, fmt.Sprintf("the viewport alternates between %.0fx%.0f and %.0fx%.0f: not read again for it",
				size.X, size.Y, pg.mediaReads[1].X, pg.mediaReads[1].Y))
		}
		return
	}
	pg.loads.Add(1)
	pg.mediaTimer = time.AfterFunc(mediaDelay, func() {
		defer pg.loads.Done()
		if !pg.AsyncLockIfShown() {
			return
		}
		defer pg.AsyncUnlock()
		if pg.media == m && pg.loading == "" {
			pg.mediaTimer = nil
			pg.readMedia(m, pg.checkedWidth)
		}
	})
}

// stopMediaTimer stops the pending read of the page for another width, if any.
func (pg *Page) stopMediaTimer() {
	if pg.mediaTimer != nil && pg.mediaTimer.Stop() {
		pg.loads.Done()
	}
	pg.mediaTimer = nil
}

// mediaAlternates returns whether the page is not to be read again for
// the given size of its viewport at the given time, as the size that it
// was read for before the last one, shortly before: the size depends on
// how it is read (as with a scrollbar that the page needs at one size and
// not at the other), so reading it again would alternate between them
// endlessly (as on volkskrant.nl, every 0.4s). Otherwise it records the
// size as the one that the page is read for.
func (pg *Page) mediaAlternates(size math32.Vector2, now time.Time) bool {
	if size == pg.mediaReads[0] && size != pg.mediaReads[1] && now.Sub(pg.mediaReadAt) < 2*time.Second {
		return true
	}
	pg.mediaReads[0], pg.mediaReads[1] = pg.mediaReads[1], size
	pg.mediaReadAt = now
	return false
}

// setMedia sets what is needed to read the page that is shown again
// for another width of its viewport, or nil for one that is not (as a PDF
// document).
func (pg *Page) setMedia(m *pageMedia) {
	pg.stopMediaTimer()
	pg.media = m
	pg.mediaReads = [2]math32.Vector2{}
	if m == nil {
		return
	}
	pg.checkedWidth = m.ctx.MediaWidth
	pg.checkedHeight = m.ctx.MediaHeight
}

// readMedia reads the page that is shown again for the given width of
// its viewport, from the given media of it, in another goroutine. It
// replaces the page when it has been read, unless the opening of another
// page has started by then.
func (pg *Page) readMedia(m *pageMedia, width float32) {
	if ps := pg.scripts; ps != nil {
		// the document as the scripts have made it is read again
		height := pg.viewportHeight()
		why := fmt.Sprintf("the viewport is %.0fx%.0f (read for %.0fx%.0f)", width, height, ps.width, ps.height)
		ps.engine.Post(func() {
			ps.width, ps.height = width, height
			ps.engine.ChangedFor(why)
		})
		return
	}
	gen := pg.load.Add(1)
	canceled := func() bool { return pg.load.Load() != gen }
	ctx := pg.Context.NewPage()
	ctx.DarkMode = Settings.darkPages()
	ctx.Zoom = pg.zoom
	ctx.MediaWidth = width
	ctx.MediaHeight = pg.viewportHeight()
	ctx.PageURL = m.url
	ctx.GetURL = func(u string) (*http.Response, error) {
		if canceled() {
			return nil, errStopped
		}
		return m.cache.Get(u)
	}
	pg.loads.Add(1)
	go func() {
		defer pg.loads.Done()
		content := newPageContent()
		err := htmlengine.ReadHTML(ctx, content, bytes.NewReader(m.html))
		if canceled() || err != nil {
			return
		}
		if !pg.AsyncLockIfShown() {
			return
		}
		defer pg.AsyncUnlock()
		if canceled() {
			return
		}
		pg.setMedia(&pageMedia{ctx: ctx, html: m.html, url: m.url, cache: m.cache})
		pg.setContent(content)
	}()
}

// scrollToTop scrolls the frames that the page is in (and the page) to
// the top, as for a new page.
func (pg *Page) scrollToTop() {
	for n := tree.Node(pg); n != nil; n = n.AsTree().Parent {
		if fr := core.AsFrame(n); fr != nil {
			fr.ScrollDimToContentStart(math32.Y)
			fr.ScrollDimToContentStart(math32.X)
		}
		if pg.frame != nil {
			break // a page in a frame scrolls itself, not the page around it
		}
	}
}

// setShown records that the page (or the window that it is in, as for a
// tab in the background) has been shown, so that pages can be opened in it.
func (pg *Page) setShown() {
	pg.shownOnce.Do(func() { close(pg.shown) })
}

// wait waits for the opening of pages to finish, for tests.
func (pg *Page) wait() {
	pg.loads.Wait()
}

// MakeToolbar adds the toolbar items for the page (back, forward,
// reload or stop, and the address field) to the given plan.
func (pg *Page) MakeToolbar(p *tree.Plan) {
	makeToolbar(p, func() *Page { return pg })
}

// makeToolbar adds the toolbar items for the page that the given function
// returns, which is the current one when they are used (as for tabs),
// or nil if there is none.
func makeToolbar(p *tree.Plan, page func() *Page) {
	tree.AddAt(p, "back", func(w *core.Button) {
		w.SetIcon(icons.ArrowBack).SetTooltip("Back")
		w.OnClick(func(e events.Event) {
			e.SetHandled()
			if pg := page(); pg != nil {
				pg.Back()
			}
		})
		w.Updater(func() {
			pg := page()
			w.SetEnabled(pg != nil && pg.Current > 0)
		})
	})
	tree.AddAt(p, "forward", func(w *core.Button) {
		w.SetIcon(icons.ArrowForward).SetTooltip("Forward")
		w.OnClick(func(e events.Event) {
			e.SetHandled()
			if pg := page(); pg != nil {
				pg.Forward()
			}
		})
		w.Updater(func() {
			pg := page()
			w.SetEnabled(pg != nil && pg.Current < len(pg.History)-1)
		})
	})
	tree.AddAt(p, "reload", func(w *core.Button) {
		w.OnClick(func(e events.Event) {
			e.SetHandled()
			pg := page()
			switch {
			case pg == nil:
			case pg.IsLoading():
				pg.Stop()
			default:
				pg.Reload()
			}
		})
		w.Updater(func() {
			pg := page()
			if pg != nil && pg.IsLoading() {
				w.SetIcon(icons.Close).SetTooltip("Stop loading this page")
			} else {
				w.SetIcon(icons.Refresh).SetTooltip("Reload this page")
			}
			w.SetEnabled(pg != nil && (pg.IsLoading() || len(pg.History) > 0 || pg.failed != ""))
		})
	})
	tree.AddAt(p, "url", func(w *core.TextField) {
		w.SetPlaceholder("Address or search")
		w.Styler(func(s *styles.Style) {
			// one line, which scrolls (a long URL, as of a search with all
			// of its parameters, made it many lines high)
			s.SetTextWrap(false)
			s.Grow.Set(1, 0)
			s.Min.X.Em(30)
			s.Max.X.Ch(80)
		})
		w.Updater(func() {
			pg := page()
			switch {
			case pg == nil:
				w.SetText("")
			case pg.loading != "":
				w.SetText(pg.loading)
			case pg.failed != "":
				w.SetText(pg.failed)
			default:
				w.SetText(pg.currentURL())
			}
		})
		w.OnChange(func(e events.Event) {
			pg := page()
			text := strings.TrimSpace(w.Text())
			if pg == nil || text == "" || text == pg.currentURL() {
				return
			}
			pg.OpenURL(LocationURL(text), e)
		})
	})
	tree.AddAt(p, "zoom-out", func(w *core.Button) {
		w.SetIcon(icons.ZoomOut).SetTooltip("Zoom out")
		w.OnClick(func(e events.Event) {
			if pg := page(); pg != nil {
				pg.StepZoom(-1)
			}
		})
		w.Updater(func() { w.SetEnabled(page() != nil) })
	})
	tree.AddAt(p, "zoom", func(w *core.Button) {
		w.SetType(core.ButtonText)
		w.SetTooltip("Zoom of the page: click for actual size (100%)")
		w.OnClick(func(e events.Event) {
			if pg := page(); pg != nil {
				pg.StepZoom(0)
			}
		})
		w.Updater(func() {
			pg := page()
			pct := "100%"
			if pg != nil && pg.zoom > 0 {
				pct = fmt.Sprintf("%d%%", int(math32.Round(pg.zoom*100)))
			}
			w.SetText(pct)
			w.SetEnabled(pg != nil)
		})
	})
	tree.AddAt(p, "zoom-in", func(w *core.Button) {
		w.SetIcon(icons.ZoomIn).SetTooltip("Zoom in")
		w.OnClick(func(e events.Event) {
			if pg := page(); pg != nil {
				pg.StepZoom(1)
			}
		})
		w.Updater(func() { w.SetEnabled(page() != nil) })
	})
	tree.AddAt(p, "scripts", func(w *core.Button) {
		w.Updater(func() {
			pg := page()
			on := pg == nil || pg.Scripts
			errs := 0
			if pg != nil {
				for _, m := range pg.ScriptConsole() {
					if strings.HasPrefix(m, "ERROR") || strings.Contains(m, "] ERROR") { // (of the page or a frame)
						errs++
					}
				}
			}
			icon := icons.Code
			if !on {
				icon = icons.CodeOff
			}
			tip := "JavaScript is on"
			if !on {
				tip = "JavaScript is off"
			}
			if errs > 0 {
				icon = icons.BugReport
				tip += fmt.Sprintf(" (%d script errors on this page)", errs)
			}
			w.SetIcon(icon).SetTooltip(tip)
			w.SetEnabled(pg != nil)
		})
		w.SetMenu(func(m *core.Scene, _ image.Point) {
			pg := page()
			if pg == nil {
				return
			}
			text := "Turn off JavaScript"
			if !pg.Scripts {
				text = "Turn on JavaScript"
			}
			core.NewButton(m).SetText(text).SetIcon(icons.CodeOff).OnClick(func(e events.Event) {
				pg.SetScripts(!pg.Scripts)
			})
			core.NewButton(m).SetText("Script console").SetIcon(icons.Terminal).OnClick(func(e events.Event) {
				if pg.onShowConsole != nil {
					pg.onShowConsole() // in the panel of the browser
					return
				}
				pg.showConsole()
			})
			core.NewButton(m).SetText("Save page").SetIcon(icons.Download).SetTooltip("Save the document of the page as its scripts have made it (its DOM) to an HTML file in Downloads").OnClick(func(e events.Event) {
				pg.savePage()
			})
			core.NewButton(m).SetText("Clear cookies").SetIcon(icons.Delete).SetTooltip("Remove the cookies of all sites, including those saved").OnClick(func(e events.Event) {
				ClearCookies()
			})
		})
	})
	tree.AddAt(p, "cookies", func(w *core.Button) {
		w.SetIcon(icons.Cookie).SetTooltip("Show and edit the cookies of this site (of all sites if there is no page)")
		w.OnClick(func(e events.Event) {
			site := ""
			if pg := page(); pg != nil {
				if u, err := neturl.Parse(pg.currentURL()); err == nil {
					site = strings.TrimPrefix(u.Hostname(), "www.")
				}
			}
			ShowCookies(site)
		})
	})
}

// LocationURL returns the URL for the given location, as typed in the
// address field or given on the command line: a URL (with a scheme), a
// local file (an absolute or relative path, or one that exists), as a
// file:// URL, a domain (with a dot), as https, or otherwise a search.
func LocationURL(loc string) string {
	loc = strings.TrimSpace(loc)
	if strings.Contains(loc, "://") || strings.HasPrefix(loc, "about:") || strings.HasPrefix(loc, "data:") {
		return loc
	}
	path := loc
	if rest, ok := strings.CutPrefix(path, "~/"); ok {
		if home, err := os.UserHomeDir(); err == nil {
			path = filepath.Join(home, rest)
		}
	}
	isPath := filepath.IsAbs(path) || strings.HasPrefix(loc, "./") || strings.HasPrefix(loc, "../") || strings.HasPrefix(loc, "~/")
	if _, err := os.Stat(path); err == nil {
		isPath = true
	}
	if isPath {
		if abs, err := filepath.Abs(path); err == nil {
			return (&neturl.URL{Scheme: "file", Path: filepath.ToSlash(abs)}).String()
		}
	}
	if strings.Contains(loc, ".") && !strings.Contains(loc, " ") {
		return "https://" + loc
	}
	return "https://html.duckduckgo.com/html/?q=" + neturl.QueryEscape(loc) // works without JavaScript
}

// viewportWidth returns the width of the page in dp, which is the width of
// the viewport for the @media rules of its style sheets, or 0 (for the
// width of the screen) if it does not have one yet. As in browsers, it
// includes the vertical scrollbar of the frame that it scrolls in, so
// that the scrollbar does not change it (which, as a page can be read
// again for another width, could make it read again and again).
// viewportHeight returns the height of the viewport of the page in CSS
// px: of the frame that it scrolls in (as the tab of a browser, or the box
// of an iframe), or 0 if it does not have one yet, as for the percentage
// heights of the viewport and vh lengths ([htmlengine.Context.MediaHeight]),
// which were otherwise of the window, with the toolbar and tabs, so that
// the footer of google.com was below the bottom of the page, which
// always had a scrollbar.
func (pg *Page) viewportHeight() float32 {
	if fr := core.AsFrame(pg.Parent); fr != nil {
		if h, dp := fr.Geom.Size.Alloc.Content.Y, pg.pxDots(); h > 0 && dp > 0 {
			if fr.HasScroll[math32.X] {
				// with the height of its horizontal scrollbar, as for the
				// width (see viewportWidth): otherwise the page was read
				// again for the height without it, without which the
				// scrollbar was not needed, and so on, endlessly, every
				// 0.4s (as on volkskrant.nl)
				h += math32.Ceil(fr.Styles.ScrollbarWidth.Dots)
			}
			return h / dp
		}
	}
	return 0
}

func (pg *Page) viewportWidth() float32 {
	dp := pg.pxDots()
	if pg.frame != nil {
		// the page of a frame: the width of its iframe (which it scrolls
		// in, with its scrollbar, as innerWidth in browsers), or that of
		// the iframe element before it is laid out (the page of the frame
		// of the challenge of reCAPTCHA was read, and its scripts run, for
		// the width of the window, so that it overflowed its frame)
		if fr := core.AsFrame(pg.Parent); fr != nil && dp > 0 {
			if w := fr.Geom.Size.Alloc.Content.X; w > 0 {
				return w / dp
			}
		}
		if w, err := strconv.Atoi(strings.TrimSpace(htmlengine.GetAttr(pg.frame.node, "width"))); err == nil && w > 0 {
			return float32(w)
		}
		return htmlengine.IframeDefaultWidth
	}
	if w := pg.Geom.Size.Alloc.Content.X; w > 0 && dp > 0 {
		if fr := core.AsFrame(pg.Parent); fr != nil && fr.HasScroll[math32.Y] {
			w += math32.Ceil(fr.Styles.ScrollbarWidth.Dots)
		}
		return w / dp
	}
	if pg.Scene == nil {
		return 0
	}
	if rw := pg.Scene.RenderWindow(); rw != nil && rw.SystemWindow != nil && dp > 0 {
		return float32(rw.SystemWindow.Size().X) / dp
	}
	return 0
}

// pendingLoads counts the openings of pages in progress (see Page.loads),
// as a WaitGroup that can be added to while it is waited on (as when the
// page is read again for its media while a test waits for it to load).
type pendingLoads struct {
	mu   sync.Mutex
	n    int
	cond *sync.Cond
}

// Add adds the given number of openings in progress.
func (pl *pendingLoads) Add(n int) {
	pl.mu.Lock()
	defer pl.mu.Unlock()
	pl.n += n
	if pl.n <= 0 && pl.cond != nil {
		pl.cond.Broadcast()
	}
}

// Done records that an opening is done.
func (pl *pendingLoads) Done() { pl.Add(-1) }

// Wait waits until no opening is in progress.
func (pl *pendingLoads) Wait() {
	pl.mu.Lock()
	defer pl.mu.Unlock()
	if pl.cond == nil {
		pl.cond = sync.NewCond(&pl.mu)
	}
	for pl.n > 0 {
		pl.cond.Wait()
	}
}
