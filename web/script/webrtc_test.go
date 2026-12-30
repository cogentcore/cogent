// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

//go:build !js

package script

import (
	"net"
	neturl "net/url"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// rtcEngine returns an engine with functions of scripts to connect two
// connections, and a function that runs the body of an async function.
func rtcEngine(t *testing.T) (*Engine, func(src string) string) {
	e, _ := testEngine(t, `<html><body></body></html>`, nil)
	t.Cleanup(e.Close)
	_, err := e.RunString(`
		var log = [], all = [];
		const once = (o, name) => new Promise(r => o.addEventListener(name, r, { once: true }));
		// signal sends the candidates of a to b, and offers and answers
		function wire(a, b) {
			for (const [x, y] of [[a, b], [b, a]]) x.onicecandidate = e => {
				if (!e.candidate) return;
				all.push(e.candidate.candidate);
				y.addIceCandidate(JSON.parse(JSON.stringify(e.candidate)));
			};
		}
		async function connect(a, b) {
			wire(a, b);
			await a.setLocalDescription(await a.createOffer());
			await b.setRemoteDescription(a.localDescription);
			await b.setLocalDescription(await b.createAnswer());
			await a.setRemoteDescription(b.localDescription);
		}`)
	require.NoError(t, err)
	return e, func(src string) string {
		t.Helper()
		_, err := e.RunString(`var result = null; (async () => { ` + src + ` })().then(v => { result = "=" + (typeof v === "string" ? v : JSON.stringify(v)); }, e => { result = "!" + e.name + ": " + e.message; })`)
		require.NoError(t, err)
		for range 2000 {
			v, err := e.RunString("result")
			require.NoError(t, err)
			if s, ok := v.(string); ok {
				return strings.TrimPrefix(s, "=")
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatal("no result")
		return ""
	}
}

// localIPs returns the addresses of this computer.
func localIPs(t *testing.T) []string {
	addrs, err := net.InterfaceAddrs()
	require.NoError(t, err)
	var ips []string
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && !n.IP.IsLoopback() {
			ips = append(ips, n.IP.String())
		}
	}
	return ips
}

// TestRTCDataChannel tests the messages of data channels between two
// connections, which do not have the addresses of this computer.
func TestRTCDataChannel(t *testing.T) {
	_, run := rtcEngine(t)
	assert.Equal(t, `["stable","new","new","new",null,null]`, run(`const p = new RTCPeerConnection(); const r = [p.signalingState, p.iceGatheringState, p.iceConnectionState, p.connectionState, p.localDescription, p.remoteDescription]; p.close(); return r;`))
	got := run(`
		globalThis.a = new RTCPeerConnection(); globalThis.b = new RTCPeerConnection();
		for (const [n, p] of [["a", a], ["b", b]]) p.onsignalingstatechange = () => log.push(n + " " + p.signalingState);
		const ch = a.createDataChannel("chat", { protocol: "p", maxRetransmits: 3, ordered: false });
		globalThis.ch = ch;
		const before = [ch.readyState, ch.id, ch.maxRetransmits, ch.ordered];
		const remote = once(b, "datachannel"), opened = once(ch, "open"), connected = new Promise(r => { a.onconnectionstatechange = () => a.connectionState === "connected" && r(); });
		await connect(a, b);
		globalThis.rc = (await remote).channel;
		await opened; await connected;
		const msgs = []; let done;
		const all = new Promise(r => { done = r; });
		rc.onmessage = e => { msgs.push(typeof e.data === "string" ? e.data : e.data.constructor.name + e.data.byteLength); if (msgs.length === 5) done(); };
		ch.send("héllo"); ch.send(""); ch.send(new Uint8Array([1, 2, 3]).subarray(1)); ch.send(new Blob(["abcd"])); ch.send(new ArrayBuffer(200000));
		await all;
		const back = once(ch, "message");
		ch.binaryType = "blob";
		rc.send(new Uint8Array([104, 105]));
		return [before, rc.label, rc.protocol, rc.maxRetransmits, rc.ordered, rc.readyState, typeof ch.id, msgs, await (await back).data.text(), log, a.sctp.maxMessageSize, (await a.getStats()).size];`)
	assert.Equal(t, `[["connecting",null,3,false],"chat","p",3,false,"open","number",["héllo","","ArrayBuffer2","ArrayBuffer4","ArrayBuffer200000"],"hi",["a have-local-offer","b have-remote-offer","b stable","a stable"],262144,2]`, got)

	// what a page can get has none of the addresses of this computer
	seen := run(`return all.concat(a.localDescription.sdp, b.localDescription.sdp, (await a.createOffer()).sdp, JSON.stringify(Array.from((await a.getStats()).values()))).join("\n");`)
	assert.Contains(t, seen, ".local ")
	assert.Contains(t, seen, "typ host")
	for _, ip := range localIPs(t) {
		assert.NotContains(t, seen, ip)
	}

	// closing: what was sent before gets there
	assert.Equal(t, `["closing",40,"closed","closed","InvalidStateError"]`, run(`
		let n = 0; rc.onmessage = () => n++;
		for (let i = 0; i < 40; i++) ch.send(new ArrayBuffer(50000));
		const cs = Promise.all([once(ch, "close"), once(rc, "close")]);
		ch.close();
		const st = ch.readyState;
		await cs;
		let err; try { ch.send("x"); } catch (e) { err = e.name; }
		return [st, n, ch.readyState, rc.readyState, err];`))
	assert.Equal(t, `["closed","closed","InvalidStateError","closed"]`, run(`
		const c2 = a.createDataChannel("two"), r2 = (await once(b, "datachannel")).channel;
		if (c2.readyState !== "open") await once(c2, "open");
		const closed = Promise.all([once(c2, "close"), once(r2, "close")]);
		a.close();
		await closed;
		return [a.signalingState, a.connectionState, await a.createOffer().catch(e => e.name), r2.readyState];`))
}

// TestRTCNegotiation tests other ways to connect.
func TestRTCNegotiation(t *testing.T) {
	_, run := rtcEngine(t)
	// perfect negotiation, with offers from both sides at the same time
	assert.Equal(t, `["open","open"]`, run(`
		const a = new RTCPeerConnection(), b = new RTCPeerConnection();
		const setup = (me, other, polite) => {
			let making = false, ignore = false;
			me.onnegotiationneeded = async () => { making = true; try { await me.setLocalDescription(); other().get({ d: me.localDescription }); } finally { making = false; } };
			me.onicecandidate = e => other().get({ c: e.candidate });
			return { get: async m => {
				if (m.d) {
					ignore = !polite && m.d.type === "offer" && (making || me.signalingState !== "stable");
					if (ignore) return;
					await me.setRemoteDescription(m.d);
					if (m.d.type === "offer") { await me.setLocalDescription(); other().get({ d: me.localDescription }); }
				} else try { await me.addIceCandidate(m.c); } catch (e) { if (!ignore) throw e; }
			} };
		};
		const A = setup(a, () => B, true), B = setup(b, () => A, false);
		const x = a.createDataChannel("x"), y = b.createDataChannel("y");
		await Promise.all([once(x, "open"), once(y, "open")]);
		const r = [x.readyState, y.readyState]; a.close(); b.close(); return r;`))
	// the scripts roll back
	assert.Equal(t, `["have-local-offer","stable",null,"open","InvalidStateError"]`, run(`
		const a = new RTCPeerConnection(), b = new RTCPeerConnection(), x = a.createDataChannel("x");
		await a.setLocalDescription();
		const r = [a.signalingState];
		await a.setLocalDescription({ type: "rollback" });
		r.push(a.signalingState, a.localDescription);
		const open = once(x, "open");
		await connect(a, b); await open;
		r.push(x.readyState, await a.setLocalDescription({ type: "rollback" }).catch(e => e.name));
		a.close(); b.close(); return r;`))
	// all candidates in the descriptions, which are changed, negotiated
	// channels, and callbacks
	assert.Equal(t, `["one","complete"]`, run(`
		const a = new RTCPeerConnection({ iceServers: [] }), b = new RTCPeerConnection();
		const x = a.createDataChannel("n", { negotiated: true, id: 5 }), y = b.createDataChannel("n", { negotiated: true, id: 5 });
		const gathered = p => new Promise(r => { p.onicecandidate = e => e.candidate || r(); });
		const o = await a.createOffer(), ga = gathered(a);
		await a.setLocalDescription({ type: "offer", sdp: o.sdp.replace(/a=ice-options:.*\r\n/, "") });
		await ga;
		await new Promise((ok, bad) => b.setRemoteDescription(new RTCSessionDescription(a.localDescription), ok, bad));
		const gb = gathered(b);
		await b.setLocalDescription();
		await gb;
		const m = once(y, "message"), op = once(x, "open");
		await a.setRemoteDescription(b.localDescription);
		await op;
		x.send("one");
		const r = [(await m).data, a.iceGatheringState]; a.close(); b.close(); return r;`))
	// an offer with audio, which is rejected
	assert.Equal(t, `["answer",true,true]`, run(`
		const a = new RTCPeerConnection(), b = new RTCPeerConnection();
		a.createDataChannel("x");
		let sdp = (await a.createOffer()).sdp;
		const get = re => sdp.match(re)[0];
		sdp = sdp.replace(/a=group:BUNDLE.*/, "a=group:BUNDLE 0 9") + ["m=audio 9 UDP/TLS/RTP/SAVPF 111", "c=IN IP4 0.0.0.0", "a=setup:actpass", "a=mid:9", get(/a=ice-ufrag:.*/), get(/a=ice-pwd:.*/), "a=sendrecv", "a=rtcp-mux", "a=rtpmap:111 opus/48000/2", ""].join("\r\n");
		await b.setRemoteDescription({ type: "offer", sdp });
		const d = await b.createAnswer();
		a.close(); b.close();
		return [d.type, /m=audio 0 |a=inactive/.test(d.sdp), /m=application 9 /.test(d.sdp)];`))
}

// TestRTCErrors tests what is not valid.
func TestRTCErrors(t *testing.T) {
	_, run := rtcEngine(t)
	for src, want := range map[string]string{
		`new RTCPeerConnection({ iceServers: [{ urls: "http://x" }] })`:   "SyntaxError",
		`new RTCPeerConnection({ iceServers: [{ urls: "turn:x.com" }] })`: "InvalidAccessError",
		`new RTCPeerConnection({ iceServers: [{}] })`:                     "TypeError",
		`new RTCDataChannel()`:               "TypeError",
		`new RTCIceCandidate({})`:            "TypeError",
		`p.createDataChannel("x").send("a")`: "InvalidStateError",
		`p.createDataChannel("x", { maxRetransmits: 1, maxPacketLifeTime: 1 })`:                         "TypeError",
		`p.createDataChannel("x", { negotiated: true })`:                                                "TypeError",
		`await p.createAnswer()`:                                                                        "InvalidStateError",
		`await p.setRemoteDescription({ type: "offer", sdp: "bad" })`:                                   "OperationError",
		`await p.setRemoteDescription({ type: "x" })`:                                                   "TypeError",
		`await p.addIceCandidate({ candidate: "candidate:1 1 udp 1 1.2.3.4 5 typ host", sdpMid: "0" })`: "InvalidStateError",
		`p.addTrack({})`:                      "NotSupportedError",
		`p.close(); p.createDataChannel("x")`: "InvalidStateError",
	} {
		assert.Equal(t, want, run(`const p = new RTCPeerConnection(); try { `+src+`; return "none"; } catch (e) { return e.name; } finally { p.close(); }`), src)
	}
}

// TestRTCHidden tests that the addresses of this computer are not in what
// a page gets, for all types of candidates.
func TestRTCHidden(t *testing.T) {
	p := &rtcPeer{name: "abc.local"}
	for in, want := range map[string]string{
		"candidate:1 1 udp 2130706431 192.168.1.5 5000 typ host":                                       "candidate:1 1 udp 2130706431 abc.local 5000 typ host",
		"candidate:1 1 udp 2130706431 fd00::5 5000 typ host ufrag x":                                   "candidate:1 1 udp 2130706431 abc.local 5000 typ host ufrag x",
		"a=candidate:1 1 udp 16 8.1.2.3 5000 typ srflx raddr 192.168.1.5 rport 5000 generation 0\r\nx": "a=candidate:1 1 udp 16 8.1.2.3 5000 typ srflx raddr 0.0.0.0 rport 0 generation 0\r\nx",
		"candidate:1 1 udp 16 2001:db8::1 5000 typ relay raddr fd00::5 rport 5000":                     "candidate:1 1 udp 16 2001:db8::1 5000 typ relay raddr :: rport 0",
	} {
		assert.Equal(t, want, p.hideIPs(in))
	}
	localNames.Store("abc.local", "192.168.1.5")
	defer localNames.Delete("abc.local")
	assert.Equal(t, "candidate:1 1 udp 21 192.168.1.5 5000 typ host x", resolveNames("candidate:1 1 udp 21 ABC.local 5000 typ host x"))
	assert.Equal(t, "candidate:1 1 udp 21 other.local 5000 typ host x", resolveNames("candidate:1 1 udp 21 other.local 5000 typ host x"))
}

// TestRTCServers tests a STUN server, which gives a candidate without the
// local address, and one that is blocked, and that closing the page closes
// its connections.
func TestRTCServers(t *testing.T) {
	conn, err := net.ListenPacket("udp4", "0.0.0.0:0")
	require.NoError(t, err)
	defer conn.Close()
	asked := make(chan bool, 100)
	go func() { // a server that says that the address is 8.1.2.3:4660
		buf := make([]byte, 1500)
		for {
			n, from, err := conn.ReadFrom(buf)
			if err != nil {
				return
			}
			if n < 20 {
				continue
			}
			asked <- true
			resp := append([]byte{1, 1, 0, 12}, buf[4:20]...)
			resp = append(resp, 0, 1, 0, 8, 0, 1, 0x12, 0x34, 8, 1, 2, 3)
			conn.WriteTo(resp, from)
		}
	}()
	_, port, _ := net.SplitHostPort(conn.LocalAddr().String())
	ips, _ := routeIPs()
	e, run := rtcEngine(t)
	gather := `const p = new RTCPeerConnection({ iceServers: [{ urls: "stun:` + net.JoinHostPort(ips[0].String(), port) + `" }] });
		p.createDataChannel("x"); const cs = [];
		const done = new Promise(r => { p.onicecandidate = e => e.candidate ? cs.push(e.candidate) : r(); });
		await p.setLocalDescription(); await done;
		return cs.map(c => [c.type, c.address.replace(/.*\.local/, "local"), c.relatedAddress].join(" ")).join();`
	assert.Contains(t, run(gather), "srflx 8.1.2.3 0.0.0.0")
	assert.NotEmpty(t, asked)
	for len(asked) > 0 {
		<-asked
	}
	old := BlockURL
	BlockURL = func(u *neturl.URL) bool { return u.Hostname() == ips[0].String() }
	defer func() { BlockURL = old }()
	assert.NotContains(t, run(gather), "srflx")
	assert.Empty(t, asked)

	p := e.peer(1)
	require.NotNil(t, p)
	e.Close()
	assert.Error(t, p.ctx.Err())
	assert.Eventually(t, func() bool { return p.conn().ConnectionState().String() == "closed" }, 3*time.Second, 10*time.Millisecond)
	_, ok := localNames.Load(p.name)
	assert.False(t, ok)
}
