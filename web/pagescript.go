// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package web

import (
	"bytes"
	"fmt"
	"image"
	"log/slog"
	"maps"
	"math"
	"net/http"
	"net/url"
	neturl "net/url"
	"os"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"cogentcore.org/cogent/web/script"
	"cogentcore.org/core/base/errors"
	"cogentcore.org/core/colors"
	"cogentcore.org/core/core"
	"cogentcore.org/core/cursors"
	"cogentcore.org/core/events"
	"cogentcore.org/core/events/key"
	"cogentcore.org/core/htmlcore/css"
	"cogentcore.org/core/htmlcore/htmlengine"
	"cogentcore.org/core/keymap"
	"cogentcore.org/core/math32"
	"cogentcore.org/core/styles"
	"cogentcore.org/core/styles/abilities"
	"cogentcore.org/core/styles/states"
	"cogentcore.org/core/text/rich"
	"cogentcore.org/core/text/text"
	"cogentcore.org/core/tree"
	"golang.org/x/net/html"
)

// localStorage is the localStorage of the pages of the app, shared by its
// pages (by origin).
var localStorage = script.NewStorage()

// maxConsole is the number of console messages that a page keeps (the
// last ones), enough for those of the whole load of a page, which are
// saved with it (see [Page.saveDOM]): with 500, those of the start of the
// load of a watch page of youtube.com were gone a minute later.
const maxConsole = 10000

// pageScripts is the state of the scripts of a page (see [Page.Scripts]).
// Its fields other than the console are used in the tasks of its engine
// (with the lock of the page held, once it is shown).
type pageScripts struct {
	pg     *Page
	engine *script.Engine
	doc    *html.Node

	// base is the context that the page was first read with, whose
	// settings each reading of the document starts from.
	base *htmlengine.Context

	// ctx is the context that the document was last read with.
	ctx *htmlengine.Context

	// files are the paths of the files that the user has chosen, by the
	// input elements for them (*html.Node), for their widgets.
	files sync.Map

	// canvases are the canvases that the scripts have drawn on (canvas.go).
	canvases pageCanvases

	// wheel is the state of the scrolling (input.go).
	wheel pageWheel

	// width is the width of the viewport that the document is read for.
	width float32

	// height is the height of the viewport that the page is read for, in
	// CSS px (see Page.viewportHeight), or 0 if it was not known.
	height float32

	// seen is the size of the viewport that the scripts last got, if
	// they have, for firing resize events when it changes.
	seen math32.Vector2

	// seenRatio is the pixel ratio of the page with seen.
	seenRatio float32

	// shown is whether the page is shown, before which it is not
	// rendered again (pending is whether it needs to be then).
	shown, pending bool

	// hovered is the element that the mouse is over, for the events of the
	// mouse moving over the elements (see [pageScripts.hoverAt]).
	hovered *html.Node

	// hoverSet has the elements that the mouse is over (the hovered
	// element and those it is in) for the :hover selectors of the page
	// (see [htmlengine.Context.Hovered]), only used in the tasks of the
	// engine (as the reading of the page).
	hoverSet map[*html.Node]bool

	// layoutMissed is whether the scripts got the box of an element before
	// the page had a layout (before it was shown), for which they get a
	// resize event once it has one.
	layoutMissed bool

	// pushed is the URL that the scripts set (with history.pushState)
	// before the page was shown, if any.
	pushed string

	// widgets has the widget of each node, once it is needed (for the
	// layout of the nodes), and laidOut whether the page has been laid
	// out since it was last rendered.
	widgets map[*html.Node]*core.WidgetBase
	laidOut bool

	// renders is the number of times that the page has been rendered
	// again after it was shown, restyles the number of times that its
	// widgets were styled again instead, and rereads the number of times
	// that only the elements that changed were read again (for tests).
	renders    int
	restyles   int
	rereads    int
	renderTime time.Duration

	consoleMu sync.Mutex
	console   []string

	// start is when the page started opening, which the messages of a
	// verbose console are timed from.
	start time.Time
}

// loadTimes are the times of the opening of a page, for the verbose
// console: when it started, how long getting the page took, and its size.
type loadTimes struct {
	start  time.Time
	gotten time.Duration
	size   int
}

// newPageScripts returns the scripts of the given parsed document of the
// page, which was gotten with the given context, for the given final URL,
// whose fetch requests are gotten with the given function.
func (pg *Page) newPageScripts(ctx *htmlengine.Context, doc *html.Node, final, openedBy string, start time.Time, getStream func(url string) (*http.Response, error)) (*pageScripts, error) {
	ps := &pageScripts{pg: pg, doc: doc, base: ctx, width: ctx.MediaWidth, height: ctx.MediaHeight, start: start}
	get := ctx.GetURL
	ctx.GetURL = func(u string) (*http.Response, error) {
		if strings.HasPrefix(u, "blob:") && ps.engine != nil {
			return ps.engine.BlobResponse(u) // (as for images that scripts have made)
		}
		return get(u)
	}
	e, err := script.New(doc, script.Options{
		PageURL:       final,
		GetURL:        ctx.GetURL,
		GetStream:     getStream,
		Render:        ps.render,
		Restyle:       ps.restyle,
		Reread:        ps.reread,
		Layout:        ps.layout,
		ElementAt:     ps.elementAt,
		ComputedStyle: ps.computedStyle,
		Viewport:      ps.viewport,
		Scroll:        ps.scroll,
		PixelRatio:    pg.pixelRatio,
		FocusKeys:     pg.focusKeys,
		MediaMatches: func(q string) bool {
			if ps.seen == (math32.Vector2{}) {
				ps.viewport() // (they get the changes of it: see resizeIfNeeded)
			}
			// (it records the query, which the layout checks; see checkMedia)
			width, _ := ps.viewportSize()
			ctx := ps.context()
			ctx.LockStyles()
			defer ctx.UnlockStyles()
			ctx.ScriptMotion = !Settings.reduceMotion()
			if width > 0 && width != ctx.MediaWidth {
				// the page is not read for this width yet, but the scripts
				// have it: they get the changes of their queries by the
				// event for it, only once (as Wikipedia, which kept its
				// panels hidden, as in a narrow window)
				return ctx.MediaMatchesWidth(q, width)
			}
			return ctx.MediaMatches(q)
		},
		Media:       pg,
		Canvas:      ps.showCanvas,
		Image:       ps.loadedImage,
		Navigate:    ps.navigate,
		Submit:      ps.submit,
		SubmitFrame: ps.submitFrame,
		ChooseFiles: ps.chooseFile,
		PushState:   ps.pushState,
		Storage:     localStorage,
		Cookies:     cookies,
		Log:         ps.log,
		Trace:       func() bool { return Settings.VerboseConsole },
		Parent:      pg.parentEngine,
		FrameOf:     pg.frameEngine,
	})
	if err != nil {
		return nil, err
	}
	ps.engine = e
	if Settings.VerboseConsole {
		// the page itself, as the first message (a page without scripts
		// has no others)
		n := 0
		for k := range doc.Descendants() {
			if k.Type == html.ElementNode && k.Data == "script" {
				n++
			}
		}
		ps.log(slog.LevelDebug, fmt.Sprintf("page %s: %d scripts", final, n))
		if openedBy != "" {
			ps.log(slog.LevelDebug, "opened by "+openedBy)
		}
	}
	return ps, nil
}

// context returns the context that the document was last read with.
func (ps *pageScripts) context() *htmlengine.Context {
	if ps.ctx != nil {
		return ps.ctx
	}
	return ps.base
}

// log records the given console message of the page.
func (ps *pageScripts) log(level slog.Level, msg string) {
	slog.Debug("web page script", "level", level, "msg", msg)
	ps.consoleMu.Lock()
	defer ps.consoleMu.Unlock()
	if len(ps.console) >= maxConsole {
		ps.console = ps.console[1:]
	}
	if Settings.VerboseConsole && !ps.start.IsZero() {
		// the time since the page started opening
		msg = fmt.Sprintf("+%.3fs %s", time.Since(ps.start).Seconds(), msg)
	}
	ps.console = append(ps.console, level.String()+": "+msg)
	go ps.pg.consoleChanged() // (not with consoleMu)
}

