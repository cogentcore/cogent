// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package script

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"log/slog"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"cogentcore.org/core/math32"
	"github.com/andybalholm/cascadia"
	"github.com/dop251/goja"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// nodeIDs gives each node that the scripts use an id, which the prelude
// wraps in a JavaScript object (one for each node).
type nodeIDs struct {
	ids   map[*html.Node]int
	nodes []*html.Node
}

func (ni *nodeIDs) init() {
	ni.ids = map[*html.Node]int{}
	ni.nodes = []*html.Node{nil} // id 0 is no node
}

// id returns the id of the given node, or 0 for nil.
func (ni *nodeIDs) id(n *html.Node) int {
	if n == nil {
		return 0
	}
	if id, ok := ni.ids[n]; ok {
		return id
	}
	id := len(ni.nodes)
	ni.nodes = append(ni.nodes, n)
	ni.ids[n] = id
	return id
}

// node returns the node of the given id, or nil.
func (ni *nodeIDs) node(id int) *html.Node {
	if id <= 0 || id >= len(ni.nodes) {
		return nil
	}
	return ni.nodes[id]
}

// fragmentData is the data of the document nodes that are document
// fragments (as made by createDocumentFragment).
const fragmentData = "#document-fragment"

// changed records that the children of the given node have changed (as
// nodes added to it, or its text), so that the page is rendered again at
// the end of the task (see [Options.Reread]); all of it if n is nil.
func (e *Engine) changed(n *html.Node) {
	e.recordChange(n, false)
}

// selfChanged records that the given element has changed itself (as its
// attributes that do not only select it in style rules, or the listeners
// of its events), so that the page is rendered again at the end of the
// task (see [Options.Reread]).
func (e *Engine) selfChanged(n *html.Node) {
	e.recordChange(n, true)
}

// recordChange records a change of the given node, of itself if self is
// set, or of its children (see [Engine.changed]).
func (e *Engine) recordChange(n *html.Node, self bool) {
	e.domChanges++
	// a change in a shadow root (which is not rendered itself) is one of
	// its host, as it can change which children of the host are rendered
	// (as the slots of the menus of MDN, which open them)
	for root := rootOf(n); root != nil && root != e.doc; root = rootOf(n) {
		host := e.shadowHosts[root]
		if host == nil {
			break
		}
		n, self = host, false
	}
	if n == nil || connected(n, e.doc) {
		e.dirty = true
		list := &e.childNodes
		if self {
			list = &e.selfNodes
		} else if n != nil {
			if e.childEdits == nil {
				e.childEdits = map[*html.Node]int{}
			}
			e.childEdits[n]++
		}
		if n == nil || len(*list) >= maxChangedNodes {
			e.whole = true
			if n == nil {
				e.wholeWhy = "a change of the document"
			} else {
				e.wholeWhy = fmt.Sprintf("more than %d changed elements", maxChangedNodes)
			}
		} else if !slices.Contains(*list, n) {
			*list = append(*list, n)
		}
		if n != nil && len(e.changedNodes) < maxChangedNodes {
			e.changedNodes = append(e.changedNodes, n)
		} else {
			e.changedNodes = append(e.changedNodes, e.doc) // all of it
		}
	}
}

// styleChanged records that an attribute or a state of the given element
// that selects it in style rules has changed (see [restyledAttr]), so that
// it is restyled at the end of the task, or that it has changed as
// [Engine.changed] does, if it can not be.
func (e *Engine) styleChanged(n *html.Node) {
	if n == nil || n.Type != html.ElementNode || e.opts.Restyle == nil || rootOf(n) != e.doc || len(e.styled) >= maxChangedNodes {
		e.changed(n) // (as one in a shadow root, which is of its host)
		return
	}
	if !connected(n, e.doc) {
		return
	}
	if !slices.Contains(e.styled, n) {
		e.styled = append(e.styled, n)
	}
	if len(e.changedNodes) < maxChangedNodes {
		e.changedNodes = append(e.changedNodes, n)
	}
}

// restyledAttr returns whether a change of the given attribute only
// changes the styles of the elements (see [Options.Restyle]): the style
// and class attributes, and those of data and ARIA, which select them in
// style rules, and are not otherwise read.
func restyledAttr(name string) bool {
	return name == "style" || name == "class" || strings.HasPrefix(name, "data-") || strings.HasPrefix(name, "aria-")
}

// attrChanged records that the given attribute of the given element has
// changed.
func (e *Engine) attrChanged(n *html.Node, name string) {
	if restyledAttr(name) {
		e.styleChanged(n)
	} else {
		e.selfChanged(n)
	}
}

// rendered returns whether the given node may be rendered, so that adding
// or removing it changes the page: not a comment, nor a script or another
// element that is never shown (as those that scripts add to the head to
// load more scripts).
func rendered(n *html.Node) bool {
	switch n.Type {
	case html.CommentNode, html.DoctypeNode:
		return false
	case html.ElementNode:
		switch n.Data {
		case "script", "meta", "template", "noscript":
			return false
		case "link":
			rel, _ := attr(n, "rel")
			return strings.Contains(strings.ToLower(rel), "stylesheet")
		}
	}
	return true
}

// insertedAlone records that the given element was inserted alone into
// the given parent (see [Engine.cancelInsert]).
func (e *Engine) insertedAlone(k, parent *html.Node) {
	if e.inserted == nil {
		e.inserted = map[*html.Node]*html.Node{}
	}
	e.inserted[k] = parent
}

// cancelInsert returns whether the given element, which is being removed
// from its parent, was inserted alone into it since the page was last
// rendered, so that its removal undoes the change of the children of
// the parent that its insertion recorded (if nothing else changed them,
// the parent is not read again; see [Engine.netChanges]).
func (e *Engine) cancelInsert(k *html.Node) bool {
	p, ok := e.inserted[k]
	if !ok || p != k.Parent || e.childEdits == nil {
		return false
	}
	delete(e.inserted, k)
	e.childEdits[p]--
	return true
}

// netChanges returns the given changed nodes without those that are not
// in the document anymore (whose removal is a change of their parent, if
// rendered), and those whose children are as they were (see
// [Engine.cancelInsert]).
func (e *Engine) netChanges(nodes []*html.Node) []*html.Node {
	return slices.DeleteFunc(nodes, func(n *html.Node) bool {
		if c, ok := e.childEdits[n]; ok && c <= 0 {
			return true
		}
		return n != nil && !connected(n, e.doc)
	})
}

// maxChangedNodes is the number of changed nodes that are recorded (see
// [Engine.changedAround]), beyond which the whole document has changed.
const maxChangedNodes = 1000

