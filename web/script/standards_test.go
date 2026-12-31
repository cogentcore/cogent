// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package script

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
)

// The cases here are of the groups of web-platform-tests that failed.

func TestParseWhatURL(t *testing.T) {
	for _, c := range [][3]string{
		{"HTTP://EXAMPLE.com:80/a/../b?q#f", "", "http://example.com/b?q#f"},
		{"../x y", "https://a.org/b/c/d", "https://a.org/b/x%20y"},
		{"//b.org\\c", "https://a.org/", "https://b.org/c"},
		{"?q", "file:///C:/a/b", "file:///C:/a/b?q"},
		{"http://0x7f.1/", "", "http://127.0.0.1/"},
		{"http://[1:0::2]/", "", "http://[1::2]/"},
		{"http://bücher.de/", "", "http://xn--bcher-kva.de/"},
		{"mailto:a@b.c", "", "mailto:a@b.c"},
		{"http://a b/", "", ""},
		{"http://a:99999/", "", ""},
		{"rel", "", ""},
	} {
		var base *whatURL
		if c[1] != "" {
			var err error
			base, err = parseWhatURL(c[1], nil)
			assert.NoError(t, err)
		}
		u, err := parseWhatURL(c[0], base)
		if c[2] == "" {
			assert.Error(t, err, c[0])
		} else if assert.NoError(t, err, c[0]) {
			assert.Equal(t, c[2], u.String())
		}
	}
}

func TestStandardURL(t *testing.T) {
	e, _ := testEngine(t, `<html><body><a id="a" href="https://x.org/p?q=1#h"></a></body></html>`, nil)
	assert.Equal(t, "https://b.org:81/c%20d?x=1#y", run(t, e, `
		const u = new URL("http://a.org/");
		u.protocol = "https"; u.host = "b.org:81"; u.pathname = "/c d"; u.search = "x=1"; u.hash = "y";
		u.port = "zz"; u.href`))
	assert.Equal(t, "a=1&a=3&b=%F0%9F%98%80|https://b.org:81/c%20d?a=1&a=3&b=%F0%9F%98%80#y", run(t, e, `
		const p = u.searchParams;
		p.delete("x"); p.append("a", 1); p.append("a", 2); p.append("a", 3); p.delete("a", "2"); p.append("b", "😀");
		p + "|" + u`))
	assert.Equal(t, "\ufffd,x y,%zz", run(t, e, `Array.from(new URLSearchParams("a=%ff&b=x+y&c=%zz").values()).join()`))
	assert.Equal(t, "x.org ?r=2", run(t, e, `
		const a = document.getElementById("a"); a.search = "r=2"; a.hostname + " " + a.search`))
	assert.Equal(t, "TypeError", run(t, e, `try { u.href = "nope"; "" } catch (e) { e.name }`))
}

func TestTextDecoder(t *testing.T) {
	e, _ := testEngine(t, `<html><body></body></html>`, nil)
	assert.Equal(t, "windows-1252 é", run(t, e, `const l = new TextDecoder(" Latin1 "); l.encoding + " " + l.decode(new Uint8Array([0xe9]))`))
	assert.Equal(t, "日本", run(t, e, `new TextDecoder("shift_jis").decode(new Uint8Array([0x93, 0xfa, 0x96, 0x7b]))`))
	assert.Equal(t, "RangeError", run(t, e, `try { new TextDecoder("nope"); "" } catch (e) { e.name }`))
	assert.Equal(t, "TypeError", run(t, e, `try { new TextDecoder("utf-8", { fatal: true }).decode(new Uint8Array([0xff])); "" } catch (e) { e.name }`))
	assert.Equal(t, "1 |€", run(t, e, `
		const d = new TextDecoder();
		const s = d.decode(new Uint8Array([0xef, 0xbb, 0xbf, 0x31, 0x20, 0xe2, 0x82]), { stream: true });
		s + "|" + d.decode(new Uint8Array([0xac]))`))
	assert.Equal(t, int64(2), run(t, e, `new TextDecoder("utf-8", { ignoreBOM: true }).decode(new Uint8Array([0xef, 0xbb, 0xbf, 0x31])).length`))
}

