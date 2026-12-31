// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

// The classes of IndexedDB, over the functions of indexeddb.go, which keep
// the databases: this is loaded when a page first uses it. A page has a copy
// of each database that it uses, gotten again when another page changed it,
// and the changes of a transaction are kept when it is complete.
(function (D, P) {
	"use strict";
	const { EventTarget, Event, DOMException, encode, decode } = P;
	const fail = (name, msg) => new DOMException(msg, name);
	const names = l => {
		const r = l.slice().sort();
		Object.defineProperties(r, { contains: { value: s => r.includes(String(s)) }, item: { value: i => i in r ? r[i] : null } });
		return r;
	};
	const handlers = (cls, ...types) => {
		for (const t of types) {
			Object.defineProperty(cls.prototype, "on" + t, {
				get() { return this["_on" + t] || null; }, set(f) { this["_on" + t] = typeof f === "function" ? f : null; }, configurable: true, enumerable: true,
			});
		}
	};
	const illegal = () => { throw new TypeError("Illegal constructor"); };
	let making = false; // whether an object is made here, not by a page
	const make = (cls, props) => { making = true; try { return Object.assign(new cls(), props); } finally { making = false; } };

	// ---- keys ----

	const bytesOf = b => ArrayBuffer.isView(b) ? new Uint8Array(b.buffer, b.byteOffset, b.byteLength) : new Uint8Array(b);
	// toKey returns a copy of a valid key, or undefined if it is not one.
	function toKey(v, seen) {
		if (typeof v === "string") return v;
		if (typeof v === "number") return v !== v ? undefined : v + 0;
		if (v instanceof Date) return v.getTime() !== v.getTime() ? undefined : new Date(v.getTime());
		if (v instanceof ArrayBuffer || ArrayBuffer.isView(v)) return bytesOf(v).slice().buffer;
		if (!Array.isArray(v)) return undefined;
		seen = seen || [];
		if (seen.includes(v)) return undefined;
		seen = seen.concat([v]);
		const r = [];
		for (let i = 0; i < v.length; i++) {
			const k = toKey(v[i], seen);
			if (k === undefined) return undefined;
			r.push(k);
		}
		return r;
	}
	const mustKey = v => {
		const k = toKey(v);
		if (k === undefined) throw fail("DataError", "the value is not a valid key");
		return k;
	};
	const rank = k => typeof k === "number" ? 0 : k instanceof Date ? 1 : typeof k === "string" ? 2 : k instanceof ArrayBuffer ? 3 : 4;
	function cmp(a, b) {
		const r = rank(a), s = rank(b);
		if (r !== s) return r < s ? -1 : 1;
		if (r === 1) { a = a.getTime(); b = b.getTime(); }
		if (r < 3) return a < b ? -1 : a > b ? 1 : 0;
		if (r === 3) { a = new Uint8Array(a); b = new Uint8Array(b); }
		for (let i = 0; i < a.length && i < b.length; i++) {
			const c = r === 3 ? a[i] - b[i] : cmp(a[i], b[i]);
			if (c) return c < 0 ? -1 : 1;
		}
		return Math.sign(a.length - b.length);
	}
	const validPath = p => typeof p === "string" && (p === "" || p.split(".").every(s => /^[\p{L}\p{Nl}$_][\p{L}\p{Nl}\p{Mn}\p{Mc}\p{Nd}\p{Pc}$]*$/u.test(s)));
	// toPath returns a key path of createObjectStore or createIndex.
	const toPath = p => {
		p = Array.isArray(p) ? p.map(String) : String(p);
		if (Array.isArray(p) ? !p.length || !p.every(validPath) : !validPath(p)) throw fail("SyntaxError", "the key path is not valid");
		return p;
	};
	// at returns what is at a key path in a value, or undefined.
	function at(v, path) {
		if (Array.isArray(path)) {
			const r = path.map(p => at(v, p));
			return r.includes(undefined) ? undefined : r;
		}
		if (path === "") return v;
		for (const s of path.split(".")) {
			if (v === null || v === undefined || (typeof v === "object" ? !(s in v) : s !== "length" || typeof v !== "string")) return undefined;
			v = v[s];
		}
		return v;
	}
	// inject sets a generated key at a key path of a value.
	function inject(v, path, key) {
		const p = path.split("."), last = p.pop();
		const check = o => { if (o === null || typeof o !== "object") throw fail("DataError", "a generated key can not be set in the value"); };
		check(v);
		for (const s of p) {
			if (!(s in v)) v[s] = {};
			check(v = v[s]);
		}
		v[last] = key;
	}

	class IDBKeyRange {
		constructor() { if (!making) illegal(); }
		includes(k) {
			k = mustKey(k);
			const l = this.lower === undefined ? 1 : cmp(k, this.lower), u = this.upper === undefined ? -1 : cmp(k, this.upper);
			return (l > 0 || (l === 0 && !this.lowerOpen)) && (u < 0 || (u === 0 && !this.upperOpen));
		}
		static only(k) { k = mustKey(k); return newRange(k, k, false, false); }
		static lowerBound(k, open) { return newRange(mustKey(k), undefined, !!open, true); }
		static upperBound(k, open) { return newRange(undefined, mustKey(k), true, !!open); }
		static bound(l, u, lo, uo) {
			l = mustKey(l); u = mustKey(u);
			const c = cmp(l, u);
			if (c > 0 || (c === 0 && (lo || uo))) throw fail("DataError", "the lower key is above the upper key");
			return newRange(l, u, !!lo, !!uo);
		}
	}
	const newRange = (lower, upper, lowerOpen, upperOpen) => make(IDBKeyRange, { lower, upper, lowerOpen, upperOpen });
	// toRange returns the range of a query: a range, a key, or none for all.
	const toRange = (q, need) => {
		if (q instanceof IDBKeyRange) return q;
		if (q === undefined || q === null) {
			if (need) throw fail("DataError", "a key or a range is needed");
			return newRange(undefined, undefined, true, true);
		}
		return IDBKeyRange.only(q);
	};

	// ---- the copies of the databases ----

	// a database is {name, rev, version, stores}, a store {name, keyPath,
	// auto, next, indexes, recs, keys, gen}, and an index {name, keyPath,
	// unique, multi}: recs has the records of a store by their encoded keys,
	// and lists the sorted entries of it and its indexes, while gen is the same.
	const dbs = new Map();
	const keyID = k => encode(k);
	const newStore = s => Object.assign({ next: 1, indexes: {}, recs: new Map(), gen: 0, lists: new Map() }, s);
	const schemaOf = db => JSON.stringify({ version: db.version, stores: Object.values(db.stores).map(s => ({ name: s.name, keyPath: s.keyPath, auto: s.auto, next: s.next, indexes: s.indexes })) });
	// refresh gets the database again if another page changed it.
	function refresh(name) {
		let db = dbs.get(name);
		if (!db) dbs.set(name, db = { name, rev: -1, version: 0, stores: {} });
		const got = D.idbLoad(name, db.rev);
		if (!got) return db;
		db.rev = got[0];
		const schema = got[1] ? JSON.parse(got[1]) : { version: 0, stores: [] };
		db.version = schema.version;
		const old = db.stores;
		db.stores = {};
		for (const s of schema.stores) {
			const st = old[s.name] || newStore({});
			Object.assign(st, s);
			st.recs = new Map();
			st.gen++;
			db.stores[s.name] = st;
		}
		const [stores, keys, values] = [got[2], got[3], got[4]];
		for (let i = 0; i < keys.length; i++) {
			const st = db.stores[stores[i]];
			if (st) st.recs.set(keys[i], { key: decode(keys[i]), value: values[i], ix: null });
		}
		return db;
	}
	// indexKeys returns the keys of a record in an index.
	function indexKeys(rec, ix) {
		if (!rec.ix) rec.ix = new Map();
		let ks = rec.ix.get(ix);
		if (ks) return ks;
		const v = at(rec.data === undefined ? decode(rec.value) : rec.data, ix.keyPath);
		ks = [];
		if (ix.multi && Array.isArray(v)) {
			for (const x of v) { const k = toKey(x); if (k !== undefined && !ks.some(o => cmp(o, k) === 0)) ks.push(k); }
		} else {
			const k = toKey(v);
			if (k !== undefined) ks.push(k);
		}
		rec.ix.set(ix, ks);
		return ks;
	}
	// list returns the sorted entries {key, rec} of a store, or of its index.
	function list(st, ix) {
		const got = st.lists.get(ix);
		if (got && got.gen === st.gen) return got.l;
		const l = [];
		for (const rec of st.recs.values()) {
			if (!ix) l.push({ key: rec.key, rec });
			else for (const key of indexKeys(rec, ix)) l.push({ key, rec });
		}
		l.sort((a, b) => cmp(a.key, b.key) || cmp(a.rec.key, b.rec.key));
		st.lists.set(ix, { gen: st.gen, l });
		return l;
	}
	// first returns the index of the first entry for which f is true, which
	// is true for all after it.
	const first = (l, f) => {
		let a = 0, b = l.length;
		while (a < b) { const m = (a + b) >> 1; if (f(l[m])) b = m; else a = m + 1; }
		return a;
	};
	// span returns the start and the end of the entries that are in a range.
	const span = (l, r) => [
		r.lower === undefined ? 0 : first(l, e => { const c = cmp(e.key, r.lower); return c > 0 || (c === 0 && !r.lowerOpen); }),
		r.upper === undefined ? l.length : first(l, e => { const c = cmp(e.key, r.upper); return c > 0 || (c === 0 && r.upperOpen); }),
	];

	// ---- requests and transactions ----

	class IDBRequest extends EventTarget {
		constructor() { super(); if (!making) illegal(); this._state = "pending"; this._result = undefined; this._error = null; this.source = null; this.transaction = null; }
		get readyState() { return this._state; }
		get result() { if (this._state === "pending") throw fail("InvalidStateError", "the request is not done"); return this._result; }
		get error() { if (this._state === "pending") throw fail("InvalidStateError", "the request is not done"); return this._error; }
	}
	handlers(IDBRequest, "success", "error");
	class IDBOpenDBRequest extends IDBRequest {}
	handlers(IDBOpenDBRequest, "blocked", "upgradeneeded");
	class IDBVersionChangeEvent extends Event {
		constructor(type, init) { super(type, init); this.oldVersion = init && init.oldVersion || 0; this.newVersion = init && init.newVersion !== undefined ? init.newVersion : null; }
	}
	// finish makes a request done, returning whether an error of it was handled.
	function finish(req, result, error) {
		req._state = "done";
		req._result = error ? undefined : result;
		req._error = error || null;
		if (!error) { req.dispatchEvent(new Event("success")); return true; }
		const ev = new Event("error", { bubbles: true, cancelable: true });
		req.dispatchEvent(ev);
		const tx = req.transaction;
		// (it goes on to the transaction and the database)
		for (const t of tx && !ev._stop ? [tx, tx.db] : []) if (!ev._stop) t.dispatchEvent(ev);
		return ev.defaultPrevented;
	}

	const live = []; // the transactions that are not finished, in order
	const clash = (a, b) => a._data === b._data && (a.mode === "versionchange" || b.mode === "versionchange" ||
		((a.mode === "readwrite" || b.mode === "readwrite") && a._scope.some(s => b._scope.includes(s))));
	class IDBTransaction extends EventTarget {
		constructor() { super(); if (!making) illegal(); this._queue = []; this._undo = []; this._changes = []; this._stores = {}; this.error = null; }
		get objectStoreNames() { return names(this.mode === "versionchange" ? Object.keys(this._data.stores) : this._scope); }
		objectStore(name) {
			name = String(name);
			if (this._done) throw fail("InvalidStateError", "the transaction is finished");
			const st = this._data.stores[name];
			if (!st || (this.mode !== "versionchange" && !this._scope.includes(name))) throw fail("NotFoundError", "there is no object store " + name + " in the transaction");
			const got = this._stores[name];
			return got && got._st === st ? got : this._stores[name] = make(IDBObjectStore, { transaction: this, _st: st, _ixs: {} });
		}
		commit() {
			if (this._done || this._committing) throw fail("InvalidStateError", "the transaction is finished");
			this._committing = true;
			this._kick();
		}
		abort() {
			if (this._done || this._committing) throw fail("InvalidStateError", "the transaction is finished");
			this._abort(null);
		}
		_check(write) {
			if (this._done || this._committing) throw fail("TransactionInactiveError", "the transaction is finished");
			if (write && this.mode === "readonly") throw fail("ReadOnlyError", "the transaction is read-only");
		}
		// _request adds a request that does op, again for an old one of a cursor.
		_request(source, op, old) {
			const req = old || make(IDBRequest, { source, transaction: this });
			req._state = "pending";
			this._queue.push([req, op]);
			this._kick();
			return req;
		}
		_kick() {
			if (this._posted || this._done) return;
			this._posted = true;
			D.idbPost(() => { this._posted = false; this._run(); });
		}
		_run() {
			if (this._done) return;
			if (!this._started) {
				for (const t of live) {
					if (t === this) break;
					if (clash(t, this)) return; // (it is kicked when that is finished)
				}
				this._started = true;
				if (this.mode !== "versionchange") refresh(this._data.name);
			}
			const next = this._queue.shift();
			if (!next) return this._complete();
			const [req, op] = next;
			let result, error = null;
			try { result = op(); } catch (e) { error = e; }
			const handled = finish(req, result, error);
			if (error && !handled && !this._done) return this._abort(error);
			this._kick();
		}
		_end() {
			this._done = true;
			live.splice(live.indexOf(this), 1);
			for (const t of live) if (!t._started) t._kick();
		}
		_complete() {
			const d = this._data;
			if (this._changes.length || this._meta) {
				const c = this._changes;
				d.rev = D.idbCommit(d.name, d.rev, schemaOf(d), c.map(x => x[0]), c.map(x => x[1]), c.map(x => x[2]), c.map(x => x[3]));
			}
			this._end();
			this.dispatchEvent(new Event("complete"));
			if (this._after) this._after(null);
		}
		_abort(error) {
			while (this._undo.length) this._undo.pop()();
			this._end();
			this.error = error;
			const q = this._queue;
			this._queue = [];
			D.idbPost(() => {
				for (const [req] of q) finish(req, undefined, fail("AbortError", "the transaction was aborted"));
				this.dispatchEvent(new Event("abort", { bubbles: true }));
				this.db.dispatchEvent(new Event("abort", { bubbles: true }));
				if (this._after) this._after(fail("AbortError", "the transaction was aborted"));
			});
		}
		// _set sets the record of a store, or deletes it if it is null.
		_set(st, id, rec) {
			const old = st.recs.get(id);
			if (rec) st.recs.set(id, rec); else st.recs.delete(id);
			st.gen++;
			this._undo.push(() => { if (old) st.recs.set(id, old); else st.recs.delete(id); st.gen++; });
			this._changes.push([rec ? "put" : "delete", st.name, id, rec ? rec.value : ""]);
		}
		// _change changes the properties of an object, for a change of the stores.
		_change(o, k, v) {
			const has = k in o, old = o[k];
			if (v === undefined) delete o[k]; else o[k] = v;
			this._undo.push(() => { if (has) o[k] = old; else delete o[k]; });
			this._meta = true;
		}
	}
	handlers(IDBTransaction, "abort", "complete", "error");
	const newTransaction = (db, scope, mode, durability) => {
		const tx = make(IDBTransaction, { db, mode, durability: durability || "default", _scope: scope, _data: db._data });
		live.push(tx);
		tx._kick();
		return tx;
	};

	// ---- object stores and indexes ----

	// the methods that stores and indexes have, for the store _st and the
	// index _ix, if any
	class Source {
		constructor() { if (!making) illegal(); }
		_tx() { return this.transaction || this.objectStore.transaction; }
		_query(q, need, f) {
			const tx = this._tx(), st = this._st, ix = this._ix;
			if (this._deleted || (st && this._tx()._data.stores[st.name] !== st)) throw fail("InvalidStateError", "it was deleted");
			tx._check();
			const r = toRange(q, need);
			return tx._request(this, () => { const l = list(st, ix), [a, b] = span(l, r); return f(l, a, b); });
		}
		get(q) { return this._query(q, true, (l, a, b) => a < b ? decode(l[a].rec.value) : undefined); }
		getKey(q) { return this._query(q, true, (l, a, b) => a < b ? l[a].rec.key : undefined); }
		getAll(q, n) { return this._query(q, false, (l, a, b) => l.slice(a, n ? Math.min(b, a + n) : b).map(e => decode(e.rec.value))); }
		getAllKeys(q, n) { return this._query(q, false, (l, a, b) => l.slice(a, n ? Math.min(b, a + n) : b).map(e => e.rec.key)); }
		count(q) { return this._query(q, false, (l, a, b) => Math.max(b - a, 0)); }
		openCursor(q, dir) { return this._cursor(IDBCursorWithValue, q, dir); }
		openKeyCursor(q, dir) { return this._cursor(IDBCursor, q, dir); }
		_cursor(cls, q, dir) {
			dir = dir === undefined ? "next" : String(dir);
			if (!["next", "nextunique", "prev", "prevunique"].includes(dir)) throw new TypeError("invalid direction of a cursor: " + dir);
			const range = toRange(q);
			const c = make(cls, { source: this, direction: dir, _range: range, _at: null });
			c.request = this._query(range, false, () => c._move(1));
			return c.request;
		}
	}
	class IDBObjectStore extends Source {
		get name() { return this._st.name; }
		get keyPath() { return this._st.keyPath; }
		get autoIncrement() { return this._st.auto; }
		get indexNames() { return names(Object.keys(this._st.indexes)); }
		add(v, key) { return this._put(v, key, true); }
		put(v, key) { return this._put(v, key, false); }
		_live(write) {
			if (this.transaction._data.stores[this._st.name] !== this._st) throw fail("InvalidStateError", "the object store was deleted");
			this.transaction._check(write);
		}
		_put(v, key, add, cursor) {
			this._live(true);
			const st = this._st, tx = this.transaction, inline = st.keyPath !== null;
			if (inline && key !== undefined && !cursor) throw fail("DataError", "the keys of the object store are in its values");
			if (!inline && key === undefined && !st.auto) throw fail("DataError", "a key is needed");
			let value = encode(v), data = decode(value);
			if (!inline) { if (key !== undefined) key = mustKey(key); }
			else {
				const k = at(data, st.keyPath);
				if (k === undefined && !st.auto) throw fail("DataError", "the value has no key");
				if (k === undefined) inject(decode(value), st.keyPath, 0); // (whether it can be)
				key = k === undefined ? undefined : mustKey(k);
			}
			return tx._request(cursor || this, () => {
				if (key === undefined) {
					if (st.next > 2 ** 53) throw fail("ConstraintError", "there are no more keys");
					key = st.next;
					if (inline) { inject(data, st.keyPath, key); value = encode(data); }
				}
				if (st.auto && typeof key === "number" && key >= st.next) tx._change(st, "next", Math.min(Math.floor(key), 2 ** 53) + 1);
				const id = keyID(key);
				if (add && st.recs.has(id)) throw fail("ConstraintError", "there is already a record with the key");
				const rec = { key, value, data, ix: null };
				for (const ix of Object.values(st.indexes)) {
					const ks = indexKeys(rec, ix);
					if (!ix.unique) continue;
					for (const k of ks) {
						const l = list(st, ix), [a, b] = span(l, newRange(k, k, false, false));
						for (let i = a; i < b; i++) if (cmp(l[i].rec.key, key) !== 0) throw fail("ConstraintError", "the key is already in the unique index " + ix.name);
					}
				}
				delete rec.data; // (which the page would not see a change of)
				tx._set(st, id, rec);
				return key;
			});
		}
		delete(q) {
			this._live(true);
			const r = toRange(q, true), st = this._st, tx = this.transaction;
			return tx._request(this, () => { const l = list(st), [a, b] = span(l, r); for (const e of l.slice(a, b)) tx._set(st, keyID(e.key), null); });
		}
		clear() {
			this._live(true);
			const st = this._st, tx = this.transaction;
			return tx._request(this, () => { for (const id of Array.from(st.recs.keys())) tx._set(st, id, null); });
		}
		index(name) {
			name = String(name);
			if (this.transaction._done) throw fail("InvalidStateError", "the transaction is finished");
			const ix = this._st.indexes[name];
			if (!ix) throw fail("NotFoundError", "there is no index " + name);
			const got = this._ixs[name];
			return got && got._ix === ix ? got : this._ixs[name] = make(IDBIndex, { objectStore: this, _st: this._st, _ix: ix });
		}
		createIndex(name, keyPath, opts) {
			name = String(name);
			const tx = this.transaction, st = this._st;
			if (tx.mode !== "versionchange") throw fail("InvalidStateError", "indexes are only made in an upgrade");
			this._live();
			if (st.indexes[name]) throw fail("ConstraintError", "there is already an index " + name);
			const ix = { name, keyPath: toPath(keyPath), unique: !!(opts && opts.unique), multi: !!(opts && opts.multiEntry) };
			if (ix.multi && Array.isArray(ix.keyPath)) throw fail("InvalidAccessError", "a multiEntry index has one key path");
			tx._change(st.indexes, name, ix);
			if (ix.unique && st.recs.size) {
				tx._request(this, () => {
					const l = list(st, ix);
					for (let i = 1; i < l.length; i++) if (cmp(l[i - 1].key, l[i].key) === 0) throw fail("ConstraintError", "the keys of the index " + name + " are not unique");
				});
			}
			return this.index(name);
		}
		deleteIndex(name) {
			name = String(name);
			if (this.transaction.mode !== "versionchange") throw fail("InvalidStateError", "indexes are only deleted in an upgrade");
			this._live();
			if (!this._st.indexes[name]) throw fail("NotFoundError", "there is no index " + name);
			if (this._ixs[name]) this._ixs[name]._deleted = true;
			this.transaction._change(this._st.indexes, name, undefined);
		}
	}
	class IDBIndex extends Source {
		get name() { return this._ix.name; }
		get keyPath() { return this._ix.keyPath; }
		get unique() { return this._ix.unique; }
		get multiEntry() { return this._ix.multi; }
	}

	class IDBCursor {
		constructor() { if (!making) illegal(); this._going = true; }
		get key() { return this._at ? this._at.key : undefined; }
		get primaryKey() { return this._at ? this._at.rec.key : undefined; }
		get _store() { return this.source instanceof IDBIndex ? this.source.objectStore : this.source; }
		// _move moves the cursor by n entries, or to the key and primary key
		// if given, returning it, or null at the end.
		_move(n, key, pk) {
			const src = this.source, back = this.direction.startsWith("prev"), unique = this.direction.endsWith("unique") && !!src._ix;
			const l = list(src._st, src._ix), [a, b] = span(l, this._range), cur = this._at;
			const order = (e, k, p) => cmp(e.key, k) || (p === undefined ? 0 : cmp(e.rec.key, p));
			// the entry before which the cursor goes on (after which, if back)
			let i = back ? b - 1 : a;
			const from = (k, p, on) => {
				const f = back ? first(l, e => { const c = order(e, k, p); return on ? c > 0 : c >= 0; }) - 1 : first(l, e => { const c = order(e, k, p); return on ? c >= 0 : c > 0; });
				i = back ? Math.min(i, f) : Math.max(i, f);
			};
			for (; n > 0; n--) {
				if (this._at) from(this._at.key, unique ? undefined : this._at.rec.key, false);
				if (key !== undefined) from(key, pk, true);
				if (i < a || i >= b) { this._at = null; this._going = false; this._value = undefined; return null; }
				// (the first of the entries with the key)
				if (back && unique) i = Math.max(a, first(l, e => cmp(e.key, l[i].key) >= 0));
				this._at = l[i];
			}
			this._going = false;
			this._value = undefined;
			return this;
		}
		_next(n, key, pk) {
			this._store.transaction._check();
			if (this._going || !this._at) throw fail("InvalidStateError", "the cursor is moving or at its end");
			this._going = true;
			this._store.transaction._request(this.source, () => this._move(n, key, pk), this.request);
		}
		advance(n) { n = Math.floor(Number(n)); if (!(n > 0)) throw new TypeError("advance needs a positive number"); this._next(n); }
		continue(key) {
			if (key !== undefined) {
				key = mustKey(key);
				if (this._at && cmp(key, this._at.key) * (this.direction.startsWith("prev") ? -1 : 1) <= 0) throw fail("DataError", "the key is not after that of the cursor");
			}
			this._next(1, key);
		}
		continuePrimaryKey(key, pk) {
			if (!this.source._ix || this.direction.endsWith("unique")) throw fail("InvalidAccessError", "it needs a cursor of an index, that is not unique");
			key = mustKey(key); pk = mustKey(pk);
			if (this._at && (cmp(key, this._at.key) || cmp(pk, this._at.rec.key)) * (this.direction === "prev" ? -1 : 1) <= 0) throw fail("DataError", "the key is not after that of the cursor");
			this._next(1, key, pk);
		}
		_writes() {
			this._store.transaction._check(true);
			if (this._going || !this._at || !(this instanceof IDBCursorWithValue)) throw fail("InvalidStateError", "the cursor has no value");
		}
		update(v) {
			this._writes();
			const st = this._store._st, pk = this._at.rec.key;
			if (st.keyPath !== null) {
				const k = toKey(at(v, st.keyPath));
				if (k === undefined || cmp(k, pk) !== 0) throw fail("DataError", "the key of the value is another");
			}
			return this._store._put(v, pk, false, this);
		}
		delete() {
			this._writes();
			const st = this._store._st, tx = this._store.transaction, id = keyID(this._at.rec.key);
			return tx._request(this, () => { if (st.recs.has(id)) tx._set(st, id, null); });
		}
	}
	class IDBCursorWithValue extends IDBCursor {
		get value() {
			if (this._value === undefined && this._at) this._value = decode(this._at.rec.value);
			return this._value;
		}
	}

	// ---- databases ----

	const open = new Set(); // the open connections
	class IDBDatabase extends EventTarget {
		constructor() { super(); if (!making) illegal(); }
		get name() { return this._data.name; }
		get objectStoreNames() { return names(this._closed ? this._last : Object.keys(this._data.stores)); }
		transaction(stores, mode, opts) {
			mode = mode === undefined ? "readonly" : String(mode);
			if (this._upgrade) throw fail("InvalidStateError", "the database is being upgraded");
			if (this._closed) throw fail("InvalidStateError", "the database is closed");
			const scope = Array.from(new Set(typeof stores === "string" || !stores || !stores[Symbol.iterator] ? [String(stores)] : Array.from(stores, String)));
			for (const s of scope) if (!this._data.stores[s]) throw fail("NotFoundError", "there is no object store " + s);
			if (!scope.length) throw fail("InvalidAccessError", "a transaction needs an object store");
			if (mode !== "readonly" && mode !== "readwrite") throw new TypeError("invalid mode of a transaction: " + mode);
			return newTransaction(this, scope, mode, opts && opts.durability);
		}
		createObjectStore(name, opts) {
			name = String(name);
			const tx = this._upgrading(), d = this._data, path = opts && opts.keyPath !== undefined && opts.keyPath !== null ? toPath(opts.keyPath) : null, auto = !!(opts && opts.autoIncrement);
			if (d.stores[name]) throw fail("ConstraintError", "there is already an object store " + name);
			if (auto && (path === "" || Array.isArray(path))) throw fail("InvalidAccessError", "autoIncrement needs one key path that is not empty");
			tx._change(d.stores, name, newStore({ name, keyPath: path, auto }));
			return tx.objectStore(name);
		}
		deleteObjectStore(name) {
			name = String(name);
			const tx = this._upgrading();
			if (!this._data.stores[name]) throw fail("NotFoundError", "there is no object store " + name);
			tx._change(this._data.stores, name, undefined);
			tx._changes.push(["drop", name, "", ""]);
		}
		_upgrading() {
			if (!this._upgrade) throw fail("InvalidStateError", "object stores are only changed in an upgrade");
			this._upgrade._check();
			return this._upgrade;
		}
		close() {
			if (this._closed) return;
			this._last = Object.keys(this._data.stores);
			this._closed = true;
			open.delete(this);
			for (const w of waits.splice(0)) D.idbPost(w);
		}
	}
	handlers(IDBDatabase, "abort", "close", "error", "versionchange");

	const waits = []; // what waits until a connection is closed
	// alone calls f when there are no other connections to the database, after
	// asking them to close for the new version.
	function alone(name, req, version, f) {
		const d = refresh(name), others = () => Array.from(open).filter(c => c._data === d);
		const init = { oldVersion: d.version, newVersion: version };
		for (const c of others()) if (!c._closed) c.dispatchEvent(new IDBVersionChangeEvent("versionchange", init));
		if (others().length) req.dispatchEvent(new IDBVersionChangeEvent("blocked", init));
		const wait = () => {
			if (others().length || live.some(t => t._data === d)) {
				waits.push(wait);
				if (!others().length) D.idbPost(() => { for (const w of waits.splice(0)) w(); });
				return;
			}
			f(refresh(name));
		};
		wait();
	}
	// the opens and deletes of a database are done in order
	const queues = new Map();
	function enqueue(name, f) {
		const q = queues.get(name) || [];
		queues.set(name, q);
		const next = () => D.idbPost(() => q[0](() => { q.shift(); if (q.length) next(); }));
		q.push(f);
		if (q.length === 1) next();
	}

	class IDBFactory {
		constructor() { if (!making) illegal(); }
		open(name, version) {
			name = String(name);
			if (version !== undefined) {
				version = Math.floor(Number(version));
				if (!(version >= 1 && version < 2 ** 53)) throw new TypeError("the version of a database has to be a positive number");
			}
			const req = make(IDBOpenDBRequest);
			enqueue(name, done => {
				const d = refresh(name), old = d.version;
				const connect = () => { const db = make(IDBDatabase, { _data: d, version: d.version }); open.add(db); return db; };
				if (version === undefined) version = old || 1;
				if (version < old) { finish(req, null, fail("VersionError", "the version is less than " + old + ", that of the database")); return done(); }
				if (version === old) { finish(req, connect()); return done(); }
				alone(name, req, version, () => {
					const before = d.version;
					const db = make(IDBDatabase, { _data: d, version });
					open.add(db);
					const tx = make(IDBTransaction, { db, mode: "versionchange", durability: "default", _scope: [], _data: d, _started: true, _posted: true });
					live.push(tx);
					tx._change(d, "version", version);
					db._upgrade = tx;
					tx._after = error => {
						db._upgrade = null;
						req.transaction = null;
						if (error || db._closed) { db.close(); finish(req, null, error || fail("AbortError", "the database was closed")); }
						else finish(req, db);
						done();
					};
					req._state = "done"; req._result = db; req.transaction = tx;
					req.dispatchEvent(new IDBVersionChangeEvent("upgradeneeded", { oldVersion: before, newVersion: version }));
					tx._posted = false;
					tx._kick();
				});
			});
			return req;
		}
		deleteDatabase(name) {
			name = String(name);
			const req = make(IDBOpenDBRequest);
			enqueue(name, done => alone(name, req, null, d => {
				const oldVersion = d.version;
				D.idbDelete(name);
				refresh(name);
				req._state = "done";
				req.dispatchEvent(new IDBVersionChangeEvent("success", { oldVersion, newVersion: null }));
				done();
			}));
			return req;
		}
		databases() { return Promise.resolve(D.idbList().map(name => ({ name, version: refresh(name).version })).filter(d => d.version)); }
		cmp(a, b) { return cmp(mustKey(a), mustKey(b)); }
	}
	return {
		indexedDB: make(IDBFactory), IDBFactory, IDBDatabase, IDBTransaction, IDBObjectStore, IDBIndex, IDBCursor, IDBCursorWithValue,
		IDBKeyRange, IDBRequest, IDBOpenDBRequest, IDBVersionChangeEvent,
	};
})
