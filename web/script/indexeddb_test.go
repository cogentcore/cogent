// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package script

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/net/html"
)

// idbHelpers are functions for the scripts of the tests of IndexedDB: done
// waits for a request, or the end of a transaction.
const idbHelpers = `
const done = r => new Promise((ok, no) => {
	if (r instanceof IDBTransaction) { r.oncomplete = () => ok("complete"); r.onabort = () => no(r.error || new Error("aborted")); }
	else { r.onsuccess = () => ok(r.result); r.onerror = e => { e.preventDefault(); no(r.error); }; }
});
const openDB = (name, version, up) => { const r = indexedDB.open(name, version); r.onupgradeneeded = e => up(r.result, r.transaction, e); return done(r); };
const name = async f => { try { await f(); return "ok"; } catch (e) { return e.name; } };
`

// idbRun runs the given body of an async function, returning its result as
// JSON, or its error.
func idbRun(t *testing.T, e *Engine, src string) string {
	t.Helper()
	run(t, e, `globalThis.idbResult = null; (async () => {`+idbHelpers+src+`})().then(v => { idbResult = JSON.stringify(v); }, e => { idbResult = "error: " + e.name + ": " + e.message + " " + e.stack; }); 0`)
	var got string
	require.Eventually(t, func() bool {
		s, ok := run(t, e, "idbResult").(string)
		got = s
		return ok
	}, 5*time.Second, 2*time.Millisecond, "no result")
	return got
}

