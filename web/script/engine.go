// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

// Package script runs the scripts of the web pages of the web browser,
// with the goja JavaScript engine.
//
// The DOM of a page is its parsed HTML (x/net/html nodes), which htmlcore
// reads into widgets. Scripts change the nodes through the DOM API, which
// is written in JavaScript (prelude.js) on top of a small set of Go
// functions (dom.go), and the page is read into widgets again after each
// task of the scripts that changes it (see [Options.Render]).
//
// As in browsers, the scripts of a page run in one thread: an [Engine] has
// a goroutine that runs its tasks (scripts, timers, events, the results of
// network requests) one at a time, each while holding the lock of the
// widgets of the page (see [Options.Lock]), so that the scripts never run
// while the page is being styled or rendered. Promise callbacks
// (microtasks) run at the end of each task.
package script

import (
	"bytes"
	_ "embed"
	"errors"
	"fmt"
	"image"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dop251/goja"
	"golang.org/x/net/html"
)

//go:embed prelude.js
var preludeSource string

// prelude is the compiled prelude, which is shared by the engines.
var prelude = sync.OnceValues(func() (*goja.Program, error) {
	return goja.Compile("prelude.js", preludeSource, true)
})

// Options are the options of an [Engine]: the functions with which the
// scripts of a page interact with the app that shows it.
type Options struct {

	// PageURL is the URL of the page, which the URLs of the
	// page are relative to (and its location).
	PageURL string

	// GetURL gets the resources of the page (scripts and the requests of
	// its scripts), as [htmlengine.Context.GetURL].
	GetURL func(url string) (*http.Response, error)

	// GetStream, if set, is used instead of GetURL for the requests of
	// fetch. It returns the response once its headers have been gotten,
	// and its body, which has to be closed, comes as it is read.
	GetStream func(url string) (*http.Response, error)

	// Lock and Unlock, if set, lock and unlock the widgets of the page
	// for running a task (see [Engine.SetLock]). Lock returns false if
	// the page is gone (as when its window is closed), which closes the
	// engine.
	Lock   func() bool
	Unlock func()

	// Render, if set, reads the document into the widgets of the page
	// again after a task has changed it. It is called with the lock held.
	//
	// It is called without the lock of the page (but while no script runs),
	// to read the document into new widgets, and returns the function that
	// shows them (as it replaces the widgets of the page), which is called
	// with the lock held, or nil.
	Render func() (commit func())

	// Restyle, if set, styles the widgets of the given elements again
	// after a task has changed only attributes of theirs that select them
	// in style rules (as their class and style), or their states (as their
	// :hover), without reading the document into new widgets, which is
	// costly for large pages (as those that animate the styles of their
	// elements on each frame). It is called as Render is, and its commit
	// returns false if the elements can not be restyled so (as for a
	// change of their display), for the page to be rendered instead.
	Restyle func(nodes []*html.Node) (commit func() bool)

	// Reread, if set, updates the widgets of the page after a task has
	// changed the given elements themselves (as their attributes), the
	// children of the given elements (as nodes added to them, or their
	// text), and the given elements as Restyle does, by reading only the
	// elements that have changed again, keeping the widgets of the others.
	// It is called as Render is, and its commit returns false if the
	// changes can not be made so (as for a new style sheet), for the page
	// to be rendered instead.
	Reread func(self, children, styled []*html.Node) (commit func() bool)

	// Layout, if set, returns the position and size of the box of the
	// given node in CSS px, relative to the top left of the page, after
	// the page is laid out (rendering it first if it has changed), and
	// false if it has none (as when it is not displayed). It is called
	// with the lock held.
	Layout func(n *html.Node) (x, y, w, h float32, ok bool)

	// ElementAt, if set, returns the element that a click at the given
	// position (in CSS px, in the coordinates of Layout) goes to, as for
	// document.elementFromPoint, or nil. It is called with the lock held.
	ElementAt func(x, y float32) *html.Node

	// ComputedStyle, if set, returns the computed value of the given CSS
	// property of the given element, as browsers report it (as colors as
	// rgb()), from the style sheets of the page as it was last read (not
	// its inline style, which scripts have), or "" if it is unknown.
	// It is called with the lock held.
	ComputedStyle func(n *html.Node, prop string) string

	// Viewport, if set, returns the width and height of the viewport
	// in CSS px (as for innerWidth).
	Viewport func() (w, h float32)

	// FocusKeys, if set, gives the page the focus, for the keys of an
	// editable element that a script focused (see [Engine.KeyFocus]).
	// It is called with the lock.
	FocusKeys func()

	// PixelRatio, if set, returns the number of pixels of the screen of a
	// CSS px (as for devicePixelRatio). It is called without the lock.
	PixelRatio func() float32

	// Scroll, if set, returns the position that the page is scrolled to
	// and its size, that it scrolls in, in CSS px (as for scrollY and
	// scrollHeight), as of its last layout. It is called without the lock,
	// as scripts get these for each frame of an animation.
	Scroll func() (x, y, w, h float32)

	// MediaMatches, if set, returns whether a media query list matches
	// the viewport (as for matchMedia).
	MediaMatches func(query string) bool

	// Media, if set, plays the video elements of the page for its scripts
	// (see [MediaPlayer]); they are not played otherwise.
	Media MediaPlayer

	// Canvas, if set, shows the given image of what the scripts have drawn
	// on the given canvas element of the document (nil if it has no
	// pixels), which is not changed after. It is called after tasks, and
	// not with the lock held.
	Canvas func(n *html.Node, frame *image.RGBA)

	// Image, if set, returns the image at the given URL if the page has
	// loaded it, for the canvases of the scripts, or nil.
	Image func(url string) image.Image

	// Navigate, if set, opens the given URL, as for location.href, which
	// replaces the current page in the history if replace is true.
	Navigate func(url string, replace bool)

	// Submit, if set, opens the page of the given URL with a POST request
	// with the given body, of the given content type, as for the
	// submission of a form with the POST method.
	Submit func(url, contentType string, body []byte)

	// SubmitFrame, if set, opens the page of the given URL in the frame of
	// the given iframe element of the page, as for the submission of a
	// form whose target is the name of the iframe: with a POST request
	// with the given body, of the given content type, or a GET if post is
	// false (as Google opens its account menu in a frame).
	SubmitFrame func(iframe *html.Node, url, contentType string, body []byte, post bool)

	// ChooseFiles, if set, opens a dialog for the files of the given input
	// element of type file, as when a script clicks it (as for a button of
	// the page for a hidden one), which are set with [Engine.SetFiles].
	ChooseFiles func(input *html.Node)

	// PushState, if set, is called when a script changes the URL of the
	// page without opening it (history.pushState and replaceState).
	PushState func(url string, replace bool)

	// Storage, if set, has the localStorage of the pages, by origin.
	Storage *Storage

	// Cookies, if set, has the cookies of the pages (as for document.cookie).
	Cookies http.CookieJar

	// Parent, if set, returns the engine of the window that the page is
	// in a frame of (an iframe), for window.parent and top, or nil.
	Parent func() *Engine

	// FrameOf, if set, returns the engine of the page in the frame of the
	// given iframe element, if it has one (with scripts), for the
	// contentWindow of the iframe. It is called in tasks.
	FrameOf func(n *html.Node) *Engine

	// Log, if set, receives the messages of the console of the
	// page (and the errors of its scripts), with their level.
	Log func(level slog.Level, msg string)

	// Trace, if set and returning true, makes the engine log what the
	// scripts do (with Log, at the debug level), for finding why a page
	// does not work (as a captcha that only says that something went
	// wrong): the requests that they make and the scripts that they load,
	// with their statuses and sizes, the messages that they post to other
	// windows (and those that are not delivered for their target origin),
	// and the properties that they get that the objects of the browser
	// (the global object, the DOM, navigator, ...) do not have, once each.
	Trace func() bool

	// TaskTimeout is the longest time that a task can run before it is
	// interrupted (as a script that does not end); 0 is 10 seconds.
	TaskTimeout time.Duration

	// worker is whether the engine is that of a worker (see worker.go).
	worker bool
}