// changedAround returns whether the given node, or a node that it is in
// or that is in it, has changed since the page was last rendered, which
// can change the box of its element (its size and position in it).
func (e *Engine) changedAround(n *html.Node) bool {
	for _, c := range e.changedNodes {
		if contains(c, n) || contains(n, c) {
			return true
		}
	}
	return false
}

// contains returns whether the given node is a or is in it.
func contains(a, n *html.Node) bool {
	for ; n != nil; n = n.Parent {
		if n == a {
			return true
		}
	}
	return false
}

// rootOf returns the root of the tree that the given node is in, or nil.
func rootOf(n *html.Node) *html.Node {
	if n == nil {
		return nil
	}
	for n.Parent != nil {
		n = n.Parent
	}
	return n
}

// connected returns whether the given node is in the given document.
func connected(n, doc *html.Node) bool {
	for ; n != nil; n = n.Parent {
		if n == doc {
			return true
		}
	}
	return false
}

// defineDOM defines the Go functions of the DOM on __dom (e.jsDOM),
// which the prelude uses.
func (e *Engine) defineDOM() {
	vm := e.vm
	d := e.jsDOM
	ni := &e.nodes
	node := func(v goja.Value) *html.Node { return ni.node(int(v.ToInteger())) }
	id := func(n *html.Node) goja.Value { return vm.ToValue(ni.id(n)) }
	set := func(name string, f func(call goja.FunctionCall) goja.Value) {
		d.Set(name, e.native(name, f))
	}
	arg := func(call goja.FunctionCall, i int) goja.Value { return call.Argument(i) }
	str := func(call goja.FunctionCall, i int) string { return call.Argument(i).String() }
	syntaxError := func(msg string) *goja.Object {
		return vm.NewGoError(&domException{name: "SyntaxError", msg: msg})
	}
	compile := func(sel string, n *html.Node) cascadia.Matcher {
		if isXML(n) {
			if x, ok := parseXMLSelector(sel); ok {
				return x
			}
		}
		g, err := cascadia.ParseGroup(sel)
		if err != nil && (strings.Contains(sel, ":is(") || strings.Contains(sel, ":where(")) {
			if rg, rerr := cascadia.ParseGroup(rewriteIsWhere(sel)); rerr == nil {
				g, err = rg, nil
			}
		}
		if err != nil {
			// the brackets and parentheses that are open at the end are
			// closed, as in CSS (as for '[class^="x"')
			if closed := closeSelector(sel); closed != sel {
				g, err = cascadia.ParseGroup(closed)
			}
		}
		if err != nil {
			panic(syntaxError("'" + sel + "' is not a valid selector"))
		}
		return g
	}

	set("doc", func(call goja.FunctionCall) goja.Value { return id(e.doc) })
	set("type", func(call goja.FunctionCall) goja.Value {
		n := node(arg(call, 0))
		if n == nil {
			return vm.ToValue(0)
		}
		switch n.Type {
		case html.ElementNode:
			return vm.ToValue(1)
		case html.TextNode:
			if n.Namespace == cdataSpace {
				return vm.ToValue(4)
			}
			return vm.ToValue(3)
		case html.CommentNode:
			if strings.HasPrefix(n.Namespace, "?") {
				return vm.ToValue(7)
			}
			return vm.ToValue(8)
		case html.DocumentNode:
			if n.Data == fragmentData {
				return vm.ToValue(11)
			}
			return vm.ToValue(9)
		case html.DoctypeNode:
			return vm.ToValue(10)
		}
		return vm.ToValue(0)
	})
	// ns returns the namespace of the element ("svg" or "math" for foreign
	// elements, otherwise "").
	set("ns", func(call goja.FunctionCall) goja.Value {
		n := node(arg(call, 0))
		if n == nil {
			return vm.ToValue("")
		}
		return vm.ToValue(n.Namespace)
	})
	// attrName returns the given name of an attribute of the given node:
	// lowercase for HTML elements, and as it is for foreign (SVG) ones,
	// as the DOM does (as for viewBox).
	attrName := func(n *html.Node, name string) string {
		if n.Namespace != "" {
			return name
		}
		return strings.ToLower(name)
	}
	set("name", func(call goja.FunctionCall) goja.Value {
		n := node(arg(call, 0))
		if n == nil {
			return vm.ToValue("")
		}
		return vm.ToValue(n.Data)
	})
	rel := func(f func(n *html.Node) *html.Node) func(call goja.FunctionCall) goja.Value {
		return func(call goja.FunctionCall) goja.Value {
			n := node(arg(call, 0))
			if n == nil {
				return vm.ToValue(0)
			}
			return id(f(n))
		}
	}
	set("parent", rel(func(n *html.Node) *html.Node { return n.Parent }))
	set("first", rel(func(n *html.Node) *html.Node { return n.FirstChild }))
	set("last", rel(func(n *html.Node) *html.Node { return n.LastChild }))
	set("next", rel(func(n *html.Node) *html.Node { return n.NextSibling }))
	set("prev", rel(func(n *html.Node) *html.Node { return n.PrevSibling }))
	set("children", func(call goja.FunctionCall) goja.Value {
		n := node(arg(call, 0))
		var ids []any
		if n != nil {
			for c := n.FirstChild; c != nil; c = c.NextSibling {
				ids = append(ids, ni.id(c))
			}
		}
		return vm.NewArray(ids...)
	})
	set("attr", func(call goja.FunctionCall) goja.Value {
		n := node(arg(call, 0))
		if n == nil {
			return goja.Null()
		}
		name := attrName(n, str(call, 1))
		for _, a := range n.Attr {
			if a.Key == name {
				return vm.ToValue(a.Val)
			}
		}
		return goja.Null()
	})
	set("setAttr", func(call goja.FunctionCall) goja.Value {
		n := node(arg(call, 0))
		if n == nil {
			return goja.Undefined()
		}
		name, val := attrName(n, str(call, 1)), str(call, 2)
		defer e.canvasResized(n, name)
		for i, a := range n.Attr {
			if a.Key == name {
				if a.Val != val {
					n.Attr[i].Val = val
					e.indexAttr(n, name)
					e.attrChanged(n, name)
				}
				return goja.Undefined()
			}
		}
		n.Attr = append(n.Attr, html.Attribute{Key: name, Val: val})
		e.indexAttr(n, name)
		e.attrChanged(n, name)
		return goja.Undefined()
	})
	set("removeAttr", func(call goja.FunctionCall) goja.Value {
		n := node(arg(call, 0))
		if n == nil {
			return goja.Undefined()
		}
		name := attrName(n, str(call, 1))
		for i, a := range n.Attr {
			if a.Key == name {
				n.Attr = append(n.Attr[:i], n.Attr[i+1:]...)
				e.attrChanged(n, name)
				e.canvasResized(n, name)
				break
			}
		}
		return goja.Undefined()
	})
	set("attrs", func(call goja.FunctionCall) goja.Value {
		n := node(arg(call, 0))
		var kv []any
		if n != nil {
			for _, a := range n.Attr {
				kv = append(kv, a.Key, a.Val)
			}
		}
		return vm.NewArray(kv...)
	})
	set("data", func(call goja.FunctionCall) goja.Value {
		n := node(arg(call, 0))
		if n == nil {
			return vm.ToValue("")
		}
		return vm.ToValue(n.Data)
	})
	set("setData", func(call goja.FunctionCall) goja.Value {
		n := node(arg(call, 0))
		if n != nil && (n.Type == html.TextNode || n.Type == html.CommentNode) {
			if s := str(call, 1); s != n.Data {
				n.Data = s
				e.changed(n)
			}
		}
		return goja.Undefined()
	})
	// domChanges is the number of changes of the document so far, with
	// which the prelude keeps what it derives from it until it changes
	// (as the rules of style sheets)
	set("domChanges", func(call goja.FunctionCall) goja.Value {
		return vm.ToValue(e.domChanges)
	})
	set("text", func(call goja.FunctionCall) goja.Value {
		return vm.ToValue(textContent(node(arg(call, 0))))
	})
	set("setText", func(call goja.FunctionCall) goja.Value {
		n := node(arg(call, 0))
		if n == nil {
			return goja.Undefined()
		}
		if n.Type == html.TextNode || n.Type == html.CommentNode {
			n.Data = str(call, 1)
		} else {
			removeChildren(n)
			if s := str(call, 1); s != "" {
				n.AppendChild(&html.Node{Type: html.TextNode, Data: s})
			}
		}
		e.changed(n)
		return goja.Undefined()
	})
	// create creates an element with the given name, in the given
	// namespace ("svg", "math" or one of [xmlNamespace], whose names keep
	// their case, as linearGradient, or "" for HTML).
	set("create", func(call goja.FunctionCall) goja.Value {
		tag, ns := str(call, 0), str(call, 1)
		if ns != "svg" && ns != "math" && !strings.HasPrefix(ns, "xml") {
			ns = ""
			tag = strings.ToLower(tag)
		}
		return id(&html.Node{Type: html.ElementNode, Data: tag, Namespace: ns, DataAtom: atom.Lookup([]byte(strings.ToLower(tag)))})
	})
	set("createText", func(call goja.FunctionCall) goja.Value {
		n := &html.Node{Type: html.TextNode, Data: str(call, 0)}
		if arg(call, 1).ToBoolean() {
			n.Namespace = cdataSpace
		}
		return id(n)
	})
	// createComment returns a new comment, or a processing instruction if
	// it is given a target.
	set("createComment", func(call goja.FunctionCall) goja.Value {
		n := &html.Node{Type: html.CommentNode, Data: str(call, 0)}
		if t := arg(call, 1); !goja.IsUndefined(t) {
			n.Namespace = "?" + t.String()
		}
		return id(n)
	})
	// target returns the target of a processing instruction.
	set("target", func(call goja.FunctionCall) goja.Value {
		n := node(arg(call, 0))
		if n == nil {
			return vm.ToValue("")
		}
		return vm.ToValue(strings.TrimPrefix(n.Namespace, "?"))
	})
	set("createDoctype", func(call goja.FunctionCall) goja.Value {
		return id(&html.Node{Type: html.DoctypeNode, Data: str(call, 0),
			Attr: []html.Attribute{{Key: "public", Val: str(call, 1)}, {Key: "system", Val: str(call, 2)}}})
	})
	// named returns the element that is the property of the window with the
	// given name, if any (see [Engine.namedElement]).
	set("named", func(call goja.FunctionCall) goja.Value {
		return id(e.namedElement(str(call, 0)))
	})
	// setShadow records the shadow root (a fragment) of the given host.
	set("setShadow", func(call goja.FunctionCall) goja.Value {
		if host, root := node(arg(call, 0)), node(arg(call, 1)); host != nil && root != nil {
			e.shadowRoots[host] = root
			e.shadowHosts[root] = host
		}
		return goja.Undefined()
	})
	set("createFragment", func(call goja.FunctionCall) goja.Value {
		return id(&html.Node{Type: html.DocumentNode, Data: fragmentData})
	})
	set("insert", func(call goja.FunctionCall) goja.Value {
		parent, child, before := node(arg(call, 0)), node(arg(call, 1)), node(arg(call, 2))
		if parent == nil || child == nil {
			return goja.Undefined()
		}
		if before != nil && before.Parent != parent {
			panic(vm.NewGoError(&domException{name: "NotFoundError", msg: "the node before which to insert is not a child of this node"}))
		}
		for p := parent; p != nil; p = p.Parent {
			if p == child {
				panic(vm.NewGoError(&domException{name: "HierarchyRequestError", msg: "the new child contains the parent"}))
			}
		}
		if err := checkInsert(parent, child, before, node(arg(call, 3))); err != nil {
			panic(vm.NewGoError(err))
		}
		var kids []*html.Node
		if child.Type == html.DocumentNode && child.Data == fragmentData {
			for c := child.FirstChild; c != nil; c = c.NextSibling {
				kids = append(kids, c)
			}
		} else {
			kids = []*html.Node{child}
		}
		shown := false
		for _, k := range kids {
			if k == before {
				continue
			}
			shown = shown || rendered(k)
			if k.Parent != nil {
				if rendered(k) && !e.cancelInsert(k) {
					e.changed(k.Parent)
				}
				k.Parent.RemoveChild(k)
			}
			parent.InsertBefore(k, before)
			e.indexNames(k)
		}
		if shown {
			e.changed(parent)
			if len(kids) == 1 && e.childEdits[parent] > 0 {
				e.insertedAlone(kids[0], parent)
			}
		}
		for _, k := range kids {
			e.runInserted(k, true)
		}
		return goja.Undefined()
	})
	set("remove", func(call goja.FunctionCall) goja.Value {
		n := node(arg(call, 0))
		if n != nil && n.Parent != nil {
			if rendered(n) && !e.cancelInsert(n) {
				e.changed(n.Parent)
			}
			n.Parent.RemoveChild(n)
		}
		return goja.Undefined()
	})
	set("clone", func(call goja.FunctionCall) goja.Value {
		n := node(arg(call, 0))
		if n == nil {
			return vm.ToValue(0)
		}
		return id(cloneNode(n, arg(call, 1).ToBoolean()))
	})
	set("inner", func(call goja.FunctionCall) goja.Value {
		n := node(arg(call, 0))
		var b bytes.Buffer
		if n != nil {
			serializeChildren(&b, n)
		}
		return vm.ToValue(b.String())
	})
	set("outer", func(call goja.FunctionCall) goja.Value {
		n := node(arg(call, 0))
		var b bytes.Buffer
		if n != nil {
			serialize(&b, n)
		}
		return vm.ToValue(b.String())
	})
	set("setInner", func(call goja.FunctionCall) goja.Value {
		n := node(arg(call, 0))
		if n == nil {
			return goja.Undefined()
		}
		kids := e.parseFragment(str(call, 1), n)
		removeChildren(n)
		for _, k := range kids {
			n.AppendChild(k)
			e.indexNames(k)
		}
		e.changed(n)
		return goja.Undefined()
	})
	// parse parses the given HTML in the context of the given element,
	// into a new fragment, whose id it returns.
	set("parse", func(call goja.FunctionCall) goja.Value {
		ctx := node(arg(call, 1))
		frag := &html.Node{Type: html.DocumentNode, Data: fragmentData}
		for _, k := range e.parseFragment(str(call, 0), ctx) {
			frag.AppendChild(k)
		}
		return id(frag)
	})
	set("parseDocument", func(call goja.FunctionCall) goja.Value {
		doc, err := html.Parse(strings.NewReader(str(call, 0)))
		if err != nil {
			return vm.ToValue(0)
		}
		return id(doc)
	})
	// parseXML parses the given XML document, and toXML returns the XML of
	// the given node.
	set("parseXML", func(call goja.FunctionCall) goja.Value {
		return id(parseXML(str(call, 0)))
	})
	set("toXML", func(call goja.FunctionCall) goja.Value {
		var b strings.Builder
		if n := node(arg(call, 0)); n != nil {
			serializeXML(&b, n, map[string]string{"": ""})
		}
		return vm.ToValue(b.String())
	})
	set("isXML", func(call goja.FunctionCall) goja.Value {
		n := node(arg(call, 0))
		return vm.ToValue(n != nil && isXML(n))
	})
	// nsURI returns the URI of the namespace of the given element.
	set("nsURI", func(call goja.FunctionCall) goja.Value {
		if n := node(arg(call, 0)); n != nil && n.Namespace != "xml" {
			return vm.ToValue(namespaceURI(n.Namespace))
		}
		return goja.Null()
	})
	// prefixURI returns the URI that the given prefix has at the given node.
	set("prefixURI", func(call goja.FunctionCall) goja.Value {
		if uri := lookupPrefix(node(arg(call, 0)), str(call, 1)); uri != "" {
			return vm.ToValue(uri)
		}
		return goja.Null()
	})
	// byTag returns the elements in the given node with the given name, or,
	// if a URI is given, with that local name in its namespace ("*" is any).
	set("byTag", func(call goja.FunctionCall) goja.Value {
		n, name := node(arg(call, 0)), str(call, 1)
		uri, byURI := "", !goja.IsUndefined(arg(call, 2))
		if byURI && !goja.IsNull(arg(call, 2)) {
			uri = str(call, 2)
		}
		lower := strings.ToLower(name)
		var ids []any
		if n != nil {
			walk(n, func(c *html.Node) bool {
				if c == n || c.Type != html.ElementNode {
					return true
				}
				ok := name == "*"
				if byURI {
					_, l := splitName(c.Data)
					ok = (ok || l == name) && (uri == "*" || namespaceURI(c.Namespace) == uri)
				} else if !ok {
					ok = c.Data == name || c.Namespace == "" && c.Data == lower
				}
				if ok {
					ids = append(ids, ni.id(c))
				}
				return true
			})
		}
		return vm.NewArray(ids...)
	})
	set("query", func(call goja.FunctionCall) goja.Value {
		n := node(arg(call, 0))
		if n == nil {
			return vm.ToValue(0)
		}
		defer scoped(n)()
		sel := compile(scopeSelector(str(call, 1), n), n)
		var found *html.Node
		walk(n, func(c *html.Node) bool {
			if c != n && c.Type == html.ElementNode && sel.Match(c) {
				found = c
				return false
			}
			return true
		})
		return id(found)
	})
	set("queryAll", func(call goja.FunctionCall) goja.Value {
		n := node(arg(call, 0))
		var ids []any
		if n != nil {
			defer scoped(n)()
			sel := compile(scopeSelector(str(call, 1), n), n)
			walk(n, func(c *html.Node) bool {
				if c != n && c.Type == html.ElementNode && sel.Match(c) {
					ids = append(ids, ni.id(c))
				}
				return true
			})
		}
		return vm.NewArray(ids...)
	})
	set("matches", func(call goja.FunctionCall) goja.Value {
		n := node(arg(call, 0))
		if n == nil || n.Type != html.ElementNode {
			return vm.ToValue(false)
		}
		defer scoped(n)()
		return vm.ToValue(compile(scopeSelector(str(call, 1), n), n).Match(n))
	})
	set("byId", func(call goja.FunctionCall) goja.Value {
		n := node(arg(call, 0))
		want := str(call, 1)
		var found *html.Node
		if n != nil {
			walk(n, func(c *html.Node) bool {
				if c.Type == html.ElementNode {
					for _, a := range c.Attr {
						if a.Key == "id" && a.Val == want {
							found = c
							return false
						}
					}
				}
				return true
			})
		}
		return id(found)
	})
	set("computed", func(call goja.FunctionCall) goja.Value {
		n := node(arg(call, 0))
		if n == nil || e.opts.ComputedStyle == nil {
			return vm.ToValue("")
		}
		if !e.lockTask() {
			return vm.ToValue("")
		}
		return vm.ToValue(e.opts.ComputedStyle(n, str(call, 1)))
	})
	set("focus", func(call goja.FunctionCall) goja.Value {
		// the element that a script focused, whose widget gets the focus
		// when the page is rendered (see Engine.TakeFocus)
		n := node(arg(call, 0))
		e.keyFocus.Store(nil)
		if n == nil { // it lost the focus
			return goja.Undefined()
		}
		if arg(call, 1).ToBoolean() {
			e.keyFocus.Store(n)
			if e.opts.FocusKeys != nil {
				// it has no widget to render: see Engine.focusKeys
				e.focusRequest, e.keysRequest = nil, true
				return goja.Undefined()
			}
		}
		e.focusRequest = n
		e.dirty = true
		return goja.Undefined()
	})
	set("rect", func(call goja.FunctionCall) goja.Value {
		n := node(arg(call, 0))
		if n == nil || e.opts.Layout == nil || !e.lockTask() {
			return goja.Null()
		}
		// The page is rendered first if the element may have changed
		// (and otherwise its box as last rendered is current), as
		// rendering a page is costly and scripts get boxes often.
		if e.needsRender() && e.changedAround(n) && !e.throttleLayout() {
			e.renderIfDirty(nil, nil) // the lock is held by the task
		}
		x, y, w, h, ok := e.opts.Layout(n)
		if !ok && e.needsRender() {
			e.renderIfDirty(nil, nil) // as for an element that has no box yet
			x, y, w, h, ok = e.opts.Layout(n)
		}
		if !ok {
			return goja.Null()
		}
		return vm.NewArray(x, y, w, h)
	})
	// rectNow returns the box of the given element as rect does, but as
	// of the last render, without rendering the page for its changes (as
	// for IntersectionObserver, which browsers update as they render),
	// or null if it has none yet.
	set("rectNow", func(call goja.FunctionCall) goja.Value {
		n := node(arg(call, 0))
		if n == nil || e.opts.Layout == nil || !e.lockTask() {
			return goja.Null()
		}
		x, y, w, h, ok := e.opts.Layout(n)
		if !ok {
			return goja.Null()
		}
		return vm.NewArray(x, y, w, h)
	})
	set("elementAt", func(call goja.FunctionCall) goja.Value {
		if e.opts.ElementAt == nil || !e.lockTask() {
			return goja.Null()
		}
		if e.needsRender() && !e.throttleLayout() {
			e.renderIfDirty(nil, nil) // as for rect (the lock is held by the task)
		}
		n := e.opts.ElementAt(float32(call.Argument(0).ToFloat()), float32(call.Argument(1).ToFloat()))
		if n == nil {
			return goja.Null()
		}
		return id(n)
	})
	set("viewport", func(call goja.FunctionCall) goja.Value {
		w, h := float32(1024), float32(768)
		if e.opts.Viewport != nil && e.lockTask() {
			w, h = e.opts.Viewport()
		}
		return vm.NewArray(w, h)
	})
	set("pixelRatio", func(call goja.FunctionCall) goja.Value {
		if e.opts.PixelRatio == nil {
			return vm.ToValue(1)
		}
		return vm.ToValue(e.opts.PixelRatio())
	})
	// scroll returns the scroll position of the page and its size.
	set("scroll", func(call goja.FunctionCall) goja.Value {
		var x, y, w, h float32
		if e.opts.Scroll != nil {
			x, y, w, h = e.opts.Scroll()
		}
		return vm.NewArray(x, y, w, h)
	})
	set("mediaMatches", func(call goja.FunctionCall) goja.Value {
		if e.opts.MediaMatches == nil {
			return vm.ToValue(false)
		}
		return vm.ToValue(e.opts.MediaMatches(str(call, 0)))
	})
	set("tracing", func(call goja.FunctionCall) goja.Value {
		return vm.ToValue(e.tracing())
	})
	set("log", func(call goja.FunctionCall) goja.Value {
		level := slog.LevelInfo
		switch str(call, 0) {
		case "error":
			level = slog.LevelError
		case "warn":
			level = slog.LevelWarn
		case "debug":
			level = slog.LevelDebug
		}
		e.logf(level, "%s", str(call, 1))
		return goja.Undefined()
	})
	set("setTimer", func(call goja.FunctionCall) goja.Value {
		return vm.ToValue(e.setTimer(arg(call, 0).ToFloat(), arg(call, 1).ToBoolean()))
	})
	set("clearTimer", func(call goja.FunctionCall) goja.Value {
		e.clearTimer(int(arg(call, 0).ToInteger()))
		return goja.Undefined()
	})
	set("btoa", func(call goja.FunctionCall) goja.Value {
		s := str(call, 0)
		b := make([]byte, 0, len(s))
		for _, r := range s {
			if r > 255 {
				panic(vm.NewGoError(&domException{name: "InvalidCharacterError", msg: "the string has characters outside of Latin1"}))
			}
			b = append(b, byte(r))
		}
		return vm.ToValue(base64.StdEncoding.EncodeToString(b))
	})
	set("atob", func(call goja.FunctionCall) goja.Value {
		s := strings.Map(func(r rune) rune {
			if r == ' ' || r == '\n' || r == '\t' || r == '\r' || r == '\f' {
				return -1
			}
			return r
		}, str(call, 0))
		s = strings.TrimRight(s, "=")
		b, err := base64.RawStdEncoding.DecodeString(s)
		if err != nil {
			panic(vm.NewGoError(&domException{name: "InvalidCharacterError", msg: "the string is not valid base64"}))
		}
		rs := make([]rune, len(b))
		for i, c := range b {
			rs[i] = rune(c)
		}
		return vm.ToValue(string(rs))
	})
	// importModule gets the module of the given specifier (relative to the
	// given URL of the importing script, or the page if "") bundled with the modules that it imports, in another goroutine,
	// and then runs it and calls the callback of the given id with its
	// exports (or null and an error).
	set("importModule", func(call goja.FunctionCall) goja.Value {
		cb := int(arg(call, 0).ToInteger())
		base := str(call, 2)
		if base == "" {
			base = e.baseURL()
		}
		u, err := e.resolveModule(str(call, 1), base)
		if err != nil {
			e.callBack(cb, nil, err.Error())
			return goja.Undefined()
		}
		go func() {
			var defs []moduleDef
			var err error
			if !e.moduleDefined(u) {
				defs, err = e.moduleGraph(u, nil, "")
			}
			if err != nil {
				e.callBack(cb, nil, err.Error())
				return
			}
			e.Post(func() {
				e.defineModules(defs)
				// the module is evaluated by the callback (importModule),
				// so that its errors reject the import
				_, err := e.callback(goja.Undefined(), vm.ToValue(cb), vm.ToValue(u), goja.Null())
				e.reportError(err)
			})
		}()
		return goja.Undefined()
	})
	// lower returns the given code rewritten without the features of
	// JavaScript that goja does not support, or null if it is not valid.
	set("lower", func(call goja.FunctionCall) goja.Value {
		code, err := lower(str(call, 0), "Function")
		if err != nil {
			return goja.Null()
		}
		return vm.ToValue(strings.TrimRight(strings.TrimSpace(code), ";"))
	})
	// listenerAdded records that a listener for events for which the
	// widgets are set up (as clicks) was added to the given node, so that
	// the page is rendered again.
	set("listenerAdded", func(call goja.FunctionCall) goja.Value {
		e.selfChanged(node(arg(call, 0)))
		return goja.Undefined()
	})
	// inputListener records that a listener for the events of the given type,
	// whose default the app does, was added that can prevent it.
	set("inputListener", func(call goja.FunctionCall) goja.Value {
		switch str(call, 0) {
		case "wheel":
			e.wheel.blocks.Store(true)
		case "contextmenu":
			e.contextMenus.Store(true)
		}
		return goja.Undefined()
	})
	set("currentScript", func(call goja.FunctionCall) goja.Value { return id(e.current) })
	set("loading", func(call goja.FunctionCall) goja.Value { return vm.ToValue(e.loading) })
	set("write", func(call goja.FunctionCall) goja.Value {
		e.write(str(call, 0))
		return goja.Undefined()
	})
	e.defineNet()
}

