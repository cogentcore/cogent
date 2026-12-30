// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package web

import (
	"bytes"
	neturl "net/url"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"cogentcore.org/core/base/translate"
	"cogentcore.org/core/core"
	"cogentcore.org/core/pdf"
	"cogentcore.org/core/pdf/pdfcore"
)

// PDF documents are shown as pages, in a [pdfcore.Pages], as in browsers:
// those of links and of the address field, local files, and those in the
// frames of iframes.

// pdfTimeout is how long getting a PDF document takes at most, in place of
// [resourceTimeout], as they can be large.
const pdfTimeout = 10 * time.Minute

// pagePDF is a PDF document that is shown as a page.
type pagePDF struct {
	view *pdfcore.Pages

	// data is the file, for saving it.
	data []byte
}

// shownPDF returns the PDF document that the page shows, or nil if it shows
// another page.
func (pg *Page) shownPDF() *pagePDF {
	if pg.pdf == nil || pg.pdf.view.This == nil { // (deleted with its content)
		return nil
	}
	return pg.pdf
}

// isPDF returns whether a response of the given content type and data is a
// PDF document. The data is checked for a type that does not say what it is,
// as that of a local file, or of some downloads.
func isPDF(contentType string, data []byte) bool {
	typ, _, _ := strings.Cut(strings.ToLower(contentType), ";")
	switch strings.TrimSpace(typ) {
	case "application/pdf", "application/x-pdf":
		return true
	case "", "application/octet-stream", "binary/octet-stream", "application/force-download", "application/download":
		return bytes.HasPrefix(data, []byte("%PDF-"))
	}
	return false
}

// openPDF shows the PDF document of the given data as the page of the given
// final URL, or the error reading it, unless the opening of the page has been
// canceled (see [Page.openPost], which calls it in another goroutine).
func (pg *Page) openPDF(data []byte, final string, mode historyMode, index int, canceled func() bool) {
	doc, err := pdf.NewDocument(data)
	if canceled() {
		return
	}
	<-pg.shown // AsyncLock is not safe before then
	pg.AsyncLock()
	defer pg.AsyncUnlock()
	if canceled() {
		return
	}
	defer pg.frameLoaded()
	if err != nil {
		pg.failed = pg.loading
		pg.loading = ""
		core.ErrorSnackbar(pg, err, "Error opening PDF document")
		pg.opened(pg.currentURL())
		return
	}
	pg.showScripts(nil)
	pg.loading = ""
	pg.setHistory(final, mode, index)
	pg.Context.PageURL = final
	pg.Title = pdfName(final)
	pg.setMedia(nil)
	content := newPageContent()
	view := pdfcore.NewPages(content).SetDocument(doc).SetZoom(pg.zoomFactor())
	view.Async = func(f func()) bool { // (with that of the top page)
		if !pg.AsyncLockIfShown() {
			return false
		}
		defer pg.AsyncUnlock()
		f()
		return true
	}
	pg.pdf = &pagePDF{view: view, data: data}
	pg.setContent(content)
	if u, err := neturl.Parse(final); err == nil && u.Fragment != "" {
		pg.Defer(func() { pg.scrollToFragment(u.Fragment) })
	} else if mode == historyNew {
		pg.scrollToTop()
	}
	pg.opened(final)
}

// pdfName returns the name of the file of the PDF document at the given URL,
// for its tab and for saving it.
func pdfName(url string) string {
	u, err := neturl.Parse(url)
	if err != nil {
		return "document.pdf"
	}
	name := path.Base(u.Path)
	if u.Scheme == "data" || name == "." || name == "/" {
		return "document.pdf"
	}
	return name
}

// pdfFragmentPage returns the number of the page of the fragment of the URL
// of a PDF document, from 1, as of page=3 or page=3&zoom=100, or 0 for none.
func pdfFragmentPage(fragment string) int {
	for _, p := range strings.Split(fragment, "&") {
		if v, ok := strings.CutPrefix(p, "page="); ok {
			n, _ := strconv.Atoi(v)
			return n
		}
	}
	return 0
}

// savePage saves the page to the Downloads directory, in another goroutine: a
// PDF document as its file, and others as in [Page.saveDOM]. It is called
// with the lock of the page held.
func (pg *Page) savePage() {
	p := pg.shownPDF()
	if p == nil {
		go pg.saveDOM()
		return
	}
	url := pg.currentURL()
	go func() {
		home, _ := os.UserHomeDir()
		file, err := savePDF(filepath.Join(home, "Downloads"), url, p.data)
		if !pg.AsyncLockIfShown() {
			return
		}
		defer pg.AsyncUnlock()
		if err != nil {
			core.ErrorSnackbar(pg, err, "Error saving PDF document")
			return
		}
		core.MessageSnackbar(pg, translate.Sprintf("Saved the PDF document to %s", file))
	}()
}

// savePDF saves the given PDF document of the given URL to the given
// directory, under its name, or one with a number if there is such a file,
// returning the file.
func savePDF(dir, url string, data []byte) (string, error) {
	name := filepath.Base(pdfName(url))
	base := strings.TrimSuffix(name, filepath.Ext(name))
	for i := 0; ; i++ {
		file := base
		if i > 0 {
			file += "-" + strconv.Itoa(i)
		}
		file = filepath.Join(dir, file+".pdf")
		f, err := os.OpenFile(file, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if os.IsExist(err) {
			continue
		}
		if err != nil {
			return "", err
		}
		_, err = f.Write(data)
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		return file, err
	}
}
