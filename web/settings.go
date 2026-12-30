// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package web

import (
	"os/exec"
	"runtime"
	"strings"
	"sync"

	"cogentcore.org/core/colors/matcolor"
	"cogentcore.org/core/core"
	"cogentcore.org/core/htmlcore/htmlengine"
)

// Settings are the settings of the web browser, which an app adds to
// [core.AllSettings] (with [core.AddAppSettings]) before it makes its
// first body, for them to be loaded and shown in the settings window.
var Settings = &SettingsData{
	Name: "Web",
}

// SettingsData is the data type of the [Settings].
type SettingsData struct { //types:add
	core.SettingsBase

	// UserAgent is the User-Agent header that is sent with the requests
	// of pages, and that their scripts get as navigator.userAgent: the
	// requests made after it is changed send it, and the scripts of the
	// pages opened after then get it. Clear it for the default one.
	UserAgent string

	// VerboseConsole makes the console show what the scripts of pages do,
	// for finding why a page does not work (as a captcha that only says
	// that something went wrong): the requests that they make and the
	// scripts that they load, with their statuses and sizes, the messages
	// that they post to other windows (and those that are not delivered),
	// and the properties that they get that the browser does not have,
	// once each. It applies to pages opened (or reloaded) after it is set.
	VerboseConsole bool

	// BlockAds blocks the requests of pages to the hosts of ads, of the
	// auctions of ads, and of the analytics and tracking of pages (as
	// content blockers do in browsers), which fail as for a network error:
	// their scripts take much of the time that pages take to load.
	BlockAds bool

	// DarkPages shows pages in dark colors when the theme of the app is
	// dark: with their own dark styles, if they have them, and with their
	// light backgrounds inverted, with the text on them, while colored
	// backgrounds and images are kept. It applies to pages opened (or
	// reloaded) after it, or the theme, is changed.
	DarkPages bool

	// ReduceMotion tells the scripts of pages that reduced motion is
	// preferred, so that pages that animate by them start still (as with a
	// play button). It is also on when it is in the settings of the system
	// (on macOS). The animations of CSS are never run.
	ReduceMotion bool

	// Bookmarks are the bookmarks of pages, which are edited with
	// [EditBookmarks]: the top-level ones are in the bookmarks bar of the
	// browser, and groups have bookmarks in them.
	Bookmarks []*Bookmark `display:"-"`
}

// defaultUserAgent is the default User-Agent of the requests of pages.
var defaultUserAgent = htmlengine.UserAgent

func (se *SettingsData) Defaults() {
	se.UserAgent = defaultUserAgent
	se.BlockAds = true
}

// Apply applies the settings.
func (se *SettingsData) Apply() {
	se.UserAgent = strings.TrimSpace(se.UserAgent)
	if se.UserAgent == "" {
		se.UserAgent = defaultUserAgent
	}
	htmlengine.UserAgent = se.UserAgent
}

// systemReduceMotion is whether reduced motion is on in the accessibility
// settings of the system, as of when a page first asks for it (on macOS).
var systemReduceMotion = sync.OnceValue(func() bool {
	if runtime.GOOS != "darwin" {
		return false
	}
	out, err := exec.Command("defaults", "read", "com.apple.Accessibility", "ReduceMotionEnabled").Output()
	return err == nil && strings.TrimSpace(string(out)) == "1"
})

// reduceMotion returns whether the scripts of pages are told that reduced
// motion is preferred (see [SettingsData.ReduceMotion]).
func (se *SettingsData) reduceMotion() bool {
	return se.ReduceMotion || systemReduceMotion()
}

// darkPages returns whether pages are read in dark colors now (see
// [SettingsData.DarkPages]).
func (se *SettingsData) darkPages() bool {
	return se.DarkPages && matcolor.SchemeIsDark
}
