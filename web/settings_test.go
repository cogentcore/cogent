// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package web

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"cogentcore.org/core/colors"
	"cogentcore.org/core/core"
	"cogentcore.org/core/htmlcore/htmlengine"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestSettingsUserAgent tests that the user agent of the settings is sent
// with the requests of pages and is the navigator.userAgent of their
// scripts, and that clearing it gives the default one.
func TestSettingsUserAgent(t *testing.T) {
	defer func() {
		Settings.UserAgent = ""
		Settings.Apply()
	}()
	Settings.UserAgent = " Test/1.0 "
	Settings.Apply()
	assert.Equal(t, "Test/1.0", Settings.UserAgent)

	got := make(chan string, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case got <- r.Header.Get("User-Agent"):
		default:
		}
	}))
	defer srv.Close()
	resp, err := htmlengine.NewContext().GetURL(srv.URL)
	require.NoError(t, err)
	resp.Body.Close()
	assert.Equal(t, "Test/1.0", <-got, "the header of requests")

	b, pg := newScriptPage(t, map[string]string{"/": `<html><body><p>page</p></body></html>`})
	core.RenderImage(b, func() { settle(pg) }, func() {
		require.NotNil(t, pg.scripts)
		v, err := pg.scripts.engine.RunString(`navigator.userAgent`)
		require.NoError(t, err)
		assert.Equal(t, "Test/1.0", v, "navigator.userAgent")
	})

	Settings.UserAgent = ""
	Settings.Apply()
	assert.Equal(t, defaultUserAgent, Settings.UserAgent, "the default when it is cleared")
	assert.Equal(t, defaultUserAgent, htmlengine.UserAgent)
}

// TestDarkPages tests that pages, and their scripts, are in dark colors with
// DarkPages when the theme is dark, and not otherwise.
func TestDarkPages(t *testing.T) {
	// the first window applies the settings, with the theme of them
	core.RenderImage(core.NewBody())
	defer func() {
		Settings.DarkPages = false
		colors.SetScheme(false)
	}()
	for _, tt := range []struct{ setting, theme, dark bool }{{true, true, true}, {false, true, false}, {true, false, false}} {
		Settings.DarkPages = tt.setting
		colors.SetScheme(tt.theme)
		b, pg := newScriptPage(t, map[string]string{"/": `<html><body><p>page</p></body></html>`})
		core.RenderImage(b, func() { settle(pg) }, func() {
			require.NotNil(t, pg.scripts)
			v, err := pg.scripts.engine.RunString(`String(matchMedia("(prefers-color-scheme: dark)").matches)`)
			require.NoError(t, err)
			assert.Equal(t, fmt.Sprint(tt.dark), v, "%+v", tt)
			assert.Equal(t, tt.dark, pg.scripts.context().DarkMode, "%+v", tt)
		})
	}
}
