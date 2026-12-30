// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package script

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

// TestStreams tests the streams of scripts: each case is the body of an
// async function that returns the given string.
func TestStreams(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Write([]byte(r.Method + " " + string(b)))
	}))
	defer srv.Close()
	e, _ := testEngine(t, `<html><body></body></html>`, map[string]string{"/data": "héllo"})
	run(t, e, `
		var server = "`+srv.URL+`";
		var of = (...chunks) => new ReadableStream({ start(c) { chunks.forEach(x => c.enqueue(x)); c.close(); } });
		var all = async s => { const a = []; for await (const x of s) a.push(x); return a.join(); };
		var err = async p => { try { return "no error: " + await p; } catch (e) { return e && e.name || String(e); } };
		var tick = () => new Promise(r => setTimeout(r, 5));`)
	for _, tt := range []struct{ name, src, want string }{
		{"read", `const r = of(1, 2).getReader(); const a = [await r.read(), await r.read(), await r.read()]; await r.closed; return JSON.stringify(a);`,
			`[{"value":1,"done":false},{"value":2,"done":false},{"done":true}]`},
		{"pull", `let n = 0; const s = new ReadableStream({ async pull(c) { await tick(); if (++n > 3) c.close(); else c.enqueue(n); } }); return await all(s);`, "1,2,3"},
		{"backpressure", `let n = 0; const s = new ReadableStream({ pull(c) { c.enqueue(++n); } }, { highWaterMark: 3 }); await tick(); const m = n; await s.getReader().read(); await tick(); return m + " " + n;`, "3 4"},
		{"size", `let n = 0; new ReadableStream({ pull(c) { n++; c.enqueue(new Uint8Array(4)); } }, new ByteLengthQueuingStrategy({ highWaterMark: 10 })); await tick(); return String(n);`, "3"},
		{"error", `const s = new ReadableStream({ pull(c) { c.error(new RangeError("x")); } }); const r = s.getReader(); return await err(r.read()) + " " + await err(r.closed);`, "RangeError RangeError"},
		{"pull error", `const s = new ReadableStream({ pull() { throw new RangeError("x"); } }); return await err(s.getReader().read());`, "RangeError"},
		{"locked", `const s = of(1); const r = s.getReader(); const a = s.locked + " " + await err((async () => s.getReader())()) + " " + await err(s.cancel()); r.releaseLock(); return a + " " + s.locked + " " + await err(r.read()) + " " + await all(s);`,
			"true TypeError TypeError false TypeError 1"},
		{"release pending", `const s = new ReadableStream(); const r = s.getReader(); const p = r.read(); r.releaseLock(); return await err(p);`, "TypeError"},
		{"cancel", `let got; const s = new ReadableStream({ cancel(x) { got = x; } }); await s.cancel("why"); return got + " " + (await s.getReader().read()).done;`, "why true"},
		{"break", `let got = "none"; const s = new ReadableStream({ pull(c) { c.enqueue(1); }, cancel() { got = "canceled"; } }); for await (const x of s) break; return got + " " + s.locked;`, "canceled false"},
		{"from", `return await all(ReadableStream.from([1, Promise.resolve(2), 3]));`, "1,2,3"},
		{"tee", `const [a, b] = of(1, 2, 3).tee(); return await all(a) + " " + await all(b);`, "1,2,3 1,2,3"},
		{"tee cancel", `let got; const s = new ReadableStream({ cancel(x) { got = x; } }); const [a, b] = s.tee(); const p = a.cancel("a"); await tick(); const before = String(got); await Promise.all([p, b.cancel("b")]); return before + " " + got.join();`, "undefined a,b"},
		{"tee error", `let c; const [a, b] = new ReadableStream({ start(x) { c = x; } }).tee(); c.error(new RangeError("x")); return await err(all(a)) + " " + await err(all(b));`, "RangeError RangeError"},
		{"write", `const got = []; const s = new WritableStream({ async write(x) { await tick(); got.push(x); }, close() { got.push("close"); } }); const w = s.getWriter(); w.write(1); w.write(2); const d = w.desiredSize; await w.close(); await w.closed; return got.join() + " " + d + " " + await err(w.write(3));`, "1,2,close -1 TypeError"},
		{"write ready", `let go; const s = new WritableStream({ write() { return new Promise(r => { go = r; }); } }); const w = s.getWriter(); await w.ready; w.write(1); let ready = false; w.ready.then(() => { ready = true; }); await tick(); const a = ready; go(); await tick(); return a + " " + ready;`, "false true"},
		{"write error", `const s = new WritableStream({ write() { throw new RangeError("x"); } }); const w = s.getWriter(); return [await err(w.write(1)), await err(w.write(2)), await err(w.closed), await err(w.close())].join();`, "RangeError,RangeError,RangeError,TypeError"},
		{"write abort", `let got, sig; const s = new WritableStream({ start(c) { sig = c.signal; }, abort(x) { got = x; } }); const w = s.getWriter(); await w.abort("why"); return got + " " + sig.aborted + " " + await err(w.closed);`, "why true why"},
		{"pipe", `const got = []; await of(1, 2, 3).pipeTo(new WritableStream({ async write(x) { await tick(); got.push(x); }, close() { got.push("close"); } })); return got.join();`, "1,2,3,close"},
		{"pipe source error", `let got; let n = 0; const s = new ReadableStream({ pull(c) { if (n++) c.error("bad"); else c.enqueue(1); } }); const e = await err(s.pipeTo(new WritableStream({ abort(x) { got = x; } }))); return e + " " + got + " " + s.locked;`, "bad bad false"},
		{"pipe dest error", `let got; const s = new ReadableStream({ pull(c) { c.enqueue(1); }, cancel(x) { got = x; } }); return await err(s.pipeTo(new WritableStream({ write() { throw "bad"; } }))) + " " + got;`, "bad bad"},
		{"pipe signal", `let got = []; const c = new AbortController(); const s = new ReadableStream({ cancel(x) { got.push("cancel " + x.name); } }); const p = s.pipeTo(new WritableStream({ abort(x) { got.push("abort " + x.name); } }), { signal: c.signal }); await tick(); c.abort(); return await err(p) + " " + got.sort().join();`, "AbortError abort AbortError,cancel AbortError"},
		{"pipe keep", `const d = new WritableStream(); await of(1).pipeTo(d, { preventClose: true }); const w = d.getWriter(); await w.write(2); return "open";`, "open"},
		{"transform", `const t = new TransformStream({ transform(x, c) { c.enqueue(x); c.enqueue(x * 10); }, flush(c) { c.enqueue("end"); } }); return await all(of(1, 2).pipeThrough(t));`, "1,10,2,20,end"},
		{"transform identity", `return await all(of(1, 2, 3).pipeThrough(new TransformStream()));`, "1,2,3"},
		{"transform error", `return await err(all(of(1).pipeThrough(new TransformStream({ transform() { throw new RangeError("x"); } }))));`, "RangeError"},
		{"transform terminate", `return await all(of(1, 2, 3).pipeThrough(new TransformStream({ transform(x, c) { c.enqueue(x); if (x === 2) c.terminate(); } })));`, "1,2"},
		{"text", `return await all(of("a\u00e9", "\ud83d", "\ude00").pipeThrough(new TextEncoderStream()).pipeThrough(new TextDecoderStream()));`, "aé,😀"},
		{"text split", `return (await all(of(...Array.from(new TextEncoder().encode("é€😀!")).map(x => new Uint8Array([x]))).pipeThrough(new TextDecoderStream()))).replaceAll(",", "");`, "é€😀!"},
		{"decoder", `const d = new TextDecoder(); const b = new TextEncoder().encode("a€"); return d.decode(b.subarray(0, 2), { stream: true }) + "|" + d.decode(b.subarray(2), { stream: true }) + "|" + d.decode();`, "a|€|"},
		{"decoder cut", `const d = new TextDecoder(); return d.decode(new Uint8Array([0x61, 0xE2]), { stream: true }) + "|" + d.decode();`, "a|\uFFFD"},
		{"fetch body", `const r = await fetch("/data"); const a = r.bodyUsed; const s = await all(r.body.pipeThrough(new TextDecoderStream())); return a + " " + s + " " + r.bodyUsed + " " + await err(r.text());`, "false héllo true TypeError"},
		{"fetch body unread", `const r = await fetch("/data"); r.body; return await r.text() + " " + r.bodyUsed;`, "héllo true"},
		{"fetch reader", `const r = await fetch("/data"); const rd = r.body.getReader(), d = new TextDecoder(); let s = ""; for (;;) { const { value, done } = await rd.read(); if (done) break; s += d.decode(value, { stream: true }); } return s + " " + await err(r.text());`, "héllo TypeError"},
		{"used body", `const r = new Response("x"); await r.text(); return r.body.getReader().read().then(x => String(x.done));`, "true"},
		{"no body", `return String(new Response().body) + String(new Response(null, { status: 204 }).body) + String(new Request("/x").body);`, "nullnullnull"},
		{"response of stream", `return await new Response(of("a", "b").pipeThrough(new TextEncoderStream())).text() + " " + await err(new Response(of("a")).text());`, "ab TypeError"},
		{"response clone", `const r = new Response(of("a", "b").pipeThrough(new TextEncoderStream())); const c = r.clone(); return await r.text() + " " + await c.text();`, "ab ab"},
		{"fetched clone", `const r = await fetch("/data"); r.body; const c = r.clone(); return await r.text() + " " + await c.text();`, "héllo héllo"},
		{"request of stream", `const r = await fetch(server, { method: "POST", duplex: "half", body: of("a", "b").pipeThrough(new TextEncoderStream()) }); return await r.text();`, "POST ab"},
		{"request clone", `const q = new Request(server, { method: "POST", body: of("a", "b").pipeThrough(new TextEncoderStream()) }); const c = q.clone(); return await (await fetch(q)).text() + " " + await c.text();`, "POST ab ab"},
		{"blob", `return await all(new Blob(["a", "é"]).stream().pipeThrough(new TextDecoderStream()));`, "aé"},
		{"bytes", `const s = new ReadableStream({ type: "bytes", pull(c) { c.enqueue(new Uint8Array([1, 2])); c.close(); } }); return await err((async () => s.getReader({ mode: "byob" }))()) + " " + (await s.getReader().read()).value.join();`, "TypeError 1,2"},
		{"illegal", `return await err((async () => new ReadableStreamDefaultController())());`, "TypeError"},
		{"names", `return [ReadableStream, WritableStream, TransformStream, TextDecoderStream, CountQueuingStrategy].map(c => typeof c.prototype).join();`, "object,object,object,object,object"},
	} {
		run(t, e, `var got = null; (async () => { `+tt.src+` })().then(x => { got = x; }, x => { got = "failed: " + (x && x.stack || x); }); 0`)
		var got any
		assert.Eventually(t, func() bool { got = run(t, e, `got`); return got != nil }, 3*time.Second, 2*time.Millisecond, tt.name)
		assert.Equal(t, tt.want, got, tt.name)
	}
}