func TestNamedElements(t *testing.T) {
	e, _ := testEngine(t, `<html><body><div id="box"></div><form name="frm"></form><p id="document"></p></body></html>`, nil)
	assert.Equal(t, "DIV FORM true", run(t, e, `box.tagName + " " + frm.tagName + " " + (document.nodeType === 9 && "box" in window)`))
	assert.Equal(t, "undefined", run(t, e, `box.remove(); typeof box`))
	assert.Equal(t, "P later", run(t, e, `
		const n = document.createElement("p"); n.id = "added"; document.body.append(n);
		const m = document.createElement("i"); document.body.append(m); m.id = "later";
		added.tagName + " " + later.id`))
	assert.Equal(t, "ReferenceError", run(t, e, `try { nothing; "" } catch (e) { e.name }`))
}

func TestNodeErrors(t *testing.T) {
	e, _ := testEngine(t, `<html><body><div id="d">text<b></b></div></body></html>`, nil)
	for src, want := range map[string]string{
		`d.firstChild.appendChild(document.createElement("i"))`: "HierarchyRequestError",
		`d.appendChild(document)`:                               "HierarchyRequestError",
		`document.appendChild(document.createElement("i"))`:     "HierarchyRequestError",
		`d.replaceChild(document.createElement("i"), document)`: "NotFoundError",
		`d.firstChild.substringData(9, 1)`:                      "IndexSizeError",
		`d.classList.add("")`:                                   "SyntaxError",
		`d.classList.add("a b")`:                                "InvalidCharacterError",
		`document.createElement("1")`:                           "InvalidCharacterError",
		`document.createElementNS(null, "a:b")`:                 "NamespaceError",
		`document.createEvent("nope")`:                          "NotSupportedError",
	} {
		assert.Equal(t, want, run(t, e, `(() => { try { `+src+`; return "" } catch (e) { return e.name } })()`), src)
	}
	assert.Equal(t, "ab c", run(t, e, `
		const p = document.createElement("p"); p.append("a", "", "b"); p.append(document.createElement("i"), " c"); p.normalize();
		p.childNodes.length === 3 ? p.textContent : "" + p.childNodes.length`))
	assert.Equal(t, "true x 1", run(t, e, `
		d.setAttribute("title", "x");
		const at = d.getAttributeNode("title");
		const same = at === d.attributes[d.attributes.length - 1];
		d.removeAttributeNode(at);
		const f = document.createElement("i"); f.setAttributeNode(at);
		same + " " + f.title + " " + (at.ownerElement === f ? 1 : 0)`))
	assert.Equal(t, `<?t a="1"?>`, run(t, e, `new XMLSerializer().serializeToString(document.createProcessingInstruction("t", 'a="1"'))`))
}

func TestReflectedAttributes(t *testing.T) {
	e, _ := testEngine(t, `<html><body><img id="i" crossorigin="x" loading="LAZY" src=""><input id="n" type="nope" size="0" maxlength="-3"><table><tr><td id="c" colspan="5000"></td></tr></table><video id="v"></video><foo id="f"></foo></body></html>`, nil)
	for src, want := range map[string]any{
		`i.crossOrigin + " " + i.loading + " " + i.decoding + " " + document.createElement("img").crossOrigin`: "anonymous lazy auto null",
		`n.type + " " + n.size + " " + n.maxLength + " " + n.list`:                                             "text 20 -1 null",
		`c.colSpan + " " + c.rowSpan`: "1000 1",
		`const n2 = n.cloneNode(); n2.maxLength = 12; n2.getAttribute("maxlength") + " " + n2.maxLength`:                                      "12 12",
		`(() => { try { n.maxLength = -1; return "" } catch (e) { return e.name } })()`:                                                       "IndexSizeError",
		`const f1 = document.createElement("form"); f1.acceptCharset = "x"; f1.method = "PUT"; f1.getAttribute("accept-charset") + f1.method`: "xget",
		`v.constructor.name + " " + (v instanceof HTMLAudioElement) + " " + v + " " + f + " " + (new Image() instanceof Image)`:               "HTMLVideoElement false [object HTMLVideoElement] [object HTMLUnknownElement] true",
		`i.ariaLabel = "x"; i.getAttribute("aria-label") + i.ariaHidden`:                                                                      "xnull",
		`(i.classList === i.classList) + " " + Object.keys(Element.prototype).includes("innerHTML")`:                                          "true true",
		`Event.AT_TARGET + new Event("x").BUBBLING_PHASE`:                                                                                     int64(5),
	} {
		assert.Equal(t, want, run(t, e, src), src)
	}
}