// read reads the document into a new frame for the content of the page,
// with a new context for the current width of the viewport.
func (ps *pageScripts) read() (*core.Frame, error) {
	ctx := ps.base.NewPage()
	ctx.PageURL = ps.engine.PageURL()
	ctx.GetURL = ps.base.GetURL
	ctx.ImageCache = ps.base.ImageCache
	ctx.MediaWidth = ps.width
	ctx.MediaHeight = ps.height
	ctx.OpenURL = ps.openURL
	ctx.OpenLink = ps.openLink
	ctx.Checked = func(n *html.Node) bool { // the state from the user and the scripts
		if checked, ok := ps.engine.Checked(n); ok { // (also as a form is submitted)
			return checked
		}
		return htmlengine.HasAttr(n, "checked")
	}
	ctx.Hovered = func(n *html.Node) bool { return ps.hoverSet[n] }
	// the children of shadow hosts that are in no slot are not rendered
	ctx.Unrendered = ps.engine.Unassigned
	// the page is read as its composed tree, with the content of the shadow
	// roots of elements in their place, whose style sheets apply to them
	ctx.ShadowScope = ps.engine.ShadowScope
	ctx.ComposedParent = ps.engine.ComposedParent
	// details are toggled in the document, which is read again
	ctx.ToggleDetails = func(n *html.Node) bool {
		if ps.engine.Closed() { // in place, as the scripts were stopped
			return false
		}
		// the click on the summary is dispatched to the scripts, whose
		// default action toggles the details (once, unless prevented)
		for k := n.FirstChild; k != nil; k = k.NextSibling {
			if k.Type == html.ElementNode && k.Data == "summary" {
				ps.engine.Dispatch(k, "click", nil, nil)
				break
			}
		}
		return true
	}
	ctx.WidgetHandlers = append(append([]func(core.Widget){}, ps.base.WidgetHandlers...), ps.handleWidget)
	ctx.OnTransition = ps.transitions
	// the containers start with the sizes that they have now, for the
	// elements in them, as of font-size: 1cqw, not to be shown at the
	// size of the viewport until the new widgets are laid out
	ctx.KeepContainerSizes(ps.ctx)
	ps.prefetch(ctx)
	// the matches of the style rules of the elements that have not changed
	// are those of the last read (the most of its time, as for the many
	// times that npr.org was read again as it loaded)
	ctx.ReuseStyles(ps.ctx)
	content := newPageContent()
	err := htmlengine.ReadDocument(ctx, content, ps.doc)
	ps.ctx = ctx
	ps.widgets = nil
	ps.laidOut = false
	return content, err
}

// render reads the document into new widgets after the scripts have
// changed it (without the lock of the page, as reading a page takes time,
// but while no script runs), and returns the function that shows them in
// the page (with the lock held).
func (ps *pageScripts) render() func() {
	if !ps.shown {
		ps.pending = true
		return nil
	}
	ps.resizeIfNeeded()
	if testReadHook != nil {
		testReadHook(ps)
	}
	start := time.Now()
	content, err := ps.read()
	if err != nil {
		ps.log(slog.LevelError, "reading the page: "+err.Error())
		return nil
	}
	if d := time.Since(start); Settings.VerboseConsole && d >= 50*time.Millisecond {
		msg := fmt.Sprintf("reading the page took %v", d.Round(time.Millisecond))
		if r := ps.ctx.Reused(); r != "" {
			msg += " (style rules: " + r + ")"
		}
		ps.log(slog.LevelDebug, msg)
	}
	ps.pg.preLayoutContent(content)
	ps.renders++
	ps.renderTime += time.Since(start)
	ctx := ps.ctx
	requested := ps.engine.TakeFocus() // which a script focused
	return func() {
		pg := ps.pg
		if pg.scripts != ps {
			return // another page is shown
		}
		if pg.media != nil {
			pg.media.ctx = ctx
			// the width is checked again for the media queries of the new
			// context (see Page.checkMedia), which may have more than the
			// one that was checked (as those of a style sheet that loads
			// after the page is shown, as of the postings of craigslist.org,
			// which were laid out for the width of the screen until the
			// window was resized)
			pg.checkedWidth = ctx.MediaWidth
			pg.checkedHeight = ctx.MediaHeight
		}
		// the element that has the focus keeps it in the new widgets, and
		// the elements that scroll keep their scroll positions (as the
		// sidebar of MDN, which scrolled to its top when an item opened)
		var focused *html.Node
		cursor := -1 // (of a text field that has the focus)
		scrolls := map[*html.Node]math32.Vector2{}
		for cw, cwb := range pg.AllWidgets() {
			if cwb.StateIs(states.Focused) {
				focused = htmlengine.NodeOf(cw)
				cursor = focusedCursor(cw)
			}
			if fr := core.AsFrame(cw); fr != nil && (fr.HasScroll[math32.X] || fr.HasScroll[math32.Y]) && fr.Geom.Scroll != (math32.Vector2{}) {
				if n := htmlengine.NodeOf(cw); n != nil {
					scrolls[n] = fr.Geom.Scroll
				}
			}
		}
		if requested != nil && requested != focused {
			focused, cursor = requested, -1
		}
		pageScroll := pg.Geom.Scroll
		pg.Title = ctx.Title
		pg.setContent(content)
		// (applied as they are laid out, so that they are not rendered
		// at their tops first)
		restoreScrolls(content, scrolls)
		pg.RestoreScroll(pageScroll)
		if focused != nil {
			content.WidgetWalkDown(func(cw core.Widget, cwb *core.WidgetBase) bool {
				if n, ok := cwb.Property("node").(*html.Node); ok && n == focused {
					cwb.SetFocus()
					restoreCursor(cw, cursor)
					return tree.Break
				}
				return tree.Continue
			})
		}
	}
}

// resizeIfNeeded fires a resize event for the scripts as the page is
// rendered, or its viewport changes, if they need one.
func (ps *pageScripts) resizeIfNeeded() {
	// the scripts get a resize event if the viewport has another size
	// than they got (as it may not have its size while the page loads)
	if ps.seen != (math32.Vector2{}) {
		ratio := ps.pg.pixelRatio()
		if w, h := ps.viewportSize(); math32.Vec2(w, h) != ps.seen || ratio != ps.seenRatio {
			// (seen now, whether or not they read it: the resize handler of
			// pkg.go.dev, which does not, got a resize event at each render,
			// which changed the page, which was rendered again, endlessly)
			ps.seen, ps.seenRatio = math32.Vec2(w, h), ratio
			ps.engine.Resized()
		}
	}
	if ps.layoutMissed {
		// the scripts got the boxes of elements before the page had a
		// layout (as the slider of the photos of the postings of
		// craigslist.org, which was as wide as nothing), and they get a
		// resize event to get them again, now that it has one
		ps.layoutMissed = false
		ps.engine.Resized()
	}
}

// restyle styles the widgets of the given elements again for the changes
// of their styles (see [script.Options.Restyle]), returning the function
// that does it with the lock held, which returns false if it can not (for
// the page to be rendered instead).
func (ps *pageScripts) restyle(nodes []*html.Node) func() bool {
	if !ps.shown {
		return nil // (rendered once it is shown)
	}
	if ps.ctx == nil {
		return nil
	}
	// the declarations of the elements are found without the lock of the
	// page (see htmlengine.Context.PrepareRestyle), and the widgets are
	// styled again with it
	start := time.Now()
	apply := ps.ctx.PrepareRestyle(nodes)
	prepared := time.Since(start)
	return func() bool {
		pg := ps.pg
		if pg.scripts != ps || ps.ctx == nil || pg.Scene == nil {
			return false
		}
		start := time.Now()
		if apply == nil {
			ps.logFallback("restyle", "reading the changed elements again")
			return false
		}
		apply()
		ps.restyles++
		ps.renderTime += prepared + time.Since(start)
		ps.laidOut = false // (laid out again for the boxes of the scripts)
		return true
	}
}

// focusedCursor returns the position of the cursor of the given widget that
// has the focus, if it is a text field, or -1.
func focusedCursor(w core.Widget) int {
	if tf, ok := w.(*core.TextField); ok {
		return tf.CursorPos()
	}
	return -1
}

// restoreCursor puts the cursor of the given new widget of the element that
// has the focus, if it is a text field, at the given position, that of the
// text field that it replaces, or else at the end of its text, to type on
// (the cursor was at its start, so that the text that was typed in the
// search box of google.com, read again with its suggestions at each key,
// was backwards).
func restoreCursor(w core.Widget, cursor int) {
	tf, ok := w.(*core.TextField)
	if !ok {
		return
	}
	if cursor < 0 {
		tf.SetCursorEnd()
		return
	}
	tf.SetCursorPos(cursor)
}

// applySafely calls the given function that puts the widgets of the
// elements read again in the page, returning false if it panicked, for the
// page to be read whole: it runs in the goroutine of the scripts, where a
// panic stopped the app (as for a duplicate name of a widget on github.com).
func (ps *pageScripts) applySafely(apply func()) (ok bool) {
	defer func() {
		if r := recover(); r != nil {
			ps.log(slog.LevelError, fmt.Sprintf("reading the changed elements again: %v\n%s", r, debug.Stack()))
			ok = false
		}
	}()
	apply()
	return true
}

// testReadHook, if set, is called before a page is read again (for tests).
var testReadHook func(ps *pageScripts)

// longTask is how long a task of the scripts of a page holds the page
// (which is not responsive meanwhile) for it to be in a verbose console.
const longTask = 100 * time.Millisecond