// domException is an error of a DOM operation, which the scripts get as a
// DOMException of its name (see [Engine.domError]).
type domException struct {
	name, msg string
}

func (d *domException) Error() string { return d.name + ": " + d.msg }

// walk calls f for n and its descendants in document order, until f
// returns false; it returns false if it stopped.
func walk(n *html.Node, f func(n *html.Node) bool) bool {
	if !f(n) {
		return false
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if !walk(c, f) {
			return false
		}
	}
	return true
}

// textContent returns the text of the given node and its descendants.
func textContent(n *html.Node) string {
	if n == nil {
		return ""
	}
	if n.Type == html.TextNode || n.Type == html.CommentNode {
		return n.Data
	}
	var sb strings.Builder
	walk(n, func(c *html.Node) bool {
		if c.Type == html.TextNode {
			sb.WriteString(c.Data)
		}
		return true
	})
	return sb.String()
}

// removeChildren removes the children of the given node.
func removeChildren(n *html.Node) {
	for c := n.FirstChild; c != nil; c = n.FirstChild {
		n.RemoveChild(c)
	}
}

// cloneNode returns a copy of the given node, with copies of its
// descendants if deep.
func cloneNode(n *html.Node, deep bool) *html.Node {
	c := &html.Node{Type: n.Type, DataAtom: n.DataAtom, Data: n.Data, Namespace: n.Namespace,
		Attr: append([]html.Attribute(nil), n.Attr...)}
	if deep {
		for k := n.FirstChild; k != nil; k = k.NextSibling {
			c.AppendChild(cloneNode(k, true))
		}
	}
	return c
}

