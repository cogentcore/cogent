// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package canvas

import (
	"image"
	"testing"

	"cogentcore.org/core/core"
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
