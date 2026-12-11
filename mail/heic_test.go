// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package mail

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	"cogentcore.org/core/base/imagex"
	"cogentcore.org/core/core"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestHEICAttachment tests that a HEIC photo attached to a message, as
// those of iPhones, is shown after the body, decoded: only the JPEG photos
// of a message were shown.
func TestHEICAttachment(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("needs sips to make the HEIC image")
	}
	dir := t.TempDir()
	var pb bytes.Buffer
	require.NoError(t, png.Encode(&pb, image.NewRGBA(image.Rect(0, 0, 40, 30))))
	in, out := filepath.Join(dir, "a.png"), filepath.Join(dir, "a.heic")
	require.NoError(t, os.WriteFile(in, pb.Bytes(), 0o666))
	o, err := exec.Command("sips", "-s", "format", "heic", in, "--out", out).CombinedOutput()
	require.NoError(t, err, string(o))
	heic, err := os.ReadFile(out)
	require.NoError(t, err)

	msg := "From: me@example.com\r\nSubject: Photos\r\nMIME-Version: 1.0\r\n" +
		"Content-Type: multipart/mixed; boundary=\"B\"\r\n\r\n" +
		"--B\r\nContent-Type: text/plain; charset=utf-8\r\n\r\nThe photo.\r\n" +
		"--B\r\nContent-Type: image/heic\r\nContent-Disposition: attachment; filename=img.heic\r\n" +
		"Content-Transfer-Encoding: base64\r\n\r\n" + base64.StdEncoding.EncodeToString(heic) + "\r\n--B--\r\n"
	b, a := newTestApp(t, newIMAP(t))
	require.NoError(t, os.MkdirAll(a.messagesDir(testEmail), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(a.messagesDir(testEmail), "heic"), []byte(msg), 0o600))
	cm := &CacheMessage{Filename: "heic"}
	dmf := NewDisplayMessageFrame(b)
	dmf.Message = cm
	w := core.NewFrame(b)
	require.NoError(t, dmf.displayMessageContents(w))

	require.Len(t, cm.parsed.attachments, 1)
	assert.Equal(t, "img.heic", cm.parsed.attachments[0].Filename)
	n := 0
	for k := range w.AllWidgets() {
		if _, ok := k.(*core.Image); ok {
			n++
		}
	}
	assert.Equal(t, 1, n, "shown after the body")
	im, _, err := imagex.Read(bytes.NewReader(cm.parsed.attachments[0].Data))
	require.NoError(t, err, "decoded")
	assert.Equal(t, image.Pt(40, 30), im.Bounds().Size())
}