// parseFragment parses the given HTML in the context of the given
// element (the body if nil or not an element).
func (e *Engine) parseFragment(s string, ctx *html.Node) []*html.Node {
	if ctx == nil || ctx.Type != html.ElementNode {
		ctx = &html.Node{Type: html.ElementNode, Data: "body", DataAtom: atom.Body}
	}
	kids, err := html.ParseFragmentWithOptions(strings.NewReader(s), ctx, html.ParseOptionEnableScripting(true))
	if err != nil {
		return nil
	}
	return kids
}

// scopeAttr is the attribute that marks the element that a selector with
// :scope is relative to (see [scopeSelector]).
const scopeAttr = "data-cc-scope"

// rootChild matches a :scope > X or :host > X in a selector, with the
// compound selector X.
var rootChild = regexp.MustCompile(`:(?:scope|host)\s*>\s*((?:\[[^\]]*\]|\([^()]*\)|[^\s>+~,\[(])+)`)

// rootDescendant matches the :scope or :host of a :scope X or :host X.
var rootDescendant = regexp.MustCompile(`:(?:scope|host)\s+`)

// scopeSelector returns the given selector with :scope (which cascadia
// does not support) as the attribute that marks the given node (see
// [scoped]), or :root for a document.
func scopeSelector(sel string, n *html.Node) string {
	if n.Type != html.ElementNode && (strings.Contains(sel, ":scope") || strings.Contains(sel, ":host")) {
		// The root is not an element: its children are :root, and
		// everything in it is a descendant of it. The :host of a shadow
		// root is the parent of its children in the same way (as in the
		// :host > span of the math fields of MathLive).
		sel = rootChild.ReplaceAllString(sel, "${1}:root")
		sel = rootDescendant.ReplaceAllString(sel, "")
	}
	if !strings.Contains(sel, ":scope") {
		return sel
	}
	if n.Type != html.ElementNode {
		return strings.ReplaceAll(sel, ":scope", ":root")
	}
	return strings.ReplaceAll(sel, ":scope", "["+scopeAttr+"]")
}