func TestRangeAcrossNodes(t *testing.T) {
	const doc = `<html><body><div id="d"><p>one <b>two</b></p><p>three</p><p>fo<i>u</i>r</p></div></body></html>`
	e, _ := testEngine(t, doc, nil)
	assert.Equal(t, "e twothreefo", run(t, e, `
		const p = d.children, r = document.createRange();
		r.setStart(p[0].firstChild, 2); r.setEnd(p[2], 1); r.toString()`))
	assert.Equal(t, "<p>e <b>two</b></p><p>three</p><p>fo</p>|"+`<p>one <b>two</b></p><p>three</p><p>fo<i>u</i>r</p>`, run(t, e, `
		const x = document.createElement("div"); x.append(r.cloneContents()); x.innerHTML + "|" + d.innerHTML`))
	assert.Equal(t, "-1 0 1 true false", run(t, e, `
		const q = r.cloneRange(); q.collapse(true);
		[q.compareBoundaryPoints(Range.END_TO_END, r), q.compareBoundaryPoints(Range.START_TO_START, r), r.comparePoint(d, 3), r.intersectsNode(p[1]), r.isPointInRange(d, 0)].join(" ")`))
	assert.Equal(t, "<p>e <b>two</b></p><p>three</p><p>fo</p>|<p>on</p><p><i>u</i>r</p> true", run(t, e, `
		x.replaceChildren(r.extractContents()); x.innerHTML + "|" + d.innerHTML + " " + r.collapsed`))
	assert.Equal(t, "<p>o<u>n</u></p><p><i>u</i>r</p>", run(t, e, `
		r.setStart(p[0].firstChild, 1); r.setEnd(p[0].firstChild, 2); r.surroundContents(document.createElement("u")); d.innerHTML`))
}

func TestFileReader(t *testing.T) {
	e, _ := testEngine(t, `<html><body></body></html>`, nil)
	assert.Equal(t, "loadstart1 progress1 load2 loadend2 é", runAsync(t, e, `return new Promise(done => {
		const r = new FileReader(), log = [];
		for (const t of ["loadstart", "progress", "load"]) r.addEventListener(t, () => log.push(t + r.readyState));
		r.onloadend = () => { log.push("loadend" + r.readyState); done(log.join(" ") + " " + r.result); };
		r.readAsText(new Blob([new Uint8Array([0xe9])]), "latin1");
	})`))
}

func TestStructuredCloneAll(t *testing.T) {
	e, _ := testEngine(t, `<html><body></body></html>`, nil)
	assert.Equal(t, "0 3 true true 2 1", run(t, e, `
		const b = new Uint8Array([1, 2, 3]).buffer, o = { b, v: new Uint8Array(b, 1), m: new Map([[1, new Set([2])]]), e: new RangeError("x") };
		o.self = o;
		const c = structuredClone(o, { transfer: [b] });
		[b.byteLength, c.b.byteLength, c.self === c, c.e instanceof RangeError, c.v[0], c.m.get(1).size].join(" ")`))
	assert.Equal(t, "DataCloneError", run(t, e, `try { structuredClone(() => 1); "" } catch (e) { e.name }`))
	assert.Equal(t, "a.txt text/plain hi 5 7,8", runAsync(t, e, `
		const { port1, port2 } = new MessageChannel();
		const got = new Promise(r => { port2.onmessage = e => r(e.data); });
		port1.postMessage({ f: new File(["hi"], "a.txt", { type: "text/plain" }), n: new Number(5) });
		const m = await got;
		const a = await Array.fromAsync([Promise.resolve(7), 8]);
		return [m.f.name, m.f.type, await m.f.text(), m.n + 0, a].join(" ");`))
}

