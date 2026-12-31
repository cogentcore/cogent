// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

// Package lists is Cogent Lists, an app for lists, such as to-do and
// shopping lists, in groups, with the items of each list in categories,
// and the fields of the items given by the type of the list. The apps
// for desktop and mobile are in cmd/lists and cmd/mobile.
package lists

//go:generate core generate

import (
	_ "cogentcore.org/cogent/site/translations" // of the text of the apps
	"cogentcore.org/core/base/errors"
	"cogentcore.org/core/content"
	"cogentcore.org/core/core"
	"cogentcore.org/core/events"
)

// NewApp makes the app in the given body, with the lists in the given
// directory, or the app data directory if it is empty, with the toolbar
// in the top bar, and syncing once the body is shown, with the mobile
// layout if mobile is true (see [Lists.Mobile]), and the help of the app
// menu opening the [Docs].
func NewApp(b *core.Body, dir string, mobile bool) *Lists {
	if dir == "" {
		dir = core.TheApp.AppDataDir()
	}
	content.SetAppHelp(Docs)
	ls := NewLists(b)
	ls.Mobile = mobile
	theLists = ls
	errors.Log(ls.Open(dir))
	b.OnShow(func(e events.Event) {
		ls.StartSync()
	})
	b.AddTopBar(func(bar *core.Frame) {
		core.NewToolbar(bar).Maker(ls.MakeToolbar)
	})
	return ls
}
