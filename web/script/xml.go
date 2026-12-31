// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package script

import (
	"encoding/xml"
	"fmt"
	"io"
	"maps"
	"regexp"
	"slices"
	"strings"

	"golang.org/x/net/html"
)

// XML documents (of DOMParser, as those of the loaders of models of
// three.js) are trees of the same nodes as those of HTML, whose elements
// have a namespace that is not that of HTML (""): "svg" and "math", as in
// HTML, and for others that of [xmlNamespace]. Their names have the prefix
// that they were written with, and keep their case.

// xmlDocumentData is the data of the document nodes of XML documents.
const xmlDocumentData = "#xml-document"

// the URIs of namespaces
const (
	htmlURI  = "http://www.w3.org/1999/xhtml"
	svgURI   = "http://www.w3.org/2000/svg"
	mathURI  = "http://www.w3.org/1998/Math/MathML"
	xlinkURI = "http://www.w3.org/1999/xlink"
	xmlURI   = "http://www.w3.org/XML/1998/namespace"
)

// xmlNamespace returns the namespace of nodes for that of the given URI.
func xmlNamespace(uri string) string {
	switch uri {
	case "":
		return "xml"
	case htmlURI:
		return ""
	case svgURI:
		return "svg"
	case mathURI:
		return "math"
	}
	return "xml:" + uri
}

// namespaceURI returns the URI of the given namespace of nodes.
func namespaceURI(ns string) string {
	switch ns {
	case "":
		return htmlURI
	case "svg":
		return svgURI
	case "math":
		return mathURI
	}
	return strings.TrimPrefix(strings.TrimPrefix(ns, "xml"), ":")
}

// isXML returns whether the given node is of an XML document, or is an
// element of a namespace that only they have.
func isXML(n *html.Node) bool {
	if strings.HasPrefix(n.Namespace, "xml") {
		return true
	}
	root := rootOf(n)
	return root.Type == html.DocumentNode && root.Data == xmlDocumentData
}

// splitName returns the prefix and the local part of the given name.
func splitName(name string) (prefix, local string) {
	if p, l, ok := strings.Cut(name, ":"); ok {
		return p, l
	}
	return "", name
}

// lookupPrefix returns the URI of the namespace that the given prefix has
// at the given node ("" for the default one), or "".
func lookupPrefix(n *html.Node, prefix string) string {
	switch prefix {
	case "xml":
		return xmlURI
	case "":
		prefix = "xmlns"
	default:
		prefix = "xmlns:" + prefix
	}
	for ; n != nil; n = n.Parent {
		for _, a := range n.Attr {
			if a.Key == prefix && a.Namespace == "" {
				return a.Val
			}
		}
	}
	return ""
}

// xmlEntity matches the definition of an entity in a document type, as
// those that Illustrator writes for the namespaces of SVG files.
var xmlEntity = regexp.MustCompile(`<!ENTITY\s+([\w.-]+)\s+(?:"([^"]*)"|'([^']*)')\s*>`)

// parseXML parses the given XML document. For one that is not well formed,
// it returns a document with a parsererror element, as browsers do.
func parseXML(s string) *html.Node {
	doc, err := parseXMLTree(s)
	if err == nil {
		return doc
	}
	doc = &html.Node{Type: html.DocumentNode, Data: xmlDocumentData}
	const uri = "http://www.mozilla.org/newlayout/xml/parsererror.xml"
	el := &html.Node{Type: html.ElementNode, Data: "parsererror", Namespace: xmlNamespace(uri), Attr: []html.Attribute{{Key: "xmlns", Val: uri}}}
	el.AppendChild(&html.Node{Type: html.TextNode, Data: "XML Parsing Error: " + err.Error()})
	doc.AppendChild(el)
	return doc
}

