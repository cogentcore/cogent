// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package photos

import (
	"time"

	"cogentcore.org/core/core"
	"cogentcore.org/core/events"
)

// GoToDate asks for a date, and goes to the first photo shown taken on
// it, in the order of the photos (see [App.goToDate]).
func (a *App) GoToDate() { //types:add
	if a.grid == nil || len(a.grid.Photos) == 0 {
		return
	}
	date := time.Now()
	if ph := a.grid.CurrentPhoto(); ph != nil {
		date = ph.DateTaken
	}
	d := core.NewBody("Go to date")
	core.NewText(d).SetType(core.TextSupporting).SetText("Go to the first photo taken on the date, or the next one after it, in the order of the photos:")
	ti := core.NewTimeInput(d).SetTime(date)
	ti.DisplayTime = false
	d.AddBottomBar(func(bar *core.Frame) {
		d.AddCancel(bar)
		d.AddOK(bar).SetText("Go to").OnClick(func(e events.Event) {
			if !ti.Time.IsZero() {
				a.goToDate(ti.Time)
			}
		})
	})
	d.RunDialog(a)
}

// goToDate selects the first photo shown taken on the given date, in the
// order of the photos, scrolling to it (see [dateIndex]).
func (a *App) goToDate(date time.Time) {
	g := a.grid
	if g == nil || len(g.Photos) == 0 {
		return
	}
	idx := dateIndex(g.Photos, date, Settings.Sort == NewestFirst)
	g.SelectIndex(idx)
	g.scrollToCenter(idx)
	g.SetFocus()
}

// dateIndex returns the index of the first of the given photos, in their
// order, newest first or not, taken on the date of the given time: the
// last one taken that day, newest first. If none were taken then, it is
// the first after it in the order (the first taken after it, oldest first,
// or before it, newest first), or the last photo if there are none.
func dateIndex(phs []*Photo, date time.Time, newest bool) int {
	target := day(date)
	for i, ph := range phs {
		d := day(ph.DateTaken)
		if (!newest && !d.Before(target)) || (newest && !d.After(target)) {
			return i
		}
	}
	return len(phs) - 1
}