func TestIndexedDB(t *testing.T) {
	const setup = `
	const db = await openDB("test", 2, (db, tx, e) => {
		const s = db.createObjectStore("people", { keyPath: "id", autoIncrement: true });
		s.createIndex("name", "name"); s.createIndex("tags", "tags", { multiEntry: true }); s.createIndex("mail", "mail", { unique: true });
		db.createObjectStore("plain");
	});
	{
		const tx = db.transaction("people", "readwrite"), s = tx.objectStore("people");
		for (const [n, tags] of [["Cy", ["a"]], ["Al", ["a", "b"]], ["Bo", ["b", "b"]], ["Al", []]]) s.add({ name: n, tags, mail: n + s.transaction._queue.length });
		await done(tx);
	}
	const store = (n = "people", mode = "readwrite") => db.transaction(n, mode).objectStore(n);
`
	for _, c := range []struct{ name, src, want string }{
		{"get", `return [await done(store().get(2)), await done(store().get(9)) === undefined, await done(store().count())];`,
			`[{"name":"Al","tags":["a","b"],"mail":"Al1","id":2},true,4]`},
		{"index", `return [await done(store().index("name").getAllKeys("Al")), await done(store().index("tags").getAllKeys("b")), await done(store().index("name").getKey(IDBKeyRange.lowerBound("Al", true)))];`,
			`[[2,4],[2,3],3]`},
		{"cursors", `
			const walk = async (src, range, dir) => { const r = src.openKeyCursor(range, dir), out = []; return new Promise(ok => { r.onsuccess = () => { const c = r.result; if (!c) return ok(out.join(" ")); out.push(c.key + ":" + c.primaryKey); c.continue(); }; }); };
			const ix = () => store().index("name");
			return [await walk(ix()), await walk(ix(), null, "prev"), await walk(ix(), null, "nextunique"), await walk(ix(), null, "prevunique"), await walk(store(), IDBKeyRange.bound(1, 3, true, false)), await walk(store(), IDBKeyRange.upperBound(3, true), "prev")];`,
			`["Al:2 Al:4 Bo:3 Cy:1","Cy:1 Bo:3 Al:4 Al:2","Al:2 Bo:3 Cy:1","Cy:1 Bo:3 Al:2","2:2 3:3","2:2 1:1"]`},
		{"change with a cursor", `
			const s = store(), r = s.openCursor();
			r.onsuccess = () => { const c = r.result; if (!c) return; if (c.key % 2) c.delete(); else c.update(Object.assign(c.value, { name: "X" + c.key })); c.continue(); };
			await done(s.transaction);
			return (await done(store().getAll())).map(v => v.name);`,
			`["X2","X4"]`},
		{"keys", `
			const s = store("plain");
			const keys = [[1, "a"], "b", new Date(5), 3, -Infinity, new Uint8Array([1, 2]), "a", [1], new Uint8Array([1])];
			keys.forEach((k, i) => s.put(i, k));
			return [await done(s.getAll()), indexedDB.cmp("a", "b"), indexedDB.cmp([2], [1, 5])];`,
			`[[4,3,2,6,1,8,5,7,0],-1,1]`},
		{"values", `
			const s = store("plain"), v = { d: new Date(7), b: new Uint8Array([1, 2, 255]), m: new Map([[1, 2]]), u: undefined };
			s.put(v, "v"); v.b[0] = 9;
			const r = await done(s.get("v"));
			return [r.d.getTime(), Array.from(r.b), r.b instanceof Uint8Array, r.m.get(1), "u" in r];`,
			`[7,[1,2,255],true,2,true]`},
		{"errors", `
			const old = store("plain");
			await done(old.transaction);
			return [await name(() => done(store().add({ id: 1 }))), await name(() => done(store().put({ mail: "Cy3" + 0, id: 50 }))), await name(() => done(store().put({ mail: "Al1", id: 51 }))),
				await name(() => store("plain", "readonly").put(1, 1)), await name(() => old.put(1, 1)), await name(() => store("plain").put(1)), await name(() => store("plain").put(1, {})), await name(() => store("plain").put(() => 1, 1)),
				await name(() => db.transaction("none")), await name(() => db.createObjectStore("x")), await name(() => openDB("test", 1)), await name(() => IDBKeyRange.bound(2, 1)), await name(() => new IDBKeyRange())];`,
			`["ConstraintError","ok","ConstraintError","ReadOnlyError","TransactionInactiveError","DataError","DataError","DataCloneError","NotFoundError","InvalidStateError","VersionError","DataError","TypeError"]`},
		{"abort", `
			const s = store(), events = [];
			s.clear(); s.put({ name: "New" }); await done(s.count());
			const waiting = s.get(1); waiting.onerror = e => events.push(waiting.error.name);
			const ended = new Promise(ok => { s.transaction.onabort = () => { events.push("abort"); ok(); }; });
			s.transaction.abort(); await ended;
			const s2 = store(); s2.add({ id: 1 }); s2.put({ name: "lost" });
			const e = await name(() => done(s2.transaction));
			return [events, e, await done(store().count()), await done(store().put({}))];`,
			`[["AbortError","abort"],"ConstraintError",4,5]`},
		{"order of transactions", `
			const out = [], a = store("plain"), b = store("plain"), c = store("people");
			b.get(1).onsuccess = e => out.push("b" + e.target.result); c.count().onsuccess = () => out.push("c");
			a.put(1, 1).onsuccess = () => a.put(2, 1).onsuccess = () => out.push("a");
			await done(b.transaction); await done(store("plain").count());
			return [out.indexOf("a") < out.indexOf("b2"), out.includes("c")];`,
			`[true,true]`},
		{"upgrade", `
			const seen = [];
			db.onversionchange = e => { seen.push(e.oldVersion + ">" + e.newVersion); db.close(); };
			const db2 = await openDB("test", 3, (db, tx, e) => { seen.push(e.oldVersion); db.deleteObjectStore("plain"); tx.objectStore("people").deleteIndex("tags"); tx.objectStore("people").createIndex("first", "name"); });
			const failed = await name(() => openDB("other", 1, (db, tx) => { db.createObjectStore("s"); tx.abort(); }));
			const s = db2.transaction("people").objectStore("people");
			return [seen, Array.from(db2.objectStoreNames), Array.from(s.indexNames), await done(s.index("first").count()), failed, await indexedDB.databases()];`,
			`[["2>3",2],["people"],["first","mail","name"],4,"AbortError",[{"name":"test","version":3}]]`},
		{"delete", `
			db.close();
			await done(indexedDB.deleteDatabase("test"));
			return [await indexedDB.databases(), await openDB("test", undefined, () => {}).then(d => [d.version, d.objectStoreNames.length])];`,
			`[[],[1,0]]`},
	} {
		t.Run(c.name, func(t *testing.T) {
			e, _ := testEngine(t, "<html></html>", nil)
			assert.Equal(t, c.want, idbRun(t, e, setup+c.src))
		})
	}
}

