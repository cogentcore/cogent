// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package script

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"cogentcore.org/cogent/web/wasm"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// wasmEngine returns an engine whose page has the given modules, as buffers
// with their names.
func wasmEngine(t *testing.T, mods map[string][]byte) (*Engine, *[]string) {
	e, logs := testEngine(t, `<html><body></body></html>`, nil)
	e.Post(func() {
		for k, b := range mods {
			e.vm.Set(k, e.vm.NewArrayBuffer(b))
		}
	})
	e.Wait()
	return e, logs
}

// TestWebAssembly tests the modules, functions, memories, tables and globals
// of WebAssembly.
func TestWebAssembly(t *testing.T) {
	ft := func(params, results string) wasm.FuncType {
		ts := map[rune]wasm.ValueType{'i': wasm.I32, 'l': wasm.I64, 'f': wasm.F32, 'd': wasm.F64, 'e': wasm.Externref}
		var f wasm.FuncType
		for _, c := range params {
			f.Params = append(f.Params, ts[c])
		}
		for _, c := range results {
			f.Results = append(f.Results, ts[c])
		}
		return f
	}
	bd := &wasm.Builder{}
	imp := bd.Import("env", "f", wasm.Type{Kind: wasm.Func, Func: ft("id", "i")})
	mem := bd.Import("env", "memory", wasm.Type{Kind: wasm.Memory, Min: 1})
	tab := bd.Import("env", "table", wasm.Type{Kind: wasm.Table, Value: wasm.Funcref, Min: 2})
	glo := bd.Import("env", "g", wasm.Type{Kind: wasm.Global, Value: wasm.I32, Mutable: true})
	bd.Import("other", "k", wasm.Type{Kind: wasm.Global, Value: wasm.F64})
	fn := func(name, params, results string, code ...byte) {
		bd.Export(name, wasm.Func, bd.Function(ft(params, results), code...))
	}
	fn("add", "ii", "i", 0x20, 0, 0x20, 1, 0x6A)
	fn("add64", "ll", "l", 0x20, 0, 0x20, 1, 0x7C)
	fn("half", "d", "d", 0x20, 0, 0x23, 1, 0xA2) // f64.mul by k
	fn("single", "f", "f", 0x20, 0)
	fn("swap", "il", "li", 0x20, 1, 0x20, 0)
	fn("same", "e", "e", 0x20, 0)
	fn("callF", "id", "i", 0x20, 0, 0x20, 1, 0x10, byte(imp))
	fn("load", "i", "i", 0x20, 0, 0x2D, 0, 0)
	fn("store", "ii", "", 0x20, 0, 0x20, 1, 0x3A, 0, 0)
	fn("growM", "i", "i", 0x20, 0, 0x40, 0)
	fn("trap", "", "", 0x00)
	fn("div", "ii", "i", 0x20, 0, 0x20, 1, 0x6D)
	fn("forever", "", "", 0x03, 0x40, 0x0C, 0, 0x0B)
	fn("bump", "", "", 0x23, byte(glo), 0x41, 1, 0x6A, 0x24, byte(glo))
	fn("callT", "iii", "i", 0x20, 1, 0x20, 2, 0x20, 0, 0x11, 1, byte(tab)) // (type 1 is that of add)
	bd.Export("memory", wasm.Memory, mem)
	bd.Export("table", wasm.Table, tab)
	bd.Export("g", wasm.Global, glo)
	bd.Export("own", wasm.Global, bd.Global(wasm.Type{Kind: wasm.Global, Value: wasm.I64}, 1<<40))

	// (one that uses its functions)
	b2 := &wasm.Builder{}
	add := b2.Import("a", "add", wasm.Type{Kind: wasm.Func, Func: ft("ii", "i")})
	b2.Export("twice", wasm.Func, b2.Function(ft("i", "i"), 0x20, 0, 0x20, 0, 0x10, byte(add)))
	b2.Export("again", wasm.Func, add)

	e, logs := wasmEngine(t, map[string][]byte{"main": bd.Bytes(), "second": b2.Bytes()})
	run(t, e, `
		var memory = new WebAssembly.Memory({ initial: 1, maximum: 5 }), table = new WebAssembly.Table({ initial: 4, element: "anyfunc" });
		var g = new WebAssembly.Global({ value: "i32", mutable: true }, 41), f = (i, d) => i + d * 2;
		var env = { f: (...a) => f(...a), memory, table, g };
		var mod = new WebAssembly.Module(main), inst = new WebAssembly.Instance(mod, { env, other: { k: 0.5 } }), x = inst.exports;
		var err = h => { try { h(); return "none"; } catch (e) { return e.constructor.name + ":" + e.message; } };`)
	for _, c := range [][2]string{
		{`[x.add(3, 4), x.add(2147483647, 1), x.add("5", 1.9), x.add(4294967297, NaN), x.add(-1.5, -1), x.add(1)].join()`, "7,-2147483648,6,1,-2,1"},
		{`[x.add64(5n, -7n), x.add64(2n ** 63n, 0n), x.half(5), x.single(0.1) === Math.fround(0.1), x.swap(1, 2n), x.own.value].join()`, "-2,-9223372036854775808,2.5,true,2,1,1099511627776"},
		{`err(() => x.add64(1, 2n)).startsWith("TypeError")`, "true"},
		{`var o = {}; [x.same(o) === o, x.same(null), x.same(undefined), x.same("s")].join()`, "true,,,s"},
		{`x.callF(1, 2.5)`, "6"},
		// errors of functions go through the module, as they are
		{`f = () => { throw o }; var caught; try { x.callF(1, 1) } catch (e) { caught = e } [caught === o, x.add(1, 1)].join()`, "true,2"},
		// functions can call the module again
		{`f = (i, d) => i > 0 ? x.callF(i - 1, d) + d : 0; x.callF(50, 1)`, "50"},
		{`err(() => { f = i => x.callF(i, 0); x.callF(0, 0) })`, "RangeError:Maximum call stack size exceeded"},
		{`[err(() => x.trap()), err(() => x.div(1, 0)), err(() => x.load(-1))].join("|")`, "RuntimeError:unreachable|RuntimeError:integer divide by zero|RuntimeError:out of bounds memory access"},
		// the memory is that of the module, until it grows
		{`var u = new Uint8Array(memory.buffer); u[10] = 77; x.store(11, 300); [x.load(10), u[11], u.length, memory.buffer === u.buffer, x.memory === memory].join()`, "77,44,65536,true,true"},
		{`var old = x.growM(1); [old, u.length, u.byteLength, memory.buffer.byteLength, new Uint8Array(memory.buffer)[10], memory.grow(1), memory.buffer.byteLength].join()`, "1,0,0,131072,77,2,196608"},
		{`[err(() => memory.grow(9)).split(":")[0], x.growM(9)].join()`, "RangeError,-1"},
		// (grown while a function of the script runs)
		{`f = () => { memory.grow(1); return memory.buffer.byteLength }; x.callF(0, 0)`, "262144"},
		{`x.bump(); g.value += 5; x.bump(); [g.value, x.g === g].join()`, "48,true"},
		{`table.set(1, x.add); [x.callT(1, 20, 3), table.get(1) === x.add, table.get(0), table.length, x.table === table, err(() => x.callT(0, 1, 1))].join()`, "23,true,,4,true,RuntimeError:invalid table access"},
		{`[table.grow(2, x.add), table.length, table.get(5)(1, 2), err(() => table.get(6)).split(":")[0], err(() => table.set(0, () => 1)).split(":")[0]].join()`, "4,6,3,RangeError,TypeError"},
		{`table.set(1, null); [table.get(1), err(() => table.set(1, x.trap) || table.get(1)())].join()`, ",RuntimeError:unreachable"},
		{`var refs = new WebAssembly.Table({ initial: 2, element: "externref" }, o); refs.set(1, "b"); [refs.get(0) === o, refs.get(1), refs.grow(1, 7), refs.get(2), refs.length].join()`, "true,b,2,7,3"},
		// another module
		{`var y = new WebAssembly.Instance(new WebAssembly.Module(second), { a: x }).exports; var z = new WebAssembly.Instance(new WebAssembly.Module(second), { a: { add: (a, b) => a * b } }).exports; [y.twice(21), y.again === x.add, z.twice(5), z.again(3, 4)].join()`, "42,true,25,12"},
		{`[JSON.stringify(WebAssembly.Module.imports(mod)[1]), WebAssembly.Module.exports(mod)[0].name, WebAssembly.Module.exports(mod).length, WebAssembly.validate(main), WebAssembly.validate(new Uint8Array(8))].join()`, `{"module":"env","name":"memory","kind":"memory"},add,19,true,false`},
		{`[err(() => new WebAssembly.Module(new Uint8Array(3))), err(() => new WebAssembly.Instance(mod)), err(() => new WebAssembly.Instance(mod, { env: {}, other: {} })), err(() => new WebAssembly.Instance(mod, { env, other: { k: 1n } }))].map(s => s.split(":")[0]).join()`, "CompileError,TypeError,LinkError,LinkError"},
		{`[err(() => new WebAssembly.Memory({ initial: 3, maximum: 1 })), err(() => new WebAssembly.Memory({})), err(() => { new WebAssembly.Global({ value: "i32" }, 1).value = 2 })].map(s => s.split(":")[0]).join()`, "RangeError,TypeError,TypeError"},
		{`[String(WebAssembly), String(memory), Object.isFrozen(x), inst instanceof WebAssembly.Instance, new WebAssembly.RuntimeError("m") instanceof Error].join()`, "[object WebAssembly],[object WebAssembly.Memory],true,true,true"},
	} {
		assert.Equal(t, c[1], fmt.Sprint(run(t, e, c[0])), c[0])
	}
	// a start function runs, with what it imports
	b3 := &wasm.Builder{}
	b3.Import("a", "start", wasm.Type{Kind: wasm.Func})
	starts := append(b3.Bytes(), 8, 1, 0)
	e.Post(func() { e.vm.Set("starts", e.vm.NewArrayBuffer(starts)) })
	assert.Equal(t, "2,Error:no", run(t, e, `var n = 1; new WebAssembly.Instance(new WebAssembly.Module(starts), { a: { start: () => n++ } }); n + "," + err(() => new WebAssembly.Instance(new WebAssembly.Module(starts), { a: { start() { throw new Error("no") } } }))`))

	run(t, e, `var got = [];
		WebAssembly.instantiate(second, { a: x }).then(r => got.push(r.module instanceof WebAssembly.Module, r.instance.exports.twice(4)));
		WebAssembly.compile(new Uint8Array(second)).then(m => WebAssembly.instantiate(m, { a: x })).then(i => got.push(i.exports.twice(6)));
		WebAssembly.instantiate(new Uint8Array(20)).catch(e => got.push(e.name));
		WebAssembly.instantiateStreaming(Promise.resolve(new Response(second, { headers: { "Content-Type": "application/wasm" } })), { a: x }).then(r => got.push(r.instance.exports.twice(8)));`)
	assert.Eventually(t, func() bool { return run(t, e, `got.map(String).sort().join()`) == "12,16,8,CompileError,true" }, 5*time.Second, 5*time.Millisecond)
	assert.Empty(t, *logs)

	// a function that does not end is stopped, with the page
	done := make(chan bool)
	e.Post(func() { defer close(done); e.vm.RunString(`x.forever()`) })
	time.Sleep(50 * time.Millisecond)
	e.Close()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Error("the function runs after the page was closed")
	}
}

