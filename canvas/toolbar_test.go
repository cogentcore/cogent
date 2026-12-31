// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package canvas

import (
	"image"
	"path/filepath"
	"testing"
	"time"

	"cogentcore.org/core/core"
	"cogentcore.org/core/events"
	"cogentcore.org/core/keymap"
	"cogentcore.org/core/tree"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestFileMenu tests that the toolbar starts with the File menu, which has
// the recent drawings first and the settings last.
func TestFileMenu(t *testing.T) {
	rp := RecentPaths
	defer func() { RecentPaths = rp }()
	RecentPaths = core.FilePaths{"a.svg"}

	texts := func(menu func(m *core.Scene, pos image.Point)) []string {
		m := core.NewScene()
		menu(m, image.Point{})
		var txts []string
		for _, c := range m.Children {
			if bt := core.AsButton(c); bt != nil {
				txts = append(txts, bt.Text)
			}
		}
		return txts
	}
	b, cv := newCanvas()
	core.RenderImage(b, func() {
		core.Locked(b, func() {
			bt := core.ButtonByText(b.Scene, "File")
			require.NotNil(t, bt)
			assert.Equal(t, 0, bt.IndexInParent(), "at the start")
			assert.Equal(t, []string{"Open recent", "Open", "New", "Save", "Save as", "Export", "Size", "Settings"}, texts(bt.Menu))
			m := core.NewScene()
			bt.Menu(m, image.Point{})
			for txt, kf := range map[string]keymap.Functions{"Open": keymap.Open, "New": keymap.New, "Save": keymap.Save, "Save as": keymap.SaveAs} {
				assert.Equal(t, kf.Chord(), core.ButtonByText(m, txt).Shortcut, txt)
			}
			assert.Equal(t, []string{"a.svg", "Clear recent paths", "Edit recent paths"}, texts(cv.recentMenu))
			for txt, kf := range map[string]keymap.Functions{"Undo": keymap.Undo, "Redo": keymap.Redo} {
				tip, _ := core.ButtonByText(b.Scene, txt).WidgetTooltip(image.Point{})
				assert.Contains(t, tip, kf.Chord().Label(), "in the tooltip")
			}
			for _, txt := range []string{"Open", "Save", "Settings"} {
				assert.Nil(t, core.ButtonByText(b.Scene, txt), txt)
			}
		})()
	})
}

// pressKeys presses the keys of the given function in the window of the body.
func pressKeys(t *testing.T, b *core.Body, kf keymap.Functions) {
	t.Helper()
	r, code, mods, err := kf.Chord().PlatformChord().Decode()
	require.NoError(t, err)
	sysEvents(b).KeyChord(r, code, mods)
}

// TestFileKeys tests that the keys of the items of the File menu work without
// opening it, with the focus on the drawing.
func TestFileKeys(t *testing.T) {
	runCanvas(t, "shapes.svg", func(cv *Canvas) {
		cv.SVG.SetFocus()
		cv.EditState.Changed = true
		require.True(t, cv.EditState.Changed)
	}, unlocked(func(b *core.Body, cv *Canvas) {
		pressKeys(t, b, keymap.Save)
		assert.Eventually(t, func() (saved bool) {
			core.Locked(b, func() { saved = !cv.EditState.Changed })()
			return
		}, 5*time.Second, 20*time.Millisecond, "saved")
	}))
}

// TestSVGExtension tests that the file pickers for opening and saving a
// drawing are for .svg files, which adds the extension to a new name.
func TestSVGExtension(t *testing.T) {
	defer core.TrackWindows()()
	t.Chdir(t.TempDir())
	b, cv := newCanvas()
	// the file picker has its own window, found by its title: the list of the
	// windows can not be used here, as it changes when one opens or closes
	pick := func(title string, open func()) (fp *core.FilePicker) {
		open()
		for start := time.Now(); fp == nil && time.Since(start) < 5*time.Second; time.Sleep(20 * time.Millisecond) {
			if w := core.AllRenderWindows.FindName(title); w != nil {
				if sc := w.MainScene(); sc != nil && sc.Body != nil {
					core.Locked(sc, func() { fp = tree.ChildByType[*core.FilePicker](sc.Body) })()
				}
			}
		}
		require.NotNil(t, fp)
		return fp
	}
	field := func(fp *core.FilePicker, name string) *core.TextField {
		var tf *core.TextField
		fp.WalkDown(func(n tree.Node) bool {
			if x, ok := n.(*core.TextField); ok && x.Name == name {
				tf = x
			}
			return tree.Continue
		})
		require.NotNil(t, tf, name)
		return tf
	}
	menuItem := func(text string) func() {
		return func() {
			core.Locked(b, func() { core.ButtonByText(b.Scene, "File").Send(events.Click) })()
			var bt *core.Button
			for start := time.Now(); bt == nil && time.Since(start) < 5*time.Second; time.Sleep(20 * time.Millisecond) {
				core.Locked(b, func() {
					if top := core.TopScene(b); top != b.Scene {
						bt = core.ButtonByText(top, text)
					}
				})()
			}
			require.NotNil(t, bt, text)
			core.Locked(b, func() { bt.Send(events.Click) })()
		}
	}
	core.RenderImage(b, func() {
		for name, open := range map[string]func(){
			"Open":         menuItem("Open"),
			"Save as":      menuItem("Save as"),
			"Save as keys": func() { pressKeys(t, b, keymap.SaveAs) },
			"Save":         core.Locked(b, func() { cv.SaveDrawing() }), // has no filename yet
		} {
			title := "Save file"
			if name == "Open" {
				title = "Select file"
			}
			fp := pick(title, open)
			core.Locked(fp, func() {
				assert.Equal(t, ".svg", field(fp, "extension").Text(), name)
				if name != "Open" {
					sf := field(fp, "file")
					sf.SetText("new")
					sf.SendChange()
					assert.Equal(t, "new.svg", filepath.Base(fp.SelectedFile()), name)
				}
				fp.Scene.Body.Close()
			})()
			require.Eventually(t, func() bool { return core.AllRenderWindows.FindName(title) == nil }, 5*time.Second, 10*time.Millisecond, "closed")
		}
	})
}
