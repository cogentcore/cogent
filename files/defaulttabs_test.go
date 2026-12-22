// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package main

import (
	"os"
	"path/filepath"
	"testing"

	"cogentcore.org/core/core"
	"github.com/stretchr/testify/assert"
)

// TestDefaultTabs tests saving the tabs as the default, and opening them
// in a new window with the StartWithDefaultTabs setting, and again.
func TestDefaultTabs(t *testing.T) {
	root := testRoot(t)
	testSettings(t)
	t.Cleanup(func() {
		Settings.StartWithDefaultTabs, Settings.DefaultTabs = false, DefaultTabs{}
	})
	docs, src := filepath.Join(root, "docs"), filepath.Join(root, "src")
	b := core.NewBody()
	fl := NewFiles(b).SetRoot(root)
	core.RenderImage(b, core.Locked(b, func() {
		fl.OpenDir(docs)
		fl.OpenDir(src)
		fl.DirTabs().SelectTabIndex(1) // docs
		fl.NewTerminal(src)
		fl.SaveDefaultTabs()
	}))
	assert.Equal(t, DefaultTabs{Dirs: []string{root, docs, src}, CurrentDir: 1, Terminals: []string{root, src}}, Settings.DefaultTabs)

	assert.True(t, Settings.StartWithDefaultTabs, "saving them turns it on")
	saved, err := os.ReadFile(Settings.File)
	assert.NoError(t, err)
	assert.Contains(t, string(saved), "StartWithDefaultTabs = true")

	b = core.NewBody()
	fl = NewFiles(b).SetRoot(docs)
	core.RenderImage(b, core.Locked(b, func() {
		assert.Equal(t, []string{root, docs, src}, dirs(fl))
		assert.Equal(t, docs, fl.CurrentDir(), "the selected tab")
		assert.Equal(t, []string{root, src}, fl.terminalDirs())
		fl.OpenDefaultTabs() // (all open already)
		assert.Equal(t, []string{root, docs, src}, dirs(fl))
		assert.Equal(t, []string{root, src}, fl.terminalDirs())
	}))

	Settings.StartWithDefaultTabs = false
	b = core.NewBody()
	fl = NewFiles(b).SetRoot(docs)
	core.RenderImage(b, core.Locked(b, func() {
		assert.Equal(t, []string{docs}, dirs(fl), "not without the setting")
		assert.Equal(t, []string{docs}, fl.terminalDirs())
	}))
}

// dirs returns the folders of the directory tabs.
func dirs(fl *Files) []string {
	var ds []string
	for _, t := range fl.DirTables() {
		ds = append(ds, t.Dir)
	}
	return ds
}
