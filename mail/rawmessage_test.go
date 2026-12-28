// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package mail

import (
	"image"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"cogentcore.org/core/core"
	"cogentcore.org/core/events"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestViewRaw tests that a right click anywhere on the message being read,
// on its text or beside it, has View raw in its context menu, which shows
// its raw content, and that one on the list of messages does not.
func TestViewRaw(t *testing.T) {
	b, a := newTestApp(t, nil)
	longMessages(t, a, "one")
	var menu *core.Scene // the last one opened
	b.Scene.AddContextMenu(func(m *core.Scene, pos image.Point) { menu = m })
	rightClick := func(at func() image.Point) func() {
		return func() {
			b.AsyncLock()
			menu = nil
			p := at()
			b.AsyncUnlock()
			src := b.Scene.RenderWindow().SystemWindow.Events()
			src.MouseMove(p)
			src.MouseButton(events.MouseDown, events.Right, p, 0)
			src.MouseButton(events.MouseUp, events.Right, p, 0)
		}
	}
	// item returns the View raw item of the menu, and closes it
	item := func() *core.Button {
		require.NotNil(t, menu, "a menu")
		var res *core.Button
		for _, c := range menu.Children {
			if bt, ok := c.(*core.Button); ok && bt.Text == "View raw" {
				res = bt
			}
		}
		menu.Stage.ClosePopup()
		return res
	}
	message := func() core.Widget { return a.readPanel.Child(0).(*DisplayMessageFrame) }
	core.RenderImage(b, core.Locked(b, func() {
		a.showMailbox(testEmail, "INBOX")
	}), core.Locked(b, func() {
		a.list.SelectIndexEvent(0, events.SelectOne)
	}), rightClick(func() image.Point {
		return message().AsWidget().Geom.TotalBBox.Min.Add(image.Pt(5, 5)) // From
	}), core.Locked(b, func() {
		require.NotNil(t, item(), "on its text")
	}), rightClick(func() image.Point {
		bb := message().AsWidget().Geom.TotalBBox
		return image.Pt(bb.Max.X-5, bb.Max.Y-20)
	}), core.Locked(b, func() {
		bt := item()
		require.NotNil(t, bt, "beside its text")
		assert.False(t, bt.IsDisabled())
	}), rightClick(func() image.Point {
		return a.list.Geom.TotalBBox.Min.Add(image.Pt(50, 20))
	}), core.Locked(b, func() {
		assert.Nil(t, item(), "not on the list")

		ed := viewRaw(a, a.readMessage)
		require.NotNil(t, ed)
		assert.True(t, ed.IsReadOnly())
		assert.Contains(t, ed.Lines.String(), "Subject: one\nContent-Type: text/plain\n\nA line")
	}))
}

// TestRawMessage tests that the bytes of a raw message that are not UTF-8
// are shown as Windows-1252, and that the encodings are not decoded.
func TestRawMessage(t *testing.T) {
	_, a := newTestApp(t, nil)
	longMessages(t, a, "one")
	require.NoError(t, os.WriteFile(filepath.Join(a.messagesDir(testEmail), "one"),
		slices.Concat([]byte("Subject: =?utf-8?q?a?=\r\n\r\ncaf"), []byte{0xe9}, []byte(" é\r\n")), 0o600))
	raw, err := rawMessage(a.cache[testEmail]["one"])
	require.NoError(t, err)
	assert.Equal(t, "Subject: =?utf-8?q?a?=\n\ncafé é\n", raw)
}
