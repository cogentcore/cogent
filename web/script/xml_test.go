// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package script

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// TestXMLDocuments tests the documents that DOMParser parses as XML, as
// the loaders of 3MF, Collada and SVG files of three.js use them: they were
// parsed as HTML, in an html element, with names without their case, and
// with empty elements that contained all that is after them.
func TestXMLDocuments(t *testing.T) {
	e, _ := testEngine(t, `<html><body><p>x</p></body></html>`, nil)
	run(t, e, `
		const parse = (s, type) => new DOMParser().parseFromString(s, type || "application/xml");
		var d = parse('<?xml version="1.0"?>\n<Model unit="mm" xmlns="urn:core" xmlns:m="urn:mat"><!--c--><object id="1"/><m:base Name="a&lt;b" m:Mode="z"/><base class="u v"><object id="2">t<![CDATA[<&]]></object></base></Model>');
		var r = d.documentElement;`)
	for _, c := range [][2]string{
		{`[d instanceof XMLDocument, d.contentType, d.nodeType, d.body, r.nodeName, r.tagName, r.namespaceURI].join()`, "true,application/xml,9,,Model,Model,urn:core"},
		{`[r.children.length, d.querySelector("Model") === r, d.querySelector("model"), d.getElementsByTagName("Model").length, d.getElementsByTagName("model").length].join()`, "3,true,,1,0"},
		{`Array.from(d.querySelectorAll("object"), o => o.getAttribute("id")).join()`, "1,2"},
		{`[d.querySelectorAll("base").length, d.querySelectorAll("Model > object, base[Name]").length, d.querySelectorAll('Model base.v object[id="2"]').length, d.querySelector("#2x")].join()`, "2,2,1,"},
		{`var b = d.getElementsByTagName("m:base")[0]; [b.localName, b.prefix, b.namespaceURI, b.getAttribute("Name"), b.getAttribute("name"), b.constructor === Element].join()`, "base,m,urn:mat,a<b,,true"},
		{`[b.getAttributeNS("urn:mat", "Mode"), b.getAttributeNS("urn:core", "Mode"), b.getAttributeNS(null, "Name"), b.hasAttributeNS("urn:mat", "Name"), b.attributes.getNamedItem("Name").value].join()`, "z,,a<b,false,a<b"},
		{`[b.attributes.Name.value, b.attributes.type, b.attributes.length].join()`, "a<b,,2"},
		{`[d.getElementsByTagNameNS("urn:mat", "base").length, d.getElementsByTagNameNS("*", "base").length, d.getElementsByTagNameNS("urn:core", "*").length].join()`, "1,2,4"},
		{`d.querySelectorAll("object")[1].textContent + r.lookupNamespaceURI("m") + r.lookupNamespaceURI(null)`, "t<&urn:maturn:core"},
		{`new XMLSerializer().serializeToString(d)`, `<Model unit="mm" xmlns="urn:core" xmlns:m="urn:mat"><!--c--><object id="1"/><m:base Name="a&lt;b" m:Mode="z"/><base class="u v"><object id="2">t&lt;&amp;</object></base></Model>`},
		{`new XMLSerializer().serializeToString(b)`, `<m:base xmlns:m="urn:mat" Name="a&lt;b" m:Mode="z"/>`},
		{`d.createElement("fooBar").tagName`, "fooBar"},
		// (not well formed)
		{`["<a><b></a>", "<a/><b/>", "", "<a", "<p:a/>", "x<a/>"].map(s => parse(s, "text/xml").getElementsByTagName("parsererror").length).join()`, "1,1,1,1,1,1"},
		// SVG elements are those of the page, which can be added to it
		{`var s = parse('<!DOCTYPE svg [<!ENTITY ns "http://www.w3.org/2000/svg">]><svg xmlns="&ns;" xmlns:xlink="http://www.w3.org/1999/xlink" viewBox="0 0 1 2"><linearGradient id="g"/><use xlink:href="#g"/></svg>', "image/svg+xml").documentElement;
			[s instanceof SVGSVGElement, s.getAttribute("viewBox"), s.querySelector("linearGradient").id, s.querySelector("use").getAttributeNS("http://www.w3.org/1999/xlink", "href"), document.body.appendChild(s) === document.querySelector("svg")].join()`, "true,0 0 1 2,g,#g,true"},
		{`var n = document.implementation.createDocument("urn:x", "q:root"); n.documentElement.appendChild(n.createElementNS("urn:x", "q:Kid")); new XMLSerializer().serializeToString(n)`, `<q:root xmlns:q="urn:x"><q:Kid/></q:root>`},
		// HTML is as it was
		{`var h = parse("<P>a<br>b", "text/html"); [h instanceof HTMLDocument, h.documentElement.tagName, h.getElementsByTagName("BR").length, h.body.firstChild.namespaceURI, document.documentElement.localName].join()`, "true,HTML,1,http://www.w3.org/1999/xhtml,html"},
	} {
		assert.Equal(t, c[1], run(t, e, c[0]), c[0])
	}
}
