// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package photos

import (
	"image"
	"testing"
	"time"

	"cogentcore.org/core/core"
	"cogentcore.org/core/events"
	"cogentcore.org/core/events/key"
	"cogentcore.org/core/styles"
	"cogentcore.org/core/styles/units"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestTagTabs tests viewing tags in tabs of their own: View in new tab
// opens one, clicking a tag goes to its tab, or to the first tab, where
// it is shown, the actions act on the tab shown, a Command+click opens a
// tab, and closing one goes back to the first.
func TestTagTabs(t *testing.T) {
	lib := smallLibrary(t, 12)
	phs := lib.Photos(nil)
	require.NoError(t, lib.AddTag("2020/First", phs[:4]...))
	require.NoError(t, lib.AddTag("2020/Second", phs[4:10]...))
	require.NoError(t, lib.Trash(phs[11]))
	Settings.Views = nil
	b := core.NewBody()
	a := NewApp(b)
	a.Styler(func(s *styles.Style) {
		s.Min.Set(units.Dp(1200), units.Dp(600))
		s.Max.Set(units.Dp(1200), units.Dp(600))
	})
	a.shown = allKey
	first, second := tagKey("2020/First"), tagKey("2020/Second")
	tabIndex := func() int {
		_, i := a.tabs.CurrentTab()
		return i
	}
	core.RenderImage(b, func() {
		b.AsyncLock()
		a.lib = lib
		a.grid.lib = lib
		a.refresh()
		b.AsyncUnlock()
	}, func() {
		b.AsyncLock()
		a.showTag(first)
		a.ViewInNewTab(second)
		b.AsyncUnlock()
	}, func() {
		b.AsyncLock()
		defer b.AsyncUnlock()
		require.Len(t, a.tagTabs, 1)
		tt := a.tagTabs[0]
		assert.Equal(t, 1, tabIndex(), "the new tab selected")
		assert.Equal(t, tt.grid, a.grid, "its grid is the one of the actions")
		assert.Len(t, tt.grid.Photos, 6)
		assert.Equal(t, second, a.shownKey())
		assert.Equal(t, first, a.shown, "the first tab still shows its tag")
		assert.Len(t, a.main.Photos, 4)

		a.showTag(first) // a click on the tag of the first tab
		assert.Equal(t, 0, tabIndex())
		a.showTag(second) // a click on the tag of the new tab
		assert.Equal(t, 1, tabIndex(), "its tab, not shown in the first")
		assert.Equal(t, first, a.shown)
		a.showTag(allKey) // another tag: in the first tab
		assert.Equal(t, 0, tabIndex())
		assert.Equal(t, allKey, a.shown)
		a.ViewInNewTab(second) // again: its tab
		assert.Len(t, a.tagTabs, 1)
		assert.Equal(t, 1, tabIndex())
	}, func() {
		b.AsyncLock()
		defer b.AsyncUnlock()
		tt := a.tagTabs[0]
		tt.grid.SelectIndex(0)
		a.grid = tt.grid
		a.Untag() // of the tag of the tab shown
		assert.Len(t, tt.grid.Photos, 5)
		assert.Len(t, lib.Photos(func(ph *Photo) bool { return ph.HasTag("2020/Second") }), 5)
		a.SearchPhotos("nothing matches this")
		assert.Empty(t, tt.grid.Photos, "the search applies to the tabs too")
		a.SearchPhotos("")
		assert.Len(t, tt.grid.Photos, 5)
	}, func() {
		// a Command+click on Trash opens its tab
		b.AsyncLock()
		var trash *core.Button
		a.fixed.WidgetWalkDown(func(cw core.Widget, cwb *core.WidgetBase) bool {
			if bt, ok := cw.(*core.Button); ok && bt.Name == trashKey {
				trash = bt
			}
			return true
		})
		require.NotNil(t, trash)
		pt := trash.Geom.ContentBBox.Min.Add(image.Pt(5, 5))
		b.AsyncUnlock()
		var cmd key.Modifiers
		cmd.SetFlag(true, key.Meta)
		ev := a.grid.SystemEvents()
		ev.MouseButton(events.MouseDown, events.Left, pt, cmd)
		ev.MouseButton(events.MouseUp, events.Left, pt, cmd)
		waitFor(t, b, func() bool { return len(a.tagTabs) == 2 })
		b.AsyncLock()
		defer b.AsyncUnlock()
		require.Len(t, a.tagTabs, 2)
		assert.Equal(t, trashKey, a.shownKey())
		assert.Len(t, a.grid.Photos, 1)
		assert.Equal(t, allKey, a.shown, "the first tab unchanged")

		// closing it goes back to the first tab
		a.tabs.DeleteTabIndex(2)
		assert.Len(t, a.tagTabs, 1)
		assert.NotEqual(t, a.tagTabs[0].grid, nil)
	}, func() {
		time.Sleep(100 * time.Millisecond)
		b.AsyncLock()
		assert.NotEqual(t, trashKey, a.shownKey())
		// a Command+click on a tag in the tree opens its tab
		var pt image.Point
		for i, r := range *a.tags.Slice.(*[]*tagRow) {
			if r.Key == first {
				nw, _ := a.tags.RowWidgetNs()
				cell := a.tags.ListGrid.Child(i * nw).(core.Widget).AsWidget()
				pt = cell.Geom.ContentBBox.Min.Add(image.Pt(20, 5))
			}
		}
		require.NotEqual(t, image.Point{}, pt)
		b.AsyncUnlock()
		var cmd key.Modifiers
		cmd.SetFlag(true, key.Meta)
		ev := a.grid.SystemEvents()
		ev.MouseButton(events.MouseDown, events.Left, pt, cmd)
		ev.MouseButton(events.MouseUp, events.Left, pt, cmd)
		waitFor(t, b, func() bool { return len(a.tagTabs) == 2 })
		b.AsyncLock()
		defer b.AsyncUnlock()
		require.Len(t, a.tagTabs, 2)
		assert.Equal(t, first, a.shownKey())
		assert.Len(t, a.grid.Photos, 4)
		assert.Equal(t, allKey, a.shown, "the first tab unchanged")
	})
}