// scoped marks the given element with the attribute of :scope (without
// changing the document for rendering), returning the function that
// removes it.
func scoped(n *html.Node) func() {
	if n.Type != html.ElementNode {
		return func() {}
	}
	n.Attr = append(n.Attr, html.Attribute{Key: scopeAttr})
	return func() {
		for i, a := range n.Attr {
			if a.Key == scopeAttr {
				n.Attr = append(n.Attr[:i], n.Attr[i+1:]...)
				return
			}
		}
	}
}

// rewriteIsWhere rewrites the :is(X) and :where(X) of the given selector,
// which the selector library does not support, as :not(:not(X)), as the
// cascade of htmlcore does (as the focusable elements of the menus of
// GitHub, :is(button, a, input, [tabindex]):not(:disabled), which were not
// a valid selector, and failed the pull request list).
func rewriteIsWhere(sel string) string {
	var sb strings.Builder
	var closes []bool // for each open parenthesis, whether its close is doubled
	for i := 0; i < len(sel); i++ {
		switch {
		case strings.HasPrefix(sel[i:], ":is("):
			sb.WriteString(":not(:not(")
			closes = append(closes, true)
			i += len(":is(") - 1
		case strings.HasPrefix(sel[i:], ":where("):
			sb.WriteString(":not(:not(")
			closes = append(closes, true)
			i += len(":where(") - 1
		case sel[i] == '(':
			sb.WriteByte('(')
			closes = append(closes, false)
		case sel[i] == ')':
			sb.WriteByte(')')
			if n := len(closes); n > 0 {
				if closes[n-1] {
					sb.WriteByte(')')
				}
				closes = closes[:n-1]
			}
		default:
			sb.WriteByte(sel[i])
		}
	}
	return sb.String()
}

