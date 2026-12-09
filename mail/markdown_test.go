// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package mail

import (
	"strings"
	"testing"
	"time"

	"cogentcore.org/core/base/fileinfo"
	"cogentcore.org/core/text/lines"
	"cogentcore.org/core/text/token"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestMarkdownHighlighting tests that the markdown of the composer is
// highlighted, with its quotes styled.
func TestMarkdownHighlighting(t *testing.T) {
	ln := lines.NewLines()
	ln.SetLanguage(fileinfo.Markdown)
	ln.SetString("Hi *there*\n\n> quoted text\n")
	require.True(t, ln.Highlighter.Has, "markdown highlighted")
	quoted := func() bool {
		for _, tg := range ln.HiTags(2) {
			if tg.Token.Token == token.TextStyleUnderline {
				return true
			}
		}
		return false
	}
	assert.Eventually(t, quoted, 2*time.Second, 10*time.Millisecond, "quote styled")
}

// TestMarkdownTables tests that a message with a table (as GitHub markdown)
// is sent with HTML, with the table, with borders, as is a message with a
// plain URL, as a link.
func TestMarkdownTables(t *testing.T) {
	md := "Here:\n\n| Fund | Amount |\n|------|-------:|\n| A    | 10     |\n"
	assert.False(t, plainMarkdown(md), "a table is formatting")
	var b strings.Builder
	require.NoError(t, mailMarkdown.Convert([]byte(md), &b))
	h := b.String()
	assert.Contains(t, h, `<table style="border-collapse:collapse">`)
	assert.Contains(t, h, `<th style="border:1px solid #c0c0c0;padding:4px 8px">Fund</th>`)
	assert.Contains(t, h, `<td style="border:1px solid #c0c0c0;padding:4px 8px;text-align:right">10</td>`, "aligned")
	assert.NotContains(t, h, "|")
	assert.False(t, plainMarkdown("See https://example.com today\n"), "a plain URL is a link")
	b.Reset()
	require.NoError(t, mailMarkdown.Convert([]byte("See https://example.com/a?b=1 today\n"), &b))
	assert.Contains(t, b.String(), `<a href="https://example.com/a?b=1">https://example.com/a?b=1</a>`)
	assert.False(t, plainMarkdown("~~no~~\n"), "strikethrough")
}