// TestBlobBytes tests that blobs keep binary data, also through object URLs,
// data URLs, responses and requests.
func TestBlobBytes(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Content-Type", "image/png")
		if r.Method == "POST" {
			io.Copy(w, r.Body)
			return
		}
		w.Write([]byte{0x89, 'P', 0xFF, 0})
	}))
	defer srv.Close()
	e, _ := testEngine(t, `<html><body></body></html>`, nil)
	run(t, e, `
		var server = "`+srv.URL+`/";
		var bin = new Uint8Array([0x89, 80, 255, 0]);
		var hex = b => Array.from(new Uint8Array(b), x => x.toString(16)).join();
		var read = (how, b) => new Promise(r => { const f = new FileReader(); f.onload = () => r(f.result); f[how](b); });`)
	for _, tt := range []struct{ name, src, want string }{
		{"bytes", `const b = new Blob([bin]); return b.size + " " + hex(await b.arrayBuffer());`, "4 89,50,ff,0"},
		{"copy", `const a = new Uint8Array([1, 2]); const b = new Blob([a]); a[0] = 9; new Uint8Array(await b.arrayBuffer())[1] = 9; return hex(await b.arrayBuffer());`, "1,2"},
		{"parts", `const b = new Blob([bin.subarray(2), "é", new Blob([bin.buffer]), 1], { type: "Image/PNG" }); return b.size + " " + b.type + " " + hex(await b.arrayBuffer());`, "9 image/png ff,0,c3,a9,89,50,ff,0,31"},
		{"text", `const b = new Blob(["aé€"]); return b.size + " " + await b.text() + " " + await read("readAsText", b);`, "6 aé€ aé€"},
		{"slice", `const b = new Blob([bin]); return hex(await b.slice(1, 3).arrayBuffer()) + " " + hex(await b.slice(-1).arrayBuffer());`, "50,ff 0"},
		{"stream", `const r = await new Blob([bin]).stream().getReader().read(); return hex(r.value);`, "89,50,ff,0"},
		{"data URL", `return await read("readAsDataURL", new Blob([bin], { type: "image/png" }));`, "data:image/png;base64,iVD/AA=="},
		{"buffer", `return hex(await read("readAsArrayBuffer", new Blob([bin])));`, "89,50,ff,0"},
		{"object URL", `const u = URL.createObjectURL(new Blob([bin], { type: "image/png" })); const r = await fetch(u); return r.headers.get("content-type") + " " + hex(await r.arrayBuffer());`, "image/png 89,50,ff,0"},
		{"fetched", `const b = await (await fetch(server, { headers: { "x-test": "1" } })).blob(); return b.type + " " + hex(await b.arrayBuffer());`, "image/png 89,50,ff,0"},
		{"posted", `const r = await fetch(server, { method: "POST", body: new Blob([bin]) }); return hex(await r.arrayBuffer());`, "89,50,ff,0"},
		{"XMLHttpRequest", `const b = await new Promise(r => { const x = new XMLHttpRequest(); x.open("GET", server); x.setRequestHeader("x-test", "1"); x.responseType = "blob"; x.onload = () => r(x.response); x.send(); }); return b.type + " " + hex(await b.arrayBuffer());`, "image/png 89,50,ff,0"},
	} {
		assert.Equal(t, tt.want, runAsync(t, e, tt.src), tt.name)
	}
}

