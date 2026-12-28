// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package mail

import (
	"os"
	"path/filepath"
	"testing"

	"cogentcore.org/core/colors"
	"cogentcore.org/core/colors/cam/hct"
	"cogentcore.org/core/core"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestMessageDarkMode tests that a message is shown in the colors of the
// theme, and again when it changes: with the dark one, the white background
// of the message is dark, and its text (with no color, and quoted) is light.
func TestMessageDarkMode(t *testing.T) {
	defer colors.SetScheme(false)
	b, a := newTestApp(t, newIMAP(t))
	msg := "From: me@example.com\r\nSubject: Colors\r\nMIME-Version: 1.0\r\nContent-Type: text/html; charset=utf-8\r\n\r\n" +
		"<div style=\"background:white\"><p>Some text</p><blockquote><p>Quoted text</p></blockquote></div>"
	require.NoError(t, os.MkdirAll(a.messagesDir(testEmail), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(a.messagesDir(testEmail), "colors"), []byte(msg), 0o600))
	dmf := NewDisplayMessageFrame(b)
	dmf.Message = &CacheMessage{Filename: "colors"}
	check := func(dark bool) {
		dmf.Update()
		texts := 0
		for w := range dmf.AllWidgets() {
			tx, ok := w.(*core.Text)
			if !ok || (tx.Text != "Some text" && tx.Text != "Quoted text") {
				continue
			}
			texts++
			tx.Restyle()
			tone := hct.FromColor(colors.ToUniform(tx.Styles.Color)).Tone
			assert.Equal(t, dark, tone > 60, "%s: dark %v, tone %v", tx.Text, dark, tone)
		}
		assert.Equal(t, 2, texts)
	}
	core.RenderImage(b, core.Locked(b, func() {
		check(false)
		colors.SetScheme(true)
		check(true)
		colors.SetScheme(false)
		check(false)
	}))
}
