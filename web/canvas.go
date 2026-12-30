// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package web

import (
	"image"
	"sync"
	"time"

	"cogentcore.org/core/core"
	"cogentcore.org/core/htmlcore/htmlengine"
	"cogentcore.org/core/tree"
	"golang.org/x/net/html"
)

// The canvas elements of a page are boxes ([htmlengine.CanvasBox]) that
// show the images of what its scripts draw on them, which the engine of the
// scripts gives after the tasks that draw (see [script.Options.Canvas]).

// pageCanvases are the canvases of the document of a page with scripts.
type pageCanvases struct {
	mu       sync.Mutex
	canvases map[*html.Node]*pageCanvas
}

// pageCanvas is a canvas element with its last image, to show also in new
// boxes of it (as when the page is read again), and its current box.
type pageCanvas struct {
	frame *image.RGBA
	box   *htmlengine.CanvasBox

	// covered is whether the box was covered when it was last checked, at
	// checked, in which case it is not rendered (see [pageVideo.show]).
	covered bool
	checked time.Time
}

// get returns the canvas of the given element, with the lock held.
func (pc *pageCanvases) get(n *html.Node) *pageCanvas {
	c := pc.canvases[n]
	if c == nil {
		if pc.canvases == nil {
			pc.canvases = map[*html.Node]*pageCanvas{}
		}
		c = &pageCanvas{}
		pc.canvases[n] = c
	}
	return c
}

// attachCanvases shows the images of the canvases of the page in their
// boxes in the given content (with the lock of the page held).
func (pg *Page) attachCanvases(content *core.Frame) {
	if pg.scripts == nil {
		return
	}
	pc := &pg.scripts.canvases
	content.WidgetWalkDown(func(cw core.Widget, cwb *core.WidgetBase) bool {
		if _, ok := cw.(*Page); ok { // (whose canvases are its own)
			return tree.Break
		}
		box, ok := cw.(*htmlengine.CanvasBox)
		if !ok {
			return tree.Continue
		}
		if n := htmlengine.NodeOf(box); n != nil {
			pc.mu.Lock()
			c := pc.get(n)
			changed := c.box != box
			c.box, c.checked = box, time.Time{}
			frame := c.frame
			pc.mu.Unlock()
			if changed && frame != nil {
				box.SetFrame(frame)
			}
		}
		return tree.Break
	})
}

// showCanvas shows the given image of the canvas element, in the goroutine
// of the scripts, without the lock of the page.
func (ps *pageScripts) showCanvas(n *html.Node, frame *image.RGBA) {
	pc := &ps.canvases
	pc.mu.Lock()
	c := pc.get(n)
	c.frame = frame
	has := c.box != nil
	pc.mu.Unlock()
	if !has || !ps.pg.AsyncLockIfShown() {
		return // (shown once it has a box)
	}
	defer ps.pg.AsyncUnlock()
	pc.mu.Lock()
	box := c.box // (which can have changed meanwhile)
	check := time.Since(c.checked) >= 250*time.Millisecond
	pc.mu.Unlock()
	if box.This == nil || box.Scene == nil { // (deleted, as it is not in the page)
		return
	}
	box.SetFrame(frame)
	if check {
		covered := box.IsInvisible()
		pc.mu.Lock()
		c.covered, c.checked = covered, time.Now()
		pc.mu.Unlock()
	}
	if !c.covered && box.Image != nil {
		box.Image.NeedsRender() // (the box is rendered as a whole, see [pageVideo.show])
	}
}

// loadedImage returns the image at the given URL if the page has loaded
// it, for the canvases of its scripts, or nil.
func (ps *pageScripts) loadedImage(url string) image.Image {
	if ps.base.ImageCache == nil {
		return nil
	}
	return ps.base.ImageCache.Get(url)
}