// TestWebAssemblyGo tests a program in Go, with its script.
func TestWebAssemblyGo(t *testing.T) {
	dir := t.TempDir()
	src := `package main
import ("fmt"; "sort"; "strings"; "syscall/js"; "time")
func main() {
	c := make(chan string)
	go func() { time.Sleep(10 * time.Millisecond); c <- "slept" }()
	s := []string{"pear", "fig", "apple"}
	sort.Strings(s)
	add := js.FuncOf(func(this js.Value, args []js.Value) any { return args[0].Int() + args[1].Int() })
	js.Global().Set("goAdd", add)
	n := js.Global().Call("eval", "goAdd(20, 22)").Int()
	js.Global().Set("goResult", fmt.Sprintf("%s %s %d %.3f", strings.Join(s, "+"), <-c, n, 2.0/3))
}`
	require.NoError(t, os.WriteFile(filepath.Join(dir, "main.go"), []byte(src), 0o666))
	cmd := exec.Command("go", "build", "-ldflags=-s -w", "-o", "main.wasm", "main.go")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOOS=js", "GOARCH=wasm", "GOWORK=off", "GOFLAGS=")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Skipf("no Go to build it with: %v %s", err, out)
	}
	bin, err := os.ReadFile(filepath.Join(dir, "main.wasm"))
	require.NoError(t, err)
	js, err := os.ReadFile(filepath.Join(strings.TrimSpace(runtime.GOROOT()), "lib", "wasm", "wasm_exec.js"))
	if err != nil {
		t.Skip(err)
	}
	e, logs := wasmEngine(t, map[string][]byte{"main": bin})
	run(t, e, string(js)+`; const go = new Go(); WebAssembly.instantiate(main, go.importObject).then(r => go.run(r.instance)).catch(e => { goResult = String(e.stack || e) }); 1`)
	assert.Eventually(t, func() bool { return run(t, e, `typeof goResult`) == "string" }, 20*time.Second, 10*time.Millisecond)
	assert.Equal(t, "apple+fig+pear slept 42 0.667", run(t, e, `goResult`))
	assert.Empty(t, *logs)
}
