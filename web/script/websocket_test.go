// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package script

import (
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	neturl "net/url"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// socketServer returns a server of WebSockets, which echoes the messages,
// except for those that are commands, and a channel of the codes that its
// connections were closed with.
func socketServer(t *testing.T) (*httptest.Server, chan int) {
	closed := make(chan int, 100)
	up := websocket.Upgrader{Subprotocols: []string{"chat", "echo"}, CheckOrigin: func(r *http.Request) bool { return true }, EnableCompression: true}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/refused":
			http.Error(w, "no", http.StatusForbidden)
			return
		case "/slow":
			<-r.Context().Done()
			return
		}
		c, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer c.Close()
		for {
			typ, data, err := c.ReadMessage()
			if err != nil {
				code := -1
				if ce, ok := err.(*websocket.CloseError); ok {
					code = ce.Code
				}
				closed <- code
				return
			}
			switch string(data) {
			case "headers":
				data = []byte(r.Header.Get("Origin") + "|" + r.Header.Get("Cookie") + "|" + r.Header.Get("Accept"))
			case "bye":
				c.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(4001, "bye é"), time.Now().Add(time.Second))
				continue
			case "drop":
				return
			case "invalid":
				data = []byte{'a', 0xFF}
			case "many":
				for i := range 500 {
					c.WriteMessage(websocket.TextMessage, []byte(strings.Repeat("x", i)))
				}
				data = []byte("done")
			}
			if c.WriteMessage(typ, data) != nil {
				return
			}
		}
	}))
	t.Cleanup(srv.Close)
	return srv, closed
}

// TestWebSocket tests the WebSockets of scripts: each case is the body of an
// async function that returns the given string.
func TestWebSocket(t *testing.T) {
	srv, _ := socketServer(t)
	e, _ := testEngine(t, `<html><body></body></html>`, nil)
	jar, _ := cookiejar.New(nil)
	su, _ := neturl.Parse(srv.URL)
	jar.SetCookies(su, []*http.Cookie{{Name: "a", Value: "1"}})
	e.opts.Cookies = jar
	ws := "ws" + strings.TrimPrefix(srv.URL, "http")
	run(t, e, `
		var ws = "`+ws+`", http = "`+srv.URL+`";
		var err = f => { try { return "no error: " + f(); } catch (e) { return e.name; } };
		var event = (s, type) => new Promise(r => s.addEventListener(type, r, { once: true }));
		var open = async (path, ps) => { const s = new WebSocket(ws + (path || "/"), ps); await event(s, "open"); return s; };
		var ended = s => new Promise(r => { let a = ""; s.onerror = () => { a = "error "; }; s.onclose = e => r(a + e.code + " " + e.reason + " " + e.wasClean + " " + s.readyState); });
		var say = async (s, x) => { s.send(x); return (await event(s, "message")).data; };`)
	for _, tt := range []struct{ name, src, want string }{
		{"echo", `const s = new WebSocket(ws); const a = s.url === ws + "/", b = s.readyState; await event(s, "open"); return a + " " + b + " " + s.readyState + " " + await say(s, "héllo") + " " + s.bufferedAmount;`, "true 0 1 héllo 0"},
		{"http url", `const s = new WebSocket(http + "/x?y"); await event(s, "open"); return String(s.url === ws + "/x?y");`, "true"},
		{"relative", `return new WebSocket("/chat").url;`, "wss://example.com/chat"},
		{"handlers", `return await new Promise(r => { const s = new WebSocket(ws); s.onopen = () => s.send("x"); s.onmessage = e => r(e.data + " " + (e.origin === ws) + " " + (e.target === s)); });`, "x true true"},
		{"order", `const s = await open(); const got = []; for (let i = 0; i < 200; i++) s.send(String(i)); await new Promise(r => { s.onmessage = e => { got.push(e.data); if (got.length === 200) r(); }; }); return String(got.every((x, i) => x === String(i)));`, "true"},
		{"many", `const s = await open(); let n = 0; s.send("many"); await new Promise(r => { s.onmessage = e => { if (e.data === "done") r(); else if (e.data.length === n) n++; }; }); return String(n);`, "500"},
		{"blob", `const s = await open(); const b = await say(s, new Uint8Array([1, 2, 255]).subarray(1)); return (b instanceof Blob) + " " + new Uint8Array(await b.arrayBuffer()).join();`, "true 2,255"},
		{"send blob", `const s = await open(); s.binaryType = "arraybuffer"; s.binaryType = "bad"; const b = await say(s, new Blob(["ab"])); return s.binaryType + " " + (b instanceof ArrayBuffer) + " " + new Uint8Array(b).join();`, "arraybuffer true 97,98"},
		{"sent copy", `const s = await open(); s.binaryType = "arraybuffer"; const a = new Uint8Array([1, 2]); s.send(a); a[0] = 9; return new Uint8Array((await event(s, "message")).data).join();`, "1,2"},
		{"protocol", `const s = await open("/", ["other", "echo"]); return s.protocol + "|" + (await open()).protocol;`, "echo|"},
		{"headers", `return await say(await open(), "headers");`, "https://example.com||"},
		{"close", `const s = await open(); const p = ended(s); s.send("x"); s.close(3001, "done"); const st = s.readyState; s.close(); s.send("abc"); const n = s.bufferedAmount; return st + " " + (n >= 3) + " " + await p + " " + (s.bufferedAmount === 3);`, "2 true 3001  true 3 true"},
		{"close no code", `const s = await open(); const p = ended(s); s.close(); return await p;`, "1005  true 3"},
		{"server close", `const s = await open(); const p = ended(s); s.send("bye"); return await p;`, "4001 bye é true 3"},
		{"drop", `const s = await open(); const p = ended(s); s.send("drop"); return await p;`, "error 1006  false 3"},
		{"invalid text", `const s = await open(); const p = ended(s); s.send("invalid"); return await p;`, "error 1006  false 3"},
		{"refused", `return await ended(new WebSocket(ws + "/refused"));`, "error 1006  false 3"},
		{"close connecting", `const s = new WebSocket(ws + "/slow"); const p = ended(s); s.close(); return await p;`, "error 1006  false 3"},
		{"not secure", `return await ended(new WebSocket("ws://example.org/"));`, "error 1006  false 3"},
		{"errors", `const s = await open(); return [() => new WebSocket("ftp://x/"), () => new WebSocket(ws + "/#x"), () => new WebSocket(ws, ["a", "A"]), () => new WebSocket(ws, "a b"), () => new WebSocket(ws).send("x"), () => s.close(1001), () => s.close(1000, "x".repeat(124)), () => s.send()].map(err).join();`,
			"SyntaxError,SyntaxError,SyntaxError,SyntaxError,InvalidStateError,InvalidAccessError,SyntaxError,TypeError"},
		{"constants", `return [WebSocket.CONNECTING, WebSocket.OPEN, WebSocket.CLOSING, WebSocket.CLOSED, WebSocket.prototype.OPEN].join();`, "0,1,2,3,1"},
		{"worker", `const w = new Worker(URL.createObjectURL(new Blob(["const s = new WebSocket('" + ws + "'); s.onopen = () => s.send('w'); s.onmessage = e => postMessage(e.data);"]))); return (await event(w, "message")).data;`, "w"},
	} {
		run(t, e, `var got = null; (async () => { `+tt.src+` })().then(x => { got = x; }, x => { got = "failed: " + (x && x.stack || x); }); 0`)
		var got any
		assert.Eventually(t, func() bool { got = run(t, e, `got`); return got != nil }, 3*time.Second, 2*time.Millisecond, tt.name)
		assert.Equal(t, tt.want, got, tt.name)
	}
}

