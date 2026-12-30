// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package web

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cogentcore.org/core/core"
	"cogentcore.org/core/styles"
	"cogentcore.org/core/styles/units"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// testPDF returns a PDF document with the given number of pages of 300 by
// 150 points (400 by 200 px), all red, but the second one, which is blue.
func testPDF(pages int) string {
	var b bytes.Buffer
	var offs []int
	obj := func(s string) {
		offs = append(offs, b.Len())
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", len(offs), s)
	}
	b.WriteString("%PDF-1.7\n")
	obj("<< /Type /Catalog /Pages 2 0 R >>")
	var kids strings.Builder
	for i := range pages {
		fmt.Fprintf(&kids, "%d 0 R ", 3+2*i)
	}
	obj(fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d /MediaBox [0 0 300 150] >>", kids.String(), pages))
	for i := range pages {
		obj(fmt.Sprintf("<< /Type /Page /Parent 2 0 R /Contents %d 0 R >>", 4+2*i))
		c := "1 0 0 rg 0 0 300 150 re f"
		if i == 1 {
			c = "0 0 1 rg 0 0 300 150 re f"
		}
		obj(fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(c), c))
	}
	x := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(offs)+1)
	for _, o := range offs {
		fmt.Fprintf(&b, "%010d 00000 n \n", o)
	}
	fmt.Fprintf(&b, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(offs)+1, x)
	return b.String()
}

// pdfPage returns a page, with scripts, of a site with a PDF document of the
// given number of pages at /doc.pdf, of the given content type, and a bad one
// at /bad.pdf.
func pdfPage(pages int, contentType string) (*core.Body, *Page) {
	b := core.NewBody()
	b.Styler(func(s *styles.Style) {
		s.Min.Set(units.Dp(600), units.Dp(400))
		s.Max = s.Min
	})
	pg := NewPage(b)
	pg.Context.GetURL = func(u string) (*http.Response, error) {
		pu, _ := url.Parse(u)
		h, body := http.Header{}, ""
		h.Set("Content-Type", "text/html")
		switch pu.Path {
		case "/doc.pdf":
			h.Set("Content-Type", contentType)
			body = testPDF(pages)
		case "/bad.pdf":
			h.Set("Content-Type", contentType)
			body = "%PDF-1.7 not one"
		default:
			body = "<p>Hello</p>"
		}
		return &http.Response{StatusCode: 200, Status: "200 OK", Header: h, Request: &http.Request{URL: pu}, Body: io.NopCloser(strings.NewReader(body))}, nil
	}
	return b, pg
}

// drawnPDF returns a function that waits for the PDF document of the given
// page to be rendered.
func drawnPDF(t *testing.T, b *core.Body, page func() *Page) func() {
	return func() {
		assert.True(t, eventually(func() bool {
			b.AsyncLock()
			defer b.AsyncUnlock()
			pg := page()
			return pg != nil && pg.shownPDF() != nil && pg.pdf.view.NumChildren() > 0 && !pg.pdf.view.IsRendering()
		}))
		time.Sleep(20 * time.Millisecond) // (to be shown)
	}
}

// TestOpenPDF tests that a PDF document is shown as a page, in the history,
// scrolled to the page of its fragment, zoomed, and saved as its file.
func TestOpenPDF(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	require.NoError(t, os.MkdirAll(filepath.Join(home, "Downloads"), 0o755))
	for i, typ := range []string{"application/pdf", "application/octet-stream"} {
		b, pg := pdfPage(4, typ)
		pg.OpenURL("https://example.com/", nil)
		self := func() *Page { return pg }
		img := core.RenderImage(b, pg.wait, func() { settle(pg) }, core.Locked(b, func() {
			assert.Nil(t, pg.shownPDF())
			pg.OpenURL("/doc.pdf#page=2", nil)
		}), pg.wait, drawnPDF(t, b, self), core.Locked(b, func() {
			assert.Equal(t, []string{"https://example.com/", "https://example.com/doc.pdf#page=2"}, pg.History)
			assert.Equal(t, "doc.pdf", pg.Title)
			assert.Nil(t, pg.scripts)
			assert.Nil(t, pg.media)
			dp := b.Styles.UnitContext.Dots(units.UnitDp)
			assert.InDelta(t, 400*dp, pg.pdf.view.Child(0).(core.Widget).AsWidget().Geom.Size.Actual.Total.X, 2, "its actual size")
			pg.applyZoom(0.5)
		}), drawnPDF(t, b, self), core.Locked(b, func() {
			dp := b.Styles.UnitContext.Dots(units.UnitDp)
			assert.InDelta(t, 200*dp, pg.pdf.view.Child(0).(core.Widget).AsWidget().Geom.Size.Actual.Total.X, 2)
			pg.applyZoom(0)
			pg.savePage()
		}), func() {
			assert.True(t, eventually(func() bool {
				files, _ := filepath.Glob(filepath.Join(home, "Downloads", "*.pdf"))
				return len(files) == i+1
			}))
		}, core.Locked(b, func() {
			pg.OpenURL("#page=2", nil)
		}), drawnPDF(t, b, self), core.Locked(b, func() {
			assert.Len(t, pg.History, 3, "a fragment of the same document")
		}))
		r, _, bl, _ := img.At(img.Bounds().Dx()/2, img.Bounds().Dy()/4).RGBA()
		assert.Equal(t, [2]uint32{0, 0xffff}, [2]uint32{r, bl}, "the second page is at the top")
	}
	for _, file := range []string{"doc.pdf", "doc-1.pdf"} {
		data, err := os.ReadFile(filepath.Join(home, "Downloads", file))
		require.NoError(t, err)
		assert.Equal(t, testPDF(4), string(data))
	}
}