// runAsync returns the result of the given body of an async function.
func runAsync(t *testing.T, e *Engine, src string) any {
	t.Helper()
	run(t, e, `var got = null; (async () => { `+src+` })().then(x => { got = x; }, x => { got = "failed: " + (x && x.stack || x); }); 0`)
	var got any
	assert.Eventually(t, func() bool { got = run(t, e, `got`); return got != nil }, 5*time.Second, 2*time.Millisecond, src)
	return got
}

// TestFetchLive tests the responses of fetch that come as they are read.
func TestFetchLive(t *testing.T) {
	gone := make(chan string, 10)    // the paths of the requests that were canceled
	step := make(chan struct{}, 100) // lets the server send the next part
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Headers", "*")
		part := func(s string) { io.WriteString(w, s); w.(http.Flusher).Flush() }
		switch r.URL.Path {
		case "/steps":
			for _, s := range []string{"a", "b", "c"} {
				part(s)
				select {
				case <-step:
				case <-r.Context().Done():
					return
				}
			}
		case "/slow": // in parts, whatever is read
			for _, s := range []string{`{"a":`, `"\u00e9`, `x"}`} {
				part(s)
				time.Sleep(60 * time.Millisecond)
			}
		case "/broken":
			w.Header().Set("Content-Length", "100")
			part("a")
			time.Sleep(60 * time.Millisecond)
		case "/bad":
			w.WriteHeader(http.StatusBadRequest)
			part("bad ")
			time.Sleep(60 * time.Millisecond)
			part("request")
		case "/big":
			b := strings.Repeat("x", 1<<20)
			for range 5 {
				part(b)
			}
		case "/headers":
			<-r.Context().Done()
			gone <- r.URL.Path
		default:
			part("a")
			<-r.Context().Done()
			gone <- r.URL.Path
		}
	}))
	defer srv.Close()
	e, logs := testEngine(t, `<html><body></body></html>`, nil)
	run(t, e, `
		var get = (path, init) => fetch("`+srv.URL+`" + path, Object.assign({ method: "GET", headers: { "x-test": "1" } }, init));
		var err = async p => { try { return "no error: " + await p; } catch (e) { return e && e.name || String(e); } };
		var text = v => new TextDecoder().decode(v);
		var wait = ms => new Promise(r => setTimeout(r, ms));`)

	// each part is read before the next one is sent
	assert.Equal(t, "a", runAsync(t, e, `window.rd = (await get("/steps")).body.getReader(); return text((await rd.read()).value);`))
	step <- struct{}{}
	assert.Equal(t, "b", runAsync(t, e, `return text((await rd.read()).value);`))
	step <- struct{}{}
	step <- struct{}{}
	assert.Equal(t, "c true", runAsync(t, e, `return text((await rd.read()).value) + " " + (await rd.read()).done;`))

	wantGone := func(path string) {
		t.Helper()
		select {
		case p := <-gone:
			assert.Equal(t, path, p)
		case <-time.After(3 * time.Second):
			t.Error("not canceled:", path)
		}
	}
	for _, tt := range []struct{ name, src, want, gone string }{
		{"json", `return (await (await get("/slow")).json()).a;`, "éx", ""},
		{"text with body", `const r = await get("/slow"); r.body; const s = await r.text(); return s.length + " " + r.bodyUsed + " " + await err(r.text());`, "15 true TypeError", ""},
		{"clone", `const r = await get("/slow"), c = r.clone(); const [a, b] = await Promise.all([r.json(), c.json()]); return a.a + b.a;`, "éxéx", ""},
		{"pipe", `let s = ""; for await (const x of (await get("/slow")).body.pipeThrough(new TextDecoderStream())) s += x; return JSON.parse(s).a;`, "éx", ""},
		{"big", `return String((await (await get("/big")).arrayBuffer()).byteLength);`, "5242880", ""},
		{"big stream", `let n = 0; for await (const x of (await get("/big")).body) { n += x.length; await wait(1); } return String(n);`, "5242880", ""},
		{"broken text", `return await err((await get("/broken")).text());`, "TypeError", ""},
		{"broken stream", `const rd = (await get("/broken")).body.getReader(); return text((await rd.read()).value) + " " + await err(rd.read());`, "a TypeError", ""},
		{"error status", `const r = await get("/bad"); return r.status + " " + await r.text();`, "400 bad request", ""},
		{"cancel", `const rd = (await get("/cancel")).body.getReader(); await rd.read(); await rd.cancel(); return String((await rd.read()).done);`, "true", "/cancel"},
		{"break", `for await (const x of (await get("/break")).body) break; return "ok";`, "ok", "/break"},
		{"abort headers", `const c = new AbortController(); setTimeout(() => c.abort(), 20); return await err(get("/headers", { signal: c.signal }));`, "AbortError", "/headers"},
		{"abort read", `const c = new AbortController(); const rd = (await get("/abort", { signal: c.signal })).body.getReader(); await rd.read(); setTimeout(() => c.abort(), 10); return await err(rd.read()) + " " + await err(rd.closed);`, "AbortError AbortError", "/abort"},
		{"abort text", `const c = new AbortController(); const r = await get("/aborttext", { signal: c.signal }); setTimeout(() => c.abort(), 10); return await err(r.text());`, "AbortError", "/aborttext"},
		{"abort before read", `const c = new AbortController(); const r = await get("/abortunread", { signal: c.signal }); c.abort(); return await err(r.text()) + " " + await err(r.body && r.text());`, "AbortError TypeError", "/abortunread"},
		{"abort reason", `const c = new AbortController(); c.abort(new RangeError("x")); return await err(get("/x", { signal: c.signal }));`, "RangeError", ""},
		{"timeout", `return await err((await get("/timeout", { signal: AbortSignal.timeout(80) })).text());`, "TimeoutError", "/timeout"},
	} {
		assert.Equal(t, tt.want, runAsync(t, e, tt.src), tt.name)
		if tt.gone != "" {
			wantGone(tt.gone)
		}
	}
	assert.NotContains(t, logText(logs), "canceled")
	assert.Contains(t, logText(logs), "400 Bad Request: bad request")

	// a body that stops coming, and the end of the page
	e.Wait()
	e.fetchIdle = 100 * time.Millisecond
	assert.Equal(t, "TypeError", runAsync(t, e, `return await err((await get("/idle")).text());`))
	wantGone("/idle")
	e.fetchIdle = fetchIdle
	runAsync(t, e, `var keep = await get("/closed"); return "ok";`)
	e.Close()
	wantGone("/closed")
}
