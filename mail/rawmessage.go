// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package mail

import (
	"bytes"
	"image"
	"os"
	"path/filepath"

	"cogentcore.org/core/base/fileinfo/mimedata"
	"cogentcore.org/core/base/translate"
	"cogentcore.org/core/core"
	"cogentcore.org/core/events"
	"cogentcore.org/core/icons"
	"cogentcore.org/core/styles"
	"cogentcore.org/core/text/textcore"
	"cogentcore.org/core/tree"
)

// OnAdd adds the items for the message being read to the context menus of
// the window (see [addRawMenu]).
func (a *App) OnAdd() {
	a.Frame.OnAdd()
	addRawMenu(a.Scene, func() core.Widget {
		if a.readPanel == nil {
			return nil
		}
		return a.readPanel
	})
}

// addRawMenu adds "View raw" to the context menus of the given scene that
// are opened over a message in the panel that the given function returns,
// whatever is under the mouse there: its text, its images, or its margins.
func addRawMenu(sc *core.Scene, panel func() core.Widget) {
	sc.AddContextMenu(func(m *core.Scene, pos image.Point) {
		pw := panel()
		if pw == nil {
			return
		}
		cm := messageAt(pw, pos.Sub(sc.SceneGeom.Pos))
		if cm == nil {
			return
		}
		bt := core.NewButton(m).SetText("View raw").SetIcon(icons.Code)
		bt.SetTooltip("Show the raw content of the message, with all of its headers, as it was received")
		bt.SetEnabled(cm.Filename != "") // downloaded
		bt.OnClick(func(e events.Event) {
			viewRaw(pw, cm)
		})
	})
}

// messageAt returns the message shown in the given panel at the given
// position in its scene, or the only one it shows for the space around it,
// or nil if there is none.
func messageAt(panel core.Widget, pos image.Point) *CacheMessage {
	if !pos.In(panel.AsWidget().Geom.TotalBBox) {
		return nil
	}
	var at *CacheMessage
	var all []*CacheMessage
	panel.AsWidget().WalkDown(func(n tree.Node) bool {
		dmf, ok := n.(*DisplayMessageFrame)
		if !ok {
			return at == nil
		}
		if dmf.Message != nil {
			all = append(all, dmf.Message)
			if pos.In(dmf.Geom.TotalBBox) {
				at = dmf.Message
			}
		}
		return false
	})
	if at == nil && len(all) == 1 {
		return all[0]
	}
	return at
}

// rawMessage returns the raw content of the given message, as downloaded,
// as text: its lines end in newlines alone, and the bytes that are not
// UTF-8, as in 8-bit messages in other charsets, are read as Windows-1252.
func rawMessage(cm *CacheMessage) (string, error) {
	data, err := os.ReadFile(filepath.Join(theApp.messagesDir(theApp.accountOf(cm)), cm.Filename))
	if err != nil {
		return "", err
	}
	data, err = unknown8bit{}.NewDecoder().Bytes(data)
	if err != nil {
		return "", err
	}
	return string(bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n"))), nil
}

// viewRaw shows the raw content of the given message in a window of its
// own, read-only, for the given widget, and returns its editor, or nil if
// the message cannot be read.
func viewRaw(ctx core.Widget, cm *CacheMessage) *textcore.Editor {
	raw, err := rawMessage(cm)
	if err != nil {
		core.ErrorSnackbar(ctx, err, "Error reading message")
		return nil
	}
	title := cm.Subject
	if title == "" {
		title = "(no subject)"
	}
	// as for "View Message:", the windows share their size and position
	d := core.NewBody(translate.Sprintf("Raw Message: %s", title))
	ed := textcore.NewEditor(d)
	ed.SetReadOnly(true)
	ed.Styler(func(s *styles.Style) {
		s.Grow.Set(1, 1)
	})
	ed.Lines.SetText([]byte(raw))
	d.AddBottomBar(func(bar *core.Frame) {
		core.NewButton(bar).SetText("Copy to clipboard").SetIcon(icons.ContentCopy).OnClick(func(e events.Event) {
			d.Clipboard().Write(mimedata.NewText(raw))
		})
		d.AddOK(bar)
	})
	d.RunWindowDialog(ctx)
	return ed
}
