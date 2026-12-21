// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package main

import (
	"slices"

	"cogentcore.org/core/core"
	"cogentcore.org/core/events"
)

// splitsSaveName is the [core.Splits.SaveName] of the splits of the panels,
// and treeSplitsSaveName of the splits of the file tree and the favorites.
const (
	splitsSaveName     = "files"
	treeSplitsSaveName = "files-tree"
)

// StandardSplits are the named layouts of the panels: the file tree, the
// directory tabs, and the command tabs, which are under the directory
// tabs in the Compact layout, suitable for smaller displays. The layout
// is saved for each screen, and the user can save other named layouts
// with the context menu of the handles (see [core.Splits.SaveName]).
var StandardSplits = []core.SplitsLayout{
	{Name: "Wide", Tiles: []core.SplitsTiles{core.TileSpan, core.TileSpan, core.TileSpan}, Splits: []float32{.15, .55, .3}},
	{Name: "Compact", Tiles: []core.SplitsTiles{core.TileSpan, core.TileSplit}, Splits: []float32{.2, .6, .4}},
	{Name: "Files", Tiles: []core.SplitsTiles{core.TileSpan, core.TileSpan, core.TileSpan}, Splits: []float32{.2, .8, 0}},
}

// treeSplits are the default proportions of the file tree and the favorites.
var treeSplits = []float32{.75, .25}

// SplitName is the name of one of the named layouts of the panels
// (see [StandardSplits]).
type SplitName string

// Widget makes a chooser of the named layouts.
func (sn SplitName) Widget() core.Value {
	return core.NewChooser().SetStrings(splitNames()...)
}

// splitNames returns the names of the named layouts of the panels,
// including those that the user saved.
func splitNames() []string {
	sv := &core.Splits{SaveName: splitsSaveName, Layouts: StandardSplits}
	var names []string
	for _, l := range sv.AllLayouts() {
		names = append(names, l.Name)
	}
	return names
}

// configSplits configures the splits of the panels for the named
// layouts, which are saved for each screen.
func (fl *Files) configSplits(sv *core.Splits) {
	sv.SaveName = splitsSaveName
	sv.Layouts = slices.Clone(StandardSplits)
	sv.SetLayout(StandardSplits[0]) // until the one saved for the screen is restored
	sv.OnChange(func(e events.Event) {
		fl.updateSplitsChooser()
	})
}

// configTreeSplits configures the splits of the file tree and the
// favorites, which are saved for each screen.
func (fl *Files) configTreeSplits(left *core.Splits) {
	left.SaveName = treeSplitsSaveName
	left.SetSplits(treeSplits...)
}

// SplitsSetView sets the layout of the panels to the named layout with
// the given name.
func (fl *Files) SplitsSetView(split SplitName) { //types:add
	if sv := fl.Splits(); sv != nil {
		sv.ApplyLayout(string(split))
	}
}

// callSplitsSetView prompts for the layout of the panels to set,
// starting with the current one.
func (fl *Files) callSplitsSetView() {
	sv := fl.Splits()
	if sv == nil {
		return
	}
	fb := core.NewSoloFuncButton(fl).SetFunc(fl.SplitsSetView)
	fb.Args[0].SetValue(SplitName(sv.LayoutName()))
	fb.CallFunc()
}

// updateSplitsChooser updates the chooser of the layout of the panels
// in the toolbar for the current layout.
func (fl *Files) updateSplitsChooser() {
	ch := fl.splitsChooser
	if ch == nil || fl.Splits() == nil {
		return
	}
	ch.SetStrings(splitNames()...)
	ch.SetCurrentValue(fl.Splits().LayoutName())
	ch.Update()
}
