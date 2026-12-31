// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package main

import (
	"image"
	"path/filepath"
	"reflect"
	"strings"

	"cogentcore.org/core/base/errors"
	"cogentcore.org/core/base/translate"
	"cogentcore.org/core/core"
	"cogentcore.org/core/cursors"
	"cogentcore.org/core/events"
	"cogentcore.org/core/icons"
	"cogentcore.org/core/styles"
	"cogentcore.org/core/tree"
	"github.com/mitchellh/go-homedir"
)

// initFavorites configures the table of the favorite paths, which are those
// of [core.FilePicker]: selecting one makes it the Root of the file tree.
func (fl *Files) initFavorites(w *core.Table) {
	w.SetReadOnly(true)
	w.ResetSelection()
	w.SetSlice(&core.SystemSettings.FavPaths)
	w.Styler(func(s *styles.Style) {
		s.Cursor = cursors.Pointer
		s.Grow.Set(1, 1)
	})
	// a right click selects the row of its context menu, which must not
	// change the Root
	contextClick := false
	tree.AddChildInit(w, "grid", func(g *core.ListGrid) {
		g.On(events.MouseDown, func(e events.Event) {
			contextClick = e.MouseButton() == events.Right
		})
	})
	w.On(events.ContextMenu, func(e events.Event) {
		contextClick = false
	})
	w.OnSelect(func(e events.Event) {
		if contextClick {
			return
		}
		if path := favoriteAt(w.SelectedIndex()); path != "" {
			fl.SetRoot(path)
		}
	})
	w.Updater(func() {
		w.ResetSelection() // so that the same one can be selected again
	})
	// (instead of the View of the table, which shows the fields of the
	// favorite: here, View shows its files, and Edit edits it)
	w.ContextMenus = nil
	w.AddContextMenu(func(m *core.Scene, pos image.Point) {
		idx := w.SelectedIndex()
		if path := favoriteAt(idx); path != "" {
			core.NewButton(m).SetText("View").SetIcon(icons.Visibility).
				SetTooltip(translate.Sprintf("Show the files of %s in a directory tab", path)).
				OnClick(func(e events.Event) {
					fl.OpenDir(path)
				})
			core.NewButton(m).SetText("Terminal here").SetIcon(icons.Terminal).
				SetTooltip(translate.Sprintf("Open a new terminal in %s", path)).
				OnClick(func(e events.Event) {
					fl.NewTerminal(path)
				})
			core.NewSeparator(m)
			core.NewButton(m).SetText("Edit").SetIcon(icons.Edit).
				SetTooltip("Edit the name, icon and path of this favorite").
				OnClick(func(e events.Event) {
					fl.editFavorite(idx)
				})
		}
		core.NewButton(m).SetText("Edit favorites").SetIcon(icons.Edit).
			SetTooltip("Edit the favorite paths, which are shared by all Cogent Core apps").
			OnClick(func(e events.Event) {
				fl.EditFavorites()
			})
	})
}

// favoriteAt returns the expanded path of the favorite path at the given
// index, or "" if there is none.
func favoriteAt(idx int) string {
	fav := core.SystemSettings.FavPaths
	if idx < 0 || idx >= len(fav) {
		return ""
	}
	return errors.Log1(homedir.Expand(fav[idx].Path))
}

// editFavorite edits the favorite path at the given index in a dialog,
// saving it on OK.
func (fl *Files) editFavorite(idx int) {
	d := core.NewBody("Favorite path")
	apply := fl.makeFavoriteEditor(d, idx)
	if apply == nil {
		return
	}
	d.AddBottomBar(func(bar *core.Frame) {
		d.AddCancel(bar)
		d.AddOK(bar).OnClick(func(e events.Event) {
			apply()
		})
	})
	d.RunDialog(fl)
}

// makeFavoriteEditor makes the form of a copy of the favorite path at the
// given index in the given body, so that Cancel leaves it as it was, and
// returns the function that sets and saves it, or nil if there is no such
// favorite path.
func (fl *Files) makeFavoriteEditor(d *core.Body, idx int) func() {
	favs := reflect.ValueOf(&core.SystemSettings.FavPaths).Elem()
	if idx < 0 || idx >= favs.Len() {
		return nil
	}
	fav := reflect.New(favs.Type().Elem())
	fav.Elem().Set(favs.Index(idx))
	core.NewForm(d).SetStruct(fav.Interface())
	return func() {
		if idx < favs.Len() { // (unless removed meanwhile)
			favs.Index(idx).Set(fav.Elem())
			fl.saveFavorites()
		}
	}
}

// EditFavorites edits the favorite paths in a window,
// saving them when it is closed.
func (fl *Files) EditFavorites() { //types:add
	d := core.NewBody("Favorite paths")
	fl.makeFavoritesEditor(d)
	d.RunWindowDialog(fl)
}

// makeFavoritesEditor makes the editor of the favorite paths in the given
// body, which saves them when it is closed (see [Files.saveFavorites]).
func (fl *Files) makeFavoritesEditor(d *core.Body) {
	core.NewText(d).SetType(core.TextSupporting).
		SetText("The favorite paths are shared by all Cogent Core apps: they are in the Core system settings.")
	core.NewTable(d).SetSlice(&core.SystemSettings.FavPaths)
	d.OnClose(func(e events.Event) {
		fl.saveFavorites()
	})
}

// saveFavorites saves the favorite paths in the [core.SystemSettings],
// and updates the table of them.
func (fl *Files) saveFavorites() {
	core.ErrorSnackbar(fl, core.SaveSettings(core.SystemSettings), "Error saving settings")
	if fv := fl.Favorites(); fv != nil {
		fv.Update()
	}
}

// AddFavorite adds the given directory to the favorite paths, saving them,
// with ~ for the home directory, as [core.FilePicker] does, unless it is
// one of them already.
func (fl *Files) AddFavorite(dir string) {
	path := dir
	if hd, err := homedir.Dir(); err == nil && strings.HasPrefix(dir, hd+string(filepath.Separator)) {
		path = filepath.Join("~", strings.TrimPrefix(dir, hd+string(filepath.Separator)))
	}
	for _, fav := range core.SystemSettings.FavPaths {
		if fav.Path == path {
			core.MessageSnackbar(fl, translate.Sprintf("%s is already a favorite", path))
			return
		}
	}
	addFavorite(filepath.Base(dir), path)
	fl.saveFavorites()
}

// addFavorite appends a favorite path with the given name and path to the
// [core.SystemSettings], whose type of item is not exported.
func addFavorite(name, path string) {
	favs := reflect.ValueOf(&core.SystemSettings.FavPaths).Elem()
	item := reflect.New(favs.Type().Elem()).Elem()
	item.FieldByName("Icon").SetString(string(icons.Folder))
	item.FieldByName("Name").SetString(name)
	item.FieldByName("Path").SetString(path)
	favs.Set(reflect.Append(favs, item))
}
