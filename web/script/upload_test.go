// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package script

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"golang.org/x/net/html"
)

// uploadServer returns a server whose /echo says what the request was, and
// whose /steps sends "é1" and "é2", in parts that split a character, waiting
// for each step. It sends the parts of the bodies to /parts as they come.
func uploadServer(t *testing.T) (srv *httptest.Server, step chan struct{}, parts, gone chan string) {
	step, parts, gone = make(chan struct{}, 10), make(chan string, 100), make(chan string, 10)
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Access-Control-Allow-Origin", "*")
		switch r.URL.Path {
		case "/steps":
			if r.FormValue("length") != "" {
				h.Set("Content-Length", "6")
			}
			for _, s := range []string{"\xc3", "\xa91\xc3", "\xa92"} {
				io.WriteString(w, s)
				w.(http.Flusher).Flush()
				select {
				case <-step:
				case <-r.Context().Done():
					gone <- r.URL.Path
					return
				}
			}
		case "/parts":
			b := make([]byte, 1<<16)
			for {
				n, err := r.Body.Read(b)
				if n > 0 {
					parts <- string(b[:n])
				}
				if err != nil {
					if err != io.EOF {
						gone <- r.URL.Path
					}
					break
				}
			}
			fmt.Fprintf(w, "%d %v", r.ContentLength, r.TransferEncoding)
		case "/refuse":
			w.WriteHeader(http.StatusForbidden)
		case "/form":
			if err := r.ParseMultipartForm(1 << 20); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			for _, k := range []string{"x", "y\"z", "f", "g"} {
				for _, v := range r.MultipartForm.Value[k] {
					fmt.Fprintf(w, "%s=%q;", k, v)
				}
				for _, v := range r.MultipartForm.File[k] {
					f, _ := v.Open()
					b, _ := io.ReadAll(f)
					fmt.Fprintf(w, "%s=%s,%s,%q;", k, v.Filename, v.Header.Get("Content-Type"), b)
				}
			}
		default:
			b, _ := io.ReadAll(r.Body)
			fmt.Fprintf(w, "%s|%s|%d|%s", r.Method, r.Header.Get("Content-Type"), r.ContentLength, b)
		}
	}))
	t.Cleanup(srv.Close)
	return
}

// got waits for the next string of the given channel.
func got(t *testing.T, c chan string) string {
	t.Helper()
	select {
	case s := <-c:
		return s
	case <-time.After(5 * time.Second):
		t.Error("timeout")
		return ""
	}
}