func TestFormValidation(t *testing.T) {
	e, _ := testEngine(t, `<html><body><form id="f">
		<input id="req" required><input id="mail" type="email" value="no">
		<input id="num" type="number" min="2" max="10" step="3" value="4">
		<input id="date" type="date" value="2026-12-31"><input id="week" type="week" value="2026-W53">
		<input id="pat" pattern="[a-c]+" value="abd"></form><input id="out" form="f" name="out" value="x"></body></html>`, nil)
	assert.Equal(t, "true true true false", run(t, e, `
		const id = i => document.getElementById(i);
		[id("req").validity.valueMissing, id("mail").validity.typeMismatch, id("pat").validity.patternMismatch, id("f").checkValidity()].join(" ")`))
	assert.Equal(t, "true 5 8 8", run(t, e, `(() => {
		const n = document.getElementById("num"), r = [n.validity.stepMismatch];
		n.stepUp(); r.push(n.value); n.stepUp(); r.push(n.value); n.stepUp(); r.push(n.value);
		return r.join(" "); })()`))
	assert.Equal(t, "2026-12-31T00:00:00.000Z 2027-01-01 2026-12-28", run(t, e, `(() => {
		const d = document.getElementById("date"), was = d.valueAsDate.toISOString();
		d.stepUp();
		return [was, d.value, document.getElementById("week").valueAsDate.toISOString().slice(0, 10)].join(" "); })()`))
	assert.Equal(t, "f true custom", run(t, e, `(() => {
		const o = document.getElementById("out"), f = document.getElementById("f");
		o.setCustomValidity("custom");
		return [o.form.id, Array.from(f.elements).includes(o), o.validationMessage].join(" "); })()`))
}

func TestElementInternals(t *testing.T) {
	e, _ := testEngine(t, `<html><body><form id="f"><x-field name="x"></x-field></form></body></html>`, nil)
	assert.Equal(t, "hi f false NotSupportedError", run(t, e, `(() => {
		class Field extends HTMLElement {
			static formAssociated = true;
			constructor() { super(); this.it = this.attachInternals(); this.it.setFormValue("hi"); }
		}
		customElements.define("x-field", Field);
		const el = document.querySelector("x-field"), f = document.getElementById("f");
		el.it.setValidity({ customError: true }, "bad");
		let err = "";
		try { document.body.attachInternals(); } catch (e) { err = e.name; }
		return [new FormData(f).get("x"), el.it.form.id, el.it.checkValidity(), err].join(" "); })()`))
}

func TestRequestChecks(t *testing.T) {
	e, _ := testEngine(t, `<html><body></body></html>`, nil)
	assert.Equal(t, "SyntaxError SecurityError InvalidStateError SyntaxError TypeError a,b", run(t, e, `(() => {
		const name = f => { try { f(); return "none"; } catch (e) { return e.name; } };
		const x = new XMLHttpRequest();
		const r = [name(() => x.open("G ET", "/a")), name(() => x.open("TRACE", "/a")), name(() => x.setRequestHeader("a", "b"))];
		x.open("get", "/a");
		r.push(name(() => x.setRequestHeader("a b", "c")), name(() => new Headers([["a b", "c"]])));
		r.push(Array.from(new Headers({ b: 1, a: 2 }).keys()).join(","));
		return r.join(" "); })()`))
	assert.Equal(t, "1 3 a€", run(t, e, `(() => {
		const b = new Uint8Array(3), r = new TextEncoder().encodeInto("€€", b);
		return [r.read, r.written, new TextDecoder().decode(new Uint8Array([0x61, ...b]))].join(" "); })()`))
}

// TestResponseHeaderBytes checks that a header of a response with characters
// that a script could not set does not make the request fail.
func TestResponseHeaderBytes(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Expose-Headers", "*")
		w.Header().Set("X-Name", "caf\u00e9 \u2713")
		w.Write([]byte("ok"))
	}))
	defer srv.Close()
	e, _ := testEngine(t, `<html><body></body></html>`, nil)
	assert.Equal(t, "ok true ok true", runAsync(t, e, `
		const f = await fetch("`+srv.URL+`/a", { method: "POST" }), text = await f.text();
		const x = new XMLHttpRequest();
		await new Promise((r, j) => { x.onload = r; x.onerror = j; x.open("POST", "`+srv.URL+`/a"); x.send(); });
		return [text, f.headers.has("x-name"), x.responseText, !!x.getResponseHeader("x-name")].join(" ");`))
}
