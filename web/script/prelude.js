// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

// The DOM and web APIs of a page, on top of the Go functions of __dom
// (dom.go, net.go). Nodes are referred to by ids, which are wrapped in one
// object each (wrap). It runs before the scripts of the page.

(function (g, D) {
	"use strict";

	// Promise is the native one, which the prelude schedules with (as for
	// queueMicrotask), even if a page replaces it (core-js on BBC does,
	// with a Promise that schedules with queueMicrotask).
	const Promise = g.Promise;
	const promiseThen = Promise.prototype.then; // which core-js also replaces
	const resolvedPromise = Promise.resolve();
	// The native then makes its promise with the species of the constructor
	// of the promise, which core-js sets to its polyfill, whose microtasks
	// are queueMicrotask, which made another of its promises: a loop that
	// stopped the scripts of bbc.com. This promise keeps the native one.
	{
		const NativePromise = Promise;
		Object.defineProperty(resolvedPromise, "constructor", { value: { [Symbol.species]: NativePromise } });
	}

	// WeakRef and FinalizationRegistry, which the engine does not have (the
	// scripts of google.com use WeakRef): the references are strong, and
	// the finalizers are never called.
	if (typeof g.WeakRef === "undefined") {
		g.WeakRef = class WeakRef {
			constructor(target) { this._target = target; }
			deref() { return this._target; }
		};
	}
	if (typeof g.FinalizationRegistry === "undefined") {
		g.FinalizationRegistry = class FinalizationRegistry {
			register() {}
			unregister() { return false; }
		};
	}

	// Proxy, whose apply and construct traps get copies of the arrays of
	// arguments that the engine gives them: those are on the stack of the
	// engine, so a trap that keeps one sees it overwritten by later calls
	// (fun-hooks, in the ad scripts of media.net on nytimes.com, queues the
	// calls of its hooks until it is ready, which then got functions for
	// their arguments; fixed in goja branch fix-proxy-args). Only the
	// handlers of functions are wrapped (no other target is called), with a
	// proxy, as traps can be set after a proxy is made (as fun-hooks does).
	{
		const NativeProxy = g.Proxy;
		const slice = Array.prototype.slice;
		const handlerTraps = {
			get(h, k, r) {
				const v = Reflect.get(h, k, r);
				if (typeof v !== "function") return v;
				if (k === "apply") return function (t, self, args) { return v.call(this, t, self, slice.call(args)); };
				if (k === "construct") return function (t, args, nt) { return v.call(this, t, slice.call(args), nt); };
				return v;
			},
		};
		const handlerOf = (t, h) => typeof t === "function" && h !== null && typeof h === "object" ? new NativeProxy(h, handlerTraps) : h;
		const Proxy = function Proxy(t, h) {
			if (new.target === undefined) throw new TypeError("Constructor Proxy requires 'new'");
			return new NativeProxy(t, handlerOf(t, h));
		};
		Proxy.revocable = function revocable(t, h) { return NativeProxy.revocable(t, handlerOf(t, h)); };
		Object.defineProperty(g, "Proxy", { value: Proxy, writable: true, configurable: true });
	}

	// ---- wrapping nodes ----

	const wrappers = new Map(); // id -> object
	const ID = Symbol("id");

	const tagClasses = {}; // tag name -> class of its elements

	// the namespaces of elements, by their URI
	const namespaces = { "http://www.w3.org/2000/svg": "svg", "http://www.w3.org/1998/Math/MathML": "math" };

	function wrap(id) {
		if (!id) return null;
		let w = wrappers.get(id);
		if (w) return w;
		let cls;
		switch (D.type(id)) {
			case 1: cls = D.ns(id) === "svg" ? (D.name(id) === "svg" ? SVGSVGElement : SVGElement) : D.ns(id).startsWith("xml") ? Element : (tagClasses[D.name(id)] || (D.name(id).includes("-") ? HTMLElement : HTMLUnknownElement)); break;
			case 3: cls = Text; break;
			case 4: cls = CDATASection; break;
			case 7: cls = ProcessingInstruction; break;
			case 8: cls = Comment; break;
			case 9: cls = D.isXML(id) ? XMLDocument : HTMLDocument; break;
			case 10: cls = DocumentType; break;
			case 11: cls = DocumentFragment; break;
			default: cls = Node;
		}
		w = Object.create(cls.prototype);
		Object.defineProperty(w, ID, { value: id });
		wrappers.set(id, w);
		if (registry.size && registry.has(D.name(id)) && !D.ns(id)) upgrade(w);
		return w;
	}

	// ---- custom elements ----

	const registry = new Map(); // name -> { cls, observed }
	const definedNames = new Map(); // class -> name
	const connectedSet = new WeakSet(); // the custom elements connected
	let upgrading = null; // the element that HTMLElement's constructor returns

	// upgrade runs the constructor of the class of the given custom element
	// on it (once), and its connectedCallback if it is in the document.
	function upgrade(w) {
		const def = registry.get(D.name(w[ID]));
		if (!def || w instanceof def.cls) return;
		upgrading = w;
		try {
			new def.cls();
		} catch (e) {
			reportError(e);
			return;
		} finally {
			upgrading = null;
		}
		if (typeof w.attributeChangedCallback === "function") {
			for (const n of def.observed) {
				const v = D.attr(w[ID], n);
				if (v !== null && v !== undefined) callReaction(w, "attributeChangedCallback", n, null, v);
			}
		}
		if (connected(w[ID])) connect(w[ID]);
	}

	function callReaction(w, name, ...args) {
		if (typeof w[name] !== "function") return;
		try { w[name](...args); } catch (e) { reportError(e); }
	}

	const shadowHosts = new Map(); // the id of a shadow root -> that of its host
	const shadows = new WeakMap(); // element -> { root, mode }

	// connected returns whether the node of the given id is in the document
	// (through the hosts of shadow roots).
	function connected(id) {
		const doc = D.doc();
		for (let n = id; n; n = D.parent(n) || shadowHosts.get(n)) if (n === doc) return true;
		return false;
	}

	// customIn returns the ids of the defined custom elements in the tree of
	// the node of the given id, including it, in tree order.
	function customIn(id) {
		if (!registry.size || !id) return [];
		const sel = [...registry.keys()].join(",");
		const ids = D.type(id) === 1 && D.matches(id, sel) ? [id] : [];
		return ids.concat(D.queryAll(id, sel));
	}

	function connect(id) {
		const w = wrap(id); // which upgrades it, and connects it then
		if (!(w instanceof HTMLElement) || connectedSet.has(w) || !registry.has(D.name(id)) || !(w instanceof registry.get(D.name(id)).cls)) return;
		connectedSet.add(w);
		callReaction(w, "connectedCallback");
	}

	function disconnect(id) {
		const w = wrappers.get(id);
		if (!w || !connectedSet.has(w)) return;
		connectedSet.delete(w);
		callReaction(w, "disconnectedCallback");
	}

	// the reactions of custom elements to the changes of the DOM
	{
		const insert = D.insert, remove = D.remove, setInner = D.setInner, write = D.write, setText = D.setText;
		const setAttr = D.setAttr, removeAttr = D.removeAttr;
		const removing = id => connected(id) ? customIn(id) : [];
		const childrenOf = id => D.type(id) === 11 ? D.children(id) : [id];
		D.insert = function (p, c, ref, repl) {
			if (!registry.size) return insert(p, c, ref, repl);
			const roots = childrenOf(c);
			const moved = [].concat(...roots.map(removing));
			insert(p, c, ref, repl);
			moved.forEach(disconnect);
			if (connected(p)) for (const r of roots) customIn(r).forEach(connect);
		};
		D.remove = function (id) {
			const ids = registry.size ? removing(id) : [];
			remove(id);
			ids.forEach(disconnect);
		};
		const replacing = (f) => function (id, v) {
			if (!registry.size) return f(id, v);
			const old = connected(id) ? [].concat(...D.children(id).map(customIn)) : [];
			f(id, v);
			old.forEach(disconnect);
			if (connected(id)) for (const c of D.children(id)) customIn(c).forEach(connect);
		};
		D.setInner = replacing(setInner);
		D.setText = replacing(setText);
		D.write = function (html) {
			write(html);
			customIn(D.doc()).forEach(connect);
		};
		const attrChanged = (id, n, f) => {
			const w = wrappers.get(id);
			const def = w && registry.get(D.name(id));
			if (!def || !def.observed.includes(n) || !(w instanceof def.cls)) return f();
			const old = D.attr(id, n);
			f();
			callReaction(w, "attributeChangedCallback", n, old === undefined ? null : old, D.attr(id, n));
		};
		D.setAttr = (id, n, v) => attrChanged(id, n, () => setAttr(id, n, v));
		D.removeAttr = (id, n) => attrChanged(id, n, () => removeAttr(id, n));
	}

	// the records of the changes of the DOM for the mutation observers (see
	// MutationObserver), made as the DOM is changed while any observe
	const mutationObservers = new Set();
	{
		const insert = D.insert, remove = D.remove, setInner = D.setInner, setText = D.setText;
		const setAttr = D.setAttr, removeAttr = D.removeAttr, setData = D.setData;
		const record = (type, target, init) => {
			for (const mo of mutationObservers) mo._record(type, target, init);
		};
		const nodes = ids => ids.map(wrap);
		const childList = (p, added, removed, prev, next) => record("childList", p, {
			addedNodes: nodes(added), removedNodes: nodes(removed),
			previousSibling: wrap(prev), nextSibling: wrap(next),
		});
		D.insert = function (p, c, ref, repl) {
			if (!mutationObservers.size) return insert(p, c, ref, repl);
			const added = D.type(c) === 11 ? D.children(c) : [c];
			const old = D.type(c) === 11 ? 0 : D.parent(c);
			if (old) childList(old, [], [c], D.prev(c), D.next(c));
			const prev = ref ? D.prev(ref) : D.last(p);
			insert(p, c, ref, repl);
			if (added.length) childList(p, added, [], prev, ref || 0);
		};
		D.remove = function (id) {
			const p = mutationObservers.size ? D.parent(id) : 0;
			if (!p) return remove(id);
			const prev = D.prev(id), next = D.next(id);
			remove(id);
			childList(p, [], [id], prev, next);
		};
		const replacing = f => function (id, v) {
			if (!mutationObservers.size) return f(id, v);
			if (D.type(id) === 3 || D.type(id) === 8) {
				const old = D.data(id);
				f(id, v);
				record("characterData", id, { oldValue: old });
				return;
			}
			const removed = D.children(id);
			f(id, v);
			const added = D.children(id);
			if (removed.length || added.length) childList(id, added, removed, 0, 0);
		};
		D.setInner = replacing(setInner);
		D.setText = replacing(setText);
		D.setData = function (id, v) {
			if (!mutationObservers.size) return setData(id, v);
			const old = D.data(id);
			setData(id, v);
			record("characterData", id, { oldValue: old });
		};
		const attr = (f, removing) => function (id, n, v) {
			if (!mutationObservers.size) return f(id, n, v);
			const old = D.attr(id, n);
			if (removing && old === undefined) return f(id, n, v);
			f(id, n, v);
			record("attributes", id, { attributeName: String(n).toLowerCase(), oldValue: old === undefined ? null : old });
		};
		D.setAttr = attr(setAttr, false);
		D.removeAttr = attr(removeAttr, true);
	}

	// bindNode makes the given new object (of a constructor of a node, as
	// of a subclass of DocumentFragment, as the TemplateInstance of the
	// player of pexels.com) the wrapper of the given new node.
	function bindNode(o, id) {
		Object.defineProperty(o, ID, { value: id });
		wrappers.set(id, o);
	}

	function idOf(n) {
		if (n === null || n === undefined || n[ID] === undefined) {
			throw new TypeError("the value is not a node");
		}
		return n[ID];
	}

	// NodeList and HTMLCollection are arrays (so that scripts can use the
	// methods of arrays on them, as many do), whose map and filter return
	// plain arrays.
	class NodeList extends Array {
		static get [Symbol.species]() { return Array; }
		item(i) { return this[i] === undefined ? null : this[i]; }
	}
	class HTMLCollection extends NodeList {
		namedItem(n) { return this.find(el => el.id === n || el.getAttribute("name") === n) || null; }
	}

	function list(ids, cls) {
		const a = new (cls || NodeList)();
		for (let i = 0; i < ids.length; i++) a.push(wrap(ids[i]));
		return a;
	}

	// DOMException is the error of the DOM, whose name is its kind (as
	// NotSupportedError), as scripts check it (as the custom elements of
	// GitHub, which ignore a NotSupportedError DOMException of a name that
	// is already defined, and got an Error).
	const domExceptionCodes = { IndexSizeError: 1, HierarchyRequestError: 3, WrongDocumentError: 4, InvalidCharacterError: 5, NoModificationAllowedError: 7, NotFoundError: 8, NotSupportedError: 9, InvalidStateError: 11, SyntaxError: 12, InvalidModificationError: 13, NamespaceError: 14, InUseAttributeError: 10, InvalidAccessError: 15, TypeMismatchError: 17, SecurityError: 18, NetworkError: 19, AbortError: 20, URLMismatchError: 21, QuotaExceededError: 22, TimeoutError: 23, InvalidNodeTypeError: 24, DataCloneError: 25 };
	class DOMException extends Error {
		constructor(msg, name) { super(msg === undefined ? "" : String(msg)); this.name = name === undefined ? "Error" : String(name); }
		get code() { return domExceptionCodes[this.name] || 0; }
	}
	for (const [k, v] of Object.entries(domExceptionCodes)) {
		DOMException[k.replace(/([a-z])([A-Z])/g, "$1_$2").toUpperCase().replace(/_ERROR$/, "_ERR")] = v;
	}
	function domException(name, msg) {
		return new DOMException(msg, name);
	}

	// ---- events ----

	const listeners = new WeakMap(); // target -> {type: [listener]}

	class Event {
		constructor(type, init) {
			init = init || {};
			this.type = String(type);
			this.bubbles = !!init.bubbles;
			this.cancelable = !!init.cancelable;
			this.composed = !!init.composed;
			this.defaultPrevented = false;
			this._target = null;
			this._currentTarget = null;
			this._phase = 0;
			this.timeStamp = performance.now();
			this.isTrusted = false;
			this._stop = false;
			this._stopNow = false;
		}
		preventDefault() { if (this.cancelable && !this._passive) this.defaultPrevented = true; }
		stopPropagation() { this._stop = true; }
		stopImmediatePropagation() { this._stop = true; this._stopNow = true; }
		composedPath() { return this._path ? this._path.slice() : []; }
		// (accessors of the prototype, as in browsers, whose getters
		// libraries use, as the delegated events of GitHub, which define
		// the currentTarget of an event with that of Event.prototype)
		get target() { return this._target; }
		get currentTarget() { return this._currentTarget; }
		get eventPhase() { return this._phase; }
		get srcElement() { return this.target; }
		get returnValue() { return !this.defaultPrevented; }
		set returnValue(v) { if (!v) this.preventDefault(); }
		get cancelBubble() { return this._stop; }
		set cancelBubble(v) { if (v) this._stop = true; }
		initEvent(t, b, c) {
			needArgs(arguments, 1);
			if (this._phase) return; // (it is being dispatched)
			this._uninit = false;
			this.type = String(t); this.bubbles = !!b; this.cancelable = !!c;
			this.defaultPrevented = this._stop = this._stopNow = this.isTrusted = false;
			this._target = null;
		}
	}
	constants(Event, { NONE: 0, CAPTURING_PHASE: 1, AT_TARGET: 2, BUBBLING_PHASE: 3 });

	class CustomEvent extends Event {
		constructor(type, init) { super(type, init); this.detail = init && init.detail !== undefined ? init.detail : null; }
		initCustomEvent(t, b, c, detail) { this.initEvent(t, b, c); this.detail = detail === undefined ? null : detail; }
	}
	class UIEvent extends Event {
		constructor(type, init) { super(type, init); this.detail = (init && init.detail) || 0; this.view = (init && init.view) || null; }
		initUIEvent(t, b, c, view, detail) { this.initEvent(t, b, c); this.view = view || null; this.detail = detail | 0; }
	}
	class MouseEvent extends UIEvent {
		constructor(type, init) {
			super(type, init);
			init = init || {};
			for (const k of ["clientX", "clientY", "screenX", "screenY", "offsetX", "offsetY", "button", "buttons"]) this[k] = init[k] || 0;
			// (in the page, which can be scrolled)
			this.pageX = this.clientX + g.scrollX;
			this.pageY = this.clientY + g.scrollY;
			for (const k of ["ctrlKey", "shiftKey", "altKey", "metaKey"]) this[k] = !!init[k];
			this.relatedTarget = init.relatedTarget || null;
		}
		initMouseEvent(t, b, c, view, detail, screenX, screenY, clientX, clientY, ctrlKey, altKey, shiftKey, metaKey, button, relatedTarget) {
			this.initUIEvent(t, b, c, view, detail);
			Object.assign(this, { screenX: screenX | 0, screenY: screenY | 0, clientX: clientX | 0, clientY: clientY | 0, button: button | 0, relatedTarget: relatedTarget || null });
			Object.assign(this, { ctrlKey: !!ctrlKey, altKey: !!altKey, shiftKey: !!shiftKey, metaKey: !!metaKey, pageX: this.clientX + g.scrollX, pageY: this.clientY + g.scrollY });
		}
		getModifierState(k) { return !!this[k.toLowerCase() + "Key"]; }
	}
	class PointerEvent extends MouseEvent {
		constructor(type, init) { super(type, init); this.pointerType = (init && init.pointerType) || "mouse"; this.pointerId = 1; this.isPrimary = true; }
	}
	class KeyboardEvent extends UIEvent {
		constructor(type, init) {
			super(type, init);
			init = init || {};
			this.key = init.key || ""; this.code = init.code || "";
			this.keyCode = init.keyCode || 0; this.which = this.keyCode; this.charCode = init.charCode || 0;
			this.repeat = !!init.repeat; this.isComposing = false;
			for (const k of ["ctrlKey", "shiftKey", "altKey", "metaKey"]) this[k] = !!init[k];
		}
		initKeyboardEvent(t, b, c, view, key, location, ctrlKey, altKey, shiftKey, metaKey) {
			this.initUIEvent(t, b, c, view);
			Object.assign(this, { key: key === undefined ? "" : String(key), location: location | 0, ctrlKey: !!ctrlKey, altKey: !!altKey, shiftKey: !!shiftKey, metaKey: !!metaKey });
		}
		getModifierState(k) { return !!this[k.toLowerCase() + "Key"]; }
	}
	class FocusEvent extends UIEvent { constructor(type, init) { super(type, init); this.relatedTarget = (init && init.relatedTarget) || null; } }
	class InputEvent extends UIEvent { constructor(type, init) { super(type, init); this.data = (init && init.data) || null; this.inputType = (init && init.inputType) || ""; } }
	class WheelEvent extends MouseEvent { constructor(type, init) { super(type, init); this.deltaX = (init && init.deltaX) || 0; this.deltaY = (init && init.deltaY) || 0; this.deltaZ = 0; this.deltaMode = 0; } }
	class ErrorEvent extends Event { constructor(type, init) { super(type, init); init = init || {}; this.message = init.message || ""; this.error = init.error; this.filename = init.filename || ""; } }
	class MessageEvent extends Event { constructor(type, init) { super(type, init); this.data = init && init.data; this.origin = (init && init.origin) || ""; this.source = (init && init.source) || null; this.ports = (init && init.ports) || []; this.lastEventId = ""; } }
	class ProgressEvent extends Event { constructor(type, init) { super(type, init); init = init || {}; this.loaded = init.loaded || 0; this.total = init.total || 0; this.lengthComputable = !!init.lengthComputable; } }
	const popStates = new WeakMap();
	class PopStateEvent extends Event {
		constructor(type, init) { super(type, init); popStates.set(this, init && init.state !== undefined ? init.state : null); }
		get state() { return popStates.get(this); }
	}
	class CloseEvent extends Event { constructor(type, init) { super(type, init); this.code = (init && init.code) || 0; this.reason = (init && init.reason) || ""; this.wasClean = !!(init && init.wasClean); } }
	class HashChangeEvent extends Event { constructor(type, init) { super(type, init); this.oldURL = (init && init.oldURL) || ""; this.newURL = (init && init.newURL) || ""; } }
	class SubmitEvent extends Event { constructor(type, init) { super(type, init); this.submitter = (init && init.submitter) || null; } }
	class AnimationEvent extends Event {
		constructor(type, init) { super(type, init); init = init || {}; this.animationName = init.animationName || ""; this.elapsedTime = init.elapsedTime || 0; this.pseudoElement = init.pseudoElement || ""; }
	}
	class TransitionEvent extends Event {
		constructor(type, init) { super(type, init); init = init || {}; this.propertyName = init.propertyName || ""; this.elapsedTime = init.elapsedTime || 0; this.pseudoElement = init.pseudoElement || ""; }
	}
	class TouchEvent extends UIEvent {}

	class EventTarget {
		addEventListener(type, fn, opts) {
			if (this === undefined || this === null) return g.addEventListener(type, fn, opts); // as a function of the window
			if (!fn) return;
			const capture = typeof opts === "boolean" ? opts : !!(opts && opts.capture);
			const once = !!(opts && typeof opts === "object" && opts.once);
			let m = listeners.get(this);
			if (!m) { m = {}; listeners.set(this, m); }
			const l = m[type] || (m[type] = []);
			for (const x of l) if (x.fn === fn && x.capture === capture) return;
			const wired = wiredFor(this, type);
			let passive = opts && typeof opts === "object" ? opts.passive : undefined;
			if (passive === undefined) passive = passiveByDefault(this, type);
			l.push({ fn, capture, once, passive: !!passive });
			if (!passive) inputListener(type);
			if (!wired) listenerAdded(this, type);
			if (opts && typeof opts === "object" && opts.signal) {
				opts.signal.addEventListener("abort", () => this.removeEventListener(type, fn, opts));
			}
		}
		removeEventListener(type, fn, opts) {
			if (this === undefined || this === null) return g.removeEventListener(type, fn, opts);
			const capture = typeof opts === "boolean" ? opts : !!(opts && opts.capture);
			const m = listeners.get(this);
			if (!m || !m[type]) return;
			m[type] = m[type].filter(x => !(x.fn === fn && x.capture === capture));
		}
		dispatchEvent(ev) {
			if (this === undefined || this === null) return g.dispatchEvent(ev);
			ev._target = this;
			const path = [];
			for (let t = this; t; t = parentTarget(t, ev.type)) path.push(t);
			ev._path = path;
			const invoke = (t, phase) => {
				ev._currentTarget = t;
				ev._phase = phase;
				const m = listeners.get(t);
				const ls = m && m[ev.type] ? m[ev.type].slice() : [];
				for (const x of ls) {
					if (phase === 1 && !x.capture) continue;
					if (phase === 3 && x.capture) continue;
					if (x.once) t.removeEventListener(ev.type, x.fn, x.capture);
					ev._passive = x.passive;
					callListener(x.fn, t, ev);
					ev._passive = false;
					if (ev._stopNow) return;
				}
				if (phase !== 1) {
					const h = handlerOf(t, ev.type);
					if (h) {
						ev._passive = passiveByDefault(t, ev.type);
						const r = callListener(h, t, ev);
						if (r === false) ev.preventDefault();
						ev._passive = false;
					}
				}
			};
			for (let i = path.length - 1; i > 0 && !ev._stop; i--) invoke(path[i], 1);
			if (!ev._stop) invoke(this, 2);
			// the hosts of the shadow trees that it is in are also its targets
			if (!ev.bubbles && ev.composed) for (let i = 1; i < path.length && !ev._stop; i++) if (path[i - 1] instanceof ShadowRoot) invoke(path[i], 3);
			if (ev.bubbles) for (let i = 1; i < path.length && !ev._stop; i++) invoke(path[i], 3);
			ev._currentTarget = null;
			ev._phase = 0;
			return !ev.defaultPrevented;
		}
	}

	// wiredTypes are the types of events for which the widgets of elements
	// are set up when the page is rendered (see hasListener), which it is
	// rendered again for when a listener for them is added.
	const wiredTypes = { click: true, submit: true };
	// wiredFor returns whether the widgets of the given target already
	// handle events of the given type (as it, an element that it is in, or
	// the document or window has a listener for them), so that a listener
	// added for them changes nothing (the scripts of npr.org added click
	// listeners to the document many times, each reading the page again).
	function wiredFor(t, type) {
		if (!wiredTypes[type]) return true;
		if (t instanceof Node) return D.hasListener(t[ID], type);
		if (t === g) return D.hasListener(D.doc(), type);
		return true; // (no widgets)
	}
	// passiveByDefault returns whether the listeners of the given target for
	// events of the given type can not prevent the default, unless they are
	// added with passive: false, so that the page scrolls without waiting for
	// them, as in browsers.
	function passiveByDefault(t, type) {
		return (type === "wheel" || type === "mousewheel" || type === "touchstart" || type === "touchmove") && (t === g || t === document || t === document.documentElement || t === document.body);
	}
	// inputListener records that a listener for events of the given type was
	// added that can prevent what the app does for them.
	function inputListener(type) {
		if (type === "wheel" || type === "contextmenu") D.inputListener(type);
	}
	function listenerAdded(t, type) {
		if (!wiredTypes[type]) return;
		if (t instanceof Node) D.listenerAdded(t[ID]);
		else if (t === g) D.listenerAdded(D.doc());
	}

	function callListener(fn, t, ev) {
		try {
			if (typeof fn === "function") return fn.call(t, ev);
			if (fn && typeof fn.handleEvent === "function") return fn.handleEvent(ev);
		} catch (e) {
			reportError(e);
		}
	}

	function reportError(e) {
		let msg = e && e.stack ? e.stack : String(e);
		if (e && e.message && msg.indexOf(e.message) < 0) msg = e.message + "\n" + msg;
		D.log("error", "Uncaught " + msg);
		const h = g.onerror;
		if (typeof h === "function") {
			try { h(String(e && e.message || e), "", 0, 0, e); } catch (e2) {}
		}
	}

	// parentTarget returns the next target of an event after the given one:
	// its parent, or the slot that it is assigned to when its parent has a
	// shadow root, or the host of a shadow root, as events propagate in the
	// composed tree in browsers (the menus of MDN open on clicks on their
	// buttons, which their shadow roots listen to on their slots).
	function parentTarget(t, type) {
		if (t === g) return null;
		// a load event of an element (as a script or an image) does not
		// reach the window, as in browsers: whenReady of web-vitals (on
		// nytimes.com) listens for the load of the window with a capturing
		// listener, which adds another for each load until the page is
		// complete, so that they doubled with each script that loaded
		if (type === "load" && t instanceof Document) return null;
		if (t instanceof Node) {
			const p = t.parentNode;
			if (p) {
				const sh = shadows.get(p);
				if (sh) {
					const slot = assignedSlot(sh.root, t);
					if (slot) return slot;
				}
				return p;
			}
			if (t instanceof Document) return g;
			const host = t[ID] !== undefined && shadowHosts.get(t[ID]);
			if (host) return wrap(host);
			return null;
		}
		return null;
	}

	// assignedSlot returns the slot of the given shadow root that the given
	// child of its host is assigned to, if any.
	function assignedSlot(root, child) {
		const name = child.nodeType === 1 ? (child.getAttribute("slot") || "") : "";
		for (const s of root.querySelectorAll("slot")) {
			if ((s.getAttribute("name") || "") === name) return s;
		}
		return null;
	}

	// handlerOf returns the on<type> handler of the given target: its
	// property (as onclick = f), or that of its attribute, compiled.
	const attrHandlers = new WeakMap(); // element -> {type: [source, fn]}
	function handlerOf(t, type) {
		const p = t["_on" + type];
		if (typeof p === "function") return p;
		if (!(t instanceof Element)) {
			if (t === g || t instanceof Document) {
				const b = document.body;
				if (t === g && b && (type === "load" || type === "unload" || type === "beforeunload")) return handlerOf(b, type);
			}
			return null;
		}
		const src = D.attr(t[ID], "on" + type);
		if (src === null) return null;
		let m = attrHandlers.get(t);
		if (!m) { m = {}; attrHandlers.set(t, m); }
		const c = m[type];
		if (c && c[0] === src) return c[1];
		let fn = null;
		try {
			fn = new Function("event", "with (this.ownerDocument || document) { with (this) { " + src + "\n} }");
		} catch (e) {
			try { fn = new Function("event", src); } catch (e2) { reportError(e2); }
		}
		m[type] = [src, fn];
		return fn;
	}

	const eventTypes = ["click", "dblclick", "mousedown", "mouseup", "mouseover", "mouseout", "mousemove", "mouseenter",
		"mouseleave", "keydown", "keyup", "keypress", "focus", "blur", "change", "input", "submit", "reset", "load",
		"error", "resize", "scroll", "contextmenu", "wheel", "pointerdown", "pointerup", "pointermove", "touchstart",
		"touchend", "animationend", "transitionend", "toggle", "beforeunload", "unload", "hashchange", "popstate",
		"message", "select", "focusin", "focusout", "DOMContentLoaded", "readystatechange", "abort", "pageshow", "pagehide", "storage", "invalid"];
	function defineHandlers(proto) {
		for (const type of eventTypes) {
			Object.defineProperty(proto, "on" + type.toLowerCase(), {
				get() { return this["_on" + type] || null; },
				set(v) {
					const wired = wiredFor(this, type);
					this["_on" + type] = typeof v === "function" ? v : null;
					if (!wired) listenerAdded(this, type);
					if (typeof v === "function" && !passiveByDefault(this, type)) inputListener(type);
				},
				configurable: true,
			});
		}
	}

	// ---- nodes ----

	class Node extends EventTarget {
		get nodeType() { return D.type(this[ID]); }
		get nodeName() {
			switch (this.nodeType) {
				case 1: return this.tagName;
				case 3: return "#text";
				case 4: return "#cdata-section";
				case 7: return this.target;
				case 8: return "#comment";
				case 9: return "#document";
				case 10: return D.name(this[ID]);
				case 11: return "#document-fragment";
			}
			return "";
		}
		get nodeValue() { return this instanceof CharacterData ? this.data : null; }
		set nodeValue(v) { if (this instanceof CharacterData) this.data = v; }
		get parentNode() { return wrap(D.parent(this[ID])); }
		get parentElement() { const p = this.parentNode; return p && p.nodeType === 1 ? p : null; }
		get childNodes() { return list(D.children(this[ID])); }
		get firstChild() { return wrap(D.first(this[ID])); }
		get lastChild() { return wrap(D.last(this[ID])); }
		get nextSibling() { return wrap(D.next(this[ID])); }
		get previousSibling() { return wrap(D.prev(this[ID])); }
		get ownerDocument() {
			if (this.nodeType === 9) return null;
			if (!otherDocuments) return document;
			const r = this.getRootNode();
			return r.nodeType === 9 ? r : ownerDocuments.get(r) || document;
		}
		get isConnected() { return connected(this[ID]); }
		get textContent() { const t = this.nodeType; return t === 9 || t === 10 ? null : D.text(this[ID]); }
		set textContent(v) { D.setText(this[ID], v === null || v === undefined ? "" : String(v)); }
		get baseURI() { return D.baseURL(this[ID]); }
		hasChildNodes() { return D.first(this[ID]) !== 0; }
		getRootNode(opts) {
			let n = this;
			for (;;) {
				while (n.parentNode) n = n.parentNode;
				if (!(opts && opts.composed && n instanceof ShadowRoot && n.host)) return n;
				n = n.host;
			}
		}
		// the slot of the shadow root of its parent that it is in, if any
		// (elements and text are slotted)
		get assignedSlot() {
			const p = this.parentNode, sh = p && shadows.get(p);
			return sh && (this.nodeType === 1 || this.nodeType === 3) ? assignedSlot(sh.root, this) : null;
		}
		contains(o) { for (let n = o; n; n = n.parentNode) if (n === this) return true; return false; }
		appendChild(c) { D.insert(this[ID], idOf(c), 0); return c; }
		insertBefore(c, ref) { D.insert(this[ID], idOf(c), ref ? idOf(ref) : 0); return c; }
		removeChild(c) {
			if (c.parentNode !== this) throw domException("NotFoundError", "the node is not a child of this node");
			D.remove(idOf(c)); return c;
		}
		replaceChild(n, old) {
			if (idOf(old) && old.parentNode !== this) throw domException("NotFoundError", "the node is not a child of this node");
			if (n === old) return old;
			D.insert(this[ID], idOf(n), old[ID], old[ID]);
			return this.removeChild(old);
		}
		// moveBefore moves a node of the document of this one to before the
		// given child, or to the end for null.
		moveBefore(n, ref) {
			if (!(n instanceof Node) || ref !== null && !(ref instanceof Node)) throw new TypeError("the value is not a node");
			if (n.getRootNode({ composed: true }) !== this.getRootNode({ composed: true }) || !(n.nodeType === 1 || n instanceof CharacterData)) {
				throw domException("HierarchyRequestError", "the node can not be moved here");
			}
			this.insertBefore(n, ref);
		}
		cloneNode(deep) { return wrap(D.clone(this[ID], !!deep)); }
		isEqualNode(o) { return !!o && D.outer(this[ID]) === D.outer(idOf(o)); }
		isSameNode(o) { return o === this; }
		compareDocumentPosition(o) {
			if (o === this) return 0;
			if (this.contains(o)) return 20; // contained by, following
			if (o.contains(this)) return 10; // contains, preceding
			// (by the children of the nearest node that has both)
			const up = n => { const a = []; for (; n; n = n.parentNode) a.unshift(n); return a; };
			const a = up(this), b = up(o);
			if (a[0] !== b[0]) return 1 | 32 | (a[0][ID] < b[0][ID] ? 4 : 2);
			let i = 0;
			while (a[i] === b[i]) i++;
			for (let n = a[i]; n; n = n.nextSibling) if (n === b[i]) return 4;
			return 2;
		}
		// normalize removes the empty texts in the node, and joins those that
		// follow each other.
		normalize() {
			for (let c = this.firstChild; c;) {
				const next = c.nextSibling;
				if (c.nodeType === 3) {
					if (c.data === "") c.remove();
					else if (next && next.nodeType === 3) { c.data += next.data; next.remove(); continue; }
				} else c.normalize();
				c = next;
			}
		}
		lookupPrefix(ns) {
			let el = this.nodeType === 9 ? this.documentElement : this.nodeType === 1 ? this : this.parentElement;
			for (; ns && el; el = el.parentElement) {
				if (el.namespaceURI === ns && el.prefix !== null) return el.prefix;
				for (const n of el.getAttributeNames()) if (n.startsWith("xmlns:") && el.getAttribute(n) === ns) return n.slice(6);
			}
			return null;
		}
		isDefaultNamespace(ns) { return (ns || null) === this.lookupNamespaceURI(null); }
		lookupNamespaceURI(p) {
			const el = this.nodeType === 9 ? this.documentElement : this;
			return el ? D.prefixURI(el[ID], p || "") || (p || D.isXML(el[ID]) ? null : el.namespaceURI || null) : null;
		}
	}
	// constants defines the given constants of a class, which its objects
	// also have.
	function constants(cls, values) {
		for (const k of Object.keys(values)) {
			for (const o of [cls, cls.prototype]) Object.defineProperty(o, k, { value: values[k], enumerable: true });
		}
	}
	constants(Node, {
		ELEMENT_NODE: 1, ATTRIBUTE_NODE: 2, TEXT_NODE: 3, CDATA_SECTION_NODE: 4, ENTITY_REFERENCE_NODE: 5, ENTITY_NODE: 6,
		PROCESSING_INSTRUCTION_NODE: 7, COMMENT_NODE: 8, DOCUMENT_NODE: 9, DOCUMENT_TYPE_NODE: 10, DOCUMENT_FRAGMENT_NODE: 11, NOTATION_NODE: 12,
		DOCUMENT_POSITION_DISCONNECTED: 1, DOCUMENT_POSITION_PRECEDING: 2, DOCUMENT_POSITION_FOLLOWING: 4,
		DOCUMENT_POSITION_CONTAINS: 8, DOCUMENT_POSITION_CONTAINED_BY: 16, DOCUMENT_POSITION_IMPLEMENTATION_SPECIFIC: 32,
	});

	// the documents that nodes not in one are of, if scripts have made
	// others than that of the page
	const ownerDocuments = new WeakMap();
	let otherDocuments = false;
	function ownedBy(doc, n) {
		if (n && doc !== document) { otherDocuments = true; ownerDocuments.set(n, doc); }
		return n;
	}

	// The names of elements and attributes that can be made, and those of
	// XML, as in the DOM Standard.
	const elementNames = /^(?:[A-Za-z][^\0\t\n\f\r />]*|[:_\u0080-\u{10FFFF}][A-Za-z0-9\-.:_\u0080-\u{10FFFF}]*)$/u;
	const attributeNames = /^[^\0\t\n\f\r />=]+$/;
	const xmlNames = /^[:A-Z_a-z\u00C0-\u00D6\u00D8-\u00F6\u00F8-\u02FF\u0370-\u037D\u037F-\u1FFF\u200C\u200D\u2070-\u218F\u2C00-\u2FEF\u3001-\uD7FF\uF900-\uFDCF\uFDF0-\uFFFD\u{10000}-\u{EFFFF}][:A-Z_a-z\u00C0-\u00D6\u00D8-\u00F6\u00F8-\u02FF\u0370-\u037D\u037F-\u1FFF\u200C\u200D\u2070-\u218F\u2C00-\u2FEF\u3001-\uD7FF\uF900-\uFDCF\uFDF0-\uFFFD\u{10000}-\u{EFFFF}\-.0-9\u00B7\u0300-\u036F\u203F\u2040]*$/u;
	function checkName(re, n) {
		if (!re.test(n)) throw domException("InvalidCharacterError", JSON.stringify(n) + " is not a valid name");
		return n;
	}
	// checkNameNS checks the given qualified name in the namespace, and
	// returns its prefix (or null) and local name.
	function checkNameNS(ns, n, attr) {
		const i = n.indexOf(":"), prefix = i < 0 ? null : n.slice(0, i), local = i < 0 ? n : n.slice(i + 1);
		if (prefix !== null && !/^[^\0\t\n\f\r />]+$/.test(prefix)) checkName(/^$/, n);
		checkName(attr ? attributeNames : elementNames, local);
		const xmlns = ns === "http://www.w3.org/2000/xmlns/";
		if (prefix !== null && !ns || prefix === "xml" && ns !== "http://www.w3.org/XML/1998/namespace" || (n === "xmlns" || prefix === "xmlns") !== xmlns) {
			throw domException("NamespaceError", JSON.stringify(n) + " can not be in the namespace " + ns);
		}
		return [prefix, local];
	}

	// methods of nodes that have children (Element, Document, DocumentFragment)
	const parentNodeMethods = {
		get children() { return list(D.children(this[ID]).filter(id => D.type(id) === 1), HTMLCollection); },
		get firstElementChild() { const c = this.children; return c.length ? c[0] : null; },
		get lastElementChild() { const c = this.children; return c.length ? c[c.length - 1] : null; },
		get childElementCount() { return this.children.length; },
		querySelector(sel) { return wrap(D.query(this[ID], String(sel))); },
		querySelectorAll(sel) { return list(D.queryAll(this[ID], String(sel))); },
		getElementsByTagName(tag) { return list(D.byTag(this[ID], String(tag)), HTMLCollection); },
		getElementsByTagNameNS(ns, name) { return list(D.byTag(this[ID], String(name), ns === undefined ? null : ns), HTMLCollection); },
		getElementsByClassName(cls) {
			const names = String(cls).trim().split(/\s+/).filter(Boolean);
			if (!names.length) return list([], HTMLCollection);
			return list(D.queryAll(this[ID], names.map(c => "." + cssEscape(c)).join("")), HTMLCollection);
		},
		append(...nodes) { for (const n of nodes) this.appendChild(toNode(n)); },
		prepend(...nodes) { const f = this.firstChild; for (const n of nodes) this.insertBefore(toNode(n), f); },
		replaceChildren(...nodes) { D.setText(this[ID], ""); this.append(...nodes); },
	};
	// methods of nodes that are children
	const childNodeMethods = {
		remove() { D.remove(this[ID]); },
		before(...nodes) { const p = this.parentNode; if (p) for (const n of nodes) p.insertBefore(toNode(n), this); },
		after(...nodes) { const p = this.parentNode; if (!p) return; let r = this.nextSibling; for (const n of nodes) p.insertBefore(toNode(n), r); },
		replaceWith(...nodes) { const p = this.parentNode; if (!p) return; const r = this.nextSibling; D.remove(this[ID]); for (const n of nodes) p.insertBefore(toNode(n), r); },
		get nextElementSibling() { for (let n = this.nextSibling; n; n = n.nextSibling) if (n.nodeType === 1) return n; return null; },
		get previousElementSibling() { for (let n = this.previousSibling; n; n = n.previousSibling) if (n.nodeType === 1) return n; return null; },
	};
	function mixin(cls, m) {
		for (const k of Object.getOwnPropertyNames(m)) Object.defineProperty(cls.prototype, k, Object.getOwnPropertyDescriptor(m, k));
	}
	function toNode(n) { return n instanceof Node ? n : document.createTextNode(String(n)); }

	function cssEscape(s) {
		return String(s).replace(/([^\w-])/g, "\\$1").replace(/^(\d)/, "\\3$1 ");
	}

	class CharacterData extends Node {
		get data() { return D.data(this[ID]); }
		set data(v) { D.setData(this[ID], v === null ? "" : String(v)); }
		get length() { return this.data.length; }
		appendData(s) { needArgs(arguments, 1); this.data += s; }
		substringData(o, n) {
			needArgs(arguments, 2);
			const d = this.data;
			o >>>= 0;
			if (o > d.length) throw domException("IndexSizeError", "the offset is after the end of the data");
			return d.slice(o, o + (n >>> 0));
		}
		replaceData(o, n, s) {
			needArgs(arguments, 3);
			const d = this.data;
			o >>>= 0;
			if (o > d.length) throw domException("IndexSizeError", "the offset is after the end of the data");
			this.data = d.slice(0, o) + s + d.slice(o + (n >>> 0));
		}
		insertData(o, s) { needArgs(arguments, 2); this.replaceData(o, 0, s); }
		deleteData(o, n) { needArgs(arguments, 2); this.replaceData(o, n, ""); }
	}
	function needArgs(args, n) {
		if (args.length < n) throw new TypeError(n + " argument" + (n > 1 ? "s" : "") + " required, but only " + args.length + " present");
	}
	class Text extends CharacterData {
		constructor(data) { super(); if (this[ID] === undefined) bindNode(this, D.createText(data === undefined ? "" : String(data))); }
		get wholeText() {
			let n = this, s = "";
			while (n.previousSibling instanceof Text) n = n.previousSibling;
			for (; n instanceof Text; n = n.nextSibling) s += n.data;
			return s;
		}
		splitText(o) {
			const d = this.data;
			o >>>= 0;
			if (o > d.length) throw domException("IndexSizeError", "the offset is after the end of the data");
			const t = ownedBy(this.ownerDocument, document.createTextNode(d.slice(o)));
			this.data = d.slice(0, o);
			if (this.parentNode) this.parentNode.insertBefore(t, this.nextSibling);
			return t;
		}
	}
	class Comment extends CharacterData {
		constructor(data) { super(); if (this[ID] === undefined) bindNode(this, D.createComment(data === undefined ? "" : String(data))); }
	}
	// (never made from HTML; scripts also patch the prototypes of all node
	// types, as the shady DOM polyfill of youtube.com)
	class CDATASection extends Text {}
	class ProcessingInstruction extends CharacterData {
		get target() { return D.target(this[ID]); }
	}
	class DocumentType extends Node {
		get name() { return D.name(this[ID]); }
		get publicId() { return D.attr(this[ID], "public") || ""; }
		get systemId() { return D.attr(this[ID], "system") || ""; }
	}
	mixin(CharacterData, childNodeMethods);
	mixin(DocumentType, childNodeMethods);

	// ---- elements ----

	// checkTokens checks that the given tokens can be in a list, and returns
	// them as strings.
	function checkTokens(ts) {
		ts = ts.map(String);
		if (ts.includes("")) throw domException("SyntaxError", "the token must not be empty");
		if (ts.some(t => /[\t\n\f\r ]/.test(t))) throw domException("InvalidCharacterError", "the token must not have whitespace");
		return ts;
	}
	class DOMTokenList {
		constructor(el, attr) { this._el = el; this._attr = attr; }
		_get() { const v = this._el.getAttribute(this._attr); return v ? Array.from(new Set(v.split(/[\t\n\f\r ]+/).filter(Boolean))) : []; }
		_set(a) { if (a.length || this._el.hasAttribute(this._attr)) this._el.setAttribute(this._attr, a.join(" ")); }
		get length() { return this._get().length; }
		get value() { return this._el.getAttribute(this._attr) || ""; }
		set value(v) { this._el.setAttribute(this._attr, v); }
		item(i) { return this._get()[i >>> 0] ?? null; }
		contains(t) { return this._get().includes(String(t)); }
		add(...ts) { ts = checkTokens(ts); const a = this._get(); for (const t of ts) if (!a.includes(t)) a.push(t); this._set(a); }
		remove(...ts) { ts = checkTokens(ts); this._set(this._get().filter(x => !ts.includes(x))); }
		toggle(t, force) {
			[t] = checkTokens([t]);
			const has = this.contains(t);
			const add = force === undefined ? !has : !!force;
			if (add && !has) this.add(t); else if (!add && has) this.remove(t);
			return add;
		}
		replace(a, b) {
			[a, b] = checkTokens([a, b]);
			const l = this._get(), i = l.indexOf(a);
			if (i < 0) return false;
			l[i] = b;
			this._set(Array.from(new Set(l)));
			return true;
		}
		supports() {
			if (this._attr === "class") throw new TypeError("class has no supported tokens");
			return true;
		}
		forEach(f, t) { this._get().forEach((v, i) => f.call(t, v, i, this)); }
		toString() { return this.value; }
		[Symbol.iterator]() { return this._get()[Symbol.iterator](); }
		entries() { return this._get().entries(); }
		keys() { return this._get().keys(); }
		values() { return this._get().values(); }
	}
	// (its tokens by their indexes, as classList[0]: getters, as a proxy for
	// each list would cost more)
	for (let i = 0; i < 32; i++) Object.defineProperty(DOMTokenList.prototype, i, { get() { return this._get()[i]; }, configurable: true });

	// the style attribute of an element as a CSSStyleDeclaration
	function camelToKebab(p) {
		if (p.startsWith("--")) return p;
		return p.replace(/[A-Z]/g, m => "-" + m.toLowerCase()).replace(/^(webkit|moz|ms)-/, "-$1-");
	}
	function parseStyle(s) {
		const out = new Map();
		if (!s) return out;
		for (const decl of s.split(";")) {
			const i = decl.indexOf(":");
			if (i < 0) continue;
			const k = decl.slice(0, i).trim().toLowerCase();
			const v = decl.slice(i + 1).trim();
			if (k) out.set(k, v);
		}
		return out;
	}
	function serializeStyle(m) {
		const parts = [];
		for (const [k, v] of m) parts.push(k + ": " + v + ";");
		return parts.join(" ");
	}
	// notNumber matches a length of something that is not a number (as NaNem),
	// which is invalid, so setting it keeps the value from before (as the
	// heights of the rows of the tables of MathJax).
	const notNumber = /(^|[\s,(])-?(nan|infinity|undefined|null)(px|em|rem|ex|ch|%|vw|vh|pt|deg|ms|s)($|[\s,)])/i;
	// longhands returns the properties that the given shorthand sets, all of
	// which are set or removed with it (as margin-left with margin).
	const sides = ["top", "right", "bottom", "left"];
	const longhands = {
		margin: sides.map(s => "margin-" + s), padding: sides.map(s => "padding-" + s), inset: sides,
		overflow: ["overflow-x", "overflow-y"], gap: ["row-gap", "column-gap"], flex: ["flex-grow", "flex-shrink", "flex-basis"],
		"flex-flow": ["flex-direction", "flex-wrap"],
		"border-radius": ["border-top-left-radius", "border-top-right-radius", "border-bottom-right-radius", "border-bottom-left-radius"],
		border: ["border-width", "border-style", "border-color"],
		background: ["attachment", "clip", "color", "image", "origin", "position", "repeat", "size"].map(s => "background-" + s),
		font: ["font-family", "font-size", "font-stretch", "font-style", "font-variant", "font-weight", "line-height"],
		outline: ["outline-color", "outline-style", "outline-width"],
		"list-style": ["list-style-image", "list-style-position", "list-style-type"],
		transition: ["transition-property", "transition-duration", "transition-timing-function", "transition-delay"],
	};
	for (const k of ["width", "style", "color"]) longhands["border-" + k] = sides.map(s => "border-" + s + "-" + k);
	for (const s of sides) {
		longhands["border-" + s] = ["width", "style", "color"].map(k => "border-" + s + "-" + k);
		longhands.border.push("border-" + s, ...longhands["border-" + s]);
	}
	class CSSStyleDeclaration {
		constructor(el) { this._el = el; }
		getPropertyValue(p) { const m = parseStyle(this._el.getAttribute("style")); return m.get(camelToKebab(p)) || ""; }
		getPropertyPriority() { return ""; }
		setProperty(p, v, prio) {
			p = camelToKebab(String(p));
			if (notNumber.test(v) && !p.startsWith("--")) return;
			const m = parseStyle(this._el.getAttribute("style"));
			if (Object.hasOwn(longhands, p)) {
				for (const l of longhands[p]) m.delete(l);
				m.delete(p); // (added after the others)
			}
			if (v === null || v === undefined || v === "") m.delete(p);
			else m.set(p, String(v) + (prio === "important" ? " !important" : ""));
			const s = serializeStyle(m);
			if (s) this._el.setAttribute("style", s); else this._el.removeAttribute("style");
		}
		removeProperty(p) { const v = this.getPropertyValue(p); this.setProperty(p, ""); return v; }
		get cssText() { return this._el.getAttribute("style") || ""; }
		set cssText(v) { if (v) this._el.setAttribute("style", v); else this._el.removeAttribute("style"); }
		get length() { return parseStyle(this._el.getAttribute("style")).size; }
		item(i) { return Array.from(parseStyle(this._el.getAttribute("style")).keys())[i] || ""; }
	}
	// isStyleProperty returns whether the given name is that of a CSS
	// property of a style (as for "opacity" in el.style, by which libraries
	// such as GSAP find the properties that are supported): a camelCase or
	// kebab-case name that is not vendor prefixed, or a custom property.
	function isStyleProperty(p) {
		return typeof p === "string" && (p.startsWith("--") || /^[a-z][a-zA-Z]*$/.test(p) && !/^(webkit|moz|ms|o)[A-Z]/.test(p) || /^[a-z]+(-[a-z]+)+$/.test(p));
	}
	const styleHandler = {
		has(t, p) { return p in t || isStyleProperty(p); },
		get(t, p, r) {
			if (typeof p !== "string" || p in t || p.startsWith("_")) return Reflect.get(t, p, t);
			return t.getPropertyValue(p);
		},
		set(t, p, v, r) {
			if (typeof p !== "string" || p in t || p.startsWith("_")) return Reflect.set(t, p, v, t);
			t.setProperty(p, v);
			return true;
		},
	};
	const styles = new WeakMap();
	function styleOf(el) {
		let s = styles.get(el);
		if (!s) { s = new Proxy(new CSSStyleDeclaration(el), styleHandler); styles.set(el, s); }
		return s;
	}

	function datasetOf(el) {
		const valid = p => {
			if (/-[a-z]/.test(p)) throw domException("SyntaxError", "the name of data must not have a hyphen before a lower case letter");
			return checkName(attributeNames, key(p));
		};
		const key = p => /-[a-z]/.test(p) ? "" : "data-" + p.replace(/[A-Z]/g, m => "-" + m.toLowerCase());
		return new Proxy({}, {
			get(_, p) { if (typeof p !== "string") return undefined; const v = key(p) && el.getAttribute(key(p)) || (key(p) && el.hasAttribute(key(p)) ? "" : null); return v === null ? undefined : v; },
			set(_, p, v) { el.setAttribute(valid(p), String(v)); return true; },
			has(_, p) { return el.hasAttribute(key(p)); },
			deleteProperty(_, p) { el.removeAttribute(key(p)); return true; },
			ownKeys() { return el.getAttributeNames().filter(n => n.startsWith("data-")).map(n => n.slice(5).replace(/-([a-z])/g, (m, c) => c.toUpperCase())); },
			getOwnPropertyDescriptor(_, p) { const v = el.getAttribute(key(p)); return v === null ? undefined : { value: v, enumerable: true, configurable: true, writable: true }; },
		});
	}

	// Attr is an attribute of an element as a node, whose value is that
	// of the attribute of its element (or its own when it has none).
	class Attr extends Node {
		constructor(name, owner, ns) {
			super();
			this._name = String(name);
			this._owner = owner || null;
			this._value = "";
			this._ns = ns || (owner && attrNamespace(owner, this._name)) || null;
		}
		get name() { return this._name; }
		get localName() { return this._ns ? this._name.slice(this._name.indexOf(":") + 1) : this._name; }
		get nodeName() { return this._name; }
		get nodeType() { return 2; }
		get namespaceURI() { return this._ns; }
		get prefix() { const i = this._name.indexOf(":"); return this._ns && i > 0 ? this._name.slice(0, i) : null; }
		get specified() { return true; }
		get ownerElement() { return this._owner; }
		get ownerDocument() { return this._owner ? this._owner.ownerDocument : ownerDocuments.get(this) || document; }
		get isConnected() { return false; }
		get value() { return this._owner ? (this._owner.getAttribute(this._name) ?? "") : this._value; }
		set value(v) { if (this._owner) this._owner.setAttribute(this._name, v); else this._value = String(v); }
		get nodeValue() { return this.value; }
		set nodeValue(v) { this.value = v === null ? "" : v; }
		get textContent() { return this.value; }
		set textContent(v) { this.value = v === null ? "" : v; }
		cloneNode() { const a = new Attr(this._name, null, this._ns); a._value = this.value; return a; }
		// _detach keeps the value of the attribute, removed from its element.
		_detach(v) { this._value = v; this._owner = null; }
	}
	// attrNamespace returns the namespace of the attribute of the element
	// with the given name.
	function attrNamespace(el, n) {
		const i = n.indexOf(":");
		if (n === "xmlns" || n.startsWith("xmlns:")) return D.ns(el[ID]) ? "http://www.w3.org/2000/xmlns/" : null;
		if (i <= 0 || !D.ns(el[ID])) return null;
		const p = n.slice(0, i);
		return p === "xml" ? "http://www.w3.org/XML/1998/namespace" : p === "xlink" ? "http://www.w3.org/1999/xlink" : D.prefixURI(el[ID], p) || null;
	}
	// attrNodes has the attributes that scripts got as nodes, by the names
	// of those of each element, which are the same each time.
	const attrNodes = new WeakMap();
	function attrNode(el, n) {
		let m = attrNodes.get(el);
		if (!m) attrNodes.set(el, m = new Map());
		let a = m.get(n);
		if (!a) m.set(n, a = new Attr(n, el));
		return a;
	}
	class NamedNodeMap extends Array {
		static get [Symbol.species]() { return Array; }
		item(i) { return this[i >>> 0] || null; }
		getNamedItem(n) { return this._el.getAttributeNode(n); }
		getNamedItemNS(ns, n) { return this._el.getAttributeNodeNS(ns, n); }
		setNamedItem(at) { return this._el.setAttributeNode(at); }
		setNamedItemNS(at) { return this._el.setAttributeNode(at); }
		removeNamedItem(n) { return this._remove(this._el.getAttributeNode(n)); }
		removeNamedItemNS(ns, n) { return this._remove(this._el.getAttributeNodeNS(ns, n)); }
		_remove(at) {
			if (!at) throw domException("NotFoundError", "no such attribute");
			return this._el.removeAttributeNode(at);
		}
	}

	// attrName returns the given name of an attribute of the element, whose
	// case is kept if it is not one of HTML.
	const attrName = (el, n) => D.ns(el[ID]) ? String(n) : String(n).toLowerCase();

	class Element extends Node {
		get tagName() { const n = D.name(this[ID]); return D.ns(this[ID]) ? n : n.toUpperCase(); }
		get localName() { const n = D.name(this[ID]); return D.isXML(this[ID]) ? n.slice(n.indexOf(":") + 1) : n; }
		get namespaceURI() { return D.nsURI(this[ID]); }
		get prefix() { const n = D.name(this[ID]), i = n.indexOf(":"); return i > 0 && D.isXML(this[ID]) ? n.slice(0, i) : null; }
		get id() { return this.getAttribute("id") || ""; }
		set id(v) { this.setAttribute("id", v); }
		get className() { return this.getAttribute("class") || ""; }
		set className(v) { this.setAttribute("class", v); }
		get classList() { return tokenList(this, "class"); }
		set classList(v) { this.className = v; }
		get slot() { return this.getAttribute("slot") || ""; }
		set slot(v) { this.setAttribute("slot", v); }
		getAttribute(n) { return D.attr(this[ID], String(n)); }
		// _nameNS returns the name of the attribute with the given local
		// name in the namespace of the given URI, which has the prefix that
		// the XML was written with (or the one given, if there is none).
		_nameNS(ns, n) {
			n = String(n);
			if (!ns || n.includes(":") || !D.isXML(this[ID])) return n;
			for (const k of this.getAttributeNames()) {
				if (k.endsWith(":" + n) && D.prefixURI(this[ID], k.slice(0, -n.length - 1)) === ns) return k;
			}
			// (one without a prefix has no namespace, except those of links,
			// whose prefix is not kept)
			return ns === "http://www.w3.org/1999/xlink" ? n : ":" + n;
		}
		getAttributeNS(ns, n) { return this.getAttribute(this._nameNS(ns, n)); }
		setAttribute(n, v) {
			needArgs(arguments, 2);
			D.setAttr(this[ID], attributeNames.test(n) ? String(n) : checkName(attributeNames, String(n)), String(v));
		}
		setAttributeNS(ns, n, v) { needArgs(arguments, 3); checkNameNS(ns, String(n), true); this.setAttribute(n, v); }
		removeAttribute(n) {
			const nodes = attrNodes.get(this);
			if (nodes) {
				n = attrName(this, n);
				const a = nodes.get(n);
				if (a) { a._detach(a.value); nodes.delete(n); }
			}
			D.removeAttr(this[ID], String(n));
		}
		removeAttributeNS(ns, n) { this.removeAttribute(this._nameNS(ns, n)); }
		hasAttribute(n) { return D.attr(this[ID], String(n)) !== null; }
		hasAttributeNS(ns, n) { return this.hasAttribute(this._nameNS(ns, n)); }
		hasAttributes() { return D.attrs(this[ID]).length > 0; }
		toggleAttribute(n, force) {
			checkName(attributeNames, String(n));
			const has = this.hasAttribute(n);
			const add = force === undefined ? !has : !!force;
			if (add && !has) this.setAttribute(n, ""); else if (!add && has) this.removeAttribute(n);
			return add;
		}
		getAttributeNames() { const kv = D.attrs(this[ID]); const a = []; for (let i = 0; i < kv.length; i += 2) a.push(kv[i]); return a; }
		get attributes() {
			const kv = D.attrs(this[ID]);
			const a = new NamedNodeMap();
			for (let i = 0; i < kv.length; i += 2) a.push(attrNode(this, kv[i]));
			Object.defineProperty(a, "_el", { value: this });
			// (they are also properties by their names, as attributes.id)
			for (const at of a) if (!(at.name in a)) Object.defineProperty(a, at.name, { value: at, configurable: true });
			return a;
		}
		// the attributes as nodes (as the key handler of the sign in of
		// Google, which gets the tabindex with getAttributeNode, which
		// was not defined, so that it stopped at its email)
		getAttributeNode(n) { n = attrName(this, n); return this.hasAttribute(n) ? attrNode(this, n) : null; }
		getAttributeNodeNS(ns, n) { return this.getAttributeNode(this._nameNS(ns, n)); }
		setAttributeNode(at) {
			if (!(at instanceof Attr)) throw new TypeError("the value is not an attribute");
			if (at._owner === this) return at;
			if (at._owner) throw domException("InUseAttributeError", "the attribute is in use by another element");
			const old = this.getAttributeNode(at.name), v = at.value;
			if (old) { old._detach(old.value); attrNodes.get(this).delete(old.name); }
			this.setAttribute(at.name, v);
			at._owner = this;
			if (!attrNodes.has(this)) attrNodes.set(this, new Map());
			attrNodes.get(this).set(attrName(this, at.name), at);
			return old;
		}
		setAttributeNodeNS(at) { return this.setAttributeNode(at); }
		removeAttributeNode(at) {
			if (!(at instanceof Attr) || at._owner !== this || !this.hasAttribute(at.name)) throw domException("NotFoundError", "no such attribute");
			this.removeAttribute(at.name);
			return at;
		}
		get style() { return styleOf(this); }
		set style(v) { this.setAttribute("style", v); }
		get dataset() { return datasetOf(this); }
		get innerHTML() { return D.inner(this[ID]); }
		set innerHTML(v) { D.setInner(this[ID], v === null ? "" : String(v)); }
		get outerHTML() { return D.outer(this[ID]); }
		set outerHTML(v) {
			const p = this.parentNode;
			if (!p) return;
			const f = wrap(D.parse(String(v), p[ID]));
			p.insertBefore(f, this);
			D.remove(this[ID]);
		}
		get innerText() { return D.text(this[ID]); }
		set innerText(v) { D.setText(this[ID], String(v)); }
		get outerText() { return this.innerText; }
		insertAdjacentHTML(pos, html) {
			const ctx = pos === "beforebegin" || pos === "afterend" ? this.parentNode : this;
			const f = wrap(D.parse(String(html), ctx ? ctx[ID] : 0));
			this._insertAdjacent(pos, f);
		}
		insertAdjacentElement(pos, el) { this._insertAdjacent(pos, el); return el; }
		insertAdjacentText(pos, t) { needArgs(arguments, 2); this._insertAdjacent(pos, document.createTextNode(t)); }
		_insertAdjacent(pos, n) {
			switch (String(pos).toLowerCase()) {
				case "beforebegin": if (this.parentNode) this.parentNode.insertBefore(n, this); break;
				case "afterbegin": this.insertBefore(n, this.firstChild); break;
				case "beforeend": this.appendChild(n); break;
				case "afterend": if (this.parentNode) this.parentNode.insertBefore(n, this.nextSibling); break;
				default: throw domException("SyntaxError", "invalid position " + pos);
			}
		}
		matches(sel) { return D.matches(this[ID], String(sel)); }
		webkitMatchesSelector(sel) { return this.matches(sel); }
		closest(sel) { for (let n = this; n && n.nodeType === 1; n = n.parentNode) if (n.matches(sel)) return n; return null; }
		getBoundingClientRect() {
			const r = D.rect(this[ID]);
			if (!r) return new DOMRect(0, 0, 0, 0);
			return new DOMRect(r[0], r[1], r[2], r[3]);
		}
		getClientRects() { const r = D.rect(this[ID]); return r ? [this.getBoundingClientRect()] : []; }
		get offsetWidth() { const r = D.rect(this[ID]); return r ? Math.round(r[2]) : 0; }
		get offsetHeight() { const r = D.rect(this[ID]); return r ? Math.round(r[3]) : 0; }
		get offsetLeft() { const r = D.rect(this[ID]); return r ? Math.round(r[0] + g.scrollX) : 0; }
		get offsetTop() { const r = D.rect(this[ID]); return r ? Math.round(r[1] + g.scrollY) : 0; }
		// the body, as offsetLeft and offsetTop are of the page, but none for
		// the body and the root element, as in browsers (GitHub walks up
		// the offset parents to null, which never ended at the body)
		get offsetParent() {
			if (this === document.body || this === document.documentElement) return null;
			return D.rect(this[ID]) ? document.body : null;
		}
		// the client size of the root element is that of the viewport, as
		// pages read for their layout (craigslist shows its mobile layout
		// for a width of 0)
		get clientWidth() { return this === document.documentElement ? Math.round(D.viewport()[0]) : this.offsetWidth; }
		get clientHeight() { return this === document.documentElement ? Math.round(D.viewport()[1]) : this.offsetHeight; }
		get clientLeft() { return 0; }
		get clientTop() { return 0; }
		// those of the root element are of the page in the viewport, as of
		// its last layout, which getting the box of the body updates
		get scrollWidth() { return this === document.documentElement ? this._pageSize(0) : this.offsetWidth; }
		get scrollHeight() { return this === document.documentElement ? this._pageSize(1) : this.offsetHeight; }
		_pageSize(d) {
			if (document.body) D.rect(document.body[ID]);
			return Math.floor(Math.max(D.scroll()[2 + d], D.viewport()[d]));
		}
		get scrollTop() { return this === document.documentElement ? g.scrollY : 0; }
		set scrollTop(v) {}
		get scrollLeft() { return this === document.documentElement ? g.scrollX : 0; }
		set scrollLeft(v) {}
		scrollIntoView() {}
		scrollTo() {}
		scrollBy() {}
		scroll() {}
		focus() { D.focus(this[ID], editable(this)); setFocused(this); }
		blur() { if (focused === this) { D.focus(0, false); setFocused(null); } }
		click() { this.dispatchEvent(new MouseEvent("click", { bubbles: true, cancelable: true, button: 0 })); }
		attachShadow(init) {
			if (shadows.has(this)) throw domException("NotSupportedError", "the element already has a shadow root");
			const id = D.createFragment();
			const sr = Object.create(ShadowRoot.prototype);
			Object.defineProperty(sr, ID, { value: id });
			wrappers.set(id, sr);
			shadowHosts.set(id, this[ID]);
			D.setShadow(this[ID], id);
			shadows.set(this, { root: sr, mode: init && init.mode === "closed" ? "closed" : "open" });
			return sr;
		}
		get shadowRoot() { const s = shadows.get(this); return s && s.mode === "open" ? s.root : null; }
		animate() { return { finished: Promise.resolve(), cancel() {}, play() {}, pause() {}, onfinish: null, addEventListener() {} }; }
		getAnimations() { return []; }
		requestFullscreen() { return Promise.reject(domException("NotSupportedError", "fullscreen is not supported")); }
		// the capture of the pointer, to which its moves and release then go,
		// wherever it is (as the splitters that scripts drag), until it is
		// released, or the button is
		setPointerCapture() {
			if (pointerCapture === this) return;
			pointerCapture = this;
			const e = new PointerEvent("gotpointercapture", { bubbles: true, pointerType: "mouse" });
			e.isTrusted = true;
			this.dispatchEvent(e);
		}
		releasePointerCapture() { if (pointerCapture === this) releaseCapture(); }
		hasPointerCapture() { return pointerCapture === this; }
	}
	mixin(Element, parentNodeMethods);
	mixin(Element, childNodeMethods);
	defineHandlers(Element.prototype);

	// reflect defines properties of the given class that reflect attributes
	// (as plain strings: see reflectAll for the kinds of the standard)
	const plainSetters = new WeakSet();
	function reflect(cls, props, bools) {
		for (const p of props || []) {
			const a = p.toLowerCase();
			Object.defineProperty(cls.prototype, p, {
				get() { return this.getAttribute(a) || ""; },
				set(v) { this.setAttribute(a, v); },
				configurable: true,
			});
			plainSetters.add(Object.getOwnPropertyDescriptor(cls.prototype, p).set);
		}
		for (const p of bools || []) {
			const a = p.toLowerCase();
			Object.defineProperty(cls.prototype, p, {
				get() { return this.hasAttribute(a); },
				set(v) { this.toggleAttribute(a, !!v); },
				configurable: true,
			});
			plainSetters.add(Object.getOwnPropertyDescriptor(cls.prototype, p).set);
		}
	}
	function reflectURL(cls, props) {
		for (const p of props) {
			Object.defineProperty(cls.prototype, p, {
				get() { const v = this.getAttribute(p); if (v === null) return ""; const u = D.parseURL(v, D.baseURL()); return u ? u[0] : v; },
				set(v) { this.setAttribute(p, v); },
				configurable: true,
			});
			plainSetters.add(Object.getOwnPropertyDescriptor(cls.prototype, p).set);
		}
	}

	// tokenList returns the list of the tokens of the given attribute of the
	// element, the same one each time.
	const tokenLists = new WeakMap();
	function tokenList(el, attr) {
		let m = tokenLists.get(el);
		if (!m) tokenLists.set(el, m = Object.create(null));
		return m[attr] || (m[attr] = new DOMTokenList(el, attr));
	}

	// The names of the attributes of properties that do not have theirs.
	const reflectedNames = {
		htmlFor: "for", httpEquiv: "http-equiv", acceptCharset: "accept-charset", ch: "char", chOff: "charoff", encoding: "enctype",
		defaultMuted: "muted", defaultChecked: "checked", defaultSelected: "selected", relList: "rel",
	};
	const asciiLower = s => /[A-Z]/.test(s) ? s.replace(/[A-Z]+/g, m => m.toLowerCase()) : s;
	// attrInt returns the integer that the given value of an attribute starts
	// with, or null if there is none, or it is not from min to 2^31-1.
	function attrInt(v, min) {
		const m = v === null ? null : /^[\t\n\f\r ]*([+-]?\d+)/.exec(v);
		if (!m) return null;
		const n = Number(m[1]);
		return n < min || n > 0x7fffffff ? null : n + 0;
	}
	// attrFloat returns the number that the given value of an attribute
	// starts with, or null.
	function attrFloat(v) {
		const m = v === null ? null : /^[\t\n\f\r ]*([+-]?(?:\d+(?:\.\d*)?|\.\d+)(?:[eE][+-]?\d+)?)/.exec(v);
		return m && isFinite(m[1]) ? Number(m[1]) : null;
	}
	function finite(v) {
		v = Number(v);
		if (!isFinite(v)) throw new TypeError("the value is not a finite number");
		return v;
	}
	const unsigned = (v, def) => (v >>>= 0) > 0x7fffffff ? def : v;
	const negativeSize = () => domException("IndexSizeError", "the value must be greater than 0");
	// reflectors return the getter and setter of a property that reflects
	// the attribute a, for each kind of property of the HTML Standard.
	const reflectors = {
		string: a => [function () { return this.getAttribute(a) ?? ""; }, function (v) { this.setAttribute(a, v); }],
		// a string for which null is ""
		nullString: a => [function () { return this.getAttribute(a) ?? ""; }, function (v) { this.setAttribute(a, v === null ? "" : v); }],
		boolean: a => [function () { return this.hasAttribute(a); }, function (v) { this.toggleAttribute(a, !!v); }],
		url: a => [function () {
			const v = this.getAttribute(a);
			if (v === null) return "";
			const u = D.parseURL(v, D.baseURL());
			return u ? u[0] : usv(v);
		}, function (v) { this.setAttribute(a, usv(v)); }],
		tokens: a => [function () { return tokenList(this, a); }, function (v) { this.setAttribute(a, v); }],
		// a number from the smallest long, with the given default
		long: (a, def = 0) => [function () { return attrInt(this.getAttribute(a), -0x80000000) ?? def; }, function (v) { this.setAttribute(a, String(v | 0)); }],
		// (not negative, and -1 if there is none)
		limitedLong: a => [function () { return attrInt(this.getAttribute(a), 0) ?? -1; }, function (v) {
			v |= 0;
			if (v < 0) throw negativeSize();
			this.setAttribute(a, String(v));
		}],
		unsigned: (a, def = 0) => [function () { return attrInt(this.getAttribute(a), 0) ?? def; }, function (v) { this.setAttribute(a, String(unsigned(v, def))); }],
		// (not 0, which is an error to set)
		positive: (a, def) => [function () { return attrInt(this.getAttribute(a), 1) ?? def; }, function (v) {
			v = unsigned(v, def);
			if (v === 0) throw negativeSize();
			this.setAttribute(a, String(v));
		}],
		// (not 0, for which it is set to the default)
		fallback: (a, def) => [function () { return attrInt(this.getAttribute(a), 1) ?? def; }, function (v) { this.setAttribute(a, String(unsigned(v, def) || def)); }],
		clamped: (a, def, min, max) => [function () {
			const m = /^[\t\n\f\r ]*\+?(\d+)/.exec(this.getAttribute(a) ?? "");
			return m ? Math.min(Math.max(Number(m[1]), min), max) : /^[\t\n\f\r ]*-0+(?!\d)/.test(this.getAttribute(a) ?? "") ? min : def;
		}, function (v) { this.setAttribute(a, String(unsigned(v, def))); }],
		// one of the given keywords, or the default if there is no
		// attribute, or the one for a value that is not one of them
		keywords: (a, words, def = "", invalid = def) => [function () {
			const v = this.getAttribute(a);
			if (v === null) return def;
			const w = asciiLower(v);
			return words.includes(w) ? w : invalid;
		}, function (v) { this.setAttribute(a, v); }],
		// (for which there is no attribute for null)
		nullKeywords: (a, words, invalid = null) => [reflectors.keywords(a, words, null, invalid)[0], function (v) {
			if (v === null || v === undefined) this.removeAttribute(a); else this.setAttribute(a, v);
		}],
	};
	// reflectAll defines the properties of the given class that reflect
	// attributes, by their kinds (see reflectors): names in a string, or the
	// arguments of each name. Those that the class defines itself are kept.
	function reflectAll(cls, kinds) {
		for (const kind of Object.keys(kinds)) {
			let ps = kinds[kind];
			if (typeof ps === "string") ps = Object.fromEntries(ps.split(" ").map(p => [p, []]));
			for (const p of Object.keys(ps)) {
				const old = Object.getOwnPropertyDescriptor(cls.prototype, p);
				if (old && !plainSetters.has(old.set)) continue;
				const [get, set] = reflectors[kind](reflectedNames[p] || p.toLowerCase(), ...ps[p]);
				Object.defineProperty(cls.prototype, p, { get, set, configurable: true, enumerable: true });
			}
		}
	}

	// HTMLElement's constructor is called by those of custom elements: it
	// returns the element being upgraded, or a new one (new MyElement()).
	class HTMLElement extends Element {
		constructor() {
			if (upgrading) {
				const w = upgrading;
				upgrading = null;
				Object.setPrototypeOf(w, new.target.prototype);
				return w;
			}
			const name = definedNames.get(new.target);
			if (!name) throw new TypeError("Illegal constructor");
			const id = D.create(name);
			const w = Object.create(new.target.prototype);
			Object.defineProperty(w, ID, { value: id });
			wrappers.set(id, w);
			return w;
		}
	}
	reflect(HTMLElement, ["title", "lang", "dir", "accessKey"], ["hidden", "inert"]);
	Object.defineProperty(HTMLElement.prototype, "tabIndex", {
		get() {
			// (elements that take the focus without one have 0)
			return attrInt(this.getAttribute("tabindex"), -0x80000000) ??
				(this.matches("a[href], area[href], button, input, select, textarea, iframe, frame, embed, object, summary, audio[controls], video[controls]") ? 0 : -1);
		},
		set(v) { this.setAttribute("tabindex", String(v | 0)); },
		configurable: true,
	});
	Object.defineProperty(HTMLElement.prototype, "draggable", {
		get() { const v = asciiLower(this.getAttribute("draggable") || ""); return v === "true" || v !== "false" && this.matches("img, a[href]"); },
		set(v) { this.setAttribute("draggable", String(!!v)); },
		configurable: true,
	});
	for (const [p, on, off] of [["spellcheck", "true", "false"], ["translate", "yes", "no"]]) {
		Object.defineProperty(HTMLElement.prototype, p, {
			get() {
				const el = this.closest("[" + p + "]");
				return !el || asciiLower(el.getAttribute(p)) !== off;
			},
			set(v) { this.setAttribute(p, v ? on : off); },
			configurable: true,
		});
	}
	Object.defineProperty(HTMLElement.prototype, "contentEditable", { get() { return this.getAttribute("contenteditable") || "inherit"; }, set(v) { this.setAttribute("contenteditable", v); } });
	Object.defineProperty(HTMLElement.prototype, "isContentEditable", { get() { return this.getAttribute("contenteditable") === "true"; } });

	function elementClass(tags, base, def) {
		const cls = class extends (base || HTMLElement) {};
		if (def) def(cls);
		for (const t of tags) tagClasses[t] = cls;
		return cls;
	}

	// the values of form controls, which are not their attributes once changed
	const values = new WeakMap();
	const checks = new WeakMap();
	// setCheck sets the checked state of the given control (or none for
	// undefined), also for the app (see Engine.Checked in Go).
	const setCheck = (el, v) => {
		if (v === undefined) checks.delete(el);
		else checks.set(el, v);
		D.setCheck(el[ID], v);
	};

	const HTMLAnchorElement = elementClass(["a"], HTMLElement, cls => {
		reflectURL(cls, ["href"]);
		reflect(cls, ["target", "rel", "download", "hreflang", "type", "referrerPolicy"]);
		urlParts(cls, function () { return this.href; }, function (v) { this.href = v; });
	});
	const HTMLAreaElement = elementClass(["area"], HTMLElement, cls => { reflectURL(cls, ["href"]); reflect(cls, ["alt", "coords", "shape", "target"]); urlParts(cls, function () { return this.href; }, function (v) { this.href = v; }); });
	// loadedImage returns the image of the given img element for a canvas:
	// null if it is not loaded, and false if it failed to; get is whether
	// to get it if it is not.
	const loadedImage = (img, get) => {
		const u = img.src;
		return u ? D.canvasImage(u, img.hasAttribute("crossorigin"), get) : null;
	};
	const HTMLImageElement = elementClass(["img"], HTMLElement, cls => {
		reflectURL(cls, ["src"]);
		reflect(cls, ["alt", "srcset", "sizes", "crossOrigin", "useMap", "loading", "decoding"]);
		for (const p of ["width", "height"]) {
			// the size of the box of the image (or its attribute), and the
			// natural one of the image, if it is known (or else that of the box)
			const known = img => { const im = loadedImage(img, false); return im ? im[p] : 0; };
			Object.defineProperty(cls.prototype, p, {
				get() {
					const r = D.rect(this[ID]);
					return r ? Math.round(r[p === "width" ? 2 : 3]) : (parseInt(this.getAttribute(p), 10) || known(this));
				},
				set(v) { this.setAttribute(p, String(v)); },
			});
			Object.defineProperty(cls.prototype, p === "width" ? "naturalWidth" : "naturalHeight", { get() { return known(this) || this[p]; } });
		}
		// Images in the document are loaded by the page. Those that are not
		// (as those that scripts draw on canvases) are loaded for the
		// scripts that wait for them: with a listener of their load or error
		// event, or that check whether they are complete, or decode them.
		const loads = new WeakMap(); // image -> the last { src, done, ok, then } of it
		const loadDetached = img => {
			const src = sourceOf(img);
			let l = loads.get(img);
			if (l && l.src === src) return l;
			l = { src, done: false, ok: false, then: [] };
			loads.set(img, l);
			D.loadImage(newCallback(ok => {
				l.done = true;
				l.ok = ok;
				for (const f of l.then) f(ok);
				if (sourceOf(img) !== src) return; // another source since
				loadedSrc.set(img, src);
				const e = new Event(ok ? "load" : "error");
				e.isTrusted = true;
				img.dispatchEvent(e);
			}), img.src, img.hasAttribute("crossorigin"));
			return l;
		};
		const listens = (img, type) => {
			const m = listeners.get(img);
			return !!(m && m[type] && m[type].length) || typeof img["_on" + type] === "function";
		};
		const detached = img => !!img.getAttribute("src") && !connected(img[ID]);
		Object.defineProperty(cls.prototype, "complete", { get() { return !detached(this) || !!loadedImage(this, false) || loadDetached(this).done; } });
		Object.defineProperty(cls.prototype, "currentSrc", { get() { return this.src; } });
		cls.prototype.decode = function () {
			if (!detached(this)) return Promise.resolve();
			const l = loadDetached(this);
			return new Promise((resolve, reject) => {
				const end = ok => ok ? resolve() : reject(domException("EncodingError", "the image cannot be decoded"));
				if (l.done) end(l.ok);
				else l.then.push(end);
			});
		};
		// Images fire load (once for each source) for the scripts that wait
		// for it, as the page loads them (as the photos of bbc.com, whose
		// placeholders were removed only on it, and covered them).
		const loadedSrc = new WeakMap(); // image -> the source it fired load for
		const sourceOf = img => img.getAttribute("src") || img.getAttribute("srcset") || "";
		const fireLoad = img => {
			const src = sourceOf(img);
			if (!src || loadedSrc.get(img) === src) return;
			loadedSrc.set(img, src);
			setTimeout(() => {
				if (sourceOf(img) !== src) return; // another source since
				if (detached(img)) {
					loadedSrc.delete(img);
					if (listens(img, "load") || listens(img, "error")) loadDetached(img);
					return;
				}
				const e = new Event("load");
				e.isTrusted = true;
				img.dispatchEvent(e);
			}, 0);
		};
		const addListener = cls.prototype.addEventListener;
		cls.prototype.addEventListener = function (type, ...rest) {
			const r = addListener.call(this, type, ...rest);
			if (type === "load") fireLoad(this);
			return r;
		};
		const srcDesc = Object.getOwnPropertyDescriptor(cls.prototype, "src");
		Object.defineProperty(cls.prototype, "src", {
			get: srcDesc.get,
			set(v) { srcDesc.set.call(this, v); fireLoad(this); }, // (as for img.onload = f; img.src = u)
			configurable: true,
		});
	});
	const HTMLScriptElement = elementClass(["script"], HTMLElement, cls => {
		reflectURL(cls, ["src"]);
		reflect(cls, ["type", "charset", "crossOrigin", "integrity", "referrerPolicy", "nonce"], ["async", "defer", "noModule"]);
		Object.defineProperty(cls.prototype, "text", { get() { return this.textContent; }, set(v) { this.textContent = v; } });
	});
	const HTMLLinkElement = elementClass(["link"], HTMLElement, cls => { reflectURL(cls, ["href"]); reflect(cls, ["rel", "type", "media", "as", "crossOrigin", "integrity"]); Object.defineProperty(cls.prototype, "disabled", { get() { return this.hasAttribute("disabled"); }, set(v) { this.toggleAttribute("disabled", !!v); } }); });
	// CSSStyleSheet has the rules of a style sheet as text. That of a style
	// element changes its text (as CSS-in-JS inserts rules), so that the
	// page is styled by them; constructed ones that a document or shadow
	// root adopts (adoptedStyleSheets, as of Lit, and the dialog of
	// Cookiebot, which was not styled) are applied by a style element of
	// it that has their rules (see syncAdopted).
	function cssBlocks(text) {
		const out = [];
		let depth = 0, start = 0, quote = "";
		for (let i = 0; i < text.length; i++) {
			const c = text[i];
			if (quote) { if (c === "\\") i++; else if (c === quote) quote = ""; continue; }
			if (c === '"' || c === "'") quote = c;
			else if (c === "/" && text[i + 1] === "*") { const e = text.indexOf("*/", i + 2); i = e < 0 ? text.length : e + 1; }
			else if (c === "{") depth++;
			else if (c === "}" && --depth <= 0) { depth = 0; const r = text.slice(start, i + 1).trim(); if (r) out.push(r); start = i + 1; }
			else if (c === ";" && depth === 0) { const r = text.slice(start, i + 1).trim(); if (r) out.push(r); start = i + 1; }
		}
		return out;
	}
	// CSSRule and its subclasses are the rules of style sheets (cssRules),
	// made from the text of each rule, as libraries (and the page scripts of
	// Google) read and extend their prototypes. The style of a style rule
	// sets the text of the rule in its sheet.
	class CSSRule {
		constructor(sheet, index, text) { this._sheet = sheet; this._index = index; this._text = text; }
		get cssText() { return this._text; }
		get parentStyleSheet() { return this._sheet || null; }
		get parentRule() { return null; }
		get type() { return 0; }
	}
	Object.assign(CSSRule, { STYLE_RULE: 1, CHARSET_RULE: 2, IMPORT_RULE: 3, MEDIA_RULE: 4, FONT_FACE_RULE: 5, PAGE_RULE: 6, KEYFRAMES_RULE: 7, KEYFRAME_RULE: 8, NAMESPACE_RULE: 10, SUPPORTS_RULE: 12 });
	// ruleBody returns the text of the block of the given rule, without its braces.
	function ruleBody(text) { const i = text.indexOf("{"); return i < 0 ? "" : text.slice(i + 1, text.lastIndexOf("}")).trim(); }
	// rulePrelude returns the text of the given rule before its block.
	function rulePrelude(text) { const i = text.indexOf("{"); return (i < 0 ? text.replace(/;$/, "") : text.slice(0, i)).trim(); }
	class CSSStyleRule extends CSSRule {
		get type() { return 1; }
		get selectorText() { return rulePrelude(this._text); }
		set selectorText(v) { this._update(String(v) + " { " + ruleBody(this._text) + " }"); }
		get style() {
			if (!this._style) {
				const rule = this;
				const decl = {
					getAttribute() { return ruleBody(rule._text) || null; },
					setAttribute(_, v) { rule._update(rule.selectorText + " { " + v + " }"); },
					removeAttribute() { rule._update(rule.selectorText + " { }"); },
				};
				this._style = new Proxy(new CSSStyleDeclaration(decl), styleHandler);
			}
			return this._style;
		}
		_update(text) {
			this._text = text;
			const sh = this._sheet;
			if (!sh) return;
			const rules = sh._current().slice();
			if (this._index < rules.length) { rules[this._index] = text; sh._set(rules); }
		}
	}
	class CSSGroupingRule extends CSSRule {
		get cssRules() { return cssBlocks(ruleBody(this._text)).map((t, i) => makeRule(null, i, t)); }
		insertRule() { throw domException("NotSupportedError", "rules cannot be inserted into grouping rules"); }
		deleteRule() { throw domException("NotSupportedError", "rules cannot be deleted from grouping rules"); }
	}
	class CSSConditionRule extends CSSGroupingRule {
		get conditionText() { return rulePrelude(this._text).replace(/^@[\w-]+\s*/, ""); }
	}
	class CSSMediaRule extends CSSConditionRule {
		get type() { return 4; }
		get media() { return { mediaText: this.conditionText, length: 1 }; }
	}
	class CSSSupportsRule extends CSSConditionRule { get type() { return 12; } }
	class CSSContainerRule extends CSSConditionRule { get containerName() { return ""; } }
	class CSSLayerBlockRule extends CSSGroupingRule { get name() { return rulePrelude(this._text).replace(/^@layer\s*/, ""); } }
	class CSSImportRule extends CSSRule {
		get type() { return 3; }
		get href() { const m = /url\(\s*["']?([^"')]*)|["']([^"']*)/.exec(rulePrelude(this._text).slice(7)); return m ? (m[1] || m[2] || "") : ""; }
		get media() { return { mediaText: "" }; }
		get styleSheet() { return null; }
	}
	class CSSFontFaceRule extends CSSRule { get type() { return 5; } }
	class CSSPageRule extends CSSRule { get type() { return 6; } }
	class CSSKeyframesRule extends CSSRule {
		get type() { return 7; }
		get name() { return rulePrelude(this._text).replace(/^@[\w-]*keyframes\s*/, ""); }
		get cssRules() { return cssBlocks(ruleBody(this._text)).map((t, i) => new CSSKeyframeRule(null, i, t)); }
	}
	class CSSKeyframeRule extends CSSRule {
		get type() { return 8; }
		get keyText() { return rulePrelude(this._text); }
	}
	class CSSNamespaceRule extends CSSRule { get type() { return 10; } }
	class CSSCharsetRule extends CSSRule { get type() { return 2; } }
	// makeRule returns the rule of the given text, at the given index of the given sheet.
	function makeRule(sheet, index, text) {
		const at = /^@(-[a-z]+-)?([a-z-]+)/i.exec(text);
		const kind = at ? at[2].toLowerCase() : "";
		const cls = !at ? CSSStyleRule : {
			media: CSSMediaRule, supports: CSSSupportsRule, container: CSSContainerRule, layer: text.includes("{") ? CSSLayerBlockRule : CSSRule,
			import: CSSImportRule, "font-face": CSSFontFaceRule, page: CSSPageRule, keyframes: CSSKeyframesRule,
			namespace: CSSNamespaceRule, charset: CSSCharsetRule,
		}[kind] || CSSRule;
		return new cls(sheet, index, text);
	}
	const sheetOwners = new WeakMap(); // style sheet -> style element
	// CSSRuleList is the list of the rules of a style sheet (cssRules),
	// whose rules are made as they are gotten, by index (and its length is
	// that of the rules of the sheet, without making them).
	class CSSRuleList {
		constructor(sheet) { this._sheet = sheet; }
		get length() { return this._sheet._current().length; }
		item(i) { return this._sheet._rule(i >>> 0); }
		*[Symbol.iterator]() { const n = this.length; for (let i = 0; i < n; i++) yield this.item(i); }
	}
	const ruleListHandler = {
		get(t, p, r) {
			if (typeof p === "string" && /^\d+$/.test(p)) return t.item(Number(p)) || undefined;
			return Reflect.get(t, p, t);
		},
		has(t, p) { return typeof p === "string" && /^\d+$/.test(p) ? Number(p) < t.length : p in t; },
	};
	class CSSStyleSheet {
		constructor(opts) { this._rules = []; this._objs = []; this.disabled = false; this.media = { mediaText: (opts && opts.media) || "" }; }
		// _current returns the texts of the rules of the sheet, parsed from
		// the text of its style element again only when the document has
		// changed (nytimes.com read them in loops of its scripts, which ran
		// too long, as they were parsed on each read).
		_current() {
			const o = sheetOwners.get(this);
			if (o && this._at !== D.domChanges()) {
				const text = o.textContent;
				if (text !== this._text) { this._text = text; this._rules = cssBlocks(text); this._objs = []; }
				this._at = D.domChanges();
			}
			return this._rules;
		}
		// _rule returns the rule at the given index, made once.
		_rule(i) {
			const rules = this._current();
			if (i >= rules.length) return null;
			return this._objs[i] || (this._objs[i] = makeRule(this, i, rules[i]));
		}
		get cssRules() { return this._list || (this._list = new Proxy(new CSSRuleList(this), ruleListHandler)); }
		get rules() { return this.cssRules; }
		get ownerNode() { return sheetOwners.get(this) || null; }
		_set(rules) {
			this._rules = rules;
			this._objs = [];
			const o = sheetOwners.get(this);
			if (o) {
				o.textContent = rules.join("\n");
				this._text = undefined; // (the rules are current)
				this._at = D.domChanges();
			}
			if (this._adopters) for (const owner of this._adopters) syncAdopted(owner);
		}
		insertRule(rule, index) {
			const rules = this._current();
			index = index === undefined ? 0 : index >>> 0;
			if (index > rules.length) throw domException("IndexSizeError", "the index is beyond the rules");
			rule = String(rule);
			const o = sheetOwners.get(this);
			if (o && (index === rules.length || index === 0)) {
				// a rule at the end (or the start) is a text of its own in the
				// element, not all of its text again (as the rules that
				// emotion inserts one by one, which took too long as each
				// wrote the text of all of them)
				if (index === rules.length) {
					o.appendChild(document.createTextNode("\n" + rule));
					rules.push(rule);
				} else {
					o.insertBefore(document.createTextNode(rule + "\n"), o.firstChild);
					rules.unshift(rule);
				}
				this._objs = [];
				this._text = undefined;
				this._at = D.domChanges();
				return index;
			}
			const all = rules.slice();
			all.splice(index, 0, rule);
			this._set(all);
			return index;
		}
		deleteRule(index) { const rules = this._current().slice(); rules.splice(index >>> 0, 1); this._set(rules); }
		addRule(sel, style, index) { return this.insertRule(sel + "{" + style + "}", index === undefined ? this._current().length : index); }
		removeRule(index) { this.deleteRule(index || 0); }
		replaceSync(text) { this._set(cssBlocks(String(text))); }
		replace(text) { this.replaceSync(text); return Promise.resolve(this); }
	}
	// setAdopted sets the style sheets that the given document or shadow
	// root adopts (adoptedStyleSheets), which are applied (see syncAdopted).
	function setAdopted(owner, v) {
		for (const sh of owner._adopted || []) if (sh._adopters) sh._adopters.delete(owner);
		owner._adopted = Array.from(v);
		for (const sh of owner._adopted) (sh._adopters || (sh._adopters = new Set())).add(owner);
		syncAdopted(owner);
	}
	// syncAdopted applies the style sheets that the given document or shadow
	// root has adopted, by the text of a style element of it that has their
	// rules (after the others of a document, in its head).
	function syncAdopted(owner) {
		const text = (owner._adopted || []).map(sh => sh._rules.join("\n")).join("\n");
		let el = owner._adoptedStyle;
		if (!el) {
			if (!text) return;
			el = document.createElement("style");
			el.setAttribute("data-adopted-style-sheets", "");
			owner._adoptedStyle = el;
		}
		const parent = owner === document ? (document.head || document.documentElement) : owner;
		if (el.parentNode !== parent && parent) parent.appendChild(el);
		if (el.textContent !== text) el.textContent = text;
	}
	const styleSheets = new WeakMap(); // style element -> its sheet
	const HTMLStyleElement = elementClass(["style"], HTMLElement, cls => {
		reflect(cls, ["media", "type"]);
		Object.defineProperty(cls.prototype, "sheet", {
			get() {
				if (!this.isConnected) return null;
				let sh = styleSheets.get(this);
				if (!sh) { sh = new CSSStyleSheet(); sheetOwners.set(sh, this); styleSheets.set(this, sh); }
				return sh;
			},
		});
	});
	const HTMLMetaElement = elementClass(["meta"], HTMLElement, cls => reflect(cls, ["name", "content", "httpEquiv", "charset"]));
	const HTMLBaseElement = elementClass(["base"], HTMLElement, cls => { reflectURL(cls, ["href"]); reflect(cls, ["target"]); });
	const HTMLIFrameElement = elementClass(["iframe"], HTMLElement, cls => {
		reflectURL(cls, ["src"]); reflect(cls, ["name", "width", "height", "allow", "loading", "srcdoc", "referrerPolicy"]);
		// the restrictions of its page, as a token list (Google adds them)
		Object.defineProperty(cls.prototype, "sandbox", { get() { return tokenList(this, "sandbox"); }, set(v) { this.setAttribute("sandbox", String(v)); } });
		// the window of the page in its frame, a proxy that can only post
		// messages to it (see frames.go), as for one of another origin
		// or, for a frame without a page of its own (as about:blank), a
		// window of the same origin (see blankWindow)
		Object.defineProperty(cls.prototype, "contentWindow", {
			get() { return windowProxy(D.frameWindow(this[ID])) || (isBlankFrame(this) ? blankWindow(this) : null); },
		});
		Object.defineProperty(cls.prototype, "contentDocument", {
			get() { return D.frameWindow(this[ID]) < 0 && isBlankFrame(this) ? blankWindow(this).document : null; },
		});
	});

	// changedState marks the element as changed, so that the page is
	// rendered again (as for the value of a control, which is not an
	// attribute).
	function changedState(el) {
		D.setAttr(el[ID], "data-cc-state", ""); D.removeAttr(el[ID], "data-cc-state");
	}

	// formOf returns the form of the given control: that with the id of its
	// form attribute, or the one that it is in.
	function formOf(el) {
		const id = el.getAttribute("form");
		if (id === null) return el.closest("form");
		if (!el.isConnected) return el.closest("form"); // (a script moves it)
		const root = el.getRootNode(), f = root.getElementById ? root.getElementById(id) : null;
		return f && f.localName === "form" ? f : null;
	}

	// The numbers of the values of the types of inputs that have them (the
	// milliseconds since 1970 of dates, and the months of months), or NaN.
	const twoDigits = (n, w) => String(n).padStart(w || 2, "0");
	const dateValue = (y, m, d) => { const t = new Date(0); t.setUTCFullYear(y, m - 1, d); return m >= 1 && y >= 1 && t.getUTCMonth() === m - 1 && t.getUTCDate() === d ? t.getTime() : NaN; };
	const timeValue = m => m[1] < 24 && m[2] < 60 && (m[3] || 0) < 60 ? ((m[1] * 60 + Number(m[2])) * 60 + Number(m[3] || 0)) * 1000 + Number((m[4] || "").padEnd(3, "0")) : NaN;
	const timePattern = "(\\d\\d):(\\d\\d)(?::(\\d\\d)(?:\\.(\\d{1,3}))?)?";
	const formatTime = t => { const s = new Date(t).toISOString().slice(11, 23); return s.endsWith(":00.000") ? s.slice(0, 5) : s.replace(/\.?0+$/, m => m[0] === "." ? "" : m); };
	const formatDate = t => { const d = new Date(t); return twoDigits(d.getUTCFullYear(), 4) + "-" + twoDigits(d.getUTCMonth() + 1) + "-" + twoDigits(d.getUTCDate()); };
	const firstWeek = y => { const t = dateValue(y, 1, 4); return t - (new Date(t).getUTCDay() + 6) % 7 * 864e5; }; // (its Monday)
	const numericTypes = {
		number: { step: 1, scale: 1, base: 0, parse: v => /^-?(\d+(\.\d+)?|\.\d+)([eE][+-]?\d+)?$/.test(v) ? Number(v) : NaN, format: String },
		date: {
			step: 1, scale: 864e5, base: 0, date: true, format: formatDate,
			parse: v => { const m = /^(\d{4,})-(\d\d)-(\d\d)$/.exec(v); return m ? dateValue(+m[1], +m[2], +m[3]) : NaN; },
		},
		month: {
			step: 1, scale: 1, base: 0, date: true, format: n => twoDigits(1970 + Math.floor(n / 12), 4) + "-" + twoDigits((n % 12 + 12) % 12 + 1),
			parse: v => { const m = /^(\d{4,})-(\d\d)$/.exec(v); return m && m[2] >= 1 && m[2] <= 12 && m[1] >= 1 ? (m[1] - 1970) * 12 + Number(m[2]) - 1 : NaN; },
		},
		week: {
			step: 1, scale: 6048e5, base: -2592e5, date: true,
			parse: v => { const m = /^(\d{4,})-W(\d\d)$/.exec(v), t = m && m[1] >= 1 && m[2] >= 1 ? firstWeek(+m[1]) + (m[2] - 1) * 6048e5 : NaN; return m && t < firstWeek(+m[1] + 1) ? t : NaN; },
			format: t => { let y = new Date(t + 2592e5).getUTCFullYear(); return twoDigits(y, 4) + "-W" + twoDigits(Math.floor((t - firstWeek(y)) / 6048e5) + 1); },
		},
		time: { step: 60, scale: 1000, base: 0, date: true, format: formatTime, parse: v => { const m = new RegExp("^" + timePattern + "$").exec(v); return m ? timeValue(m) : NaN; } },
		"datetime-local": {
			step: 60, scale: 1000, base: 0, format: t => formatDate(t) + "T" + formatTime(t),
			parse: v => { const m = new RegExp("^(\\d{4,})-(\\d\\d)-(\\d\\d)[T ]" + timePattern + "$").exec(v); return m ? dateValue(+m[1], +m[2], +m[3]) + timeValue(m.slice(3)) : NaN; },
		},
	};
	numericTypes.range = numericTypes.number;
	// numbersOf returns the numeric type of the given input, with its
	// limits and step (NaN for none), or undefined if it has none.
	function numbersOf(el) {
		const type = el.localName === "input" && numericTypes[el.type];
		if (!type) return undefined;
		const range = el.type === "range", num = (a, def) => { const v = type.parse(el.getAttribute(a) || ""); return isNaN(v) ? def : v; };
		const st = asciiLower(el.getAttribute("step") || ""), step = attrFloat(st);
		return { type, min: num("min", range ? 0 : NaN), max: num("max", range ? 100 : NaN), step: st === "any" ? NaN : (step > 0 ? step : type.step) * type.scale, base: num("min", num("value", type.base)) };
	}
	function stepMismatch(v, n) {
		if (isNaN(n.step)) return false;
		const k = (v - n.base) / n.step;
		return Math.abs(k - Math.round(k)) > 1e-9 * Math.max(1, Math.abs(k));
	}

	// ValidityState has what is wrong with the value of a control. (The
	// lengths are only limited for what the user types.)
	const customErrors = new WeakMap(); // the messages of setCustomValidity
	const emails = /^[a-zA-Z0-9.!#$%&'*+/=?^_`{|}~-]+@[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?(?:\.[a-zA-Z0-9](?:[a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?)*$/;
	// selectMissing returns whether nothing is selected in the given select,
	// or only the label in the place of a value: the first option, if it
	// has no value and is not in a group, of a list that drops down.
	function selectMissing(el) {
		const sel = Array.from(el.options).filter(o => o.selected);
		if (!sel.length) return true;
		const first = el.options[0];
		const label = !el.multiple && el.size <= 1 && first.value === "" && !first.closest("optgroup");
		return label && sel.every(o => o === first);
	}
	const validityChecks = {
		valueMissing(el) {
			if (!el.required || el.disabled) return false;
			if (el.localName === "select") return selectMissing(el);
			if (el.readOnly) return false;
			switch (el.type) {
				case "checkbox": return !el.checked;
				case "radio": {
					const f = formOf(el), root = el.getRootNode();
					return !!el.name && !el.checked && !Array.from(root.querySelectorAll("input[type=radio]")).some(r => r.name === el.name && el.name && formOf(r) === f && r.checked);
				}
				case "file": return !el.files.length;
				case "hidden": case "range": case "color": case "submit": case "image": case "reset": case "button": return false;
			}
			return el.value === "";
		},
		typeMismatch(el) {
			const v = el.localName === "input" ? el.value : "";
			if (!v) return false;
			if (el.type === "url") return !D.parseURL(v);
			return el.type === "email" && (el.multiple ? v.split(",") : [v]).some(m => !emails.test(m.trim()));
		},
		patternMismatch(el) {
			const p = el.localName === "input" && el.getAttribute("pattern"), v = p && el.value;
			if (!v || !["text", "search", "url", "tel", "email", "password"].includes(el.type)) return false;
			let re;
			try { re = new RegExp("^(?:" + p + ")$", "u"); } catch (e) { return false; }
			return (el.type === "email" && el.multiple ? v.split(",") : [v]).some(x => !re.test(x));
		},
		tooLong() { return false; }, tooShort() { return false; },
		rangeUnderflow(el) { const n = numbersOf(el); return !!n && n.type.parse(el.value) < n.min; },
		rangeOverflow(el) { const n = numbersOf(el); return !!n && n.type.parse(el.value) > n.max; },
		stepMismatch(el) { const n = numbersOf(el), v = n ? n.type.parse(el.value) : NaN; return !isNaN(v) && stepMismatch(v, n); },
		badInput() { return false; },
		customError(el) { return !!customErrors.get(el); },
	};
	class ValidityState {
		get valid() { return !Object.keys(validityChecks).some(k => validityChecks[k](this._el)); }
	}
	for (const k of Object.keys(validityChecks)) Object.defineProperty(ValidityState.prototype, k, { get() { return validityChecks[k](this._el); }, configurable: true });
	const validityMessages = {
		valueMissing: "Please fill out this field.", typeMismatch: "Please enter a valid value.", patternMismatch: "Please match the requested format.",
		rangeUnderflow: "The value is too small.", rangeOverflow: "The value is too large.", stepMismatch: "Please enter a valid value.",
	};
	const validities = new WeakMap();
	// validates defines the properties and methods of the validation of the
	// given class of controls; never is whether they are always valid.
	function validates(cls, never) {
		const p = cls.prototype;
		Object.defineProperties(p, {
			form: { get() { return formOf(this); }, configurable: true },
			willValidate: {
				get() {
					if (never || this.disabled || this.readOnly || this.closest("datalist")) return false;
					if (["hidden", "reset", "button"].includes(this.type)) return false;
					const f = this.closest("fieldset[disabled]");
					return !f || !!(f.querySelector("legend") || f).contains(this) && f.querySelector("legend") !== null;
				}, configurable: true,
			},
			validity: {
				get() {
					let v = validities.get(this);
					if (!v) { validities.set(this, v = Object.create(ValidityState.prototype)); Object.defineProperty(v, "_el", { value: this }); }
					return v;
				}, configurable: true,
			},
			validationMessage: {
				get() {
					if (!this.willValidate) return "";
					return customErrors.get(this) || validityMessages[Object.keys(validityMessages).find(k => this.validity[k])] || "";
				}, configurable: true,
			},
		});
		p.setCustomValidity = function (m) { needArgs(arguments, 1); customErrors.set(this, String(m)); };
		p.checkValidity = function () {
			if (!this.willValidate || this.validity.valid) return true;
			this.dispatchEvent(new Event("invalid", { cancelable: true }));
			return false;
		};
		// (the first control that is not valid gets the focus)
		p.reportValidity = function () {
			if (!this.willValidate || this.validity.valid) return true;
			if (this.dispatchEvent(new Event("invalid", { cancelable: true }))) this.focus();
			return false;
		};
	}
	function controlValue(cls, def) {
		Object.defineProperty(cls.prototype, "value", {
			get() { return values.has(this) ? values.get(this) : def.call(this); },
			set(v) { values.set(this, v === null || v === undefined ? "" : String(v)); changedState(this); },
			configurable: true,
		});
		reflect(cls, ["name", "autocomplete"], ["disabled", "required", "autofocus", "readOnly"]);
		validates(cls);
		Object.defineProperty(cls.prototype, "labels", { get() { const id = this.id; return id ? document.querySelectorAll("label[for='" + id + "']") : list([]); } });
	}

	// FileList is the files of a file input (as an array, for item).
	class FileList extends Array {
		item(i) { return i < this.length ? this[i] : null; }
	}
	const inputFiles = new WeakMap(); // the FileList of each file input that has files

	// setFiles sets the files of the input element of the given id to those
	// that the user chose (arrays of the name, type, time and data).
	D.setFiles = function (id, files) {
		const el = wrap(id);
		if (!el) return;
		inputFiles.set(el, FileList.from(files, ([name, type, lastModified, data]) => new File([data], name, { type, lastModified })));
		changedState(el);
		for (const t of ["input", "change"]) {
			const ev = new Event(t, { bubbles: true });
			ev.isTrusted = true;
			el.dispatchEvent(ev);
		}
	};

	const inputTypes = new Set("hidden text search tel url email password date month week time datetime-local number range color checkbox radio file submit image reset button".split(" "));
	const HTMLInputElement = elementClass(["input"], HTMLElement, cls => {
		controlValue(cls, function () { return this.getAttribute("value") || (this.type === "checkbox" || this.type === "radio" ? "on" : ""); });
		// the value of a file input is the name of its first file, with the
		// path that browsers give it, which scripts can only make empty
		const value = Object.getOwnPropertyDescriptor(cls.prototype, "value");
		Object.defineProperty(cls.prototype, "value", {
			get() {
				if (this.type !== "file") return value.get.call(this);
				const fs = this.files;
				return fs.length ? "C:\\fakepath\\" + fs[0].name : "";
			},
			set(v) {
				if (this.type !== "file") { value.set.call(this, v); return; }
				if (v !== "" && v !== null && v !== undefined) throw domException("InvalidStateError", "the value of a file input can only be set to the empty string");
				if (inputFiles.delete(this)) changedState(this);
			},
			configurable: true,
		});
		Object.defineProperty(cls.prototype, "files", {
			get() { return this.type === "file" ? inputFiles.get(this) || new FileList() : null; },
			set(fs) { if (this.type === "file" && fs) { inputFiles.set(this, FileList.from(fs)); changedState(this); } },
			configurable: true,
		});
		cls.prototype.showPicker = function () { if (this.type === "file" && !this.disabled) D.chooseFiles(this[ID]); };
		reflect(cls, ["placeholder", "pattern", "min", "max", "step", "accept", "alt"], ["multiple"]);
		Object.defineProperty(cls.prototype, "list", { get() { const l = document.getElementById(this.getAttribute("list") || ""); return l && l.localName === "datalist" ? l : null; }, configurable: true });
		reflectURL(cls, ["src"]);
		Object.defineProperty(cls.prototype, "type", {
			get() { const t = asciiLower(this.getAttribute("type") || ""); return inputTypes.has(t) ? t : "text"; },
			set(v) { this.setAttribute("type", v); },
		});
		Object.defineProperty(cls.prototype, "checked", {
			get() { return checks.has(this) ? checks.get(this) : this.hasAttribute("checked"); },
			set(v) {
				v = !!v;
				setCheck(this, v);
				if (v && this.type === "radio" && this.name) {
					// (of the same form, or of none)
					const root = this.getRootNode(), form = this.form;
					if (root.querySelectorAll) for (const r of root.querySelectorAll("input[type=radio]")) if (r !== this && r.name === this.name && r.form === form) setCheck(r, false);
				}
				changedState(this);
			},
		});
		Object.defineProperty(cls.prototype, "defaultValue", { get() { return this.getAttribute("value") || ""; }, set(v) { this.setAttribute("value", v); } });
		const needNumbers = el => { const n = numbersOf(el); if (!n) throw domException("InvalidStateError", "an input of type " + el.type + " has no number"); return n; };
		Object.defineProperty(cls.prototype, "valueAsNumber", {
			get() { const n = numbersOf(this); return n ? n.type.parse(this.value) : NaN; },
			set(v) {
				v = Number(v);
				if (v === Infinity || v === -Infinity) throw new TypeError("the value is not finite");
				const n = needNumbers(this);
				this.value = isNaN(v) ? "" : n.type.format(v);
			},
		});
		Object.defineProperty(cls.prototype, "valueAsDate", {
			get() {
				const n = numbersOf(this);
				if (!n || !n.type.date) return null;
				const v = n.type.parse(this.value);
				return isNaN(v) ? null : new Date(this.type === "month" ? Date.UTC(1970, v, 1) : v);
			},
			set(d) {
				if (d !== null && !(d instanceof Date)) throw new TypeError("the value is not a date");
				const n = needNumbers(this);
				if (!n.type.date) throw domException("InvalidStateError", "an input of type " + this.type + " has no date");
				if (d === null || isNaN(d)) this.value = "";
				else this.value = n.type.format(this.type === "month" ? (d.getUTCFullYear() - 1970) * 12 + d.getUTCMonth() : this.type === "time" ? ((d % 864e5) + 864e5) % 864e5 : d.getTime());
			},
		});
		// (to the next value of the step, in the limits)
		const step = (el, by) => {
			const n = needNumbers(el);
			if (isNaN(n.step)) throw domException("InvalidStateError", "the input has no step");
			if (n.min > n.max) return;
			let v = n.type.parse(el.value);
			if (isNaN(v)) v = 0;
			const was = v;
			if (stepMismatch(v, n)) {
				v = n.base + (by < 0 ? Math.floor((v - n.base) / n.step) : Math.ceil((v - n.base) / n.step)) * n.step;
				by -= Math.sign(by);
			}
			v += by * n.step;
			if (v < n.min) v = n.min;
			if (v > n.max) v = n.base + Math.floor((n.max - n.base) / n.step + 1e-9) * n.step;
			if (by < 0 && v > was || by > 0 && v < was) return;
			el.value = n.type.format(Number(v.toPrecision(15)));
		};
		cls.prototype.stepUp = function (n) { step(this, n === undefined ? 1 : n | 0); };
		cls.prototype.stepDown = function (n) { step(this, -(n === undefined ? 1 : n | 0)); };
		cls.prototype.select = function () {};
		cls.prototype.setSelectionRange = function () {};
		Object.defineProperty(cls.prototype, "selectionStart", { get() { return this.value.length; }, set(v) {} });
		Object.defineProperty(cls.prototype, "selectionEnd", { get() { return this.value.length; }, set(v) {} });
		cls.prototype.click = function () {
			const t = this.type;
			if (t === "checkbox") this.checked = !this.checked;
			else if (t === "radio") this.checked = true;
			const ok = this.dispatchEvent(new MouseEvent("click", { bubbles: true, cancelable: true }));
			if (t === "checkbox" || t === "radio") {
				this.dispatchEvent(new Event("input", { bubbles: true }));
				this.dispatchEvent(new Event("change", { bubbles: true }));
			} else if (ok && (t === "submit" || t === "image") && this.form) this.form.requestSubmit(this);
			else if (ok && t === "reset" && this.form) this.form.reset();
			else if (ok && t === "file") this.showPicker();
		};
	});
	const HTMLTextAreaElement = elementClass(["textarea"], HTMLElement, cls => {
		controlValue(cls, function () { return this.textContent; });
		reflect(cls, ["placeholder", "wrap"]);
		Object.defineProperty(cls.prototype, "type", { get() { return "textarea"; } });
		Object.defineProperty(cls.prototype, "defaultValue", { get() { return this.textContent; }, set(v) { this.textContent = v; } });
		cls.prototype.select = function () {};
		cls.prototype.setSelectionRange = function () {};
	});
	// the classes of the other elements, which scripts use (as the select
	// panel of the pull requests of GitHub, which checks for
	// HTMLOptGroupElement), with their attributes
	const HTMLOptGroupElement = elementClass(["optgroup"], HTMLElement, cls => { reflect(cls, ["label"], ["disabled"]); });
	const HTMLLegendElement = elementClass(["legend"], HTMLElement);
	const HTMLProgressElement = elementClass(["progress"], HTMLElement, cls => {
		Object.defineProperty(cls.prototype, "value", {
			get() { return Math.min(Math.max(attrFloat(this.getAttribute("value")) ?? 0, 0), this.max); },
			set(v) { this.setAttribute("value", String(finite(v))); },
		});
		Object.defineProperty(cls.prototype, "max", {
			get() { const v = attrFloat(this.getAttribute("max")); return v > 0 ? v : 1; },
			set(v) { v = finite(v); if (v > 0) this.setAttribute("max", String(v)); },
		});
		Object.defineProperty(cls.prototype, "position", { get() { return this.hasAttribute("value") ? this.value / this.max : -1; } });
	});
	const HTMLMeterElement = elementClass(["meter"], HTMLElement, cls => {
		// (each is limited by the others)
		const clamp = (v, lo, hi) => Math.min(Math.max(v, lo), hi);
		const gets = {
			min: v => v ?? 0,
			max: (v, el) => Math.max(v ?? 1, el.min),
			value: (v, el) => clamp(v ?? 0, el.min, el.max),
			low: (v, el) => clamp(v ?? el.min, el.min, el.max),
			high: (v, el) => clamp(v ?? el.max, el.low, el.max),
			optimum: (v, el) => clamp(v ?? (el.min + el.max) / 2, el.min, el.max),
		};
		for (const k of Object.keys(gets)) {
			Object.defineProperty(cls.prototype, k, {
				get() { return gets[k](attrFloat(this.getAttribute(k)), this); },
				set(v) { this.setAttribute(k, String(finite(v))); },
			});
		}
	});
	const HTMLOutputElement = elementClass(["output"], HTMLElement, cls => {
		reflect(cls, ["name"]);
		Object.defineProperty(cls.prototype, "value", { get() { return this.textContent; }, set(v) { this.textContent = v; } });
	});
	const HTMLSourceElement = elementClass(["source"], HTMLElement, cls => { reflectURL(cls, ["src"]); reflect(cls, ["srcset", "sizes", "media", "type"]); });
	const HTMLPictureElement = elementClass(["picture"], HTMLElement);
	// a track element has its text track (track), of its kind, label and
	// language (as the player of pexels.com, which sets the mode of the
	// track of the track elements that it adds, which was missing)
	const trackOfElement = new WeakMap();
	const HTMLTrackElement = elementClass(["track"], HTMLElement, cls => {
		reflectURL(cls, ["src"]);
		reflect(cls, ["kind", "srclang", "label"], ["default"]);
		Object.defineProperty(cls.prototype, "track", {
			get() {
				let t = trackOfElement.get(this);
				if (!t) {
					t = new TextTrack(this.kind || "subtitles", this.label, this.srclang);
					trackOfElement.set(this, t);
				}
				t.kind = this.kind || "subtitles"; t.label = this.label; t.language = this.srclang; t.id = this.id;
				return t;
			},
		});
		Object.defineProperty(cls.prototype, "readyState", { get() { return 0; } });
		Object.assign(cls, { NONE: 0, LOADING: 1, LOADED: 2, ERROR: 3 });
	});
	const HTMLTimeElement = elementClass(["time"], HTMLElement, cls => { reflect(cls, ["dateTime"]); });
	const HTMLDataElement = elementClass(["data"], HTMLElement, cls => { reflect(cls, ["value"]); });
	const HTMLDataListElement = elementClass(["datalist"], HTMLElement, cls => {
		Object.defineProperty(cls.prototype, "options", { get() { return this.querySelectorAll("option"); } });
	});
	const HTMLMapElement = elementClass(["map"], HTMLElement, cls => { reflect(cls, ["name"]); });
	const HTMLQuoteElement = elementClass(["q", "blockquote"], HTMLElement, cls => { reflectURL(cls, ["cite"]); });
	const HTMLModElement = elementClass(["ins", "del"], HTMLElement, cls => { reflectURL(cls, ["cite"]); reflect(cls, ["dateTime"]); });
	const HTMLTableSectionElement = elementClass(["thead", "tbody", "tfoot"], HTMLElement, cls => {
		Object.defineProperty(cls.prototype, "rows", { get() { return Array.from(this.children).filter(c => c.localName === "tr"); } });
	});
	const HTMLTableCaptionElement = elementClass(["caption"], HTMLElement);
	const HTMLTableColElement = elementClass(["col", "colgroup"], HTMLElement, cls => {
	});
	const HTMLTitleElement = elementClass(["title"], HTMLElement, cls => {
		Object.defineProperty(cls.prototype, "text", { get() { return this.textContent; }, set(v) { this.textContent = v; } });
	});
	const HTMLMenuElement = elementClass(["menu"], HTMLElement);
	const HTMLDListElement = elementClass(["dl"], HTMLElement);
	const HTMLEmbedElement = elementClass(["embed"], HTMLElement, cls => { reflectURL(cls, ["src"]); reflect(cls, ["type", "width", "height"]); });
	const HTMLObjectElement = elementClass(["object"], HTMLElement, cls => { reflectURL(cls, ["data"]); reflect(cls, ["type", "name", "width", "height"]); });
	const HTMLParamElement = elementClass(["param"], HTMLElement, cls => { reflect(cls, ["name", "value"]); });
	// The nodes of a slot are the children of the host of its shadow root
	// that are assigned to it (by their slot attributes, see assignedSlot),
	// or, flattened, its own children if there are none, with the nodes of
	// the slots in them (the dialogs and menus of reddit.com, built of
	// web components, found their templates through the slots that they
	// were in, and threw without them).
	const HTMLSlotElement = elementClass(["slot"], HTMLElement, cls => {
		reflect(cls, ["name"]);
		cls.prototype.assignedNodes = function (opts) {
			let r = this;
			while (r.parentNode) r = r.parentNode;
			const hid = r[ID] !== undefined && shadowHosts.get(r[ID]);
			const host = hid ? wrap(hid) : null, sh = host && shadows.get(host);
			let out = [];
			if (sh && sh.root === r) {
				for (const k of host.childNodes) {
					if ((k.nodeType === 1 || k.nodeType === 3) && assignedSlot(r, k) === this) out.push(k);
				}
			}
			if (opts && opts.flatten) {
				if (!out.length) out = [...this.childNodes];
				out = out.flatMap(k => k instanceof HTMLSlotElement ? k.assignedNodes(opts) : [k]);
			}
			return out;
		};
		cls.prototype.assignedElements = function (opts) {
			return this.assignedNodes(opts).filter(k => k.nodeType === 1);
		};
	});
	const HTMLFontElement = elementClass(["font"], HTMLElement, cls => { reflect(cls, ["color", "face", "size"]); });
	const HTMLOptionElement = elementClass(["option"], HTMLElement, cls => {
		Object.defineProperty(cls.prototype, "value", { get() { const v = this.getAttribute("value"); return v === null ? this.textContent.trim() : v; }, set(v) { this.setAttribute("value", v); } });
		Object.defineProperty(cls.prototype, "text", { get() { return this.textContent.trim(); }, set(v) { this.textContent = v; } });
		Object.defineProperty(cls.prototype, "label", { get() { return this.getAttribute("label") || this.text; }, set(v) { this.setAttribute("label", v); } });
		Object.defineProperty(cls.prototype, "selected", {
			get() { const s = this.closest("select"); return s ? s.selectedIndex === this.index : this.hasAttribute("selected"); },
			set(v) { const s = this.closest("select"); if (s && v) s.value = this.value; else this.toggleAttribute("selected", !!v); },
		});
		Object.defineProperty(cls.prototype, "index", { get() { const s = this.closest("select"); return s ? Array.prototype.indexOf.call(s.options, this) : 0; } });
		reflect(cls, [], ["disabled"]);
	});
	const HTMLSelectElement = elementClass(["select"], HTMLElement, cls => {
		controlValue(cls, function () { const o = this.options[this.selectedIndex]; return o ? o.value : ""; });
		reflect(cls, [], ["multiple"]);
		Object.defineProperty(cls.prototype, "options", { get() { const a = this.querySelectorAll("option"); a.namedItem = n => a.find(o => o.id === n || o.getAttribute("name") === n) || null; a.add = (o, b) => this.add(o, b); a.remove = i => this.remove(i); return a; } });
		Object.defineProperty(cls.prototype, "type", { get() { return this.multiple ? "select-multiple" : "select-one"; } });
		Object.defineProperty(cls.prototype, "length", { get() { return this.options.length; } });
		Object.defineProperty(cls.prototype, "selectedIndex", {
			get() {
				const opts = this.options;
				if (values.has(this)) { const v = values.get(this); for (let i = 0; i < opts.length; i++) if (opts[i].value === v) return i; return -1; }
				for (let i = 0; i < opts.length; i++) if (opts[i].hasAttribute("selected")) return i;
				return opts.length ? 0 : -1;
			},
			set(i) { const o = this.options[i]; this.value = o ? o.value : ""; },
		});
		Object.defineProperty(cls.prototype, "selectedOptions", { get() { const i = this.selectedIndex; return i >= 0 ? list([this.options[i][ID]]) : list([]); } });
		cls.prototype.add = function (o, before) { this.insertBefore(o, typeof before === "number" ? this.options[before] || null : before || null); };
		cls.prototype.remove = function (i) { if (i === undefined) { D.remove(this[ID]); return; } const o = this.options[i]; if (o) o.remove(); };
		cls.prototype.item = function (i) { return this.options[i] || null; };
	});
	const HTMLButtonElement = elementClass(["button"], HTMLElement, cls => {
		reflect(cls, ["name", "value"], ["disabled", "autofocus"]);
		validates(cls);
		cls.prototype.click = function () {
			const ok = this.dispatchEvent(new MouseEvent("click", { bubbles: true, cancelable: true }));
			if (ok && this.type === "submit" && this.form) this.form.requestSubmit(this);
			else if (ok && this.type === "reset" && this.form) this.form.reset();
		};
	});
	const HTMLFormElement = elementClass(["form"], HTMLElement, cls => {
		reflect(cls, ["name", "method", "enctype", "target", "acceptCharset", "autocomplete"], ["noValidate"]);
		reflectURL(cls, ["action"]);
		Object.defineProperty(cls.prototype, "elements", {
			get() {
				const controls = "input:not([type=image i]), select, textarea, button, fieldset, output, object";
				const a = this.querySelectorAll(controls);
				if (document.querySelector("[form]")) { // (some may be of other forms, or elsewhere)
					a.splice(0, a.length, ...Array.from(this.getRootNode().querySelectorAll(controls)).filter(el => formOf(el) === this));
				}
				// (custom elements that take part in forms)
				if (formElements.size) a.push(...Array.from(this.querySelectorAll("*")).filter(el => internals.has(el)));
				a.namedItem = n => a.find(el => el.id === n || el.getAttribute("name") === n) || null;
				return a;
			},
		});
		Object.defineProperty(cls.prototype, "length", { get() { return this.elements.length; } });
		cls.prototype.submit = function () { submitForm(this, null); };
		cls.prototype.requestSubmit = function (submitter) {
			if (this.dispatchEvent(new SubmitEvent("submit", { bubbles: true, cancelable: true, submitter: submitter || null }))) submitForm(this, submitter);
		};
		cls.prototype.reset = function () {
			if (!this.dispatchEvent(new Event("reset", { bubbles: true, cancelable: true }))) return;
			for (const el of this.elements) {
				if (internals.has(el)) { if (el.formResetCallback) el.formResetCallback(); continue; }
				values.delete(el); setCheck(el); inputFiles.delete(el); }
			changedState(this);
		};
		const invalid = f => f.elements.filter(el => el.checkValidity && !el.checkValidity());
		cls.prototype.checkValidity = function () { return invalid(this).length === 0; };
		cls.prototype.reportValidity = function () {
			const els = invalid(this);
			if (els.length) els[0].focus();
			return els.length === 0;
		};
	});
	const HTMLLabelElement = elementClass(["label"], HTMLElement, cls => {
		Object.defineProperty(cls.prototype, "control", { get() { const f = this.htmlFor; return f ? document.getElementById(f) : this.querySelector("input, select, textarea, button"); } });
	});
	// The content of a template is one fragment (its children, moved into
	// it when it is first used), as in browsers: Lit prepares the content
	// (removing the markers of its bindings) and then clones it, and with a
	// new fragment each time, the clones kept the markers and the bindings
	// were lost (the menus of MDN were all open).
	const templateContents = new WeakMap();
	const HTMLTemplateElement = elementClass(["template"], HTMLElement, cls => {
		Object.defineProperty(cls.prototype, "content", {
			get() {
				let f = templateContents.get(this);
				if (!f) {
					f = document.createDocumentFragment();
					while (this.firstChild) f.appendChild(this.firstChild);
					templateContents.set(this, f);
				}
				return f;
			},
		});
		Object.defineProperty(cls.prototype, "innerHTML", {
			get() { return D.inner(this.content[ID]); },
			set(v) { D.setInner(this.content[ID], v === null ? "" : String(v)); },
			configurable: true,
		});
	});
	// ---- canvases ----

	// The 2D contexts of canvases are drawn in Go (see canvas.go), which has
	// most of their methods and properties (D.canvasProto) and those of
	// paths (D.pathProto); those that have objects of scripts are here.
	// Those of WebGPU and WebGL are in webgpu.js and webgl.js.

	// DOMMatrix is a matrix of a transform, with the methods for those in
	// the plane (of the others, only the values are kept).
	const matrix3D = { m13: 0, m14: 0, m23: 0, m24: 0, m31: 0, m32: 0, m33: 1, m34: 0, m43: 0, m44: 1 };
	class DOMMatrixReadOnly {
		constructor(init) {
			Object.assign(this, { a: 1, b: 0, c: 0, d: 1, e: 0, f: 0 }, matrix3D);
			if (init === undefined || init === null) return;
			if (typeof init === "string") {
				this._setCSS(init);
				return;
			}
			const v = Array.from(init, Number);
			if (v.length === 6) [this.a, this.b, this.c, this.d, this.e, this.f] = v;
			else if (v.length === 16) [this.a, this.b, this.m13, this.m14, this.c, this.d, this.m23, this.m24, this.m31, this.m32, this.m33, this.m34, this.e, this.f, this.m43, this.m44] = v;
			else throw new TypeError("a DOMMatrix has 6 or 16 values");
		}
		// _setCSS sets it to that of the given transform of CSS.
		_setCSS(css) {
			css = css.trim();
			if (css === "" || css === "none") return;
			const invalid = () => domException("SyntaxError", "invalid transform: " + css);
			if (css.replace(/[\w-]+\([^()]*\)/g, "").trim() !== "") throw invalid();
			const angle = v => { const n = parseFloat(v); return /grad$/.test(v) ? n * 0.9 : /rad$/.test(v) ? n * 180 / Math.PI : /turn$/.test(v) ? n * 360 : n; };
			for (const [, fn, list] of css.matchAll(/([\w-]+)\(([^()]*)\)/g)) {
				const t = list.trim().split(/[\s,]+/), v = t.map(parseFloat);
				if (v.some(isNaN)) throw invalid();
				switch (fn.toLowerCase()) {
					case "matrix": case "matrix3d": this._mul(new DOMMatrix(v)); break;
					case "translate": case "translate3d": this._mul(planeMatrix(1, 0, 0, 1, v[0], v[1] || 0)); break;
					case "translatex": this._mul(planeMatrix(1, 0, 0, 1, v[0], 0)); break;
					case "translatey": this._mul(planeMatrix(1, 0, 0, 1, 0, v[0])); break;
					case "scale": case "scale3d": this._mul(planeMatrix(v[0], 0, 0, v.length > 1 ? v[1] : v[0], 0, 0)); break;
					case "scalex": this._mul(planeMatrix(v[0], 0, 0, 1, 0, 0)); break;
					case "scaley": this._mul(planeMatrix(1, 0, 0, v[0], 0, 0)); break;
					case "rotate": case "rotatez": this._rotate(angle(t[0])); break;
					case "skew": this._mul(planeMatrix(1, tan(angle(t[1] || "0")), tan(angle(t[0])), 1, 0, 0)); break;
					case "skewx": this._mul(planeMatrix(1, 0, tan(angle(t[0])), 1, 0, 0)); break;
					case "skewy": this._mul(planeMatrix(1, tan(angle(t[0])), 0, 1, 0, 0)); break;
					case "translatez": case "scalez": case "perspective": case "rotatex": case "rotatey": case "rotate3d": break;
					default: throw invalid();
				}
			}
		}
		// _mul multiplies it by the given one after it, and returns it.
		_mul(o) {
			const { a, b, c, d, e, f } = this;
			this.a = a * o.a + c * o.b;
			this.b = b * o.a + d * o.b;
			this.c = a * o.c + c * o.d;
			this.d = b * o.c + d * o.d;
			this.e = a * o.e + c * o.f + e;
			this.f = b * o.e + d * o.f + f;
			return this;
		}
		_rotate(deg) { const r = deg * Math.PI / 180, s = Math.sin(r), c = Math.cos(r); return this._mul(planeMatrix(c, s, -s, c, 0, 0)); }
		_scale(x, y, ox, oy) {
			x = x === undefined ? 1 : Number(x);
			y = y === undefined ? x : Number(y);
			return this._mul(planeMatrix(x, 0, 0, y, ox - x * ox, oy - y * oy));
		}
		_invert() {
			const { a, b, c, d, e, f } = this, det = a * d - b * c;
			if (!det || !isFinite(det)) this.a = this.b = this.c = this.d = this.e = this.f = NaN;
			else [this.a, this.b, this.c, this.d, this.e, this.f] = [d / det, -b / det, -c / det, a / det, (c * f - d * e) / det, (b * e - a * f) / det];
			return this;
		}
		_copy() { return Object.assign(new DOMMatrix(), this); }
		get is2D() { for (const k in matrix3D) if (this[k] !== matrix3D[k]) return false; return true; }
		get isIdentity() { return this.is2D && this.a === 1 && this.b === 0 && this.c === 0 && this.d === 1 && this.e === 0 && this.f === 0; }
		multiply(o) { return this._copy()._mul(toMatrix(o)); }
		inverse() { return this._copy()._invert(); }
		translate(x = 0, y = 0) { return this._copy()._mul(planeMatrix(1, 0, 0, 1, Number(x), Number(y))); }
		scale(x, y, z, ox = 0, oy = 0) { return this._copy()._scale(x, y, ox, oy); }
		scaleNonUniform(x, y) { return this._copy()._scale(x, y === undefined ? 1 : y, 0, 0); }
		rotate(x = 0, y, z) { return this._copy()._rotate(y === undefined && z === undefined ? x : z || 0); }
		rotateFromVector(x = 0, y = 0) { return this._copy()._rotate(Math.atan2(y, x) * 180 / Math.PI); }
		skewX(deg = 0) { return this._copy()._mul(planeMatrix(1, 0, tan(deg), 1, 0, 0)); }
		skewY(deg = 0) { return this._copy()._mul(planeMatrix(1, tan(deg), 0, 1, 0, 0)); }
		flipX() { return this._copy()._mul(planeMatrix(-1, 0, 0, 1, 0, 0)); }
		flipY() { return this._copy()._mul(planeMatrix(1, 0, 0, -1, 0, 0)); }
		transformPoint(p) {
			const x = p && p.x !== undefined ? Number(p.x) : 0, y = p && p.y !== undefined ? Number(p.y) : 0;
			return new DOMPoint(this.a * x + this.c * y + this.e, this.b * x + this.d * y + this.f, p && p.z || 0, p && p.w !== undefined ? p.w : 1);
		}
		_values() { return [this.a, this.b, this.m13, this.m14, this.c, this.d, this.m23, this.m24, this.m31, this.m32, this.m33, this.m34, this.e, this.f, this.m43, this.m44]; }
		toFloat32Array() { return new Float32Array(this._values()); }
		toFloat64Array() { return new Float64Array(this._values()); }
		toJSON() {
			const o = {};
			for (const k of ["a", "b", "c", "d", "e", "f"]) o[k] = this[k];
			this._values().forEach((v, i) => { o["m" + ((i >> 2) + 1) + ((i & 3) + 1)] = v; });
			o.is2D = this.is2D;
			o.isIdentity = this.isIdentity;
			return o;
		}
		toString() { return this.is2D ? "matrix(" + [this.a, this.b, this.c, this.d, this.e, this.f].join(", ") + ")" : "matrix3d(" + this._values().join(", ") + ")"; }
		static fromMatrix(m) { return Object.assign(new this(), toMatrix(m)); }
		static fromFloat32Array(v) { return new this(v); }
		static fromFloat64Array(v) { return new this(v); }
	}
	for (const [m, p] of [["m11", "a"], ["m12", "b"], ["m21", "c"], ["m22", "d"], ["m41", "e"], ["m42", "f"]]) {
		Object.defineProperty(DOMMatrixReadOnly.prototype, m, { get() { return this[p]; }, set(v) { this[p] = Number(v); }, configurable: true });
	}
	class DOMMatrix extends DOMMatrixReadOnly {
		multiplySelf(o) { return this._mul(toMatrix(o)); }
		preMultiplySelf(o) { return Object.assign(this, toMatrix(o)._copy()._mul(this)); }
		translateSelf(x = 0, y = 0) { return this._mul(planeMatrix(1, 0, 0, 1, Number(x), Number(y))); }
		scaleSelf(x, y, z, ox = 0, oy = 0) { return this._scale(x, y, ox, oy); }
		rotateSelf(x = 0, y, z) { return this._rotate(y === undefined && z === undefined ? x : z || 0); }
		rotateFromVectorSelf(x = 0, y = 0) { return this._rotate(Math.atan2(y, x) * 180 / Math.PI); }
		skewXSelf(deg = 0) { return this._mul(planeMatrix(1, 0, tan(deg), 1, 0, 0)); }
		skewYSelf(deg = 0) { return this._mul(planeMatrix(1, tan(deg), 0, 1, 0, 0)); }
		invertSelf() { return this._invert(); }
		setMatrixValue(css) { Object.assign(this, { a: 1, b: 0, c: 0, d: 1, e: 0, f: 0 }, matrix3D); this._setCSS(String(css)); return this; }
	}
	const tan = deg => Math.tan(Number(deg) * Math.PI / 180);
	const planeMatrix = (a, b, c, d, e, f) => new DOMMatrix([a, b, c, d, e, f]);
	// toMatrix returns the matrix of the given values (a DOMMatrixInit).
	function toMatrix(o) {
		if (o instanceof DOMMatrixReadOnly) return o;
		const m = new DOMMatrix();
		if (o) for (const [k, p] of [["m11", "a"], ["m12", "b"], ["m21", "c"], ["m22", "d"], ["m41", "e"], ["m42", "f"]]) {
			const v = o[p] !== undefined ? o[p] : o[k];
			if (v !== undefined) m[p] = Number(v);
		}
		return m;
	}
	class DOMPointReadOnly {
		constructor(x = 0, y = 0, z = 0, w = 1) { this.x = Number(x); this.y = Number(y); this.z = Number(z); this.w = Number(w); }
		matrixTransform(m) { return toMatrix(m).transformPoint(this); }
		toJSON() { return { x: this.x, y: this.y, z: this.z, w: this.w }; }
		static fromPoint(p) { p = p || {}; return new this(p.x, p.y, p.z, p.w); }
	}
	class DOMPoint extends DOMPointReadOnly {}

	class ImageData {
		constructor(a, b, c, d) {
			let data, w, h, settings;
			if (ArrayBuffer.isView(a)) {
				data = a;
				w = b >>> 0;
				if (!data.length || data.length % 4) throw domException("InvalidStateError", "the length of the data is not a multiple of 4");
				if (!w || (data.length / 4) % w) throw domException("IndexSizeError", "the length of the data is not a multiple of the width");
				h = data.length / 4 / w;
				if (c !== undefined && (c >>> 0) !== h) throw domException("IndexSizeError", "the length of the data is not that of the size");
				settings = d;
			} else {
				w = a >>> 0;
				h = b >>> 0;
				if (!w || !h) throw domException("IndexSizeError", "the size of an ImageData cannot be zero");
				data = new Uint8ClampedArray(w * h * 4);
				settings = c;
			}
			this.data = data;
			this.width = w;
			this.height = h;
			this.colorSpace = settings && settings.colorSpace || "srgb";
		}
	}

	const illegal = () => new TypeError("Illegal constructor");
	class CanvasGradient {
		constructor() { throw illegal(); }
		addColorStop(pos, color) { D.canvasStop(this, pos, color); }
	}
	class CanvasPattern {
		constructor() { throw illegal(); }
		setTransform(m) { m = toMatrix(m); D.patternTransform(this, m.a, m.b, m.c, m.d, m.e, m.f); }
	}
	class TextMetrics { constructor() { throw illegal(); } }
	class ImageBitmap {
		constructor() { throw illegal(); }
		close() { this.width = this.height = 0; this._closed = true; }
	}
	const newBitmap = (w, h) => Object.assign(Object.create(ImageBitmap.prototype), { width: w, height: h });

	class Path2D {
		constructor(path) { D.pathInit(this, path); }
		addPath(path, m) { m = toMatrix(m); D.pathAdd(this, path, m.a, m.b, m.c, m.d, m.e, m.f); }
	}
	D.pathProto(Path2D.prototype);
	// roundRect has the radii as numbers or points: one for all corners,
	// or as for border-radius in CSS.
	const roundRect = function roundRect(x, y, w, h, radii = 0) {
		const list = (typeof radii === "object" && radii !== null && typeof radii[Symbol.iterator] === "function" ? Array.from(radii) : [radii]).map(r => {
			const p = typeof r === "object" && r !== null ? [Number(r.x || 0), Number(r.y || 0)] : [Number(r), Number(r)];
			if (p[0] < 0 || p[1] < 0) throw new RangeError("the radii of roundRect cannot be negative");
			return p;
		});
		if (list.length < 1 || list.length > 4) throw new RangeError("roundRect has 1 to 4 radii");
		const [tl, tr = tl, br = tl, bl = tr] = list;
		D.roundRect(this, x, y, w, h, ...tl, ...tr, ...br, ...bl);
	};

	// contexts has the 2D contexts of canvases, by their object.
	const contexts = new WeakMap();
	// webgpu returns what webgpu.js has, which is loaded when it is first
	// used, and gpuContexts has the WebGPU contexts of canvases.
	let webgpuLoaded = null;
	const webgpu = () => webgpuLoaded || (webgpuLoaded = D.gpuLoad()(D, { domException, DOMException, EventTarget, Event, canvasSource, ImageData }));
	// webgl is as webgpu, whose contexts are in gpuContexts too.
	let webglLoaded = null;
	const webgl = () => webglLoaded || (webglLoaded = D.glLoad()(D, { EventTarget, Event, canvasSource, ImageData }));
	const gpuContexts = new WeakMap();
	const gpuSnapshot = canvas => {
		const b = newBitmap(canvas.width, canvas.height);
		gpuContexts.get(canvas)._snapshot(b);
		return b;
	};
	// getContext returns the context of a canvas of the given type: a
	// canvas has only one, of the type that was first gotten.
	function getContext(canvas, type, opts) {
		type = String(type);
		if (type === "2d") return gpuContexts.has(canvas) ? null : contextFor(canvas, opts);
		const version = { webgl: 1, "experimental-webgl": 1, webgl2: 2 }[type] || 0;
		if ((type !== "webgpu" && !version) || !D.gpuLoad || contexts.has(canvas)) return null;
		let c = gpuContexts.get(canvas);
		if (c && (c._version || 0) !== version) return null;
		if (!c && version) {
			c = webgl().newContext(canvas, canvas[ID] || 0, version, opts);
			if (c) gpuContexts.set(canvas, c);
		} else if (!c) {
			c = webgpu().canvasContext(canvas, canvas[ID] || 0);
			gpuContexts.set(canvas, c);
		}
		return c;
	}
	// pixelContext returns the 2D context that has the pixels of a canvas:
	// for one of WebGPU, that of a copy of it.
	function pixelContext(canvas) {
		if (!gpuContexts.has(canvas)) return contextFor(canvas);
		const c = contextFor(new OffscreenCanvas(canvas.width, canvas.height));
		c.drawImage(canvas, 0, 0);
		return c;
	}
	function contextFor(canvas, opts) {
		let c = contexts.get(canvas);
		if (!c) {
			c = Object.create((canvas instanceof OffscreenCanvas ? OffscreenCanvasRenderingContext2D : CanvasRenderingContext2D).prototype);
			const opaque = !!(opts && opts.alpha === false);
			D.canvasContext(c, canvas[ID] || 0, opaque, canvas.width, canvas.height);
			Object.defineProperty(c, "canvas", { value: canvas, enumerable: true });
			Object.defineProperty(c, "_opaque", { value: opaque });
			contexts.set(canvas, c);
		}
		return c;
	}
	// canvasSource returns the object of the image of the given source of
	// drawImage and others, with its width and height, or null if it is not
	// loaded yet.
	function canvasSource(src) {
		if (src instanceof HTMLImageElement) {
			const im = loadedImage(src, true);
			if (im === false) throw domException("InvalidStateError", "the image is broken");
			return im && { image: im, width: im.width, height: im.height };
		}
		if (src instanceof HTMLCanvasElement || src instanceof OffscreenCanvas) {
			if (!src.width || !src.height) throw domException("InvalidStateError", "the canvas has no pixels");
			return { image: gpuContexts.has(src) ? gpuSnapshot(src) : contextFor(src), width: src.width, height: src.height };
		}
		if (src instanceof ImageBitmap) {
			if (src._closed) throw domException("InvalidStateError", "the ImageBitmap is closed");
			return { image: src, width: src.width, height: src.height };
		}
		if (src instanceof HTMLMediaElement) {
			const im = D.videoImage(src[ID], src.currentSrc || src.src);
			return im && { image: im, width: im.width, height: im.height };
		}
		throw new TypeError("the source is not an image");
	}
	const newGradient = (type, ...v) => { const o = Object.create(CanvasGradient.prototype); D.canvasGradient(o, type, ...v); return o; };
	class CanvasRenderingContext2D { constructor() { throw illegal(); } }
	class OffscreenCanvasRenderingContext2D { constructor() { throw illegal(); } }
	for (const cls of [CanvasRenderingContext2D, OffscreenCanvasRenderingContext2D]) {
		D.canvasProto(cls.prototype);
		const setMatrix = cls.prototype._setTransform;
		delete cls.prototype._setTransform;
		const methods = {
			roundRect,
			setTransform(a, b, c, d, e, f) {
				if (arguments.length >= 6) return setMatrix.call(this, a, b, c, d, e, f);
				const m = toMatrix(a);
				setMatrix.call(this, m.a, m.b, m.c, m.d, m.e, m.f);
			},
			getTransform() { return new DOMMatrix(D.canvasMatrix(this)); },
			getContextAttributes() { return { alpha: !this._opaque, colorSpace: "srgb", desynchronized: false, willReadFrequently: false }; },
			isContextLost() { return false; },
			drawFocusIfNeeded() {},
			createLinearGradient(x0, y0, x1, y1) { return newGradient(0, x0, y0, 0, x1, y1, 0); },
			createRadialGradient(x0, y0, r0, x1, y1, r1) {
				if (r0 < 0 || r1 < 0) throw domException("IndexSizeError", "the radii of a gradient cannot be negative");
				return newGradient(1, x0, y0, r0, x1, y1, r1);
			},
			createConicGradient(angle, x, y) { return newGradient(2, x, y, angle, 0, 0, 0); },
			createPattern(src, repeat) {
				repeat = repeat === null || repeat === "" ? "repeat" : String(repeat);
				if (!["repeat", "repeat-x", "repeat-y", "no-repeat"].includes(repeat)) throw domException("SyntaxError", "invalid repetition of a pattern: " + repeat);
				const s = canvasSource(src);
				return s && D.canvasPattern(Object.create(CanvasPattern.prototype), s.image, repeat === "repeat" || repeat === "repeat-x", repeat === "repeat" || repeat === "repeat-y");
			},
			drawImage(src, ...v) {
				if (v.length !== 2 && v.length !== 4 && v.length < 8) throw new TypeError("drawImage has 3, 5 or 9 arguments");
				const s = canvasSource(src);
				if (!s) return;
				if (v.length === 2) D.canvasDraw(this, s.image, 0, 0, s.width, s.height, v[0], v[1], s.width, s.height);
				else if (v.length === 4) D.canvasDraw(this, s.image, 0, 0, s.width, s.height, ...v);
				else D.canvasDraw(this, s.image, ...v);
			},
			measureText(text) {
				const v = D.canvasMeasure(this, text), m = Object.create(TextMetrics.prototype);
				["width", "actualBoundingBoxLeft", "actualBoundingBoxRight", "fontBoundingBoxAscent", "fontBoundingBoxDescent", "actualBoundingBoxAscent", "actualBoundingBoxDescent",
					"emHeightAscent", "emHeightDescent", "hangingBaseline", "alphabeticBaseline", "ideographicBaseline"].forEach((k, i) => { m[k] = v[i]; });
				return m;
			},
			createImageData(w, h) { return typeof w === "object" ? new ImageData(w.width, w.height) : new ImageData(Math.abs(w), Math.abs(h)); },
			getImageData(x, y, w, h) { return new ImageData(new Uint8ClampedArray(D.canvasPixels(this, x, y, w, h)), Math.abs(Math.trunc(w))); },
			putImageData(im, x, y, dx = 0, dy = 0, dw = im.width, dh = im.height) {
				if (dw < 0) { dx += dw; dw = -dw; }
				if (dh < 0) { dy += dh; dh = -dh; }
				D.canvasSetPixels(this, im.data, im.width, x, y, dx, dy, dw, dh);
			},
		};
		for (const m in methods) Object.defineProperty(cls.prototype, m, { value: methods[m], writable: true, configurable: true, enumerable: true });
	}
	Object.defineProperty(Path2D.prototype, "roundRect", { value: roundRect, writable: true, configurable: true, enumerable: true });

	// encodeCanvas returns the image file of the canvas, of the given type
	// (of those supported: PNG and JPEG), and its type.
	const encodeCanvas = (canvas, type, quality) => {
		const jpeg = /^image\/jpeg$/i.test(String(type));
		return [canvas.width && canvas.height ? D.canvasEncode(pixelContext(canvas), jpeg, typeof quality === "number" ? quality : undefined) : null, jpeg ? "image/jpeg" : "image/png"];
	};
	const HTMLCanvasElement = elementClass(["canvas"], HTMLElement, cls => {
		for (const [p, i] of [["width", 0], ["height", 1]]) {
			Object.defineProperty(cls.prototype, p, {
				get() { const v = /^\s*\+?(\d+)/.exec(this.getAttribute(p) || ""); return v ? Number(v[1]) : i ? 150 : 300; },
				set(v) { v = v >>> 0; this.setAttribute(p, String(v > 0x7fffffff ? i ? 150 : 300 : v)); },
				configurable: true, enumerable: true,
			});
		}
		cls.prototype.getContext = function (type, opts) { return getContext(this, type, opts); };
		cls.prototype.toDataURL = function (type, quality) {
			const [data, t] = encodeCanvas(this, type, quality);
			return data ? "data:" + t + ";base64," + D.base64(data) : "data:,";
		};
		cls.prototype.toBlob = function (f, type, quality) {
			const [data, t] = encodeCanvas(this, type, quality);
			setTimeout(() => f(data ? new Blob([data], { type: t }) : null), 0);
		};
	});
	// OffscreenCanvas is a canvas that is not in a document.
	class OffscreenCanvas extends EventTarget {
		constructor(width, height) { super(); this._size = [width >>> 0, height >>> 0]; }
		get width() { return this._size[0]; }
		set width(v) { this._size[0] = v >>> 0; this._resize(); }
		get height() { return this._size[1]; }
		set height(v) { this._size[1] = v >>> 0; this._resize(); }
		_resize() {
			const c = contexts.get(this), gl = gpuContexts.get(this);
			if (c) D.canvasResize(c, ...this._size);
			else if (gl && gl._resized) gl._resized();
		}
		getContext(type, opts) { return getContext(this, type, opts); }
		convertToBlob(opts) {
			return new Promise((resolve, reject) => {
				const [data, t] = encodeCanvas(this, opts && opts.type, opts && opts.quality);
				if (data) resolve(new Blob([data], { type: t }));
				else reject(domException("IndexSizeError", "the canvas has no pixels"));
			});
		}
		transferToImageBitmap() {
			if (gpuContexts.has(this)) return gpuSnapshot(this);
			const c = contexts.get(this), [w, h] = this._size;
			if (!c) throw domException("InvalidStateError", "the canvas has no context");
			const b = D.cropImage(newBitmap(w, h), c, 0, 0, w, h, w, h, false, false);
			D.canvasResize(c, w, h);
			return b;
		}
	}
	// createImageBitmap returns the image of a source (or its given part),
	// also of a blob of an image file or an ImageData.
	function createImageBitmap(src, ...args) {
		const opts = (typeof args[args.length - 1] === "object" && args[args.length - 1]) || {};
		const crop = s => {
			if (!s) throw domException("InvalidStateError", "the image is not loaded");
			let [x, y, w, h] = args.length >= 4 ? args.map(v => Math.trunc(Number(v))) : [0, 0, s.width, s.height];
			if (!w || !h) throw new RangeError("the size of an ImageBitmap cannot be zero");
			if (w < 0) { x += w; w = -w; }
			if (h < 0) { y += h; h = -h; }
			let rw = opts.resizeWidth, rh = opts.resizeHeight;
			if (rw === undefined) rw = rh === undefined ? w : Math.ceil(w * rh / h);
			if (rh === undefined) rh = opts.resizeWidth === undefined ? h : Math.ceil(h * rw / w);
			const b = D.cropImage(newBitmap(rw, rh), s.image, x, y, w, h, rw, rh, opts.imageOrientation === "flipY", opts.resizeQuality !== "pixelated");
			if (!b) throw domException("InvalidStateError", "the image has no pixels");
			return b;
		};
		return new Promise((resolve, reject) => {
			if (src instanceof Blob) {
				D.decodeImage(newCallback(im => {
					try {
						resolve(crop(im && { image: im, width: im.width, height: im.height }));
					} catch (e) { reject(e); }
				}), src._data);
			} else if (src instanceof ImageData) {
				resolve(crop({ image: D.pixelsImage(src.data, src.width, src.height), width: src.width, height: src.height }));
			} else resolve(crop(canvasSource(src)));
		});
	}
	// BroadcastChannel sends messages to the other channels of its name in
	// the page (the only one of its origin here), asynchronously.
	const broadcastChannels = new Set();
	class BroadcastChannel extends EventTarget {
		constructor(name) { super(); this.name = String(name); this._closed = false; this.onmessage = null; this.onmessageerror = null; broadcastChannels.add(this); }
		postMessage(data) {
			if (this._closed) throw domException("InvalidStateError", "the channel is closed");
			const msg = cloneJSON(data);
			for (const c of broadcastChannels) {
				if (c === this || c.name !== this.name) continue;
				setTimeout(() => {
					if (c._closed) return;
					const ev = new MessageEvent("message", { data: cloneDecode(JSON.parse(msg)), origin: location.origin });
					if (typeof c.onmessage === "function") c.onmessage(ev);
					c.dispatchEvent(ev);
				}, 0);
			}
		}
		close() { this._closed = true; broadcastChannels.delete(this); }
	}
	// Media elements (video and audio): they are played by the player of
	// the app (D.hasMediaPlayer, see MediaPlayer in Go), which sends the
	// events of their playing (D.mediaEvents) with its state, also those of
	// audio elements that are not in the document (as new Audio(url)).
	// Without a player, they are not played, but the metadata
	// (duration and size) of their source is loaded (D.mediaMetadata) when
	// a script first uses their state or listens to their events, and when
	// their source changes, as browsers do for preload="metadata": pages
	// wait for it (as for the chapters of the video of github.com). Their
	// play() is rejected as when autoplay is not allowed.
	const mediaPlayer = D.hasMediaPlayer();
	const mediaEvents = new Set(["loadstart", "durationchange", "loadedmetadata", "loadeddata", "canplay",
		"canplaythrough", "error", "emptied", "progress", "suspend", "abort"]);
	const mediaStates = { HAVE_NOTHING: 0, HAVE_METADATA: 1, HAVE_CURRENT_DATA: 2, HAVE_FUTURE_DATA: 3, HAVE_ENOUGH_DATA: 4,
		NETWORK_EMPTY: 0, NETWORK_IDLE: 1, NETWORK_LOADING: 2, NETWORK_NO_SOURCE: 3 };
	// TrackList is a list of the tracks of a media element (TextTrackList,
	// AudioTrackList, VideoTrackList).
	class TrackList extends EventTarget {
		constructor() { super(); this._list = []; }
		get length() { return this._list.length; }
		getTrackById(id) { return this._list.find(t => t.id === id) || null; }
		_add(t) {
			this[this._list.length] = t;
			this._list.push(t);
			const ev = new Event("addtrack");
			ev.track = t;
			this.dispatchEvent(ev);
		}
		[Symbol.iterator]() { return this._list[Symbol.iterator](); }
	}
	defineSimpleHandlers(TrackList, ["addtrack", "removetrack", "change"]);
	class TextTrack extends EventTarget {
		constructor(kind, label, language) {
			super();
			Object.assign(this, { kind: String(kind || "subtitles"), label: String(label || ""), language: String(language || ""), id: "", mode: "hidden", inBandMetadataTrackDispatchType: "" });
			this.cues = [];
			this.activeCues = [];
		}
		addCue(c) { this.cues.push(c); }
		removeCue(c) { this.cues = this.cues.filter(x => x !== c); }
	}
	defineSimpleHandlers(TextTrack, ["cuechange"]);

	const HTMLMediaElement = elementClass([], HTMLElement, cls => {
		reflectURL(cls, ["src"]);
		reflect(cls, ["preload", "crossOrigin"], ["autoplay", "controls", "loop", "playsInline"]);
		// played by the player of the app
		cls.prototype._played = function () { return mediaPlayer; };
		Object.assign(cls, mediaStates);
		Object.assign(cls.prototype, mediaStates);
		const srcDesc = Object.getOwnPropertyDescriptor(cls.prototype, "src");
		Object.defineProperty(cls.prototype, "src", {
			get: srcDesc.get,
			set(v) { srcDesc.set.call(this, v); this._mediaLoad(); },
			configurable: true,
		});
		// the media state of the element
		cls.prototype._media = function () {
			if (!this.__media) {
				this.__media = { src: null, readyState: 0, networkState: 0, duration: NaN, width: 0, height: 0, error: null, currentTime: 0, volume: 1, rate: 1,
					paused: true, ended: false, muted: this.hasAttribute("muted") };
			}
			return this.__media;
		};
		// the URL of the source of the element: its src, or that of its first source element
		cls.prototype._mediaSrc = function () {
			if (this.hasAttribute("src")) return this.src;
			const s = this.querySelector("source[src]");
			return s ? new URL(s.getAttribute("src"), document.baseURI).href : "";
		};
		// _mediaLoad loads the metadata of the source of the element if it
		// has changed (or if force).
		cls.prototype._mediaLoad = function (force) {
			const m = this._media();
			const src = this._mediaSrc();
			if (src === m.src && !force) return;
			const had = m.src;
			Object.assign(m, { src, readyState: 0, duration: NaN, width: 0, height: 0, error: null, currentTime: 0 });
			if (had) this.dispatchEvent(new Event("emptied"));
			if (!src) {
				m.networkState = had === null ? 0 : 3;
				return;
			}
			m.networkState = 2;
			Promise.resolve().then(() => { if (m.src === src) this.dispatchEvent(new Event("loadstart")); });
			if (this._played()) { // (its events are sent by the player)
				const ms = mediaSourcesByURL.get(src);
				if (ms) ms._attach(this);
				D.mediaLoad(this[ID]);
				return;
			}
			D.mediaMetadata(newCallback((duration, width, height, err) => {
				if (m.src !== src) return; // another source since
				if (err) {
					m.networkState = 3;
					m.error = new MediaError(MediaError.MEDIA_ERR_SRC_NOT_SUPPORTED, String(err));
					this.dispatchEvent(new Event("error"));
					return;
				}
				Object.assign(m, { duration, width, height, readyState: 1, networkState: 1 });
				this.dispatchEvent(new Event("durationchange"));
				this.dispatchEvent(new Event("loadedmetadata"));
				this.dispatchEvent(new Event("suspend"));
			}), src);
		};
		const state = (name, f) => Object.defineProperty(cls.prototype, name, {
			get() { this._mediaLoad(); return f(this._media()); },
			configurable: true,
		});
		state("readyState", m => m.readyState);
		state("networkState", m => m.networkState);
		state("duration", m => m.duration);
		state("videoWidth", m => m.width);
		state("videoHeight", m => m.height);
		state("error", m => m.error);
		state("currentSrc", m => m.src || "");
		const noRange = () => { throw domException("IndexSizeError", "no time range"); };
		const ranges = { length: 0, start: noRange, end: noRange };
		for (const p of ["played", "seekable"]) Object.defineProperty(cls.prototype, p, { get() { return ranges; } });
		// the buffered ranges of a MediaSource
		Object.defineProperty(cls.prototype, "buffered", {
			get() {
				const ms = this.__mediaSource;
				return ms && ms._url === this._media().src ? timeRanges(ms._buffered()) : ranges;
			},
		});
		Object.defineProperty(cls.prototype, "currentTime", {
			get() {
				// (the time of the player as it plays, between timeupdates)
				const m = this._media();
				if (this._played() && !m.paused) {
					const t = D.mediaTime(this[ID]);
					if (t >= 0) m.currentTime = t;
				}
				return m.currentTime;
			},
			set(v) {
				const m = this._media();
				m.currentTime = Math.max(0, Number(v) || 0);
				if (Number.isFinite(m.duration)) m.currentTime = Math.min(m.currentTime, m.duration);
				if (this._played()) {
					D.mediaSeek(this[ID], m.currentTime);
					m.ended = false;
					this.dispatchEvent(new Event("seeking"));
					Promise.resolve().then(() => this.dispatchEvent(new Event("seeked")));
				}
				this.dispatchEvent(new Event("timeupdate"));
			},
		});
		const setVolume = (el, volume, muted) => {
			const m = el._media();
			if (m.volume === volume && m.muted === muted) return;
			Object.assign(m, { volume, muted });
			if (el._played()) D.mediaVolume(el[ID], volume, muted);
			el.dispatchEvent(new Event("volumechange"));
		};
		Object.defineProperty(cls.prototype, "volume", {
			get() { return this._media().volume; },
			set(v) {
				v = Number(v);
				if (!(v >= 0 && v <= 1)) throw domException("IndexSizeError", "the volume is not between 0 and 1");
				setVolume(this, v, this._media().muted);
			},
		});
		Object.defineProperty(cls.prototype, "muted", { get() { return this._media().muted; }, set(v) { setVolume(this, this._media().volume, !!v); } });
		Object.defineProperty(cls.prototype, "defaultMuted", {
			get() { return this.hasAttribute("muted"); },
			set(v) { if (v) this.setAttribute("muted", ""); else this.removeAttribute("muted"); },
		});
		Object.defineProperty(cls.prototype, "playbackRate", { get() { return this._media().rate; }, set(v) { this._media().rate = Number(v); this.dispatchEvent(new Event("ratechange")); } });
		Object.defineProperty(cls.prototype, "defaultPlaybackRate", { get() { return 1; }, set() {} });
		Object.defineProperty(cls.prototype, "paused", { get() { return this._media().paused; } });
		Object.defineProperty(cls.prototype, "ended", { get() { return this._media().ended; } });
		Object.defineProperty(cls.prototype, "seeking", { get() { return false; } });
		cls.prototype.play = function () {
			this._mediaLoad();
			if (!this._played()) return Promise.reject(domException("NotAllowedError", "media playback is not supported"));
			const err = D.mediaPlay(this[ID]);
			if (err) return Promise.reject(domException("NotSupportedError", err));
			const m = this._media();
			if (m.paused) { // (the player sends play and playing)
				m.paused = false;
				m.ended = false;
			}
			return Promise.resolve();
		};
		cls.prototype.pause = function () {
			if (!this._played()) return;
			const m = this._media();
			D.mediaPause(this[ID]);
			m.paused = true; // (the player sends pause)
		};
		cls.prototype.load = function () { this._mediaLoad(true); };
		// the types of media that can be played: with the player (FFmpeg),
		// also WebM, QuickTime and Ogg, and HLS (as in Safari), which players
		// of web pages (as video.js) then set as the source (instead of MSE,
		// MediaSource, which is not supported)
		cls.prototype.canPlayType = function (t) {
			t = String(t).toLowerCase();
			if (/^(video|audio)\/mp4\b/.test(t)) return "maybe";
			if (!this._played()) return "";
			return /^(video\/(webm|quicktime|ogg)|audio\/(webm|ogg|mpeg|mp3|aac|wav|wave|x-wav|flac|x-flac|opus|x-m4a|mp4a-latm)|application\/(vnd\.apple\.mpegurl|x-mpegurl)|audio\/(x-)?mpegurl)\b/.test(t) ? "maybe" : "";
		};
		cls.prototype.fastSeek = function (t) { this.currentTime = t; };
		// the lists of tracks of the media (text tracks, as of captions, are
		// not shown; the audio and video tracks are those of the player)
		for (const p of ["textTracks", "audioTracks", "videoTracks"]) {
			Object.defineProperty(cls.prototype, p, {
				get() {
					const k = "__" + p;
					if (!this[k]) this[k] = new TrackList();
					return this[k];
				},
			});
		}
		cls.prototype.addTextTrack = function (kind, label, language) {
			const t = new TextTrack(kind, label, language);
			this.textTracks._add(t);
			return t;
		};
		const addListener = cls.prototype.addEventListener;
		cls.prototype.addEventListener = function (type, ...rest) {
			const r = addListener.call(this, type, ...rest);
			if (mediaEvents.has(String(type))) this._mediaLoad();
			return r;
		};
	});
	// ---- Media Source Extensions (see mse.go) ----

	// timeRanges returns TimeRanges of the given flat array of the starts
	// and ends of ranges.
	const timeRanges = flat => {
		const n = flat.length / 2;
		const check = i => { if (!(i >= 0 && i < n)) throw domException("IndexSizeError", "no time range " + i); };
		return { length: n, start(i) { check(i); return flat[2 * i]; }, end(i) { check(i); return flat[2 * i + 1]; } };
	};
	// intersectRanges returns the intersection of the given flat arrays of
	// ranges (the buffered ranges of a media element, of its buffers).
	const intersectRanges = (a, b) => {
		const r = [];
		for (let i = 0; i < a.length; i += 2) {
			for (let j = 0; j < b.length; j += 2) {
				const s = Math.max(a[i], b[j]), e = Math.min(a[i + 1], b[j + 1]);
				if (s < e) r.push(s, e);
			}
		}
		return r;
	};
	const mediaSourcesByURL = new Map(); // object URL -> MediaSource

	class SourceBuffer extends EventTarget {
		constructor(ms, id, type) {
			super();
			Object.assign(this, { _ms: ms, _id: id, _type: type, updating: false, mode: "segments", _offset: 0, appendWindowStart: 0, appendWindowEnd: Infinity });
		}
		// the timestampOffset, which is added to the times of the media
		// appended after it is set
		get timestampOffset() { return this._offset; }
		set timestampOffset(v) {
			if (this.updating) throw domException("InvalidStateError", "the SourceBuffer is updating");
			this._offset = Number(v) || 0;
			D.mseSetOffset(this._id, this._offset);
		}
		get buffered() { return timeRanges(D.mseBuffered(this._id)); }
		_ranges() { return D.mseBuffered(this._id); }
		// _op does the given operation of the buffer at once (as an append,
		// whose data is copied), with its events after (as in browsers).
		_op(f) {
			const ms = this._ms;
			if (ms.readyState === "closed") throw domException("InvalidStateError", "the MediaSource is closed");
			if (this.updating) throw domException("InvalidStateError", "the SourceBuffer is updating");
			if (ms.readyState === "ended") {
				ms.readyState = "open";
				ms.dispatchEvent(new Event("sourceopen"));
			}
			const err = f();
			this.updating = true;
			this.dispatchEvent(new Event("updatestart"));
			setTimeout(() => {
				if (!this.updating) return; // (aborted)
				this.updating = false;
				this.dispatchEvent(new Event(err ? "error" : "update"));
				this.dispatchEvent(new Event("updateend"));
			}, 0);
		}
		appendBuffer(data) { this._op(() => D.mseAppend(this._id, data)); }
		remove(start, end) { this._op(() => { D.mseRemove(this._id, Number(start), Number(end)); return ""; }); }
		abort() {
			D.mseAbort(this._id);
			if (this.updating) {
				this.updating = false;
				this.dispatchEvent(new Event("abort"));
				this.dispatchEvent(new Event("updateend"));
			}
		}
		changeType(type) { this._type = String(type); }
	}
	defineSimpleHandlers(SourceBuffer, ["updatestart", "update", "updateend", "error", "abort"]);

	class SourceBufferList extends EventTarget {
		constructor() { super(); this._list = []; }
		get length() { return this._list.length; }
		_set(list) {
			for (let i = 0; i < this._list.length; i++) delete this[i];
			this._list = list;
			list.forEach((b, i) => { this[i] = b; });
		}
		[Symbol.iterator]() { return this._list[Symbol.iterator](); }
	}
	defineSimpleHandlers(SourceBufferList, ["addsourcebuffer", "removesourcebuffer"]);

	class MediaSource extends EventTarget {
		constructor() {
			super();
			const [id, url] = D.mseCreate();
			Object.assign(this, { _id: id, _url: url, readyState: "closed", _duration: NaN, _el: null });
			this.sourceBuffers = new SourceBufferList();
			this.activeSourceBuffers = this.sourceBuffers;
			mediaSourcesByURL.set(url, this);
		}
		static isTypeSupported(t) { return D.mseTypeSupported(String(t)); }
		static get canConstructInDedicatedWorker() { return false; }
		get duration() { return this._duration; }
		set duration(v) {
			if (this.readyState !== "open") throw domException("InvalidStateError", "the MediaSource is not open");
			this._duration = Number(v);
			D.mseSetDuration(this._id, this._duration);
			const el = this._el;
			if (el) {
				el._media().duration = this._duration;
				el.dispatchEvent(new Event("durationchange"));
			}
		}
		addSourceBuffer(type) {
			type = String(type);
			if (!MediaSource.isTypeSupported(type)) throw domException("NotSupportedError", "the type is not supported: " + type);
			if (this.readyState !== "open") throw domException("InvalidStateError", "the MediaSource is not open");
			const sb = new SourceBuffer(this, D.mseAddBuffer(this._id, type), type);
			this.sourceBuffers._set([...this.sourceBuffers._list, sb]);
			this.sourceBuffers.dispatchEvent(new Event("addsourcebuffer"));
			return sb;
		}
		removeSourceBuffer(sb) {
			D.mseRemoveBuffer(sb._id);
			this.sourceBuffers._set(this.sourceBuffers._list.filter(b => b !== sb));
			this.sourceBuffers.dispatchEvent(new Event("removesourcebuffer"));
		}
		endOfStream() {
			if (this.readyState !== "open") throw domException("InvalidStateError", "the MediaSource is not open");
			this.readyState = "ended";
			D.mseEnd(this._id);
			this.dispatchEvent(new Event("sourceended"));
		}
		setLiveSeekableRange() {}
		clearLiveSeekableRange() {}
		// _attach attaches the media source to the given media element,
		// whose source is its object URL, which opens it.
		_attach(el) {
			this._el = el;
			el.__mediaSource = this;
			if (this.readyState !== "closed") return;
			this.readyState = "open";
			Promise.resolve().then(() => this.dispatchEvent(new Event("sourceopen")));
		}
		// _buffered returns the buffered ranges of its media (those of all
		// of its buffers).
		_buffered() {
			const list = this.sourceBuffers._list;
			if (!list.length) return [];
			return list.slice(1).reduce((r, b) => intersectRanges(r, b._ranges()), list[0]._ranges());
		}
	}
	defineSimpleHandlers(MediaSource, ["sourceopen", "sourceended", "sourceclose"]);

	const HTMLDetailsElement = elementClass(["details"], HTMLElement, cls => reflect(cls, [], ["open"]));
	// openDialogs are the dialogs that scripts have opened, in order, with
	// the elements that had the focus before.
	const openDialogs = [];
	// opened gives the focus to the element of the given dialog, that has
	// been opened, with autofocus, or to the first that can have it, as in
	// browsers (as the field of the search dialog of MDN).
	function opened(d) {
		if (!openDialogs.some(o => o.dialog === d)) openDialogs.push({ dialog: d, focused });
		const can = [...d.querySelectorAll("input, textarea, select, button, a[href], [tabindex], [contenteditable]")].filter(el =>
			!el.disabled && el.type !== "hidden" && el.getAttribute("tabindex") !== "-1" && !el.closest("[hidden], [inert]"));
		const el = can.find(el => el.hasAttribute("autofocus")) || can[0];
		if (el) el.focus();
	}
	// topDialog returns the last open dialog for which the given function
	// returns true, if any.
	function topDialog(f) {
		for (let i = openDialogs.length - 1; i >= 0; i--) {
			const d = openDialogs[i].dialog;
			if (!d.open || !d.isConnected) openDialogs.splice(i, 1); // (closed by its attribute, or removed)
			else if (f(d)) return d;
		}
		return null;
	}
	const isModal = d => d.hasAttribute("data-htmlcore-modal");
	// inFlat returns whether the given node is in the given element as it is
	// rendered: in its shadow tree, or its slots, too.
	function inFlat(el, n) {
		while (n && n !== el) n = n.assignedSlot || (n instanceof ShadowRoot ? n.host : n.parentNode);
		return !!n;
	}
	const HTMLDialogElement = elementClass(["dialog"], HTMLElement, cls => {
		reflect(cls, [], ["open"]);
		// a modal dialog is marked for the :modal selector of the style
		// sheets (htmlcore.ModalAttr), which is in the top layer
		cls.prototype.show = function () { this.open = true; opened(this); };
		cls.prototype.showModal = function () { this.setAttribute("data-htmlcore-modal", ""); this.open = true; opened(this); };
		// requestClose closes the dialog unless a listener of its cancel
		// event prevents it, as for the Escape key
		cls.prototype.requestClose = function (v) {
			if (this.open && this.dispatchEvent(new Event("cancel", { cancelable: true }))) this.close(v);
		};
		cls.prototype.close = function (v) {
			if (!this.open) return;
			this.removeAttribute("data-htmlcore-modal");
			this.open = false;
			const d = openDialogs.find(d => d.dialog === this);
			if (d) {
				// the focus goes back to what had it before, if it is in the dialog
				openDialogs.splice(openDialogs.indexOf(d), 1);
				if (focused && inFlat(this, focused)) {
					if (d.focused && d.focused.isConnected) d.focused.focus(); else focused.blur();
				}
			}
			this.returnValue = v === undefined ? this.returnValue || "" : String(v);
			this.dispatchEvent(new Event("close"));
		};
	});
	const HTMLDivElement = elementClass(["div"]);
	const HTMLSpanElement = elementClass(["span"]);
	const HTMLParagraphElement = elementClass(["p"]);
	const HTMLHeadingElement = elementClass(["h1", "h2", "h3", "h4", "h5", "h6"]);
	const HTMLUListElement = elementClass(["ul"]);
	const HTMLOListElement = elementClass(["ol"]);
	const HTMLLIElement = elementClass(["li"]);
	const HTMLTableElement = elementClass(["table"], HTMLElement, cls => {
		Object.defineProperty(cls.prototype, "rows", { get() { return this.querySelectorAll("tr"); } });
		Object.defineProperty(cls.prototype, "tBodies", { get() { return this.querySelectorAll("tbody"); } });
	});
	const HTMLTableRowElement = elementClass(["tr"], HTMLElement, cls => {
		Object.defineProperty(cls.prototype, "cells", { get() { return list(D.children(this[ID]).filter(id => D.name(id) === "td" || D.name(id) === "th")); } });
	});
	const HTMLTableCellElement = elementClass(["td", "th"]);
	const HTMLHtmlElement = elementClass(["html"]);
	const HTMLHeadElement = elementClass(["head"]);
	const HTMLBodyElement = elementClass(["body"]);
	const HTMLPreElement = elementClass(["pre"]);
	const HTMLBRElement = elementClass(["br"]);
	const HTMLHRElement = elementClass(["hr"]);
	const HTMLFieldSetElement = elementClass(["fieldset"]);
	const HTMLVideoElement = elementClass(["video"], HTMLMediaElement);
	const HTMLAudioElement = elementClass(["audio"], HTMLMediaElement);
	const HTMLDirectoryElement = elementClass(["dir"]);
	const HTMLMarqueeElement = elementClass(["marquee"], HTMLElement, cls => { cls.prototype.start = cls.prototype.stop = function () {}; });
	const HTMLFrameSetElement = elementClass(["frameset"]);
	const HTMLFrameElement = elementClass(["frame"], HTMLElement, cls => {
		for (const p of ["contentWindow", "contentDocument"]) Object.defineProperty(cls.prototype, p, Object.getOwnPropertyDescriptor(HTMLIFrameElement.prototype, p));
	});
	tagClasses.listing = tagClasses.xmp = HTMLPreElement;
	const HTMLUnknownElement = class extends HTMLElement {};

	// ElementInternals is what a custom element has for itself: its value in
	// a form (if its class is formAssociated), its validity and its states.
	class ElementInternals {
		get shadowRoot() { return this._el.shadowRoot || (shadows.get(this._el) || { root: null }).root; }
		_control() {
			if (!this._el.constructor.formAssociated) throw domException("NotSupportedError", "the element is not associated with forms");
			return this._el;
		}
		get form() { return formOf(this._control()); }
		get labels() { const el = this._control(); return el.id ? document.querySelectorAll("label[for='" + el.id + "']") : list([]); }
		get willValidate() { return !this._control().hasAttribute("disabled"); }
		get validity() { this._control(); return this._validity; }
		get validationMessage() { this._control(); return this._message; }
		setFormValue(v) { this._control(); this._value = v; }
		setValidity(flags, message) {
			this._control();
			const v = Object.create(null);
			let valid = true;
			for (const k of Object.keys(validityChecks)) { v[k] = !!(flags && flags[k]); if (v[k]) valid = false; }
			if (!valid && !message) throw new TypeError("a validity that is not valid needs a message");
			v.valid = valid;
			this._validity = Object.freeze(v);
			this._message = valid ? "" : String(message);
		}
		checkValidity() {
			const el = this._control();
			if (!this.willValidate || this._validity.valid) return true;
			el.dispatchEvent(new Event("invalid", { cancelable: true }));
			return false;
		}
		reportValidity() { const ok = this.checkValidity(); if (!ok) this._el.focus(); return ok; }
	}
	class CustomStateSet extends Set {}
	const internals = new WeakMap(); // the internals of elements that are in forms
	const formElements = new Set(); // their names
	HTMLElement.prototype.attachInternals = function () {
		const def = registry.get(this.localName);
		if (!def) throw domException("NotSupportedError", "only custom elements have internals");
		if (this._internals) throw domException("NotSupportedError", "the element already has its internals");
		const it = Object.create(ElementInternals.prototype);
		for (const [k, v] of Object.entries({ _el: this, _validity: Object.freeze({ valid: true }), _message: "", _value: null, states: new CustomStateSet() })) {
			Object.defineProperty(it, k, { value: v, writable: true });
		}
		Object.defineProperty(this, "_internals", { value: it });
		if (def.cls.formAssociated) { internals.set(this, it); formElements.add(this.localName); }
		return it;
	};
	// the elements that have no class of their own
	for (const t of ("abbr acronym address article aside b basefont bdi bdo big center cite code dd dfn dt em figcaption figure footer header hgroup i kbd main mark nav " +
		"nobr noembed noframes noscript plaintext rb rp rt rtc ruby s samp search section small strike strong sub summary sup tt u var wbr").split(" ")) tagClasses[t] = HTMLElement;

	const cors = [["anonymous", "use-credentials"], "anonymous"];
	const referrerPolicies = [["", "no-referrer", "no-referrer-when-downgrade", "same-origin", "origin", "strict-origin", "origin-when-cross-origin", "strict-origin-when-cross-origin", "unsafe-url"]];
	const lazyLoading = [["lazy", "eager"], "eager"];
	const priorities = [["high", "low", "auto"], "auto"];
	const formEncodings = ["application/x-www-form-urlencoded", "multipart/form-data", "text/plain"];
	const cellAligns = "align ch chOff vAlign";
	reflectAll(HTMLElement, {
		string: "title lang accessKey nonce", boolean: "autofocus",
		keywords: {
			dir: [["ltr", "rtl", "auto"]],
			enterKeyHint: [["enter", "done", "go", "next", "previous", "search", "send"]],
			inputMode: [["none", "text", "tel", "url", "email", "numeric", "decimal", "search"]],
			autocapitalize: [["off", "none", "on", "sentences", "words", "characters"], "", "sentences"],
		},
	});
	reflectAll(HTMLAnchorElement, {
		string: "target download ping rel hreflang type coords charset name rev shape", url: "href", tokens: "relList", keywords: { referrerPolicy: referrerPolicies },
	});
	reflectAll(HTMLAreaElement, {
		string: "alt coords shape target download ping rel hreflang type", url: "href", boolean: "noHref", tokens: "relList", keywords: { referrerPolicy: referrerPolicies },
	});
	reflectAll(HTMLImageElement, {
		string: "alt srcset sizes useMap name align", nullString: "border", url: "src lowsrc longDesc", boolean: "isMap", unsigned: "hspace vspace",
		nullKeywords: { crossOrigin: cors },
		keywords: { referrerPolicy: referrerPolicies, decoding: [["async", "sync", "auto"], "auto"], loading: lazyLoading, fetchPriority: priorities },
	});
	reflectAll(HTMLIFrameElement, {
		string: "srcdoc name width height align scrolling frameBorder allow", nullString: "marginHeight marginWidth", url: "src longDesc", boolean: "allowFullscreen",
		keywords: { referrerPolicy: referrerPolicies, loading: lazyLoading },
	});
	reflectAll(HTMLFrameElement, { string: "name scrolling frameBorder", nullString: "marginHeight marginWidth", url: "src longDesc", boolean: "noResize" });
	reflectAll(HTMLFrameSetElement, { string: "cols rows" });
	reflectAll(HTMLEmbedElement, { string: "type width height align name", url: "src" });
	reflectAll(HTMLObjectElement, {
		string: "type name useMap width height align archive code standby codeType", nullString: "border", url: "data codeBase", boolean: "declare", unsigned: "hspace vspace",
	});
	reflectAll(HTMLParamElement, { string: "name value type valueType" });
	reflectAll(HTMLMediaElement, {
		boolean: "autoplay controls loop defaultMuted", tokens: "controlsList", nullKeywords: { crossOrigin: cors },
		keywords: { preload: [["none", "metadata", "auto"], "metadata"], loading: lazyLoading },
	});
	reflectAll(HTMLVideoElement, { url: "poster", boolean: "playsInline", unsigned: "width height" });
	reflectAll(HTMLSourceElement, { string: "type srcset sizes media", url: "src", unsigned: "width height" });
	reflectAll(HTMLTrackElement, {
		string: "srclang label", url: "src", boolean: "default", keywords: { kind: [["subtitles", "captions", "descriptions", "chapters", "metadata"], "subtitles", "metadata"] },
	});
	reflectAll(HTMLMapElement, { string: "name" });
	const formKeywords = methods => ({ formEnctype: [formEncodings, "", formEncodings[0]], formMethod: [methods, "", "get"] });
	reflectAll(HTMLInputElement, {
		string: "accept alt dirName formTarget max min name pattern placeholder step align useMap", url: "src", unsigned: "width height",
		boolean: "defaultChecked disabled formNoValidate multiple readOnly required", limitedLong: "maxLength minLength", positive: { size: [20] },
		keywords: formKeywords(["get", "post"]),
	});
	reflectAll(HTMLTextAreaElement, {
		string: "dirName name placeholder wrap", boolean: "disabled readOnly required", limitedLong: "maxLength minLength", fallback: { cols: [20], rows: [2] },
	});
	reflectAll(HTMLSelectElement, { string: "name", boolean: "disabled multiple required", unsigned: "size" });
	reflectAll(HTMLButtonElement, {
		string: "formTarget name value", boolean: "disabled formNoValidate",
		keywords: Object.assign(formKeywords(["get", "post", "dialog"]), { type: [["submit", "reset", "button"], "submit"] }),
	});
	for (const [cls, p] of [[HTMLInputElement, "formAction"], [HTMLButtonElement, "formAction"], [HTMLFormElement, "action"]]) {
		// (that of the document if there is none)
		const [get, set] = reflectors.url(p.toLowerCase());
		Object.defineProperty(cls.prototype, p, { get() { return this.getAttribute(p) ? get.call(this) : document.URL; }, set, configurable: true, enumerable: true });
	}
	reflectAll(HTMLFormElement, {
		string: "acceptCharset name target rel", boolean: "noValidate", tokens: "relList",
		keywords: { autocomplete: [["on", "off"], "on"], enctype: [formEncodings, formEncodings[0]], encoding: [formEncodings, formEncodings[0]], method: [["get", "post", "dialog"], "get"] },
	});
	for (const cls of [HTMLOutputElement, HTMLFieldSetElement, HTMLObjectElement]) validates(cls, true);
	delete HTMLSelectElement.prototype.readOnly; // (selects do not have it)
	Object.defineProperty(HTMLFieldSetElement.prototype, "elements", { get() { return this.querySelectorAll("input, select, textarea, button, fieldset, output, object"); }, configurable: true });
	Object.defineProperty(HTMLFieldSetElement.prototype, "type", { get() { return "fieldset"; }, configurable: true });
	Object.defineProperty(HTMLOutputElement.prototype, "type", { get() { return "output"; }, configurable: true });
	reflectAll(HTMLFieldSetElement, { string: "name", boolean: "disabled" });
	reflectAll(HTMLLegendElement, { string: "align" });
	reflectAll(HTMLLabelElement, { string: "htmlFor" });
	reflectAll(HTMLOptGroupElement, { string: "label", boolean: "disabled" });
	reflectAll(HTMLOptionElement, { boolean: "disabled defaultSelected" });
	reflectAll(HTMLOutputElement, { string: "name", tokens: "htmlFor" });
	reflectAll(HTMLParagraphElement, { string: "align" });
	reflectAll(HTMLDivElement, { string: "align" });
	reflectAll(HTMLHeadingElement, { string: "align" });
	reflectAll(HTMLHRElement, { string: "align color size width", boolean: "noShade" });
	reflectAll(HTMLPreElement, { long: "width" });
	reflectAll(HTMLQuoteElement, { url: "cite" });
	reflectAll(HTMLModElement, { string: "dateTime", url: "cite" });
	reflectAll(HTMLOListElement, { string: "type", boolean: "reversed compact", long: { start: [1] } });
	reflectAll(HTMLUListElement, { string: "type", boolean: "compact" });
	reflectAll(HTMLLIElement, { string: "type", long: "value" });
	for (const cls of [HTMLDListElement, HTMLMenuElement, HTMLDirectoryElement]) reflectAll(cls, { boolean: "compact" });
	reflectAll(HTMLBaseElement, { string: "target" });
	reflectAll(HTMLLinkElement, {
		string: "rel media integrity hreflang type charset rev target imageSrcset imageSizes", url: "href", tokens: "relList sizes blocking", nullKeywords: { crossOrigin: cors },
		keywords: {
			as: ["fetch audio document embed font image manifest object report script sharedworker style track video worker xslt".split(" ")],
			referrerPolicy: referrerPolicies, fetchPriority: priorities,
		},
	});
	reflectAll(HTMLMetaElement, { string: "name httpEquiv content media scheme charset" });
	reflectAll(HTMLStyleElement, { string: "media type" });
	reflectAll(HTMLHtmlElement, { string: "version" });
	reflectAll(HTMLScriptElement, {
		string: "type charset integrity event htmlFor", url: "src", boolean: "noModule defer", nullKeywords: { crossOrigin: cors },
		keywords: { referrerPolicy: referrerPolicies, fetchPriority: priorities },
	});
	reflectAll(HTMLSlotElement, { string: "name" });
	reflectAll(HTMLTimeElement, { string: "dateTime" });
	reflectAll(HTMLDataElement, { string: "value" });
	reflectAll(HTMLBRElement, { string: "clear" });
	reflectAll(HTMLFontElement, { string: "face size", nullString: "color" });
	reflectAll(HTMLBodyElement, { string: "background", nullString: "text link vLink aLink bgColor" });
	reflectAll(HTMLMarqueeElement, {
		string: "bgColor height width", unsigned: { hspace: [], vspace: [], scrollAmount: [6], scrollDelay: [85] }, boolean: "trueSpeed",
		keywords: { behavior: [["scroll", "slide", "alternate"], "scroll"], direction: [["up", "right", "down", "left"], "left"] },
	});
	reflectAll(HTMLTableElement, { string: "align border frame rules summary width", nullString: "bgColor cellPadding cellSpacing" });
	reflectAll(HTMLTableCaptionElement, { string: "align" });
	reflectAll(HTMLTableColElement, { string: cellAligns + " width", clamped: { span: [1, 1, 1000] } });
	reflectAll(HTMLTableSectionElement, { string: cellAligns });
	reflectAll(HTMLTableRowElement, { string: cellAligns, nullString: "bgColor" });
	reflectAll(HTMLTableCellElement, {
		string: cellAligns + " headers abbr axis height width", nullString: "bgColor", boolean: "noWrap", clamped: { colSpan: [1, 1, 1000], rowSpan: [1, 0, 65534] },
		keywords: { scope: [["row", "col", "rowgroup", "colgroup"]] },
	});
	// the ARIA attributes, which are null if there are none
	for (const p of ["role"].concat(("Atomic AutoComplete BrailleLabel BrailleRoleDescription Busy Checked ColCount ColIndex ColIndexText ColSpan Current Description Disabled Expanded HasPopup Hidden " +
		"Invalid KeyShortcuts Label Level Live Modal MultiLine MultiSelectable Orientation Placeholder PosInSet Pressed ReadOnly Relevant Required RoleDescription RowCount RowIndex RowIndexText " +
		"RowSpan Selected SetSize Sort ValueMax ValueMin ValueNow ValueText").split(" ").map(n => "aria" + n))) {
		const a = p === "role" ? p : "aria-" + p.slice(4).toLowerCase();
		Object.defineProperty(Element.prototype, p, {
			get() { return this.getAttribute(a); },
			set(v) { if (v === null || v === undefined) this.removeAttribute(a); else this.setAttribute(a, v); },
			configurable: true, enumerable: true,
		});
	}
	// SVGElement is the class of the elements of SVG, with the geometry of
	// those that are drawn (SVGGraphicsElement), as the text of the labels
	// of pexels.com, whose getBBox was missing
	const SVGElement = class extends Element {
		getBBox() { const r = this.getBoundingClientRect(); return { x: 0, y: 0, width: r.width, height: r.height }; }
		getScreenCTM() { return new DOMMatrix(); }
		getCTM() { return new DOMMatrix(); }
		getComputedTextLength() { return this.getBoundingClientRect().width; }
		getTotalLength() { return 0; }
		getPointAtLength() { return { x: 0, y: 0 }; }
	};
	// SVGSVGElement has the methods of svg elements that scripts check for
	// (as the support check of the VisualEditor of Wikipedia), which make
	// geometry objects that are not connected to the rendering.
	const SVGSVGElement = class extends SVGElement {
		createSVGRect() { return { x: 0, y: 0, width: 0, height: 0 }; }
		createSVGPoint() { return { x: 0, y: 0, matrixTransform() { return { x: this.x, y: this.y }; } }; }
		createSVGMatrix() { return new DOMMatrix(); }
		createSVGTransform() { return { type: 1, matrix: new DOMMatrix(), setMatrix() {}, setTranslate() {}, setScale() {}, setRotate() {} }; }
	};
	// submitForm submits the given form, by navigating (as for a GET).
	function submitForm(form, submitter) {
		const method = (form.getAttribute("method") || "get").toLowerCase();
		const action = form.action || location.href;
		const multipart = ((submitter && submitter.getAttribute("formenctype")) || form.getAttribute("enctype") || "").toLowerCase() === "multipart/form-data";
		const fd = new FormData(form);
		if (submitter && submitter.name) fd.append(submitter.name, submitter.value);
		const q = new URLSearchParams();
		for (const [k, v] of fd) q.append(k, typeof v === "string" ? v : v.name || "");
		// the iframe that the form targets by its name, if any (as Google
		// opens its account menu in a frame), in which the page is opened
		const target = (submitter && submitter.getAttribute && submitter.getAttribute("formtarget")) || form.getAttribute("target") || "";
		let frame = null;
		if (target && !/^_(self|top|parent|blank)$/i.test(target)) {
			for (const f of document.getElementsByTagName("iframe")) {
				if (f.getAttribute("name") === target) { frame = f; break; }
			}
		}
		if (frame) {
			if (method === "get") {
				const u = new URL(action);
				u.search = "?" + q.toString();
				D.submit(u.href, "", "", frame[ID], false);
			} else {
				const [body, type] = multipart ? encodeFormData(fd) : [q.toString(), "application/x-www-form-urlencoded"];
				D.submit(action, type, body, frame[ID], true);
			}
			return;
		}
		if (method === "get") {
			const u = new URL(action);
			u.search = "?" + q.toString();
			location.href = u.href;
		} else if (multipart) {
			const [body, type] = encodeFormData(fd);
			D.submit(action, type, body);
		} else {
			D.submit(action, "application/x-www-form-urlencoded", q.toString());
		}
	}

	// ---- document ----

	let focused = null;

	// setFocused sets the element that has the focus, or null for none, and
	// dispatches the focus events of it and of the one that had it.
	function setFocused(el) {
		const prev = focused;
		if (prev === el) return;
		focused = el;
		const fire = (t, type, bubbles, relatedTarget) => {
			const e = new FocusEvent(type, { bubbles, composed: true, relatedTarget });
			e.isTrusted = true;
			t.dispatchEvent(e);
		};
		if (prev && prev.isConnected) { fire(prev, "blur", false, el); fire(prev, "focusout", true, el); }
		if (el && focused === el) { fire(el, "focus", false, prev); fire(el, "focusin", true, prev); }
	}

	// focusedIn returns the element of the given document or shadow root that
	// has the focus, or has it in its shadow tree, or null if there is none.
	function focusedIn(root) {
		for (let n = focused; n && n.isConnected;) {
			const r = n.getRootNode();
			if (r === root) return n;
			n = r instanceof ShadowRoot ? r.host : null;
		}
		return null;
	}

	// editable returns whether the given element is edited as text, by its
	// contenteditable attribute.
	function editable(el) {
		const v = el.getAttribute("contenteditable");
		return v !== null && v !== "false";
	}

	// typeKey does the default action of the given keydown event in the
	// focused editable element: it dispatches the input events of the key,
	// for the editors that change their text by them (as the math fields of
	// MathLive). It does not change the content of the element itself.
	function typeKey(t, ev) {
		if (ev.ctrlKey || ev.metaKey) return;
		let data = null, inputType = "insertText";
		if (ev.key.length > 0 && [...ev.key].length === 1) data = ev.key;
		else if (ev.key === "Enter") inputType = "insertParagraph";
		else if (ev.key === "Backspace") inputType = "deleteContentBackward";
		else if (ev.key === "Delete") inputType = "deleteContentForward";
		else return;
		const fire = e => { e.isTrusted = true; return t.dispatchEvent(e); };
		const opts = { bubbles: true, cancelable: true, composed: true, view: g };
		if ((data !== null || ev.key === "Enter") && !fire(new KeyboardEvent("keypress", Object.assign({ key: ev.key, code: ev.code, keyCode: ev.keyCode }, opts)))) return;
		if (fire(new InputEvent("beforeinput", Object.assign({ data, inputType }, opts)))) {
			fire(new InputEvent("input", Object.assign({ data, inputType }, opts, { cancelable: false })));
		}
	}
	let readyState = "loading";

	class DOMImplementation {
		constructor() { throw new TypeError("Illegal constructor"); }
		createHTMLDocument(title) {
			const d = wrap(D.parseDocument("<!DOCTYPE html><html><head></head><body></body></html>"));
			if (title !== undefined) { const t = d.createElement("title"); t.append(String(title)); d.head.append(t); }
			return d;
		}
		createDocument(ns, name, doctype) {
			needArgs(arguments, 2);
			const d = wrap(D.parseXML("<x/>"));
			d.documentElement.remove();
			const el = name === null || String(name) === "" ? null : d.createElementNS(ns, name);
			if (doctype) d.append(doctype);
			if (el) d.append(el);
			return d;
		}
		createDocumentType(name, publicId, systemId) {
			needArgs(arguments, 3);
			if (/[\0\t\n\f\r >]/.test(name)) checkName(/^$/, String(name));
			return ownedBy(this._doc, wrap(D.createDoctype(String(name), String(publicId), String(systemId))));
		}
		hasFeature() { return true; }
	}
	const implementations = new WeakMap();

	// eventClasses are those of the events that createEvent makes.
	const eventClasses = {
		beforeunloadevent: Event, compositionevent: UIEvent, customevent: CustomEvent, devicemotionevent: Event, deviceorientationevent: Event,
		dragevent: MouseEvent, event: Event, events: Event, focusevent: FocusEvent, hashchangeevent: HashChangeEvent, htmlevents: Event,
		keyboardevent: KeyboardEvent, messageevent: MessageEvent, mouseevent: MouseEvent, mouseevents: MouseEvent, storageevent: Event,
		svgevents: Event, textevent: UIEvent, touchevent: TouchEvent, uievent: UIEvent, uievents: UIEvent,
	};

	class Document extends Node {
		// (a new one is an empty XML document)
		constructor() {
			super();
			if (this[ID] !== undefined) return;
			const id = D.parseXML("<x/>");
			for (const c of D.children(id)) D.remove(c);
			bindNode(this, id);
		}
		get documentElement() { return wrap(D.query(this[ID], "html")); }
		get head() { return wrap(D.query(this[ID], "head")); }
		get body() { return wrap(D.query(this[ID], "body")); }
		set body(v) { const b = this.body; if (b) this.documentElement.replaceChild(v, b); }
		get title() { const t = this.querySelector("title"); return t ? t.textContent.trim().replace(/\s+/g, " ") : ""; }
		set title(v) {
			let t = this.querySelector("title");
			if (!t && this.head) { t = this.createElement("title"); this.head.appendChild(t); }
			if (t) t.textContent = v;
		}
		get doctype() { return wrap(D.children(this[ID]).find(id => D.type(id) === 10) || 0); }
		get URL() { return location.href; }
		get documentURI() { return this.URL; }
		get location() { return this === document ? location : null; }
		set location(v) { location.href = v; }
		get domain() { return location.hostname; }
		get referrer() { return ""; }
		get cookie() { return D.cookie(); }
		set cookie(v) { D.setCookie(String(v)); }
		get readyState() { return readyState; }
		get defaultView() { return this === document ? g : null; }
		get characterSet() { return "UTF-8"; }
		get charset() { return "UTF-8"; }
		get inputEncoding() { return "UTF-8"; }
		get contentType() { return "text/html"; }
		get compatMode() { return "CSS1Compat"; }
		get visibilityState() { return "visible"; }
		get hidden() { return false; }
		get activeElement() { return focusedIn(this) || this.body; }
		get currentScript() { return wrap(D.currentScript()); }
		get scrollingElement() { return this.documentElement; }
		get forms() { return this.querySelectorAll("form"); }
		get images() { return this.querySelectorAll("img"); }
		get links() { return this.querySelectorAll("a[href], area[href]"); }
		get embeds() { return this.querySelectorAll("embed"); }
		get plugins() { return this.embeds; }
		get anchors() { return this.querySelectorAll("a[name]"); }
		get applets() { return list([], HTMLCollection); }
		get scripts() { return this.querySelectorAll("script"); }
		get styleSheets() { return this.querySelectorAll("style").map(st => st.sheet); }
		get adoptedStyleSheets() { return this._adopted || (this._adopted = []); }
		set adoptedStyleSheets(v) { setAdopted(this, v); }
		get fonts() { return { ready: Promise.resolve(), check() { return true; }, load() { return Promise.resolve([]); }, addEventListener() {}, add() {}, forEach() {} }; }
		get implementation() {
			let i = implementations.get(this);
			if (!i) implementations.set(this, i = Object.assign(Object.create(DOMImplementation.prototype), { _doc: this }));
			return i;
		}
		createElement(tag) { return ownedBy(this, wrap(D.create(elementNames.test(tag) ? String(tag) : checkName(elementNames, String(tag))))); }
		createAttribute(name) { return ownedBy(this, new Attr(checkName(attributeNames, String(name)).toLowerCase(), null)); }
		createAttributeNS(ns, name) {
			needArgs(arguments, 2);
			ns = ns === null || ns === undefined || ns === "" ? null : String(ns);
			checkNameNS(ns, String(name), true);
			return ownedBy(this, new Attr(name, null, ns));
		}
		createElementNS(ns, tag) {
			let n = String(tag);
			const [, local] = checkNameNS(ns === null || ns === undefined ? "" : String(ns), n);
			if (ns === "http://www.w3.org/1999/xhtml") return ownedBy(this, wrap(D.create(local)));
			return ownedBy(this, wrap(namespaces[ns] ? D.create(local, namespaces[ns]) : D.create(n, ns ? "xml:" + ns : "xml")));
		}
		createTextNode(s) { needArgs(arguments, 1); return ownedBy(this, wrap(D.createText(String(s)))); }
		createComment(s) { needArgs(arguments, 1); return ownedBy(this, wrap(D.createComment(String(s)))); }
		createCDATASection(s) {
			if (!D.isXML(this[ID])) throw domException("NotSupportedError", "an HTML document has no CDATA sections");
			if (String(s).includes("]]>")) throw domException("InvalidCharacterError", "the data must not have ]]>");
			return ownedBy(this, wrap(D.createText(String(s), true)));
		}
		createProcessingInstruction(target, data) {
			checkName(xmlNames, String(target));
			if (String(data).includes("?>")) throw domException("InvalidCharacterError", "the data must not have ?>");
			return ownedBy(this, wrap(D.createComment(String(data), String(target))));
		}
		createDocumentFragment() { return ownedBy(this, wrap(D.createFragment())); }
		createEvent(type) {
			const cls = eventClasses[String(type).toLowerCase()];
			if (!cls) throw domException("NotSupportedError", "there are no events " + type);
			const e = new cls("");
			e._uninit = true;
			return e;
		}
		createRange() { return new Range(); }
		createTreeWalker(root, what, filter) { return treeWalker(root, what, filter); }
		createNodeIterator(root, what, filter) { const w = treeWalker(root, what, filter); return { nextNode: () => w.nextNode() }; }
		importNode(n, deep) { return n.cloneNode(deep); }
		adoptNode(n) {
			if (!(n instanceof Node)) throw new TypeError("the value is not a node");
			if (n.nodeType === 9) throw domException("NotSupportedError", "a document can not be adopted");
			if (n.parentNode) n.remove();
			ownerDocuments.delete(n);
			return ownedBy(this, n);
		}
		getElementById(id) { return wrap(D.byId(this[ID], String(id))); }
		getElementsByName(n) { return this.querySelectorAll("[name='" + String(n).replace(/'/g, "\\'") + "']"); }
		hasFocus() { return true; }
		write(...s) { D.write(s.join("")); }
		writeln(...s) { D.write(s.join("") + "\n"); }
		open() { return this; }
		close() {}
		execCommand() { return false; }
		queryCommandSupported() { return false; }
		getSelection() { return g.getSelection(); }
		elementFromPoint(x, y) { return wrap(D.elementAt(+x, +y)); }
		elementsFromPoint(x, y) {
			const out = [];
			for (let n = this.elementFromPoint(x, y); n && n.nodeType === 1; n = n.parentNode) out.push(n);
			return out;
		}
		exitFullscreen() { return Promise.resolve(); }
		get fullscreenElement() { return null; }
		// (the prefixed names of Chrome and Safari, and the access of
		// frames to their storage, which they have)
		webkitExitFullscreen() { return Promise.resolve(); }
		get webkitFullscreenElement() { return null; }
		get webkitIsFullScreen() { return false; }
		get prerendering() { return false; }
		hasStorageAccess() { return Promise.resolve(true); }
		requestStorageAccess() { return Promise.resolve(); }
	}
	mixin(Document, parentNodeMethods);
	defineHandlers(Document.prototype);
	class HTMLDocument extends Document {}
	// XMLDocument is a document that DOMParser parsed as XML.
	class XMLDocument extends Document {
		get documentElement() { return this.firstElementChild; }
		get contentType() { return "application/xml"; }
		createElement(tag) { return ownedBy(this, wrap(D.create(checkName(elementNames, String(tag)), "xml"))); }
		createElementNS(ns, tag) {
			ns = ns ? String(ns) : "";
			checkNameNS(ns, String(tag));
			return ownedBy(this, wrap(D.create(String(tag), ns === "http://www.w3.org/1999/xhtml" ? "" : namespaces[ns] || (ns ? "xml:" + ns : "xml"))));
		}
	}
	class DocumentFragment extends Node {
		constructor() { super(); if (this[ID] === undefined) bindNode(this, D.createFragment()); }
		getElementById(id) { return wrap(D.byId(this[ID], String(id))); }
		get innerHTML() { return D.inner(this[ID]); }
		set innerHTML(v) { D.setInner(this[ID], String(v)); }
	}
	mixin(DocumentFragment, parentNodeMethods);

	// ShadowRoot is the shadow root of an element, a fragment whose content
	// is not rendered (only the children of the element are), but which
	// scripts use (as web components render into them).
	// AbstractRange is a range of the DOM between two boundary points: nodes
	// and offsets in them, of characters in character data, and of children
	// in the others.
	class AbstractRange {
		get startContainer() { return this._sc; }
		get startOffset() { return this._so; }
		get endContainer() { return this._ec; }
		get endOffset() { return this._eo; }
		get collapsed() { return this._sc === this._ec && this._so === this._eo; }
	}
	class StaticRange extends AbstractRange {
		constructor(init) {
			super();
			if (!init || [init.startContainer, init.endContainer].some(n => !(n instanceof Node)) || init.startOffset === undefined || init.endOffset === undefined) {
				throw new TypeError("a range needs its containers and offsets");
			}
			if ([init.startContainer, init.endContainer].some(n => n.nodeType === 10 || n.nodeType === 2)) throw domException("InvalidNodeTypeError", "the node can not be in a range");
			setRange(this, init.startContainer, init.startOffset >>> 0, init.endContainer, init.endOffset >>> 0);
		}
	}
	function setRange(r, sc, so, ec, eo) { r._sc = sc; r._so = so; r._ec = ec; r._eo = eo; }

	// comparePoints returns -1, 0 or 1 for the first of the given boundary
	// points, in the same tree, before, at, or after the other.
	function comparePoints(a, ao, b, bo) {
		if (a === b) return ao < bo ? -1 : ao > bo ? 1 : 0;
		const p = a.compareDocumentPosition(b);
		if (p & 2) return -comparePoints(b, bo, a, ao); // (b is before a)
		if (p & 16) { // (b is in a)
			while (b.parentNode !== a) b = b.parentNode;
			return rangeIndex(b) < ao ? 1 : -1;
		}
		return -1;
	}
	const treeRoot = n => { while (n.parentNode) n = n.parentNode; return n; };

	// checkPoint checks that the given offset can be in the given node, and
	// returns it.
	function checkPoint(n, o) {
		if (!(n instanceof Node)) throw new TypeError("the value is not a node");
		if (n.nodeType === 10) throw domException("InvalidNodeTypeError", "a doctype can not be in a range");
		o >>>= 0;
		if (o > rangeLength(n)) throw domException("IndexSizeError", "the offset is after the end of the node");
		return o;
	}
	function parentOf(n) {
		if (!(n instanceof Node)) throw new TypeError("the value is not a node");
		if (!n.parentNode) throw domException("InvalidNodeTypeError", "the node has no parent");
		return n.parentNode;
	}

	// Range is a range that can be changed. (It does not follow the changes
	// that others make to the nodes that it is in.)
	class Range extends AbstractRange {
		constructor() { super(); setRange(this, document, 0, document, 0); }
		get commonAncestorContainer() {
			let a = this._sc;
			while (!a.contains(this._ec)) a = a.parentNode;
			return a;
		}
		setStart(n, o) {
			o = checkPoint(n, o);
			if (treeRoot(n) !== treeRoot(this._ec) || comparePoints(n, o, this._ec, this._eo) > 0) setRange(this, n, o, n, o);
			else setRange(this, n, o, this._ec, this._eo);
		}
		setEnd(n, o) {
			o = checkPoint(n, o);
			if (treeRoot(n) !== treeRoot(this._sc) || comparePoints(n, o, this._sc, this._so) < 0) setRange(this, n, o, n, o);
			else setRange(this, this._sc, this._so, n, o);
		}
		setStartBefore(n) { this.setStart(parentOf(n), rangeIndex(n)); }
		setStartAfter(n) { this.setStart(parentOf(n), rangeIndex(n) + 1); }
		setEndBefore(n) { this.setEnd(parentOf(n), rangeIndex(n)); }
		setEndAfter(n) { this.setEnd(parentOf(n), rangeIndex(n) + 1); }
		selectNode(n) { const p = parentOf(n), i = rangeIndex(n); setRange(this, p, i, p, i + 1); }
		selectNodeContents(n) { checkPoint(n, 0); setRange(this, n, 0, n, rangeLength(n)); }
		collapse(toStart) {
			if (toStart) setRange(this, this._sc, this._so, this._sc, this._so);
			else setRange(this, this._ec, this._eo, this._ec, this._eo);
		}
		cloneRange() { const r = new Range(); setRange(r, this._sc, this._so, this._ec, this._eo); return r; }
		detach() {}
		// _parts returns the parts of a range in two nodes, below their
		// common ancestor: the nodes that are all in the range, and the
		// children of the ancestor with its start and with its end, or null
		// if those are the ancestor itself.
		_parts() {
			const sc = this._sc, ec = this._ec, top = this.commonAncestorContainer;
			const below = n => { if (n === top) return null; while (n.parentNode !== top) n = n.parentNode; return n; };
			const first = below(sc), last = below(ec);
			const from = first ? rangeIndex(first) + 1 : this._so, to = last ? rangeIndex(last) : this._eo;
			return { first, last, whole: Array.from(top.childNodes).slice(from, to) };
		}
		// _contents returns a fragment with the contents of the range, which
		// are removed for "extract", copied for "clone", or only removed
		// for "delete".
		_contents(how) {
			const doc = this._sc.ownerDocument || this._sc;
			const f = how === "delete" ? null : ownedBy(doc, wrap(D.createFragment()));
			if (this.collapsed) return f;
			const sc = this._sc, so = this._so, ec = this._ec, eo = this._eo;
			// (part of the characters of a node)
			const characters = (n, from, to) => {
				if (f) { const c = n.cloneNode(false); c.data = n.data.slice(from, to); f.append(c); }
				if (how !== "clone") n.data = n.data.slice(0, from) + n.data.slice(to);
			};
			if (sc === ec && sc instanceof CharacterData) {
				characters(sc, so, eo);
				if (how !== "clone") setRange(this, sc, so, sc, so);
				return f;
			}
			const { first, last, whole } = this._parts();
			if (f && whole.some(n => n.nodeType === 10)) throw domException("HierarchyRequestError", "a doctype can not be in the contents of a range");
			// the point where the range is after its contents are removed
			let at = [sc, so];
			if (!sc.contains(ec)) {
				let n = sc;
				while (n.parentNode && !n.parentNode.contains(ec)) n = n.parentNode;
				at = [n.parentNode, rangeIndex(n) + 1];
			}
			const partly = (n, a, ao, b, bo) => {
				if (n instanceof CharacterData) { characters(n, ao, n === b ? bo : n.length); return; }
				const r = new Range();
				setRange(r, a, ao, b, bo);
				const sub = r._contents(how);
				if (f) { const c = n.cloneNode(false); c.append(sub); f.append(c); }
			};
			if (first) partly(first, sc, so, first, rangeLength(first));
			for (const n of whole) {
				if (how === "clone") f.append(n.cloneNode(true)); else if (f) f.append(n); else n.remove();
			}
			if (last) {
				if (last instanceof CharacterData) characters(last, 0, eo); else partly(last, last, 0, ec, eo);
			}
			if (how !== "clone") setRange(this, at[0], at[1], at[0], at[1]);
			return f;
		}
		deleteContents() { this._contents("delete"); }
		cloneContents() { return this._contents("clone"); }
		extractContents() { return this._contents("extract"); }
		insertNode(n) {
			if (!(n instanceof Node)) throw new TypeError("the value is not a node");
			let c = this._sc, before;
			if (c.nodeType === 7 || c.nodeType === 8 || c.nodeType === 3 && !c.parentNode || c === n) throw domException("HierarchyRequestError", "the node can not be inserted there");
			const collapsed = this.collapsed;
			if (c instanceof Text) {
				before = c;
				const at = this._so, inText = this._ec === c;
				before = c.splitText(at);
				if (inText) setRange(this, c, at, before, this._eo - at);
				c = c.parentNode;
			} else before = c.childNodes[this._so] || null;
			if (n === before) before = n.nextSibling;
			if (n.parentNode) n.remove();
			const count = n.nodeType === 11 ? n.childNodes.length : 1;
			const at = before ? rangeIndex(before) : rangeLength(c);
			c.insertBefore(n, before);
			if (collapsed) setRange(this, this._sc, this._so, c, at + count);
			else if (this._ec === c && this._eo >= at) this._eo += count;
		}
		surroundContents(n) {
			const partial = n => !(n instanceof Text);
			const { first, last } = this._sc === this._ec ? {} : this._parts();
			if (first && partial(first) || last && partial(last)) throw domException("InvalidStateError", "the range has part of a node that is not a text");
			if (n.nodeType === 9 || n.nodeType === 10 || n.nodeType === 11) throw domException("InvalidNodeTypeError", "the node can not be around others");
			const f = this.extractContents();
			n.replaceChildren();
			this.insertNode(n);
			n.appendChild(f);
			this.selectNode(n);
		}
		toString() {
			const sc = this._sc, ec = this._ec;
			if (sc === ec && sc instanceof Text) return sc.data.slice(this._so, this._eo);
			if (this.collapsed) return "";
			let s = "";
			const add = n => {
				if (n instanceof Text) s += n.data;
				else for (let c = n.firstChild; c; c = c.nextSibling) add(c);
			};
			// (the texts in part of a node, from or to a point in it)
			const part = (n, from, to) => {
				if (n === (from || to)[0] && n instanceof CharacterData) {
					if (n instanceof Text) s += from ? n.data.slice(from[1]) : n.data.slice(0, to[1]);
					return;
				}
				const at = (from || to)[0], o = (from || to)[1], kids = Array.from(n.childNodes);
				const i = n === at ? o : kids.findIndex(k => k.contains(at));
				if (to) { for (let k = 0; k < i; k++) add(kids[k]); if (n !== at) part(kids[i], null, to); return; }
				if (n !== at) part(kids[i], from, null);
				for (let k = n === at ? i : i + 1; k < kids.length; k++) add(kids[k]);
			};
			const { first, last, whole } = this._parts();
			if (first) part(first, [sc, this._so], null);
			whole.forEach(add);
			if (last) part(last, null, [ec, this._eo]);
			return s;
		}
		compareBoundaryPoints(how, r) {
			how = Number(how) & 0xffff;
			if (how > 3) throw domException("NotSupportedError", "there is no comparison " + how);
			if (!(r instanceof Range)) throw new TypeError("the value is not a range");
			if (treeRoot(this._sc) !== treeRoot(r._sc)) throw domException("WrongDocumentError", "the ranges are in different trees");
			const [a, ao] = how === 0 || how === 3 ? [this._sc, this._so] : [this._ec, this._eo];
			const [b, bo] = how === 0 || how === 1 ? [r._sc, r._so] : [r._ec, r._eo];
			return comparePoints(a, ao, b, bo);
		}
		comparePoint(n, o) {
			if (n instanceof Node && treeRoot(n) !== treeRoot(this._sc)) throw domException("WrongDocumentError", "the node is in another tree");
			o = checkPoint(n, o);
			return comparePoints(n, o, this._sc, this._so) < 0 ? -1 : comparePoints(n, o, this._ec, this._eo) > 0 ? 1 : 0;
		}
		isPointInRange(n, o) {
			if (n instanceof Node && treeRoot(n) !== treeRoot(this._sc)) return false;
			return this.comparePoint(n, o) === 0;
		}
		intersectsNode(n) {
			if (!(n instanceof Node)) throw new TypeError("the value is not a node");
			if (treeRoot(n) !== treeRoot(this._sc)) return false;
			const p = n.parentNode;
			if (!p) return true;
			const i = rangeIndex(n);
			return comparePoints(p, i, this._ec, this._eo) < 0 && comparePoints(p, i + 1, this._sc, this._so) > 0;
		}
		getBoundingClientRect() { return new DOMRect(); }
		getClientRects() { return []; }
		createContextualFragment(html) { needArgs(arguments, 1); return wrap(D.parse(String(html), 0)); }
	}
	constants(Range, { START_TO_START: 0, START_TO_END: 1, END_TO_END: 2, END_TO_START: 3 });
	// rangeIndex returns the index of the given node in its parent.
	function rangeIndex(n) { return n.parentNode ? Array.prototype.indexOf.call(n.parentNode.childNodes, n) : 0; }
	// rangeLength returns the length of a node as a boundary point: its
	// characters for character data, else its children.
	function rangeLength(n) { const t = n.nodeType; return t === 3 || t === 4 || t === 8 ? n.data.length : n.childNodes.length; }

	class ShadowRoot extends DocumentFragment {
		get host() { return wrap(shadowHosts.get(this[ID])); }
		get mode() { const s = shadows.get(this.host); return s ? s.mode : "open"; }
		get activeElement() { return focusedIn(this); }
		get adoptedStyleSheets() { return this._adopted || (this._adopted = []); }
		set adoptedStyleSheets(v) { setAdopted(this, v); }
	}

	// treeWalker returns a TreeWalker, which walks the live tree from its
	// currentNode, as in the DOM spec: Lit sets the currentNode to the
	// content of a template (outside of the root, the document) and walks
	// it while it changes it (with the nodes of the root listed when it
	// was made, Lit walked the document, and its templates kept the
	// markers of their bindings: the menus of MDN were all open).
	function treeWalker(root, what, filter) {
		what = what === undefined ? 0xFFFFFFFF : what;
		const ACCEPT = 1, REJECT = 2;
		const check = n => { // 1 accept, 2 reject (with its descendants), 3 skip
			if (!(what & (1 << (n.nodeType - 1)))) return 3;
			if (!filter) return ACCEPT;
			const f = typeof filter === "function" ? filter : filter.acceptNode;
			return f.call(filter, n);
		};
		return {
			root, currentNode: root, whatToShow: what, filter: filter || null,
			nextNode() {
				let n = this.currentNode, r = ACCEPT;
				for (;;) {
					while (r !== REJECT && n.firstChild) {
						n = n.firstChild;
						if ((r = check(n)) === ACCEPT) return (this.currentNode = n);
					}
					let s = null;
					for (let t = n; t && t !== root; t = t.parentNode) {
						if (t.nextSibling) { s = t.nextSibling; break; }
					}
					if (!s) return null;
					n = s;
					if ((r = check(n)) === ACCEPT) return (this.currentNode = n);
				}
			},
			previousNode() {
				let n = this.currentNode;
				while (n !== root) {
					let s = n.previousSibling;
					while (s) {
						n = s;
						let r = check(n);
						while (r !== REJECT && n.lastChild) { n = n.lastChild; r = check(n); }
						if (r === ACCEPT) return (this.currentNode = n);
						s = n.previousSibling;
					}
					if (!n.parentNode || n === root) return null;
					n = n.parentNode;
					if (check(n) === ACCEPT) return (this.currentNode = n);
				}
				return null;
			},
			parentNode() {
				for (let n = this.currentNode; n && n !== root;) {
					n = n.parentNode;
					if (n && check(n) === ACCEPT) return (this.currentNode = n);
				}
				return null;
			},
			firstChild() {
				for (let c = this.currentNode.firstChild; c; c = c.nextSibling) if (check(c) === ACCEPT) return (this.currentNode = c);
				return null;
			},
			lastChild() {
				for (let c = this.currentNode.lastChild; c; c = c.previousSibling) if (check(c) === ACCEPT) return (this.currentNode = c);
				return null;
			},
			nextSibling() {
				for (let s = this.currentNode.nextSibling; s; s = s.nextSibling) if (check(s) === ACCEPT) return (this.currentNode = s);
				return null;
			},
			previousSibling() {
				for (let s = this.currentNode.previousSibling; s; s = s.previousSibling) if (check(s) === ACCEPT) return (this.currentNode = s);
				return null;
			},
		};
	}

	class DOMRect {
		constructor(x, y, w, h) { this.x = x || 0; this.y = y || 0; this.width = w || 0; this.height = h || 0; }
		get left() { return this.x; }
		get top() { return this.y; }
		get right() { return this.x + this.width; }
		get bottom() { return this.y + this.height; }
		toJSON() { return { x: this.x, y: this.y, width: this.width, height: this.height, left: this.left, top: this.top, right: this.right, bottom: this.bottom }; }
	}

	// ---- the window ----

	const document = wrap(D.doc());

	function urlParts(cls, getHref, setHref) {
		const parts = ["href", "protocol", "username", "password", "host", "hostname", "port", "pathname", "search", "hash", "origin"];
		parts.forEach((p, i) => {
			if (p === "href") return;
			Object.defineProperty(cls.prototype, p, {
				get() { const u = D.parseURL(getHref.call(this)); return u ? u[i] : p === "protocol" ? ":" : ""; },
				set: p === "origin" ? undefined : function (v) {
					const u = D.setURL(getHref.call(this), p, usv(v));
					if (u) setHref.call(this, u[0]);
				},
				configurable: true,
			});
		});
	}

	class Location {
		get href() { return D.pageURL(); }
		set href(v) { navigate(String(v), false); }
		assign(v) { navigate(String(v), false); }
		replace(v) { navigate(String(v), true); }
		reload() { D.navigate(D.pageURL(), true); }
		toString() { return this.href; }
		get ancestorOrigins() { return []; }
	}
	urlParts(Location, function () { return this.href; }, function (v) { this.href = v; });

	function navigate(u, replace) {
		if (/^\s*javascript:/i.test(u)) {
			try { (0, eval)(decodeURIComponent(u.slice(u.indexOf(":") + 1))); } catch (e) { reportError(e); }
			return;
		}
		const cur = D.parseURL(D.pageURL());
		const to = D.parseURL(u, D.baseURL());
		if (!to) return;
		if (cur && to[0].split("#")[0] === cur[0].split("#")[0] && to[9] !== cur[9]) {
			// only the fragment changes: the page is not opened again
			D.pushState(to[0], replace);
			g.dispatchEvent(new HashChangeEvent("hashchange", { oldURL: cur[0], newURL: to[0] }));
			return;
		}
		D.navigate(to[0], replace);
	}
	const location = new Location();

	// History has its properties on its prototype, as in browsers, which
	// polyfills (as of the Navigation API, on Reddit) patch.
	let historyState = null;
	class History {
		constructor() { this.scrollRestoration = "auto"; }
		get length() { return 1; }
		get state() { return historyState; }
		pushState(state, title, url) { historyState = state; if (url !== undefined && url !== null) D.pushState(String(url), false); }
		replaceState(state, title, url) { historyState = state; if (url !== undefined && url !== null) D.pushState(String(url), true); }
		back() {}
		forward() {}
		go() {}
	}
	const history = new History();

	// Navigation is a minimal Navigation API (window.navigation), so that
	// sites do not load polyfills of it (Reddit's recurses through history
	// until a RangeError, which goja cannot catch). It never fires navigate
	// events: links and navigate() open pages as location does.
	let navEntry = null;
	class NavigationHistoryEntry extends EventTarget {
		constructor(state) { super(); this.key = this.id = String(++callbackID); this._state = state; }
		get url() { return location.href; }
		get index() { return 0; }
		get sameDocument() { return true; }
		getState() { return this._state; }
	}
	class Navigation extends EventTarget {
		get currentEntry() { if (!navEntry) navEntry = new NavigationHistoryEntry(undefined); return navEntry; }
		entries() { return [this.currentEntry]; }
		get transition() { return null; }
		get activation() { return null; }
		get canGoBack() { return false; }
		get canGoForward() { return false; }
		navigate(url, opts) {
			navigate(String(url), !!opts && opts.history === "replace");
			const entry = this.currentEntry;
			return { committed: Promise.resolve(entry), finished: Promise.resolve(entry) };
		}
		reload() { return this.navigate(location.href, { history: "replace" }); }
		updateCurrentEntry(opts) { navEntry = new NavigationHistoryEntry(opts ? opts.state : undefined); }
		traverseTo() { const p = Promise.reject(domException("InvalidStateError", "no such entry")); p.catch(() => {}); return { committed: p, finished: p }; }
		back() { return this.traverseTo(); }
		forward() { return this.traverseTo(); }
	}
	const navigation = new Navigation();

	const navigator = {
		// the user agent is that of the requests of the page (sites check
		// that they match), as are the languages (Accept-Language)
		userAgent: D.userAgent, appVersion: D.userAgent.replace(/^Mozilla\//, ""),
		appName: "Netscape", appCodeName: "Mozilla", product: "Gecko", vendor: "Cogent Core",
		platform: D.platform, language: D.languages[0], languages: D.languages, onLine: true, cookieEnabled: true,
		hardwareConcurrency: 4, deviceMemory: 8, maxTouchPoints: 0, doNotTrack: null, webdriver: false, pdfViewerEnabled: false,
		plugins: [], mimeTypes: [],
		sendBeacon() { return true; },
		javaEnabled() { return false; },
		clipboard: { writeText() { return Promise.resolve(); }, readText() { return Promise.resolve(""); } },
		permissions: { query() { return Promise.resolve({ state: "denied", addEventListener() {} }); } },
		storage: { estimate() { return Promise.resolve({ quota: 0, usage: 0 }); }, persist() { return Promise.resolve(false); } },
		userActivation: { hasBeenActive: false, isActive: false },
		// the locks of the page (Web Locks), which it alone takes here: a
		// request gets its lock at once
		locks: {
			request(name, opts, cb) {
				if (typeof opts === "function") cb = opts;
				return Promise.resolve().then(() => cb({ name: String(name), mode: (opts && opts.mode) || "exclusive" }));
			},
			query() { return Promise.resolve({ held: [], pending: [] }); },
		},
		// no cameras or microphones (Google account security pages list
		// them), and no credentials of the browser (passkeys or saved
		// passwords): sites fall back to their other ways
		mediaDevices: Object.assign(new EventTarget(), {
			enumerateDevices() { return Promise.resolve([]); },
			getSupportedConstraints() { return {}; },
			getUserMedia() { return Promise.reject(domException("NotAllowedError", "Permission denied")); },
			getDisplayMedia() { return Promise.reject(domException("NotAllowedError", "Permission denied")); },
			ondevicechange: null,
		}),
		credentials: {
			get() { return Promise.reject(domException("NotAllowedError", "The operation is not allowed")); },
			create() { return Promise.reject(domException("NotAllowedError", "The operation is not allowed")); },
			store(c) { return Promise.resolve(c); },
			preventSilentAccess() { return Promise.resolve(); },
		},
	};

	// storageKinds are the kinds (local or session) of the Storage objects,
	// not in properties of them: the keys of their proxies are only their
	// items, and a proxy cannot hide a non-configurable property of its
	// target (Object.keys(localStorage) threw on GitHub).
	const storageKinds = new WeakMap();
	class Storage {
		constructor(kind) { storageKinds.set(this, kind); }
		getItem(k) { return D.storage("get", storageKinds.get(this), String(k)); }
		setItem(k, v) { D.storage("set", storageKinds.get(this), String(k), String(v)); }
		removeItem(k) { D.storage("remove", storageKinds.get(this), String(k)); }
		clear() { D.storage("clear", storageKinds.get(this)); }
		key(i) { const ks = D.storage("keys", storageKinds.get(this)); return i < ks.length ? ks[i] : null; }
		get length() { return D.storage("keys", storageKinds.get(this)).length; }
	}
	function storageProxy(kind) {
		return new Proxy(new Storage(kind), {
			get(t, p) { if (typeof p !== "string" || p in t) { const v = Reflect.get(t, p, t); return typeof v === "function" ? v.bind(t) : v; } const v = t.getItem(p); return v === null ? undefined : v; },
			set(t, p, v) { if (typeof p !== "string" || p in t) return Reflect.set(t, p, v, t); t.setItem(p, v); return true; },
			deleteProperty(t, p) { t.removeItem(p); return true; },
			has(t, p) { return p in t || t.getItem(p) !== null; },
			ownKeys(t) { return D.storage("keys", storageKinds.get(t)); },
			getOwnPropertyDescriptor(t, p) { const v = t.getItem(p); return v === null ? undefined : { value: v, enumerable: true, configurable: true, writable: true }; },
		});
	}

	class MediaQueryListEvent extends Event {
		constructor(type, init) { super(type, init); this.media = init && init.media || ""; this.matches = !!(init && init.matches); }
	}
	// mediaWatched has whether each media query list that has had a listener
	// for its changes matched when it was last checked (see mediaChanged).
	const mediaWatched = new Map();
	class MediaQueryList extends EventTarget {
		constructor(q) { super(); this.media = String(q); }
		get matches() { return D.mediaMatches(this.media); }
		addEventListener(type, f, opts) {
			super.addEventListener(type, f, opts);
			if (type === "change" && f && !mediaWatched.has(this)) mediaWatched.set(this, this.matches);
		}
		addListener(f) { this.addEventListener("change", f); }
		removeListener(f) { this.removeEventListener("change", f); }
	}
	defineHandlers(MediaQueryList.prototype);
	{
		const h = Object.getOwnPropertyDescriptor(MediaQueryList.prototype, "onchange");
		Object.defineProperty(MediaQueryList.prototype, "onchange", {
			configurable: true, get: h.get,
			set(f) { h.set.call(this, f); if (f && !mediaWatched.has(this)) mediaWatched.set(this, this.matches); },
		});
	}
	// mediaChanged fires the change events of the media query lists that
	// match, or not, other than before, as when the viewport has another
	// size (as the table of contents of the specifications of the W3C,
	// which is beside the text only in a wide window).
	function mediaChanged() {
		for (const [m, was] of [...mediaWatched]) {
			const matches = m.matches;
			if (matches === was) continue;
			mediaWatched.set(m, matches);
			m.dispatchEvent(new MediaQueryListEvent("change", { media: m.media, matches }));
		}
	}

	// getComputedStyle returns an approximation of the computed style:
	// the inline style, or the value of the style sheets of the page (as
	// last read), with the display of an element that has no box.
	const inlineTags = "span, a, b, i, em, strong, code, img, label, small, sup, sub, abbr, q, cite, time, mark, u, s, kbd, var, dfn, bdi, bdo, data, br, wbr";
	function getComputedStyle(el) {
		const inline = el && el.style ? el.style : null;
		const get = p => {
			p = camelToKebab(String(p));
			const v = inline ? inline.getPropertyValue(p) : "";
			if (v) return v.replace(/\s*!important$/, "");
			const cv = el && el[ID] ? D.computed(el[ID], p) : "";
			if (cv && p !== "display") return cv;
			const box = el ? D.rect(el[ID]) : null;
			if (cv && box) return cv; // display
			switch (p) {
				case "display": {
					// an element with no box of its own is not displayed only
					// if it or an element that it is in is not: the inline
					// elements in a text (as a link in a paragraph) are in the
					// widget of the text, and are inline
					if (cv === "none") return "none";
					const byTag = el.matches(inlineTags) ? "inline" : "block";
					if (box) return byTag;
					// the html element has no box of its own (nor can the
					// body), and is displayed unless it is styled not to be,
					// as the elements in it (scripts check whether they are
					// shown up to it, and it was none)
					const root = document.documentElement;
					if (el === root) return cv || "block";
					for (let a = el.parentElement; a && a[ID] != null; a = a.parentElement) {
						if (D.computed(a[ID], "display") === "none") return "none";
						if (D.rect(a[ID]) || a === root) return cv || byTag;
					}
					return "none";
				}
				case "visibility": return "visible";
				case "position": return "static";
				case "opacity": return "1";
				case "width": return box ? box[2] + "px" : "auto";
				case "height": return box ? box[3] + "px" : "auto";
				case "direction": return "ltr";
				case "font-size": return "16px";
				case "line-height": return "normal";
				case "overflow": case "overflow-x": case "overflow-y": return "visible";
				case "transform": return "none";
				case "z-index": return "auto";
				case "box-sizing": return "content-box";
			}
			if (/^(margin|padding)(-|$)|border-.*width/.test(p)) return "0px";
			return "";
		};
		return new Proxy({ getPropertyValue: get, getPropertyPriority: () => "", item: () => "", length: 0, cssText: "" }, {
			get(t, p) { if (typeof p !== "string") return undefined; if (p in t) return t[p]; return get(p); },
			has(t, p) { return p in t || isStyleProperty(p); },
		});
	}

	// ---- timers ----

	const timers = new Map(); // id -> [fn, args, repeat]
	function setTimer(fn, ms, args, repeat) {
		if (typeof fn !== "function") { const src = String(fn); fn = () => (0, eval)(src); }
		const id = D.setTimer(Number(ms) || 0, repeat);
		timers.set(id, [fn, args, repeat]);
		return id;
	}
	function clearTimer(id) { if (timers.delete(id)) D.clearTimer(id); }
	D.fireTimer = function (id) {
		const t = timers.get(id);
		if (!t) return;
		if (!t[2]) timers.delete(id);
		try { t[0].apply(g, t[1]); } catch (e) { reportError(e); }
	};

	// ---- callbacks of Go (network) ----

	const callbacks = new Map();
	let callbackID = 0;
	function newCallback(f) { const id = ++callbackID; callbacks.set(id, f); return id; }
	D.callback = function (id, ...args) {
		const f = callbacks.get(id);
		if (!f) return;
		callbacks.delete(id);
		try { f(...args); } catch (e) { reportError(e); }
	};

	// __dynamicImport is what the dynamic imports of scripts (import(...))
	// are rewritten as: it gets and runs the module, bundled.
	function dynamicImport(base, spec) {
		return new Promise((resolve, reject) => {
			D.importModule(newCallback((u, err) => {
				if (err) reject(new TypeError("Failed to import " + spec + ": " + err));
				else {
					try { resolve(importModule(u)); } catch (e) { reject(e); }
				}
			}), String(spec), base);
		});
	}

	// The registry of modules (see modules.go): each is evaluated when it
	// is first required, once.
	const modules = new Map(); // url -> { deps, factory, isAsync, module, error, promise }
	function defineModule(url, deps, factory, isAsync) {
		if (!modules.has(url)) modules.set(url, { deps, factory, isAsync, module: null, error: null, promise: null });
	}
	function requireModule(url) {
		const m = modules.get(url);
		if (!m) throw new TypeError("the module is not loaded: " + url);
		if (m.error) throw m.error;
		if (m.module) return m.module.exports; // done, or being evaluated (a cycle)
		m.module = { exports: {} };
		const req = spec => {
			const u = m.deps[spec];
			if (u === undefined) throw new TypeError("Failed to resolve module specifier \"" + spec + "\" from " + url);
			return requireModule(u);
		};
		// a module with a top-level await calls this with its code (see
		// asyncModule), which is done when the promise is
		let values = null, names = []; // the functions of its exports, by name, once it runs
		const define = () => {
			const x = m.module.exports;
			if (!x.__esModule) Object.defineProperty(x, "__esModule", { value: true });
			for (const k of names) if (!Object.hasOwn(x, k)) Object.defineProperty(x, k, {
				get() {
					if (!values) throw new ReferenceError("Cannot access '" + k + "' before initialization");
					return values[k]();
				}, enumerable: true, configurable: true,
			});
		};
		const runAsync = f => {
			define(); // (a module with an export * has another object by now)
			m.promise = f(getters => { values = getters; }).then(() => { m.promise = null; }, e => { m.promise = null; m.error = e; throw e; });
			m.promise.catch(() => {}); // (it is reported by what imports it)
		};
		runAsync.names = n => { names = n; define(); };
		try {
			m.factory.call(undefined, m.module.exports, req, m.module, runAsync);
		} catch (e) {
			m.error = e;
			throw e;
		}
		return m.module.exports;
	}
	// importModule evaluates the module and those that it imports, and
	// returns its exports, or a promise of them if any of these has a
	// top-level await, which what imports it waits for.
	function importModule(url) {
		const order = [], seen = new Set();
		let wait = false;
		const visit = u => {
			const m = modules.get(u);
			if (!m || seen.has(u) || (m.module && !m.promise)) return;
			seen.add(u);
			for (const spec of Object.keys(m.deps)) visit(m.deps[spec]);
			if (m.isAsync) wait = true;
			order.push(u);
		};
		visit(url);
		if (!wait) return requireModule(url);
		return (async () => {
			for (const u of order) {
				requireModule(u);
				const m = modules.get(u);
				if (m.promise) await m.promise;
			}
			return requireModule(url);
		})();
	}

	// ---- URL ----

	// formDecode decodes a name or value of a query (bytes that are not
	// UTF-8 as the replacement character).
	const usv = s => String(s).toWellFormed();
	const formDecode = s => {
		s = s.replaceAll("+", " ");
		if (!s.includes("%")) return s.isWellFormed() ? s : s.toWellFormed();
		try { return decodeURIComponent(s); } catch (e) { return D.percentDecode(s); }
	};
	const formEncode = s => encodeURIComponent(s).replace(/%20/g, "+").replace(/[!'()~]/g, c => "%" + c.charCodeAt(0).toString(16).toUpperCase());
	class URLSearchParams {
		constructor(init) {
			this._list = [];
			if (init === undefined) return;
			if (init !== null && (typeof init === "object" || typeof init === "function")) {
				const it = init[Symbol.iterator];
				if (it !== undefined && it !== null) {
					if (typeof it !== "function") throw new TypeError("the parameters are not iterable");
					for (const p of init) {
						const kv = p !== null && typeof p === "object" ? Array.from(p) : [];
						if (kv.length !== 2) throw new TypeError("each parameter must be a name and a value");
						this._list.push([usv(kv[0]), usv(kv[1])]);
					}
				} else {
					const m = new Map();
					for (const k of Reflect.ownKeys(init)) {
						const d = Reflect.getOwnPropertyDescriptor(init, k);
						if (d && d.enumerable) m.set(usv(k), usv(init[k]));
					}
					this._list = Array.from(m);
				}
				return;
			}
			this._parse(String(init));
		}
		_parse(s) {
			this._list = [];
			if (s.charAt(0) === "?") s = s.slice(1);
			for (const part of s.split("&")) {
				if (!part) continue;
				const i = part.indexOf("=");
				this._list.push(i < 0 ? [formDecode(part), ""] : [formDecode(part.slice(0, i)), formDecode(part.slice(i + 1))]);
			}
		}
		_update() { if (this._url) this._url._parts = D.setURL(this._url.href, "search", this.toString()); }
		append(k, v) { needArgs(arguments, 2); this._list.push([usv(k), usv(v)]); this._update(); }
		delete(k, v) {
			needArgs(arguments, 1);
			k = usv(k);
			if (v !== undefined) v = usv(v);
			this._list = this._list.filter(x => x[0] !== k || v !== undefined && x[1] !== v);
			this._update();
		}
		get(k) { needArgs(arguments, 1); k = usv(k); const x = this._list.find(x => x[0] === k); return x ? x[1] : null; }
		getAll(k) { needArgs(arguments, 1); k = usv(k); return this._list.filter(x => x[0] === k).map(x => x[1]); }
		has(k, v) { needArgs(arguments, 1); k = usv(k); if (v !== undefined) v = usv(v); return this._list.some(x => x[0] === k && (v === undefined || x[1] === v)); }
		set(k, v) {
			needArgs(arguments, 2);
			k = usv(k); v = usv(v);
			const i = this._list.findIndex(x => x[0] === k);
			if (i < 0) this._list.push([k, v]);
			else { this._list[i][1] = v; this._list = this._list.filter((x, j) => j <= i || x[0] !== k); }
			this._update();
		}
		sort() { this._list.sort((a, b) => a[0] < b[0] ? -1 : a[0] > b[0] ? 1 : 0); this._update(); }
		forEach(f, t) {
			if (typeof f !== "function") throw new TypeError("the callback is not a function");
			for (const [k, v] of this) f.call(t, v, k, this);
		}
		// (the iterators see the changes made as they are used)
		keys() { return paramsIterator(this, x => x[0]); }
		values() { return paramsIterator(this, x => x[1]); }
		entries() { return paramsIterator(this, x => [x[0], x[1]]); }
		[Symbol.iterator]() { return this.entries(); }
		get size() { return this._list.length; }
		toString() { return this._list.map(x => formEncode(x[0]) + "=" + formEncode(x[1])).join("&"); }
	}
	function* paramsIterator(p, f) { for (let i = 0; i < p._list.length; i++) yield f(p._list[i]); }

	const urlFields = ["href", "protocol", "username", "password", "host", "hostname", "port", "pathname", "search", "hash", "origin"];
	class URL {
		constructor(u, base) {
			const p = D.parseURL(String(u), base === undefined ? undefined : String(base));
			if (!p) throw new TypeError("Invalid URL: " + u);
			this._parts = p;
			this._search = null;
		}
		static canParse(u, base) { return !!D.parseURL(String(u), base === undefined ? undefined : String(base)); }
		static createObjectURL(b) {
			if (b instanceof MediaSource) return b._url;
			return b instanceof Blob ? D.createObjectURL(b._data, b.type) : "blob:" + D.pageURL() + "#" + (++callbackID);
		}
		// (the URL of a MediaSource stays usable by the player of the page,
		// as players revoke it once the source is open)
		static revokeObjectURL(u) { if (!mediaSourcesByURL.has(String(u))) D.revokeObjectURL(String(u)); }
		static parse(u, base) { return URL.canParse(u, base) ? new URL(u, base) : null; }
		_set(field, v) {
			if (field === "origin") return;
			if (field === "href") {
				const n = D.parseURL(v);
				if (!n) throw new TypeError("Invalid URL: " + v);
				this._parts = n;
			} else this._parts = D.setURL(this._parts[0], field, v);
			if (this._search && (field === "href" || field === "search")) this._search._parse(this.search);
		}
		get searchParams() {
			if (!this._search) {
				this._search = new URLSearchParams();
				this._search._url = this;
				this._search._parse(this.search);
			}
			return this._search;
		}
		toString() { return this.href; }
		toJSON() { return this.href; }
	}
	urlFields.forEach((f, i) => {
		Object.defineProperty(URL.prototype, f, {
			get() { return this._parts[i]; },
			set: f === "origin" ? undefined : function (v) { this._set(f, usv(v)); },
			configurable: true, enumerable: true,
		});
	});

	// ---- streams ----

	// The streams of browsers (ReadableStream, WritableStream and
	// TransformStream), as in the Streams Standard, except that streams of
	// bytes (type: "bytes") are read as others, without the readers of
	// getReader({ mode: "byob" }), and that streams are not transferred to
	// workers.

	// settle calls f with the value of the promise (or value) p, or r with
	// its error, and returns the promise of the result. It uses await, and
	// not the then of promises, which pages can replace.
	async function settle(p, f, r) {
		let v;
		try { v = await p; } catch (e) { if (r) return r(e); throw e; }
		return f ? f(v) : v;
	}
	const ignore = () => {};

	// deferred is a promise with the functions that settle it. Its error is
	// not reported if nothing handles it.
	function deferred() {
		const d = { settled: false };
		d.promise = new Promise((resolve, reject) => {
			d.resolve = v => { d.settled = true; resolve(v); };
			d.reject = e => { d.settled = true; reject(e); };
		});
		settle(d.promise, ignore, ignore);
		return d;
	}
	function resolvedWith(v) { const d = deferred(); d.resolve(v); return d; }
	function rejectedWith(e) { const d = deferred(); d.reject(e); return d; }
	// rejectAnew rejects the given deferred, or returns a rejected one if it
	// is settled.
	function rejectAnew(d, e) { if (d.settled) return rejectedWith(e); d.reject(e); return d; }

	// attempt returns the promise of the result of a method of the object
	// that a stream is made of (as pull), if it has it.
	async function attempt(obj, f, ...args) { return f === undefined ? undefined : f.apply(obj, args); }
	function methodOf(obj, name) {
		const f = obj[name];
		if (f !== undefined && typeof f !== "function") throw new TypeError(name + " is not a function");
		return f;
	}

	class CountQueuingStrategy {
		constructor(init) { this.highWaterMark = Number(init.highWaterMark); }
		get size() { return countSize; }
	}
	class ByteLengthQueuingStrategy {
		constructor(init) { this.highWaterMark = Number(init.highWaterMark); }
		get size() { return byteSize; }
	}
	const countSize = () => 1, byteSize = chunk => chunk.byteLength;

	// queueOf returns the queue of chunks of a stream, of the given strategy
	// (its highWaterMark, and the size of a chunk).
	function queueOf(strategy, highWaterMark) {
		strategy = strategy || {};
		const size = methodOf(strategy, "size") || countSize;
		const mark = strategy.highWaterMark === undefined ? highWaterMark : Number(strategy.highWaterMark);
		if (!(mark >= 0)) throw new RangeError("the highWaterMark is not valid");
		return {
			mark, size, list: [], total: 0,
			get room() { return this.mark - this.total; },
			add(chunk, n, more) {
				n = Number(n);
				if (!(n >= 0) || n === Infinity) throw new RangeError("the size of the chunk is not valid");
				this.list.push(Object.assign({ chunk, n }, more));
				this.total += n;
			},
			shift() { const x = this.list.shift(); this.total = this.list.length ? this.total - x.n : 0; return x; },
			clear() { this.list = []; this.total = 0; },
		};
	}

	// noMake is given to the constructors of the controllers, which scripts
	// can not make.
	const noMake = Symbol("make");
	function checkMake(k) { if (k !== noMake) throw new TypeError("Illegal constructor"); }

	class ReadableStreamDefaultController {
		constructor(k, stream, queue) {
			checkMake(k);
			this._stream = stream;
			this._queue = queue;
			this._started = this._pulling = this._pullAgain = this._closing = false;
		}
		get desiredSize() {
			const s = this._stream._state;
			return s === "errored" ? null : s === "closed" ? 0 : this._queue.room;
		}
		get byobRequest() { return null; }
		_open() { return !this._closing && this._stream._state === "readable"; }
		enqueue(chunk) {
			if (!this._open()) throw new TypeError("the stream is closed");
			const reads = this._stream._reads();
			if (reads.length) reads.shift().resolve({ value: chunk, done: false });
			else {
				const size = this._queue.size;
				try { this._queue.add(chunk, size(chunk)); } catch (e) { this.error(e); throw e; }
			}
			this._pullIfNeeded();
		}
		close() {
			if (!this._open()) throw new TypeError("the stream is closed");
			this._closing = true;
			if (!this._queue.list.length) this._stream._close();
		}
		error(e) {
			if (this._stream._state !== "readable") return;
			this._queue.clear();
			this._stream._error(e);
		}
		_shouldPull() { return this._open() && this._started && (this._stream._reads().length > 0 || this._queue.room > 0); }
		_pullIfNeeded() {
			if (!this._shouldPull()) return;
			if (this._pulling) { this._pullAgain = true; return; }
			this._pulling = true;
			settle(this._pull(this), () => {
				this._pulling = false;
				if (this._pullAgain) { this._pullAgain = false; this._pullIfNeeded(); }
			}, e => this.error(e));
		}
	}

	class ReadableStream {
		constructor(source, strategy) {
			if (source === undefined) source = {};
			if (source === null || typeof source !== "object" && typeof source !== "function") throw new TypeError("the source of the stream is not an object");
			const type = source.type;
			if (type !== undefined && String(type) !== "bytes") throw new TypeError("the type of the stream is not valid");
			this._state = "readable";
			this._reader = null;
			this._disturbed = false; // (whether it has been read or canceled)
			const c = this._controller = new ReadableStreamDefaultController(noMake, this, queueOf(strategy, type === undefined ? 1 : 0));
			const start = methodOf(source, "start"), pull = methodOf(source, "pull"), cancel = methodOf(source, "cancel");
			c._pull = () => attempt(source, pull, c);
			c._cancel = reason => attempt(source, cancel, reason);
			const started = start === undefined ? undefined : start.call(source, c);
			settle(started, () => { c._started = true; c._pullIfNeeded(); }, e => c.error(e));
		}
		static from(items) {
			const f = items[Symbol.asyncIterator] || items[Symbol.iterator];
			if (typeof f !== "function") throw new TypeError("the value is not iterable");
			const it = f.call(items);
			return new ReadableStream({
				async pull(c) { const r = await it.next(); if (r.done) c.close(); else c.enqueue(await r.value); },
				async cancel(reason) { if (it.return) await it.return(reason); },
			}, { highWaterMark: 0 });
		}
		get locked() { return this._reader !== null; }
		getReader(opts) {
			if (opts && opts.mode !== undefined) throw new TypeError("getReader: the mode is not supported");
			return new ReadableStreamDefaultReader(this);
		}
		cancel(reason) {
			if (this.locked) return rejectedWith(new TypeError("the stream is locked")).promise;
			return this._cancel(reason);
		}
		_reads() { return this._reader ? this._reader._reads : []; }
		_close() {
			this._state = "closed";
			const r = this._reader;
			if (!r) return;
			for (const d of r._reads.splice(0)) d.resolve({ value: undefined, done: true });
			r._closed.resolve();
		}
		_error(e) {
			this._state = "errored";
			this._err = e;
			const r = this._reader;
			if (!r) return;
			for (const d of r._reads.splice(0)) d.reject(e);
			r._closed.reject(e);
		}
		_cancel(reason) {
			this._disturbed = true;
			if (this._state === "closed") return resolvedWith().promise;
			if (this._state === "errored") return rejectedWith(this._err).promise;
			this._close();
			this._controller._queue.clear();
			return settle(this._controller._cancel(reason), ignore);
		}
		_read() {
			this._disturbed = true;
			if (this._state === "closed") return resolvedWith({ value: undefined, done: true });
			if (this._state === "errored") return rejectedWith(this._err);
			const c = this._controller;
			let d;
			if (c._queue.list.length) {
				d = resolvedWith({ value: c._queue.shift().chunk, done: false });
				if (c._closing && !c._queue.list.length) { this._close(); return d; }
			} else {
				d = deferred();
				this._reader._reads.push(d);
			}
			c._pullIfNeeded();
			return d;
		}
		// tee returns two streams of the chunks of this one, which is
		// canceled when both of them are.
		tee() {
			const reader = this.getReader(), streams = [], canceled = [false, false], reasons = [];
			const done = deferred();
			let reading = false, again = false;
			const each = f => streams.forEach((s, i) => { if (!canceled[i] && s._state === "readable") f(s._controller); });
			const pull = () => {
				if (reading) { again = true; return; }
				reading = true;
				settle(reader.read(), r => {
					reading = false;
					if (r.done) { each(c => { if (c._open()) c.close(); }); done.resolve(); return; }
					each(c => { try { c.enqueue(r.value); } catch (e) { reader.cancel(e); } });
					if (again) { again = false; pull(); }
				}, ignore); // (its error is that of closed)
			};
			for (const i of [0, 1]) {
				streams.push(new ReadableStream({
					pull,
					cancel(reason) {
						canceled[i] = true;
						reasons[i] = reason;
						if (canceled[1 - i]) settle(reader.cancel(reasons), done.resolve, done.reject);
						return done.promise;
					},
				}));
			}
			settle(reader.closed, ignore, e => { each(c => c.error(e)); done.resolve(); });
			return streams;
		}
		pipeThrough(transform, opts) {
			if (this.locked) throw new TypeError("the stream is locked");
			if (transform.writable.locked) throw new TypeError("the writable stream is locked");
			settle(this.pipeTo(transform.writable, opts), ignore, ignore);
			return transform.readable;
		}
		pipeTo(dest, opts) {
			opts = opts || {};
			if (!(dest instanceof WritableStream)) return rejectedWith(new TypeError("pipeTo: not a WritableStream")).promise;
			if (this.locked || dest.locked) return rejectedWith(new TypeError("the stream is locked")).promise;
			const { preventClose, preventAbort, preventCancel, signal } = opts;
			const reader = this.getReader(), writer = dest.getWriter(), done = deferred();
			let stopping = false, reading = false, lastWrite;
			// stop ends the pipe, with the given error if failed, after the
			// writes of the chunks that were read, and the given action
			const stop = async (action, failed, err) => {
				if (stopping) return;
				stopping = true;
				try {
					if (dest._state === "writable" && !dest._closeReq) await settle(lastWrite, ignore, ignore);
					if (action) await action();
				} catch (e) { failed = true; err = e; }
				writer.releaseLock();
				reader.releaseLock();
				if (signal) signal.removeEventListener("abort", aborted);
				if (failed) done.reject(err); else done.resolve();
			};
			const failSource = e => stop(preventAbort ? null : () => dest._abort(e), true, e);
			const failDest = e => stop(preventCancel ? null : () => this._cancel(e), true, e);
			const aborted = () => {
				const e = signal.reason, actions = [];
				stop(() => {
					if (!preventAbort && dest._state === "writable") actions.push(dest._abort(e));
					if (!preventCancel && this._state === "readable") actions.push(this._cancel(e));
					return Promise.all(actions);
				}, true, e);
			};
			if (signal) {
				if (signal.aborted) { aborted(); return done.promise; }
				signal.addEventListener("abort", aborted);
			}
			if (dest._closeReq || dest._state === "closed") { failDest(new TypeError("the destination is closed")); return done.promise; }
			settle(writer.closed, ignore, failDest);
			// (an error while a chunk is being read is that of the read)
			settle(reader.closed, ignore, e => { if (!reading) failSource(e); });
			(async () => {
				while (!stopping) {
					try { await writer.ready; } catch (e) { return; } // (see writer.closed)
					if (stopping) return;
					reading = true;
					let r;
					try { r = await reader.read(); } catch (e) { failSource(e); return; }
					reading = false;
					if (stopping) return;
					if (r.done) {
						stop(preventClose ? null : () => dest._closeReq || dest._state === "closed" ? undefined : dest._state === "errored" ? Promise.reject(dest._err) : writer.close());
						return;
					}
					lastWrite = writer.write(r.value);
				}
			})();
			return done.promise;
		}
		values(opts) {
			const reader = this.getReader(), keep = !!(opts && opts.preventCancel);
			let last, finished = false; // (the calls of it are done in order)
			const inOrder = f => { last = settle(last, f, f); return last; };
			return {
				next: () => inOrder(async () => {
					if (finished) return { value: undefined, done: true };
					let r;
					try { r = await reader.read(); } catch (e) { finished = true; reader.releaseLock(); throw e; }
					if (r.done) { finished = true; reader.releaseLock(); }
					return r;
				}),
				return: value => inOrder(async () => {
					if (!finished) {
						finished = true;
						const p = keep ? undefined : reader.cancel(value);
						reader.releaseLock();
						await p;
					}
					return { value, done: true };
				}),
				[Symbol.asyncIterator]() { return this; },
			};
		}
		[Symbol.asyncIterator](opts) { return this.values(opts); }
	}

	class ReadableStreamDefaultReader {
		constructor(stream) {
			if (!(stream instanceof ReadableStream)) throw new TypeError("not a ReadableStream");
			if (stream.locked) throw new TypeError("the stream is locked");
			this._stream = stream;
			this._reads = [];
			stream._reader = this;
			this._closed = stream._state === "readable" ? deferred() : stream._state === "closed" ? resolvedWith() : rejectedWith(stream._err);
		}
		get closed() { return this._closed.promise; }
		read() {
			if (!this._stream) return rejectedWith(new TypeError("the reader is released")).promise;
			return this._stream._read().promise;
		}
		cancel(reason) {
			if (!this._stream) return rejectedWith(new TypeError("the reader is released")).promise;
			return this._stream._cancel(reason);
		}
		releaseLock() {
			if (!this._stream) return;
			const e = new TypeError("the reader is released");
			this._stream._reader = null;
			this._stream = null;
			this._closed = rejectAnew(this._closed, e);
			for (const d of this._reads.splice(0)) d.reject(e);
		}
	}

	class WritableStreamDefaultController {
		constructor(k, stream, queue) {
			checkMake(k);
			this._stream = stream;
			this._queue = queue;
			this._abort = new AbortController();
			this._started = this._busy = false;
		}
		get signal() { return this._abort.signal; }
		error(e) { if (this._stream._state === "writable") this._stream._startError(e); }
		// _advance writes the next chunk of the queue, or closes the stream,
		// one at a time.
		_advance() {
			const s = this._stream, q = this._queue;
			if (!this._started || this._busy) return;
			if (s._state === "erroring") { s._finishError(); return; }
			if (!q.list.length || s._state !== "writable") return;
			const x = q.list[0];
			this._busy = true;
			if (x.close) {
				q.shift();
				settle(this._close(), () => {
					this._busy = false;
					s._state = "closed"; // (also if it was being aborted)
					x.done.resolve();
					if (s._aborting) { s._aborting.done.resolve(); s._aborting = null; }
					if (s._writer) s._writer._closed.resolve();
				}, e => {
					this._busy = false;
					x.done.reject(e);
					if (s._aborting) { s._aborting.done.reject(e); s._aborting = null; }
					s._fail(e);
				});
				return;
			}
			settle(this._write(x.chunk, this), () => {
				this._busy = false;
				x.done.resolve();
				q.shift();
				if (s._state === "writable" && !s._closeReq) s._setFull(q.room <= 0);
				this._advance();
			}, e => {
				this._busy = false;
				x.done.reject(e);
				s._fail(e);
			});
		}
	}

	class WritableStream {
		constructor(sink, strategy) {
			if (sink === undefined) sink = {};
			if (sink === null || typeof sink !== "object" && typeof sink !== "function") throw new TypeError("the sink of the stream is not an object");
			if (sink.type !== undefined) throw new RangeError("the type of the stream is not valid");
			this._state = "writable"; // or erroring, errored, closed
			this._writer = null;
			this._closeReq = null; // (the deferred of close)
			this._aborting = null;
			const c = this._controller = new WritableStreamDefaultController(noMake, this, queueOf(strategy, 1));
			const start = methodOf(sink, "start"), write = methodOf(sink, "write"), close = methodOf(sink, "close"), abort = methodOf(sink, "abort");
			c._write = chunk => attempt(sink, write, chunk, c);
			c._close = () => attempt(sink, close);
			c._abortSink = reason => attempt(sink, abort, reason);
			this._full = c._queue.room <= 0;
			const started = start === undefined ? undefined : start.call(sink, c);
			settle(started, () => { c._started = true; c._advance(); }, e => { c._started = true; this._fail(e); });
		}
		get locked() { return this._writer !== null; }
		getWriter() { return new WritableStreamDefaultWriter(this); }
		abort(reason) { return this.locked ? rejectedWith(new TypeError("the stream is locked")).promise : this._abort(reason); }
		close() { return this.locked ? rejectedWith(new TypeError("the stream is locked")).promise : this._close(); }
		_abort(reason) {
			if (this._state === "closed" || this._state === "errored") return resolvedWith().promise;
			this._controller._abort.abort(reason);
			if (this._state === "closed" || this._state === "errored") return resolvedWith().promise;
			if (this._aborting) return this._aborting.done.promise;
			const was = this._state === "erroring";
			const a = this._aborting = { done: deferred(), reason: was ? undefined : reason, was };
			if (!was) this._startError(reason);
			return a.done.promise;
		}
		_close() {
			if (this._state === "closed" || this._state === "errored" || this._closeReq) return rejectedWith(new TypeError("the stream is closed")).promise;
			const d = this._closeReq = deferred();
			if (this._writer && this._full && this._state === "writable") this._writer._ready.resolve();
			this._controller._queue.add(undefined, 0, { close: true, done: d });
			this._controller._advance();
			return d.promise;
		}
		_write(chunk) {
			const c = this._controller;
			let n = 1;
			if (this._state === "writable") {
				const size = c._queue.size;
				try { n = size(chunk); } catch (e) { c.error(e); }
			}
			if (this._state === "errored" || this._state === "erroring") return rejectedWith(this._err).promise;
			if (this._closeReq || this._state === "closed") return rejectedWith(new TypeError("the stream is closed")).promise;
			const done = deferred();
			try { c._queue.add(chunk, n, { done }); } catch (e) { c.error(e); return rejectedWith(e).promise; }
			this._setFull(c._queue.room <= 0);
			c._advance();
			return done.promise;
		}
		// _setFull sets whether the queue is full, for the ready of the writer.
		_setFull(full) {
			if (full === this._full) return;
			this._full = full;
			if (!this._writer) return;
			if (full) this._writer._ready = deferred(); else this._writer._ready.resolve();
		}
		_fail(e) { if (this._state === "writable") this._startError(e); else if (this._state === "erroring") this._finishError(); }
		// _startError makes the stream fail, once what is being written is done.
		_startError(e) {
			this._state = "erroring";
			this._err = e;
			if (this._writer) this._writer._ready = rejectAnew(this._writer._ready, e);
			if (!this._controller._busy && this._controller._started) this._finishError();
		}
		_finishError() {
			this._state = "errored";
			const q = this._controller._queue, a = this._aborting;
			for (const x of q.list) x.done.reject(this._err);
			q.clear();
			const closed = () => {
				if (this._closeReq) this._closeReq.reject(this._err);
				if (this._writer) this._writer._closed.reject(this._err);
			};
			if (!a) { closed(); return; }
			this._aborting = null;
			if (a.was) { a.done.reject(this._err); closed(); return; }
			settle(this._controller._abortSink(a.reason), () => { a.done.resolve(); closed(); }, e => { a.done.reject(e); closed(); });
		}
	}

	class WritableStreamDefaultWriter {
		constructor(stream) {
			if (!(stream instanceof WritableStream)) throw new TypeError("not a WritableStream");
			if (stream.locked) throw new TypeError("the stream is locked");
			this._stream = stream;
			stream._writer = this;
			switch (stream._state) {
				case "writable":
					this._ready = stream._full && !stream._closeReq ? deferred() : resolvedWith();
					this._closed = deferred();
					break;
				case "erroring": this._ready = rejectedWith(stream._err); this._closed = deferred(); break;
				case "closed": this._ready = resolvedWith(); this._closed = resolvedWith(); break;
				default: this._ready = rejectedWith(stream._err); this._closed = rejectedWith(stream._err);
			}
		}
		get closed() { return this._closed.promise; }
		get ready() { return this._ready.promise; }
		get desiredSize() {
			if (!this._stream) throw new TypeError("the writer is released");
			const s = this._stream._state;
			return s === "errored" || s === "erroring" ? null : s === "closed" ? 0 : this._stream._controller._queue.room;
		}
		write(chunk) { return this._stream ? this._stream._write(chunk) : rejectedWith(new TypeError("the writer is released")).promise; }
		close() { return this._stream ? this._stream._close() : rejectedWith(new TypeError("the writer is released")).promise; }
		abort(reason) { return this._stream ? this._stream._abort(reason) : rejectedWith(new TypeError("the writer is released")).promise; }
		releaseLock() {
			if (!this._stream) return;
			const e = new TypeError("the writer is released");
			this._stream._writer = null;
			this._stream = null;
			this._ready = rejectAnew(this._ready, e);
			this._closed = rejectAnew(this._closed, e);
		}
	}

	class TransformStreamDefaultController {
		constructor(k, stream) { checkMake(k); this._stream = stream; }
		get desiredSize() { return this._stream.readable._controller.desiredSize; }
		enqueue(chunk) {
			const s = this._stream, c = s.readable._controller;
			if (!c._open()) throw new TypeError("the stream is closed");
			try { c.enqueue(chunk); } catch (e) { s._failWrites(e); throw s.readable._err; }
			if (!c._shouldPull()) s._setFull(true);
		}
		error(e) { this._stream._fail(e); }
		terminate() {
			const c = this._stream.readable._controller;
			if (c._open()) c.close();
			this._stream._failWrites(new TypeError("the stream is terminated"));
		}
	}

	class TransformStream {
		constructor(transformer, writableStrategy, readableStrategy) {
			if (transformer === undefined) transformer = {};
			const start = methodOf(transformer, "start"), transform = methodOf(transformer, "transform"), flush = methodOf(transformer, "flush"), cancel = methodOf(transformer, "cancel");
			if (transformer.readableType !== undefined || transformer.writableType !== undefined) throw new RangeError("the type of the stream is not valid");
			const c = this._controller = new TransformStreamDefaultController(noMake, this);
			const started = deferred();
			// (full until the readable stream is pulled)
			this._full = true;
			this._change = deferred();
			let ended = null; // (the promise of the end of the transformer)
			const end = f => ended || (ended = f());
			this.writable = new WritableStream({
				start: () => started.promise,
				write: async chunk => {
					if (this._full) {
						await this._change.promise;
						if (this.writable._state === "erroring") throw this.writable._err;
					}
					try {
						if (transform) await transform.call(transformer, chunk, c); else c.enqueue(chunk);
					} catch (e) { this._fail(e); throw e; }
				},
				abort: reason => end(async () => {
					try { await attempt(transformer, cancel, reason); } catch (e) { this.readable._controller.error(e); throw e; }
					this.readable._controller.error(reason);
				}),
				close: () => end(async () => {
					try { await attempt(transformer, flush, c); } catch (e) { this._fail(e); throw e; }
					if (this.readable._state === "errored") throw this.readable._err;
					if (this.readable._controller._open()) this.readable._controller.close();
				}),
			}, writableStrategy);
			this.readable = new ReadableStream({
				start: () => started.promise,
				pull: () => { this._setFull(false); return this._change.promise; },
				cancel: reason => end(async () => {
					try { await attempt(transformer, cancel, reason); } catch (e) { this._failWrites(e); throw e; }
					this._failWrites(reason);
				}),
			}, Object.assign({ highWaterMark: 0 }, readableStrategy && { highWaterMark: readableStrategy.highWaterMark === undefined ? 0 : readableStrategy.highWaterMark, size: readableStrategy.size }));
			started.resolve(start === undefined ? undefined : start.call(transformer, c));
		}
		_setFull(full) {
			if (full === this._full) return;
			this._full = full;
			this._change.resolve();
			this._change = deferred();
		}
		_fail(e) { this.readable._controller.error(e); this._failWrites(e); }
		_failWrites(e) { this.writable._controller.error(e); this._setFull(false); }
	}

	// The streams of the encoding and decoding of text.
	class TextEncoderStream {
		constructor() {
			const enc = new TextEncoder();
			let high = ""; // (the first half of a pair of the next chunk)
			this._transform = new TransformStream({
				transform(chunk, c) {
					let s = high + String(chunk);
					high = "";
					if (/[\uD800-\uDBFF]$/.test(s)) { high = s.slice(-1); s = s.slice(0, -1); }
					if (s) c.enqueue(enc.encode(s));
				},
				flush(c) { if (high) c.enqueue(new Uint8Array([0xEF, 0xBF, 0xBD])); },
			});
		}
		get encoding() { return "utf-8"; }
		get readable() { return this._transform.readable; }
		get writable() { return this._transform.writable; }
	}
	class TextDecoderStream {
		constructor(label, opts) {
			const dec = new TextDecoder(label, opts);
			this.encoding = dec.encoding;
			this._transform = new TransformStream({
				transform(chunk, c) {
					if (!(chunk instanceof ArrayBuffer) && !ArrayBuffer.isView(chunk)) throw new TypeError("the chunk is not bytes");
					const s = dec.decode(chunk, { stream: true });
					if (s) c.enqueue(s);
				},
				flush(c) { const s = dec.decode(); if (s) c.enqueue(s); },
			});
		}
		get readable() { return this._transform.readable; }
		get writable() { return this._transform.writable; }
	}

	// bytesStream returns a stream of the given data (a string, or an
	// ArrayBuffer), in one chunk.
	function bytesStream(data) {
		return new ReadableStream({
			pull(c) {
				const b = new Uint8Array(typeof data === "string" ? D.encodeUTF8(data) : data.slice(0));
				if (b.length) c.enqueue(b);
				c.close();
			},
		}, { highWaterMark: 0 });
	}

	// readBytes returns the promise of all of the bytes of the given stream,
	// as an ArrayBuffer.
	async function readBytes(stream) {
		const reader = stream.getReader(), chunks = [];
		for (;;) {
			const r = await reader.read();
			if (r.done) break;
			if (!(r.value instanceof Uint8Array)) {
				const e = new TypeError("the chunk of the body is not a Uint8Array");
				settle(reader.cancel(e), ignore, ignore);
				throw e;
			}
			chunks.push(r.value);
		}
		return joinBytes(chunks);
	}

	// ---- fetch and XMLHttpRequest ----

	const httpToken = /^[!#$%&'*+\-.^_`|~0-9A-Za-z]+$/;
	const headerValue = /^[^\0\r\n\u0100-\uffff]*$/;
	// checkMethod returns the given method of a request, in upper case if it
	// is one of the common ones, for which case does not matter.
	function checkMethod(m) {
		m = String(m);
		if (!httpToken.test(m)) throw domException("SyntaxError", "the method is not valid: " + m);
		const u = m.toUpperCase();
		if (["CONNECT", "TRACE", "TRACK"].includes(u)) throw domException("SecurityError", "the method is not allowed: " + m);
		return ["DELETE", "GET", "HEAD", "OPTIONS", "POST", "PUT"].includes(u) ? u : m;
	}
	function checkHeader(k, v) {
		k = String(k);
		if (!httpToken.test(k)) throw new TypeError("the name of the header is not valid: " + k);
		if (v === undefined) return k.toLowerCase();
		v = String(v).replace(/^[\t\n\r ]+|[\t\n\r ]+$/g, "");
		if (!headerValue.test(v)) throw new TypeError("the value of the header is not valid: " + k);
		return v;
	}
	class Headers {
		constructor(init) {
			this._m = new Map();
			if (!init) return;
			if (init instanceof Headers) this._m = new Map(init._m);
			else if (typeof init[Symbol.iterator] === "function") for (const [k, v] of init) this.append(k, v);
			else for (const k of Object.keys(init)) this.append(k, init[k]);
		}
		append(k, v) { needArgs(arguments, 2); this._add(k, checkHeader(k, String(v))); }
		// _add adds a header as it is, as for those of a response, which
		// are not checked (servers send other characters in them).
		_add(k, v) { k = String(k).toLowerCase(); const c = this._m.get(k); this._m.set(k, c === undefined ? String(v) : c + ", " + v); }
		set(k, v) { needArgs(arguments, 2); v = checkHeader(k, String(v)); this._m.set(String(k).toLowerCase(), v); }
		get(k) { const v = this._m.get(checkHeader(k)); return v === undefined ? null : v; }
		has(k) { return this._m.has(checkHeader(k)); }
		delete(k) { this._m.delete(checkHeader(k)); }
		// (in the order of their names)
		_sorted() { return Array.from(this._m).sort((a, b) => a[0] < b[0] ? -1 : a[0] > b[0] ? 1 : 0); }
		forEach(f, t) { for (const [k, v] of this._sorted()) f.call(t, v, k, this); }
		keys() { return this._sorted().map(x => x[0])[Symbol.iterator](); }
		values() { return this._sorted().map(x => x[1])[Symbol.iterator](); }
		entries() { return this._sorted()[Symbol.iterator](); }
		getSetCookie() { const v = this._m.get("set-cookie"); return v === undefined ? [] : [v]; }
		[Symbol.iterator]() { return this.entries(); }
		_flat() { const a = []; for (const [k, v] of this._m) a.push(k, v); return a; }
	}

	// extractBody returns the data of the given body of a request or response
	// (a string, an ArrayBuffer, a ReadableStream, or undefined), and its
	// content type, if it has one.
	function extractBody(body) {
		if (body === undefined || body === null) return [undefined, ""];
		if (body instanceof ReadableStream) return [body, ""];
		if (body instanceof URLSearchParams) return [body.toString(), "application/x-www-form-urlencoded;charset=UTF-8"];
		if (body instanceof FormData) return encodeFormData(body);
		if (body instanceof Blob) return [body._data.slice(0), body.type];
		if (body instanceof ArrayBuffer) return [body, ""];
		if (ArrayBuffer.isView(body)) return [body.buffer.slice(body.byteOffset, body.byteOffset + body.byteLength), ""];
		return [String(body), "text/plain;charset=UTF-8"];
	}

	// encodeFormData returns the data of the given FormData, with its files,
	// as an ArrayBuffer, and its content type: multipart/form-data.
	function encodeFormData(fd) {
		const boundary = "----CogentFormBoundary" + Math.random().toString(36).slice(2) + Math.random().toString(36).slice(2);
		const lines = v => v.replace(/\r\n|\r|\n/g, "\r\n");
		const escape = v => v.replace(/\r/g, "%0D").replace(/\n/g, "%0A").replace(/"/g, "%22");
		const parts = [];
		for (const [k, v] of fd._list) {
			const head = "--" + boundary + '\r\nContent-Disposition: form-data; name="' + escape(lines(k)) + '"';
			if (typeof v === "string") parts.push(head + "\r\n\r\n" + lines(v) + "\r\n");
			else parts.push(head + '; filename="' + escape(v.name) + '"\r\nContent-Type: ' + (v.type || "application/octet-stream") + "\r\n\r\n", v, "\r\n");
		}
		parts.push("--" + boundary + "--\r\n");
		return [new Blob(parts)._data, "multipart/form-data; boundary=" + boundary];
	}

	// LiveBody is the body of a response of fetch that comes as it is read,
	// of the request of the given id, until the given signal, if any, aborts.
	class LiveBody {
		constructor(id, signal) {
			this._id = id;
			this._signal = signal;
			this._aborted = () => {
				this._failed = true;
				this._reason = signal.reason;
				this.cancel();
				if (this._controller) this._controller.error(signal.reason);
			};
			if (signal) signal.addEventListener("abort", this._aborted);
		}
		// read returns the promise of the next data, or all of the rest of
		// it, with whether it is done.
		read(whole) {
			return new Promise((resolve, reject) => {
				D.readFetch(this._id, newCallback((data, done, err) => {
					if (done) this._end();
					if (this._failed) reject(this._reason);
					else if (err) reject(new TypeError("network error: " + err));
					else resolve({ data, done });
				}), whole);
			});
		}
		cancel() { this._end(); D.cancelFetch(this._id); }
		_end() { if (this._signal) this._signal.removeEventListener("abort", this._aborted); }
		stream() {
			return new ReadableStream({
				start: c => { this._controller = c; if (this._failed) c.error(this._reason); },
				pull: async c => {
					const r = await this.read(false);
					if (!c._open()) return; // (canceled)
					if (r.data.byteLength) c.enqueue(new Uint8Array(r.data));
					if (r.done) c.close();
				},
				cancel: () => this.cancel(),
			}, { highWaterMark: 0 });
		}
	}

	// Body is the body of a request or a response: its data (_body), or that
	// of a live response (_live), or the stream that it was made with
	// (_stream), which is also made of the others when a script gets it (see
	// body).
	class Body {
		_setBody(body) {
			if (body instanceof ReadableStream) {
				if (body.locked || body._disturbed) throw new TypeError("the stream of the body has been used");
				this._stream = body;
			} else this._body = body;
		}
		get bodyUsed() { return !!this._used || !!(this._stream && this._stream._disturbed); }
		_consume() {
			if (this.bodyUsed || (this._stream && this._stream.locked)) return Promise.reject(new TypeError("the body has been used"));
			this._used = true;
			if (this._live) return settle(this._live.read(true), r => r.data);
			if (this._stream) return readBytes(this._stream);
			return Promise.resolve(this._body === undefined ? "" : this._body);
		}
		text() { return this._consume().then(b => typeof b === "string" ? b : D.decodeUTF8(b)); }
		json() { return this.text().then(t => JSON.parse(t)); }
		arrayBuffer() { return this._consume().then(b => typeof b === "string" ? D.encodeUTF8(b) : b); }
		blob() { return this._consume().then(b => new Blob([b], { type: this.headers.get("content-type") || "" })); }
		formData() {
			const type = this.headers.get("content-type") || "";
			const f = new FormData();
			if (/^\s*multipart\/form-data/i.test(type)) {
				return this.arrayBuffer().then(b => {
					const parts = D.parseMultipart(b, type);
					if (!parts) throw new TypeError("the body is not valid form data");
					for (const [k, name, type, data] of parts) f.append(k, name === null ? D.decodeUTF8(data) : new File([data], name, { type }));
					return f;
				});
			}
			return this.text().then(t => { for (const [k, v] of new URLSearchParams(t)) f.append(k, v); return f; });
		}
		get body() {
			if (!this._stream) {
				if ((this._body === undefined && !this._live) || this.status === 204 || this.status === 205 || this.status === 304) return null;
				this._stream = this._live && !this._used ? this._live.stream() : bytesStream(this._body || "");
				if (this._used) settle(this._stream.cancel(), ignore, ignore);
			}
			return this._stream;
		}
		// _cloneBody returns the body for a clone: one of two streams of the
		// stream that it was made with, if any, which it has the other one of.
		_cloneBody() {
			if (this._live && !this.bodyUsed) { this.body; this._live = null; } // (read as a stream from now on)
			if (!this._stream) return this._body;
			if (this._stream.locked || this._stream._disturbed) throw new TypeError("the body has been used");
			if (this._body !== undefined) return this._body;
			const [a, b] = this._stream.tee();
			this._stream = a;
			return b;
		}
	}
	// the state of each Request, which fetch uses, not its properties,
	// which scripts can redefine (as a check of youtube.com for blockers of
	// its ads, which redefines the url and method of a Request of a data:
	// URL, expecting its data from fetch, and which posted to the API of its
	// player instead)
	const requestState = new WeakMap();
	class Request extends Body {
		constructor(input, init) {
			super();
			init = init || {};
			const from = input instanceof Request ? requestState.get(input) : null;
			const st = from ? { url: from.url, method: from.method, headers: new Headers(from.headers), body: from.body, signal: from.signal, credentials: from.credentials, mode: from.mode, cache: from.cache }
				: { url: new URL(String(input), D.baseURL()).href, method: "GET", headers: new Headers(), body: undefined, signal: null, credentials: "same-origin", mode: "cors", cache: "default" };
			if (init.method) st.method = String(init.method).toUpperCase();
			if (init.headers) st.headers = new Headers(init.headers);
			if (init.body !== undefined) {
				const [data, type] = extractBody(init.body);
				st.body = data;
				if (type && !st.headers.has("content-type")) st.headers.set("content-type", type);
			}
			if (init.signal !== undefined) st.signal = init.signal || null;
			if (init.credentials) st.credentials = init.credentials;
			if (init.mode) st.mode = init.mode;
			if (init.cache) st.cache = init.cache;
			requestState.set(this, st);
			this._setBody(st.body);
		}
		get url() { return requestState.get(this).url; }
		get method() { return requestState.get(this).method; }
		get headers() { return requestState.get(this).headers; }
		get signal() { return requestState.get(this).signal; }
		get credentials() { return requestState.get(this).credentials; }
		get mode() { return requestState.get(this).mode; }
		get cache() { return requestState.get(this).cache; }
		clone() {
			const body = this._cloneBody();
			if (this._stream && body instanceof ReadableStream) requestState.get(this).body = this._stream; // (its half)
			return new Request(this, body instanceof ReadableStream ? { body } : undefined);
		}
	}
	class Response extends Body {
		constructor(body, init) {
			super();
			init = init || {};
			const [data, type] = extractBody(body);
			this._setBody(data);
			this.status = init.status === undefined ? 200 : init.status;
			this.statusText = init.statusText || "";
			this.headers = new Headers(init.headers);
			if (type && !this.headers.has("content-type")) this.headers.set("content-type", type);
			this.ok = this.status >= 200 && this.status < 300;
			this.url = "";
			this.redirected = false;
			this.type = "basic";
		}
		clone() { const r = new Response(this._cloneBody(), { status: this.status, statusText: this.statusText, headers: this.headers }); r.url = this.url; return r; }
		static json(data, init) { const h = new Headers(init && init.headers); h.set("content-type", "application/json"); return new Response(JSON.stringify(data), Object.assign({}, init, { headers: h })); }
		static error() { const r = new Response(null, { status: 0 }); r.type = "error"; return r; }
		static redirect(u, s) { return new Response(null, { status: s || 302, headers: { location: u } }); }
	}

	// goFetch makes the given request, with the cookies of other origins if
	// credentials (as fetch with credentials: "include", and XMLHttpRequest
	// withCredentials, as the APIs of Google on clients6.google.com).
	// It returns the id of the request. The response can be live if live (see
	// LiveBody), and is otherwise gotten whole.
	// The body of the request is written after it if upload (see sendStream).
	function goFetch(url, method, headers, body, cb, credentials, live, upload) {
		const id = newCallback(cb);
		D.fetch(id, url, method, headers, body, !!credentials, !!live, !!upload);
		return id;
	}

	// noteEmptyBody logs a request of a method with a body (as POST) whose
	// body is empty, with the type of the body that the script gave and
	// where, as such a request of youtube.com (to its API of the player)
	// was rejected, with no body (400 Bad Request).
	function noteEmptyBody(method, url, given, body) {
		if (method === "GET" || method === "HEAD") return;
		if (body !== undefined && (typeof body === "string" ? body.length : body.byteLength) > 0) return;
		let type = given === undefined ? "undefined" : given === null ? "null" : typeof given;
		if (given && typeof given === "object") type = (given.constructor && given.constructor.name) || "object";
		const stack = String(new Error().stack || "").split("\n").slice(2, 8).join("\n");
		D.log("debug", method + " " + url + " with an empty body (given: " + type + ")\n" + stack);
	}

	function fetch(input, init) {
		let req;
		try { req = requestState.get(new Request(input, init)); } catch (e) { return Promise.reject(e); }
		const signal = req.signal;
		if (signal && signal.aborted) {
			if (req.body instanceof ReadableStream) settle(req.body.cancel(signal.reason), ignore, ignore);
			return Promise.reject(signal.reason);
		}
		// send sends the request with the given body, or one that is written
		// after it if upload, and calls sent, if set, with its id
		const send = (body, upload, sent) => new Promise((resolve, reject) => {
			let done = false, id = 0;
			const aborted = () => { done = true; signal.removeEventListener("abort", aborted); D.cancelFetch(id); reject(signal.reason); };
			if (signal) signal.addEventListener("abort", aborted);
			if (!upload) noteEmptyBody(req.method, req.url, init && init.body !== undefined ? init.body : input instanceof Request ? requestState.get(input).body : undefined, body);
			id = goFetch(req.url, req.method, req.headers._flat(), body, (status, statusText, headers, body, final, err, live) => {
				if (done) return;
				done = true;
				if (signal) signal.removeEventListener("abort", aborted);
				if (err) { reject(new TypeError("Failed to fetch: " + err)); return; }
				const h = new Headers();
				for (let i = 0; i + 1 < headers.length; i += 2) h._add(headers[i], headers[i + 1]);
				const r = new Response(live ? undefined : body, { status, statusText, headers: h });
				if (live) r._live = new LiveBody(id, signal);
				r.url = final;
				r.redirected = final !== req.url;
				resolve(r);
			}, req.credentials === "include", true, upload);
			if (sent) sent(id);
		});
		if (req.body instanceof ReadableStream) return sendStream(req.body, signal, send);
		return send(req.body);
	}

	// uploadGrace is how long the end of a stream for the body of a request
	// is waited for (in ms), and uploadStart how much of it, before the
	// request is sent with the body written after it. One that ends before
	// that is sent whole, with its length, which some servers need.
	const uploadGrace = 30, uploadStart = 1 << 20;

	// sendStream sends a request with the given stream as its body, until
	// the given signal, if any, aborts, with the send function of fetch, and
	// returns the promise of its response.
	function sendStream(stream, signal, send) {
		return new Promise((resolve, reject) => {
			const reader = stream.getReader();
			let chunks = [], size = 0, id = 0, timer = 0, ended = false;
			let last = Promise.resolve(true); // whether more can be written, after what has been
			const write = data => last = settle(last, ok => ok && new Promise(r => D.writeFetch(id, newCallback(r), data)));
			// end stops waiting, and cancels the stream with the given error, if any
			const end = e => {
				if (ended) return;
				ended = true;
				clearTimer(timer);
				if (signal) signal.removeEventListener("abort", aborted);
				if (e) settle(reader.cancel(e), ignore, ignore);
			};
			const aborted = () => { end(signal.reason); reject(signal.reason); };
			if (signal) signal.addEventListener("abort", aborted);
			const start = () => {
				clearTimer(timer);
				settle(send(undefined, true, i => { id = i; }), resolve, e => { end(e); reject(e); });
				if (size) write(joinBytes(chunks));
				chunks = [];
			};
			timer = setTimer(start, uploadGrace, [], false);
			settle((async () => {
				for (;;) {
					const r = await reader.read();
					if (ended) return;
					if (r.done) break;
					if (!(r.value instanceof Uint8Array)) throw new TypeError("the chunk of the body is not a Uint8Array");
					if (id) {
						if (!await write(r.value.slice().buffer)) { end(new TypeError("the request has ended")); return; }
						continue;
					}
					chunks.push(r.value.slice());
					size += r.value.length;
					if (size >= uploadStart) { start(); await last; }
				}
				end();
				if (id) write(undefined);
				else settle(send(joinBytes(chunks)), resolve, reject);
			})(), ignore, e => {
				end(e);
				if (id) D.cancelFetch(id);
				reject(e);
			});
		});
	}

	// The response of an XMLHttpRequest that does not come at once is read as
	// it comes (see LiveBody), with its text so far in responseText.
	class XMLHttpRequestUpload extends EventTarget {}
	class XMLHttpRequest extends EventTarget {
		constructor() {
			super();
			this.readyState = 0; this.responseType = ""; this.timeout = 0; this.withCredentials = false;
			this.upload = new XMLHttpRequestUpload();
			this._reset();
		}
		// _reset removes the response.
		_reset() {
			this.status = 0; this.statusText = ""; this.responseURL = "";
			this._respHeaders = new Headers();
			this._headers = new Headers();
			this._chunks = []; // the data, as Uint8Arrays
			this._texts = []; // and as text, if the response is
			this._loaded = 0;
			this._data = undefined; // all of it, when it is done
			this._response = this._xml = undefined;
		}
		open(method, url) {
			this._cancel();
			this._reset();
			this._method = checkMethod(method);
			const u = D.parseURL(usv(url), D.baseURL());
			if (!u) throw domException("SyntaxError", "the URL is not valid: " + url);
			this._url = u[0];
			this._setState(1);
		}
		setRequestHeader(k, v) {
			needArgs(arguments, 2);
			if (this.readyState !== 1 || this._id) throw domException("InvalidStateError", "the request is not open");
			v = String(v).replace(/^[\t\n\r ]+|[\t\n\r ]+$/g, "");
			if (!httpToken.test(k) || !headerValue.test(v)) throw domException("SyntaxError", "the header is not valid: " + k);
			this._headers.append(k, v);
		}
		getResponseHeader(k) { return this._respHeaders.get(k); }
		getAllResponseHeaders() { let s = ""; this._respHeaders.forEach((v, k) => { s += k + ": " + v + "\r\n"; }); return s; }
		overrideMimeType(t) {
			if (this.readyState > 2) throw domException("InvalidStateError", "the response is being read");
			this._mime = /^[^\s/;]+\/[^\s/;]+/.test(t) ? String(t) : "application/octet-stream";
		}
		// _type returns the type of the response, and _decoder a decoder for
		// its text, in the encoding that it has (UTF-8 if it has none).
		_type() { return this._mime || this._respHeaders.get("content-type") || ""; }
		_decoder() {
			const m = /;\s*charset\s*=\s*"?([^\s;"]+)/i.exec(this._type()) || /;\s*charset\s*=\s*"?([^\s;"]+)/i.exec(this._respHeaders.get("content-type") || "");
			return new TextDecoder(D.encodingName(m ? m[1] : "") || "utf-8");
		}
		_setState(s) { this.readyState = s; this.dispatchEvent(new Event("readystatechange")); }
		_isText() { return !this.responseType || this.responseType === "text"; }
		get responseText() {
			if (!this._isText()) return this._data ? D.decodeUTF8(this._data) : "";
			if (this._texts.length > 1) this._texts = [this._texts.join("")];
			return this._texts[0] || "";
		}
		_isXML() { return /^[^;]*[/+]xml\s*(;|$)/i.test(this._type()); }
		// responseXML is the document of a response that is XML, or null.
		get responseXML() {
			if (this.responseType === "document") return this.response;
			if (this.responseType || this.readyState !== 4 || !this._isXML()) return null;
			if (this._xml === undefined) {
				const d = new DOMParser().parseFromString(this.responseText, "text/xml");
				this._xml = d.querySelector("parsererror") ? null : d;
			}
			return this._xml;
		}
		get response() {
			if (this._isText()) return this.responseText;
			if (!this._data) return null;
			if (this._response === undefined) {
				this._response = null;
				switch (this.responseType) {
					case "json": try { this._response = JSON.parse(this.responseText); } catch (e) {} break;
					case "arraybuffer": this._response = this._data; break;
					case "blob": this._response = new Blob([this._data], { type: this._type() || "text/xml" }); break;
					case "document": this._response = new DOMParser().parseFromString(this._decoder().decode(this._data), this._isXML() ? "text/xml" : "text/html"); break;
					default: this._response = this.responseText;
				}
			}
			return this._response;
		}
		// _cancel ends the request that is not done, if any, and returns
		// whether there is one.
		_cancel() {
			const id = this._id;
			this._id = 0;
			clearTimer(this._timer);
			if (id) D.cancelFetch(id);
			return !!id;
		}
		// _fail ends the request with an event of the given type.
		_fail(type) {
			const uploading = this._uploading;
			this._cancel();
			this._reset();
			this._uploading = false;
			this._setState(4);
			if (uploading) for (const t of [type, "loadend"]) this.upload.dispatchEvent(new ProgressEvent(t));
			this.dispatchEvent(new ProgressEvent(type));
			this.dispatchEvent(new ProgressEvent("loadend"));
		}
		_progress(type) {
			// (the length of compressed data is not that of what it has)
			const n = this._respHeaders.has("content-encoding") ? 0 : Number(this._respHeaders.get("content-length")) || 0;
			const total = this._data ? this._loaded : n;
			this.dispatchEvent(new ProgressEvent(type, { loaded: this._loaded, total, lengthComputable: total > 0 }));
		}
		send(body) {
			if (this.readyState !== 1 || this._id) throw domException("InvalidStateError", "the request is not open");
			const [data, type] = this._method === "GET" || this._method === "HEAD" ? [] : extractBody(body);
			if (type && !this._headers.has("content-type")) this._headers.set("content-type", type);
			noteEmptyBody(this._method, this._url, body, data);
			const size = data === undefined ? 0 : typeof data === "string" ? data.length : data.byteLength;
			this._uploading = size > 0;
			const id = this._id = goFetch(this._url, this._method, this._headers._flat(), data, (status, statusText, headers, data, final, err, live) => {
				if (this._id !== id) return;
				if (err) { this._fail("error"); return; }
				if (this._uploading) {
					this._uploading = false;
					for (const t of ["progress", "load", "loadend"]) this.upload.dispatchEvent(new ProgressEvent(t, { loaded: size, total: size, lengthComputable: true }));
					if (this._id !== id) return;
				}
				for (let i = 0; i + 1 < headers.length; i += 2) this._respHeaders._add(headers[i], headers[i + 1]);
				this.status = status; this.statusText = statusText; this.responseURL = final;
				this._setState(2);
				const decoder = this._decoder();
				// got adds the given data, and returns whether to go on
				const got = (data, done) => {
					if (this._id !== id) return false;
					const n = data.byteLength;
					if (n) { this._chunks.push(new Uint8Array(data)); this._loaded += n; }
					if (this._isText()) { const t = decoder.decode(data, { stream: !done }); if (t) this._texts.push(t); }
					if (n) { this._setState(3); if (this._id === id) this._progress("progress"); }
					if (this._id !== id) return false;
					if (!done) return true;
					this._data = this._chunks.length === 1 ? data : joinBytes(this._chunks);
					this._chunks = [];
					this._id = 0;
					clearTimer(this._timer);
					this._setState(4);
					if (this._id || this.readyState !== 4) return false; // (used again)
					this._progress("load");
					this._progress("loadend");
					return false;
				};
				if (this._id !== id) return;
				if (!live) { got(data, true); return; }
				const next = () => D.readFetch(id, newCallback((data, done, err) => {
					if (this._id !== id) return;
					if (err) this._fail("error");
					else if (got(data, done)) next();
				}), false);
				next();
			}, this.withCredentials, true);
			if (this.timeout > 0) this._timer = setTimer(() => { if (this._id === id) this._fail("timeout"); }, this.timeout, [], false);
			this.dispatchEvent(new ProgressEvent("loadstart"));
			if (this._uploading && this._id === id) this.upload.dispatchEvent(new ProgressEvent("loadstart", { total: size, lengthComputable: true }));
		}
		abort() {
			if (this._id) this._fail("abort");
			if (this.readyState === 4) { this._reset(); this.readyState = 0; }
		}
	}
	XMLHttpRequest.UNSENT = 0; XMLHttpRequest.OPENED = 1; XMLHttpRequest.HEADERS_RECEIVED = 2; XMLHttpRequest.LOADING = 3; XMLHttpRequest.DONE = 4;
	function defineSimpleHandlers(cls, types) {
		for (const t of types) {
			Object.defineProperty(cls.prototype, "on" + t, {
				get() { return this["_on" + t] || null; },
				set(v) { this["_on" + t] = v; },
			});
		}
	}
	const progressTypes = ["load", "error", "abort", "loadend", "loadstart", "progress", "timeout"];
	defineSimpleHandlers(XMLHttpRequest, ["readystatechange", ...progressTypes]);
	defineSimpleHandlers(XMLHttpRequestUpload, progressTypes);

	// joinBytes returns a new ArrayBuffer of the given arrays of bytes.
	function joinBytes(arrays) {
		const all = new Uint8Array(arrays.reduce((n, b) => n + b.length, 0));
		let n = 0;
		for (const b of arrays) { all.set(b, n); n += b.length; }
		return all.buffer;
	}

	// Blob has its data (_data) as an ArrayBuffer, which is not changed.
	class Blob {
		constructor(parts, opts) {
			this._data = joinBytes(Array.from(parts || [], p => p instanceof Blob ? new Uint8Array(p._data)
				: p instanceof ArrayBuffer ? new Uint8Array(p)
				: ArrayBuffer.isView(p) ? new Uint8Array(p.buffer, p.byteOffset, p.byteLength)
				: new Uint8Array(D.encodeUTF8(String(p)))));
			const t = opts && opts.type !== undefined ? String(opts.type) : "";
			this.type = /^[ -~]*$/.test(t) ? asciiLower(t) : "";
		}
		get size() { return this._data.byteLength; }
		text() { return Promise.resolve(D.decodeUTF8(this._data)); }
		arrayBuffer() { return Promise.resolve(this._data.slice(0)); }
		slice(a, b, t) { return new Blob([this._data.slice(a, b)], { type: t }); }
		bytes() { return Promise.resolve(new Uint8Array(this._data.slice(0))); }
		stream() { return bytesStream(this._data); }
	}
	class File extends Blob {
		constructor(parts, name, opts) {
			super(parts, opts);
			this.name = String(name);
			this.lastModified = opts && opts.lastModified !== undefined ? Number(opts.lastModified) : Date.now();
			this.webkitRelativePath = "";
		}
	}
	class FileReader extends EventTarget {
		constructor() { super(); this._state = 0; this._result = this._error = null; this._reading = null; }
		get readyState() { return this._state; }
		get result() { return this._result; }
		get error() { return this._error; }
		// _read reads the blob, with the given function of it, and
		// dispatches the events of its progress.
		_read(b, f) {
			if (!(b instanceof Blob)) throw new TypeError("the value is not a blob");
			if (this._state === 1) throw domException("InvalidStateError", "the reader is reading");
			this._state = 1;
			this._result = this._error = null;
			const reading = this._reading = {};
			const send = (t, n) => this.dispatchEvent(new ProgressEvent(t, { lengthComputable: n !== undefined, loaded: n || 0, total: n || 0 }));
			setTimer(() => {
				if (this._reading !== reading) return;
				send("loadstart", 0);
				if (this._reading !== reading) return;
				if (b.size) send("progress", b.size);
				if (this._reading !== reading) return;
				this._result = f(b);
				this._state = 2;
				send("load", b.size);
				if (this._state !== 1) send("loadend", b.size);
			}, 0, [], false);
		}
		readAsText(b, label = undefined) {
			this._read(b, x => {
				const m = /charset=([^;\s]+)/.exec(x.type);
				const enc = D.encodingName(label === undefined ? "" : String(label)) || D.encodingName(m ? m[1] : "") || "utf-8";
				return new TextDecoder(enc).decode(x._data);
			});
		}
		readAsDataURL(b) { this._read(b, x => "data:" + (x.type || "application/octet-stream") + ";base64," + D.base64(x._data)); }
		readAsArrayBuffer(b) { this._read(b, x => x._data.slice(0)); }
		readAsBinaryString(b) { this._read(b, x => new TextDecoder("x-user-defined").decode(x._data).replace(/[\uf780-\uf7ff]/g, c => String.fromCharCode(c.charCodeAt(0) - 0xf700))); }
		abort() {
			if (this._state !== 1) { this._result = null; return; }
			this._state = 2;
			this._result = this._reading = null;
			this._error = domException("AbortError", "the read was aborted");
			for (const t of ["abort", "loadend"]) this.dispatchEvent(new ProgressEvent(t));
		}
	}
	constants(FileReader, { EMPTY: 0, LOADING: 1, DONE: 2 });
	defineSimpleHandlers(FileReader, ["loadstart", "progress", "load", "error", "loadend", "abort"]);

	// WebSocket is a connection of messages (see websocket.go).
	const sockets = new Map(); // by their ids
	let socketCount = 0;
	class WebSocket extends EventTarget {
		constructor(url, protocols) {
			super();
			const ps = protocols === undefined ? [] : typeof protocols === "object" && protocols !== null && protocols[Symbol.iterator] ? Array.from(protocols, String) : [String(protocols)];
			if (new Set(ps.map(p => p.toLowerCase())).size !== ps.length || !ps.every(p => /^[!#$%&'*+.^_`|~0-9A-Za-z-]+$/.test(p))) {
				throw domException("SyntaxError", "Failed to construct 'WebSocket': The subprotocols are not valid.");
			}
			const id = ++socketCount;
			const u = D.newSocket(id, String(url), ps);
			if (u === undefined) throw domException("SyntaxError", "Failed to construct 'WebSocket': The URL '" + url + "' is invalid.");
			Object.defineProperty(this, "_s", { value: { id, url: u, state: 0, protocol: "", binary: "blob", unsent: 0 } });
			sockets.set(id, this);
		}
		get url() { return this._s.url; }
		get readyState() { return this._s.state; }
		get protocol() { return this._s.protocol; }
		get extensions() { return ""; }
		get bufferedAmount() { return this._s.unsent + (this._s.state < 3 ? D.socketBuffered(this._s.id) : 0); }
		get binaryType() { return this._s.binary; }
		set binaryType(v) { if (v === "blob" || v === "arraybuffer") this._s.binary = v; }
		send(data) {
			const s = this._s;
			if (arguments.length === 0) throw new TypeError("Failed to execute 'send' on 'WebSocket': 1 argument required, but only 0 present.");
			if (s.state === 0) throw domException("InvalidStateError", "Failed to execute 'send' on 'WebSocket': Still in CONNECTING state.");
			if (data instanceof Blob) data = data._data;
			else if (!(data instanceof ArrayBuffer || ArrayBuffer.isView(data))) data = String(data);
			if (s.state === 1) D.sendSocket(s.id, data);
			else s.unsent += typeof data === "string" ? D.encodeUTF8(data).byteLength : data.byteLength; // (it is lost)
		}
		close(code, reason) {
			const s = this._s;
			if (code !== undefined) {
				code = Number(code);
				if (code !== 1000 && !(code >= 3000 && code <= 4999)) throw domException("InvalidAccessError", "Failed to execute 'close' on 'WebSocket': The close code must be either 1000, or between 3000 and 4999. " + code + " is neither.");
			}
			reason = reason === undefined ? "" : String(reason);
			if (D.encodeUTF8(reason).byteLength > 123) throw domException("SyntaxError", "Failed to execute 'close' on 'WebSocket': The close reason must not be greater than 123 UTF-8 bytes.");
			if (s.state >= 2) return;
			s.state = 2;
			D.closeSocket(s.id, code === undefined ? (reason ? 1000 : 0) : Math.trunc(code), reason);
		}
	}
	for (const [i, name] of ["CONNECTING", "OPEN", "CLOSING", "CLOSED"].entries()) {
		Object.defineProperty(WebSocket, name, { value: i, enumerable: true });
		Object.defineProperty(WebSocket.prototype, name, { value: i, enumerable: true });
	}
	defineSimpleHandlers(WebSocket, ["open", "message", "error", "close"]);
	const socketEvents = {
		open(ws, s, protocol) {
			if (s.state !== 0) return; // (closed as it connected)
			s.state = 1;
			s.protocol = protocol;
			ws.dispatchEvent(new Event("open"));
		},
		message(ws, s, data) {
			if (s.state !== 1) return;
			if (typeof data !== "string" && s.binary === "blob") data = new Blob([data]);
			ws.dispatchEvent(new MessageEvent("message", { data, origin: new URL(s.url).origin }));
		},
		closed(ws, s, code, reason, wasClean, failed, buffered) {
			s.state = 3;
			s.unsent += buffered;
			sockets.delete(s.id);
			if (failed) ws.dispatchEvent(new Event("error"));
			ws.dispatchEvent(new CloseEvent("close", { code, reason, wasClean }));
		},
	};
	D.socketEvent = function (id, name, ...args) {
		const ws = sockets.get(id);
		if (ws) socketEvents[name](ws, ws._s, ...args);
	};

	class FormData {
		constructor(form, submitter) {
			this._list = [];
			if (!form) return;
			for (const el of form.elements) {
				const name = el.getAttribute("name");
				const it = internals.get(el);
				if (it) {
					const v = it._value;
					if (el.hasAttribute("disabled") || v === null || v === undefined) continue;
					if (v instanceof FormData) this._list.push(...v._list); else if (name) this.append(name, v);
					continue;
				}
				if (!name || el.disabled) continue;
				const t = el.type;
				if ((t === "checkbox" || t === "radio") && !el.checked) continue;
				if (t === "submit" || t === "button" || t === "reset" || t === "image" || el.tagName === "BUTTON" || el.tagName === "FIELDSET") {
					if (el === submitter) this.append(name, el.value);
					continue;
				}
				if (t === "file") {
					// (an empty file if there is none, as in browsers)
					const fs = el.files.length ? el.files : [new File([], "", { type: "application/octet-stream" })];
					for (const f of fs) this._list.push([name, f]);
					continue;
				}
				this._list.push([name, el.value]);
			}
		}
		append(k, v, filename) {
			if (v instanceof Blob) {
				if (filename !== undefined || !(v instanceof File)) {
					v = new File([v], filename !== undefined ? filename : "blob", { type: v.type, lastModified: v.lastModified });
				}
			} else v = String(v);
			this._list.push([String(k), v]);
		}
		set(k, v, filename) {
			// (in the place of the first one, if any)
			const i = this._list.findIndex(x => x[0] === String(k));
			this.append(k, v, filename);
			if (i < 0) return;
			const x = this._list.pop();
			this._list[i] = x;
			this._list = this._list.filter((y, j) => j <= i || y[0] !== x[0]);
		}
		get(k) { const x = this._list.find(x => x[0] === k); return x ? x[1] : null; }
		getAll(k) { return this._list.filter(x => x[0] === k).map(x => x[1]); }
		has(k) { return this._list.some(x => x[0] === k); }
		delete(k) { this._list = this._list.filter(x => x[0] !== k); }
		forEach(f, t) { for (const [k, v] of this._list) f.call(t, v, k, this); }
		keys() { return this._list.map(x => x[0])[Symbol.iterator](); }
		values() { return this._list.map(x => x[1])[Symbol.iterator](); }
		entries() { return this._list.map(x => [x[0], x[1]])[Symbol.iterator](); }
		[Symbol.iterator]() { return this.entries(); }
	}

	class AbortSignal extends EventTarget {
		constructor() { super(); this.aborted = false; this.reason = undefined; }
		throwIfAborted() { if (this.aborted) throw this.reason; }
		static abort(r) { const c = new AbortController(); c.abort(r); return c.signal; }
		static timeout(ms) { const c = new AbortController(); setTimer(() => c.abort(domException("TimeoutError", "timed out")), ms, [], false); return c.signal; }
	}
	defineHandlers(AbortSignal.prototype);
	class AbortController {
		constructor() { this.signal = new AbortSignal(); }
		abort(r) {
			if (this.signal.aborted) return;
			this.signal.aborted = true;
			this.signal.reason = r === undefined ? domException("AbortError", "aborted") : r;
			this.signal.dispatchEvent(new Event("abort"));
		}
	}

	class TextEncoder {
		get encoding() { return "utf-8"; }
		encode(s) { return new Uint8Array(D.encodeUTF8(String(s === undefined ? "" : s))); }
		encodeInto(s, dst) {
			if (!(dst instanceof Uint8Array)) throw new TypeError("the destination is not a Uint8Array");
			s = String(s).toWellFormed();
			let read = 0, written = 0;
			for (const c of s) { // (whole characters)
				const cp = c.codePointAt(0), n = cp < 0x80 ? 1 : cp < 0x800 ? 2 : cp < 0x10000 ? 3 : 4;
				if (written + n > dst.length) break;
				read += c.length;
				written += n;
			}
			dst.set(this.encode(s.slice(0, read)));
			return { read, written };
		}
	}
	class TextDecoder {
		constructor(label, opts) {
			const enc = D.encodingName(label === undefined ? "utf-8" : String(label));
			if (!enc) throw new RangeError("there is no encoding " + label);
			Object.defineProperties(this, {
				_encoding: { value: enc }, _fatal: { value: !!(opts && opts.fatal) }, _ignoreBOM: { value: !!(opts && opts.ignoreBOM) },
				_decoder: { value: null, writable: true },
			});
		}
		get encoding() { return this._encoding; }
		get fatal() { return this._fatal; }
		get ignoreBOM() { return this._ignoreBOM; }
		// decode returns the text of the given bytes. With stream, the bytes
		// at the end of a character that goes on in the next ones are kept
		// for the next call.
		decode(b, opts) {
			const stream = !!(opts && opts.stream);
			if (b !== undefined && !ArrayBuffer.isView(b) && !(b instanceof ArrayBuffer)) throw new TypeError("the value is not a buffer");
			if (!this._decoder) this._decoder = D.newDecoder(this._encoding, this._fatal, this._ignoreBOM);
			const s = this._decoder(b === undefined ? new ArrayBuffer(0) : b, stream);
			if (!stream || s === null) this._decoder = null;
			if (s === null) throw new TypeError("the bytes are not valid " + this._encoding);
			return s;
		}
	}

	class DOMParser {
		parseFromString(s, type) {
			if (/^(text|application)\/xml$|\+xml$/.test(type)) return wrap(D.parseXML(String(s)));
			return wrap(D.parseDocument(String(s)));
		}
	}
	class XMLSerializer {
		serializeToString(n) { return D.isXML(n[ID]) || n.nodeType === 7 ? D.toXML(n[ID]) : n.nodeType === 9 ? D.inner(n[ID]) : D.outer(n[ID]); }
	}

	// observers: mutations are not reported (MutationObserver), and every
	// observed element is taken to be visible, of its laid out size
	// MutationObserver reports the changes of the DOM in the nodes that it
	// observes (and in their subtrees, with subtree), in records that are
	// delivered together after the task that made them (as the selector
	// observer of GitHub, which schedules its work with the change of an
	// attribute of a detached element, and polls for the sign in with
	// GitHub Mobile when its element is added: it never did).
	class MutationRecord {
		constructor(type, target, init) {
			Object.assign(this, { type, target, addedNodes: [], removedNodes: [], previousSibling: null, nextSibling: null, attributeName: null, attributeNamespace: null, oldValue: null }, init);
		}
	}
	class MutationObserver {
		constructor(cb) { this._cb = cb; this._targets = new Map(); this._records = []; }
		observe(target, opts) {
			opts = Object.assign({}, opts);
			if (opts.attributeOldValue || opts.attributeFilter) opts.attributes = opts.attributes !== false;
			if (opts.characterDataOldValue) opts.characterData = opts.characterData !== false;
			if (!opts.childList && !opts.attributes && !opts.characterData) throw new TypeError("the options observe nothing");
			this._targets.set(idOf(target), opts);
			mutationObservers.add(this);
		}
		disconnect() { this._targets.clear(); this._records = []; mutationObservers.delete(this); }
		takeRecords() { const r = this._records; this._records = []; return r; }
		// _record records the change of the given type of the node of the
		// given id, if it observes it.
		_record(type, id, init) {
			// (not of a shadow tree from outside of it, as in browsers: the math
			// fields of MathLive took their own rendering for a new value)
			for (let n = id, own = true; n; n = D.parent(n), own = false) {
				const o = this._targets.get(n);
				if (!o || (!own && !o.subtree)) continue;
				if (type === "attributes" && (!o.attributes || (o.attributeFilter && !o.attributeFilter.includes(init.attributeName)))) continue;
				if (type === "childList" && !o.childList) continue;
				if (type === "characterData" && !o.characterData) continue;
				const rec = new MutationRecord(type, wrap(id), init);
				if (!(type === "attributes" ? o.attributeOldValue : type === "characterData" ? o.characterDataOldValue : false)) rec.oldValue = null;
				this._records.push(rec);
				if (!this._pending) {
					this._pending = true;
					queueMicrotask(() => {
						this._pending = false;
						const records = this.takeRecords();
						if (records.length) this._cb(records, this);
					});
				}
				return;
			}
		}
	}
	// IntersectionObserver reports whether its targets intersect its root
	// (the viewport, or an element), with its rootMargin, and how much, with
	// their boxes as of the last render (as browsers do as they render),
	// not rendering the page for each (the lazy images of nytimes.com, each
	// of whose callbacks changed the page, rendered it for the box of the
	// next, 1s each, for 80s): all of them when they are observed, and then
	// those whose state changes (by their thresholds), as the page scrolls
	// (see scrolled) or changes, checked by a timer shared by all of them
	// while any targets are observed. (Reporting them all as intersecting
	// loaded all of the pages of the feeds of reddit.com that load as
	// their ends are shown, and its check of IntersectionObserverEntry
	// replaced them with a polyfill without it.)
	class IntersectionObserverEntry {
		constructor(i) { this._i = i; }
		get target() { return this._i.target; }
		get isIntersecting() { return this._i.isIntersecting; }
		get intersectionRatio() { return this._i.intersectionRatio; }
		get boundingClientRect() { return this._i.boundingClientRect; }
		get intersectionRect() { return this._i.intersectionRect; }
		get rootBounds() { return this._i.rootBounds; }
		get time() { return this._i.time; }
	}
	const intersectionObservers = new Set();
	let intersectionTimer = 0;
	const checkIntersections = () => {
		intersectionTimer = 0;
		for (const io of intersectionObservers) io._check();
		if (intersectionObservers.size > 0) intersectionTimer = setTimer(checkIntersections, 200, [], false);
	};
	// rootMarginPx returns the top, right, bottom and left of the given
	// rootMargin in px, with percentages of the given width and height.
	function rootMarginPx(m, w, h) {
		const fs = String(m || "0px").trim().split(/\s+/);
		const v = (f, of) => f.endsWith("%") ? parseFloat(f) * of / 100 : (parseFloat(f) || 0);
		const [t, r = t, b = t, l = r] = fs;
		return [v(t, h), v(r, w), v(b, h), v(l, w)];
	}
	class IntersectionObserver {
		constructor(cb, opts) {
			this._cb = cb;
			this.root = (opts && opts.root) || null;
			this.rootMargin = (opts && opts.rootMargin) || "0px";
			const th = opts && opts.threshold;
			this.thresholds = (th === undefined ? [0] : Array.isArray(th) ? th : [th]).map(Number).sort((a, b) => a - b);
			this._targets = [];
			this._state = new Map(); // target -> the index of its last threshold, or -2 if not intersecting
			this._scheduled = false;
		}
		observe(t) {
			if (this._targets.indexOf(t) < 0) this._targets.push(t);
			this._state.delete(t);
			intersectionObservers.add(this);
			if (!intersectionTimer) intersectionTimer = setTimer(checkIntersections, 200, [], false);
			if (this._scheduled) return;
			this._scheduled = true;
			setTimer(() => { this._scheduled = false; this._check(); }, 0, [], false);
		}
		unobserve(t) {
			this._targets = this._targets.filter(x => x !== t);
			this._state.delete(t);
			if (this._targets.length === 0) intersectionObservers.delete(this);
		}
		disconnect() { this._targets = []; this._state.clear(); intersectionObservers.delete(this); }
		takeRecords() { return []; }
		// _rootBounds returns the box of the root with its margin, in the
		// coordinates of the viewport, or null if it has none yet.
		_rootBounds() {
			let x = 0, y = 0, w = innerWidth, h = innerHeight;
			if (this.root instanceof Element) {
				const b = D.rectNow(this.root[ID]);
				if (!b) return null;
				[x, y, w, h] = b;
			}
			const m = rootMarginPx(this.rootMargin, w, h);
			return new DOMRect(x - m[3], y - m[0], w + m[1] + m[3], h + m[0] + m[2]);
		}
		// _check reports the targets whose intersection changed since they
		// were last reported (and those not yet reported).
		_check() {
			if (this._targets.length === 0) return;
			const root = this._rootBounds();
			if (!root) return;
			const time = performance.now(), entries = [];
			for (const t of this._targets) {
				// (one without a box, as one that is not displayed, does not intersect)
				const b = t instanceof Node && t.isConnected ? D.rectNow(t[ID]) : null;
				const r = b ? new DOMRect(b[0], b[1], b[2], b[3]) : new DOMRect(0, 0, 0, 0);
				let inter = new DOMRect(0, 0, 0, 0), ratio = 0, isect = false;
				if (b) {
					const l = Math.max(r.left, root.left), tp = Math.max(r.top, root.top);
					const rt = Math.min(r.right, root.right), bt = Math.min(r.bottom, root.bottom);
					isect = rt >= l && bt >= tp;
					if (isect) {
						inter = new DOMRect(l, tp, rt - l, bt - tp);
						const area = r.width * r.height;
						ratio = area > 0 ? (inter.width * inter.height) / area : 1;
					}
				}
				let key = -2;
				if (isect) {
					key = -1;
					for (let i = 0; i < this.thresholds.length; i++) if (ratio >= this.thresholds[i]) key = i;
				}
				if (this._state.get(t) === key) continue;
				this._state.set(t, key);
				entries.push(new IntersectionObserverEntry({ target: t, isIntersecting: isect, intersectionRatio: ratio,
					boundingClientRect: r, intersectionRect: inter, rootBounds: root, time }));
			}
			if (entries.length) this._cb(entries, this);
		}
	}
	// scrolled is called as the page scrolls: its scroll event, and the
	// intersections of the observed targets with their new boxes.
	function scrolled() {
		document.dispatchEvent(new Event("scroll", { bubbles: true }));
		for (const io of intersectionObservers) io._check();
	}
	// ResizeObserver reports the size of each target when it is observed,
	// and then when it changes, which a timer shared by all of them checks
	// for while any are observed (as the header of edition.cnn.com, which
	// sizes itself by its ad slot as that is laid out).
	const resizeObservers = new Set();
	let resizeTimer = 0;
	const checkResizes = () => {
		resizeTimer = 0;
		for (const ro of resizeObservers) ro._check();
		if (resizeObservers.size > 0) resizeTimer = setTimer(checkResizes, 250, [], false);
	};
	class ResizeObserver {
		constructor(cb) { this._cb = cb; this._targets = []; this._sizes = new Map(); }
		observe(t) {
			if (this._targets.indexOf(t) < 0) this._targets.push(t);
			this._sizes.delete(t);
			resizeObservers.add(this);
			setTimer(() => this._check(), 0, [], false);
			if (!resizeTimer) resizeTimer = setTimer(checkResizes, 250, [], false);
		}
		// _check reports the targets whose size changed since they were
		// last reported (and those not yet reported), with their sizes as
		// last laid out, without laying out the page, as browsers report
		// them after their layouts (with getBoundingClientRect, the checks
		// every 250ms laid out the page as nytimes.com changed it, 100ms
		// each time); those that have not been laid out yet are reported
		// once they are.
		_check() {
			const entries = [];
			for (const t of this._targets) {
				const b = t instanceof Node ? D.rectNow(t[ID]) : null;
				if (!b) continue;
				const r = new DOMRect(b[0], b[1], b[2], b[3]);
				const last = this._sizes.get(t);
				if (last && last[0] === r.width && last[1] === r.height) continue;
				this._sizes.set(t, [r.width, r.height]);
				const size = [{ inlineSize: r.width, blockSize: r.height }];
				entries.push({ target: t, contentRect: r, borderBoxSize: size, contentBoxSize: size, devicePixelContentBoxSize: size });
			}
			if (entries.length > 0) this._cb(entries, this);
		}
		unobserve(t) { this._targets = this._targets.filter(x => x !== t); this._sizes.delete(t); if (this._targets.length === 0) resizeObservers.delete(this); }
		disconnect() { this._targets = []; this._sizes.clear(); resizeObservers.delete(this); }
	}
	class PerformanceObserver { observe() {} disconnect() {} static get supportedEntryTypes() { return []; } }

	// ---- Intl ----

	// Intl is a minimal implementation of the internationalization API
	// (which goja lacks) for English (en-US) only, in the local time zone.
	const Intl = (() => {
		const locale = "en-US";
		const supportedLocalesOf = () => [locale];
		const months = ["January", "February", "March", "April", "May", "June", "July", "August", "September", "October", "November", "December"];
		const days = ["Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"];
		const group = s => s.replace(/\B(?=(\d{3})+(?!\d))/g, ",");
		const symbols = { USD: "$", EUR: "€", GBP: "£", JPY: "¥", INR: "₹", CNY: "CN¥", CAD: "CA$", AUD: "A$" };

		class NumberFormat {
			constructor(loc, opts) {
				this._o = Object.assign({ style: "decimal", useGrouping: true, notation: "standard" }, opts || {});
				const o = this._o;
				const cur = o.style === "currency";
				if (o.minimumFractionDigits === undefined) o.minimumFractionDigits = cur ? 2 : 0;
				if (o.maximumFractionDigits === undefined) o.maximumFractionDigits = Math.max(o.minimumFractionDigits, cur ? 2 : o.style === "percent" ? 0 : 3);
			}
			format(n) { return this.formatToParts(n).map(p => p.value).join(""); }
			formatToParts(n) {
				const o = this._o;
				n = Number(n);
				if (o.style === "percent") n *= 100;
				let suffix = "";
				if (o.notation === "compact" && Math.abs(n) >= 1000) {
					const units = o.compactDisplay === "long" ? [" thousand", " million", " billion", " trillion"] : ["K", "M", "B", "T"];
					let i = -1;
					while (Math.abs(n) >= 1000 && i < 3) { n /= 1000; i++; }
					suffix = units[i];
					// two significant digits below 100, as 1.2K and 12K
					if (o.maximumSignificantDigits === undefined) n = Math.abs(n) < 100 ? Number(n.toPrecision(2)) : Math.round(n);
				}
				const parts = [];
				if (n < 0) { parts.push({ type: "minusSign", value: "-" }); n = -n; }
				if (o.style === "currency") parts.push({ type: "currency", value: o.currencyDisplay === "code" ? o.currency + " " : symbols[o.currency] || o.currency + " " });
				if (!isFinite(n)) parts.push({ type: isNaN(n) ? "nan" : "infinity", value: isNaN(n) ? "NaN" : "∞" });
				else {
					let s;
					if (o.maximumSignificantDigits !== undefined) s = String(Number(n.toPrecision(o.maximumSignificantDigits)));
					else s = n.toFixed(o.maximumFractionDigits);
					let [int, frac = ""] = s.split(".");
					if (o.maximumSignificantDigits === undefined) {
						frac = frac.replace(/0+$/, "");
						while (frac.length < o.minimumFractionDigits) frac += "0";
					}
					parts.push({ type: "integer", value: o.useGrouping === false ? int : group(int) });
					if (frac) parts.push({ type: "decimal", value: "." }, { type: "fraction", value: frac });
				}
				if (suffix) parts.push({ type: "compact", value: suffix });
				if (o.style === "percent") parts.push({ type: "percentSign", value: "%" });
				if (o.style === "unit" && o.unit) parts.push({ type: "unit", value: " " + o.unit });
				return parts;
			}
			resolvedOptions() { return Object.assign({ locale, numberingSystem: "latn" }, this._o); }
			static supportedLocalesOf() { return supportedLocalesOf(); }
		}

		const pad = (n, w) => String(n).padStart(w, "0");
		// zoneName returns the short name of the time zone at the time, as
		// Chrome has them in English: the abbreviations of the zones of the
		// US (as EST), UTC, and GMT with the offset for others (as GMT+1)
		const zoneName = (tz, ms) => {
			if (tz === "UTC") return "UTC";
			const abbrev = D.tzAbbrev(tz, ms), off = D.tzOffset(tz, ms);
			if (/^(America|US)\//.test(tz) && /^[A-Z]{3,4}$/.test(abbrev)) return abbrev;
			if (isNaN(off) || off === 0) return "GMT";
			const a = Math.abs(off);
			return "GMT" + (off < 0 ? "-" : "+") + Math.floor(a / 60) + (a % 60 ? ":" + pad(a % 60, 2) : "");
		};
		class DateTimeFormat {
			constructor(loc, opts) {
				const o = Object.assign({}, opts || {});
				const fields = ["weekday", "year", "month", "day", "hour", "minute", "second"];
				if (o.dateStyle || o.timeStyle) {
					const ds = { full: { weekday: "long", year: "numeric", month: "long", day: "numeric" }, long: { year: "numeric", month: "long", day: "numeric" }, medium: { year: "numeric", month: "short", day: "numeric" }, short: { year: "2-digit", month: "numeric", day: "numeric" } };
					const ts = { full: { hour: "numeric", minute: "2-digit", second: "2-digit" }, long: { hour: "numeric", minute: "2-digit", second: "2-digit" }, medium: { hour: "numeric", minute: "2-digit", second: "2-digit" }, short: { hour: "numeric", minute: "2-digit" } };
					Object.assign(o, ds[o.dateStyle] || {}, ts[o.timeStyle] || {});
				} else if (!fields.some(f => o[f] !== undefined)) Object.assign(o, { year: "numeric", month: "numeric", day: "numeric" });
				// the time zone ("" for the local one), from the time zone
				// database of Go (intl.go); a name of a zone that it does
				// not have is the local one, if it looks like one (as on
				// platforms without the database)
				this._tz = "";
				if (o.timeZone !== undefined) {
					const name = String(o.timeZone);
					this._tz = D.tzCanonical(name);
					if (!this._tz && !/^[A-Za-z_]+(\/[A-Za-z0-9_+-]+)+$/.test(name)) throw new RangeError("Invalid time zone specified: " + name);
					o.timeZone = this._tz || name;
				}
				this._o = o;
			}
			formatToParts(d) {
				d = d === undefined ? new Date() : new Date(typeof d === "number" ? d : d.valueOf());
				if (isNaN(d.valueOf())) throw new RangeError("Invalid time value");
				const o = this._o, tz = this._tz;
				// the fields in the time zone: those of UTC of the time
				// moved by its offset, or the local ones
				const off = tz ? D.tzOffset(tz, d.valueOf()) : NaN;
				const zd = isNaN(off) ? d : new Date(d.valueOf() + off * 60000);
				const get = f => isNaN(off) ? d["get" + f]() : zd["getUTC" + f]();
				const parts = [];
				const lit = v => parts.push({ type: "literal", value: v });
				const textMonth = o.month === "long" || o.month === "short" || o.month === "narrow";
				const m = get("Month"), day = get("Date"), y = get("FullYear");
				if (o.weekday) { const w = days[get("Day")]; parts.push({ type: "weekday", value: o.weekday === "long" ? w : w.slice(0, 3) }); if (o.year || o.month || o.day) lit(", "); }
				if (textMonth) {
					const name = o.month === "long" ? months[m] : months[m].slice(0, 3);
					parts.push({ type: "month", value: name });
					if (o.day) { lit(" "); parts.push({ type: "day", value: o.day === "2-digit" ? pad(day, 2) : String(day) }); }
					if (o.year) { lit(o.day ? ", " : " "); parts.push({ type: "year", value: o.year === "2-digit" ? pad(y % 100, 2) : String(y) }); }
				} else {
					const ds = [];
					if (o.month) ds.push({ type: "month", value: o.month === "2-digit" ? pad(m + 1, 2) : String(m + 1) });
					if (o.day) ds.push({ type: "day", value: o.day === "2-digit" ? pad(day, 2) : String(day) });
					if (o.year) ds.push({ type: "year", value: o.year === "2-digit" ? pad(y % 100, 2) : String(y) });
					ds.forEach((p, i) => { if (i) lit("/"); parts.push(p); });
				}
				if (o.hour || o.minute || o.second) {
					if (parts.length) lit(", ");
					const h24 = get("Hours"), h12 = o.hour12 === false || o.hourCycle === "h23" ? null : (h24 % 12 || 12);
					const ts = [];
					if (o.hour) ts.push({ type: "hour", value: h12 === null ? pad(h24, 2) : o.hour === "2-digit" ? pad(h12, 2) : String(h12) });
					if (o.minute) ts.push({ type: "minute", value: pad(get("Minutes"), 2) });
					if (o.second) ts.push({ type: "second", value: pad(get("Seconds"), 2) });
					ts.forEach((p, i) => { if (i) lit(":"); parts.push(p); });
					if (o.hour && h12 !== null) { lit(" "); parts.push({ type: "dayPeriod", value: h24 < 12 ? "AM" : "PM" }); }
					if (o.timeZoneName) { lit(" "); parts.push({ type: "timeZoneName", value: zoneName(tz || D.localZone(), d.valueOf()) }); }
				}
				return parts;
			}
			format(d) { return this.formatToParts(d).map(p => p.value).join(""); }
			formatRange(a, b) { return this.format(a) + " – " + this.format(b); }
			resolvedOptions() { return Object.assign({ locale, calendar: "gregory", numberingSystem: "latn" }, this._o, { timeZone: this._tz || this._o.timeZone || D.localZone() }); }
			static supportedLocalesOf() { return supportedLocalesOf(); }
		}

		class Collator {
			constructor(loc, opts) { this._o = Object.assign({ sensitivity: "variant", numeric: false }, opts || {}); this.compare = this.compare.bind(this); }
			compare(a, b) {
				a = String(a); b = String(b);
				if (this._o.sensitivity === "base" || this._o.sensitivity === "accent") { a = a.toLowerCase(); b = b.toLowerCase(); }
				if (this._o.numeric) {
					const na = a.match(/\d+|\D+/g) || [], nb = b.match(/\d+|\D+/g) || [];
					for (let i = 0; i < Math.min(na.length, nb.length); i++) {
						const x = na[i], y = nb[i];
						if (/^\d/.test(x) && /^\d/.test(y)) { if (+x !== +y) return +x < +y ? -1 : 1; }
						else if (x !== y) return x.localeCompare(y);
					}
					return na.length - nb.length;
				}
				return a < b ? -1 : a > b ? 1 : 0;
			}
			resolvedOptions() { return Object.assign({ locale, usage: "sort" }, this._o); }
			static supportedLocalesOf() { return supportedLocalesOf(); }
		}

		class PluralRules {
			constructor(loc, opts) { this._o = Object.assign({ type: "cardinal" }, opts || {}); }
			select(n) {
				n = Number(n);
				if (this._o.type === "ordinal") {
					const t = n % 10, h = n % 100;
					return t === 1 && h !== 11 ? "one" : t === 2 && h !== 12 ? "two" : t === 3 && h !== 13 ? "few" : "other";
				}
				return n === 1 ? "one" : "other";
			}
			resolvedOptions() { return Object.assign({ locale, pluralCategories: ["one", "other"] }, this._o); }
			static supportedLocalesOf() { return supportedLocalesOf(); }
		}

		class RelativeTimeFormat {
			constructor(loc, opts) { this._o = Object.assign({ numeric: "always", style: "long" }, opts || {}); }
			format(v, unit) {
				v = Number(v);
				unit = String(unit).replace(/s$/, "");
				if (this._o.numeric === "auto") {
					const words = { day: ["yesterday", "today", "tomorrow"], year: ["last year", "this year", "next year"], month: ["last month", "this month", "next month"], week: ["last week", "this week", "next week"] };
					if (words[unit] && Math.abs(v) <= 1) return words[unit][v + 1];
					if (unit === "second" && v === 0) return "now";
				}
				const n = Math.abs(v);
				const s = new NumberFormat().format(n) + " " + unit + (n === 1 ? "" : "s");
				return v < 0 || Object.is(v, -0) ? s + " ago" : "in " + s;
			}
			formatToParts(v, unit) { return [{ type: "literal", value: this.format(v, unit) }]; }
			resolvedOptions() { return Object.assign({ locale, numberingSystem: "latn" }, this._o); }
			static supportedLocalesOf() { return supportedLocalesOf(); }
		}

		class ListFormat {
			constructor(loc, opts) { this._o = Object.assign({ type: "conjunction", style: "long" }, opts || {}); }
			format(list) {
				const a = Array.from(list, String);
				const word = this._o.type === "disjunction" ? "or" : "and";
				if (a.length < 2) return a.join("");
				if (a.length === 2) return a[0] + " " + word + " " + a[1];
				return a.slice(0, -1).join(", ") + ", " + word + " " + a[a.length - 1];
			}
			static supportedLocalesOf() { return supportedLocalesOf(); }
		}

		class Segmenter {
			constructor(loc, opts) { this._o = Object.assign({ granularity: "grapheme" }, opts || {}); }
			segment(str) {
				str = String(str);
				const g = this._o.granularity;
				const re = g === "word" ? /\w+|\s+|[^\w\s]/gu : g === "sentence" ? /[^.!?]+[.!?]*\s*/g : /./gsu;
				const segs = [];
				let m;
				while ((m = re.exec(str)) !== null) segs.push({ segment: m[0], index: m.index, input: str, isWordLike: g === "word" ? /^\w/.test(m[0]) : undefined });
				return { [Symbol.iterator]() { return segs[Symbol.iterator](); }, containing(i) { return segs.find(s => i >= s.index && i < s.index + s.segment.length); } };
			}
			static supportedLocalesOf() { return supportedLocalesOf(); }
		}

		class Locale {
			constructor(tag) { this.baseName = String(tag || locale); [this.language, this.region] = this.baseName.split("-"); }
			toString() { return this.baseName; }
			maximize() { return this; }
			minimize() { return this; }
		}

		class DisplayNames {
			constructor(loc, opts) { this._o = opts || {}; }
			of(code) { return String(code); }
		}

		return {
			NumberFormat, DateTimeFormat, Collator, PluralRules, RelativeTimeFormat, ListFormat, Segmenter, Locale, DisplayNames,
			getCanonicalLocales: l => (l === undefined ? [] : Array.isArray(l) ? l : [l]).map(String),
			supportedValuesOf: () => [],
		};
	})();
	// the locale strings of numbers are of Intl.NumberFormat, as in
	// browsers: goja took the locale as a radix ((1234).toLocaleString("en-US")
	// threw a RangeError, which broke the pull request list of GitHub)
	Object.defineProperty(Number.prototype, "toLocaleString", {
		value: function toLocaleString(locales, options) { return new Intl.NumberFormat(locales, options).format(Number(this)); },
		writable: true, configurable: true,
	});
	// and those of dates of Intl.DateTimeFormat, with its time zones (goja
	// had only the local one), with the fields that browsers add when none
	// of those of the kind are given (as ToDateTimeOptions)
	{
		const dateFields = ["weekday", "year", "month", "day"], timeFields = ["dayPeriod", "hour", "minute", "second", "fractionalSecondDigits"];
		const define = (name, required, defaults) => Object.defineProperty(Date.prototype, name, {
			value: function (locales, options) {
				if (isNaN(this.valueOf())) return "Invalid Date";
				const o = Object.assign({}, options || {});
				const check = required === "date" ? dateFields : required === "time" ? timeFields : dateFields.concat(timeFields);
				if (!check.some(f => o[f] !== undefined) && o.dateStyle === undefined && o.timeStyle === undefined) {
					if (defaults !== "time") Object.assign(o, { year: "numeric", month: "numeric", day: "numeric" });
					if (defaults !== "date") Object.assign(o, { hour: "numeric", minute: "2-digit", second: "2-digit" });
				}
				return new Intl.DateTimeFormat(locales, o).format(this);
			},
			writable: true, configurable: true,
		});
		define("toLocaleString", "any", "all");
		define("toLocaleDateString", "date", "date");
		define("toLocaleTimeString", "time", "time");
	}

	// ---- MessageChannel ----

	// MessagePort sends messages to the other port of its channel, in
	// tasks (as React's scheduler yields with them).
	// A port can be transferred to another engine (see ports.go): its
	// partner then posts to the end of the port there (_remote).
	class MessagePort extends EventTarget {
		constructor() { super(); this._other = null; this._remote = 0; this._closed = false; this.onmessage = null; }
		// postMessage posts the given message to the entangled port, with
		// the ports of the given transfer list (an array, or the transfer
		// of options), which move with it (as Google replies to the
		// messages of its account menu through the port of each message)
		postMessage(data, transfer) {
			if (this._closed) return;
			const ports = (Array.isArray(transfer) ? transfer : (transfer && transfer.transfer) || []).filter(p => p instanceof MessagePort);
			if (this._remote) {
				D.portPost(this._remote, cloneJSON(data), transferIDs(ports));
				return;
			}
			const to = this._other;
			if (!to) return;
			setTimer(() => to._deliver(data, ports), 0, [], false);
		}
		_deliver(data, ports) {
			if (this._closed) {
				// a message that was on its way to a port that has moved to
				// another engine follows it there, as in browsers
				const via = this._movedVia;
				if (via && via._remote) D.portPost(via._remote, cloneJSON(data), transferIDs(ports));
				return;
			}
			const ev = new MessageEvent("message", { data, ports: ports || [] });
			if (typeof this.onmessage === "function") {
				try { this.onmessage(ev); } catch (e) { reportError(e); }
			}
			this.dispatchEvent(ev);
		}
		start() {}
		close() { this._closed = true; }
	}
	const localPorts = new Map(); // the ports that are linked to other engines, by their numbers
	let portCount = 0;
	const portID = p => { if (!p._id) { p._id = ++portCount; localPorts.set(p._id, p); } return p._id; };
	// transferIDs returns the numbers of the partners of the ports in the
	// given transfer list of a message to another engine (see ports.go),
	// which are moved there, and are closed here.
	function transferIDs(transfer) {
		const ids = [];
		for (const p of transfer || []) {
			if (!(p instanceof MessagePort) || !p._other) continue;
			const q = p._other;
			p._other = null;
			p._closed = true;
			p._movedVia = q;
			q._other = null;
			ids.push(portID(q));
		}
		detachBuffers(transfer);
		return ids;
	}
	// receivedPorts returns the ports of the given pairs of ends of a
	// message from another engine, which are made here.
	const receivedPorts = pairs => (pairs || []).map(([partner, end]) => {
		const p = new MessagePort();
		p._remote = partner;
		D.portBind(end, portID(p));
		return p;
	});
	D.linkPort = function (id, end) { const q = localPorts.get(id); if (q) q._remote = end; };
	D.portMessage = function (id, data, pairs) {
		const p = localPorts.get(id);
		if (!p) return;
		let v = null;
		try { v = cloneDecode(JSON.parse(data)); } catch (e) { }
		p._deliver(v, receivedPorts(pairs));
	};
	class MessageChannel {
		constructor() {
			this.port1 = new MessagePort();
			this.port2 = new MessagePort();
			this.port1._other = this.port2;
			this.port2._other = this.port1;
		}
	}
	class MediaError {
		constructor(code, message) { this.code = code; this.message = message || ""; }
	}
	Object.assign(MediaError, { MEDIA_ERR_ABORTED: 1, MEDIA_ERR_NETWORK: 2, MEDIA_ERR_DECODE: 3, MEDIA_ERR_SRC_NOT_SUPPORTED: 4 });

	const waiting = new Map(); // name -> resolve functions of whenDefined
	const customElements = {
		define(name, cls) {
			name = String(name).toLowerCase();
			if (registry.has(name)) throw domException("NotSupportedError", "the name has already been used: " + name);
			const observed = Array.isArray(cls.observedAttributes) ? cls.observedAttributes.map(String) : [];
			registry.set(name, { cls, observed });
			definedNames.set(cls, name);
			for (const id of customIn(D.doc())) if (D.name(id) === name) upgrade(wrap(id));
			for (const r of waiting.get(name) || []) r(cls);
			waiting.delete(name);
		},
		get(name) { const d = registry.get(String(name).toLowerCase()); return d ? d.cls : undefined; },
		getName(cls) { return definedNames.get(cls) || null; },
		whenDefined(name) {
			name = String(name).toLowerCase();
			if (registry.has(name)) return Promise.resolve(registry.get(name).cls);
			return new Promise(r => { if (!waiting.has(name)) waiting.set(name, []); waiting.get(name).push(r); });
		},
		upgrade(root) { if (root && root[ID]) for (const id of customIn(root[ID])) upgrade(wrap(id)); },
	};

	const t0 = Date.now();
	const performance = {
		now() { return Date.now() - t0; },
		timeOrigin: t0,
		mark() {}, measure() {}, clearMarks() {}, clearMeasures() {}, clearResourceTimings() {}, setResourceTimingBufferSize() {},
		getEntries() { return []; }, getEntriesByType() { return []; }, getEntriesByName() { return []; },
		timing: { navigationStart: t0 },
		navigation: { type: 0 },
	};

	// subtle has the digests of data (as Google signs the requests of its
	// APIs with), but no keys, encryption or signatures
	const subtle = {
		digest(alg, data) {
			const name = typeof alg === "string" ? alg : alg && alg.name;
			const d = D.digest(String(name || ""), data);
			return d ? Promise.resolve(d) : Promise.reject(domException("NotSupportedError", "Unrecognized algorithm name"));
		},
	};
	for (const m of ["encrypt", "decrypt", "sign", "verify", "generateKey", "deriveKey", "deriveBits", "importKey", "exportKey", "wrapKey", "unwrapKey"]) {
		subtle[m] = () => Promise.reject(domException("NotSupportedError", "The operation is not supported"));
	}
	const crypto = {
		subtle,
		getRandomValues(a) {
			if (!ArrayBuffer.isView(a) || a instanceof DataView || a instanceof Float32Array || a instanceof Float64Array) throw domException("TypeMismatchError", "the argument is not an array of integers");
			if (a.byteLength > 65536) throw domException("QuotaExceededError", "at most 65536 random bytes can be gotten at once");
			D.randomBytes(a.buffer, a.byteOffset, a.byteLength);
			return a;
		},
		randomUUID() {
			const b = crypto.getRandomValues(new Uint8Array(16));
			b[6] = b[6] & 0x0f | 0x40; b[8] = b[8] & 0x3f | 0x80;
			const h = Array.from(b, x => (x + 256).toString(16).slice(1)).join("");
			return [h.slice(0, 8), h.slice(8, 12), h.slice(12, 16), h.slice(16, 20), h.slice(20)].join("-");
		},
	};

	// Function compiles code that goja does not support (as async
	// generators, which pages test for) rewritten by esbuild.
	const OrigFunction = Function;
	const FunctionProxy = function Function(...args) { return makeFunction(args); };
	FunctionProxy.prototype = OrigFunction.prototype;
	function makeFunction(args) {
		try {
			return Reflect.construct(OrigFunction, args);
		} catch (e) {
			if (!(e instanceof SyntaxError)) throw e;
			const params = args.slice(0, -1).map(String).join(",");
			const body = args.length ? String(args[args.length - 1]) : "";
			const code = D.lower("(function anonymous(" + params + "\n) {\n" + body + "\n})");
			if (code === null) throw e;
			return (0, eval)(code);
		}
	}

	// ---- instanceof with proxies of functions ----

	// The instanceof of goja throws for a proxy of a function (as of URL
	// or Request, which scripts wrap to watch them), where browsers use
	// Function.prototype[Symbol.hasInstance] of its target (as the
	// getRequestURL of the bot checks of DataDome does for every fetch,
	// which failed). The proxies of functions get it from a get trap that
	// gives it for the target, which is all that instanceof gets from them
	// (Function.prototype[Symbol.hasInstance] cannot be replaced).
	{
		const NativeProxy = Proxy;
		const nativeRevocable = Proxy.revocable; // (defined on the wrapper below, which is the native one's)
		const fnHasInstance = Function.prototype[Symbol.hasInstance];
		// handlerFor returns the handler of a proxy of the given target
		// with the given handler.
		const handlerFor = (target, handler) => {
			if (typeof target !== "function" || handler === null || typeof handler !== "object") return handler;
			const h = Object.create(handler); // (its other traps are the handler's)
			h.get = function (t, k, r) {
				const v = typeof handler.get === "function" ? handler.get.call(handler, t, k, r) : Reflect.get(t, k, r);
				if (k === Symbol.hasInstance && v === fnHasInstance) return function (o) { return fnHasInstance.call(t, o); };
				return v;
			};
			return h;
		};
		const WrappedProxy = new NativeProxy(NativeProxy, {
			construct(T, args, nt) { return Reflect.construct(T, [args[0], handlerFor(args[0], args[1])], nt === WrappedProxy ? T : nt); },
		});
		Object.defineProperty(WrappedProxy, "revocable", {
			value: function revocable(target, handler) { return nativeRevocable(target, handlerFor(target, handler)); },
			writable: true, configurable: true,
		});
		Object.defineProperty(g, "Proxy", { value: WrappedProxy, writable: true, configurable: true, enumerable: false });
	}

	// ---- the windows of frames (see frames.go) ----

	// cloneJSON returns the given message as JSON, as it is copied to the
	// window or worker that it is posted to (see cloneDecode), as for the
	// structured clone of browsers: with its array buffers, typed arrays,
	// dates, regular expressions, maps, sets, undefined values, and
	// numbers that JSON has not.
	const cloneError = () => new DOMException("could not be cloned", "DataCloneError");
	// The objects, arrays, maps, and sets of a message are numbered as they
	// are first encoded (in seen), and those that are in it again (as in a
	// cycle, which overflowed the stack, as for a message of npr.org) are
	// references to them ($c "ref"), which cloneDecode makes the same
	// objects (in refs, in the same order).
	function cloneEncode(v, seen) {
		switch (typeof v) {
			case "undefined": return { $c: "u" };
			case "bigint": return { $c: "b", v: String(v) };
			case "number": return isFinite(v) && !Object.is(v, -0) ? v : { $c: "n", v: String(v) };
			case "function": case "symbol": throw cloneError();
			case "object": break;
			default: return v;
		}
		if (v === null) return v;
		if (v instanceof ArrayBuffer) return { $c: "ab", v: Array.from(new Uint8Array(v)) };
		if (ArrayBuffer.isView(v)) return { $c: "ta", t: v.constructor.name, v: Array.from(new Uint8Array(v.buffer, v.byteOffset, v.byteLength)) };
		if (v instanceof Date) return { $c: "d", v: v.getTime() };
		if (v instanceof RegExp) return { $c: "r", s: v.source, f: v.flags };
		if (v instanceof Error) return { $c: "e", n: v.name, m: v.message };
		if (v instanceof Boolean || v instanceof Number || v instanceof String) return { $c: "w", v: cloneEncode(v.valueOf()) };
		if (v instanceof Blob) return { $c: "bl", t: v.type, v: D.base64(v._data), n: v.name, d: v.lastModified };
		if (v instanceof ImageData) return { $c: "id", w: v.width, h: v.height, v: D.base64(v.data) };
		if (v instanceof Node) throw cloneError();
		seen = seen || new Map();
		if (seen.has(v)) return { $c: "ref", i: seen.get(v) };
		seen.set(v, seen.size);
		const enc = x => cloneEncode(x, seen);
		if (v instanceof Map) return { $c: "m", v: Array.from(v, ([k, x]) => [enc(k), enc(x)]) };
		if (v instanceof Set) return { $c: "s", v: Array.from(v, x => enc(x)) };
		if (Array.isArray(v)) return Array.from(v, x => enc(x));
		const o = {};
		for (const k of Object.keys(v)) o[k] = enc(v[k]);
		return "$c" in o ? { $c: "o", v: o } : o;
	}
	function cloneDecode(v, refs) {
		if (v === null || typeof v !== "object") return v;
		refs = refs || [];
		const dec = x => cloneDecode(x, refs);
		if (Array.isArray(v)) {
			const r = [];
			refs.push(r);
			for (const x of v) r.push(dec(x));
			return r;
		}
		const decodeObject = o => {
			const r = {};
			refs.push(r);
			for (const k of Object.keys(o)) r[k] = dec(o[k]);
			return r;
		};
		switch (v.$c) {
			case undefined: return decodeObject(v);
			case "u": return undefined;
			case "b": return BigInt(v.v);
			case "n": return Number(v.v);
			case "ab": return new Uint8Array(v.v).buffer;
			case "ta": {
				const buf = new Uint8Array(v.v).buffer;
				if (v.t === "DataView") return new DataView(buf);
				const C = g[v.t] || Uint8Array;
				return new C(buf, 0, buf.byteLength / (C.BYTES_PER_ELEMENT || 1));
			}
			case "d": return new Date(v.v);
			case "w": return Object(cloneDecode(v.v));
			case "bl": {
				const b = decodeBase64(v.v);
				return v.n === undefined ? new Blob([b], { type: v.t }) : new File([b], v.n, { type: v.t, lastModified: v.d });
			}
			case "id": return new ImageData(new Uint8ClampedArray(decodeBase64(v.v).buffer), v.w, v.h);
			case "r": return new RegExp(v.s, v.f);
			case "m": {
				const m = new Map();
				refs.push(m);
				for (const [k, x] of v.v) m.set(dec(k), dec(x));
				return m;
			}
			case "s": {
				const set = new Set();
				refs.push(set);
				for (const x of v.v) set.add(dec(x));
				return set;
			}
			case "e": { const C = g[v.n] || Error; const e = new C(v.m); return e; }
			case "ref": return refs[v.i];
			case "o": return decodeObject(v.v);
		}
		return decodeObject(v);
	}
	const decodeBase64 = s => { const b = D.atob(s), a = new Uint8Array(b.length); for (let i = 0; i < b.length; i++) a[i] = b.charCodeAt(i); return a; };
	const cloneJSON = v => JSON.stringify(cloneEncode(v));

	// cloneValue returns a copy of the given value, as structuredClone does.
	// (Messages to other engines are copied as JSON, by cloneJSON.)
	const errorNames = ["EvalError", "RangeError", "ReferenceError", "SyntaxError", "TypeError", "URIError"];
	function cloneValue(v, seen) {
		if (typeof v === "function" || typeof v === "symbol") throw cloneError();
		if (typeof v !== "object" || v === null) return v;
		if (seen.has(v)) return seen.get(v);
		const as = c => { seen.set(v, c); return c; };
		const copy = x => cloneValue(x, seen);
		if (v instanceof ArrayBuffer) {
			if (v.detached) throw cloneError();
			return as(v.resizable ? copyResizable(v) : v.slice(0));
		}
		if (ArrayBuffer.isView(v)) {
			const buf = copy(v.buffer);
			return as(new v.constructor(buf, v.byteOffset, v instanceof DataView ? v.byteLength : v.length));
		}
		if (v instanceof Date) return as(new Date(v.getTime()));
		if (v instanceof RegExp) return as(new RegExp(v.source, v.flags));
		if (v instanceof Boolean || v instanceof Number || v instanceof String || v instanceof BigInt) return as(Object(v.valueOf()));
		if (v instanceof DOMException) return as(new DOMException(v.message, v.name));
		if (v instanceof Error) {
			const e = Object.create((errorNames.includes(v.name) ? g[v.name] : Error).prototype);
			const c = as(new e.constructor(v.message));
			for (const k of ["stack", "cause"]) if (Object.hasOwn(v, k)) Object.defineProperty(c, k, { value: copy(v[k]), writable: true, configurable: true });
			return c;
		}
		if (v instanceof File) return as(new File([v], v.name, { type: v.type, lastModified: v.lastModified }));
		if (v instanceof Blob) return as(new Blob([v], { type: v.type }));
		if (v instanceof FileList) { const c = as(new FileList()); for (const f of v) c.push(copy(f)); return c; }
		if (v instanceof ImageData) return as(new ImageData(new Uint8ClampedArray(v.data), v.width, v.height));
		if (v instanceof DOMRect) return as(new DOMRect(v.x, v.y, v.width, v.height));
		if (v instanceof Node || v instanceof EventTarget || v instanceof Promise || v instanceof WeakMap || v instanceof WeakSet || v instanceof WeakRef) throw cloneError();
		if (v instanceof Map) { const c = as(new Map()); for (const [k, x] of Array.from(v)) c.set(copy(k), copy(x)); return c; }
		if (v instanceof Set) { const c = as(new Set()); for (const x of Array.from(v)) c.add(copy(x)); return c; }
		const c = as(Array.isArray(v) ? new Array(v.length) : {});
		for (const k of Object.keys(v)) {
			if (Object.hasOwn(v, k)) Object.defineProperty(c, k, { value: copy(v[k]), writable: true, enumerable: true, configurable: true });
		}
		return c;
	}
	function copyResizable(b) {
		const c = new ArrayBuffer(b.byteLength, { maxByteLength: b.maxByteLength });
		new Uint8Array(c).set(new Uint8Array(b));
		return c;
	}

	// detachBuffers detaches the array buffers in a transfer list, whose
	// data is then only that of the receiver.
	function detachBuffers(transfer) {
		for (const b of transfer || []) if (b instanceof ArrayBuffer && !b.detached) b.transfer();
	}
	function checkTransfer(transfer) {
		const seen = new Set();
		for (const b of transfer || []) {
			if (seen.has(b) || b instanceof ArrayBuffer && b.detached || !(b instanceof ArrayBuffer || b instanceof MessagePort || b instanceof ImageBitmap || b instanceof EventTarget || b instanceof ReadableStream || b instanceof WritableStream || b instanceof TransformStream)) {
				throw cloneError();
			}
			seen.add(b);
		}
	}
	// targetOrigin returns the target origin of the options of postMessage
	// (a string, or an object with targetOrigin), "/" by default.
	const targetOrigin = o => { const t = o !== null && typeof o === "object" ? o.targetOrigin : o; return t === undefined ? "/" : String(t); };
	// transferOf returns the transfer list of postMessage of a window: of
	// its options (its second argument, an object, of which an array is
	// one, as in browsers: reCAPTCHA posts its worker setup with
	// postMessage(data, [port]) in windows too, which is posted without the
	// port, and it took its own port as that of its frame), or its third
	// argument. Workers and ports take a transfer list as their second.
	const transferOf = (o, transfer) => o !== null && typeof o === "object" ? o.transfer : transfer;
	const transferList = t => Array.isArray(t) ? t : t !== null && typeof t === "object" ? t.transfer : undefined;
	const proxies = new Map(); // the window proxies, by their number
	// windowProxy returns the window of the given number (see
	// Engine.windowID): null for none, this window for 0, and otherwise a
	// proxy of another window, which can post messages to it.
	// Window is the class of windows: the global object and the proxies of
	// the windows of other frames are its instances (GitHub checks for
	// instanceof Window, which was not defined).
	class Window extends EventTarget {
		constructor() { super(); throw new TypeError("Illegal constructor"); }
		static [Symbol.hasInstance](o) { return o === g || windowProxies.has(o); }
	}
	const windowProxies = new WeakSet();
	function windowProxy(id) {
		if (id < 0) return null;
		if (id === 0) return g;
		let p = proxies.get(id);
		if (p) return p;
		const base = {
			postMessage(data, opts, transfer) { D.postTo(id, cloneJSON(data), targetOrigin(opts), transferIDs(transferOf(opts, transfer))); },
			get closed() { return D.windowClosed(id); },
			get parent() { return windowProxy(D.windowRel(id, "parent")); },
			get top() { return windowProxy(D.windowRel(id, "top")); },
			get window() { return p; }, get self() { return p; }, get frames() { return p; },
			get length() { return D.windowLength(id); },
			focus() {}, blur() {}, close() {},
		};
		// the windows of its frames by their names and indexes (as
		// reCAPTCHA gets the window of its checkbox by parent.frames[name])
		p = new Proxy(base, {
			get(t, k, r) {
				if (typeof k !== "string" || k in t) return Reflect.get(t, k, r);
				const w = windowProxy(D.windowFrame(id, k));
				if (!w && traceGlobal) D.log("debug", "missing: frame " + JSON.stringify(k) + " of another window (frames: " + D.windowFrameNames(id) + ")");
				return w || undefined;
			},
		});
		windowProxies.add(p);
		proxies.set(id, p);
		return p;
	}

	// The windows of the frames without a page of their own (with no src,
	// or about:blank), which are of the same origin as this one, so that
	// scripts use them directly: Cloudflare's challenge runs code with the
	// eval of such a window (and waited forever when it had none), and
	// editors write to their documents. A blank window has a document of
	// its own (not rendered), and otherwise the properties of this window
	// (its constructors and eval, which in browsers are of a realm of its
	// own).
	const blankWindows = new WeakMap(); // by their iframe elements
	function isBlankFrame(el) {
		const src = (el.getAttribute("src") || "").trim();
		return el.isConnected && (src === "" || src === "about:blank");
	}
	function blankWindow(el) {
		let w = blankWindows.get(el);
		if (w) return w;
		const doc = wrap(D.parseDocument("<!DOCTYPE html><html><head></head><body></body></html>"));
		const events = new EventTarget();
		const loc = {
			href: "about:blank", protocol: "about:", host: "", hostname: "", port: "", pathname: "blank",
			search: "", hash: "", get origin() { return location.origin; },
			assign() {}, replace() {}, reload() {}, toString() { return "about:blank"; },
		};
		const own = {
			get window() { return w; }, get self() { return w; }, get frames() { return w; }, get globalThis() { return w; },
			get parent() { return g; }, get top() { return g.top; }, get frameElement() { return el; },
			get document() { return doc; }, get location() { return loc; }, get origin() { return location.origin; },
			get closed() { return !el.isConnected; }, get name() { return el.getAttribute("name") || ""; },
			length: 0, opener: null,
			addEventListener: (...a) => events.addEventListener(...a),
			removeEventListener: (...a) => events.removeEventListener(...a),
			dispatchEvent: e => events.dispatchEvent(e),
			postMessage(data) {
				const v = cloneDecode(JSON.parse(cloneJSON(data)));
				setTimer(() => events.dispatchEvent(new MessageEvent("message", { data: v, origin: location.origin, source: g })), 0, [], false);
			},
		};
		w = new Proxy(own, {
			get(t, k) { return k in t ? t[k] : g[k]; },
			set(t, k, v) { try { t[k] = v; } catch (e) {} return true; },
			has(t, k) { return k in t || k in g; },
		});
		windowProxies.add(w);
		blankWindows.set(el, w);
		return w;
	}

	// ---- workers (see worker.go) ----

	const workers = new Map(); // the Worker objects, by their numbers
	let workerCount = 0;
	class Worker extends EventTarget {
		constructor(url, opts) {
			super();
			const id = ++workerCount;
			Object.defineProperty(this, "_id", { value: id });
			workers.set(id, this);
			D.newWorker(id, String(url));
		}
		postMessage(data, transfer) { D.postToWorker(this._id, cloneJSON(data), transferIDs(transferList(transfer))); }
		terminate() { D.terminateWorker(this._id); workers.delete(this._id); }
	}
	defineSimpleHandlers(Worker, ["message", "error", "messageerror"]);

	// ---- the global object (window) ----

	const props = {
		window: g, self: g, frames: g, opener: null, frameElement: null, closed: false,
		NodeList, HTMLCollection, ShadowRoot, CSSStyleSheet, Intl,
		CSSRule, CSSRuleList, CSSStyleRule, CSSGroupingRule, CSSConditionRule, CSSMediaRule, CSSSupportsRule, CSSContainerRule, CSSLayerBlockRule,
		CSSImportRule, CSSFontFaceRule, CSSPageRule, CSSKeyframesRule, CSSKeyframeRule, CSSNamespaceRule, CSSCharsetRule, MessageChannel, MessagePort, MediaError, Worker,
		MediaSource, SourceBuffer, SourceBufferList,
		TextTrack, TextTrackList: TrackList, AudioTrackList: TrackList, VideoTrackList: TrackList,
		document, location, history, navigation, navigator, Navigation, NavigationHistoryEntry,
		screenX: 0, screenY: 0, screenLeft: 0, screenTop: 0,
		screen: { width: 1920, height: 1080, availWidth: 1920, availHeight: 1080, availTop: 0, availLeft: 0, colorDepth: 24, pixelDepth: 24, orientation: {
			// (with lock and unlock, which the video player of nytimes.com
			// binds as it loads, which stopped it)
			type: "landscape-primary", angle: 0, onchange: null,
			lock() { return Promise.reject(domException("NotSupportedError", "screen orientation locking is not supported")); },
			unlock() {}, addEventListener() {}, removeEventListener() {}, dispatchEvent() { return true; },
		} },
		localStorage: storageProxy("local"), sessionStorage: storageProxy("session"),
		performance, crypto, customElements,
		status: "", isSecureContext: true, BroadcastChannel,
		OffscreenCanvas, CanvasRenderingContext2D, OffscreenCanvasRenderingContext2D, CanvasGradient, CanvasPattern, TextMetrics, Path2D, ImageData, ImageBitmap,
		DOMMatrix, DOMMatrixReadOnly, WebKitCSSMatrix: DOMMatrix, DOMPoint, DOMPointReadOnly,
		DOMImplementation, NamedNodeMap, ElementInternals, CustomStateSet, ValidityState,
		Node, Element, HTMLElement, Text, Comment, CDATASection, ProcessingInstruction, CharacterData, Document, HTMLDocument, XMLDocument, DocumentFragment, DocumentType, AbstractRange, StaticRange, Range, Window,
		HTMLAnchorElement, HTMLAreaElement, HTMLImageElement, HTMLScriptElement, HTMLLinkElement, HTMLStyleElement,
		HTMLMetaElement, HTMLBaseElement, HTMLIFrameElement, HTMLInputElement, HTMLTextAreaElement, HTMLSelectElement,
		HTMLOptionElement, HTMLButtonElement, HTMLFormElement, HTMLTemplateElement, HTMLCanvasElement, HTMLMediaElement,
		HTMLVideoElement, HTMLAudioElement, HTMLDirectoryElement, HTMLMarqueeElement, HTMLFrameSetElement, HTMLFrameElement, HTMLDetailsElement, HTMLDialogElement,
		HTMLDivElement, HTMLSpanElement, HTMLParagraphElement, HTMLHeadingElement, HTMLUListElement, HTMLOListElement,
		HTMLLIElement, HTMLTableElement, HTMLTableRowElement, HTMLTableCellElement, HTMLHtmlElement, HTMLHeadElement,
		HTMLBodyElement, HTMLPreElement, HTMLBRElement, HTMLHRElement, HTMLFieldSetElement, HTMLUnknownElement,
		Attr, HTMLOptGroupElement, HTMLLabelElement, HTMLLegendElement, HTMLProgressElement, HTMLMeterElement, HTMLOutputElement,
		HTMLSourceElement, HTMLPictureElement, HTMLTrackElement, HTMLTimeElement, HTMLDataElement, HTMLDataListElement,
		HTMLMapElement, HTMLQuoteElement, HTMLModElement, HTMLTableSectionElement, HTMLTableCaptionElement, HTMLTableColElement,
		HTMLTitleElement, HTMLMenuElement, HTMLDListElement, HTMLEmbedElement, HTMLObjectElement, HTMLParamElement,
		HTMLSlotElement, HTMLFontElement, SVGElement, SVGSVGElement,
		EventTarget, Event, CustomEvent, UIEvent, MouseEvent, PointerEvent, KeyboardEvent, FocusEvent, InputEvent,
		WheelEvent, ErrorEvent, MessageEvent, ProgressEvent, PopStateEvent, HashChangeEvent, SubmitEvent, History,
		AnimationEvent, TransitionEvent, TouchEvent,
		DOMTokenList, CSSStyleDeclaration, DOMRect, DOMRectReadOnly: DOMRect, Location, MediaQueryList, MediaQueryListEvent,
		URL, URLSearchParams, Headers, Request, Response, WebSocket, CloseEvent, XMLHttpRequest, XMLHttpRequestUpload, Blob, File, FileList, FileReader, FormData,
		AbortController, AbortSignal, TextEncoder, TextDecoder, DOMParser, XMLSerializer,
		ReadableStream, ReadableStreamDefaultReader, ReadableStreamDefaultController, CountQueuingStrategy, ByteLengthQueuingStrategy,
		WritableStream, WritableStreamDefaultWriter, WritableStreamDefaultController,
		TransformStream, TransformStreamDefaultController, TextEncoderStream, TextDecoderStream,
		MutationObserver, MutationRecord, IntersectionObserver, IntersectionObserverEntry, ResizeObserver, PerformanceObserver,
		fetch,
		Function: FunctionProxy,
		__dynamicImport: dynamicImport,
		__defineModule: defineModule,
		__importModule: importModule,
		NodeFilter: { SHOW_ALL: 0xFFFFFFFF, SHOW_ELEMENT: 1, SHOW_TEXT: 4, SHOW_COMMENT: 128, FILTER_ACCEPT: 1, FILTER_REJECT: 2, FILTER_SKIP: 3 },
		DOMException,
		CSS: { supports() { return false; }, escape: cssEscape },
		Image: function Image(w, h) { const i = document.createElement("img"); if (w !== undefined) i.width = w; if (h !== undefined) i.height = h; return i; },
		Option: function Option(text, value, def, sel) { const o = document.createElement("option"); if (text !== undefined) o.text = text; if (value !== undefined) o.value = value; if (sel) o.selected = true; return o; },
		// (an audio element with the given source, preloaded, as in browsers)
		Audio: function Audio(src) {
			const a = document.createElement("audio");
			a.setAttribute("preload", "auto");
			if (src !== undefined) a.src = src;
			return a;
		},
		setTimeout(fn, ms, ...args) { return setTimer(fn, ms, args, false); },
		setInterval(fn, ms, ...args) { return setTimer(fn, ms, args, true); },
		clearTimeout: clearTimer,
		clearInterval: clearTimer,
		// (at the next frame of 60 per second, not a frame after it is called,
		// which the time that the last one took would add to)
		requestAnimationFrame(fn) {
			const now = performance.now(), frame = 1000 / 60;
			return setTimer(() => fn(performance.now()), Math.max(1, frame - now % frame), [], false);
		},
		cancelAnimationFrame: clearTimer,
		requestIdleCallback(fn) { return setTimer(() => fn({ didTimeout: false, timeRemaining: () => 10 }), 1, [], false); },
		cancelIdleCallback: clearTimer,
		queueMicrotask(fn) { promiseThen.call(resolvedPromise, () => { try { fn(); } catch (e) { reportError(e); } }); },
		// (with its maps, sets, dates, typed arrays, and cycles, as for
		// messages: Amazon's ad script on nytimes.com cloned a map, which
		// became an object without forEach)
		structuredClone(v, opts) {
			needArgs(arguments, 1);
			const transfer = Array.from(opts && opts.transfer || []);
			checkTransfer(transfer);
			const seen = new Map();
			for (const b of transfer) if (!(b instanceof ArrayBuffer)) seen.set(b, b);
			const c = cloneValue(v, seen);
			detachBuffers(transfer);
			return c;
		},
		reportError,
		atob(s) { return D.atob(String(s)); },
		btoa(s) { return D.btoa(String(s)); },
		matchMedia(q) { return new MediaQueryList(q); },
		createImageBitmap,
		getComputedStyle,
		getSelection() { return { rangeCount: 0, isCollapsed: true, toString() { return ""; }, removeAllRanges() {}, addRange() {}, getRangeAt() { return document.createRange(); }, collapse() {} }; },
		alert(m) { D.log("info", "alert: " + m); },
		confirm(m) { D.log("info", "confirm: " + m); return false; },
		prompt(m) { D.log("info", "prompt: " + m); return null; },
		print() {},
		open(u) { if (u) navigate(String(u), false); return null; },
		close() {},
		focus() {},
		blur() {},
		stop() {},
		postMessage(data, opts, transfer) { D.postTo(0, cloneJSON(data), targetOrigin(opts), transferIDs(transferOf(opts, transfer))); },
		scrollTo() {}, scrollBy() {}, scroll() {},
		addEventListener: EventTarget.prototype.addEventListener,
		removeEventListener: EventTarget.prototype.removeEventListener,
		dispatchEvent: EventTarget.prototype.dispatchEvent,
	};
	if (!Array.fromAsync) {
		Object.defineProperty(Array, "fromAsync", { writable: true, configurable: true, value: async function fromAsync(items, map, thisArg) {
			if (map !== undefined && typeof map !== "function") throw new TypeError("the mapping is not a function");
			const C = typeof this === "function" && this.prototype ? this : Array;
			const next = async (a, x, i) => Object.defineProperty(a, i, { value: map ? await map.call(thisArg, await x, i) : await x, writable: true, enumerable: true, configurable: true });
			let i = 0, a;
			if (items[Symbol.asyncIterator] || items[Symbol.iterator]) {
				a = new C();
				if (items[Symbol.asyncIterator]) for await (const x of items) await next(a, x, i++);
				else for (const x of items) await next(a, x, i++);
			} else {
				const n = Math.max(Math.min(Math.trunc(Number(items.length)) || 0, Number.MAX_SAFE_INTEGER), 0);
				a = new C(n);
				for (; i < n; i++) await next(a, items[i], i);
			}
			a.length = i;
			return a;
		} });
	}
	props.Image.prototype = HTMLImageElement.prototype;
	props.Option.prototype = HTMLOptionElement.prototype;
	props.Audio.prototype = HTMLAudioElement.prototype;
	// the classes have their names, and the members that they define are
	// enumerable, as those of browsers
	for (const k of Object.keys(props)) {
		const cls = props[k], p = typeof cls === "function" && /^[A-Z]/.test(k) && k !== "Function" ? cls.prototype : null;
		if (!p || Object.hasOwn(p, Symbol.toStringTag)) continue;
		Object.defineProperty(cls, "name", { value: k, configurable: true });
		Object.defineProperty(p, Symbol.toStringTag, { value: k, configurable: true });
		for (const m of Object.getOwnPropertyNames(p)) {
			if (m === "constructor" || m[0] === "_") continue;
			const d = Object.getOwnPropertyDescriptor(p, m);
			if (!d.enumerable && d.configurable) { d.enumerable = true; Object.defineProperty(p, m, d); }
		}
	}
	for (const k of Object.keys(props)) {
		Object.defineProperty(g, k, { value: props[k], writable: true, configurable: true, enumerable: false });
	}
	for (const [k, f] of [["innerWidth", 0], ["outerWidth", 0], ["innerHeight", 1], ["outerHeight", 1]]) {
		Object.defineProperty(g, k, { get() { return Math.round(D.viewport()[f]); }, configurable: true });
	}
	for (const [k, f] of [["scrollX", 0], ["pageXOffset", 0], ["scrollY", 1], ["pageYOffset", 1]]) {
		Object.defineProperty(g, k, { get() { return D.scroll()[f]; }, configurable: true });
	}
	// the visual viewport is that of the layout, as there is no pinch zoom
	class VisualViewport extends EventTarget {
		get width() { return innerWidth; }
		get height() { return innerHeight; }
		get offsetLeft() { return 0; }
		get offsetTop() { return 0; }
		get pageLeft() { return g.scrollX; }
		get pageTop() { return g.scrollY; }
		get scale() { return 1; }
	}
	defineHandlers(VisualViewport.prototype);
	g.VisualViewport = VisualViewport;
	const visualViewport = new VisualViewport();
	Object.defineProperty(g, "visualViewport", { value: visualViewport, writable: true, configurable: true, enumerable: true });
	Object.defineProperty(g, "devicePixelRatio", { get() { return D.pixelRatio(); },
		set(v) { Object.defineProperty(g, "devicePixelRatio", { value: v, writable: true, configurable: true }); }, configurable: true }); // (replaceable, as in browsers)
	Object.defineProperty(g, "origin", { get() { return location.origin; }, configurable: true });
	// the window of the page that this one is in a frame of, and the top
	// one (this window if it is not in a frame)
	Object.defineProperty(g, "parent", { get() { return windowProxy(D.windowRel(0, "parent")) || g; }, configurable: true });
	Object.defineProperty(g, "top", { get() { return windowProxy(D.windowRel(0, "top")) || g; }, configurable: true });
	defineHandlers(g);

	const console = {};
	const fmt = args => args.map(a => {
		if (typeof a === "string") return a;
		if (a instanceof Error) return a.stack || String(a);
		if (a instanceof Node) return a.nodeType === 1 ? "<" + a.localName + ">" : a.nodeName;
		try { const s = JSON.stringify(a); return s === undefined ? String(a) : s; } catch (e) { return String(a); }
	}).join(" ");
	for (const [k, level] of [["log", "info"], ["info", "info"], ["debug", "debug"], ["trace", "debug"], ["warn", "warn"], ["error", "error"], ["dir", "info"], ["table", "info"]]) {
		console[k] = (...args) => D.log(level, fmt(args));
	}
	for (const k of ["group", "groupCollapsed", "groupEnd", "time", "timeEnd", "timeLog", "count", "countReset", "clear", "profile", "profileEnd", "timeStamp"]) console[k] = () => {};
	console.assert = (c, ...args) => { if (!c) D.log("error", "Assertion failed: " + fmt(args)); };
	Object.defineProperty(g, "console", { value: console, writable: true, configurable: true });

	// ---- the functions that Go calls ----

	// dispatch dispatches a trusted event from the app (as a click) to the
	// node of the given id, returning whether its default was prevented.
	D.dispatch = function (id, type, init) {
		let t = wrap(id);
		if (!t) return false;
		init = init || {};
		// (the dialog that a click outside of it closes, if it was open before)
		let dismiss = null, outside = false;
		if (type === "click") {
			const modal = topDialog(isModal);
			dismiss = topDialog(d => (d.getAttribute("closedby") || "").toLowerCase() === "any");
			if (modal && !inFlat(modal, t)) {
				// the page is inert under a modal dialog: the click is on its
				// backdrop, and does nothing else
				t = modal;
				outside = true;
			}
			if (dismiss && inFlat(dismiss, t) && !(outside && dismiss === t)) dismiss = null;
		}
		let ev;
		const opts = Object.assign({ bubbles: true, cancelable: true, view: g }, init);
		if (/^pointer/.test(type)) ev = new PointerEvent(type, opts);
		else if (/^(click|dblclick|mouse|contextmenu)/.test(type)) ev = new MouseEvent(type, opts);
		else if (/^key/.test(type)) ev = new KeyboardEvent(type, opts);
		else if (/^(focus|blur)/.test(type)) ev = new FocusEvent(type, Object.assign(opts, { bubbles: type === "focusin" || type === "focusout" }));
		else if (type === "input") ev = new InputEvent(type, opts);
		else if (/^transition/.test(type)) ev = new TransitionEvent(type, Object.assign(opts, { cancelable: false }));
		else if (/^animation/.test(type)) ev = new AnimationEvent(type, Object.assign(opts, { cancelable: false }));
		else ev = new Event(type, opts);
		ev.isTrusted = true;
		if (type === "focus" || type === "focusin") focused = t;
		if (init.value !== undefined && "value" in t && t.type !== "file") values.set(t, String(init.value));
		if (init.checked !== undefined) {
			// a radio button that is checked unchecks the others of its group
			if (init.checked && t.type === "radio") t.checked = true;
			else setCheck(t, !!init.checked);
		}
		t.dispatchEvent(ev);
		if (type === "keydown" && !ev.defaultPrevented && t === focused && editable(t)) typeKey(t, ev);
		if (type === "keydown" && !ev.defaultPrevented && ev.key === "Escape") {
			const d = topDialog(d => {
				const by = (d.getAttribute("closedby") || "").toLowerCase();
				return by === "any" || by === "closerequest" || (isModal(d) && by !== "none");
			});
			if (d) d.requestClose();
		}
		if (dismiss) dismiss.requestClose();
		if (type === "click" && !ev.defaultPrevented && !outside) {
			summaryActivation(t);
			labelActivation(t);
		}
		return ev.defaultPrevented || outside;
	};

	// summaryActivation does the default action of a click on the given
	// target in a summary (not in a link or control in it): it toggles the
	// details of the summary, as in browsers, once, unless a listener
	// prevented the default of the click (as the sidebar of MDN).
	function summaryActivation(t) {
		for (let n = t; n && n.nodeType === 1; n = n.parentNode) {
			const tag = n.localName;
			if (tag === "a" || tag === "button" || tag === "input" || tag === "select" || tag === "textarea" || tag === "label") return;
			if (tag === "summary") {
				const d = n.parentNode;
				if (d && d.localName === "details" && d.querySelector(":scope > summary") === n) {
					d.open = !d.open;
					Promise.resolve().then(() => d.dispatchEvent(new Event("toggle")));
				}
				return;
			}
			if (tag === "details") return;
		}
	}

	// labelActivation does the default action of a click on the given target
	// in a label (not in a link or control in it): it clicks the control of
	// the label, as in browsers (as the hidden checkboxes that the [-]
	// labels of the comments of lobste.rs check, which fold the threads).
	function labelActivation(t) {
		for (let n = t; n && n.nodeType === 1; n = n.parentNode) {
			const tag = n.localName;
			if (tag === "a" || tag === "button" || tag === "input" || tag === "select" || tag === "textarea" || tag === "summary") return;
			if (tag === "label") {
				const c = n.control;
				if (c && c !== t && !c.contains(t) && typeof c.click === "function") c.click();
				return;
			}
		}
	}

	// activate does the default action of the element of the given id
	// after a click on it that was not prevented (as submitting its form
	// for a submit button), or submits its form for a text field (as for
	// Enter, its implicit submission).
	D.activate = function (id) {
		const el = wrap(id);
		if (!el) return;
		const form = el.closest && el.closest("form");
		if (!form) return;
		const t = (el.getAttribute("type") || "").toLowerCase();
		if (el.tagName === "BUTTON" ? (t === "" || t === "submit") : (t === "submit" || t === "image")) form.requestSubmit(el);
		else if (el.tagName === "BUTTON" && t === "reset" || el.tagName === "INPUT" && t === "reset") form.reset();
		else if (el.tagName === "INPUT") form.requestSubmit();
	};

	// state returns the state of the form control of the given id that
	// is not in its attributes: its value and checked state, or null
	// for each that the user or scripts have not changed.
	// hover dispatches the events of the mouse moving from the element of
	// the first id to that of the second (0 for none), as in browsers:
	// pointerout and mouseout on the old one, pointerleave and mouseleave
	// on it and its ancestors that are not around the new one, pointerover
	// and mouseover on the new one, and pointerenter and mouseenter on it
	// and its ancestors that are not around the old one, from the outermost
	// (React makes its onPointerEnter of these, as for the repository grid
	// of github.com).
	// press dispatches the events of a mouse button pressed (down) or
	// released on the given element (see Engine.Press), or released on the
	// element that has the capture of the pointer (see setPointerCapture),
	// which is then released.
	let pressCanceled = false;
	// pointerCapture is the element that has the capture of the pointer,
	// if any (see Element.setPointerCapture), and releaseCapture releases
	// it, with its lostpointercapture event.
	let pointerCapture = null;
	function releaseCapture() {
		const c = pointerCapture;
		if (!c) return;
		pointerCapture = null;
		const e = new PointerEvent("lostpointercapture", { bubbles: true, pointerType: "mouse" });
		e.isTrusted = true;
		c.dispatchEvent(e);
	}
	D.blurFocused = function () { if (focused) focused.blur(); };

	D.press = function (id, down, init) {
		const captured = !down && pointerCapture && pointerCapture.isConnected ? pointerCapture : null;
		const t = captured || wrap(id);
		if (!t) {
			if (!down) releaseCapture();
			return;
		}
		const opts = Object.assign({ bubbles: true, cancelable: true, view: g, pointerType: "mouse" }, init || {}, { composed: true });
		const pe = new PointerEvent(down ? "pointerdown" : "pointerup", opts);
		pe.isTrusted = true;
		t.dispatchEvent(pe);
		if (down) pressCanceled = pe.defaultPrevented;
		if (!pressCanceled) {
			const me = new MouseEvent(down ? "mousedown" : "mouseup", opts);
			me.isTrusted = true;
			t.dispatchEvent(me);
			// a press outside of the editable element that has the focus
			// takes it, as in browsers
			if (down && !me.defaultPrevented && focused && editable(focused)) {
				let n = focused;
				while (n && !me._path.includes(n)) { const r = n.getRootNode(); n = r instanceof ShadowRoot ? r.host : null; }
				if (!n) focused.blur();
			}
			// one on a canvas focuses it, or the element that it is in, if it
			// has a tabindex, and nothing otherwise, whose keys the page gets
			// (its widget has the focus of the app already)
			if (down && !me.defaultPrevented && t.localName === "canvas") setFocused(t.closest("[tabindex]"));
		}
		if (!down) releaseCapture();
	};

	// key dispatches the event of a key pressed (down) or released while a
	// canvas of the page has the focus of the app (see Engine.Key) to the
	// element that has the focus, or the body, as in browsers. heldKeys are
	// the keys that are pressed, by their codes.
	const heldKeys = new Map();
	D.key = function (down, init) {
		const t = focused && focused.isConnected ? focused : document.body || document.documentElement;
		if (!t) return;
		const id = init.code || init.key;
		init = Object.assign({ composed: true, repeat: down && heldKeys.has(id) }, init);
		if (down) heldKeys.set(id, init); else heldKeys.delete(id);
		const prevented = D.dispatch(t[ID], down ? "keydown" : "keyup", init);
		if (down && !prevented && !editable(t) && (init.key === "Enter" || [...(init.key || "")].length === 1) && !init.ctrlKey && !init.metaKey) {
			D.dispatch(t[ID], "keypress", init);
		}
	};
	// releaseKeys releases the keys that are held as the canvas loses the
	// focus, as their release goes elsewhere (see Engine.ReleaseKeys).
	D.releaseKeys = function () {
		for (const init of [...heldKeys.values()]) D.key(false, init);
	};

	// move dispatches the events of the mouse moving over the element of
	// the given id (0 for none), or to the element that has the capture of
	// the pointer: pointermove, and mousemove unless the pointerdown of the
	// press of the button was prevented (see Engine.Move).
	D.move = function (id, init) {
		const captured = pointerCapture && pointerCapture.isConnected ? pointerCapture : null;
		const t = captured || (id ? wrap(id) : null);
		if (!t) return;
		const opts = Object.assign({ bubbles: true, cancelable: true, view: g, pointerType: "mouse" }, init || {});
		const pe = new PointerEvent("pointermove", opts);
		pe.isTrusted = true;
		t.dispatchEvent(pe);
		if (!(opts.buttons && pressCanceled)) {
			const me = new MouseEvent("mousemove", opts);
			me.isTrusted = true;
			t.dispatchEvent(me);
		}
	};

	// wheel dispatches the event of scrolling over the element of the given
	// id, returning whether its default was prevented (see Engine.Wheel).
	D.wheel = function (id, init) {
		const t = wrap(id);
		if (!t) return false;
		const e = new WheelEvent("wheel", Object.assign({ bubbles: true, cancelable: true, composed: true, view: g }, init));
		e.isTrusted = true;
		t.dispatchEvent(e);
		return e.defaultPrevented;
	};

	D.hover = function (oldId, newId, x, y) {
		const o = oldId ? wrap(oldId) : null, n = newId ? wrap(newId) : null;
		const ev = (C, type, t, rel, bubbles) => {
			const e = new C(type, { bubbles, cancelable: bubbles, view: g, relatedTarget: rel, pointerType: "mouse", clientX: x, clientY: y });
			e.isTrusted = true;
			t.dispatchEvent(e);
		};
		const chain = (from, around) => {
			const c = [];
			for (let a = from; a && a.nodeType === 1 && !(around && a.contains(around)); a = a.parentNode) c.push(a);
			return c;
		};
		if (o) {
			ev(PointerEvent, "pointerout", o, n, true);
			ev(MouseEvent, "mouseout", o, n, true);
			for (const a of chain(o, n)) {
				ev(PointerEvent, "pointerleave", a, n, false);
				ev(MouseEvent, "mouseleave", a, n, false);
			}
		}
		if (n) {
			ev(PointerEvent, "pointerover", n, o, true);
			ev(MouseEvent, "mouseover", n, o, true);
			for (const a of chain(n, o).reverse()) {
				ev(PointerEvent, "pointerenter", a, o, false);
				ev(MouseEvent, "mouseenter", a, o, false);
			}
		}
	};

	// toggleDetails toggles the details element of the given id open or
	// closed, with its toggle event (see Engine.ToggleDetails).
	D.toggleDetails = function (id) {
		const d = wrap(id);
		if (!(d instanceof HTMLDetailsElement)) return;
		d.open = !d.open;
		Promise.resolve().then(() => d.dispatchEvent(new Event("toggle")));
	};

	D.state = function (id) {
		const el = wrappers.get(id); // no state without a wrapper (see hasListener)
		if (!el) return [null, null];
		if (inputFiles.has(el)) return [el.value, null];
		return [values.has(el) ? values.get(el) : null, checks.has(el) ? checks.get(el) : null];
	};

	// fireEvent fires a simple event of the given type at the node of
	// the given id (as the load event of a script).
	D.fireEvent = function (id, type) {
		const t = wrap(id);
		if (t) t.dispatchEvent(new Event(type));
	};

	// hasListener returns whether the node of the given id or one that it
	// is in (or the document or window) has a listener of the given type.
	// It is called while the page is read (rendered): it runs no scripts of
	// the page (as wrap could, which constructs custom elements).
	D.hasListener = function (id, type) {
		const has = t => {
			const m = listeners.get(t);
			return !!(m && m[type] && m[type].length) || typeof t["_on" + type] === "function";
		};
		for (let n = id; n; n = D.parent(n)) {
			const w = wrappers.get(n);
			if (w && has(w)) return true;
			if (D.type(n) === 1 && D.attr(n, "on" + type) !== null) return true;
		}
		return has(g);
	};

	// resized fires the resize event of the window, when its viewport has
	// another size.
	D.resized = function () {
		visualViewport.dispatchEvent(new Event("resize"));
		g.dispatchEvent(new Event("resize"));
		mediaChanged();
	};

	// the audio elements of the page that have autoplay (and no controls,
	// without which they have no box that the page plays as it is read)
	// are loaded as the page is parsed, so that the player plays them, as
	// browsers do (scripts load the others as they use them)
	if (mediaPlayer && !D.isWorker() && document) {
		document.addEventListener("DOMContentLoaded", () => {
			for (const a of document.querySelectorAll("audio[autoplay]:not([controls])")) a._mediaLoad();
		});
	}

	// scrolled dispatches the scroll event of the page, and checks the
	// intersections of the targets of the IntersectionObservers.
	D.scrolled = scrolled;

	// message dispatches a message posted to this window (as JSON) from
	// the given origin and window (see frames.go).
	D.message = function (data, origin, source, pairs) {
		let v = null;
		try { v = cloneDecode(JSON.parse(data)); } catch (e) { }
		g.dispatchEvent(new MessageEvent("message", { data: v, origin, source: windowProxy(source), ports: receivedPorts(pairs) }));
	};

	// workerMessage and workerError dispatch a message (as JSON, see
	// cloneJSON) and an error from the worker of the given number to its
	// Worker object (see worker.go).
	D.workerMessage = function (id, data, pairs) {
		const w = workers.get(id);
		if (!w) return;
		let v = null;
		try { v = cloneDecode(JSON.parse(data)); } catch (e) { }
		w.dispatchEvent(new MessageEvent("message", { data: v, ports: receivedPorts(pairs) }));
	};
	D.workerError = function (id, msg) {
		const w = workers.get(id);
		if (!w) return;
		const e = new Event("error", { cancelable: true });
		e.message = msg;
		w.dispatchEvent(e);
	};

	// mediaEvents sets the state of the playing of the given video element
	// (from its player, see MediaPlayer in Go) and dispatches the given
	// events to it.
	D.mediaEvents = function (id, st, types) {
		const el = wrappers.get(id) || wrap(id);
		if (!(el instanceof HTMLMediaElement)) return;
		const m = el._media();
		Object.assign(m, {
			paused: st.paused, ended: st.ended, currentTime: st.currentTime, volume: st.volume, muted: st.muted,
			duration: st.duration > 0 ? st.duration : m.duration, width: st.width || m.width, height: st.height || m.height,
		});
		for (const t of types) {
			switch (t) {
				case "loadedmetadata":
					m.readyState = Math.max(m.readyState, 1);
					m.networkState = 1;
					// (a stream of an unknown length, as live radio, as in browsers)
					if (!(st.duration > 0)) m.duration = Infinity;
					break;
				case "loadeddata": case "canplay": case "canplaythrough": case "playing": m.readyState = 4; break;
				case "error":
					m.networkState = 3;
					m.error = new MediaError(MediaError.MEDIA_ERR_SRC_NOT_SUPPORTED, st.error);
					break;
			}
			el.dispatchEvent(new Event(t));
		}
	};

	// frameLoaded fires the load event of the given iframe element, after
	// the page in its frame has loaded.
	D.frameLoaded = function (id) {
		const el = wrap(id);
		if (el) el.dispatchEvent(new Event("load"));
	};

	// loaded sets the ready state of the document, and fires its events.
	D.loaded = function (state) {
		readyState = state;
		document.dispatchEvent(new Event("readystatechange"));
		if (state === "interactive") {
			document.dispatchEvent(new Event("DOMContentLoaded", { bubbles: true }));
		} else if (state === "complete") {
			g.dispatchEvent(new Event("load"));
			g.dispatchEvent(new Event("pageshow"));
		}
	};

	// the global scope of a worker (see worker.go): no window or document
	// (which scripts check for whether they run in a worker), and
	// importScripts, and postMessage and close for its owner
	if (D.isWorker()) {
		for (const k of ["window", "document", "frames", "parent", "top", "opener", "frameElement", "localStorage", "sessionStorage", "alert", "confirm", "prompt"]) delete g[k];
		const wprops = {
			postMessage(data, transfer) { D.postToOwner(cloneJSON(data), transferIDs(transferList(transfer))); },
			close() { D.closeWorker(); },
			importScripts(...urls) { for (const u of urls) D.importScripts(String(u)); },
		};
		for (const k of Object.keys(wprops)) {
			Object.defineProperty(g, k, { value: wprops[k], writable: true, configurable: true, enumerable: false });
		}
		// (self instanceof WorkerGlobalScope, as scripts check whether
		// they run in a worker)
		for (const name of ["WorkerGlobalScope", "DedicatedWorkerGlobalScope"]) {
			const scope = function () { throw new TypeError("Illegal constructor"); };
			Object.defineProperty(scope, "name", { value: name });
			Object.defineProperty(scope, Symbol.hasInstance, { value: o => o === g });
			Object.defineProperty(g, name, { value: scope, writable: true, configurable: true });
		}
	}

	// the properties that scripts get that the objects of the browser do
	// not have, in the console (once each), when the engine traces (see
	// Options.Trace): the root of the prototypes of the global object, of
	// the DOM (EventTarget), and of the other objects of the browser, is a
	// proxy of Object.prototype that reports them (as for the functions
	// of browsers that a captcha uses, whose errors it catches)
	// WebGPU, which is loaded when a page first gets any of it (there is
	// none on the web)
	if (D.gpuLoad) {
		Object.defineProperty(navigator, "gpu", { get() { return webgpu().gpu; }, configurable: true, enumerable: true });
		for (const k of ["", "Adapter", "AdapterInfo", "BindGroup", "BindGroupLayout", "Buffer", "BufferUsage", "CanvasContext", "ColorWrite", "CommandBuffer", "CommandEncoder",
			"CompilationInfo", "CompilationMessage", "ComputePassEncoder", "ComputePipeline", "Device", "DeviceLostInfo", "Error", "ExternalTexture", "InternalError",
			"MapMode", "OutOfMemoryError", "PipelineError", "PipelineLayout", "QuerySet", "Queue", "RenderBundle", "RenderBundleEncoder", "RenderPassEncoder",
			"RenderPipeline", "Sampler", "ShaderModule", "ShaderStage", "SupportedFeatures", "SupportedLimits", "Texture", "TextureUsage", "TextureView",
			"UncapturedErrorEvent", "ValidationError"]) {
			const set = value => Object.defineProperty(g, "GPU" + k, { value, writable: true, configurable: true });
			Object.defineProperty(g, "GPU" + k, { get() { const v = webgpu().globals["GPU" + k]; set(v); return v; }, set, configurable: true });
		}
	}

	// WebGL, as WebGPU
	if (D.glLoad) {
		for (const k of ["RenderingContext", "2RenderingContext", "ContextEvent", "Buffer", "Texture", "Program", "Shader", "Framebuffer", "Renderbuffer", "VertexArrayObject",
			"Sampler", "Query", "Sync", "TransformFeedback", "UniformLocation", "ActiveInfo", "ShaderPrecisionFormat"]) {
			const set = value => Object.defineProperty(g, "WebGL" + k, { value, writable: true, configurable: true });
			Object.defineProperty(g, "WebGL" + k, { get() { const v = webgl().globals["WebGL" + k]; set(v); return v; }, set, configurable: true });
		}
	}

	// WebAssembly, as WebGPU
	{
		const set = value => Object.defineProperty(g, "WebAssembly", { value, writable: true, configurable: true });
		Object.defineProperty(g, "WebAssembly", { get() { const v = D.wasmLoad()(D); set(v); return v; }, set, configurable: true });
	}

	// IndexedDB, as WebGPU
	{
		let loaded = null;
		const idb = () => loaded || (loaded = D.idbSource()(D, { EventTarget, Event, DOMException, encode: cloneJSON, decode: s => cloneDecode(JSON.parse(s)) }));
		for (const k of ["indexedDB", "IDBFactory", "IDBDatabase", "IDBTransaction", "IDBObjectStore", "IDBIndex", "IDBCursor", "IDBCursorWithValue",
			"IDBKeyRange", "IDBRequest", "IDBOpenDBRequest", "IDBVersionChangeEvent"]) {
			const set = value => Object.defineProperty(g, k, { value, writable: true, configurable: true });
			Object.defineProperty(g, k, { get() { const v = idb()[k]; set(v); return v; }, set, configurable: true });
		}
	}

	// WebRTC, as WebGPU
	if (D.rtcLoad) {
		let loaded = null;
		const rtc = () => loaded || (loaded = D.rtcLoad()(D, { domException, DOMException, EventTarget, Event, MessageEvent, Blob, newCallback, defineSimpleHandlers }));
		for (const k of ["PeerConnection", "SessionDescription", "IceCandidate", "DataChannel", "PeerConnectionIceEvent", "DataChannelEvent", "Error", "ErrorEvent"]) {
			const set = value => Object.defineProperty(g, "RTC" + k, { value, writable: true, configurable: true });
			Object.defineProperty(g, "RTC" + k, { get() { const v = rtc()["RTC" + k]; set(v); return v; }, set, configurable: true });
		}
	}

	let traceGlobal = null;
	if (D.tracing()) {
		const seen = new Set();
		let reporting = false;
		const ignored = new Set(["then", "toJSON", "constructor", "prototype", "length", "name", "inspect", "nodeType", "$$typeof", "asymmetricMatch"]);
		const objectName = (o) => {
			if (o === g) return "window";
			for (const k of ["navigator", "screen", "location", "history", "performance", "crypto", "document"]) {
				try { if (o === g[k]) return k; } catch (e) { }
			}
			if (o && o.nodeType === 1) return "<" + o.localName + ">";
			if (o && o.nodeType === 3) return "#text";
			const c = o && o.constructor;
			return (c && c.name) || "Object";
		};
		const report = (o, k, kind) => {
			if (typeof k !== "string" || k.startsWith("_") || ignored.has(k) || reporting) return;
			reporting = true;
			try {
				const key = kind + objectName(o) + "." + k;
				if (!seen.has(key)) {
					seen.add(key);
					D.log("debug", key);
				}
			} catch (e) { } finally { reporting = false; }
		};
		const proxy = new Proxy(Object.prototype, {
			get(t, k, r) {
				if (!(k in t)) report(r, k, "missing: ");
				return Reflect.get(t, k, r);
			},
		});
		traceGlobal = (k) => report(g, k, "missing: ");
		const rootOf = (o) => {
			for (let p = o; p; p = Object.getPrototypeOf(p)) {
				if (Object.getPrototypeOf(p) === Object.prototype) return p;
			}
			return null;
		};
		const roots = new Set();
		for (const o of [g.EventTarget && g.EventTarget.prototype, g.navigator, g.screen, g.location, g.history, g.performance, g.crypto]) {
			const r = o && rootOf(o);
			if (r && r !== g) roots.add(r);
		}
		for (const r of roots) {
			try { Object.setPrototypeOf(r, proxy); } catch (e) { }
		}
	}

	// The declarative shadow roots of the document (templates with a
	// shadowrootmode), which are shadow roots of their parents, with their
	// contents, as browsers parse them: they were templates, which React
	// found where it hydrated the elements of their hosts (on nytimes.com,
	// a template in each nyt-betamax), so it rendered the page again (error
	// 418). Those in them are attached as they are moved, in order.
	if (!D.isWorker() && document) {
		for (const t of document.querySelectorAll("template[shadowrootmode]")) {
			const host = t.parentNode, mode = t.getAttribute("shadowrootmode");
			if (!host || host.nodeType !== 1 || (mode !== "open" && mode !== "closed") || shadows.has(host)) continue;
			try {
				const sr = host.attachShadow({ mode, delegatesFocus: t.hasAttribute("shadowrootdelegatesfocus") });
				const content = templateContents.get(t);
				const from = content || t;
				while (from.firstChild) sr.appendChild(from.firstChild);
				t.remove();
			} catch (e) { }
		}
	}

	// the windows of the frames of this window by their names and indexes
	// (as window[name] and frames[name]), from the root of the prototypes
	// of the global object, a proxy of Object.prototype, which also reports
	// the global names that are not defined when the engine traces
	// the name of the window: that of its iframe, for a frame, until it is
	// set (as reCAPTCHA gets the name of the frame of its checkbox, by
	// parent.frames[name], from that of its challenge)
	let windowName = null;
	Object.defineProperty(g, "name", {
		get() { return windowName !== null ? windowName : D.isWorker() ? "" : D.frameName(); },
		set(v) { windowName = String(v); },
		configurable: true, enumerable: true,
	});
	try {
		Object.defineProperty(g, "length", { get() { return D.windowLength(0); }, configurable: true });
		if (Object.getPrototypeOf(g) === Object.prototype) {
			// the window is a Window, and an EventTarget, of whose prototype
			// it has its methods (as the shady DOM polyfill of youtube.com
			// patches them there, for the window too)
			Object.setPrototypeOf(g, new Proxy(Window.prototype, {
				get(t, k, r) {
					if (typeof k !== "string" || k in t) return Reflect.get(t, k, r);
					const f = D.windowFrame(0, k);
					if (f >= 0) return windowProxy(f);
					const n = D.frameNode(k); // (a frame without a page, as about:blank)
					if (n >= 0) { const w = wrap(n).contentWindow; if (w) return w; }
					const el = D.named(k); // (an element by its id or name)
					if (el) return wrap(el);
					if (traceGlobal) traceGlobal(k);
					return undefined;
				},
				has(t, k) {
					const has = k in t || typeof k === "string" && !!D.named(k);
					if (!has && traceGlobal) traceGlobal(k);
					return has;
				},
			}));
			for (const k of ["addEventListener", "removeEventListener", "dispatchEvent"]) delete g[k];
		}
	} catch (e) { }
})(globalThis, __dom);
