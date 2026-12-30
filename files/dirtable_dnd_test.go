// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package main

import (
	"image"
	"os"
	"path/filepath"
	"testing"

	"cogentcore.org/core/base/fileinfo/mimedata"
	"cogentcore.org/core/core"
	"cogentcore.org/core/events"
	"cogentcore.org/core/icons"
	"cogentcore.org/core/styles"
	"cogentcore.org/core/styles/abilities"
	"cogentcore.org/core/styles/units"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func writeTestFile(t *testing.T, path, text string) {
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	require.NoError(t, os.WriteFile(path, []byte(text), 0o644))
}

func readTestFile(t *testing.T, path string) string {
	b, err := os.ReadFile(path)
	require.NoError(t, err)
	return string(b)
}

// TestDirTableDND tests dropping files on a directory table, as in
// [core.FilePicker], and finding the file of the row being dragged.
func TestDirTableDND(t *testing.T) {
	testSettings(t)
	dir := cleanDir(t.TempDir())
	other := cleanDir(t.TempDir())
	writeTestFile(t, filepath.Join(dir, "a.txt"), "a\n")
	writeTestFile(t, filepath.Join(other, "a.txt"), "other a\n")
	writeTestFile(t, filepath.Join(other, "b.txt"), "b\n")
	writeTestFile(t, filepath.Join(other, "d", "c.txt"), "c\n")
	writeTestFile(t, filepath.Join(other, "m.txt"), "m\n")

	b := core.NewBody()
	b.Styler(func(s *styles.Style) { s.Min.Set(units.Dp(800), units.Dp(600)) })
	dt := NewDirTable(b).SetDir(dir)
	drop := func(mod events.DropMods, paths ...string) {
		var md mimedata.Mimes
		for _, p := range paths {
			md = append(md, mimedata.NewTextData(p))
		}
		de := &events.DragDrop{DropMod: mod, Data: md}
		de.Typ = events.Drop
		dt.drop(de)
	}
	core.AssertRender(t, b, "dnd", func() {
		b.AsyncLock()
		defer b.AsyncUnlock()

		// copy a file and a directory
		drop(events.DropCopy, filepath.Join(other, "b.txt"), filepath.Join(other, "d"))
		assert.Equal(t, "b\n", readTestFile(t, filepath.Join(dir, "b.txt")))
		assert.Equal(t, "c\n", readTestFile(t, filepath.Join(dir, "d", "c.txt")))
		assert.FileExists(t, filepath.Join(other, "b.txt"))
		assert.Equal(t, []string{"d", "a.txt", "b.txt"}, names(dt))

		// move
		drop(events.DropMove, filepath.Join(other, "m.txt"))
		assert.Equal(t, "m\n", readTestFile(t, filepath.Join(dir, "m.txt")))
		assert.NoFileExists(t, filepath.Join(other, "m.txt"))

		// an existing file is not overwritten without asking
		drop(events.DropCopy, filepath.Join(other, "a.txt"))
		assert.Equal(t, "a\n", readTestFile(t, filepath.Join(dir, "a.txt")))

		// a file in the directory itself is left alone
		drop(events.DropMove, filepath.Join(dir, "a.txt"))
		assert.Equal(t, "a\n", readTestFile(t, filepath.Join(dir, "a.txt")))
	}, func() {
		b.AsyncLock()
		defer b.AsyncUnlock()
		// the file of a row being dragged is that of the widget there
		dt.table.Update()
		for _, name := range []string{"d", "b.txt"} {
			var w core.Widget
			dt.table.WidgetWalkDown(func(cw core.Widget, cwb *core.WidgetBase) bool {
				if tf, ok := cw.(*core.TextField); ok && tf.Text() == name {
					w = cw
				}
				return w == nil
			})
			require.NotNil(t, w, name)
			idx, rw := dt.rowAt(w.AsWidget().Geom.TotalBBox.Min.Add(w.AsWidget().Geom.TotalBBox.Size().Div(2)))
			require.GreaterOrEqual(t, idx, 0, name)
			assert.Equal(t, name, dt.files[idx].Name)
			assert.NotNil(t, rw)
		}
		idx, _ := dt.rowAt(dt.Geom.TotalBBox.Max.Sub(dt.Geom.TotalBBox.Size().Div(20)))
		assert.Equal(t, -1, idx, "below the rows")
	})
}

// TestDirTableDropIntoFolder tests dropping files on the row of a folder
// of a directory table, which puts them into the folder, but not a folder
// into itself.
func TestDirTableDropIntoFolder(t *testing.T) {
	testSettings(t)
	dir := cleanDir(t.TempDir())
	other := cleanDir(t.TempDir())
	writeTestFile(t, filepath.Join(dir, "d", "x.txt"), "x\n")
	writeTestFile(t, filepath.Join(dir, "a.txt"), "a\n")
	writeTestFile(t, filepath.Join(other, "b.txt"), "b\n")

	b := core.NewBody()
	b.Styler(func(s *styles.Style) { s.Min.Set(units.Dp(800), units.Dp(600)) })
	dt := NewDirTable(b).SetDir(dir)
	core.RenderImage(b, core.Locked(b, func() {
		// the center of the row of the folder
		var pt image.Point
		dt.table.WidgetWalkDown(func(cw core.Widget, cwb *core.WidgetBase) bool {
			if tf, ok := cw.(*core.TextField); ok && tf.Text() == "d" {
				bb := cwb.Geom.TotalBBox
				pt = bb.Min.Add(bb.Size().Div(2))
			}
			return pt == image.Point{}
		})
		require.NotEqual(t, image.Point{}, pt)
		drop := func(mod events.DropMods, paths ...string) {
			var md mimedata.Mimes
			for _, p := range paths {
				md = append(md, mimedata.NewTextData(p))
			}
			de := &events.DragDrop{DropMod: mod, Data: md}
			de.Typ = events.Drop
			de.Where, de.WhereLocal = pt, pt
			dt.drop(de)
		}

		drop(events.DropCopy, filepath.Join(other, "b.txt"))
		assert.Equal(t, "b\n", readTestFile(t, filepath.Join(dir, "d", "b.txt")))
		assert.NoFileExists(t, filepath.Join(dir, "b.txt"))

		drop(events.DropMove, filepath.Join(dir, "a.txt"))
		assert.Equal(t, "a\n", readTestFile(t, filepath.Join(dir, "d", "a.txt")))
		assert.NoFileExists(t, filepath.Join(dir, "a.txt"))

		drop(events.DropMove, filepath.Join(dir, "d"))
		assert.DirExists(t, filepath.Join(dir, "d"), "not into itself")
		assert.NoDirExists(t, filepath.Join(dir, "d", "d"))
	}))
}

// TestDirTableDropOntoFile tests dropping a file on the row of a file of a
// directory table, which asks whether to overwrite it, as the file tree does.
func TestDirTableDropOntoFile(t *testing.T) {
	testSettings(t)
	dir := cleanDir(t.TempDir())
	other := cleanDir(t.TempDir())
	writeTestFile(t, filepath.Join(dir, "a.txt"), "a\n")
	for _, name := range []string{"a.txt", "b.txt", "c.txt", "m.txt", "n.txt"} {
		writeTestFile(t, filepath.Join(other, name), "other "+name+"\n")
	}

	b := core.NewBody()
	b.Styler(func(s *styles.Style) { s.Min.Set(units.Dp(800), units.Dp(600)) })
	dt := NewDirTable(b).SetDir(dir)
	core.RenderImage(b, core.Locked(b, func() {
		// drop drops the files on the row of a.txt
		drop := func(mod events.DropMods, paths ...string) {
			var md mimedata.Mimes
			for _, p := range paths {
				md = append(md, mimedata.NewTextData(p))
			}
			var cell core.Widget
			dt.table.WidgetWalkDown(func(cw core.Widget, cwb *core.WidgetBase) bool {
				if tf, ok := cw.(*core.TextField); ok && tf.Text() == "a.txt" {
					cell = cw
				}
				return cell == nil
			})
			require.NotNil(t, cell)
			assert.True(t, cell.AsWidget().AbilityIs(abilities.Droppable), "files are targets")
			bb := cell.AsWidget().Geom.TotalBBox
			de := &events.DragDrop{DropMod: mod, Data: md}
			de.Typ = events.Drop
			de.Where = bb.Min.Add(bb.Size().Div(2))
			de.WhereLocal = de.Where
			dt.drop(de)
		}
		// click clicks the button of the dialog, which must have all of the given ones
		click := func(button string, others ...string) {
			sc := core.TopScene(b)
			require.NotNil(t, sc)
			require.Equal(t, "Overwrite?", sc.Body.Title)
			for _, o := range others {
				assert.NotNil(t, core.ButtonByText(sc, o), o)
			}
			bt := core.ButtonByText(sc, button)
			require.NotNil(t, bt, button)
			bt.Send(events.Click)
		}
		target := filepath.Join(dir, "a.txt")

		// another name: nothing is done before asking
		drop(events.DropCopy, filepath.Join(other, "b.txt"))
		assert.NoFileExists(t, filepath.Join(dir, "b.txt"))
		click("Copy new file", "Diff (compare)", "Overwrite target")
		assert.Equal(t, "other b.txt\n", readTestFile(t, filepath.Join(dir, "b.txt")))
		assert.Equal(t, "a\n", readTestFile(t, target))
		dt.table.Update()

		drop(events.DropCopy, filepath.Join(other, "c.txt"))
		click("Overwrite target")
		assert.Equal(t, "other c.txt\n", readTestFile(t, target))
		assert.NoFileExists(t, filepath.Join(dir, "c.txt"))

		// the same name
		drop(events.DropCopy, filepath.Join(other, "a.txt"))
		assert.Equal(t, "other c.txt\n", readTestFile(t, target))
		click("Overwrite", "Diff (compare)")
		assert.Equal(t, "other a.txt\n", readTestFile(t, target))

		// a move deletes the source only when it is done
		drop(events.DropMove, filepath.Join(other, "m.txt"))
		assert.FileExists(t, filepath.Join(other, "m.txt"))
		click("Overwrite target")
		assert.Equal(t, "other m.txt\n", readTestFile(t, target))
		assert.NoFileExists(t, filepath.Join(other, "m.txt"))

		// onto itself, and several files, which are copied into the directory
		drop(events.DropMove, target)
		drop(events.DropCopy, filepath.Join(other, "c.txt"), filepath.Join(other, "n.txt"))
		assert.Equal(t, "other m.txt\n", readTestFile(t, target))
		assert.FileExists(t, filepath.Join(dir, "c.txt"))
		assert.FileExists(t, filepath.Join(dir, "n.txt"))
	}))
}

func TestMovePath(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, filepath.Join(dir, "d", "x.txt"), "x\n")
	require.NoError(t, movePath(filepath.Join(dir, "e"), filepath.Join(dir, "d")))
	assert.Equal(t, "x\n", readTestFile(t, filepath.Join(dir, "e", "x.txt")))
	assert.NoDirExists(t, filepath.Join(dir, "d"))
}

