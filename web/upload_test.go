// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package web

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"cogentcore.org/core/core"
	"cogentcore.org/core/events"
	"cogentcore.org/core/tree"
	"github.com/stretchr/testify/assert"
)

// TestScriptsFileInput tests choosing files for a page: with the button of
// a file input, which its scripts get and which it still has when the page
// is read again, and by a click on another button for one that is not shown.
func TestScriptsFileInput(t *testing.T) {
	dir := t.TempDir()
	for _, f := range []string{"one.txt", "two.txt"} {
		assert.NoError(t, os.WriteFile(filepath.Join(dir, f), []byte("in "+f), 0o666))
	}
	posted := make(chan string, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" {
			io.WriteString(w, `<html><body><form method="post" enctype="multipart/form-data">
<input type="file" name="a" id="a" accept=".txt"><input type="file" name="b" id="b" style="display:none"><button id="go">Send</button></form>
<button id="pick" type="button">Pick</button><p id="out">none</p><script>
	document.getElementById("pick").addEventListener("click", () => document.getElementById("b").click());
	for (const f of document.querySelectorAll("input")) f.addEventListener("change", async () => {
		const p = document.createElement("p"); p.textContent = f.id + " has " + f.value + ": " + await f.files[0].text(); document.body.append(p); });
</script></body></html>`)
			return
		}
		s := ""
		if assert.NoError(t, r.ParseMultipartForm(1<<20)) {
			for _, k := range []string{"a", "b"} {
				for _, h := range r.MultipartForm.File[k] {
					f, _ := h.Open()
					b, _ := io.ReadAll(f)
					s += fmt.Sprintf("%s=%s,%s,%s;", k, h.Filename, h.Header.Get("Content-Type"), b)
				}
			}
		}
		posted <- s
		io.WriteString(w, `<html><body>thanks</body></html>`)
	}))
	defer srv.Close()
	b := core.NewBody()
	pg := NewPage(b)
	pg.OpenURL(srv.URL+"/", nil)
	fileButton := func() (fb *core.FileButton) {
		pg.WalkDown(func(n tree.Node) bool {
			if x, ok := n.(*core.FileButton); ok {
				fb = x
			}
			return tree.Continue
		})
		return
	}
	click := func(id string) {
		b.AsyncLock()
		defer b.AsyncUnlock()
		pg.WalkDown(func(n tree.Node) bool {
			if w, ok := n.(core.Widget); ok && w.AsWidget().Property("id") == id {
				w.AsWidget().Send(events.Click)
				return tree.Break
			}
			return tree.Continue
		})
	}
	one, two := filepath.Join(dir, "one.txt"), filepath.Join(dir, "two.txt")
	core.RenderImage(b, func() { settle(pg) }, func() {
		b.AsyncLock()
		fb := fileButton()
		if !assert.NotNil(t, fb) {
			b.AsyncUnlock()
			return
		}
		assert.Equal(t, ".txt", fb.Extensions)
		fb.SetFilename(one)
		fb.SendChange()
		b.AsyncUnlock()
		assert.True(t, eventually(func() bool { return strings.Contains(pageTexts(b, pg), `a has C:\fakepath\one.txt: in one.txt`) }), pageTexts(b, pg))
		settle(pg)
		b.AsyncLock()
		assert.Equal(t, one, fileButton().Filename)
		b.AsyncUnlock()

		// the dialog for the input that is not shown
		click("pick")
		assert.True(t, eventually(func() bool { return dialogPicker(b) != nil }), "the dialog is open")
		fp := dialogPicker(b)
		if !assert.NotNil(t, fp) {
			return
		}
		fp.AsyncLock()
		fp.SetFilename(two)
		fp.Update()
		var ok *core.Button
		fp.Scene.WalkDown(func(n tree.Node) bool {
			if x, is := n.(*core.Button); is && x.Text == "OK" {
				ok = x
			}
			return tree.Continue
		})
		if assert.NotNil(t, ok) {
			ok.Send(events.Click)
		}
		fp.AsyncUnlock()
		assert.True(t, eventually(func() bool { return strings.Contains(pageTexts(b, pg), `b has C:\fakepath\two.txt: in two.txt`) }), pageTexts(b, pg))
		settle(pg)
		click("go")
		assert.True(t, eventually(func() bool { return len(posted) == 1 }), "the form is sent")
		assert.True(t, eventually(func() bool { return strings.Contains(pageTexts(b, pg), "thanks") }), pageTexts(b, pg))
	})
	if assert.Len(t, posted, 1) {
		assert.Equal(t, "a=one.txt,text/plain,in one.txt;b=two.txt,text/plain,in two.txt;", <-posted)
	}
}

// dialogPicker returns the file picker of the open dialog, if any.
func dialogPicker(b *core.Body) (fp *core.FilePicker) {
	b.AsyncLock() // (which the page has as it opens the dialog)
	ws := slices.Clone(core.AllRenderWindows)
	b.AsyncUnlock()
	for _, w := range ws {
		if sc := w.MainScene(); sc != nil && sc.Body != nil && sc.Body.Title == "Select file" {
			sc.AsyncLock()
			sc.WalkDown(func(n tree.Node) bool {
				if x, ok := n.(*core.FilePicker); ok {
					fp = x
				}
				return tree.Continue
			})
			sc.AsyncUnlock()
		}
	}
	return fp
}
