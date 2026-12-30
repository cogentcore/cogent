// Copyright 2023 Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

// Command files provides a cross-platform file explorer
// with powerful navigation and searching support.
package main

//go:generate core generate

import (
	_ "embed"
	"os"
	"slices"
	"strings"

	_ "cogentcore.org/cogent/site/translations" // of the text of the apps

	"cogentcore.org/cogent/files/docs"
	"cogentcore.org/core/base/errors"
	"cogentcore.org/core/base/exec"
	"cogentcore.org/core/content"
	"cogentcore.org/core/core"
	"cogentcore.org/core/tree"
)

// appIcon is the icon of the app, which core build also sets, but go
// install does not, as for an app installed with AppGoSymlink.
//
//go:embed icon.svg
var appIcon string

func main() {
	// started from the desktop, it does not have the PATH of the shell
	errors.Log(exec.LoadShellEnv())
	TheConsole.Init()
	core.AppIcon = appIcon
	content.SetAppHelp(docs.FS)
	root, err := os.UserHomeDir()
	if err != nil {
		root = "."
	}
	if len(os.Args) > 1 && !strings.HasPrefix(os.Args[1], "-") {
		root = os.Args[1]
	}
	b := core.NewBody("Cogent Files")
	InitBody(b, root)
	b.NewWindow().SetHideOnClose(true).RunMain()
}

// InitBody initializes the given body of a window as a Files window, with
// the given root directory, and returns its [Files]. It is used for the
// main window of the app, and for the new windows that tabs are dragged
// into (see [core.Tabs.DragToWindow]).
func InitBody(b *core.Body, root string) *Files {
	core.NewWindowFunc = newWindow
	fl := NewFiles(b).SetRoot(root)
	b.AddTopBar(func(bar *core.Frame) {
		// one toolbar: the items of Files, then the commands
		tb := theCommands().Bar(bar, fl.RunCommand)
		tb.FirstMaker(func(p *tree.Plan) {
			fl.MakeToolbar(p)
			tree.AddAt(p, "commands-separator", func(w *core.Separator) {})
		})
		tb.FinalMaker(func(p *tree.Plan) { // it is in the Settings menu
			p.Children = slices.DeleteFunc(p.Children, func(pi *tree.PlanItem) bool { return pi.Name == "edit-commands" })
		})
	})
	return fl
}

// newWindow returns the body of a new Files window, for
// [core.NewWindowFunc], with the root of the Files window that it
// is made from, or else the home directory.
func newWindow(from *core.Scene) *core.Body {
	root := ""
	if from != nil && from.Body != nil {
		if ff := tree.ChildByType[*Files](from.Body); ff != nil {
			root = ff.Root
		}
	}
	if root == "" {
		root, _ = os.UserHomeDir()
	}
	b := core.NewBody("Cogent Files")
	InitBody(b, root)
	return b
}