// maxCallStack is the maximum depth of the calls of scripts, about that
// of browsers.
const maxCallStack = 10000

// Engine runs the scripts of a page (see the package documentation).
type Engine struct {
	canvas scriptCanvas // the canvases of the page (see canvas.go)
	gpu    gpuState     // the WebGPU of the page (see webgpu.go)
	wasm   wasmState    // the WebAssembly of the page (see webassembly.go)

	// moveMu guards movePending, the pending move of the mouse, which is
	// dispatched in a task (see Engine.Move), and replaced by later moves
	// until then.
	moveMu      sync.Mutex
	movePending *pendingMove

	// wheel is the scrolling to be dispatched (see Engine.Wheel).
	wheel wheelState

	// contextMenus is whether scripts have listened to contextmenu events.
	contextMenus atomic.Bool

	opts Options
	vm   *goja.Runtime
	doc  *html.Node

	// insertedPending is the number of the scripts that were inserted in
	// the document while it loaded that have not run yet, which the load
	// event is after (see [Engine.Load]); only used in tasks.
	insertedPending int

	// focusRequest is the element that a script last focused (with focus),
	// if the page has not been rendered since (see [Engine.TakeFocus]).
	focusRequest *html.Node

	// keyFocus is the editable element that a script focused, if it still
	// has the focus (see [Engine.KeyFocus]).
	keyFocus atomic.Pointer[html.Node]

	// keysRequest is whether the page needs to get the focus for keyFocus
	// (see [Engine.focusKeys]).
	keysRequest bool

	// composing is whether the nodes of the document are linked as its
	// composed tree (see Engine.compose), and composed is the state of it.
	composing bool
	composed  composition

	// scrollPending is whether a task of Scrolled has not run yet.
	scrollPending atomic.Bool

	// shadowRoots has the shadow roots (fragments) of the elements that
	// scripts have attached them to, for [Engine.Unassigned].
	shadowRoots map[*html.Node]*html.Node

	// shadowHosts has the hosts of the shadow roots, by their root.
	shadowHosts map[*html.Node]*html.Node

	// names has the elements that are properties of the window by their
	// names, once one is looked up.
	names nameIndex

	// fetchIdle is how long the next part of the body of a response is
	// waited for (which tests set).
	fetchIdle time.Duration

	// userAt is when the user last did something, in a task (see
	// [userActivation]).
	userAt time.Time

	// mu protects the fields below it, which are used by other goroutines.
	mu      sync.Mutex
	queue   []func()
	wake    chan struct{}
	closed  bool
	timers  map[int]*time.Timer
	timerID int
	fetches map[int]*scriptFetch  // the requests of fetch that are not done
	checks  map[*html.Node]bool   // of the controls (see Checked)
	sockets map[int]*scriptSocket // the WebSockets that are not closed
	rtc     rtcState              // the RTCPeerConnections
	blobs   map[string]blob       // the object URLs of blobs (URL.createObjectURL)

	// mediaSources are the MediaSources of the page, by their object URLs
	// (see mse.go).
	mediaSources map[string]*MediaSource
	modules      map[string]bool // the URLs of the modules defined (moduleGraph)

	lock     func() bool
	unlock   func()
	pending  int // tasks queued or running, for tests (Wait)
	stopped  chan struct{}
	inTask   bool
	nodes    nodeIDs
	dirty    bool
	loading  bool       // whether the scripts of the page are being loaded
	current  *html.Node // the script element that is running, if any
	jsDOM    *goja.Object
	dispatch goja.Callable // __dom.dispatch, set by the prelude
	fire     goja.Callable // __dom.fireTimer, set by the prelude
	callback goja.Callable // __dom.callback, set by the prelude
	session  *Storage      // the sessionStorage of the page
	// lastRender is when the page was last rendered, and renderTimer
	// whether a render is pending (see [Engine.renderSoon]).
	lastRender time.Time
	imports    *importMap    // the import map of the page, if any
	renderCost time.Duration // how long the last render took
	// restyleCost is how long the last restyle took (see Options.Restyle),
	// and rereadCost the last reread (see Options.Reread)
	restyleCost, rereadCost time.Duration
	// styled are the elements to restyle (see Options.Restyle), whose
	// changes need no render of the page, as dirty is for the others.
	styled []*html.Node
	// selfNodes are the elements that have changed themselves, and
	// childNodes those whose children have, since the page was last
	// rendered (see Options.Reread), unless whole is set, for which all
	// of it is rendered again.
	selfNodes, childNodes []*html.Node
	whole                 bool
	// childEdits has the number of changes of the children of each
	// element recorded since the page was last rendered, and inserted the
	// parent of each element inserted alone since then, so that one that
	// is removed again (as the elements that scripts add to measure text,
	// or hidden frames) changes nothing (see Engine.cancelInsert).
	childEdits map[*html.Node]int
	inserted   map[*html.Node]*html.Node
	// wholeWhy is why whole is set, for the verbose console.
	wholeWhy string
	// taskLock and taskUnlock are the functions that lock and unlock the
	// page for the task that is running (see [Engine.lockTask]),
	// taskLocked is whether it is locked, and lockLost is whether it could
	// not be locked (the page is gone).
	taskLock   func() bool
	taskUnlock func()
	taskLocked bool
	lockLost   bool
	// lockMu guards taskLocked, lockUses, lockUsed, and lockTimer, as the
	// lock of a task is released by a timer (see Engine.lockTask):
	// lockUses is the number of calls of the task that use it now, and
	// lockUsed when the last of them ended.
	lockMu    sync.Mutex
	lockUses  int
	lockUsed  time.Time
	lockTimer *time.Timer
	// lockedAt is when the lock of the task was taken (see lockYield),
	// lockBy the native function that took it, lockBusy how long it has
	// been used by calls (not idle) since, as of useStart, and nativeName the
	// native function that is running, for the verbose console (see
	// Engine.traceHold).
	lockedAt, useStart time.Time
	lockBy, nativeName string
	lockBusy           time.Duration
	// domChanges is the number of changes of the document, by which the
	// iframe elements of it, frameNodes, are found again when it has
	// changed since framesAt (minus one; see [Engine.forFrames]).
	domChanges, framesAt int

	// navStack is the call stack of the script that last navigated the
	// page (see [Engine.NavigateStack]).
	navStack   atomic.Value
	frameNodes []*html.Node
	// changedNodes are the nodes that have changed since the page was
	// last rendered (see [Engine.changedAround]).
	changedNodes []*html.Node
	renderTimer  bool
	ran          map[*html.Node]bool // the script elements that have run

	// taskTimer interrupts the task that is running when it has run for
	// longer than TaskTimeout, not counting renders (see pauseLimit): taskLeft is the time
	// left since taskStart. They are used by the goroutine of the engine.
	taskTimer *time.Timer
	taskLeft  time.Duration

	// taskBoxes is the number of times that the task got boxes while
	// they were throttled, and taskLayouts the renders that it got then
	// (see [Engine.throttleLayout]).
	taskBoxes, taskLayouts int

	// pageLayouts is the number of renders for boxes that throttleLayout
	// allowed while it would have throttled them.
	pageLayouts int
	taskStart   time.Time
	timeouts    int // the number of tasks interrupted for running too long

	// windows are the engines of the windows of frames that the scripts
	// have seen, by their number less 1, and windowIDs their numbers
	// (see [Engine.windowID]); only used in tasks.
	windows   []*Engine
	windowIDs map[*Engine]int

	// rejected are the promises that were rejected without a handler in
	// the task that is running, which are reported at its end if they
	// still have none, as "Uncaught (in promise)" in browsers; only used
	// in tasks.
	rejected []rejection

	// owner is the engine that made this one as a worker, if any, and
	// ownerID the number of its Worker object there (see worker.go).
	owner   *Engine
	ownerID int

	// workers are the workers that the scripts made, by their numbers;
	// protected by mu.
	workers map[int]*Engine

	// workerReady is whether the script of a worker has run, before which
	// the messages to it are workerPending, as in browsers; protected by mu.
	workerReady   bool
	workerPending []workerMessage
}