// TestOpenPDFBack tests going back from a PDF document to a page.
func TestOpenPDFBack(t *testing.T) {
	b, pg := pdfPage(1, "application/pdf")
	pg.OpenURL("https://example.com/", nil)
	core.RenderImage(b, pg.wait, core.Locked(b, func() { pg.OpenURL("/doc.pdf", nil) }), pg.wait,
		core.Locked(b, func() {
			assert.NotNil(t, pg.shownPDF())
			pg.Back()
		}), pg.wait, func() { settle(pg) }, func() {
			assert.Contains(t, pageTexts(b, pg), "Hello")
			assert.Nil(t, pg.shownPDF())
		})
}

// TestOpenPDFError tests that the page is kept for a PDF document that can
// not be read.
func TestOpenPDFError(t *testing.T) {
	b, pg := pdfPage(1, "application/pdf")
	pg.OpenURL("https://example.com/", nil)
	core.RenderImage(b, pg.wait, func() { settle(pg) }, core.Locked(b, func() { pg.OpenURL("/bad.pdf", nil) }), pg.wait, func() {
		assert.Contains(t, pageTexts(b, pg), "Hello")
		assert.Equal(t, "https://example.com/bad.pdf", pg.failed)
		assert.Empty(t, pg.loading)
		assert.Nil(t, pg.shownPDF())
	})
}

// TestFramePDF tests a PDF document in an iframe.
func TestFramePDF(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/doc.pdf" {
			w.Header().Set("Content-Type", "application/pdf")
			io.WriteString(w, testPDF(1))
			return
		}
		io.WriteString(w, `<html><body><iframe src="/doc.pdf" width="500" height="300"></iframe></body></html>`)
	}))
	defer srv.Close()
	b, pg := pdfPage(1, "")
	pg.Context.GetURL = NewPage().Context.GetURL
	pg.OpenURL(srv.URL, nil)
	frame := func() *Page {
		for _, fp := range pg.frames {
			return fp
		}
		return nil
	}
	img := core.RenderImage(b, pg.wait, func() { settle(pg) }, drawnPDF(t, b, frame), func() {})
	red := 0
	for y := range img.Bounds().Dy() {
		for x := range img.Bounds().Dx() {
			if c := img.RGBAAt(x, y); c.R == 255 && c.G == 0 && c.B == 0 {
				red++
			}
		}
	}
	assert.Greater(t, red, img.Bounds().Dx()*img.Bounds().Dy()/8)
}

func TestIsPDF(t *testing.T) {
	const doc = "%PDF-1.4"
	assert.True(t, isPDF("application/pdf; charset=binary", nil))
	assert.True(t, isPDF("", []byte(doc)))
	assert.False(t, isPDF("", []byte("<p>")))
	assert.False(t, isPDF("text/plain", []byte(doc)), "as the source of one")
	assert.Equal(t, 3, pdfFragmentPage("zoom=100&page=3"))
	assert.Equal(t, 0, pdfFragmentPage("top"))
	assert.Equal(t, "a.pdf", pdfName("https://example.com/b/a.pdf?x=1#page=2"))
	assert.Equal(t, "document.pdf", pdfName("https://example.com/"))
	assert.Equal(t, "document.pdf", pdfName("data:application/pdf;base64,JVBERi0="))
}