// reread reads the given elements of the page again for the changes of
// the document (see [script.Options.Reread]), returning the function that
// does it with the lock held, which returns false if it can not (for the
// page to be rendered instead).
func (ps *pageScripts) reread(self, children, styled []*html.Node) func() bool {
	if !ps.shown {
		return nil // (rendered once it is shown)
	}
	ps.resizeIfNeeded()
	if ps.ctx == nil {
		return nil
	}
	// the elements are styled and read again into new widgets without the
	// lock of the page (see htmlengine.Context.PrepareReread), which took as
	// long as a second as the scripts of nytimes.com changed it, in which
	// the app did not respond; they are put in the page with it
	start := time.Now()
	var applyStyled func()
	if len(styled) > 0 {
		if applyStyled = ps.ctx.PrepareRestyle(styled); applyStyled == nil {
			// (as for a change of their display, for which they are read
			// again as elements that have changed themselves)
			ps.logFallback("restyle", "reading the changed elements again")
			self = append(slices.Clip(self), styled...)
		}
	}
	ps.ctx.LockStyles()
	ps.prefetch(ps.ctx)
	ps.ctx.UnlockStyles()
	applyReread := ps.ctx.PrepareReread(self, children)
	prepared := time.Since(start)
	return func() bool {
		pg := ps.pg
		if pg.scripts != ps || ps.ctx == nil || pg.Scene == nil || pg.NumChildren() != 1 {
			return false
		}
		content, ok := pg.Child(0).(*core.Frame)
		if !ok {
			return false
		}
		start := time.Now()
		if applyStyled != nil {
			applyStyled()
		}
		// the element that has the focus, and the scroll positions, for
		// the widgets that are made new; the pages of the frames are kept
		// out of their boxes, which may be made new, and put back in them
		var focused *html.Node
		var focusedWidget core.Widget
		cursor := -1 // (of a text field that has the focus)
		scrolls := map[*html.Node]math32.Vector2{}
		content.WidgetWalkDown(func(cw core.Widget, cwb *core.WidgetBase) bool {
			if cwb.StateIs(states.Focused) {
				focused, focusedWidget = htmlengine.NodeOf(cw), cw
				cursor = focusedCursor(cw)
			}
			if fr := core.AsFrame(cw); fr != nil && (fr.HasScroll[math32.X] || fr.HasScroll[math32.Y]) && fr.Geom.Scroll != (math32.Vector2{}) {
				if n := htmlengine.NodeOf(cw); n != nil {
					scrolls[n] = fr.Geom.Scroll
				}
			}
			if _, isFrame := cw.(*Page); isFrame {
				return tree.Break
			}
			return tree.Continue
		})
		hold := core.NewFrame()
		for _, fp := range pg.frames {
			if fp.Parent != nil {
				tree.MoveToParent(fp, hold)
			}
		}
		ok = applyReread != nil
		if ok {
			ok = ps.applySafely(applyReread)
		}
		opens := pg.attachFrames(content)
		pg.attachVideos(content) // (as a script sets the source of a video)
		pg.attachCanvases(content)
		for _, fp := range pg.frames {
			fp.setShown()
		}
		if !ok {
			ps.logFallback("reread", "reading the page whole")
			return false
		}
		if t := ps.ctx.Title; t != pg.Title && pg.frame == nil {
			// the title that the scripts set (see htmlengine.Context.Reread)
			pg.Title = t
			pg.opened(pg.currentURL())
		}
		if pg.media != nil && pg.media.ctx == ps.ctx {
			// the width is checked again for the media queries of the
			// rules that the changes may have added to the style sheets of
			// the page (as when it is read whole, see render)
			pg.checkedWidth = ps.ctx.MediaWidth
			pg.checkedHeight = ps.ctx.MediaHeight
		}
		for _, open := range opens {
			open()
		}
		restoreScrolls(content, scrolls)
		if focused != nil && focusedWidget.AsTree().This == nil { // (made new)
			content.WidgetWalkDown(func(cw core.Widget, cwb *core.WidgetBase) bool {
				if htmlengine.NodeOf(cw) == focused {
					cwb.SetFocus()
					restoreCursor(cw, cursor)
					return tree.Break
				}
				return tree.Continue
			})
		}
		ps.rereads++
		ps.renderTime += prepared + time.Since(start)
		ps.widgets = nil
		ps.laidOut = false
		return true
	}
}

// handleWidget sets up the given widget of the page (as it is read) for
// the events of its element: clicks for the elements that have listeners
// for them (or are in elements that do), and the values of form controls.
// handleTextClicks sends the clicks on the given text to the listeners of
// the element that it is in (and of the elements that that is in, and the
// document), as those that close the menus of Wikipedia on clicks outside
// of them. Its links open as they do.
func (ps *pageScripts) handleTextClicks(tx *core.Text) {
	n := htmlengine.NodeOf(tx)
	if n == nil || n.Type != html.ElementNode {
		return
	}
	// a text in a label of a control has the default action of clicking it
	// (as a label of a hidden checkbox that folds a thread of comments)
	inLabel := false
	for p := n; p != nil; p = p.Parent {
		if p.Type == html.ElementNode && p.Data == "label" {
			inLabel = htmlengine.HasAttr(p, "for") || hasDescendant(p, "input")
			break
		}
	}
	if !inLabel && !ps.engine.HasListener(n, "click") {
		return
	}
	// a text in a link (as the items of the jump dialog of pkg.go.dev, a
	// link of a text and an i element): the click is dispatched to it, and
	// then the link is followed, unless it is prevented
	for a := n; a != nil; a = a.Parent {
		if a.Type == html.ElementNode && a.Data == "a" && htmlengine.HasAttr(a, "href") {
			href, link := htmlengine.GetAttr(a, "href"), a
			tx.OnClick(func(ev events.Event) {
				ev.SetHandled()
				ps.openLink(link, href, ev)
			})
			return
		}
	}
	details := summaryDetails(n)
	tx.OnClick(func(ev events.Event) {
		if ps.engine.Closed() {
			if details != nil { // the summary opens its details in place
				for p := core.AsWidget(tx.Parent); p != nil; p = core.AsWidget(p.Parent) {
					if pn := htmlengine.NodeOf(p.This.(core.Widget)); pn != nil && pn.Data == "summary" {
						p.Send(events.Click, ev)
						break
					}
				}
			}
			return
		}
		// (the default action of a click on the text of a summary, which
		// gets the click instead of it, toggles its details in the scripts)
		ps.engine.Dispatch(n, "click", ps.pointerProps(ev), nil)
	})
}

// hoverAt dispatches the events of the mouse moving over the elements when
// the element under the given position in the window (outside of the page
// if it is not in it) differs from the one that it was over: the deepest
// widget there that is the box of an element (not of a pseudo-element),
// in the order of rendering (later on top).
func (ps *pageScripts) hoverAt(pos image.Point) {
	if ps.engine.Closed() {
		return
	}
	deepest, _ := ps.nodeAt(pos)
	if deepest == ps.hovered {
		return
	}
	from := ps.hovered
	ps.hovered = deepest
	x, y := ps.clientPos(pos)
	ps.engine.Hover(from, deepest, x, y)
	ps.engine.Post(func() { ps.setHovered(deepest) })
}

// nodeAt returns the deepest element of the page under the given position
// in the window (nil if it is not in the page), and whether the position
// is in the page of a frame of the page, whose iframe element it then
// returns, as the page in the frame gets the events of the mouse there,
// as in browsers. It is that of the widget that gets the events of the
// mouse there (see core.Scene.WidgetAt), in the order of rendering, with
// the widgets out of flow of their parents: as the dialog of pexels.com,
// fixed in an empty portal at the end of the body, which a walk of the
// boxes of the widgets missed, so that the elements under it got the
// events of the mouse over them.
func (ps *pageScripts) nodeAt(pos image.Point) (deepest *html.Node, framed bool) {
	pg := ps.pg
	if pg.Scene == nil || !pos.In(pg.Geom.TotalBBox) {
		return nil, false
	}
	// the widgets from it up to the page, if it is in the page (not a
	// dialog of the app, over it)
	var path []*core.WidgetBase
	in := false
	for w := pg.Scene.WidgetAt(pos); w != nil; {
		wb := w.AsWidget()
		if wb == pg.AsWidget() {
			in = true
			break
		}
		path = append(path, wb)
		w, _ = wb.Parent.(core.Widget)
	}
	if !in {
		return nil, false
	}
	// the deepest element, down from the page, until a frame
	for i := len(path) - 1; i >= 0; i-- {
		wb := path[i]
		if _, isFrame := wb.This.(*Page); isFrame {
			return deepest, true // (of the iframe that it is in)
		}
		if n := htmlengine.NodeOf(wb.This.(core.Widget)); n != nil && n.Type == html.ElementNode && htmlengine.PseudoElement(n) == "" {
			deepest = n
		}
	}
	return deepest, false
}

// clientPos returns the given position in the window in the CSS px of the
// page, relative to the top left of its viewport, as the scripts get the positions of the
// mouse (as clientX and clientY).
func (ps *pageScripts) clientPos(pos image.Point) (x, y float32) {
	dp := ps.pg.pxDots()
	if dp <= 0 {
		dp = 1
	}
	off := ps.pg.viewportPos()
	return (float32(pos.X) - off.X) / dp, (float32(pos.Y) - off.Y) / dp
}

// pressAt dispatches the events of a mouse button that is pressed (down)
// or released at the given position in the window to the element under it
// (pointerdown and mousedown, or pointerup and mouseup), as for the
// controls of scripts that act on them rather than on clicks (as the
// checkbox of reCAPTCHA, which did nothing).
func (ps *pageScripts) pressAt(ev events.Event, down bool) {
	if ps.engine.Closed() {
		return
	}
	n, framed := ps.nodeAt(ev.WindowPos())
	if framed || n == nil && down {
		return
	}
	// (a release on nothing goes to the element that has the capture of
	// the pointer, if any, which it releases)
	props := ps.pointerProps(ev)
	props["button"], props["buttons"] = buttonProps(ev.MouseButton())
	if !down {
		props["buttons"] = 0
	}
	ps.engine.Press(n, down, props)
}