// closeSelector returns the given selector with the brackets, parentheses
// and strings that are open at its end closed, as CSS does.
func closeSelector(sel string) string {
	var open []byte
	var quote byte
	for i := 0; i < len(sel); i++ {
		c := sel[i]
		switch {
		case quote != 0:
			if c == '\\' {
				i++
			} else if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'':
			quote = c
		case c == '[':
			open = append(open, ']')
		case c == '(':
			open = append(open, ')')
		case (c == ']' || c == ')') && len(open) > 0 && open[len(open)-1] == c:
			open = open[:len(open)-1]
		}
	}
	if quote != 0 {
		sel += string(quote)
	}
	for i := len(open) - 1; i >= 0; i-- {
		sel += string(open[i])
	}
	return sel
}

// rawTextElements are the elements whose text is serialized as it is.
var rawTextElements = map[string]bool{"script": true, "style": true, "xmp": true, "iframe": true,
	"noembed": true, "noframes": true, "plaintext": true, "noscript": true}

// voidElements are the elements that have no end tag.
var voidElements = map[string]bool{"area": true, "base": true, "br": true, "col": true, "embed": true,
	"hr": true, "img": true, "input": true, "link": true, "meta": true, "source": true, "track": true,
	"wbr": true, "basefont": true, "bgsound": true, "frame": true, "keygen": true, "param": true}

