// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package photos

import (
	"slices"

	"cogentcore.org/core/core"
	"cogentcore.org/core/events"
	"cogentcore.org/core/icons"
)

// A tag (or All, Trash, Originals, or a group) can be viewed in a tab of
// its own, in addition to the first tab, as in a browser, with View in new
// tab in its context menu, or a Command+click on it, for going back and
// forth between tags. Clicking a tag goes to its tab, if it has one, and
// otherwise shows it in the first tab. The search applies to all of them.

// tagTab is a tab of the photos of a tag.
type tagTab struct {
	app *App

	// key is the key of the tag (see [tagRow.Key]).
	key string

	grid *Grid
	tab  *core.Tab
}

// update shows the photos of the tag, as after they change.
func (tt *tagTab) update() {
	setGridPhotos(tt.grid, tt.app.photosOf(tt.key))
	tt.grid.NeedsLayout()
	tt.tab.SetText(keyName(tt.key))
}

// ViewInNewTab shows the photos of the tag (or All, Trash, Originals, or a
// group) with the given key in a new tab, or goes to its tab if it has one.
func (a *App) ViewInNewTab(key string) {
	if a.lib == nil {
		return
	}
	if tt := a.tagTabOf(key); tt != nil {
		a.selectTab(tt.tab)
		return
	}
	fr, tab := a.tabs.NewTab(keyName(key))
	tab.SetIcon(icons.Tab)
	tt := &tagTab{app: a, key: key, tab: tab}
	tt.grid = a.newGridIn(fr)
	a.dropFiles(tt.grid, func() string { return tagOfKey(key) })
	fr.OnShow(func(e events.Event) { a.tabShown(key) })
	tt.grid.onDestroy = func() { // the tab is closed
		a.tagTabs = slices.DeleteFunc(a.tagTabs, func(o *tagTab) bool { return o == tt })
		if a.grid == tt.grid {
			a.grid = a.main
		}
	}
	a.tagTabs = append(a.tagTabs, tt)
	tt.update()
	a.tabs.Update()
	a.selectTab(tab)
}

// tagTabOf returns the tab of the tag with the given key, or nil.
func (a *App) tagTabOf(key string) *tagTab {
	for _, tt := range a.tagTabs {
		if tt.key == key {
			return tt
		}
	}
	return nil
}

// selectTab selects the given tab, if it is not selected.
func (a *App) selectTab(tab *core.Tab) {
	if a.tabs == nil || tab == nil {
		return
	}
	if _, cur := a.tabs.CurrentTab(); cur >= 0 {
		if _, t := a.tabs.TabAtIndex(cur); t == tab {
			return
		}
	}
	for i := range a.tabs.NumTabs() {
		if _, t := a.tabs.TabAtIndex(i); t == tab {
			a.tabs.SelectTabIndex(i)
			return
		}
	}
}

// tabShown is called when the tab of the tag with the given key is shown:
// it selects the tag in the tree of tags, and marks it in All and Trash.
func (a *App) tabShown(key string) {
	a.selectTagRow(key)
	if a.fixed != nil {
		a.fixed.Update()
	}
}

// shownKey returns the key of the tag of the tab shown, or "" for another
// tab, as of photos nearby. It is by the tab selected, which is selected
// before its grid is the current one (see [App.newGridIn]).
func (a *App) shownKey() string {
	if a.tabs == nil {
		return a.shown
	}
	_, cur := a.tabs.CurrentTab()
	if cur < 0 {
		return a.shown
	}
	_, tab := a.tabs.TabAtIndex(cur)
	if tab == a.mainTab {
		return a.shown
	}
	for _, tt := range a.tagTabs {
		if tt.tab == tab {
			return tt.key
		}
	}
	return ""
}

// tagOfKey returns the tag of the given key, or "" for All and the others,
// for the tag of photos dropped on its tab.
func tagOfKey(key string) string {
	if len(key) > 4 && key[:4] == "tag:" {
		return key[4:]
	}
	return ""
}

// commandHeld returns whether the Command key (Control on other platforms)
// is held, as for a Command+click.
func (a *App) commandHeld() bool {
	rw := a.Scene.RenderWindow()
	if rw == nil || rw.SystemWindow == nil {
		return false
	}
	return events.SelectModeBits(rw.SystemWindow.Events().Last.Mods) == events.ExtendOne
}