// moveAt dispatches the events of the mouse moving over the element under
// the position of the given event of the mouse in the window, or to the
// element that has the capture of the pointer (as the splitter of the
// sites made with Cogent Core content, which did not move), with its
// button pressed if down (see [script.Engine.Move]).
func (ps *pageScripts) moveAt(ev events.Event, down bool) {
	if ps.engine.Closed() {
		return
	}
	n, framed := ps.nodeAt(ev.WindowPos())
	if framed {
		return
	}
	props := ps.pointerProps(ev)
	props["buttons"] = 0
	if down {
		props["button"], props["buttons"] = buttonProps(ev.MouseButton())
	}
	ps.engine.Move(n, props)
}

// pointerProps returns the properties of a mouse event for the given event
// of the mouse: its modifier keys, its position, and its button (0,
// for the left one, except for context menus).
func (ps *pageScripts) pointerProps(ev events.Event) map[string]any {
	props := mouseProps(ev)
	x, y := ps.clientPos(ev.WindowPos())
	sx, sy, _, _ := ps.scroll()
	props["pageX"], props["pageY"] = x+sx, y+sy
	for _, k := range []string{"clientX", "screenX", "x"} {
		props[k] = x
	}
	for _, k := range []string{"clientY", "screenY", "y"} {
		props[k] = y
	}
	props["button"] = 0
	if ev.Type() == events.ContextMenu {
		props["button"] = 2
	}
	props["detail"] = 1
	return props
}

// setHovered sets the elements that the mouse is over to the given one and
// those it is in (in a task of the engine), reading the page again if the
// hover of any element that changes affects the styles of others (as the
// menu items of pkg.go.dev, whose submenus are shown on their :hover).
func (ps *pageScripts) setHovered(n *html.Node) {
	if ps.ctx == nil {
		return
	}
	// only the elements whose hover affects others are marked, as the
	// page is only read again for them (a link would otherwise keep its
	// :hover style when the page is read again for something else)
	set := map[*html.Node]bool{}
	for ; n != nil; n = n.Parent {
		if ps.ctx.HoverAffects(n) {
			set[n] = true
		}
	}
	// the elements whose hover changed are restyled
	var changed []*html.Node
	for n := range set {
		if !ps.hoverSet[n] {
			changed = append(changed, n)
		}
	}
	for n := range ps.hoverSet {
		if !set[n] {
			changed = append(changed, n)
		}
	}
	ps.hoverSet = set
	ps.engine.StateChanged(changed...)
}

// restoreScrolls restores the given scroll positions of the elements that
// scroll in the given content (read again).
func restoreScrolls(content *core.Frame, scrolls map[*html.Node]math32.Vector2) {
	for cw, _ := range content.AllWidgets() {
		fr := core.AsFrame(cw)
		if fr == nil {
			continue
		}
		pos, ok := scrolls[htmlengine.NodeOf(cw)]
		if !ok {
			continue
		}
		// (once laid out, for the boxes that were made new, which have no
		// scrollbars before that: the playlist of the video player of
		// npr.org went back to its top, and then flickered)
		fr.RestoreScroll(pos)
	}
}

// summaryDetails returns the details element whose summary the given
// element is in (not in a link or button in it), or nil.
func summaryDetails(n *html.Node) *html.Node {
	for ; n != nil; n = n.Parent {
		if n.Type != html.ElementNode {
			continue
		}
		switch n.Data {
		case "a", "button", "input", "select", "textarea":
			return nil
		case "summary":
			if p := n.Parent; p != nil && p.Type == html.ElementNode && p.Data == "details" {
				return p
			}
			return nil
		}
	}
	return nil
}

func (ps *pageScripts) handleWidget(w core.Widget) {
	wb := w.AsWidget()
	ps.handleInput(w)
	if tx, ok := w.(*core.Text); ok {
		ps.handleTextClicks(tx)
		return
	}
	n, ok := wb.Property("node").(*html.Node)
	if !ok || n == nil || n.Type != html.ElementNode {
		return
	}
	if htmlengine.PseudoElement(n) != "" {
		// the clicks on a pseudo-element are those of its element (as the
		// chevrons of the sidebar of MDN, which took the clicks)
		return
	}
	e := ps.engine
	// (also of a form with files, which the scripts have, as the files of an
	// input that is not shown, or that they set)
	if form := ancestorForm(n); form != nil && (e.HasListener(form, "submit") || hasFileInput(form)) || isSubmitter(n) && e.HasListener(n, "click") {
		// the scripts get the click of a submit button, and the submit
		// event of the form, which they can prevent (as to send it
		// themselves); otherwise the form is submitted as it is in HTML
		switch {
		case isSubmitter(n):
			wb.OnClick(func(ev events.Event) {
				ev.SetHandled()
				e.Dispatch(n, "click", ps.pointerProps(ev), func(prevented bool) {
					if !prevented {
						e.Activate(n)
					}
				})
			})
			return
		case w.AsWidget().Property("tag") == "input":
			if tf, ok := w.(*core.TextField); ok {
				tf.OnFirst(events.KeyChord, func(ev events.Event) {
					if kf := keymap.Of(ev.KeyChord()); kf == keymap.Enter || kf == keymap.Accept {
						ev.SetHandled()
						e.Dispatch(n, "change", map[string]any{"value": tf.Text()}, func(bool) { e.Activate(n) })
					}
				})
			}
		}
	}
	// the state of the controls that the user or the scripts have changed
	if value, hasValue, checked, hasChecked := e.ControlState(n); hasValue || hasChecked {
		switch x := w.(type) {
		case *core.TextField:
			if hasValue {
				x.SetText(value)
			}
		case *core.Switch:
			if hasChecked {
				x.SetChecked(checked)
			}
		case *core.Chooser:
			if hasValue {
				x.SetCurrentValue(value)
			}
		case *core.FileButton:
			// (the path, which the scripts do not have, or only the name of
			// a file that they made)
			name := value[strings.LastIndexByte(value, '\\')+1:]
			if path, ok := ps.files.Load(n); ok && filepath.Base(path.(string)) == name {
				name = path.(string)
			}
			x.SetFilename(name)
		}
	}
	switch x := w.(type) {
	case *core.TextField:
		// the keys typed in it: keydown before the field gets the key, and
		// keyup after it (with its text), as for the filters that pages
		// update on keyup (as the jump dialog of pkg.go.dev)
		x.OnFirst(events.KeyChord, func(ev events.Event) {
			props := keyProps(ev)
			e.Dispatch(n, "keydown", props, nil)
			x.Defer(func() {
				up := maps.Clone(props)
				up["value"] = x.Text()
				e.Dispatch(n, "keyup", up, nil)
			})
		})
		x.OnInput(func(ev events.Event) {
			e.Dispatch(n, "input", map[string]any{"value": x.Text()}, nil)
		})
		x.OnChange(func(ev events.Event) {
			e.Dispatch(n, "change", map[string]any{"value": x.Text()}, nil)
		})
		return
	case *core.Switch:
		x.OnChange(func(ev events.Event) {
			checked := x.IsChecked()
			e.Dispatch(n, "click", map[string]any{"checked": checked}, func(bool) {
				// the checkbox is restyled, for the :checked selectors (as the
				// CSS menus of Wikipedia, which show when a checkbox is
				// checked); the page is read again for the radio buttons
				// that are unchecked with it
				if strings.EqualFold(htmlengine.GetAttr(n, "type"), "checkbox") {
					e.StateChanged(n)
				} else {
					e.Changed()
				}
				e.Dispatch(n, "input", nil, nil)
				e.Dispatch(n, "change", nil, nil)
			})
		})
		return
	case *core.Chooser:
		x.OnChange(func(ev events.Event) {
			e.Dispatch(n, "input", map[string]any{"value": fmt.Sprint(x.CurrentItem.Value)}, nil)
			e.Dispatch(n, "change", map[string]any{"value": fmt.Sprint(x.CurrentItem.Value)}, nil)
		})
		return
	case *core.FileButton:
		x.OnChange(func(ev events.Event) { ps.setFile(n, x.Filename) })
		return
	case *htmlengine.CanvasBox:
		ps.handleCanvas(n, x)
	case *core.Frame, *core.Button: // buttons that are not submitters (as the toggles of menus)
	default:
		return
	}
	// a label of a control has the default action of clicking it (as the
	// [-] labels of the comments of lobste.rs, of hidden checkboxes)
	label := n.Data == "label" && (htmlengine.HasAttr(n, "for") || hasDescendant(n, "input"))
	if n.Data == "a" || n.Data == "summary" || (!label && !e.HasListener(n, "click")) {
		// links open through openURL, and summaries dispatch their clicks
		// through Context.ToggleDetails (once)
		return
	}
	_, canvas := w.(*htmlengine.CanvasBox)
	own := hasOwnClickHandler(n) && !canvas // (it shows its own state)
	wb.Styler(func(s *styles.Style) {
		s.SetAbilities(true, abilities.Clickable)
		if own {
			s.Cursor = cursors.Pointer
		}
	})
	wb.FinalStyler(func(s *styles.Style) {
		if canvas || !own && !s.Is(states.Hovered) {
			// not highlighted when pressed, as it is only in an element with
			// a listener, but it shows a hover that it has (as the label of
			// a transparent checkbox over it, as the menus of Wikipedia)
			s.StateLayer = 0
		}
	})
	// a click in a link opens it, unless a listener prevents its default
	// (as in browsers), as for the boxes in a link (as the results of
	// craigslist), which get the clicks instead of the link
	var link *html.Node
	for p := n.Parent; p != nil; p = p.Parent {
		if p.Type == html.ElementNode && p.Data == "a" {
			link = p
			break
		}
	}
	wb.OnClick(func(ev events.Event) {
		ev.SetHandled()
		if e.Closed() { // the scripts were stopped
			ps.followLink(link, ev)
			return
		}
		e.Dispatch(n, "click", ps.pointerProps(ev), func(prevented bool) {
			if !prevented {
				ps.onPage(func() { ps.followLink(link, ev) })
			}
		})
	})
}

