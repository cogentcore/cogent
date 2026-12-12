// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package mail

import (
	"encoding/base64"
	"html"
	"slices"
	"strings"

	xhtml "golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// quotedHTML returns the HTML that quotes a message with the given HTML
// parts and images (by their Content-IDs) after the text of a reply to it
// or a forward of it, as Gmail and Apple Mail do: the given header lines
// (as "On ..., ... wrote:"), and the contents of the bodies of its HTML
// parts, in a blockquote for a reply. They are in the elements of the
// quotes of Gmail (gmail_quote), which collapses them. Its scripts, styles
// (which would style the text written too), and the rest of its heads are
// left out, and its inline images (cid: URLs) are data: URLs, as they are
// not attached.
func quotedHTML(htmls []string, images map[string]*partImage, header []string, forward bool) string {
	var b strings.Builder
	b.WriteString(`<br><div class="gmail_quote"><div dir="ltr" class="gmail_attr">`)
	for _, l := range header {
		b.WriteString(html.EscapeString(l))
		b.WriteString("<br>")
	}
	b.WriteString("</div>")
	if forward {
		b.WriteString("<br>")
	} else {
		b.WriteString(`<blockquote class="gmail_quote" style="margin:0px 0px 0px 0.8ex;border-left:1px solid rgb(204,204,204);padding-left:1ex">`)
	}
	for _, h := range htmls {
		b.WriteString(htmlBodyContents(h, images))
	}
	if !forward {
		b.WriteString("</blockquote>")
	}
	b.WriteString("</div>")
	return b.String()
}

// htmlBodyContents returns the contents of the body of the given HTML, for
// quoting it in another message (see [quotedHTML]), without its scripts
// and styles, and with its inline images of the given ones as data: URLs.
func htmlBodyContents(s string, images map[string]*partImage) string {
	doc, err := xhtml.Parse(strings.NewReader(s))
	if err != nil {
		return html.EscapeString(s)
	}
	var body *xhtml.Node
	for n := range doc.Descendants() {
		if n.Type == xhtml.ElementNode && n.DataAtom == atom.Body {
			body = n
			break
		}
	}
	if body == nil {
		return ""
	}
	var drop []*xhtml.Node
	for n := range body.Descendants() {
		if n.Type != xhtml.ElementNode {
			continue
		}
		switch n.DataAtom {
		case atom.Script, atom.Style, atom.Link, atom.Meta, atom.Title, atom.Base:
			drop = append(drop, n)
		case atom.Img:
			for i, at := range n.Attr {
				id, ok := strings.CutPrefix(at.Val, "cid:")
				if at.Key != "src" || !ok {
					continue
				}
				if im := images[id]; im != nil {
					n.Attr[i].Val = "data:" + im.contentType + ";base64," + base64.StdEncoding.EncodeToString(im.data)
				}
			}
		}
	}
	for _, n := range drop {
		n.Parent.RemoveChild(n)
	}
	var b strings.Builder
	for c := range body.ChildNodes() {
		xhtml.Render(&b, c)
	}
	return b.String()
}

// quotedHTMLOf returns the markdown of the text written in the given draft,
// before its quote of the message that it replies to or forwards, and
// whether the HTML of that message, quoted (see [quotedHTML]), is to follow
// its HTML: if the draft has it, and its quote is still at the end of its
// body, as it was put there, not edited (as for replying within it). Its
// signature is as for [htmlMarkdown].
func quotedHTMLOf(d *draft) (string, bool) {
	if d.QuoteHTML == "" || d.Quote == "" {
		return "", false
	}
	norm := func(s string) []string { // without trailing spaces and blank lines
		lines := strings.Split(strings.TrimRight(s, " \t\n"), "\n")
		for i, l := range lines {
			lines[i] = strings.TrimRight(l, " \t")
		}
		return lines
	}
	body, quote := norm(d.Body), norm(d.Quote)
	n := len(body) - len(quote)
	if n < 0 || !slices.Equal(body[n:], quote) {
		return "", false
	}
	lines := strings.Split(d.Body, "\n")[:n] // as written, with its hard line breaks
	cp := *d
	cp.Body = strings.TrimRight(strings.Join(lines, "\n"), "\n")
	return htmlMarkdown(&cp), true
}

// looksHTML returns whether the given text of a plain text part of a
// message is in fact HTML, as some senders put the HTML of a message in
// both its parts: a document that starts with a doctype or an html tag.
func looksHTML(s string) bool {
	s = strings.ToLower(strings.TrimSpace(s))
	return strings.HasPrefix(s, "<!doctype html") || strings.HasPrefix(s, "<html")
}
