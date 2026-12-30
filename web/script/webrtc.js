// The classes of WebRTC (see webrtc.go), with data channels only, loaded
// when a page first uses them. h has what they need of the prelude.
(function (D, h) {
	"use strict";
	const { domException, EventTarget, Event, MessageEvent, Blob, newCallback, defineSimpleHandlers } = h;
	const fail = (name, method, msg) => domException(name, "Failed to execute '" + method + "' on 'RTCPeerConnection': " + msg);
	const internal = Symbol("rtc"); // for objects that scripts can not construct
	const hidden = (o, v) => { Object.defineProperty(o, "_r", { value: v }); return v; };
	const str = v => v === undefined || v === null ? null : String(v);

	class RTCSessionDescription {
		constructor(init) {
			if (!init || typeof init !== "object" || !["offer", "pranswer", "answer", "rollback"].includes(init.type)) {
				throw new TypeError("Failed to construct 'RTCSessionDescription': The provided value of 'type' is not a valid enum value of type RTCSdpType.");
			}
			this.type = init.type;
			this.sdp = init.sdp === undefined ? "" : String(init.sdp);
		}
		toJSON() { return { type: this.type, sdp: this.sdp }; }
	}

	class RTCIceCandidate {
		constructor(init) {
			init = init || {};
			const mid = str(init.sdpMid), line = init.sdpMLineIndex === undefined || init.sdpMLineIndex === null ? null : Number(init.sdpMLineIndex);
			if (mid === null && line === null) throw new TypeError("Failed to construct 'RTCIceCandidate': sdpMid and sdpMLineIndex are both null.");
			this.candidate = init.candidate === undefined ? "" : String(init.candidate);
			this.sdpMid = mid;
			this.sdpMLineIndex = line;
			const f = this.candidate.replace(/^(a=)?candidate:/, "").trim().split(/\s+/);
			const ext = {};
			for (let i = 8; i + 1 < f.length; i += 2) ext[f[i]] = f[i + 1];
			const ok = f.length >= 8 && f[6] === "typ";
			const set = (k, v) => { this[k] = ok && v !== undefined ? v : null; };
			set("foundation", f[0]);
			set("component", f[1] === "2" ? "rtcp" : "rtp");
			set("protocol", String(f[2]).toLowerCase());
			set("priority", Number(f[3]));
			set("address", f[4]);
			set("port", Number(f[5]));
			set("type", f[7]);
			set("tcpType", ext.tcptype);
			set("relatedAddress", ext.raddr);
			set("relatedPort", ext.rport === undefined ? undefined : Number(ext.rport));
			this.usernameFragment = str(init.usernameFragment) || ext.ufrag || null;
		}
		toJSON() { return { candidate: this.candidate, sdpMid: this.sdpMid, sdpMLineIndex: this.sdpMLineIndex, usernameFragment: this.usernameFragment }; }
	}

	class RTCPeerConnectionIceEvent extends Event {
		constructor(type, init) { super(type, init); this.candidate = init && init.candidate || null; this.url = init && init.url || null; }
	}
	class RTCDataChannelEvent extends Event {
		constructor(type, init) { super(type, init); this.channel = init.channel; }
	}
	class RTCError extends h.DOMException {
		constructor(init, message = "") { super(message, "OperationError"); this.errorDetail = init && init.errorDetail || "data-channel-failure"; }
	}
	class RTCErrorEvent extends Event {
		constructor(type, init) { super(type, init); this.error = init.error; }
	}

	class RTCDataChannel extends EventTarget {
		constructor(key, pc, id, label, init) {
			if (key !== internal) throw new TypeError("Illegal constructor");
			super();
			hidden(this, { pc, id, label, init, state: "connecting", binary: "arraybuffer", threshold: 0, extra: 0 });
			pc._r.channels.set(id, this);
		}
		get label() { return this._r.label; }
		get ordered() { return this._r.init.ordered !== false; }
		get maxPacketLifeTime() { return nullish(this._r.init.maxPacketLifeTime); }
		get maxRetransmits() { return nullish(this._r.init.maxRetransmits); }
		get protocol() { return this._r.init.protocol || ""; }
		get negotiated() { return !!this._r.init.negotiated; }
		get id() { return nullish(this._r.init.id); }
		get reliable() { return this.maxPacketLifeTime === null && this.maxRetransmits === null; }
		get readyState() { return this._r.state; }
		get bufferedAmount() { return (this._r.state === "closed" ? 0 : D.rtcBuffered(this._r.pc._r.id, this._r.id) || 0) + this._r.extra; }
		get bufferedAmountLowThreshold() { return this._r.threshold; }
		set bufferedAmountLowThreshold(v) { this._r.threshold = Math.max(0, Math.trunc(Number(v)) || 0); D.rtcThreshold(this._r.pc._r.id, this._r.id, this._r.threshold); }
		get binaryType() { return this._r.binary; }
		set binaryType(v) { if (v === "blob" || v === "arraybuffer") this._r.binary = v; }
		send(data) {
			const bad = (name, msg) => domException(name, "Failed to execute 'send' on 'RTCDataChannel': " + msg);
			if (arguments.length === 0) throw new TypeError("Failed to execute 'send' on 'RTCDataChannel': 1 argument required, but only 0 present.");
			const r = this._r;
			if (r.state === "connecting") throw bad("InvalidStateError", "RTCDataChannel.readyState is not 'open'");
			if (data instanceof Blob) data = data._data;
			else if (!(data instanceof ArrayBuffer || ArrayBuffer.isView(data))) data = String(data);
			const size = typeof data === "string" ? (data.length * 3 > maxMessage ? D.encodeUTF8(data).byteLength : 0) : data.byteLength;
			if (size > maxMessage) throw new TypeError("Failed to execute 'send' on 'RTCDataChannel': The message is larger than " + maxMessage + " bytes");
			if (r.state !== "open") throw bad("InvalidStateError", "RTCDataChannel.readyState is not 'open'");
			const err = D.rtcSend(r.pc._r.id, r.id, data);
			if (err) throw bad("OperationError", err);
		}
		close() {
			const r = this._r;
			if (r.state === "closing" || r.state === "closed") return;
			r.state = "closing";
			// (after it is made, if it was just created)
			r.pc._r.run(() => D.rtcCloseChannel(r.pc._r.id, r.id));
		}
	}
	const nullish = v => v === undefined || v === null ? null : v;
	const maxMessage = 262144;
	defineSimpleHandlers(RTCDataChannel, ["open", "message", "error", "closing", "close", "bufferedamountlow"]);

	// readConfig returns what the connection uses of a configuration.
	function readConfig(c) {
		if (c !== undefined && c !== null && typeof c !== "object") throw new TypeError("Failed to construct 'RTCPeerConnection': The provided value is not of type 'RTCConfiguration'.");
		c = c || {};
		const servers = [];
		for (const s of c.iceServers || []) {
			const urls = s.urls === undefined ? s.url : s.urls; // (url is the old one)
			if (urls === undefined) throw new TypeError("Failed to construct 'RTCPeerConnection': Failed to read the 'urls' property from 'RTCIceServer': Required member is undefined.");
			const list = Array.isArray(urls) ? urls.map(String) : [String(urls)];
			if (list.length === 0) throw domException("SyntaxError", "Failed to construct 'RTCPeerConnection': urls is empty");
			for (const u of list) {
				if (!/^(stun|turn)s?:[^/]/i.test(u)) throw domException("SyntaxError", "Failed to construct 'RTCPeerConnection': '" + u + "' is not a valid stun or turn URL.");
				if (/^turn/i.test(u) && (s.username === undefined || s.credential === undefined)) {
					throw domException("InvalidAccessError", "Failed to construct 'RTCPeerConnection': Both username and credential are required when the URL scheme is \"turn\" or \"turns\".");
				}
			}
			servers.push({ URLs: list, Username: str(s.username) || "", Credential: str(s.credential) || "" });
		}
		return JSON.stringify({ Servers: servers, Relay: c.iceTransportPolicy === "relay", Pool: Math.min(255, Math.max(0, Number(c.iceCandidatePoolSize) || 0)) });
	}

	let count = 0;
	const peers = new Map(); // those that are not closed
	class RTCPeerConnection extends EventTarget {
		constructor(config) {
			super();
			const conf = readConfig(config), id = ++count;
			const r = hidden(this, { id, config: config || {}, signaling: "stable", gathering: "new", ice: "new", conn: "new", channels: new Map(), nchan: 0,
				remote: { current: null, pending: null }, local: null, restart: false, needed: false, pending: 0, waiting: [] });
			// run calls the function after the operations before it are done
			r.run = f => { if (r.pending === 0) f(); else r.waiting.push(f); };
			D.rtcNew(id, conf);
			peers.set(id, this);
		}
		get signalingState() { return this._r.signaling; }
		get iceGatheringState() { return this._r.gathering; }
		get iceConnectionState() { return this._r.ice; }
		get connectionState() { return this._r.conn; }
		get canTrickleIceCandidates() { const d = this.remoteDescription; return d ? /^a=ice-options:.*\btrickle\b/m.test(d.sdp) : null; }
		get pendingLocalDescription() { return local(this, true); }
		get currentLocalDescription() { return local(this, false); }
		get localDescription() { return local(this, true) || local(this, false); }
		get pendingRemoteDescription() { return this._r.remote.pending; }
		get currentRemoteDescription() { return this._r.remote.current; }
		get remoteDescription() { return this._r.remote.pending || this._r.remote.current; }
		get sctp() { return this.localDescription && this.remoteDescription ? { maxMessageSize: maxMessage, maxChannels: 65535, state: this._r.conn === "connected" ? "connected" : this._r.conn === "closed" ? "closed" : "connecting" } : null; }
		get peerIdentity() { return Promise.reject(domException("NotSupportedError", "identities are not supported")); }
		getConfiguration() { return Object.assign({ iceServers: [], iceTransportPolicy: "all", bundlePolicy: "balanced", rtcpMuxPolicy: "require", iceCandidatePoolSize: 0 }, this._r.config); }
		setConfiguration(config) {
			if (this._r.signaling === "closed") throw fail("InvalidStateError", "setConfiguration", "The RTCPeerConnection's signalingState is 'closed'.");
			readConfig(config); // (its servers are those that it was made with)
			this._r.config = config || {};
		}
		createOffer(a, b, c) {
			// (or with callbacks, as the old one)
			const opts = (typeof a === "function" ? c : a) || {};
			return legacy(a, b, op(this, "createOffer", "offer", "", "", !!opts.iceRestart || takeRestart(this)));
		}
		createAnswer(a, b) { return legacy(a, b, op(this, "createAnswer", "answer")); }
		setLocalDescription(desc, a, b) {
			const type = desc && desc.type || "", sdp = desc && desc.sdp || "";
			return legacy(a, b, op(this, "setLocalDescription", "local", type, sdp, !sdp && type !== "rollback" && takeRestart(this)));
		}
		setRemoteDescription(desc, a, b) {
			try { desc = new RTCSessionDescription(desc); } catch (e) { return Promise.reject(e); }
			return legacy(a, b, op(this, "setRemoteDescription", "remote", desc.type, desc.sdp).then(() => { }), desc);
		}
		addIceCandidate(c, a, b) {
			if (c === undefined || c === null || c.candidate === "") return legacy(a, b, Promise.resolve()); // the end of them
			let init;
			try { init = JSON.stringify(new RTCIceCandidate(c)); } catch (e) { return Promise.reject(e); }
			return legacy(a, b, op(this, "addIceCandidate", "candidate", "", init));
		}
		restartIce() { this._r.restart = true; if (this.localDescription) queueMicrotask(() => this._r.signaling === "stable" && this.dispatchEvent(new Event("negotiationneeded"))); }
		createDataChannel(label, init) {
			const r = this._r;
			if (arguments.length === 0) throw new TypeError("Failed to execute 'createDataChannel' on 'RTCPeerConnection': 1 argument required, but only 0 present.");
			if (r.signaling === "closed") throw fail("InvalidStateError", "createDataChannel", "The RTCPeerConnection's signalingState is 'closed'.");
			init = init || {};
			const bad = msg => new TypeError("Failed to execute 'createDataChannel' on 'RTCPeerConnection': " + msg);
			label = String(label);
			const o = { ordered: init.ordered === undefined ? true : !!init.ordered };
			for (const k of ["maxPacketLifeTime", "maxRetransmits", "id"]) {
				if (init[k] === undefined || init[k] === null) continue;
				const n = Number(init[k]);
				if (!(n >= 0 && n <= 65535)) throw bad(k + " is not valid");
				o[k] = Math.trunc(n);
			}
			if (init.protocol !== undefined) o.protocol = String(init.protocol);
			if (o.maxPacketLifeTime !== undefined && o.maxRetransmits !== undefined) throw bad("RTCDataChannel cannot have both maxPacketLifeTime and maxRetransmits");
			if (label.length > 65535 || (o.protocol || "").length > 65535) throw bad("the label or protocol is too long");
			if (init.negotiated) {
				if (o.id === undefined) throw bad("RTCDataChannel cannot be negotiated without an id");
				if (o.id === 65535) throw bad("the id is not valid");
				o.negotiated = true;
			} else {
				delete o.id;
			}
			const c = new RTCDataChannel(internal, this, ++r.nchan, label, o);
			D.rtcChannel(r.id, r.nchan, label, JSON.stringify(o));
			return c;
		}
		getStats() {
			const r = this._r, stats = new Map(), timestamp = performance.timeOrigin + performance.now();
			stats.set("P", { id: "P", timestamp, type: "peer-connection", dataChannelsOpened: Array.from(r.channels.values()).filter(c => c._r.state !== "connecting").length, dataChannelsClosed: 0 });
			for (const [id, c] of r.channels) stats.set("D" + id, { id: "D" + id, timestamp, type: "data-channel", label: c.label, protocol: c.protocol, dataChannelIdentifier: c.id, state: c.readyState });
			return Promise.resolve(stats);
		}
		getSenders() { return []; }
		getReceivers() { return []; }
		getTransceivers() { return []; }
		getLocalStreams() { return []; }
		getRemoteStreams() { return []; }
		addTrack() { throw fail("NotSupportedError", "addTrack", "Audio and video are not supported."); }
		addTransceiver() { throw fail("NotSupportedError", "addTransceiver", "Audio and video are not supported."); }
		addStream() { throw fail("NotSupportedError", "addStream", "Audio and video are not supported."); }
		removeTrack() { }
		close() {
			const r = this._r;
			if (r.signaling === "closed") return;
			r.local = { pending: local(this, true), current: local(this, false) };
			r.signaling = r.ice = r.conn = "closed";
			r.waiting = [];
			D.rtcClose(r.id);
			peers.delete(r.id);
			const cs = Array.from(r.channels.values()).filter(c => c._r.state !== "closed");
			for (const c of cs) c._r.state = "closed";
			if (cs.length) setTimeout(() => { for (const c of cs) c.dispatchEvent(new Event("close")); }, 0);
		}
	}
	defineSimpleHandlers(RTCPeerConnection, ["negotiationneeded", "icecandidate", "icecandidateerror", "signalingstatechange", "iceconnectionstatechange",
		"icegatheringstatechange", "connectionstatechange", "track", "addstream", "removestream", "datachannel"]);

	const takeRestart = pc => { const v = pc._r.restart; pc._r.restart = false; return v; };
	function local(pc, pending) {
		const r = pc._r;
		if (r.local) return r.local[pending ? "pending" : "current"];
		const d = D.rtcLocal(r.id, pending);
		return d ? new RTCSessionDescription({ type: d[0], sdp: d[1] }) : null;
	}
	// legacy calls the given callbacks, if any, with the result.
	function legacy(ok, bad, p) {
		if (typeof ok !== "function") return p;
		p.then(ok, typeof bad === "function" ? bad : () => { });
		return Promise.resolve();
	}
	// op does an operation of the connection, which are done in order.
	function op(pc, method, name, type = "", sdp = "", restart = false) {
		const r = pc._r;
		if (r.signaling === "closed") return Promise.reject(fail("InvalidStateError", method, "The RTCPeerConnection's signalingState is 'closed'."));
		return new Promise((resolve, reject) => {
			r.pending++;
			D.rtcDo(r.id, newCallback((err, msg, state, dtype, dsdp) => {
				r.pending--;
				if (r.signaling === "closed") return;
				const changed = state !== r.signaling;
				r.signaling = state;
				if (!err) {
					if (name === "remote") {
						const d = type === "rollback" ? null : new RTCSessionDescription({ type, sdp });
						if (type === "answer") { r.remote.current = d; r.remote.pending = null; } else r.remote.pending = d;
					} else if (name === "local" && state === "stable" && type !== "rollback") {
						r.remote.current = r.remote.pending || r.remote.current;
						r.remote.pending = null;
					}
				}
				if (changed) pc.dispatchEvent(new Event("signalingstatechange"));
				if (err) reject(err === "TypeError" ? new TypeError(msg) : fail(err, method, msg));
				else resolve(dtype ? new RTCSessionDescription({ type: dtype, sdp: dsdp }) : undefined);
				if (r.pending > 0) return;
				for (const f of r.waiting.splice(0)) f();
				if (r.needed) {
					r.needed = false;
					setTimeout(() => events.negotiationneeded(pc, r), 0);
				}
			}), name, type, sdp, restart);
		});
	}

	// state sets a state of the connection, with its event.
	const state = (key, event) => (pc, r, v) => {
		if (v === "closed") v = key === "gathering" ? r[key] : "failed"; // the other side closed it
		if (r[key] === v) return;
		r[key] = v;
		pc.dispatchEvent(new Event(event));
	};
	const events = {
		negotiationneeded(pc, r) {
			// after the operations that are being done; if it is not stable
			// then, there is another event when it is, if still needed
			if (r.pending) r.needed = true;
			else if (r.signaling === "stable") pc.dispatchEvent(new Event("negotiationneeded"));
		},
		icecandidate(pc, r, c) { pc.dispatchEvent(new RTCPeerConnectionIceEvent("icecandidate", { candidate: c ? new RTCIceCandidate(JSON.parse(c)) : null })); },
		icegatheringstate: state("gathering", "icegatheringstatechange"),
		iceconnectionstate: state("ice", "iceconnectionstatechange"),
		connectionstate: state("conn", "connectionstatechange"),
		datachannel(pc, r, id, label, init) {
			pc.dispatchEvent(new RTCDataChannelEvent("datachannel", { channel: new RTCDataChannel(internal, pc, id, label, JSON.parse(init)) }));
		},
	};
	const channelEvents = {
		open(c, r, id) {
			if (r.state !== "connecting") return;
			r.state = "open";
			r.init.id = id;
			c.dispatchEvent(new Event("open"));
		},
		message(c, r, data) {
			if (r.state !== "open") return;
			if (typeof data !== "string" && r.binary === "blob") data = new Blob([data]);
			c.dispatchEvent(new MessageEvent("message", { data, origin: "" }));
		},
		bufferedamountlow(c, r) { if (r.state === "open") c.dispatchEvent(new Event("bufferedamountlow")); },
		error(c, r, msg) { if (r.state !== "closed") c.dispatchEvent(new RTCErrorEvent("error", { error: new RTCError(null, msg) })); },
		closed(c, r) {
			if (r.state === "closed") return;
			if (r.state === "open") { r.state = "closing"; c.dispatchEvent(new Event("closing")); }
			r.state = "closed";
			r.pc._r.channels.delete(r.id);
			c.dispatchEvent(new Event("close"));
		},
	};
	D.rtcEvents((id, name, ...args) => {
		const pc = peers.get(id);
		if (!pc) return;
		if (events[name]) { events[name](pc, pc._r, ...args); return; }
		const c = pc._r.channels.get(args[0]);
		if (c) channelEvents[name](c, c._r, ...args.slice(1));
	});
	return { RTCPeerConnection, RTCSessionDescription, RTCIceCandidate, RTCDataChannel, RTCPeerConnectionIceEvent, RTCDataChannelEvent, RTCError, RTCErrorEvent };
})