// followLink opens the URL of the given link element (if it is not nil and
// has one) in the page of its target (as the examples of threejs.org, in the
// frame beside their list, which opened in place of the whole page), or runs
// its script for a javascript: URL (unless the scripts were stopped).
func (ps *pageScripts) followLink(link *html.Node, ev events.Event) {
	if link == nil {
		return
	}
	href := attrOf(link, "href")
	if href == "" {
		return
	}
	if js, ok := cutPrefixFold(strings.TrimSpace(href), "javascript:"); ok {
		if !ps.engine.Closed() {
			ps.engine.Eval(js)
		}
		return
	}
	ps.openLinkURL(href, href, attrOf(link, "target"), ev)
}

// cutPrefixFold is [strings.CutPrefix], ignoring the case of the prefix.
func cutPrefixFold(s, prefix string) (string, bool) {
	if len(s) >= len(prefix) && strings.EqualFold(s[:len(prefix)], prefix) {
		return s[len(prefix):], true
	}
	return s, false
}

// attrOf returns the value of the given attribute of the given node,
// or "" if it does not have it.
func attrOf(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if a.Key == key && a.Namespace == "" {
			return a.Val
		}
	}
	return ""
}

// hasOwnClickHandler returns whether the given element has an onclick
// attribute, as for the pointer cursor (listeners are not known here).
func hasOwnClickHandler(n *html.Node) bool {
	for _, a := range n.Attr {
		if a.Key == "onclick" {
			return true
		}
	}
	return n.Data == "button"
}

// mouseProps returns the properties of a mouse event for the given event.
func mouseProps(ev events.Event) map[string]any {
	return map[string]any{
		"ctrlKey": ev.HasAnyModifier(key.Control), "metaKey": ev.HasAnyModifier(key.Meta),
		"shiftKey": ev.HasAnyModifier(key.Shift), "altKey": ev.HasAnyModifier(key.Alt),
	}
}

// hasDescendant returns whether the given node has an element of the
// given tag in it.
func hasDescendant(n *html.Node, tag string) bool {
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == html.ElementNode && (c.Data == tag || hasDescendant(c, tag)) {
			return true
		}
	}
	return false
}

// keyProps returns the properties of a KeyboardEvent for the given key
// event: its key, code, and keyCode (and which), and its modifiers.
func keyProps(ev events.Event) map[string]any {
	props := mouseProps(ev)
	kc, ok := ev.(*events.Key)
	if !ok {
		return props
	}
	named := map[key.Codes][2]any{
		key.CodeReturnEnter: {"Enter", 13}, key.CodeKeypadEnter: {"Enter", 13}, key.CodeEscape: {"Escape", 27},
		key.CodeTab: {"Tab", 9}, key.CodeBackspace: {"Backspace", 8}, key.CodeDelete: {"Delete", 46},
		key.CodeUpArrow: {"ArrowUp", 38}, key.CodeDownArrow: {"ArrowDown", 40},
		key.CodeLeftArrow: {"ArrowLeft", 37}, key.CodeRightArrow: {"ArrowRight", 39},
		key.CodeLeftShift: {"Shift", 16}, key.CodeRightShift: {"Shift", 16}, key.CodeLeftControl: {"Control", 17}, key.CodeRightControl: {"Control", 17},
		key.CodeLeftAlt: {"Alt", 18}, key.CodeRightAlt: {"Alt", 18}, key.CodeLeftMeta: {"Meta", 91}, key.CodeRightMeta: {"Meta", 93},
		key.CodeHome: {"Home", 36}, key.CodeEnd: {"End", 35}, key.CodePageUp: {"PageUp", 33}, key.CodePageDown: {"PageDown", 34},
	}
	if v, ok := named[kc.Code]; ok {
		props["key"], props["code"], props["keyCode"] = v[0], v[0], v[1]
		switch kc.Code { // (which have two of them)
		case key.CodeLeftShift, key.CodeLeftControl, key.CodeLeftAlt, key.CodeLeftMeta:
			props["code"] = v[0].(string) + "Left"
		case key.CodeRightShift, key.CodeRightControl, key.CodeRightAlt, key.CodeRightMeta:
			props["code"] = v[0].(string) + "Right"
		}
		return props
	}
	if r := kc.Rune; r > 0 {
		props["key"] = string(r)
		if ev.HasAnyModifier(key.Shift) {
			// (the rune of a key that is pressed is that without it)
			props["key"] = string(unicode.ToUpper(r))
		}
		code := int(unicode.ToUpper(r))
		if code > 0xff {
			code = 0
		}
		props["keyCode"] = code
		switch {
		case unicode.IsLetter(r) && r < 0x80:
			props["code"] = "Key" + string(unicode.ToUpper(r))
		case unicode.IsDigit(r) && r < 0x80:
			props["code"] = "Digit" + string(r)
		case r == ' ':
			props["code"] = "Space"
		}
	}
	return props
}

// openURL opens the given URL of a link that is clicked, after its click
// event is dispatched to its element (the first a element of the document
// for the URL), unless a listener prevents its default.
func (ps *pageScripts) openURL(url string, ev events.Event) {
	pg := ps.pg
	js := strings.HasPrefix(strings.ToLower(strings.TrimSpace(url)), "javascript:")
	if ps.engine.Closed() {
		// the scripts were stopped (as for running too long): links are
		// followed as without scripts
		if !js {
			pg.OpenURL(url, ev)
		}
		return
	}
	anchor := ps.anchorFor(url)
	if anchor == nil {
		if js {
			ps.engine.Eval(strings.TrimSpace(url)[len("javascript:"):])
			return
		}
		pg.OpenURL(url, ev)
		return
	}
	ps.openLink(anchor, url, ev)
}

// openLink dispatches a click to the given link element, and then opens
// the given URL of it (or runs it, for javascript:), unless the click is
// prevented. It is used for the clicks on links (see
// [htmlengine.Context.OpenLink]), whose own element gets the click (as the
// items of the jump dialog of pkg.go.dev, which close it on their click,
// not the first link to the same URL in the page).
func (ps *pageScripts) openLink(link *html.Node, url string, ev events.Event) {
	js := strings.HasPrefix(strings.ToLower(strings.TrimSpace(url)), "javascript:")
	if ps.engine.Closed() {
		if !js {
			ps.openLinkURL(url, htmlengine.GetAttr(link, "href"), htmlengine.GetAttr(link, "target"), ev)
		}
		return
	}
	props := map[string]any{}
	if ev != nil {
		props = ps.pointerProps(ev)
	}
	ps.engine.Dispatch(link, "click", props, func(prevented bool) {
		if prevented {
			return
		}
		if js {
			ps.engine.Eval(strings.TrimSpace(url)[len("javascript:"):])
			return
		}
		// (the attributes in the task, which the scripts may change)
		href, target := htmlengine.GetAttr(link, "href"), htmlengine.GetAttr(link, "target")
		ps.onPage(func() { ps.openLinkURL(url, href, target, ev) })
	})
}

// openLinkURL opens the given URL of a link with the given href and target
// attributes (see [pageScripts.openLink]), in the page of its target, with
// the lock of the page held.
func (ps *pageScripts) openLinkURL(url, href, target string, ev events.Event) {
	pg := ps.pg
	by := "a link of " + pg.currentURL() + " (" + href + ")"
	// in the page of its target (as _top, of the links of the account
	// menu of Google in a frame)
	if target != "" {
		if u, err := htmlengine.ParseRelativeURL(url, pg.currentURL()); err == nil {
			url = u.String()
		}
		tp := pg.targetPage(target)
		if tp == nil {
			if top := pg.topPage(); top.OpenNewTab != nil {
				top.OpenNewTab(url)
				return
			}
			tp = pg.topPage()
		}
		if tp != pg {
			tp.openedBy = by
			tp.OpenURL(url, nil)
			return
		}
	}
	pg.openedBy = by
	pg.OpenURL(url, ev)
}