// workerMessage is a message (as JSON) to a worker, with the pairs of the
// ends of the ports that it transfers (see transferPorts).
type workerMessage struct {
	data  string
	ports [][2]int64
}

// rejection is a promise that was rejected without a handler, with the
// call stack where it was rejected (as the error of an async function has
// no stack of where it was thrown).
type rejection struct {
	promise *goja.Promise
	stack   string
}

// New returns a new [Engine] for the given parsed document with the given
// options, which runs the prelude (the DOM and web APIs). The scripts of
// the document are run with [Engine.Load].
func New(doc *html.Node, opts Options) (*Engine, error) {
	prog, err := prelude()
	if err != nil {
		return nil, fmt.Errorf("compiling prelude: %w", err)
	}
	if opts.TaskTimeout == 0 {
		opts.TaskTimeout = 10 * time.Second
	}
	e := &Engine{fetchIdle: fetchIdle, opts: opts, doc: doc, wake: make(chan struct{}, 1), stopped: make(chan struct{}),
		timers: map[int]*time.Timer{}, lock: opts.Lock, unlock: opts.Unlock}
	e.nodes.init()
	e.shadowRoots = map[*html.Node]*html.Node{}
	e.shadowHosts = map[*html.Node]*html.Node{}
	e.vm = goja.New()
	e.vm.SetFieldNameMapper(goja.UncapFieldNameMapper())
	// a script that recurses without end gets a RangeError (as in browsers)
	// instead of running until it times out, using ever more memory
	e.vm.SetMaxCallStackSize(maxCallStack)
	e.vm.SetPromiseRejectionTracker(func(p *goja.Promise, op goja.PromiseRejectionOperation) {
		switch op {
		case goja.PromiseRejectionReject:
			var b bytes.Buffer
			for _, f := range e.vm.CaptureCallStack(8, nil) {
				b.WriteString("\n\tat ")
				f.Write(&b)
			}
			e.rejected = append(e.rejected, rejection{p, b.String()})
		case goja.PromiseRejectionHandle:
			if i := slices.IndexFunc(e.rejected, func(r rejection) bool { return r.promise == p }); i >= 0 {
				e.rejected = slices.Delete(e.rejected, i, i+1)
			}
		}
	})
	e.jsDOM = e.vm.NewObject()
	e.defineDOM()
	e.defineIntl()
	e.defineNavigator()
	e.defineFrames()
	e.defineWorkers()
	e.definePorts()
	e.vm.Set("__dom", e.jsDOM)
	if _, err := e.vm.RunProgram(prog); err != nil {
		return nil, fmt.Errorf("running prelude: %w", err)
	}
	for name, dst := range map[string]*goja.Callable{"dispatch": &e.dispatch, "fireTimer": &e.fire, "callback": &e.callback} {
		f, ok := goja.AssertFunction(e.jsDOM.Get(name))
		if !ok {
			return nil, fmt.Errorf("prelude: no __dom.%s", name)
		}
		*dst = f
	}
	go e.loop()
	e.watchActivity()
	return e, nil
}

