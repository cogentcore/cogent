// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package photos

import (
	"testing"
	"time"

	"cogentcore.org/core/core"
	"cogentcore.org/core/keymap"
	"cogentcore.org/core/math32"
	"cogentcore.org/core/styles"
	"cogentcore.org/core/styles/units"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestDateIndex tests finding the first photo taken on a date, in the
// order of the photos, oldest or newest first.
func TestDateIndex(t *testing.T) {
	at := func(d, h int) *Photo {
		return &Photo{DateTaken: time.Date(2024, 5, d, h, 0, 0, 0, time.UTC)}
	}
	phs := []*Photo{at(1, 9), at(3, 8), at(3, 20), at(7, 12)} // oldest first
	date := func(d int) time.Time { return time.Date(2024, 5, d, 15, 0, 0, 0, time.Local) }
	assert.Equal(t, 1, dateIndex(phs, date(3), false), "the first that day")
	assert.Equal(t, 1, dateIndex(phs, date(2), false), "the next day with photos")
	assert.Equal(t, 0, dateIndex(phs, date(1), false))
	assert.Equal(t, 3, dateIndex(phs, date(20), false), "after all: the last")

	newest := []*Photo{phs[3], phs[2], phs[1], phs[0]}
	assert.Equal(t, 1, dateIndex(newest, date(3), true), "the last taken that day, first shown")
	assert.Equal(t, 1, dateIndex(newest, date(5), true), "the day before with photos")
	assert.Equal(t, 0, dateIndex(newest, date(20), true))
	assert.Equal(t, 3, dateIndex(newest, date(1), true))
	assert.Equal(t, 3, dateIndex(newest, time.Date(2023, 1, 1, 0, 0, 0, 0, time.UTC), true), "before all: the last")
}

// TestGoToDate tests going to the first photo taken on a date in the
// grid, in both orders, which selects it and scrolls to it.
func TestGoToDate(t *testing.T) {
	lib := smallLibrary(t, 120)
	// a photo a day, from 2020-01-01
	for i, ph := range lib.Photos(nil) {
		ph.DateTaken = time.Date(2020, 1, 1, 12, 0, 0, 0, time.UTC).AddDate(0, 0, i)
	}
	defer func(s SortOrders) { Settings.Sort = s }(Settings.Sort)
	Settings.Sort = OldestFirst
	Settings.Views = nil
	b := core.NewBody()
	a := NewApp(b)
	a.Styler(func(s *styles.Style) {
		s.Min.Set(units.Dp(1200), units.Dp(600))
		s.Max.Set(units.Dp(1200), units.Dp(600))
	})
	a.shown = allKey
	feb := time.Date(2020, 2, 10, 0, 0, 0, 0, time.Local) // the 41st day
	core.RenderImage(b, func() {
		b.AsyncLock()
		a.lib = lib
		a.grid.lib = lib
		a.refresh()
		b.AsyncUnlock()
	}, func() {
		waitFor(t, b, func() bool { return a.gridFrame().HasScroll[math32.Y] })
		b.AsyncLock()
		defer b.AsyncUnlock()
		a.goToDate(feb)
		assert.Equal(t, 40, a.grid.Current)
		assert.Equal(t, []*Photo{a.grid.Photos[40]}, a.grid.SelectedPhotos())
		assert.Equal(t, "2020-02-10", a.grid.CurrentPhoto().DateTaken.Format(time.DateOnly))
		assert.Less(t, a.gridFrame().Geom.Scroll.Y, float32(0), "scrolled to it")
		Settings.Sort = NewestFirst
		a.main.SetPhotos(nil)
		a.refresh()
	}, func() {
		b.AsyncLock()
		defer b.AsyncUnlock()
		require.Len(t, a.grid.Photos, 120)
		a.goToDate(feb)
		assert.Equal(t, 119-40, a.grid.Current)
		assert.Equal(t, "2020-02-10", a.grid.CurrentPhoto().DateTaken.Format(time.DateOnly))
	})
}

// TestGoToDateKey tests that the Go to button has the shortcut of Jump.
func TestGoToDateKey(t *testing.T) {
	a := &App{}
	assert.Equal(t, keymap.Jump.Chord(), actionButton(core.NewScene(), a.GoToDate, "").Shortcut)
}
