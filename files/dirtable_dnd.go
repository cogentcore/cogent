// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package main

import (
	"image"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"cogentcore.org/core/base/errors"
	"cogentcore.org/core/base/fileinfo/mimedata"
	"cogentcore.org/core/base/fsx"
	"cogentcore.org/core/base/translate"
	"cogentcore.org/core/core"
	"cogentcore.org/core/events"
	"cogentcore.org/core/filetree"
	"cogentcore.org/core/styles"
	"cogentcore.org/core/styles/abilities"
	"cogentcore.org/core/styles/states"
	"cogentcore.org/core/tree"
)

// handleDND sets up drag-and-drop for the table of files, as in
// [core.FilePicker]: files can be dragged out of it, to other widgets,
// windows and apps, and dropped files are copied (or moved) into the
// directory, or into the folder or onto the file of the row they are
// dropped on, which is highlighted while they are dragged over it.
func (dt *DirTable) handleDND(w *core.Table) {
	w.On(events.DragStart, func(e events.Event) {
		dt.dragStart(e)
	})
	w.On(events.DragEnter, func(e events.Event) {
		w.SetState(true, states.DragHovered)
		w.NeedsRender()
		e.SetHandled()
	})
	w.On(events.DragLeave, func(e events.Event) {
		w.SetState(false, states.DragHovered)
		w.SetDropIndex(-1)
		w.NeedsRender()
		e.SetHandled()
	})
	w.On(events.Drop, func(e events.Event) {
		dt.drop(e)
	})

	// the cells of the rows are the targets of drops into or onto their files
	w.TableStyler = func(cw core.Widget, s *styles.Style, row, col int) {
		s.SetAbilities(row >= 0 && row < len(dt.files), abilities.Droppable)
	}
	tree.AddChildInit(w, "grid", func(g *core.ListGrid) {
		g.SetOnChildAdded(func(n tree.Node) {
			cw, ok := n.(core.Widget)
			if !ok {
				return
			}
			cw.AsWidget().On(events.DragEnter, func(e events.Event) {
				e.SetHandled()
				if idx, _ := dt.rowAt(e.Pos()); idx >= 0 {
					w.SetDropIndex(idx)
				}
			})
			cw.AsWidget().On(events.DragLeave, func(e events.Event) {
				e.SetHandled()
				w.SetDropIndex(-1) // (before the enter of another cell)
			})
			cw.AsWidget().On(events.Drop, func(e events.Event) {
				dt.drop(e)
			})
		})
	})
}

// dirAt returns the path of the folder of the file at the given index,
// or "" if it is not a folder.
func (dt *DirTable) dirAt(idx int) string {
	if idx < 0 || idx >= len(dt.files) || !dt.files[idx].IsDir() {
		return ""
	}
	return dt.files[idx].Path
}

// rowAt returns the index of the file in the row of the table at the given
// position, and a widget of the row, or -1 if there is no row there.
func (dt *DirTable) rowAt(pos image.Point) (int, core.Widget) {
	w := dt.table
	nw, _ := w.RowWidgetNs()
	for i, c := range w.ListGrid.Children {
		cw := c.(core.Widget)
		if !pos.In(cw.AsWidget().Geom.TotalBBox) {
			continue
		}
		row := i/nw + w.StartSliceRow
		if row >= len(dt.files) {
			return -1, nil
		}
		return w.SliceIndex(row), cw
	}
	return -1, nil
}

// dragStart starts dragging the selected files, if the file under the
// mouse is one of them, or else the file under the mouse, selecting it.
func (dt *DirTable) dragStart(e events.Event) {
	idx, rw := dt.rowAt(e.Pos())
	if idx < 0 {
		return
	}
	if !slices.Contains(dt.table.SelectedIndexes(), idx) {
		dt.table.SelectIndexEvent(idx, events.SelectOne)
	}
	var paths []string
	md := mimedata.Mimes{}
	for _, fi := range dt.SelectedFiles() {
		paths = append(paths, fi.Path)
		md = append(md, mimedata.NewTextData(fi.Path))
	}
	if len(paths) == 0 {
		return
	}
	dt.Scene.Events.DragStart(rw, md, e)
	dt.Scene.Events.SetDragFiles(paths...)
	e.SetHandled()
}

// drop copies the files dropped on the table into the directory, or into
// the folder of the row they are dropped on, or moves them for
// [events.DropMove], first asking whether to overwrite any existing files
// of the same names. A folder is not put into itself. For a single file
// dropped on the row of a file, [filetree.OverwriteFileDialog] asks what to do.
func (dt *DirTable) drop(e events.Event) {
	de := e.(*events.DragDrop)
	e.SetHandled()
	dt.table.SetState(false, states.DragHovered)
	dt.table.SetDropIndex(-1)
	dir, target := dt.Dir, ""
	if idx, _ := dt.rowAt(de.Pos()); dt.dirAt(idx) != "" {
		dir = dt.dirAt(idx)
	} else if idx >= 0 {
		target = dt.files[idx].Path
	}
	paths := slices.DeleteFunc(core.DroppedFiles(de), func(p string) bool {
		return dir == p || strings.HasPrefix(dir, p+string(filepath.Separator))
	})
	transfer := fsx.CopyPath
	if de.DropMod == events.DropMove {
		transfer = movePath
	}
	onFile := target != "" && len(paths) == 1
	if onFile {
		folder, _ := fsx.DirExists(paths[0])
		onFile = !folder
	}
	if onFile {
		src := paths[0]
		if src == target { // dropped onto itself
			return
		}
		filetree.OverwriteFileDialog(dt, target, src, func(dst string) {
			err := transfer(dst, src)
			dt.Update()
			core.ErrorSnackbar(dt, err, "Error copying file")
		})
		return
	}
	var existing []string
	for _, p := range paths {
		tp := filepath.Join(dir, filepath.Base(p))
		if tp != p && fsx.Exists(tp) {
			existing = append(existing, filepath.Base(p))
		}
	}
	drop := func() {
		var errs []error
		for _, p := range paths {
			tp := filepath.Join(dir, filepath.Base(p))
			if tp == p {
				continue
			}
			errs = append(errs, transfer(tp, p))
		}
		dt.Update()
		core.ErrorSnackbar(dt, errors.Join(errs...), "Error copying file")
	}
	if len(existing) == 0 {
		drop()
		return
	}
	d := core.NewBody("Overwrite?")
	core.NewText(d).SetType(core.TextSupporting).SetText(translate.Sprintf("Overwrite existing file(s) in %s: %s?", dir, strings.Join(existing, ", ")))
	d.AddBottomBar(func(bar *core.Frame) {
		d.AddCancel(bar)
		d.AddOK(bar).SetText("Overwrite").OnClick(func(e events.Event) {
			drop()
		})
	})
	d.RunDialog(dt)
}

// movePath moves the file or directory at src to dst, overwriting an
// existing file. If it can't be renamed, for example on another drive,
// it is copied, and then deleted if the copy succeeds.
func movePath(dst, src string) error {
	if os.Rename(src, dst) == nil {
		return nil
	}
	if err := fsx.CopyPath(dst, src); err != nil {
		return err
	}
	return os.RemoveAll(src)
}