// SetLock sets the functions that lock and unlock the widgets of the page
// for each task (as once the page is shown).
func (e *Engine) SetLock(lock func() bool, unlock func()) {
	e.mu.Lock()
	e.lock, e.unlock = lock, unlock
	e.mu.Unlock()
}

// PageURL returns the URL of the page, which its scripts can change
// (with history.pushState). It must be called in a task.
func (e *Engine) PageURL() string {
	return e.opts.PageURL
}

// Document returns the document of the engine.
func (e *Engine) Document() *html.Node {
	return e.doc
}

// Post adds the given task to the queue of the engine, which runs it in
// its goroutine (with the lock of the page held). It does nothing once
// the engine is closed.
func (e *Engine) Post(task func()) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return
	}
	e.pending++
	e.queue = append(e.queue, task)
	select {
	case e.wake <- struct{}{}:
	default:
	}
}

// Closed returns whether the engine has been closed, as when the scripts
// of the page were stopped for running too long: then it runs no tasks.
func (e *Engine) Closed() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.closed
}

// Wait waits until the engine has no tasks queued or running (as for
// tests; timers that have not fired do not count).
func (e *Engine) Wait() {
	for {
		e.mu.Lock()
		n := e.pending
		e.mu.Unlock()
		if n == 0 {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// done records that a task has run.
func (e *Engine) done() {
	e.mu.Lock()
	e.pending--
	e.mu.Unlock()
}

// Close stops the engine: its timers and the tasks that are queued.
func (e *Engine) Close() {
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		return
	}
	e.closed = true
	defer e.unwatchActivity()
	for _, t := range e.timers {
		t.Stop()
	}
	e.timers = nil
	e.pending -= len(e.queue)
	e.queue = nil
	e.mu.Unlock()
	e.vm.Interrupt(errClosed)
	close(e.wake)
	e.closeWorkers()
	e.closeMediaSources()
	e.closeFetches()
	e.closeSockets()
	e.closeRTC()
	e.closeGPU()
	e.stopWasm()
}

var errClosed = errors.New("the page is closed")

// loop runs the tasks of the engine, until it is closed.
func (e *Engine) loop() {
	defer close(e.stopped)
	for range e.wake {
		for {
			e.mu.Lock()
			if e.closed || len(e.queue) == 0 {
				e.mu.Unlock()
				break
			}
			task := e.queue[0]
			e.queue = e.queue[1:]
			lock, unlock := e.lock, e.unlock
			e.mu.Unlock()
			// The task runs without the lock of the page, which it takes
			// only when it needs the widgets of the page (see lockTask), so
			// that the app is responsive while scripts run.
			e.lockMu.Lock()
			e.taskLock, e.taskUnlock, e.taskLocked, e.lockUses = lock, unlock, false, 0
			e.lockMu.Unlock()
			e.runTask(task)
			e.unlockTask()
			e.presentCanvases()
			e.presentGPUCanvases()
			gone := e.lockLost
			e.lockMu.Lock()
			e.taskLock, e.taskUnlock, e.taskLocked, e.lockLost = nil, nil, false, false
			e.lockMu.Unlock()
			if gone {
				e.done()
				go e.Close() // the page is gone
				continue
			}
			e.focusKeys(lock, unlock)
			e.renderSoon(lock, unlock)
			e.done()
		}
	}
}

// InTask returns whether a task of the scripts is running, as for a render
// that a script forces (in the goroutine of the engine).
func (e *Engine) InTask() bool {
	return e.inTask
}

// lockTask locks the page for the task that is running, if it is not
// locked yet, for what needs the widgets of the page (as the boxes of
// elements), returning false if the page is gone. It is a use of the lock
// by the native function that calls it (see [Engine.native]), which ends
// when the function returns; the lock is released once it has not been
// used for [lockIdle], as the scripts run on (a task of nytimes.com that
// got the box of an element held the page to its end, for seconds, in
// which nothing responded), or else at the end of the task. A task runs
// without the lock until it needs it (see loop).
func (e *Engine) lockTask() bool {
	if e.taskLock == nil {
		return !e.lockLost
	}
	e.lockMu.Lock()
	if e.taskLocked && (e.lockUses > 0 || time.Since(e.lockedAt) < lockYield) {
		if e.lockUses == 0 {
			e.useStart = time.Now()
		}
		e.lockUses++
		e.lockMu.Unlock()
		return !e.lockLost
	}
	if e.taskLocked {
		e.traceHold()
		// held for lockYield by uses that follow each other (as of a
		// script that gets the boxes of elements as it animates them, for
		// seconds on npr.org): it is released for the app to take it, and
		// taken again
		if e.lockTimer != nil {
			e.lockTimer.Stop()
			e.lockTimer = nil
		}
		e.taskUnlock()
		e.taskLocked = false
	}
	e.lockMu.Unlock()
	if e.lockLost || !e.taskLock() {
		e.lockLost = true
		return false
	}
	e.lockMu.Lock()
	e.taskLocked = true
	e.lockedAt, e.useStart, e.lockBusy, e.lockBy = time.Now(), time.Now(), 0, e.nativeName
	e.lockUses++
	e.lockMu.Unlock()
	return true
}

// lockYield is how long the lock of a task is held for uses of it that
// follow each other before it is released between them, for the app to
// take it (see [Engine.lockTask]).
const lockYield = 50 * time.Millisecond

// lockIdle is how long the lock of a task is kept without being used,
// for the next uses of it (as of scripts that get the boxes of many
// elements), before it is released (see [Engine.lockTask]).
const lockIdle = 20 * time.Millisecond

// native returns the given native function of the scripts, ending the uses
// of the lock of the task that it makes (see [Engine.lockTask]).
func (e *Engine) native(name string, f func(call goja.FunctionCall) goja.Value) func(call goja.FunctionCall) goja.Value {
	return func(call goja.FunctionCall) goja.Value {
		e.lockMu.Lock()
		before := e.lockUses
		prev := e.nativeName
		e.nativeName = name
		e.lockMu.Unlock()
		defer func() {
			e.lockMu.Lock()
			e.nativeName = prev
			e.lockMu.Unlock()
			e.endLockUses(before)
		}()
		defer func() {
			if r := recover(); r != nil {
				panic(e.domError(r))
			}
		}()
		return f(call)
	}
}

// domError returns the given panic of a native function as the error that
// the scripts get: a DOMException of the name of a [domException] (as a
// SyntaxError of an invalid selector, which scripts check the name of, as
// for the selectors that are not supported), instead of a GoError, or
// else the panic as it is.
func (e *Engine) domError(r any) any {
	o, ok := r.(*goja.Object)
	if !ok {
		return r
	}
	v := o.Get("value") // (the error of a GoError)
	if v == nil {
		return r
	}
	err, ok := v.Export().(error)
	var de *domException
	if !ok || !errors.As(err, &de) {
		return r
	}
	ctor, ok := goja.AssertConstructor(e.vm.Get("DOMException"))
	if !ok {
		return r
	}
	obj, cerr := ctor(nil, e.vm.ToValue(de.msg), e.vm.ToValue(de.name))
	if cerr != nil {
		return r
	}
	return obj
}

// longHold is how long the lock of a task is held for it to be in the
// verbose console with what held it (see [Engine.traceHold]).
const longHold = time.Second

// traceHold reports the hold of the lock of the task that ends, if it was
// long, in the verbose console: the native function that took it, and how
// long calls used it (as for a page of npr.org that was held for 5s by a
// task, which was not otherwise in the console). It is called with lockMu
// held, as the lock is released.
func (e *Engine) traceHold() {
	held := time.Since(e.lockedAt)
	if held < longHold || !e.tracing() {
		return
	}
	busy := e.lockBusy
	if e.lockUses > 0 {
		busy += time.Since(e.useStart)
	}
	by := e.lockBy
	if by == "" {
		by = "the engine"
	}
	go e.tracef("the page was held for %v from %s, %v of it in calls of the scripts that use it", held.Round(time.Millisecond), by, busy.Round(time.Millisecond))
}

// endLockUses ends the uses of the lock of the task beyond the given
// number, and releases it once it has not been used for [lockIdle].
func (e *Engine) endLockUses(n int) {
	e.lockMu.Lock()
	defer e.lockMu.Unlock()
	if e.lockUses <= n {
		return
	}
	e.lockUses = n
	if n > 0 {
		return
	}
	e.lockUsed = time.Now()
	e.lockBusy += e.lockUsed.Sub(e.useStart)
	if e.lockTimer == nil && e.taskLocked {
		e.lockTimer = time.AfterFunc(lockIdle, e.releaseIdleLock)
	}
}

// releaseIdleLock releases the lock of the task if it has not been used
// for [lockIdle] (see [Engine.lockTask]), in the goroutine of a timer.
func (e *Engine) releaseIdleLock() {
	e.lockMu.Lock()
	defer e.lockMu.Unlock()
	e.lockTimer = nil
	if !e.taskLocked || e.lockUses > 0 || e.taskUnlock == nil {
		return
	}
	if idle := time.Since(e.lockUsed); idle < lockIdle {
		e.lockTimer = time.AfterFunc(lockIdle-idle, e.releaseIdleLock)
		return
	}
	e.traceHold()
	e.taskUnlock()
	e.taskLocked = false
}

// unlockTask releases the lock of the task, if it is held (at its end).
func (e *Engine) unlockTask() {
	e.lockMu.Lock()
	defer e.lockMu.Unlock()
	if e.lockTimer != nil {
		e.lockTimer.Stop()
		e.lockTimer = nil
	}
	if e.taskLocked && !e.lockLost && e.taskUnlock != nil {
		e.traceHold()
		e.taskUnlock()
	}
	e.taskLocked = false
	e.lockUses = 0
}

// runTask runs the given task, within the time limit of a task.
func (e *Engine) runTask(task func()) {
	e.taskLeft = e.opts.TaskTimeout
	e.taskStart = time.Now()
	e.taskBoxes, e.taskLayouts = 0, 0
	var timedOut atomic.Bool
	timer := time.AfterFunc(e.opts.TaskTimeout, func() {
		timedOut.Store(true)
		e.vm.Interrupt(fmt.Errorf("a script ran for more than %v", e.opts.TaskTimeout))
		e.stopWasm()
	})
	e.taskTimer = timer
	defer func() { e.taskTimer = nil }()
	e.inTask = true
	func() {
		defer func() {
			if r := recover(); r != nil {
				e.logf(slog.LevelError, "script panic: %v", r)
			}
		}()
		task()
	}()
	e.reportRejections()
	e.inTask = false
	timer.Stop()
	e.vm.ClearInterrupt()
	if timedOut.Load() {
		e.timeouts++
		if e.timeouts >= maxTimeouts {
			e.logf(slog.LevelError, "the scripts of the page were stopped, as they ran for too long %d times", e.timeouts)
			go e.Close() // the page stays as it is
		}
	}
}

// maxTimeouts is the number of times that the tasks of a page can be
// interrupted for running too long (TaskTimeout) before its scripts are
// stopped, as browsers stop pages that do not respond, rather than use a
// processor for as long as the page is open.
const maxTimeouts = 3

// renderInterval is the shortest time between the renders of a page at
// the end of tasks, which renders that are needed sooner wait for (as for
// a script that changes the page in each frame of an animation, or loads
// many modules that each change it); it is longer for pages that take
// longer to render (twice the time of the last render), so that rendering
// takes at most about a third of the time.
const renderInterval = 100 * time.Millisecond

// restyleInterval is the shortest time between the restyles of a page
// (see [Options.Restyle]), which are made as often as frames are rendered,
// for the animations of scripts.
const restyleInterval = 16 * time.Millisecond

// pauseLimit stops the time limit of the task, for what is not the time of
// its scripts (as rendering), until the function that it returns is called.
func (e *Engine) pauseLimit() (resume func()) {
	if e.taskTimer == nil || !e.taskTimer.Stop() {
		return func() {}
	}
	e.taskLeft -= time.Since(e.taskStart)
	return func() {
		e.taskStart = time.Now()
		e.taskTimer.Reset(max(e.taskLeft, 0))
	}
}

// renderIfDirty renders the page if the document has changed (now, as
// for the layout of an element that a script needs). The widgets are
// shown with the given lock held, if not nil (otherwise it is held).
func (e *Engine) renderIfDirty(lock func() bool, unlock func()) {
	if !e.needsRender() || e.opts.Render == nil || e.loading {
		return
	}
	defer e.compose()() // (the page is read as its composed tree)
	start := time.Now()
	defer e.pauseLimit()()
	styled, self, children, whole, wholeWhy := e.styled, e.selfNodes, e.childNodes, e.whole, e.wholeWhy
	styled, self, children = e.netChanges(styled), e.netChanges(self), e.netChanges(children)
	e.styled, e.selfNodes, e.childNodes, e.whole, e.wholeWhy = nil, nil, nil, false, ""
	e.childEdits, e.inserted = nil, nil
	e.changedNodes = e.changedNodes[:0]
	if !e.dirty && e.restyle(styled, lock, unlock) {
		e.lastRender = time.Now()
		e.restyleCost = e.lastRender.Sub(start)
		e.traceSlow("restyle", e.restyleCost, lock == nil)
		return
	}
	// (the elements whose restyle failed, as for a change of their
	// display, are read again)
	if !whole && e.reread(self, children, styled, lock, unlock) {
		e.dirty = false
		e.lastRender = time.Now()
		e.rereadCost = e.lastRender.Sub(start)
		e.traceSlow("reread", e.rereadCost, lock == nil)
		return
	}
	if whole {
		e.tracef("reading the page whole: %s", wholeWhy)
	}
	e.dirty = false
	e.lockMu.Lock()
	locked := e.taskLocked
	e.lockMu.Unlock()
	if lock == nil && e.taskLock != nil && e.taskUnlock != nil && locked {
		// A render forced by a script (for the box of an element), in its
		// task, with the lock held: the page is read without it (as for
		// the renders after tasks), as no script runs meanwhile, so that it
		// is responsive (it was not for seconds on theguardian.com), and
		// it is locked again to show the new widgets (to the end of the
		// task), unless the page is gone.
		e.lockMu.Lock()
		if e.lockTimer != nil {
			e.lockTimer.Stop()
			e.lockTimer = nil
		}
		e.traceHold()
		e.taskUnlock()
		e.taskLocked = false
		uses := e.lockUses
		e.lockUses = 0
		e.lockMu.Unlock()
		commit := e.opts.Render()
		if !e.lockTask() {
			return
		}
		e.lockMu.Lock()
		e.lockUses = uses // (those of the calls that render it)
		e.lockMu.Unlock()
		if commit != nil {
			commit()
		}
		e.lastRender = time.Now()
		e.renderCost = e.lastRender.Sub(start)
		e.traceSlow("render", e.renderCost, true)
		return
	}
	commit := e.opts.Render()
	if commit != nil {
		if lock == nil {
			commit()
		} else if lock() {
			commit()
			unlock()
		}
	}
	e.lastRender = time.Now()
	e.renderCost = e.lastRender.Sub(start)
	e.traceSlow("render", e.renderCost, lock == nil)
}

// NavigateStack returns the call stack of the script that last navigated
// the page (see [Options.Navigate]), as [Engine.Stack] returns it.
func (e *Engine) NavigateStack() string {
	s, _ := e.navStack.Load().(string)
	return s
}

// Stack returns the call stack of the scripts that are running, at most
// the given number of frames, each on a line of its own starting with a
// tab, or "" when no script is running (as for the script that navigates
// the page, for the console).
func (e *Engine) Stack(n int) string {
	var b bytes.Buffer
	for _, f := range e.vm.CaptureCallStack(n, nil) {
		b.WriteString("\n\tat ")
		f.Write(&b)
	}
	return b.String()
}

// slowRender is how long a render (or restyle or reread) of the page takes
// for it to be traced (see [Options.Trace]).
const slowRender = 50 * time.Millisecond

// traceSlow traces the given kind of render of the page that took the
// given time, if it is slow, and whether a script forced it (to get the
// box of an element, with the lock of the page held, in its task).
func (e *Engine) traceSlow(kind string, d time.Duration, forced bool) {
	if d < slowRender {
		return
	}
	how := "after a task"
	if forced {
		how = "forced by a script, in its task"
	}
	e.tracef("%s of the page took %v (%s)", kind, d.Round(time.Millisecond), how)
}

// restyle restyles the given elements (see [Options.Restyle]), with the
// given lock held, if not nil (otherwise it is held), returning whether
// they were.
func (e *Engine) restyle(nodes []*html.Node, lock func() bool, unlock func()) bool {
	if e.opts.Restyle == nil || len(nodes) == 0 {
		return false
	}
	var commit func() bool
	prepare := func() { commit = e.opts.Restyle(nodes) }
	if lock == nil {
		if !e.withoutTaskLock(prepare) {
			return false
		}
	} else {
		prepare()
	}
	if commit == nil {
		return false
	}
	if lock == nil {
		return commit()
	}
	if !lock() {
		return false
	}
	defer unlock()
	return commit()
}

// reread reads the given changed elements again (see [Options.Reread]),
// with the given lock held, if not nil (otherwise it is held), returning
// whether they were.
func (e *Engine) reread(self, children, styled []*html.Node, lock func() bool, unlock func()) bool {
	if e.opts.Reread == nil {
		return false
	}
	if e.focusRequest != nil {
		e.tracef("reading the page whole: an element is to get the focus")
		return false // (the focus is given to the widget of the element as the page is rendered)
	}
	var commit func() bool
	prepare := func() { commit = e.opts.Reread(self, children, styled) }
	if lock == nil {
		if !e.withoutTaskLock(prepare) {
			return false
		}
	} else {
		prepare()
	}
	if commit == nil {
		return false
	}
	if lock == nil {
		return commit()
	}
	if !lock() {
		return false
	}
	defer unlock()
	return commit()
}

// needsRender returns whether the page needs to be rendered or restyled
// for the changes of the document.
func (e *Engine) needsRender() bool {
	return e.dirty || len(e.styled) > 0
}

// pendingCost returns how long the render that the changes of the
// document need (a restyle, or a render) took the last time.
func (e *Engine) pendingCost() time.Duration {
	switch {
	case !e.dirty && e.opts.Restyle != nil:
		return e.restyleCost
	case !e.whole && e.opts.Reread != nil:
		return e.rereadCost
	}
	return e.renderCost
}

// TakeFocus returns the element that a script focused since the page was
// last rendered (as the input of the jump dialog of pkg.go.dev, which it
// focuses when it opens it), if any, for its widget to get the focus, and
// forgets it. It must be called in a task (as when rendering the page).
func (e *Engine) TakeFocus() *html.Node {
	n := e.focusRequest
	e.focusRequest = nil
	return n
}

// KeyFocus returns the element edited by scripts (with contenteditable) that
// a script focused, if it still has the focus, which gets the keys that are
// typed in the page. It can be called in any goroutine.
func (e *Engine) KeyFocus() *html.Node { return e.keyFocus.Load() }

// focusKeys gives the page the focus if a script focused an editable
// element in the task that ran: at once, not when the page is next rendered,
// which can be a while later, so that no keys typed until then are lost.
func (e *Engine) focusKeys(lock func() bool, unlock func()) {
	if !e.keysRequest || e.loading {
		return
	}
	e.keysRequest = false
	if e.keyFocus.Load() == nil || (lock != nil && !lock()) {
		return
	}
	if lock != nil {
		defer unlock()
	}
	e.opts.FocusKeys()
}

// Blur takes the focus from the given element, if it has it, as when the
// user focuses something else in the app.
func (e *Engine) Blur(n *html.Node) {
	e.Post(func() {
		if e.keyFocus.Load() == n {
			e.callPrelude("blurFocused")
		}
	})
}

// expensiveRender is the time of rendering a page above which the renders
// that scripts force by getting the boxes of elements are limited (see
// [Engine.throttleLayout]).
const expensiveRender = 50 * time.Millisecond

// throttleLayout returns whether the boxes of elements that scripts get
// are those of the last render, even if the document has changed since:
// when rendering the page is expensive and it was rendered less than twice
// that time ago, so that scripts that change the document and get boxes
// on each of their timers (as those of craigslist.org, which re-read its
// large pages continually) do not spend all of the time rendering, and the
// page still gets the events of the user. (An element with no box yet is
// rendered for.)
func (e *Engine) throttleLayout() bool {
	if cost := e.pendingCost(); !(cost > expensiveRender && time.Since(e.lastRender) < 2*cost) {
		return false
	}
	// The first layouts of a page, as its scripts set it up, and those of
	// a task that gets boxes again after it changed the document, a few
	// times in a task, are as it is (as the script of edition.cnn.com that
	// hides the items of its navigation one at a time until the rest fit,
	// which hid them all, or too few, with the boxes of the last render).
	e.taskBoxes++
	if e.pageLayouts < maxPageLayouts || (e.taskBoxes > 1 && e.taskLayouts < maxTaskLayouts) {
		e.pageLayouts++
		e.taskLayouts++
		return false
	}
	return true
}

// maxPageLayouts is the number of renders for boxes of a page that
// [Engine.throttleLayout] does not limit, as its scripts set it up.
const maxPageLayouts = 32

// maxTaskLayouts is the number of renders in a task that [Engine.throttleLayout]
// allows for a task that gets boxes after it changed the document.
const maxTaskLayouts = 8

// renderSoon renders the page if the document has changed, after a task
// (without the lock of the page, which it takes to show it): now, or after
// [renderInterval] since the last render.
func (e *Engine) renderSoon(lock func() bool, unlock func()) {
	if !e.needsRender() || e.opts.Render == nil || e.loading {
		return
	}
	interval := renderInterval
	if !e.dirty && e.opts.Restyle != nil || !e.whole && e.opts.Reread != nil {
		interval = restyleInterval
	}
	wait := max(interval, 2*e.pendingCost()) - time.Since(e.lastRender)
	if wait <= 0 {
		e.renderIfDirty(lock, unlock)
		return
	}
	if e.renderTimer {
		return
	}
	e.renderTimer = true
	time.AfterFunc(wait, func() {
		e.Post(func() { e.renderTimer = false }) // renders at its end
	})
}

// reportRejections logs the promises that were rejected in the task
// without a handler, which still have none at its end, as browsers do (as
// the errors of async functions, which were not shown).
func (e *Engine) reportRejections() {
	for _, r := range e.rejected {
		v := r.promise.Result()
		msg := "undefined"
		if v != nil {
			msg = v.String()
		}
		// the stack of an error is where it was thrown
		if o, ok := v.(*goja.Object); ok {
			if st := o.Get("stack"); st != nil && !goja.IsUndefined(st) && strings.Contains(st.String(), "\tat ") {
				msg, r.stack = strings.TrimRight(st.String(), "\n"), ""
			}
		}
		e.logf(slog.LevelError, "Uncaught (in promise) %s%s", msg, r.stack)
	}
	e.rejected = e.rejected[:0]
}

// logf logs the given message to the console of the page.
// tracing returns whether the engine logs what the scripts do (see
// [Options.Trace]).
func (e *Engine) tracing() bool {
	return e.opts.Trace != nil && e.opts.Trace()
}

// tracef logs the given message at the debug level if the engine traces
// (see [Options.Trace]).
func (e *Engine) tracef(format string, args ...any) {
	if e.tracing() {
		e.logf(slog.LevelDebug, format, args...)
	}
}

func (e *Engine) logf(level slog.Level, format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	if e.opts.Log != nil {
		e.opts.Log(level, msg)
		return
	}
	slog.Log(nil, level, "script: "+msg)
}

// reportError logs the given error of a script.
func (e *Engine) reportError(err error) {
	if err == nil {
		return
	}
	if so, ok := errors.AsType[*goja.StackOverflowError](err); ok {
		e.logf(slog.LevelError, "RangeError: Maximum call stack size exceeded%s", so.String())
		return
	}
	if ex, ok := errors.AsType[*goja.Exception](err); ok {
		e.logf(slog.LevelError, "%s", ex.String())
		return
	}
	if ie, ok := errors.AsType[*goja.InterruptedError](err); ok {
		if v, ok := ie.Value().(error); ok && errors.Is(v, errClosed) {
			return
		}
		e.logf(slog.LevelError, "%s", ie.String()) // with the stack
		return
	}
	e.logf(slog.LevelError, "%v", err)
}

// run runs the given source as a script with the given name, reporting
// its errors.
// If it does not compile, it is rewritten without the features that goja
// does not support (see [lower]), or bundled as a module if it has the
// syntax of modules.
func (e *Engine) run(name, src string) {
	prog, err := e.compile(name, src)
	if err != nil {
		e.reportError(err)
		return
	}
	_, err = e.vm.RunProgram(prog)
	e.reportError(err)
}

// compile compiles the given script, rewriting it if needed (see [Engine.run]).
func (e *Engine) compile(name, src string) (*goja.Program, error) {
	if strings.Contains(src, litTemplates) {
		if lowered, err := lower(src, name); err == nil {
			src = lowered
		}
	}
	prog, err := goja.Compile(name, rewriteImports(src, name), false)
	if err == nil {
		return prog, nil
	}
	if lowered, lerr := lower(src, name); lerr == nil {
		if p, perr := goja.Compile(name, rewriteImports(lowered, name), false); perr == nil {
			return p, nil
		}
	}
	if moduleSyntax.MatchString(src) {
		if bundled, berr := e.bundleModule(src, name); berr == nil {
			if p, perr := goja.Compile(name, rewriteImports(bundled, name), false); perr == nil {
				return p, nil
			}
		}
	}
	return nil, err
}

// RunString runs the given JavaScript source in a task and returns its
// result (exported to Go) and error, waiting for it (as for tests).
func (e *Engine) RunString(src string) (any, error) {
	type result struct {
		v   any
		err error
	}
	ch := make(chan result, 1)
	e.Post(func() {
		v, err := e.vm.RunString(src)
		if err != nil {
			ch <- result{nil, err}
			return
		}
		ch <- result{v.Export(), nil}
	})
	select {
	case r := <-ch:
		return r.v, r.err
	case <-e.stopped:
		return nil, errClosed
	}
}

// Rerender renders the page again in a task, as when it is read again
// for another width of its viewport.
func (e *Engine) Rerender() {
	e.Post(func() { e.dirty, e.whole, e.wholeWhy = true, true, "the viewport changed" })
}

// Resized fires the resize event of the window in a task, as when the
// viewport has another size.
func (e *Engine) Resized() {
	e.Post(func() { e.callPrelude("resized") })
}

// Scrolled fires the scroll event of the page in a task, and checks the
// intersections of the targets of its IntersectionObservers, as when the
// user scrolls it (as the feeds of reddit.com load more as their ends are
// shown). The scrolls before the task runs have one task.
func (e *Engine) Scrolled() {
	if e.scrollPending.Swap(true) {
		return
	}
	e.Post(func() {
		e.scrollPending.Store(false)
		e.callPrelude("scrolled")
	})
}

// Eval runs the given JavaScript in a task (as for a javascript: URL).
func (e *Engine) Eval(src string) {
	e.Post(func() { e.run("javascript: URL", src) })
}

// Changed records that the document has changed (in a task), so that the
// page is rendered again at the end of the task, as for the value of a
// form control that is changed by the user.
func (e *Engine) Changed() {
	e.ChangedFor("a control was changed")
}

// ChangedFor records that the page is to be read again whole (in a task)
// for the given reason (for the verbose console), as [Engine.Changed].
func (e *Engine) ChangedFor(why string) {
	e.dirty, e.whole, e.wholeWhy = true, true, why
}

// StateChanged records that the states of the given elements that select
// them in style rules have changed (in a task), as their :hover and
// :checked, so that they are restyled at the end of the task (see
// [Options.Restyle]).
func (e *Engine) StateChanged(nodes ...*html.Node) {
	for _, n := range nodes {
		e.styleChanged(n)
	}
}

// setTimer starts a timer that fires the timer of the given id in the
// prelude after the given duration, once or repeatedly.
func (e *Engine) setTimer(ms float64, repeat bool) int {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return 0
	}
	e.timerID++
	id := e.timerID
	d := time.Duration(max(ms, 0) * float64(time.Millisecond))
	if repeat {
		d = max(d, 4*time.Millisecond) // as browsers clamp nested timers
	}
	task := func() {
		e.mu.Lock()
		_, ok := e.timers[id]
		if ok && !repeat {
			delete(e.timers, id)
		}
		e.mu.Unlock()
		if !ok {
			return // cleared
		}
		_, err := e.fire(goja.Undefined(), e.vm.ToValue(id))
		e.reportError(err)
	}
	if d == 0 && !repeat {
		// queued now, so that such timers run in the order that they are
		// set (as React's scheduler and MessageChannel need), which the
		// goroutines of timers do not keep; a stopped timer for clearTimer
		t := time.AfterFunc(time.Hour, func() {})
		t.Stop()
		e.timers[id] = t
		e.pending++
		e.queue = append(e.queue, task)
		select {
		case e.wake <- struct{}{}:
		default:
		}
		return id
	}
	var fire func()
	fire = func() {
		e.Post(task)
		if repeat {
			e.mu.Lock()
			if t, ok := e.timers[id]; ok {
				t.Reset(d)
			}
			e.mu.Unlock()
		}
	}
	e.timers[id] = time.AfterFunc(d, fire)
	return id
}

// clearTimer stops the timer of the given id.
func (e *Engine) clearTimer(id int) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if t, ok := e.timers[id]; ok {
		t.Stop()
		delete(e.timers, id)
	}
}