// serialize writes the HTML of the given node, as browsers serialize it
// (for innerHTML and outerHTML): unlike [html.Render], the text of script
// and style elements and the quotes of text are not escaped.
func serialize(b *bytes.Buffer, n *html.Node) {
	switch n.Type {
	case html.ElementNode:
		b.WriteByte('<')
		b.WriteString(n.Data)
		for _, a := range n.Attr {
			b.WriteByte(' ')
			if a.Namespace != "" {
				b.WriteString(a.Namespace)
				b.WriteByte(':')
			}
			b.WriteString(a.Key)
			b.WriteString(`="`)
			b.WriteString(escapeText(a.Val, true))
			b.WriteByte('"')
		}
		b.WriteByte('>')
		if n.Namespace == "" && voidElements[n.Data] {
			return
		}
		serializeChildren(b, n)
		b.WriteString("</")
		b.WriteString(n.Data)
		b.WriteByte('>')
	case html.TextNode:
		if p := n.Parent; p != nil && p.Type == html.ElementNode && p.Namespace == "" && rawTextElements[p.Data] {
			b.WriteString(n.Data)
		} else {
			b.WriteString(escapeText(n.Data, false))
		}
	case html.CommentNode:
		if t, ok := strings.CutPrefix(n.Namespace, "?"); ok {
			b.WriteString("<?" + t + " " + n.Data + ">")
			return
		}
		b.WriteString("<!--")
		b.WriteString(n.Data)
		b.WriteString("-->")
	case html.DoctypeNode:
		b.WriteString("<!DOCTYPE ")
		b.WriteString(n.Data)
		b.WriteByte('>')
	case html.DocumentNode:
		serializeChildren(b, n)
	}
}

// serializeChildren writes the HTML of the children of the given node.
func serializeChildren(b *bytes.Buffer, n *html.Node) {
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		serialize(b, c)
	}
}

