// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package mail

import (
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