// callBack calls the callback of the given id in the prelude with the
// given arguments, in a task (as for the result of a network request).
func (e *Engine) callBack(id int, args ...any) {
	e.Post(func() {
		vals := []goja.Value{e.vm.ToValue(id)}
		for _, a := range args {
			vals = append(vals, e.vm.ToValue(a))
		}
		_, err := e.callback(goja.Undefined(), vals...)
		e.reportError(err)
	})
}

// withoutTaskLock runs the given function, which prepares a render without
// the lock of the page (as the elements that are read again, which can
// take as long as a second), with the lock of the task released if it
// holds it (as for a render that a script forces in its task, for the box
// of an element), and takes it again, returning false if the page is gone.
func (e *Engine) withoutTaskLock(f func()) bool {
	e.lockMu.Lock()
	held := e.taskLocked && e.taskUnlock != nil
	uses := e.lockUses
	if held {
		if e.lockTimer != nil {
			e.lockTimer.Stop()
			e.lockTimer = nil
		}
		e.traceHold()
		e.taskUnlock()
		e.taskLocked = false
		e.lockUses = 0
	}
	e.lockMu.Unlock()
	f()
	if !held {
		return true
	}
	if !e.lockTask() {
		return false
	}
	e.lockMu.Lock()
	e.lockUses = uses // (those of the calls that render it)
	e.lockMu.Unlock()
	return true
}
