// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package script

import "golang.org/x/net/html"

// nameIndex has the elements of the document by their ids and names, for
// the properties of the window that are the elements with those names (as
// a script that uses the element with id "box" as box). It is looked up
// for each property that the window does not have, as when scripts check
// for features, so that the document can not be searched each time.
//
// It is made at the first lookup, and then only added to, as elements are:
// those found are checked, as they may have been removed or renamed.
type nameIndex map[string][]*html.Node

// windowName returns the name of the element as a property of the window
// that is its name attribute, if it has one.
func windowName(n *html.Node) string {
	switch n.Data {
	case "embed", "form", "img", "object":
		return attrOf(n, "name")
	}
	return ""
}

func attrOf(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if a.Key == key && a.Namespace == "" {
			return a.Val
		}
	}
	return ""
}

// indexNames adds the elements of the given node to the index, if any.
func (e *Engine) indexNames(n *html.Node) {
	if e.names == nil || n == nil {
		return
	}
	add := func(name string, n *html.Node) {
		if name == "" {
			return
		}
		l := e.names[name]
		if len(l) > 0 && l[len(l)-1] == n {
			return
		}
		if len(l) >= 8 { // (without those that are gone)
			kept := l[:0]
			for _, o := range l {
				if e.hasName(o, name) && o != n {
					kept = append(kept, o)
				}
			}
			l = kept
		}
		e.names[name] = append(l, n)
	}
	walk(n, func(c *html.Node) bool {
		if c.Type == html.ElementNode && c.Namespace == "" {
			add(attrOf(c, "id"), c)
			add(windowName(c), c)
		}
		return true
	})
}

// hasName returns whether the element is in the document, with the name.
func (e *Engine) hasName(n *html.Node, name string) bool {
	if attrOf(n, "id") != name && windowName(n) != name {
		return false
	}
	for n.Parent != nil {
		n = n.Parent
	}
	return n == e.doc
}

// namedElement returns the element of the document that is the property of
// the window with the given name, or nil.
func (e *Engine) namedElement(name string) *html.Node {
	if name == "" {
		return nil
	}
	if e.names == nil {
		e.names = nameIndex{}
		e.indexNames(e.doc)
	}
	for _, n := range e.names[name] {
		if e.hasName(n, name) {
			return n
		}
	}
	return nil
}

// indexAttr adds the element to the index if the given attribute, which
// was set, is one that names it.
func (e *Engine) indexAttr(n *html.Node, name string) {
	if e.names != nil && (name == "id" || name == "name") && e.hasName(n, attrOf(n, name)) {
		v := attrOf(n, name)
		e.names[v] = append(e.names[v], n)
	}
}
