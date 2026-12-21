// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package main

import (
	"path/filepath"

	"cogentcore.org/core/core"
)

func init() {
	core.TheApp.SetName("Cogent Files")
	Settings.File = filepath.Join(core.TheApp.AppDataDir(), "settings.toml") // makes the directory
	core.AddAppSettings(Settings)
}

// Settings are the settings of Cogent Files.
var Settings = &SettingsData{
	Name: "Files",
}

// SettingsData is the data type of the [Settings].
type SettingsData struct { //types:add
	core.SettingsBase

	// ShowHidden shows the hidden files, whose names start with a dot.
	ShowHidden bool

	// Terminal is the command to run in terminals, with its arguments,
	// such as goal; the default is the user's shell.
	Terminal string

	// StartWithDefaultTabs opens the default tabs, saved with Save tabs
	// as default, in new windows, instead of the root folder and one
	// terminal.
	StartWithDefaultTabs bool

	// DefaultTabs are the tabs saved with Save tabs as default.
	DefaultTabs DefaultTabs `display:"-"`
}

// Apply applies the settings to the open [Files].
func (se *SettingsData) Apply() {
	for _, fl := range openFiles {
		if fl.Tree != nil && fl.Root != "" {
			fl.Tree.OpenPath(fl.Root) // for ShowHidden
		}
		for _, dt := range fl.DirTables() {
			dt.Update()
		}
	}
}