func parseXMLTree(s string) (*html.Node, error) {
	doc := &html.Node{Type: html.DocumentNode, Data: xmlDocumentData}
	dec := xml.NewDecoder(strings.NewReader(strings.TrimPrefix(s, "\ufeff")))
	dec.CharsetReader = func(_ string, r io.Reader) (io.Reader, error) { return r, nil } // (it is a string already)
	name := func(n xml.Name) string {
		if n.Space != "" {
			return n.Space + ":" + n.Local
		}
		return n.Local
	}
	cur, root := doc, false
	for {
		tok, err := dec.RawToken()
		if err == io.EOF {
			break
		} else if err != nil {
			return nil, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			if cur == doc && root {
				return nil, fmt.Errorf("there is more than one root element: %s", name(t.Name))
			}
			root = true
			el := &html.Node{Type: html.ElementNode, Data: name(t.Name)}
			if len(t.Attr) > 0 {
				el.Attr = make([]html.Attribute, len(t.Attr))
			}
			for i, a := range t.Attr {
				el.Attr[i] = html.Attribute{Key: name(a.Name), Val: a.Value}
			}
			cur.AppendChild(el)
			uri := lookupPrefix(el, t.Name.Space)
			if uri == "" && t.Name.Space != "" {
				return nil, fmt.Errorf("the prefix %s is not bound to a namespace", t.Name.Space)
			}
			el.Namespace = xmlNamespace(uri)
			if el.Namespace == "svg" { // as the HTML parser, for what renders it
				for i, a := range el.Attr {
					if p, l := splitName(a.Key); l == "href" && p != "" && lookupPrefix(el, p) == xlinkURI {
						el.Attr[i] = html.Attribute{Namespace: "xlink", Key: l, Val: a.Val}
					}
				}
			}
			cur = el
		case xml.EndElement:
			if cur == doc || cur.Data != name(t.Name) {
				return nil, fmt.Errorf("the end tag %s does not match", name(t.Name))
			}
			cur = cur.Parent
		case xml.CharData:
			if cur == doc {
				if strings.TrimSpace(string(t)) != "" {
					return nil, fmt.Errorf("there is text out of the root element")
				}
				continue
			}
			if l := cur.LastChild; l != nil && l.Type == html.TextNode { // (next to a CDATA section)
				l.Data += string(t)
				continue
			}
			cur.AppendChild(&html.Node{Type: html.TextNode, Data: string(t)})
		case xml.Comment:
			cur.AppendChild(&html.Node{Type: html.CommentNode, Data: string(t)})
		case xml.Directive:
			f := strings.Fields(string(t))
			if cur != doc || len(f) < 2 || f[0] != "DOCTYPE" {
				return nil, fmt.Errorf("the markup declaration is not valid")
			}
			doc.AppendChild(&html.Node{Type: html.DoctypeNode, Data: f[1]})
			for _, m := range xmlEntity.FindAllStringSubmatch(string(t), -1) {
				if dec.Entity == nil {
					dec.Entity = map[string]string{}
				}
				dec.Entity[m[1]] = m[2] + m[3]
			}
		}
	}
	if cur != doc {
		return nil, fmt.Errorf("the element %s is not closed", cur.Data)
	}
	if !root {
		return nil, fmt.Errorf("there is no root element")
	}
	return doc, nil
}

// serializeXML writes the XML of the given node. The given scope has the
// namespaces of the prefixes in what is written around it, so that those
// that it needs are declared.
func serializeXML(b *strings.Builder, n *html.Node, scope map[string]string) {
	switch n.Type {
	case html.ElementNode:
		b.WriteString("<" + n.Data)
		cloned := false
		declare := func(prefix, uri string) {
			if scope[prefix] == uri {
				return
			}
			if !cloned {
				scope, cloned = maps.Clone(scope), true
			}
			scope[prefix] = uri
		}
		for _, a := range n.Attr {
			if p, l := splitName(a.Key); a.Namespace == "" && p == "xmlns" {
				declare(l, a.Val)
			} else if a.Key == "xmlns" {
				declare("", a.Val)
			}
		}
		need := func(prefix, uri string) {
			if scope[prefix] == uri || prefix == "xml" || prefix == "xmlns" {
				return
			}
			declare(prefix, uri)
			key := "xmlns"
			if prefix != "" {
				key += ":" + prefix
			}
			b.WriteString(" " + key + `="` + escapeXML(uri, true) + `"`)
		}
		prefix, _ := splitName(n.Data)
		need(prefix, namespaceURI(n.Namespace))
		for _, a := range n.Attr {
			if a.Namespace == "xlink" {
				need("xlink", xlinkURI)
			} else if p, _ := splitName(a.Key); p != "" {
				if uri := lookupPrefix(n, p); uri != "" {
					need(p, uri)
				}
			}
		}
		for _, a := range n.Attr {
			b.WriteByte(' ')
			if a.Namespace != "" {
				b.WriteString(a.Namespace + ":")
			}
			b.WriteString(a.Key + `="` + escapeXML(a.Val, true) + `"`)
		}
		if n.FirstChild == nil {
			b.WriteString("/>")
			return
		}
		b.WriteByte('>')
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			serializeXML(b, c, scope)
		}
		b.WriteString("</" + n.Data + ">")
	case html.TextNode:
		if n.Namespace == cdataSpace {
			b.WriteString("<![CDATA[" + n.Data + "]]>")
			return
		}
		b.WriteString(escapeXML(n.Data, false))
	case html.CommentNode:
		if t, ok := strings.CutPrefix(n.Namespace, "?"); ok {
			b.WriteString("<?" + t + " " + n.Data + "?>")
			return
		}
		b.WriteString("<!--" + n.Data + "-->")
	case html.DoctypeNode:
		b.WriteString("<!DOCTYPE " + n.Data + ">")
	case html.DocumentNode:
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			serializeXML(b, c, scope)
		}
	}
}

var xmlTextEscaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")
var xmlAttrEscaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "\t", "&#9;", "\n", "&#10;", "\r", "&#13;")

func escapeXML(s string, attr bool) string {
	if attr {
		return xmlAttrEscaper.Replace(s)
	}
	return xmlTextEscaper.Replace(s)
}

// xmlSelector is a selector for XML documents: a list of those of types,
// ids, classes and attributes, with descendant and child combinators. The
// selector library is only for HTML, whose names have no case.
type xmlSelector [][]xmlCompound

// xmlCompound is a compound selector.
type xmlCompound struct {
	child bool   // it is a child of the previous one, not a descendant
	name  string // the local name, or "" for any
	attrs []xmlAttrTest
}

type xmlAttrTest struct {
	name, op, val string
}

var xmlCompoundPart = regexp.MustCompile(`^(?:\*|([#.]?)((?:[\w\x{80}-\x{10ffff}-]|\\.)+)|\[\s*((?:[\w-]|\\.)+)\s*(?:([~^$*]?=)\s*(?:"([^"]*)"|'([^']*)'|([\w-]+))\s*)?\])`)

var cssEscape = regexp.MustCompile(`\\(.)`)

// parseXMLSelector parses the given selector, returning false if it has
// parts that are not supported.
func parseXMLSelector(s string) (xmlSelector, bool) {
	var sel xmlSelector
	var chain []xmlCompound
	unescape := func(s string) string { return cssEscape.ReplaceAllString(s, "$1") }
	s = strings.TrimSpace(s)
	for {
		c, start := xmlCompound{}, s
		if s != "" && s[0] == '>' && len(chain) > 0 {
			c.child = true
			s = strings.TrimSpace(s[1:])
			start = s
		}
		for {
			m := xmlCompoundPart.FindStringSubmatch(s)
			if m == nil {
				break
			}
			switch {
			case m[3] != "":
				c.attrs = append(c.attrs, xmlAttrTest{unescape(m[3]), m[4], m[5] + m[6] + m[7]})
			case m[1] == "#":
				c.attrs = append(c.attrs, xmlAttrTest{"id", "=", unescape(m[2])})
			case m[1] == ".":
				c.attrs = append(c.attrs, xmlAttrTest{"class", "~=", unescape(m[2])})
			case len(s) != len(start):
				return nil, false // a type is first
			default:
				c.name = unescape(m[2])
			}
			s = s[len(m[0]):]
		}
		if len(s) == len(start) {
			return nil, false
		}
		chain = append(chain, c)
		rest := strings.TrimSpace(s)
		if rest == "" || rest[0] == ',' {
			sel = append(sel, chain)
			chain = nil
			if rest == "" {
				return sel, true
			}
			rest = strings.TrimSpace(rest[1:])
		} else if len(rest) == len(s) && rest[0] != '>' {
			return nil, false
		}
		s = rest
	}
}

func (c *xmlCompound) match(n *html.Node) bool {
	if n == nil || n.Type != html.ElementNode {
		return false
	}
	if c.name != "" && n.Data != c.name {
		if _, l := splitName(n.Data); l != c.name {
			return false
		}
	}
	for _, t := range c.attrs {
		if !slices.ContainsFunc(n.Attr, func(a html.Attribute) bool {
			if a.Key != t.name {
				return false
			}
			switch t.op {
			case "=":
				return a.Val == t.val
			case "~=":
				return slices.Contains(strings.Fields(a.Val), t.val)
			case "^=":
				return t.val != "" && strings.HasPrefix(a.Val, t.val)
			case "$=":
				return t.val != "" && strings.HasSuffix(a.Val, t.val)
			case "*=":
				return t.val != "" && strings.Contains(a.Val, t.val)
			}
			return true
		}) {
			return false
		}
	}
	return true
}

// Match returns whether the selector matches the given element.
func (sel xmlSelector) Match(n *html.Node) bool {
	return slices.ContainsFunc(sel, func(chain []xmlCompound) bool { return matchXMLChain(chain, n) })
}

func matchXMLChain(chain []xmlCompound, n *html.Node) bool {
	last := &chain[len(chain)-1]
	if !last.match(n) {
		return false
	}
	if len(chain) == 1 {
		return true
	}
	for p := n.Parent; p != nil; p = p.Parent {
		if matchXMLChain(chain[:len(chain)-1], p) {
			return true
		}
		if last.child {
			return false
		}
	}
	return false
}