// uploadEngine returns an engine for a page of the given server.
func uploadEngine(t *testing.T, srv *httptest.Server, doc string, opts Options) (*Engine, *html.Node) {
	n, err := html.Parse(strings.NewReader(doc))
	assert.NoError(t, err)
	opts.PageURL = srv.URL + "/"
	opts.GetURL = http.Get
	e, err := New(n, opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(e.Close)
	return e, n
}

// TestXHRLive tests the responses of XMLHttpRequest that come as they are
// read.
func TestXHRLive(t *testing.T) {
	srv, step, _, gone := uploadServer(t)
	e, _ := uploadEngine(t, srv, "", Options{})
	start := func(more string) {
		run(t, e, `var log = []; var x = new XMLHttpRequest(); x.open("GET", "/steps");
for (const t of ["readystatechange", "progress", "load", "error", "abort", "timeout", "loadend"]) x.addEventListener(t, e => {
	log.push(t === "readystatechange" ? x.readyState + ":" + x.responseText : t === "progress" ? "p" + e.loaded + "/" + e.total + e.lengthComputable : t); });
`+more+`; x.send(); 0`)
	}
	is := func(want string) {
		t.Helper()
		var s any
		if !assert.Eventually(t, func() bool { s = run(t, e, `log.join(" ")`); return s == want }, 5*time.Second, 2*time.Millisecond) {
			t.Logf("got %v, want %s", s, want)
		}
	}
	start(``)
	is("2: 3: p1/0false")
	assert.EqualValues(t, 200, run(t, e, `x.status`))
	step <- struct{}{}
	is("2: 3: p1/0false 3:é1 p4/0false")
	step <- struct{}{}
	is("2: 3: p1/0false 3:é1 p4/0false 3:é1é2 p6/0false")
	assert.Equal(t, "é1é2", run(t, e, `x.response`))
	step <- struct{}{}
	is("2: 3: p1/0false 3:é1 p4/0false 3:é1é2 p6/0false 4:é1é2 load loadend")

	// with a length, and all of the data at the end only
	start(`x.open("GET", "/steps?length=1"); log = []; x.responseType = "arraybuffer"`)
	is("2: 3: p1/6true")
	assert.Equal(t, true, run(t, e, `x.response === null`))
	step <- struct{}{}
	is("2: 3: p1/6true 3: p4/6true")
	step <- struct{}{}
	step <- struct{}{} // (the handler ends, after the response)
	is("2: 3: p1/6true 3: p4/6true 3: p6/6true 4:é1é2 load loadend")
	assert.EqualValues(t, 6, run(t, e, `x.response.byteLength`))

	// aborted, and used again
	start(``)
	is("2: 3: p1/0false")
	run(t, e, `log = []; x.abort(); 0`)
	assert.Equal(t, "/steps", got(t, gone))
	is("4: abort loadend")
	assert.EqualValues(t, 0, run(t, e, `x.readyState`))
	run(t, e, `log = []; x.open("POST", "/echo"); x.send("a"); 0`)
	is("1: 2: 3:POST|text/plain;charset=UTF-8|1|a p33/33true 4:POST|text/plain;charset=UTF-8|1|a load loadend")

	// timed out
	start(`x.timeout = 200`)
	is("2: 3: p1/0false 4: timeout loadend")
	assert.Equal(t, "/steps", got(t, gone))
}

// TestUploads tests the bodies of requests: their types, forms with files,
// and streams, which are sent as they are written.
func TestUploads(t *testing.T) {
	srv, _, parts, gone := uploadServer(t)
	e, _ := uploadEngine(t, srv, "", Options{})
	post := func(body string) any {
		t.Helper()
		return runAsync(t, e, `const r = await fetch("/echo", { method: "POST", body: `+body+` }); return await r.text()`)
	}
	assert.Equal(t, "POST|text/plain;charset=UTF-8|1|a", post(`"a"`))
	assert.Equal(t, "POST|application/x-www-form-urlencoded;charset=UTF-8|3|a=1", post(`new URLSearchParams("a=1")`))
	assert.Equal(t, "POST|image/x|1|a", post(`new Blob(["a"], { type: "image/x" })`))
	assert.Equal(t, "POST||2|ab", post(`new Uint8Array([97, 98])`))
	assert.Equal(t, "POST|a/b|1|a", post(`"a", headers: { "Content-Type": "a/b" }`))
	// a stream that ends at once has its length
	assert.Equal(t, "POST||3|abc", post(`new Blob(["abc"]).stream()`))
	assert.Equal(t, "POST||0|", post(`new ReadableStream({ start(c) { c.close(); } })`))

	// forms, also with XMLHttpRequest, and as a response
	fd := `const fd = new FormData(); fd.append("x", "a\nb"); fd.append('y"z', "é"); fd.append("f", new Blob([new Uint8Array([0, 255, 13, 10])]));
fd.append("g", new File(["1"], "n.png", { type: "image/png" })); fd.append("g", new File(["2"], "n"), "m.txt");
`
	want := `x="a\r\nb";f=blob,application/octet-stream,"\x00\xff\r\n";g=n.png,image/png,"1";g=m.txt,application/octet-stream,"2";`
	assert.Equal(t, want, runAsync(t, e, fd+`return await (await fetch("/form", { method: "POST", body: fd })).text()`))
	assert.Equal(t, want+" loadstart progress load loadend", runAsync(t, e, fd+`const x = new XMLHttpRequest(), log = []; x.open("POST", "/form");
for (const t of ["loadstart", "progress", "load", "loadend"]) x.upload["on" + t] = e => log.push(e.type);
await new Promise(r => { x.onload = r; x.send(fd); }); return x.responseText + " " + log.join(" ")`))
	assert.Equal(t, `a\r\nb,é,4,n.png,image/png,2`, runAsync(t, e, fd+`const f = await new Response(fd).formData();
return [f.get("x").replace("\r\n", "\\r\\n"), f.get('y"z'), f.get("f").size, f.get("g").name, f.get("g").type, f.getAll("g").length].join()`))
	assert.Equal(t, "TypeError", runAsync(t, e, `try { await new Response("x", { headers: { "content-type": "multipart/form-data" } }).formData(); } catch (e) { return e.name; }`))

	// a stream that goes on is sent as it is written
	run(t, e, `var ctl, done = null, canceled = null; const live = o => {
	done = canceled = null;
	fetch(o.url || "/parts", { method: "POST", duplex: "half", signal: o.signal, body: new ReadableStream({ start(c) { ctl = c; }, cancel(e) { canceled = String(e && e.name); } }) })
		.then(r => r.text()).then(t => { done = t; }, e => { done = "failed: " + e.name; }); };
live({}); ctl.enqueue(new Uint8Array([97])); 0`)
	is := func(src string, want any) {
		t.Helper()
		var s any
		if !assert.Eventually(t, func() bool { s = run(t, e, src); return s == want }, 5*time.Second, 2*time.Millisecond) {
			t.Logf("got %v, want %v", s, want)
		}
	}
	assert.Equal(t, "a", got(t, parts))
	run(t, e, `ctl.enqueue(new Uint8Array([98, 99])); 0`)
	assert.Equal(t, "bc", got(t, parts))
	run(t, e, `ctl.close(); 0`)
	is(`done`, "-1 [chunked]")

	// aborted, failed, and refused
	run(t, e, `var ac = new AbortController(); live({ signal: ac.signal }); ctl.enqueue(new Uint8Array([97])); 0`)
	assert.Equal(t, "a", got(t, parts))
	run(t, e, `ac.abort(); 0`)
	is(`done + " " + canceled`, "failed: AbortError AbortError")
	assert.Equal(t, "/parts", got(t, gone))
	run(t, e, `live({}); ctl.enqueue(new Uint8Array([97])); 0`)
	assert.Equal(t, "a", got(t, parts))
	run(t, e, `ctl.error(new RangeError("x")); 0`)
	is(`done`, "failed: RangeError")
	assert.Equal(t, "/parts", got(t, gone))
	run(t, e, `live({}); ctl.enqueue("text"); 0`)
	is(`done + " " + canceled`, "failed: TypeError TypeError")
	run(t, e, `live({ url: "http://127.0.0.1:1/" }); 0`)
	is(`done + " " + canceled`, "failed: TypeError TypeError")

	// a large one, whole
	n := 3 << 20
	assert.Equal(t, fmt.Sprintf("POST||-1|%d", n), runAsync(t, e, `let i = 0; const r = await fetch("/echo", { method: "POST", body: new ReadableStream({
	pull(c) { if (i++ < 48) c.enqueue(new Uint8Array(65536).fill(97)); else c.close(); } }) }); const s = await r.text(); return s.replace(/a+$/, a => a.length)`))
}

// TestFileInput tests the files of the inputs of forms.
func TestFileInput(t *testing.T) {
	srv, _, _, _ := uploadServer(t)
	var asked []*html.Node
	ask := make(chan string, 10)
	posted := make(chan string, 10)
	e, doc := uploadEngine(t, srv, `<form action="/form" method="post" enctype="multipart/form-data"><input name="x" value="1">
<input type="file" name="f" id="f"><button name="g" value="go">Go</button></form>`, Options{
		ChooseFiles: func(n *html.Node) { asked = append(asked, n); ask <- "asked" },
		Submit: func(url, contentType string, body []byte) {
			parts, err := parseMultipart(body, contentType)
			assert.NoError(t, err)
			s := ""
			for _, p := range parts {
				s += fmt.Sprintf("%s,%v,%s,%s,%q;", p.name, p.file, p.Name, p.Type, p.Data)
			}
			posted <- s
		},
	})
	var input, button *html.Node
	for n := range doc.Descendants() {
		if n.Data == "input" {
			input = n
		} else if n.Data == "button" {
			button = n
		}
	}
	run(t, e, `var f = document.getElementById("f"), log = []; f.addEventListener("change", e => log.push(e.type + f.files[0].name + e.isTrusted)); f.form.addEventListener("input", e => log.push(e.type)); 0`)
	assert.Equal(t, "0  true null", run(t, e, `[f.files.length, f.value, f.files.item(0) === null, document.querySelector("input").files].map(x => x === null ? "null" : x).join(" ")`))
	run(t, e, `f.form.requestSubmit(); 0`)
	assert.Equal(t, `x,false,,,"1";f,true,,application/octet-stream,"";`, got(t, posted))

	// a dialog only after the user does something
	run(t, e, `f.click(); 0`)
	e.Wait()
	assert.Empty(t, ask)
	run(t, e, `document.querySelector("button").addEventListener("click", e => { e.preventDefault(); f.click(); }); 0`)
	e.Dispatch(button, "click", nil, nil)
	got(t, ask)
	assert.Equal(t, []*html.Node{input}, asked)

	mod := time.UnixMilli(1234567)
	e.SetFiles(input, []File{{Name: "a.png", Type: "image/png", Modified: mod, Data: []byte("\x00\xff")}})
	e.Wait()
	assert.Equal(t, "input changea.pngtrue", run(t, e, `log.join(" ")`))
	assert.Equal(t, `C:\fakepath\a.png 2 1234567 true`, run(t, e, `[f.value, f.files[0].size, f.files[0].lastModified, f.files[0] instanceof File].join(" ")`))
	v, has, _, _ := e.ControlState(input)
	assert.True(t, has)
	assert.Equal(t, `C:\fakepath\a.png`, v)
	run(t, e, `f.form.requestSubmit(document.querySelector("button")); 0`)
	assert.Equal(t, `x,false,,,"1";f,true,a.png,image/png,"\x00\xff";g,false,,,"go";`, got(t, posted))

	assert.Equal(t, "InvalidStateError", run(t, e, `try { f.value = "/etc/passwd"; } catch (e) { e.name }`))
	run(t, e, `f.value = ""; 0`)
	assert.EqualValues(t, 0, run(t, e, `f.files.length`))
	run(t, e, `f.files = [new File(["x"], "made.txt")]; 0`)
	assert.Equal(t, "made.txt", run(t, e, `new FormData(f.form).get("f").name`))
	run(t, e, `f.form.reset(); 0`)
	assert.EqualValues(t, 0, run(t, e, `f.files.length`))
}