// TestDirTableHeader tests the actions beside the path of a directory table:
// Up, which shows the parent directory and is disabled at the root, and
// and New folder.
func TestDirTableHeader(t *testing.T) {
	testSettings(t)
	dir := cleanDir(t.TempDir())
	writeTestFile(t, filepath.Join(dir, "sub", "a.txt"), "a\n")
	b := core.NewBody()
	dt := NewDirTable(b).SetDir(filepath.Join(dir, "sub"))
	core.RenderImage(b, core.Locked(b, func() {
		header := dt.ChildByName("header")
		require.NotNil(t, header)
		up := header.AsTree().ChildByName("up").(*core.Button)
		path := header.AsTree().ChildByName("path").(*core.Text)
		nf := header.AsTree().ChildByName("new-folder").(*core.FuncButton)
		assert.Equal(t, []int{0, 1, 2}, []int{up.AsTree().IndexInParent(), nf.AsTree().IndexInParent(), path.AsTree().IndexInParent()}, "Up and New folder before the path")
		assert.Equal(t, filepath.Join(dir, "sub"), path.Text)

		up.Send(events.Click)
		assert.Equal(t, dir, dt.Dir, "the parent directory")
		dt.Update()
		assert.Equal(t, dir, path.Text)

		assert.Equal(t, icons.CreateNewFolder, nf.Icon, "(NewFolder is tested in TestActions)")

		dt.SetDir(string(filepath.Separator))
		assert.True(t, up.IsDisabled(), "disabled at the root")
	}))
}
