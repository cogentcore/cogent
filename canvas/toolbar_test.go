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
			assert.Equal(t, []string{"a.svg", "Clear recent paths", "Edit recent paths"}, texts(cv.recentMenu))
			for _, txt := range []string{"Open", "Save", "Settings"} {
				assert.Nil(t, core.ButtonByText(b.Scene, txt), txt)
			}
		})()
	})
}

// TestSVGExtension tests that the file pickers for opening and saving a
// drawing are for .svg files, which adds the extension to a new name.
func TestSVGExtension(t *testing.T) {
	defer core.TrackWindows()()
	t.Chdir(t.TempDir())
	b, cv := newCanvas()
	pick := func(open func()) (fp *core.FilePicker) {
		open()
		for start := time.Now(); fp == nil && time.Since(start) < 5*time.Second; time.Sleep(20 * time.Millisecond) {
			for _, w := range core.AllRenderWindows { // it has its own window
				if sc := w.MainScene(); sc != nil && sc.Body != nil && sc.Body != b {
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
			"Open":    menuItem("Open"),
			"Save as": menuItem("Save as"),
			"Save":    core.Locked(b, func() { cv.SaveDrawing() }), // has no filename yet
		} {
			fp := pick(open)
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
		}
	})
}
