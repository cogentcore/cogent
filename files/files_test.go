// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package main

import (
	"fmt"
	"image"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"cogentcore.org/core/base/fileinfo/apps"
	"cogentcore.org/core/base/imagex"
	"cogentcore.org/core/core"
	"cogentcore.org/core/events"
	"cogentcore.org/core/math32"
	"cogentcore.org/core/styles"
	"cogentcore.org/core/styles/units"
	"cogentcore.org/core/types"
	"github.com/mitchellh/go-homedir"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func init() {
	// In tests, the types of package main have its import path instead of
	// main, under which typegen registers them, so they are added under it.
	pkg := reflect.TypeFor[Files]().PkgPath()
	for name, typ := range types.Types {
		if strings.HasPrefix(name, "main.") {
			types.Types[pkg+strings.TrimPrefix(name, "main")] = typ
		}
	}
}

// testSettings makes the tests use a settings file of their own,
// and the default settings, with the given favorite paths.
func testSettings(t *testing.T, favs ...string) {
	imagex.UpdateTestImagesFor(t) // the images are for viewing the layout
	file := Settings.File
	sysFile, sys := core.SystemSettings.File, core.SystemSettings.FavPaths
	t.Cleanup(func() {
		Settings.File = file
		core.SystemSettings.File, core.SystemSettings.FavPaths = sysFile, sys
	})
	// the layouts of the splits saved by other tests (in the temporary
	// data directory of the offscreen app)
	os.Remove(filepath.Join(core.TheApp.AppDataDir(), "splits.json"))
	Settings.File = filepath.Join(t.TempDir(), "settings.toml")
	core.SystemSettings.File = filepath.Join(t.TempDir(), "system.toml") // the favorites are saved there
	if core.AppearanceSettings.Zoom == 0 {
		core.NewBody() // loads the settings, which happens once, before setting them here
	}
	core.SystemSettings.FavPaths = core.SystemSettings.FavPaths[:0:0]
	for _, f := range favs {
		addFavorite(filepath.Base(f), f)
	}
}

// testRoot makes a directory with files and directories for the tests.
func testRoot(t *testing.T) string {
	root := cleanDir(t.TempDir()) // as in the file tree
	for _, d := range []string{"docs", "src", ".hidden"} {
		require.NoError(t, os.Mkdir(filepath.Join(root, d), 0750))
	}
	for _, f := range []string{"b.txt", "a.go", ".dotfile", "docs/readme.md"} {
		require.NoError(t, os.WriteFile(filepath.Join(root, f), []byte(f+"\n"), 0644))
	}
	return root
}

// names returns the names of the files of the given table,
// in the order of its rows.
func names(dt *DirTable) []string {
	var nms []string
	for row := range dt.files {
		nms = append(nms, dt.files[dt.table.SliceIndex(row)].Name)
	}
	return nms
}

// selectRow selects only the file in the given row of the given table.
func selectRow(dt *DirTable, row int) {
	dt.table.ResetSelection()
	dt.table.SelectIndex(dt.table.SliceIndex(row))
}

// TestFiles tests the layout of the panels, the directory tabs, opened by
// double-clicking a directory in the file tree, and the navigation in them.
func TestFiles(t *testing.T) {
	root := testRoot(t)
	testSettings(t, filepath.Join(root, "docs"))
	b := core.NewBody()
	b.Styler(func(s *styles.Style) { s.Min.Set(units.Dp(1200), units.Dp(700)) })
	fl := NewFiles(b).SetRoot(root)
	core.AssertRender(t, b, "wide", func() {
		b.AsyncLock()
		defer b.AsyncUnlock()
		assert.Equal(t, 3, fl.Splits().NumChildren())
		require.Equal(t, 1, fl.DirTabs().NumTabs())
		dt := fl.CurrentDirTable()
		assert.Equal(t, root, dt.Dir)
		assert.Equal(t, root, dirPathText(dt))
		assert.Equal(t, []string{"docs", "src", "a.go", "b.txt"}, names(dt))
		_, terminal := fl.Tabs().TabAtIndex(1)
		assert.Equal(t, filepath.Base(root), terminal.Text, "labeled with its directory")

		// double-clicking docs in the file tree opens it in a new tab
		var docs *FileNode
		fl.Tree.WidgetWalkDown(func(cw core.Widget, cwb *core.WidgetBase) bool {
			if fn, ok := cw.(*FileNode); ok && fn.Name == "docs" {
				docs = fn
			}
			return docs == nil
		})
		require.NotNil(t, docs)
		docs.Parts.Send(events.DoubleClick)
		require.Equal(t, 2, fl.DirTabs().NumTabs())
		dt = fl.CurrentDirTable()
		assert.Equal(t, filepath.Join(root, "docs"), dt.Dir)
		assert.Equal(t, []string{"readme.md"}, names(dt))
		_, tab := fl.DirTabs().TabAtIndex(1)
		assert.Equal(t, "docs", tab.Text)

		// and again selects its tab
		fl.DirTabs().SelectTabIndex(0)
		docs.Parts.Send(events.DoubleClick)
		assert.Equal(t, 2, fl.DirTabs().NumTabs())
		assert.Equal(t, dt, fl.CurrentDirTable())

		// opening a directory in the table shows it in the same tab
		fl.DirUp()
		assert.Equal(t, root, dt.Dir)
		assert.Equal(t, filepath.Base(root), tab.Text)
		selectRow(dt, 1) // src
		dt.openSelected()
		assert.Equal(t, filepath.Join(root, "src"), dt.Dir)
		assert.Equal(t, "src", tab.Text)
		assert.Equal(t, dt.Dir, dirPathText(dt))

		// back in docs, for the image
		fl.DirUp()
		selectRow(dt, 0) // docs
		dt.openSelected()
	})

	b = core.NewBody()
	b.Styler(func(s *styles.Style) { s.Min.Set(units.Dp(1000), units.Dp(700)) })
	fl = NewFiles(b).SetRoot(root)
	core.AssertRender(t, b, "compact", func() {
		b.AsyncLock()
		defer b.AsyncUnlock()
		fl.SplitsSetView("Compact")
	})
}

// TestFavoritesScrollTop tests that choosing a favorite shows its files
// from the top of the file tree, which was scrolled down.
func TestFavoritesScrollTop(t *testing.T) {
	root := testRoot(t)
	docs := filepath.Join(root, "docs")
	for i := range 60 {
		for _, dir := range []string{root, docs} {
			require.NoError(t, os.WriteFile(filepath.Join(dir, fmt.Sprintf("f%02d.txt", i)), nil, 0644))
		}
	}
	testSettings(t, root, docs)
	b := core.NewBody()
	b.Styler(func(s *styles.Style) { s.Min.Set(units.Dp(1000), units.Dp(500)) })
	fl := NewFiles(b).SetRoot(root)
	frame := func() *core.Frame { return fl.Tree.Parent.(*core.Frame) }
	core.RenderImage(b, func() {
		// the files of the tree can be added after the first render
		eventually(t, b, "the tree has all of its files", func() bool { return frame().HasScroll[math32.Y] })
		b.AsyncLock()
		defer b.AsyncUnlock()
		require.True(t, frame().ScrollDimToContentEnd(math32.Y), "scrolls")
		require.Less(t, frame().Geom.Scroll.Y, float32(0))
		fl.Favorites().SelectIndexEvent(1, events.SelectOne)
		assert.Equal(t, docs, fl.Root)
	}, func() {
		b.AsyncLock()
		defer b.AsyncUnlock()
		assert.True(t, frame().HasScroll[math32.Y], "docs has many files too")
		assert.Equal(t, float32(0), frame().Geom.Scroll.Y)
	})
}

// TestFavorites tests that selecting a favorite path makes it the root
// of the file tree.
func TestFavorites(t *testing.T) {
	root := testRoot(t)
	docs := filepath.Join(root, "docs")
	testSettings(t, root, docs)
	b := core.NewBody()
	b.Styler(func(s *styles.Style) { s.Min.Set(units.Dp(1200), units.Dp(700)) })
	fl := NewFiles(b).SetRoot(root)
	core.AssertRender(t, b, "favorites", func() {
		b.AsyncLock()
		defer b.AsyncUnlock()
		fv := fl.Favorites()
		require.NotNil(t, fv)
		assert.Equal(t, 2, fv.SliceSize)
		fv.SelectIndexEvent(1, events.SelectOne)
		assert.Equal(t, docs, fl.Root)
		assert.Equal(t, docs, string(fl.Tree.Filepath))

		// adding a favorite, once, with ~ for the home directory
		src := filepath.Join(root, "src")
		fl.AddFavorite(src)
		fl.AddFavorite(src)
		home, err := homedir.Dir()
		require.NoError(t, err)
		fl.AddFavorite(filepath.Join(home, "projects"))
		var paths []string
		for _, fav := range core.SystemSettings.FavPaths {
			paths = append(paths, fav.Path)
		}
		assert.Equal(t, []string{root, docs, src, "~/projects"}, paths)
		assert.Equal(t, 4, fv.SliceSize)

		// the context menu edits them, in a window that says they are shared,
		// and opens a terminal in the one right-clicked, which a right click
		// selects without changing the root
		fv.ListGrid.HandleEvent(events.NewMouse(events.MouseDown, events.Right, image.Point{}, 0))
		fv.SelectIndexEvent(0, events.SelectOne)
		assert.Equal(t, docs, fl.Root, "not changed by a right click")
		items := menuItems(func(m *core.Scene, pos image.Point) {
			for _, menu := range fv.ContextMenus {
				menu(m, pos)
			}
		})
		assert.Equal(t, []string{"View", "Terminal here", "Edit", "Edit favorites"}, items)

		// View shows the files of the favorite in a new directory tab, or
		// selects the one that shows them
		view := func(idx int) {
			t.Helper()
			fv.ResetSelection()
			fv.SelectIndex(idx)
			vm := core.NewScene()
			for _, menu := range fv.ContextMenus {
				menu(vm, image.Point{})
			}
			vm.Child(0).(*core.Button).Send(events.Click)
		}
		ntabs := fl.DirTabs().NumTabs()
		view(1)
		assert.Equal(t, ntabs+1, fl.DirTabs().NumTabs())
		assert.Equal(t, docs, fl.CurrentDirTable().Dir)
		view(0)
		assert.Equal(t, ntabs+1, fl.DirTabs().NumTabs(), "shown already")
		assert.Equal(t, root, fl.CurrentDirTable().Dir)
		fv.ResetSelection()
		fv.SelectIndex(0)

		// Edit edits a copy of the favorite, which is set and saved on OK
		ed := core.NewBody()
		apply := fl.makeFavoriteEditor(ed, 0)
		require.NotNil(t, apply)
		fav := reflect.ValueOf(ed.Child(0).(*core.Form).Struct).Elem()
		fav.FieldByName("Name").SetString("renamed")
		assert.NotEqual(t, "renamed", core.SystemSettings.FavPaths[0].Name, "a copy (Cancel)")
		apply()
		assert.Equal(t, "renamed", core.SystemSettings.FavPaths[0].Name)
		assert.Nil(t, fl.makeFavoriteEditor(core.NewBody(), 9), "no such favorite")
		fv.HandleEvent(events.NewMouse(events.ContextMenu, events.Right, image.Point{}, 0))
		fv.SelectIndexEvent(1, events.SelectOne)
		fv.SelectIndexEvent(0, events.SelectOne)
		assert.Equal(t, root, fl.Root, "changed by a selection after the menu")
		fl.SetRoot(docs)
		d := core.NewBody()
		fl.makeFavoritesEditor(d)
		require.Equal(t, 2, d.NumChildren())
		assert.Contains(t, d.Child(0).(*core.Text).Text, "shared by all Cogent Core apps")
		assert.Equal(t, &core.SystemSettings.FavPaths, d.Child(1).(*core.Table).Slice)
	})
	saved, err := os.ReadFile(core.SystemSettings.File)
	require.NoError(t, err)
	assert.Contains(t, string(saved), "~/projects")

	d := core.NewBody("Favorite paths")
	d.Styler(func(s *styles.Style) { s.Min.Set(units.Dp(600), units.Dp(400)) })
	fl.makeFavoritesEditor(d)
	core.AssertRender(t, d, "favorites-editor")
}

// TestSplitsSettings tests that the layout of the splits is saved when
// it is changed, and restored in a new window.
func TestSplitsSettings(t *testing.T) {
	root := testRoot(t)
	testSettings(t)
	b := core.NewBody()
	fl := NewFiles(b).SetRoot(root)
	core.AssertRender(t, b, "splits-moved", func() {
		b.AsyncLock()
		defer b.AsyncUnlock()
		assert.Equal(t, "Wide", fl.Splits().LayoutName(), "the default")
		fl.SplitsSetView("Compact")
		fl.LeftSplits().ToggleHandle(0) // collapses the favorites
	})

	// restored in a new window
	b = core.NewBody()
	fl = NewFiles(b).SetRoot(root)
	b.AddTopBar(func(bar *core.Frame) {
		core.NewToolbar(bar).Maker(fl.MakeToolbar)
	})
	core.AssertRender(t, b, "splits-restored", func() {
		b.AsyncLock()
		defer b.AsyncUnlock()
		assert.Equal(t, "Compact", fl.Splits().LayoutName())
		assert.Equal(t, "Compact", fl.splitsChooser.CurrentItem.Value, "the toolbar")
		assert.InDeltaSlice(t, []float32{.2, .6, .4}, fl.Splits().Splits(), .01)
		assert.InDeltaSlice(t, []float32{1, 0}, fl.LeftSplits().Splits(), .01)
	})
}

// menuItems returns the texts of the buttons of the given context menu.
func menuItems(menu func(m *core.Scene, pos image.Point)) []string {
	m := core.NewScene()
	menu(m, image.Point{})
	var items []string
	for _, c := range m.Children {
		if bt, ok := c.(*core.Button); ok {
			items = append(items, bt.Text)
		}
	}
	return items
}

// TestContextMenus tests that the directory items of the context menus,
// Terminal here, Add to favorites, Make zip and Make tar.gz, are only for directories.
func TestContextMenus(t *testing.T) {
	root := testRoot(t)
	testSettings(t)
	b := core.NewBody()
	fl := NewFiles(b).SetRoot(root)
	core.AssertRender(t, b, "menus", func() {
		b.AsyncLock()
		defer b.AsyncUnlock()
		dt := fl.CurrentDirTable()
		dirItems := []string{"Terminal here", "Add to favorites", "Make zip", "Make tar.gz"}

		dt.table.ResetSelection() // this directory
		assert.Subset(t, menuItems(dt.contextMenu), dirItems)
		selectRow(dt, 0) // docs
		assert.Subset(t, menuItems(dt.contextMenu), dirItems)
		selectRow(dt, 2) // a.go
		for _, it := range dirItems {
			assert.NotContains(t, menuItems(dt.contextMenu), it)
		}

		nodes := map[string]*FileNode{}
		fl.Tree.WidgetWalkDown(func(cw core.Widget, cwb *core.WidgetBase) bool {
			if fn, ok := cw.(*FileNode); ok {
				nodes[fn.Name] = fn
			}
			return true
		})
		require.Contains(t, nodes, "docs")
		require.Contains(t, nodes, "a.go")
		var docsMenu, fileMenu []string
		for _, menu := range nodes["docs"].ContextMenus {
			docsMenu = append(docsMenu, menuItems(menu)...)
		}
		for _, menu := range nodes["a.go"].ContextMenus {
			fileMenu = append(fileMenu, menuItems(menu)...)
		}
		assert.Subset(t, docsMenu, append([]string{"View"}, dirItems...))
		for _, it := range append([]string{"View"}, dirItems...) {
			assert.NotContains(t, fileMenu, it)
		}

		// the root of the file tree is a directory node too
		var rootMenu []string
		for _, menu := range fl.Tree.ContextMenus {
			rootMenu = append(rootMenu, menuItems(menu)...)
		}
		assert.Subset(t, rootMenu, append([]string{"View"}, dirItems...))
		fl.DirTabs().DeleteTabIndex(0)
		require.Equal(t, 0, fl.DirTabs().NumTabs())
		fl.Tree.Parts.Send(events.DoubleClick)
		require.Equal(t, 1, fl.DirTabs().NumTabs())
		assert.Equal(t, root, fl.CurrentDir())

		// Open with, for files, when the system has apps for them
		// (see core.TestOpenWith for the items themselves)
		file := filepath.Join(root, "b.txt")
		as, _ := apps.For(file)
		openItems := []string{"Open with", "Change default app"}
		selectRow(dt, 3) // b.txt
		tableMenu := menuItems(dt.contextMenu)
		nodes["b.txt"].SelectEvent(events.SelectOne) // (as the context menu does)
		var nodeMenu []string
		for _, menu := range nodes["b.txt"].ContextMenus {
			nodeMenu = append(nodeMenu, menuItems(menu)...)
		}
		if len(as) > 0 {
			assert.Subset(t, tableMenu, openItems)
			assert.Subset(t, nodeMenu, openItems)
		}
		for _, it := range openItems {
			assert.NotContains(t, docsMenu, it)
		}

		// View shows the files of the directory, as double-clicking does
		m := core.NewScene()
		for _, menu := range nodes["docs"].ContextMenus {
			menu(m, image.Point{})
		}
		for _, c := range m.Children {
			if bt, ok := c.(*core.Button); ok && bt.Text == "View" {
				bt.Send(events.Click)
			}
		}
		assert.Equal(t, filepath.Join(root, "docs"), fl.CurrentDir())
	})
}

// dirPathText returns the text of the path of the directory table.
func dirPathText(dt *DirTable) string {
	return dt.ChildByName("header").AsTree().ChildByName("path").(*core.Text).Text
}
