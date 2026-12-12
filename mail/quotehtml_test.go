// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package mail

import (
	"bytes"
	"io"
	"strings"
	"testing"
	"time"

	"cogentcore.org/core/core"
	gomail "github.com/emersion/go-message/mail"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// messageParts returns the plain text and HTML parts of the given message.
func messageParts(t *testing.T, msg []byte) (plain, html string) {
	t.Helper()
	mr, err := gomail.CreateReader(bytes.NewReader(msg))
	require.NoError(t, err)
	for {
		p, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		require.NoError(t, err)
		h, ok := p.Header.(*gomail.InlineHeader)
		if !ok {
			continue
		}
		ct, _, _ := h.ContentType()
		b, err := io.ReadAll(p.Body)
		require.NoError(t, err)
		switch ct {
		case "text/plain":
			plain = string(b)
		case "text/html":
			html = string(b)
		}
	}
	return
}

// TestQuoteHTML tests that a reply to a message with HTML, and a forward
// of it, are sent with the HTML of the text written, followed by the HTML
// of the message, quoted, as long as the quote is not edited, and with
// the markdown as written, with the quote as plain text, in the plain
// text part.
func TestQuoteHTML(t *testing.T) {
	b, a := newTestApp(t, newIMAP(t))
	var hello *CacheMessage
	core.RenderImage(b, func() {
		require.NoError(t, a.cacheMessages())
		hello = messageBySubject(a, "Hello")
	}, core.Locked(b, func() {
		build := func(body string) (plain, html string) {
			sm := a.composeMessage
			d := &draft{Date: time.Now(), From: []*gomail.Address{{Address: testEmail}},
				To: []*gomail.Address{{Address: "alice@example.com"}}}
			sm.body = body
			sm.setDraft(d)
			msg, err := buildMessage(d, false)
			require.NoError(t, err)
			return messageParts(t, msg)
		}
		a.readMessage = hello
		a.Reply()
		sm := a.composeMessage
		assert.Contains(t, sm.body, sm.quote)
		assert.Contains(t, sm.quote, "> Hi there")
		plain, html := build("Thanks *a lot*\n\n" + sm.quote + "\n")
		assert.Contains(t, html, "<em>a lot</em>", "the text written, from markdown")
		assert.Contains(t, html, `<blockquote class="gmail_quote"`)
		assert.Contains(t, html, "<p>Hi <b>there</b></p>", "the HTML of the message")
		assert.Contains(t, html, "wrote:<br>")
		assert.NotContains(t, html, "<p>Hi there", "not the quote of its plain text")
		assert.Less(t, strings.Index(html, "a lot"), strings.Index(html, "gmail_quote"))
		assert.Contains(t, plain, "Thanks *a lot*", "the markdown as written")
		assert.Contains(t, plain, "> Hi there")

		// edited, as for replying within it: the quote as markdown
		_, html = build("Thanks\n\n" + strings.Replace(sm.quote, "> how are you", "> how are you\n\nFine!\n", 1))
		assert.NotContains(t, html, "gmail_quote")
		assert.Contains(t, html, "<blockquote>")
		assert.Contains(t, html, "Fine!")

		a.Forward()
		sm = a.composeMessage
		_, html = build("FYI\n\n" + sm.quote)
		assert.Contains(t, html, "Begin forwarded message:<br><br>From: ")
		assert.Contains(t, html, "<p>Hi <b>there</b></p>")
		assert.NotContains(t, html, `<blockquote class="gmail_quote"`, "not in a blockquote")
	}))
}

// TestHTMLBodyContents tests the contents of the body of the HTML of a
// message quoted in another, and the plain text of a message whose plain
// text part is HTML.
func TestHTMLBodyContents(t *testing.T) {
	src := `<!DOCTYPE html><html><head><style>p{color:red}</style><title>T</title></head>` +
		`<body><style>b{x:y}</style><table><tr><td>Amount:</td><td>$10</td></tr></table>` +
		`<p>Dear <b>you</b><img src="cid:logo"></p><script>alert(1)</script></body></html>`
	im := &partImage{contentType: "image/png", id: "logo", data: []byte("png")}
	got := htmlBodyContents(src, map[string]*partImage{"logo": im})
	assert.Contains(t, got, "<td>Amount:</td><td>$10</td>")
	assert.Contains(t, got, `<img src="data:image/png;base64,cG5n"/>`)
	assert.NotContains(t, got, "style")
	assert.NotContains(t, got, "script")
	assert.NotContains(t, got, "<title>")

	assert.True(t, looksHTML("\n <!doctype HTML><html>"))
	assert.True(t, looksHTML("<html><body>x</body></html>"))
	assert.False(t, looksHTML("Hi <b>there</b>"))
	assert.Equal(t, "Amount: $10\n\nDear you", htmlPlainText(src))
}
