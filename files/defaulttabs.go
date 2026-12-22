// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package main

import (
	"slices"

	"cogentcore.org/core/core"
	"cogentcore.org/core/text/terminal"
)

// DefaultTabs are the tabs of a window saved as the default with
// [Files.SaveDefaultTabs]: the folders of the directory tabs and the
// working directories of the terminals, which [Files.OpenDefaultTabs]
// opens, as new windows do with the StartWithDefaultTabs setting.
type DefaultTabs struct {

	// Dirs are the folders of the directory tabs, in order.
	Dirs []string

	// CurrentDir is the index of the selected directory tab.
	CurrentDir int

	// Terminals are the working directories of the terminals, in order.
	Terminals []string
}

// terminalDirs returns the working directories of the terminals in the
// command tabs, in order.
func (fl *Files) terminalDirs() []string {
	ts := fl.Tabs()
	if ts == nil {
		return nil
	}
	var dirs []string
	for i := range ts.NumTabs() {
		fr, _ := ts.TabAtIndex(i)
		if fr == nil || !fr.HasChildren() {
			continue
		}
		if tm, ok := fr.Child(0).(*terminal.Terminal); ok {
			if td := getTerminalDir(tm); td != nil {
				dirs = append(dirs, td.dir)
			}
		}
	}
	return dirs
}

// SaveDefaultTabs saves the current directory tabs and terminals as the
// default tabs, which Open default tabs opens, and new windows from now on,
// as it turns on the StartWithDefaultTabs setting.
func (fl *Files) SaveDefaultTabs() { //types:add
	var dt DefaultTabs
	for _, t := range fl.DirTables() {
		dt.Dirs = append(dt.Dirs, t.Dir)
	}
	if ts := fl.DirTabs(); ts != nil {
		_, dt.CurrentDir = ts.CurrentTab()
	}
	dt.Terminals = fl.terminalDirs()
	Settings.DefaultTabs = dt
	Settings.StartWithDefaultTabs = true
	core.ErrorSnackbar(fl, core.SaveSettings(Settings), "Error saving settings")
	core.MessageSnackbar(fl, "Saved the tabs as the default, for new windows")
}

// OpenDefaultTabs opens the default tabs saved with Save tabs as default:
// the directory tabs and the terminals that are not open already.
func (fl *Files) OpenDefaultTabs() { //types:add
	fl.openDefaultTabs(false)
}

// openDefaultTabs opens the default tabs, and returns whether there are
// any. At startup, the first terminal is the default terminal.
func (fl *Files) openDefaultTabs(startup bool) bool {
	dt := Settings.DefaultTabs
	if len(dt.Dirs) == 0 && len(dt.Terminals) == 0 {
		return false
	}
	for _, d := range dt.Dirs {
		fl.OpenDir(d)
	}
	open := fl.terminalDirs()
	for i, d := range dt.Terminals {
		switch {
		case startup && i == 0:
			fl.recycleTerminal(TerminalTabName, d)
		case slices.Contains(open, d):
			open = slices.Delete(open, slices.Index(open, d), slices.Index(open, d)+1)
		default:
			fl.NewTerminal(d)
		}
	}
	if ts := fl.DirTabs(); ts != nil && dt.CurrentDir >= 0 && dt.CurrentDir < len(dt.Dirs) {
		for i, t := range fl.DirTables() {
			if t.Dir == dt.Dirs[dt.CurrentDir] {
				ts.SelectTabIndex(i)
				break
			}
		}
	}
	return true
}