// onPage runs the given function of the page (as opening a page) after
// the task of the scripts that calls it, in another goroutine, with the
// lock of the page held, unless the page is gone or shows other scripts:
// as for the default actions of the clicks that the scripts get, which
// opened pages in the tasks, without the lock (a data race of the
// widgets of the page, as their sizes for the media of the new page).
func (ps *pageScripts) onPage(f func()) {
	go func() {
		pg := ps.pg
		if !pg.AsyncLockIfShown() {
			return
		}
		defer pg.AsyncUnlock()
		if pg.scripts != ps {
			return
		}
		f()
	}()
}

// anchorFor returns the first a element of the document whose href is the
// given URL (resolved), or nil if there is none.
func (ps *pageScripts) anchorFor(url string) *html.Node {
	base := ps.engine.PageURL()
	var found *html.Node
	var walk func(n *html.Node) bool
	walk = func(n *html.Node) bool {
		if n.Type == html.ElementNode && n.Data == "a" {
			for _, a := range n.Attr {
				if a.Key != "href" {
					continue
				}
				if a.Val == url {
					found = n
					return false
				}
				if u, err := htmlengine.ParseRelativeURL(a.Val, base); err == nil && u.String() == url {
					found = n
					return false
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			if !walk(c) {
				return false
			}
		}
		return true
	}
	walk(ps.doc)
	return found
}

// navigate opens the given URL, as for location.href (in another
// goroutine than that of the scripts).
func (ps *pageScripts) navigate(url string, replace bool) {
	pg := ps.pg
	if !pg.AsyncLockIfShown() {
		return
	}
	defer pg.AsyncUnlock()
	if pg.scripts != ps {
		return
	}
	pg.openedBy = "a script of " + pg.currentURL() + ps.engine.NavigateStack()
	if replace && pg.Current < len(pg.History) {
		pg.open(url, historyAt, pg.Current, 0)
		return
	}
	pg.OpenURL(url, nil)
}

// submit opens the page of the given URL with a POST request with the
// given body (as for a form), in another goroutine than that of the scripts.
func (ps *pageScripts) submit(url, contentType string, body []byte) {
	pg := ps.pg
	if !pg.AsyncLockIfShown() {
		return
	}
	defer pg.AsyncUnlock()
	if pg.scripts != ps {
		return
	}
	pg.openedBy = "a form of " + pg.currentURL()
	pg.openPost(url, &postRequest{contentType: contentType, body: body}, historyNew, 0, 0)
}

// hasFileInput returns whether the given form has an input for files.
func hasFileInput(form *html.Node) bool {
	for n := range form.Descendants() {
		if n.Data == "input" && strings.EqualFold(strings.TrimSpace(htmlengine.GetAttr(n, "type")), "file") {
			return true
		}
	}
	return false
}

// setFile sets the file of the given input element to that of the given
// path, which the user has chosen, for the scripts of the page.
func (ps *pageScripts) setFile(n *html.Node, path string) {
	if path == "" {
		return
	}
	ps.files.Store(n, path)
	go func() {
		info, err := os.Stat(path)
		if err == nil && info.IsDir() {
			err = errors.New(path + " is a folder")
		}
		var data []byte
		if err == nil {
			data, err = os.ReadFile(path)
		}
		if err != nil {
			slog.Error("web: the file for the page can not be read", "err", err)
			return
		}
		name := filepath.Base(path)
		ps.engine.SetFiles(n, []script.File{{Name: name, Type: htmlengine.FileType(name), Modified: info.ModTime(), Data: data}})
	}()
}

// chooseFile opens a dialog for the file of the given input element, which
// a script has clicked (as for an input that is not shown).
func (ps *pageScripts) chooseFile(n *html.Node) {
	pg := ps.pg
	if !pg.AsyncLockIfShown() {
		return
	}
	defer pg.AsyncUnlock()
	if pg.scripts != ps {
		return
	}
	path := ""
	if p, ok := ps.files.Load(n); ok {
		path = p.(string)
	}
	d := core.NewBody("Select file")
	d.DeleteChildByName("body-title") // the file picker has its own title
	fp := core.NewFilePicker(d).SetFilename(path).SetExtensions(htmlengine.AcceptExtensions(htmlengine.GetAttr(n, "accept")))
	d.AddTopBar(func(bar *core.Frame) {
		core.NewToolbar(bar).Maker(fp.MakeToolbar)
	})
	d.AddBottomBar(func(bar *core.Frame) {
		d.AddCancel(bar)
		d.AddOK(bar).OnClick(func(e events.Event) { ps.setFile(n, fp.SelectedFile()) })
	})
	d.RunWindowDialog(pg)
}

// submitFrame opens the page of the given URL in the frame of the given
// iframe of the page, as for a form whose target is its name, with a POST
// request with the given body (of the given content type) if post, or
// else a GET (after the task of the scripts).
func (ps *pageScripts) submitFrame(iframe *html.Node, url, contentType string, body []byte, post bool) {
	pg := ps.pg
	if !pg.AsyncLockIfShown() {
		return
	}
	defer pg.AsyncUnlock()
	if pg.scripts != ps {
		return
	}
	by := "a form of " + pg.currentURL()
	open := func(fp *Page) {
		fp.openedBy = by
		if !post {
			fp.OpenURL(url, nil)
			return
		}
		fp.openPost(url, &postRequest{contentType: contentType, body: body}, historyNew, 0, 0)
	}
	fp := pg.frames[iframe]
	if fp == nil {
		// an iframe that is not shown yet (as Google inserts the iframe
		// of its account menu and submits its form to it at once), which
		// opens it when it is
		if pg.frameOpens == nil {
			pg.frameOpens = map[*html.Node]func(fp *Page){}
		}
		pg.frameOpens[iframe] = open
		return
	}
	open(fp)
}

// pushState changes the URL of the page without opening it, as for
// history.pushState (in a task).
func (ps *pageScripts) pushState(url string, replace bool) {
	if !ps.shown {
		ps.pushed = url
		return
	}
	pg := ps.pg
	if pg.scripts != ps || pg.Current >= len(pg.History) {
		return
	}
	pg.History[pg.Current] = url
	pg.Context.PageURL = url
	pg.opened(url)
}

// viewport returns the size of the viewport of the page in CSS px, for
// the scripts, recording it the first time (see pageScripts.seen): when it
// changes, they get a resize event even if one of them has gotten the new
// size already, as others have the one before (as the canvas of
// kaioreilly.com, which was sometimes not as wide as the page).
func (ps *pageScripts) viewport() (float32, float32) {
	w, h := ps.viewportSize()
	if ps.seen == (math32.Vector2{}) {
		ps.seen, ps.seenRatio = math32.Vec2(w, h), ps.pg.pixelRatio()
	}
	return w, h
}

// viewportSize returns the width and height of the viewport in CSS px.
func (ps *pageScripts) viewportSize() (float32, float32) {
	pg := ps.pg
	w := ps.width
	// (as of the last layout of the page: the widgets are not read here,
	// without the lock of the page)
	if pg.frame != nil {
		// that of the frame as it is now (as for the scripts of the page
		// of a frame that was read for its width before it was laid out,
		// which get a resize event for it; see render)
		if fw := math.Float32frombits(pg.viewportW.Load()); fw > 0 {
			w = fw
		}
	}
	h := float32(768)
	if vh := math.Float32frombits(pg.viewportH.Load()); vh > 0 {
		h = vh
	}
	return w, h
}

// scroll returns the position that the page is scrolled to and its size,
// in CSS px (see [Page.ApplyScenePos]).
func (ps *pageScripts) scroll() (x, y, w, h float32) {
	if sc := ps.pg.scrolled.Load(); sc != nil {
		return sc.pos.X, sc.pos.Y, sc.size.X, sc.size.Y
	}
	return
}

// layout returns the position and size of the box of the given node in
// CSS px, relative to the top left of the viewport, laying out the page if it
// has not been since it was rendered (in a task, with the lock held).
func (ps *pageScripts) layout(n *html.Node) (x, y, w, h float32, ok bool) {
	pg := ps.pg
	if !ps.shown || pg.scripts != ps || pg.Scene == nil {
		// the page has no layout yet (it is shown once it has loaded), and
		// the scripts get a resize event once it has one (see render)
		ps.layoutMissed = true
		return
	}
	wb := ps.widgetOf(n)
	if wb == nil {
		if ps.renders == 0 {
			// an element that the scripts made while the page loads, which
			// has no widget until the page is rendered (see layoutMissed)
			ps.layoutMissed = true
		}
		return
	}
	if !ps.laidOut {
		lt := time.Now()
		pg.Scene.LayoutScene()
		ps.laidOut = true
		if d := time.Since(lt); Settings.VerboseConsole && d >= 50*time.Millisecond {
			ps.log(slog.LevelDebug, fmt.Sprintf("laying out the page for the box of an element took %v", d.Round(time.Millisecond)))
		}
	}
	if wb.Styles.Display == styles.DisplayNone || !wb.StateIs(states.Displayable) {
		return
	}
	dp := pg.pxDots()
	if dp <= 0 {
		return
	}
	pos := wb.Geom.Pos.Total.Sub(pg.viewportPos())
	size := wb.Geom.Size.Actual.Total
	return pos.X / dp, pos.Y / dp, size.X / dp, size.Y / dp, true
}

// elementAt returns the element that a click at the given position in CSS
// px (relative to the top left of the viewport, as for layout) goes to: that
// of the widget that gets the events there (see core.Scene.WidgetAt), or
// of the nearest widget that it is in that has an element of the page.
func (ps *pageScripts) elementAt(x, y float32) *html.Node {
	pg := ps.pg
	if !ps.shown || pg.scripts != ps || pg.Scene == nil {
		return nil
	}
	dp := pg.pxDots()
	if dp <= 0 {
		return nil
	}
	pos := pg.viewportPos().Add(math32.Vec2(x, y).MulScalar(dp))
	w := pg.Scene.WidgetAt(pos.ToPointFloor())
	for w != nil {
		wb := w.AsWidget()
		if wb == pg.AsWidget() {
			return nil
		}
		if n, ok := wb.Property("node").(*html.Node); ok && n != nil && n.Parent != nil {
			for n != nil && n.Type != html.ElementNode {
				n = n.Parent // the element of a text
			}
			if n != nil {
				return n
			}
		}
		p, _ := wb.Parent.(core.Widget)
		w = p
	}
	return nil
}

// colorProperties are the CSS properties whose computed values are
// colors, which browsers report as rgb() or rgba().
var colorProperties = map[string]bool{
	"color": true, "background-color": true, "border-color": true, "border-top-color": true,
	"border-right-color": true, "border-bottom-color": true, "border-left-color": true,
	"outline-color": true, "fill": true, "stroke": true, "text-decoration-color": true,
	"caret-color": true, "column-rule-color": true, "stop-color": true,
}

// computedStyle returns the computed value of the given CSS property of the
// given element, as browsers report it, from the style sheets of the page
// as it was last read (see [script.Options.ComputedStyle]): colors as rgb()
// (black for the default color), and font sizes in px, from its widget.
func (ps *pageScripts) computedStyle(n *html.Node, prop string) string {
	v := ps.context().ComputedValue(n, prop)
	switch {
	case prop == "font-size":
		if wb := ps.widgetOf(n); wb != nil {
			if dp := ps.pg.pxDots(); dp > 0 && wb.Styles.Font.Size.Dots > 0 {
				return strconv.FormatFloat(float64(wb.Styles.Font.Size.Dots/dp), 'f', -1, 32) + "px"
			}
		}
	case colorProperties[prop]:
		if v == "" {
			if prop != "color" {
				return ""
			}
			v = "black"
		}
		return cssColor(v)
	}
	return v
}

// cssColor returns the given CSS color as browsers report computed colors:
// rgb(r, g, b), or rgba(r, g, b, a) if it is not opaque, or the color
// itself if it is not one that can be parsed (as a gradient).
func cssColor(v string) string {
	c, err := colors.FromString(v)
	if err != nil {
		return v
	}
	r, g, b, a := colors.AsRGBA(c).R, colors.AsRGBA(c).G, colors.AsRGBA(c).B, colors.AsRGBA(c).A
	if a == 255 {
		return fmt.Sprintf("rgb(%d, %d, %d)", r, g, b)
	}
	if a == 0 {
		return "rgba(0, 0, 0, 0)"
	}
	// the colors are premultiplied by alpha
	un := func(x uint8) int { return int(math32.Round(float32(x) * 255 / float32(a))) }
	// the alpha with 2 decimals if they give the same 8 bit alpha, else 3, as Chrome does
	af := math.Round(float64(a)/255*100) / 100
	if uint8(math.Round(af*255)) != a {
		af = math.Round(float64(a)/255*1000) / 1000
	}
	return fmt.Sprintf("rgba(%d, %d, %d, %s)", un(r), un(g), un(b), strconv.FormatFloat(af, 'f', -1, 64))
}

// widgetOf returns the widget of the given element, if it has one.
func (ps *pageScripts) widgetOf(n *html.Node) *core.WidgetBase {
	pg := ps.pg
	if !ps.shown || pg.scripts != ps || pg.Scene == nil {
		return nil
	}
	if ps.widgets == nil {
		ps.widgets = map[*html.Node]*core.WidgetBase{}
		for _, cwb := range pg.AllWidgets() {
			if nd, ok := cwb.Property("node").(*html.Node); ok && nd != nil {
				if _, has := ps.widgets[nd]; !has {
					ps.widgets[nd] = cwb
				}
			}
		}
	}
	return ps.widgets[n]
}

// openScripts opens the given page (gotten with the given context from
// the given final URL) with its scripts: it parses it with scripting,
// shows it as it is parsed (as browsers show pages while their scripts
// load), and then runs its scripts, after which (and as they change it)
// it is rendered again, with the given change to the history. It returns
// false if its scripts cannot be run, for the page to be read without them.
func (pg *Page) openScripts(ctx *htmlengine.Context, page []byte, final string, mode historyMode, index int, cache *resourceCache, canceled func() bool, openedBy string, lt loadTimes) bool {
	ctx.Scripting = true
	// (as the photos of the front page of nytimes.com, which are read
	// again with the page as its scripts change it)
	ctx.ImageCache = htmlengine.NewImageCache(256 << 20)
	if Settings.BlockAds && !strings.Contains(ctx.Style, adStyles) {
		ctx.Style += adStyles // (the slots of the ads that are blocked)
	}
	// the images of the noscripts of lazy images are set as they are
	// gotten, with the lock of the page, once it is shown
	ctx.AsyncImages = func(f func()) {
		for range 300 {
			if canceled() {
				return
			}
			if pg.AsyncLockIfShown() {
				defer pg.AsyncUnlock()
				f()
				return
			}
			time.Sleep(100 * time.Millisecond) // (not shown yet)
		}
	}
	doc, err := htmlengine.ParseHTML(ctx, bytes.NewReader(page))
	if err != nil {
		ctx.Scripting = false
		return false
	}
	// its resources, in parallel, as it is read
	prefetch(ctx.PrefetchURLs(doc), ctx.GetURL, ctx.WebFonts, ctx.ImageCache, canceled)
	parsed := time.Since(lt.start)
	ps, err := pg.newPageScripts(ctx, doc, final, openedBy, lt.start, func(u string) (*http.Response, error) {
		if canceled() {
			return nil, errStopped
		}
		return cache.Stream(u)
	})
	if err != nil {
		slog.Error("web: running the scripts of the page", "url", final, "err", err)
		ctx.Scripting = false
		return false
	}
	if Settings.VerboseConsole {
		ps.log(slog.LevelDebug, fmt.Sprintf("page gotten in %v (%d bytes), parsed at +%.3fs", lt.gotten.Round(time.Millisecond), lt.size, parsed.Seconds()))
	}
	trace := func(u string, status, size int, d time.Duration, typ string, err error) {
		if !Settings.VerboseConsole || strings.Contains(typ, "javascript") || strings.Contains(typ, "ecmascript") {
			return // (scripts are in the console as they are run)
		}
		if err != nil {
			ps.log(slog.LevelDebug, fmt.Sprintf("GET %s: %v, %v", script.LogURL(u), err, d.Round(time.Millisecond)))
			return
		}
		if typ != "" {
			typ = ", " + typ
		}
		ps.log(slog.LevelDebug, fmt.Sprintf("GET %s: %d, %d bytes%s, %v", script.LogURL(u), status, size, typ, d.Round(time.Millisecond)))
	}
	cache.trace.Store(&trace)
	readStart := time.Now()
	content, err := ps.read() // no script has run yet
	if Settings.VerboseConsole {
		ps.log(slog.LevelDebug, fmt.Sprintf("first read of the page took %v (with the style sheets and images that it got)", time.Since(readStart).Round(time.Millisecond)))
	}
	if canceled() {
		ps.engine.Close()
		return true
	}
	<-pg.shown // AsyncLock is not safe before then
	pg.AsyncLock()
	defer pg.AsyncUnlock()
	if canceled() {
		ps.engine.Close()
		return true
	}
	pg.loading = ""
	if err != nil {
		core.ErrorSnackbar(pg, err, "Error opening page")
		pg.opened(pg.currentURL())
		ps.engine.Close()
		pg.frameLoaded()
		return true
	}
	// a page that redirects is replaced by the page that it redirects to
	if ref := ps.ctx.RefreshURL; ref != "" {
		if u, err := htmlengine.ParseRelativeURL(ref, final); err == nil && u.String() != final {
			ps.engine.Close()
			pg.open(u.String(), mode, index, 1)
			return true
		}
	}
	pg.setHistory(final, mode, index)
	pg.Context.PageURL = final
	pg.Title = ps.ctx.Title
	pg.setMedia(&pageMedia{ctx: ps.ctx, html: page, url: final, cache: cache})
	pg.showScripts(ps)
	pg.setContent(content)
	if Settings.VerboseConsole {
		// once it has been laid out and rendered
		content.Defer(func() { ps.log(slog.LevelDebug, "first render of the page") })
	}
	if u, err := neturl.Parse(final); err == nil && u.Fragment != "" {
		pg.Defer(func() { pg.scrollToFragment(u.Fragment) })
	} else if mode == historyNew {
		pg.scrollToTop()
	}
	pg.opened(final)
	ps.engine.Load(pg.frameLoaded) // rendered again after the load event
	return true
}

// showScripts makes the given scripts those of the page that is shown,
// stopping those of the page before (with the lock of the page held, in a
// task of the given scripts).
func (pg *Page) showScripts(ps *pageScripts) {
	if pg.scripts != nil && pg.scripts != ps {
		pg.scripts.engine.Close()
	}
	pg.scripts = ps
	if ps == nil {
		pg.mediaEngine.Store(nil)
		return
	}
	pg.mediaEngine.Store(ps.engine)
	ps.shown = true
	// (the tasks that hold the page for long, which it is not responsive
	// for, are in a verbose console)
	var locked time.Time
	ps.engine.SetLock(func() bool {
		ok := pg.AsyncLockIfShown()
		if ok {
			locked = time.Now()
		}
		return ok
	}, func() {
		if d := time.Since(locked); Settings.VerboseConsole && d >= longTask {
			ps.log(slog.LevelDebug, fmt.Sprintf("a task of the scripts held the page for %v", d.Round(time.Millisecond)))
		}
		pg.AsyncUnlock()
	})
	if ps.pending {
		ps.pending = false
		ps.engine.ChangedFor("the page is shown")
	}
}

// ScriptConsole returns the console messages of the scripts of the page
// that is shown (and their errors), oldest first, followed by those of the
// pages in its frames, each marked with the URL of its frame (as the
// captchas of bot checks, whose errors were not shown).
func (pg *Page) ScriptConsole() []string {
	var msgs []string
	if ps := pg.scripts; ps != nil {
		ps.consoleMu.Lock()
		msgs = append(msgs, ps.console...)
		ps.consoleMu.Unlock()
	}
	for _, fp := range pg.frames {
		for _, m := range fp.ScriptConsole() {
			if !strings.HasPrefix(m, "[frame ") {
				src, _, _ := strings.Cut(fp.frame.src, "?") // (without its long query)
				m = "[frame " + src + "] " + m
			}
			msgs = append(msgs, m)
		}
	}
	return msgs
}

// showConsole shows the console messages of the scripts of the page.
func (pg *Page) showConsole() {
	msgs := pg.ScriptConsole()
	all := strings.Join(msgs, "\n")
	if all == "" {
		all = "No messages"
	}
	d := core.NewBody("Script console")
	core.NewText(d).SetText(pg.currentURL()).Styler(func(s *styles.Style) { s.Font.Size.Dp(12) })
	tx := core.NewText(d).SetText(html.EscapeString(all))
	tx.Styler(func(s *styles.Style) {
		s.Font.Family = rich.Monospace
		s.Text.WhiteSpace = text.WhiteSpacePreWrap
	})
	d.AddOKOnly().RunWindowDialog(pg)
}

// ancestorForm returns the form element that the given node is in, if any.
func ancestorForm(n *html.Node) *html.Node {
	for p := n.Parent; p != nil; p = p.Parent {
		if p.Type == html.ElementNode && p.Data == "form" {
			return p
		}
	}
	return nil
}

// isSubmitter returns whether the given element submits its form when it
// is clicked (a submit button).
func isSubmitter(n *html.Node) bool {
	typ := ""
	for _, a := range n.Attr {
		if a.Key == "type" {
			typ = strings.ToLower(strings.TrimSpace(a.Val))
		}
	}
	switch n.Data {
	case "button":
		return typ == "" || typ == "submit"
	case "input":
		return typ == "submit" || typ == "image"
	}
	return false
}

// saveDOM saves the document of the page as its scripts have made it (its
// DOM, as document.documentElement.outerHTML) to an HTML file in the
// Downloads directory, named for the host of the page and the time, and
// those of the pages of its frames (as the challenge of reCAPTCHA) to files
// named for it and their hosts, and shows where in a snackbar (not with
// the lock of the page held: the DOMs are gotten in tasks of the scripts,
// which lock the page).
func (pg *Page) saveDOM() {
	snack := func(msg string) {
		if pg.AsyncLockIfShown() {
			core.MessageSnackbar(pg, msg)
			pg.AsyncUnlock()
		}
	}
	if pg.scripts == nil {
		snack("Only pages with JavaScript on can be saved")
		return
	}
	home, _ := os.UserHomeDir()
	base := filepath.Join(home, "Downloads", hostOf(pg.scripts.engine.PageURL())+"-"+time.Now().Format("20060102-150405"))
	n := 0
	var save func(p *Page, file string) error
	save = func(p *Page, file string) error {
		ps := p.scripts
		if ps == nil {
			return nil
		}
		v, err := ps.engine.RunString(`"<!DOCTYPE html>\n" + document.documentElement.outerHTML`)
		if err != nil {
			if !ps.engine.Closed() {
				return err
			}
			// the scripts were stopped (as they ran too long), and the
			// document is as they left it, rendered without them
			var b bytes.Buffer
			if err := html.Render(&b, ps.doc); err != nil {
				return err
			}
			v = b.String()
		}
		if err := os.WriteFile(file, []byte(fmt.Sprint(v)), 0o644); err != nil {
			return err
		}
		n++
		var frames []*Page
		if p.AsyncLockIfShown() {
			for _, fp := range p.frames {
				frames = append(frames, fp)
			}
			p.AsyncUnlock()
		}
		for i, fp := range frames {
			if fp.scripts == nil {
				continue
			}
			ff := strings.TrimSuffix(file, ".html") + fmt.Sprintf("-frame%d-%s.html", i+1, hostOf(fp.scripts.engine.PageURL()))
			if err := save(fp, ff); err != nil {
				return err
			}
		}
		return nil
	}
	if err := save(pg, base+".html"); err != nil {
		snack("Error saving the page: " + err.Error())
		return
	}
	msg := "Saved the page to " + base + ".html"
	if n > 1 {
		msg += fmt.Sprintf(" (and %d frames)", n-1)
	}
	// the resources of the page (style sheets, fonts, images), for it to
	// be read again offline, as for its layout and speed
	var cache *resourceCache
	if pg.AsyncLockIfShown() {
		if pg.media != nil {
			cache = pg.media.cache
		}
		pg.AsyncUnlock()
	}
	if cache != nil {
		if nr, err := cache.save(base+"-resources", 200<<20); err != nil {
			snack("Error saving the resources: " + err.Error())
			return
		} else if nr > 0 {
			msg += fmt.Sprintf(", %d resources", nr)
		}
	}
	// the console messages (of the page and its frames) are saved with it,
	// for finding why it does not work
	var console []string
	if pg.AsyncLockIfShown() {
		console = pg.ScriptConsole()
		pg.AsyncUnlock()
	}
	if len(console) > 0 {
		if err := os.WriteFile(base+"-console.txt", []byte(strings.Join(console, "\n")+"\n"), 0o644); err != nil {
			snack("Error saving the console: " + err.Error())
			return
		}
		msg += ", with its console"
	}
	snack(msg)
}

// hostOf returns the host of the given URL, or "page".
func hostOf(u string) string {
	if pu, err := url.Parse(u); err == nil && pu.Host != "" {
		return pu.Host
	}
	return "page"
}

// transitions dispatches the events of the given transitions of the
// properties of elements (which are not rendered: the elements have their
// new styles at once): transitionrun and transitionstart now, and
// transitionend when they would end, as pages wait for it (as Google
// sign-in, to show its next step).
func (ps *pageScripts) transitions(ts []css.Transition) {
	e := ps.engine
	for _, t := range ts {
		props := map[string]any{"propertyName": t.Property, "elapsedTime": 0.0}
		e.Dispatch(t.Node, "transitionrun", props, nil)
		e.Dispatch(t.Node, "transitionstart", props, nil)
		end := map[string]any{"propertyName": t.Property, "elapsedTime": t.Duration.Seconds()}
		// (a closed engine, of a page that is gone, runs no tasks)
		time.AfterFunc(t.Delay+t.Duration, func() { e.Dispatch(t.Node, "transitionend", end, nil) })
	}
}

// logFallback logs to the verbose console why the given kind of update of
// the page (a restyle or reread) could not be made, as recorded by the
// context ([htmlengine.Context.Fallback]), and what is done instead, as
// pages read whole often (as nytimes.com, about 20 times as it loads,
// whose elements were resized each time) are slow and jumpy.
func (ps *pageScripts) logFallback(kind, instead string) {
	if !Settings.VerboseConsole {
		return
	}
	why := ps.ctx.Fallback()
	if why == "" {
		why = "unknown"
	}
	ps.log(slog.LevelDebug, fmt.Sprintf("%s of the page not possible (%s): %s", kind, why, instead))
}

// prefetch gets the resources of the document that the given context
// reads that are not in the cache of the page yet in parallel (see
// [prefetch]), as it is read: the images that scripts add (as the
// slideshows of npr.org) were gotten one at a time as it was read (8s).
func (ps *pageScripts) prefetch(ctx *htmlengine.Context) {
	prefetch(ctx.PrefetchURLs(ps.doc), ctx.GetURL, ctx.WebFonts, ctx.ImageCache, ps.engine.Closed)
}
