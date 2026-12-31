// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package web

import (
	"time"

	"cogentcore.org/core/core"
	"cogentcore.org/core/events"
	"cogentcore.org/core/styles/abilities"
	"golang.org/x/net/html"
)

// The scrolling and the context menus of a page with scripts, which the
// scripts can do themselves, by preventing the default of the wheel and
// contextmenu events (as maps, and the apps drawn on a canvas).

const (
	// wheelGap is the time without scrolling after which it is a new gesture.
	wheelGap = 250 * time.Millisecond

	// wheelWait is how long the start of a gesture waits for the scripts to
	// prevent it, so that a page whose scripts are busy still scrolls.
	wheelWait = 100 * time.Millisecond
)

// pageWheel is the state of the current gesture of scrolling in a page, all
// of which either scrolls the page or not, depending on whether the scripts
// prevent its first event, as in browsers.
type pageWheel struct {

	// event is the last event handled, which each box under the mouse gets.
	event events.Event

	// last is the time of the last event, and gesture the number of the
	// gesture.
	last    time.Time
	gesture int

	// waiting is whether the scripts have not handled the first event yet,
	// with the events since then in held.
	waiting bool
	held    *events.MouseScroll

	// prevented is whether the scripts prevented the default.
	prevented bool
}

// handleInput sets up the given widget of the page for its events that the
// scripts can prevent the default of, before the widget handles them.
func (ps *pageScripts) handleInput(w core.Widget) {
	wb := w.AsWidget()
	if core.AsFrame(w) != nil {
		wb.OnFirst(events.Scroll, ps.wheelAt)
	}
	wb.OnFirst(events.ContextMenu, func(ev events.Event) { ps.contextMenuAt(w, ev) })
}

// wheelAt dispatches the given scroll event to the scripts, and scrolls the
// boxes under the mouse unless they prevent it. If no listener can prevent
// it, the boxes just scroll as they do otherwise.
func (ps *pageScripts) wheelAt(ev events.Event) {
	se, ok := ev.(*events.MouseScroll)
	pw := &ps.wheel
	if !ok || pw.event == ev || ps.engine == nil || ps.engine.Closed() {
		return
	}
	pw.event = ev
	n, framed := ps.nodeAt(ev.WindowPos())
	if framed || n == nil {
		return
	}
	blocks := ps.engine.WheelBlocks() || hasAttrAbove(n, "onwheel")
	start := time.Since(pw.last) > wheelGap
	pw.last = time.Now()
	var after func(prevented bool)
	if start {
		ps.releaseWheel()
		pw.gesture++
		pw.prevented = false
		pw.waiting = blocks
		if blocks {
			gesture := pw.gesture
			decide := func(prevented bool) {
				ps.onPage(func() {
					if pw.gesture != gesture {
						return
					}
					if prevented {
						pw.prevented, pw.waiting, pw.held = true, false, nil
					} else {
						ps.releaseWheel()
					}
				})
			}
			after = decide
			time.AfterFunc(wheelWait, func() { decide(false) })
		}
	}
	dp := ps.pg.pxDots()
	if dp <= 0 {
		dp = 1
	}
	ps.engine.Wheel(n, ps.pointerProps(ev), se.Delta.DivScalar(dp), after)
	if !blocks {
		return
	}
	ev.SetHandled()
	switch {
	case pw.waiting:
		held := se.Clone().(*events.MouseScroll)
		if pw.held != nil {
			held.Delta = held.Delta.Add(pw.held.Delta)
		}
		pw.held = held
	case !pw.prevented:
		ps.scrollBoxes(se)
	}
}

// releaseWheel scrolls by the events that were held, if any, as the scripts
// did not prevent them (in time).
func (ps *pageScripts) releaseWheel() {
	held := ps.wheel.held
	ps.wheel.waiting, ps.wheel.held = false, nil
	if held != nil {
		ps.scrollBoxes(held)
	}
}

// scrollBoxes sends the given scroll event to the widget at its position
// and those that it is in, until one scrolls, as the app does.
func (ps *pageScripts) scrollBoxes(se *events.MouseScroll) {
	if ps.pg.Scene == nil {
		return
	}
	ev := se.Clone()
	ps.wheel.event = ev // (not dispatched again)
	for w := ps.pg.Scene.WidgetAt(ev.WindowPos()); w != nil && !ev.IsHandled(); {
		wb := w.AsWidget()
		parent, _ := wb.Parent.(core.Widget)
		if wb.AbilityIs(abilities.ScrollableUnattended) {
			wb.HandleEvent(ev)
		}
		w = parent
	}
}

// contextMenuAt dispatches the contextmenu event for the given one of the
// given widget to the scripts, if any listens to it, and shows the context
// menu of the widget unless they prevent it (as they show their own).
func (ps *pageScripts) contextMenuAt(w core.Widget, ev events.Event) {
	if ps.engine == nil || ps.engine.Closed() || !ev.HasPos() {
		return
	}
	n, framed := ps.nodeAt(ev.WindowPos())
	if framed || n == nil || !ps.engine.HasContextMenus() && !hasAttrAbove(n, "oncontextmenu") {
		return
	}
	ev.SetHandled()
	menu := ev.Clone()
	ps.engine.Dispatch(n, "contextmenu", ps.pointerProps(ev), func(prevented bool) {
		if prevented {
			return
		}
		ps.onPage(func() {
			if w.AsTree().This != nil {
				w.ShowContextMenu(menu)
			}
		})
	})
}

// hasAttrAbove returns whether the given element or one that it is in has
// the given attribute.
func hasAttrAbove(n *html.Node, key string) bool {
	for ; n != nil; n = n.Parent {
		for _, a := range n.Attr {
			if a.Key == key {
				return true
			}
		}
	}
	return false
}

// buttonProps returns the button of an event of the mouse as the scripts get
// it, and its bit in the buttons that are pressed.
func buttonProps(b events.Buttons) (button, mask int) {
	switch b {
	case events.Middle:
		return 1, 4
	case events.Right:
		return 2, 2
	}
	return 0, 1
}
