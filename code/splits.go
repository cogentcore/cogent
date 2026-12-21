// Copyright (c) 2018, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package code

import (
	"slices"

	"cogentcore.org/core/core"
)

// splitsSaveName is the [core.Splits.SaveName] of the splits of Code.
const splitsSaveName = "code"

// StandardSplits are the named layouts of the splits of Code: the file
// tree, the two text editors, and the tabs, which are under the editors
// in the more compact layouts, suitable for smaller displays. The layout
// is saved for each screen, and the user can save other named layouts,
// with the context menu of the handles or the Splits menu (see
// [core.Splits.SaveName]).
var StandardSplits = []core.SplitsLayout{
	tabsUnder("Compact", .2, .5, .5, .3),
	tabsRight("Wide", .1, .325, .325, .25),
	tabsUnder("Small", .2, 1, 0, .3),
	tabsRight("BigTabs", .1, .3, 0, .6),
	tabsRight("Debug", .1, .3, .3, .3),
}

// tabsUnder returns a named layout with the tabs under the editors,
// with the given splits of the file tree, the editors, and the tabs.
func tabsUnder(name string, splits ...float32) core.SplitsLayout {
	return core.SplitsLayout{Name: name, Tiles: []core.SplitsTiles{core.TileSpan, core.TileSecondLong}, Splits: splits}
}

// tabsRight returns a named layout with the tabs to the right of the
// editors, with the given splits of the file tree, the editors, and
// the tabs.
func tabsRight(name string, splits ...float32) core.SplitsLayout {
	return core.SplitsLayout{Name: name, Tiles: []core.SplitsTiles{core.TileSpan, core.TileSpan, core.TileSpan, core.TileSpan}, Splits: splits}
}

// SplitName is the name of a named layout of the splits
// (see [StandardSplits]).
type SplitName string

// Widget registers [core.Chooser] as the [core.Value] widget
// for [SplitName], with the names of the layouts.
func (sn SplitName) Widget() core.Value {
	return core.NewChooser().SetStrings(splitNames()...)
}

// allSplits returns the named layouts of the splits, including those
// that the user saved, which are the same for all of the projects.
func allSplits() []core.SplitsLayout {
	sv := &core.Splits{SaveName: splitsSaveName, Layouts: StandardSplits}
	return sv.AllLayouts()
}

// splitNames returns the names of the named layouts of the splits.
func splitNames() []string {
	var names []string
	for _, l := range allSplits() {
		names = append(names, l.Name)
	}
	return names
}

// configSplits configures the splits for the named layouts,
// saved for each screen.
func (cv *Code) configSplits(sv *core.Splits) {
	sv.SaveName = splitsSaveName
	sv.Layouts = slices.Clone(StandardSplits)
	sv.SetLayout(StandardSplits[0]) // until the one saved for the screen is restored
}

// CallSplitsSetView prompts for a named layout of the splits to set.
func (cv *Code) CallSplitsSetView(ctx core.Widget) {
	sv := cv.Splits()
	if sv == nil {
		return
	}
	fb := core.NewSoloFuncButton(ctx).SetFunc(cv.SplitsSetView)
	fb.Args[0].SetValue(SplitName(sv.LayoutName()))
	fb.CallFunc()
}

// SplitsSetView sets the splits to the named layout with the given name.
func (cv *Code) SplitsSetView(split SplitName) { //types:add
	sv := cv.Splits()
	if sv == nil || !sv.ApplyLayout(string(split)) {
		return
	}
	if !cv.PanelIsOpen(cv.ActiveEditorIndex + TextEditor1Index) {
		cv.SetActiveEditorIndex((cv.ActiveEditorIndex + 1) % 2)
	}
}

// SplitsSaveAs saves the current layout of the splits as a named layout
// with the given name, for all of the projects.
func (cv *Code) SplitsSaveAs(name string) { //types:add
	if sv := cv.Splits(); sv != nil {
		sv.SaveLayoutAs(name)
	}
}

// SplitsDelete deletes the named layout with the given name that was
// saved, so that the standard one with the name is used again, if any.
func (cv *Code) SplitsDelete(split SplitName) { //types:add
	if sv := cv.Splits(); sv != nil {
		sv.DeleteLayout(string(split))
	}
}
