// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package mail

import (
	"strings"

	"golang.org/x/net/html"
)

// htmlPlainText returns the plain text of the given HTML of a message that
// has no plain text part, as the Mail app of the iPhone sends, to quote it
// in a reply or edit it as a draft: its lines, with a blank line between
// paragraphs, "- " in front of the items of lists, and "> " in front of
// the lines of each blockquote (as the quoted messages that it replies to),
// without its tags, scripts, and styles.
func htmlPlainText(s string) string {
	z := html.NewTokenizer(strings.NewReader(s))
	var lines []string
	var line strings.Builder
	level := 0 // of blockquotes
	skip := 0  // in scripts, styles, and titles
	pre := 0
	prefix := func() string {
		return strings.Repeat("> ", level)
	}
	// end ends the line, if it has text, or always if force
	end := func(force bool) {
		text := strings.TrimRight(line.String(), " ")
		line.Reset()
		if text == "" && !force {
			return
		}
		lines = append(lines, strings.TrimRight(prefix()+text, " "))
	}
	// blank ends the line and adds a blank line, unless there is one
	blank := func() {
		end(false)
		if n := len(lines); n > 0 && strings.Trim(lines[n-1], "> ") != "" {
			lines = append(lines, strings.TrimRight(prefix(), " "))
		}
	}
	for {
		tt := z.Next()
		switch tt {
		case html.ErrorToken:
			end(false)
			for len(lines) > 0 && strings.Trim(lines[len(lines)-1], "> ") == "" {
				lines = lines[:len(lines)-1]
			}
			return strings.Join(lines, "\n")
		case html.StartTagToken, html.EndTagToken, html.SelfClosingTagToken:
			name, _ := z.TagName()
			start := tt != html.EndTagToken
			switch string(name) {
			case "script", "style", "title", "head":
				if tt == html.StartTagToken {
					skip++
				} else if tt == html.EndTagToken && skip > 0 {
					skip--
				}
			case "br":
				end(true)
			case "p", "h1", "h2", "h3", "h4", "h5", "h6", "table", "ul", "ol", "hr":
				blank()
			case "div", "tr", "li":
				end(false)
				if start && string(name) == "li" {
					line.WriteString("- ")
				}
			case "td", "th":
				if !start {
					line.WriteString(" ")
				}
			case "pre":
				blank()
				if tt == html.StartTagToken {
					pre++
				} else if tt == html.EndTagToken && pre > 0 {
					pre--
				}
			case "blockquote":
				blank()
				if tt == html.StartTagToken {
					level++
				} else if tt == html.EndTagToken && level > 0 {
					level--
				}
			}
		case html.TextToken:
			if skip > 0 {
				continue
			}
			text := strings.ReplaceAll(string(z.Text()), " ", " ")
			if pre > 0 {
				for i, l := range strings.Split(text, "\n") {
					if i > 0 {
						end(true)
					}
					line.WriteString(l)
				}
				continue
			}
			// spaces between words, as in the HTML, but not at the start
			space := func() {
				if line.Len() > 0 && !strings.HasSuffix(line.String(), " ") {
					line.WriteString(" ")
				}
			}
			words := strings.Fields(text)
			if len(words) == 0 {
				space()
				continue
			}
			if strings.TrimLeft(text, " \t\r\n") != text {
				space()
			}
			line.WriteString(strings.Join(words, " "))
			if strings.TrimRight(text, " \t\r\n") != text {
				line.WriteString(" ")
			}
		}
	}
}