// escapeText escapes the given text (or attribute value) as browsers do
// when they serialize HTML.
func escapeText(s string, attr bool) string {
	if !strings.ContainsAny(s, "&<>\"\u00a0") {
		return s
	}
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == '&':
			b.WriteString("&amp;")
		case r == '\u00a0':
			b.WriteString("&nbsp;")
		case r == '"' && attr:
			b.WriteString("&quot;")
		case (r == '<' || r == '>') && !attr:
			if r == '<' {
				b.WriteString("&lt;")
			} else {
				b.WriteString("&gt;")
			}
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// Unassigned returns whether the given element is a child of an element
// with a shadow root that has no slot for it, so that it is not rendered,
// as in browsers (as the closed dropdown panels of the menus of MDN, in a
// slot of their shadow root only when they are open). Shadow roots are not
// rendered themselves, so the children that they have slots for are
// rendered in their place. A slot that is (or is in) a child of another
// element with a shadow root is rendered only where that one has a slot
// for it (as the labels of the tooltips of reddit.com, in a slot in a
// tooltip, which has a slot for it in its hidden body, which were shown
// in the page). It must be called in a task of the engine.
func (e *Engine) Unassigned(n *html.Node) bool {
	return e.unassigned(n, 0)
}

// unassigned returns whether the given element is not rendered for the
// slots of the shadow roots that it is in (see [Engine.Unassigned]), at
// the given depth of slots in slots.
func (e *Engine) unassigned(n *html.Node, depth int) bool {
	if e.composing || n == nil || n.Type != html.ElementNode || n.Parent == nil || depth > 16 {
		return false // (in the composed tree, they are in their slots, or in none)
	}
	root := e.shadowRoots[n.Parent]
	if root == nil {
		return false
	}
	name := ""
	for _, a := range n.Attr {
		if a.Key == "slot" {
			name = a.Val
		}
	}
	slot := shownSlot(root, name)
	if slot == nil {
		return true
	}
	// the slot and the elements that it is in, in the shadow root, that are
	// children of elements with shadow roots of their own
	for a := slot; a != nil && a != root; a = a.Parent {
		if e.unassigned(a, depth+1) {
			return true
		}
	}
	return false
}

// shownSlot returns the first slot element of the given tree of the given
// name ("" for the default slot) that is not hidden (with its hidden
// attribute, or in an element with it), or nil.
func shownSlot(n *html.Node, name string) *html.Node {
	for k := n.FirstChild; k != nil; k = k.NextSibling {
		if k.Type != html.ElementNode {
			continue
		}
		hidden := false
		for _, a := range k.Attr {
			if a.Key == "hidden" {
				hidden = true
			}
		}
		if hidden {
			continue
		}
		if k.Data == "slot" {
			sn := ""
			for _, a := range k.Attr {
				if a.Key == "name" {
					sn = a.Val
				}
			}
			if sn == name {
				return k
			}
		}
		if s := shownSlot(k, name); s != nil {
			return s
		}
	}
	return nil
}

// ToggleDetails toggles the given details element open or closed (its open
// attribute), and dispatches its toggle event, as a click on its summary
// does in browsers, in a task of the engine (which renders the page again).
func (e *Engine) ToggleDetails(n *html.Node) {
	e.Post(func() { e.callPrelude("toggleDetails", e.nodes.id(n)) })
}

// Press dispatches the events of a mouse button that is pressed (down) or
// released on the given element, with the given properties (as clientX):
// pointerdown and mousedown, or pointerup and mouseup, as in browsers
// (without the mouse events after a pointerdown whose default is
// prevented).
func (e *Engine) Press(n *html.Node, down bool, props map[string]any) {
	e.Post(func() { e.callPrelude("press", e.nodes.id(n), down, props) })
}

// Key dispatches the event of a key that is pressed (down) or released, with
// the given properties (as key and code), to the element that has the focus,
// or the body, in a task of the engine: keydown, and keypress if it types
// something, or keyup. It is for the keys that the page gets as a whole, as
// when a canvas in it has the focus, for the controls of games.
func (e *Engine) Key(down bool, props map[string]any) {
	e.Post(func() {
		if down {
			e.userEvent("keydown")
		}
		e.callPrelude("key", down, props)
	})
}

// ReleaseKeys dispatches the events of the release of the keys that are held
// (see [Engine.Key]), as when the canvas loses the focus.
func (e *Engine) ReleaseKeys() {
	e.Post(func() { e.callPrelude("releaseKeys") })
}

// pendingMove is a move of the mouse to be dispatched (see [Engine.Move]).
type pendingMove struct {
	n     *html.Node
	props map[string]any
}

// Move dispatches the events of the mouse moving over the given element
// (or nil for none, outside of the page), with the given properties (as
// clientX and buttons): pointermove and mousemove, to the element that has
// the capture of the pointer if any (as the splitters that scripts drag),
// in a task of the engine. The moves are coalesced: a move that is not yet
// dispatched is replaced by a later one.
func (e *Engine) Move(n *html.Node, props map[string]any) {
	e.moveMu.Lock()
	first := e.movePending == nil
	e.movePending = &pendingMove{n: n, props: props}
	e.moveMu.Unlock()
	if !first {
		return
	}
	e.Post(func() {
		e.moveMu.Lock()
		m := e.movePending
		e.movePending = nil
		e.moveMu.Unlock()
		if m != nil {
			e.callPrelude("move", e.nodes.id(m.n), m.props)
		}
	})
}

// wheelState is the scrolling of the mouse that is to be dispatched to the
// scripts (see [Engine.Wheel]).
type wheelState struct {

	// blocks is whether scripts have added a listener that can prevent the
	// scrolling (see [Engine.WheelBlocks]).
	blocks atomic.Bool

	// mu guards the pending event, if n is not nil, and its functions.
	mu    sync.Mutex
	n     *html.Node
	props map[string]any
	after []func(prevented bool)

	// delta is what has not been dispatched, including the fractions of px.
	delta math32.Vector2
}

// WheelBlocks returns whether the scripts have added a listener for wheel
// events that can prevent the scrolling (that is not passive, as those of
// the document and window are by default). It can be called in any goroutine.
func (e *Engine) WheelBlocks() bool { return e.wheel.blocks.Load() }

// HasContextMenus returns whether the scripts have listened to contextmenu
// events. It can be called in any goroutine.
func (e *Engine) HasContextMenus() bool { return e.contextMenus.Load() }

// Wheel dispatches the wheel event of scrolling over the given element by
// the given amount in CSS px (positive is down and to the right), with the
// given properties of the mouse, in a task of the engine, and then calls
// after (if not nil) with whether its default was prevented. The events that
// are not yet dispatched are coalesced, adding up, and the scripts get whole
// px, as in browsers.
func (e *Engine) Wheel(n *html.Node, props map[string]any, delta math32.Vector2, after func(prevented bool)) {
	w := &e.wheel
	w.mu.Lock()
	first := w.n == nil
	if first && after != nil {
		w.delta = math32.Vector2{} // (a new gesture)
	}
	w.n, w.props = n, props
	w.delta = w.delta.Add(delta)
	if after != nil {
		w.after = append(w.after, after)
	}
	w.mu.Unlock()
	if !first {
		return
	}
	e.Post(func() {
		w.mu.Lock()
		n, props, after := w.n, w.props, w.after
		w.n, w.props, w.after = nil, nil, nil
		d := w.delta.Round()
		if d == (math32.Vector2{}) && len(after) > 0 { // (not lost, at its start)
			d.Set(math32.Sign(w.delta.X), math32.Sign(w.delta.Y))
		}
		w.delta = w.delta.Sub(d)
		w.mu.Unlock()
		if d == (math32.Vector2{}) && len(after) == 0 {
			return
		}
		props["deltaX"], props["deltaY"] = d.X, d.Y
		v := e.callPrelude("wheel", e.nodes.id(n), props)
		prevented := v != nil && v.ToBoolean()
		for _, f := range after {
			f(prevented)
		}
	})
}

// Hover dispatches the events of the mouse moving from the given element
// to the other at the given position (in CSS px), either of which can be
// nil (outside of the page), in a task of the engine: pointerout,
// pointerleave, pointerover, pointerenter, and their mouse events.
func (e *Engine) Hover(from, to *html.Node, x, y float32) {
	e.Post(func() { e.callPrelude("hover", e.nodes.id(from), e.nodes.id(to), x, y) })
}

// cdataSpace is the namespace of the text nodes that are CDATA sections.
// (Processing instructions are comments whose namespace is ? and their
// target.)
const cdataSpace = "cdata"

// checkInsert returns an error if the DOM can not have the given child in
// the given parent, before the given node (or at the end), in place of the
// given old child, if any.
func checkInsert(parent, child, before, old *html.Node) error {
	fail := func(msg string) error { return &domException{name: "HierarchyRequestError", msg: msg} }
	fragment := child.Type == html.DocumentNode && child.Data == fragmentData
	switch {
	case parent.Type != html.ElementNode && parent.Type != html.DocumentNode:
		return fail("the parent can not have children")
	case child.Type == html.DocumentNode && !fragment:
		return fail("a document can not be inserted")
	case parent.Type == html.ElementNode || parent.Data == fragmentData:
		if child.Type == html.DoctypeNode {
			return fail("a doctype can only be in a document")
		}
		return nil
	}
	// a document has one element, after one doctype, and no text
	elements := 0
	for c := child.FirstChild; fragment && c != nil; c = c.NextSibling {
		if c.Type == html.TextNode {
			return fail("a document can not have text")
		}
		if c.Type == html.ElementNode {
			elements++
		}
	}
	switch child.Type {
	case html.TextNode:
		return fail("a document can not have text")
	case html.ElementNode:
		elements = 1
	}
	doctype := child.Type == html.DoctypeNode
	if elements == 0 && !doctype {
		return nil
	}
	after := false // of the place that it is inserted at
	for c := parent.FirstChild; c != nil; c = c.NextSibling {
		if c == before {
			after = true
		}
		if c == old || c == child {
			continue
		}
		switch c.Type {
		case html.ElementNode:
			if elements++; doctype && !after {
				return fail("a doctype can not be after the element of its document")
			}
		case html.DoctypeNode:
			if doctype {
				return fail("a document can not have two doctypes")
			}
			if after {
				return fail("an element can not be before the doctype of its document")
			}
		}
	}
	if elements > 1 {
		return fail("a document can only have one element")
	}
	return nil
}
