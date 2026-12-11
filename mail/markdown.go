// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package mail

import (
	"cogentcore.org/core/base/fileinfo"
	"cogentcore.org/core/text/highlighting"
	_ "cogentcore.org/core/text/parse/languages/markdown"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	east "github.com/yuin/goldmark/extension/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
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

// mailMarkdown converts the markdown of the messages written to HTML (and
// tells whether it is plain, see [plainMarkdown]), with the extensions of
// GitHub markdown that people write in messages: tables, ~~strikethrough~~,
// task lists, and links of plain URLs (and www. names and addresses), so
// that a message with one is sent with HTML, with the link. The tables have
// borders, as in markdown viewers, with inline styles, which all mail
// programs show.
var mailMarkdown = goldmark.New(
	goldmark.WithExtensions(extension.GFM),
	goldmark.WithParserOptions(parser.WithASTTransformers(util.Prioritized(tableStyler{}, 1000))),
)

// tableStyler is a goldmark AST transformer that gives the tables of a
// message borders and padding, with inline styles.
type tableStyler struct{}

func (tableStyler) Transform(doc *ast.Document, reader text.Reader, pc parser.Context) {
	ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch n.(type) {
		case *east.Table:
			n.SetAttributeString("style", "border-collapse:collapse")
		case *east.TableCell:
			n.SetAttributeString("style", "border:1px solid #c0c0c0;padding:4px 8px")
		}
		return ast.WalkContinue, nil
	})
}