// TestIndexedDBShared tests that the pages of an origin have the same
// databases, with the changes that each of them makes, and others do not.
func TestIndexedDBShared(t *testing.T) {
	st := NewStorage()
	page := func(url string) *Engine {
		e, err := New(&html.Node{Type: html.DocumentNode}, Options{PageURL: url, Storage: st})
		require.NoError(t, err)
		t.Cleanup(e.Close)
		return e
	}
	a, b, other := page("https://example.com/a"), page("https://example.com/b"), page("https://other.com/")
	const open = `globalThis.db = globalThis.db || await openDB("d", 1, db => db.createObjectStore("s")); const s = db.transaction("s", "readwrite").objectStore("s");`
	assert.Equal(t, `"complete"`, idbRun(t, a, open+`s.put("one", 1); return done(s.transaction);`))
	assert.Equal(t, `"one"`, idbRun(t, b, open+`return done(s.get(1));`))
	assert.Equal(t, `"complete"`, idbRun(t, b, open+`s.put("two", 2); s.delete(1); return done(s.transaction);`))
	assert.Equal(t, `["two"]`, idbRun(t, a, open+`return done(s.getAll());`))
	assert.Equal(t, `0`, idbRun(t, other, open+`return done(s.count());`))
}

// TestAppGlobals tests what else a Cogent Core app needs to start: the visual
// viewport, and random values in any array of integers.
func TestAppGlobals(t *testing.T) {
	e, _ := testEngine(t, "<html></html>", nil)
	assert.Equal(t, true, run(t, e, `visualViewport.width === innerWidth && visualViewport.height === innerHeight && visualViewport.scale === 1`))
	assert.Equal(t, int64(1), run(t, e, `var n = 0; visualViewport.addEventListener("resize", () => n++); __dom.resized(); n`))
	assert.Equal(t, true, run(t, e, `const r = crypto.getRandomValues(new BigUint64Array(4)); r.length === 4 && r.some(x => x > 0xffffffffn)`))
	assert.Equal(t, "0,0", run(t, e, `const b = new Uint8Array(66); crypto.getRandomValues(b.subarray(1, 65)); b[0] + "," + b[65]`))
	assert.Equal(t, "TypeMismatchError QuotaExceededError", run(t, e, `[new Float32Array(1), new Uint8Array(65537)].map(a => { try { crypto.getRandomValues(a); } catch (e) { return e.name; } }).join(" ")`))
	assert.Regexp(t, `^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`, run(t, e, `crypto.randomUUID()`))
}

func TestFindCalls(t *testing.T) {
	for src, want := range map[string]int{
		`import("a")`: 1, "x=import (\n'a')": 1, `a.import("a")`: 0, `$import("a")`: 0, `reimport("a")`: 0, `import.meta`: 0,
		`import a from "b"; import("c"); import("d")`: 2, `import`: 0, `import `: 0,
	} {
		assert.Len(t, findCalls(src, "import"), want, src)
	}
}

// TestDeepAsyncTraced tests a deep stack of async functions that runs for a
// while with the verbose console, which crashed the app in the profiler of
// goja (see profileActivity).
func TestDeepAsyncTraced(t *testing.T) {
	e, err := New(&html.Node{Type: html.DocumentNode}, Options{PageURL: "https://example.com/", Trace: func() bool { return true }})
	require.NoError(t, err)
	t.Cleanup(e.Close)
	assert.Equal(t, `"done"`, idbRun(t, e, `
		const f = async n => { if (n > 0) return await f(n - 1); await null; const end = Date.now() + 200; while (Date.now() < end); return "done"; };
		return await f(200);`))
}
