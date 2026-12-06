// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package mail

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestHTMLPlainText(t *testing.T) {
	// as the Mail app of the iPhone sends a reply, with no plain text part
	h := `<html><head><meta http-equiv="content-type" content="text/html; charset=utf-8"><style>p {}</style></head>` +
		`<body dir="auto">Yep - where do I go?<div><br></div><div>Cheers,</div><div>Sam&nbsp;<b>B</b></div>` +
		`<div dir="ltr"><br><blockquote type="cite">On Dec 2, 2026, at 4:00 PM, Craig wrote:<br><br></blockquote></div>` +
		`<blockquote type="cite"><div dir="ltr"><p>Still <i>available</i>?</p><ul><li>one</li><li>two</li></ul>` +
		`<blockquote>older</blockquote></div></blockquote></body></html>`
	want := "Yep - where do I go?\n\nCheers,\nSam B\n\n> On Dec 2, 2026, at 4:00 PM, Craig wrote:\n>\n" +
		"> Still available?\n>\n> - one\n> - two\n>\n> > older"
	assert.Equal(t, want, htmlPlainText(h))

	assert.Equal(t, "a b\nc", htmlPlainText("<pre>a b\nc</pre>"))
	assert.Equal(t, "", htmlPlainText("<div><br></div>"))
}