// TestWebSocketCookies tests that the cookies of a site are only sent with
// the WebSockets of its own pages, and that they can be set by them.
func TestWebSocketCookies(t *testing.T) {
	for _, tt := range []struct {
		url, page string
		want      bool
	}{
		{"wss://example.com/", "https://example.com/x", true},
		{"wss://chat.example.com/", "https://www.example.com/", true},
		{"wss://example.org/", "https://example.com/", false},
		{"wss://a.github.io/", "https://b.github.io/", false},
		{"ws://10.0.0.1/", "http://11.0.0.1/", false},
		{"ws://10.0.0.1:80/", "http://10.0.0.1:81/", true},
	} {
		u, err := neturl.Parse(tt.url)
		require.NoError(t, err)
		assert.Equal(t, tt.want, sameSite(u, tt.page), tt.url+" "+tt.page)
	}
}

// TestWebSocketClosePage tests that the WebSockets of a page are closed with
// it, and that those of blocked hosts do not connect.
func TestWebSocketClosePage(t *testing.T) {
	srv, closed := socketServer(t)
	ws := "ws" + strings.TrimPrefix(srv.URL, "http")
	e, logs := testEngine(t, `<html><body></body></html>`, nil)
	BlockURL = func(u *neturl.URL) bool { return u.Hostname() == "localhost" }
	defer func() { BlockURL = nil }()
	run(t, e, `var opened = 0; var s = new WebSocket("`+ws+`"); s.onopen = () => { opened++; };
		var failed = 0; var b = new WebSocket("ws://localhost:1/"); b.onerror = () => { failed++; }; 0`)
	assert.Eventually(t, func() bool { return run(t, e, `opened + failed`) == int64(2) }, 3*time.Second, 2*time.Millisecond)
	assert.Contains(t, logText(logs), "it is blocked")
	e.Close()
	select {
	case code := <-closed:
		assert.Equal(t, websocket.CloseGoingAway, code)
	case <-time.After(3 * time.Second):
		t.Error("the WebSocket was not closed")
	}
}
