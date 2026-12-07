// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package mail

import (
	"cogentcore.org/core/base/fileinfo"
	"cogentcore.org/core/text/highlighting"
	_ "cogentcore.org/core/text/parse/languages/markdown"
)

// The markdown of the composer (and the other markdown editors) is
// highlighted by the markdown language of parse, which styles quotes,
// emphasis, lists and code; it is the only language that uses parse.
func init() {
	highlighting.UseParse = true
	highlighting.ParseFilter = func(known fileinfo.Known) bool {
		return known == fileinfo.Markdown
	}
}
