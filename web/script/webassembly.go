// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package script

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"math"
	"math/big"
	"slices"
	"strings"
	"sync/atomic"

	"cogentcore.org/cogent/web/wasm"
	"github.com/dop251/goja"
	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
	"github.com/tetratelabs/wazero/experimental"
	"github.com/tetratelabs/wazero/experimental/table"
)

// WebAssembly runs with wazero, which compiles modules to machine code (or
// interprets them, where it can not). The classes are in webassembly.js.
//
// The memories, tables, globals and functions that scripts have are
// [wasmExtern]s, which have an id for the scripts. wazero gets what a module
// imports from other modules by the name of the module, but the scripts give
// each import on its own: a module is written for each name, which imports
// them from where they are, and exports them with the names of the imports
// (see [wasmState.link]).

//go:embed webassembly.js
var webassemblySource string

// wasmState is the state of WebAssembly of an engine.
type wasmState struct {
	e       *Engine
	runtime wazero.Runtime
	errors  *goja.Object // the constructors of the errors
	modules []*wasmModule
	externs []*wasmExtern
	mems    []*wasmExtern // those that are memories

	// types are the types of all functions, for those of tables.
	types []wasm.FuncType

	// refs are the values of the scripts that modules have, by the number
	// that they have for them, from 1, and refIDs are the numbers of those
	// that are objects.
	refs   []goja.Value
	refIDs map[*goja.Object]uint64

	// depth is the number of the calls of modules that are running, in each
	// other.
	depth int

	// hosts is the number of the modules of functions that were made.
	hosts int

	// stopped is whether to stop what runs.
	stopped atomic.Bool
}

// wasmModule is a module that is compiled.
type wasmModule struct {
	*wasm.Module
	compiled wazero.CompiledModule
}

// wasmExtern is a memory, table, global or function: the export of the given
// name of a module.
type wasmExtern struct {
	wasm.Type
	id   int
	mod  api.Module
	name string

	// buf is the buffer of the scripts for a memory, which has size bytes,
	// or nil if there is none.
	buf  *goja.ArrayBuffer
	size uint32

	// index is that of a table in its module, and elems are the functions
	// that scripts got from it.
	index  int
	elems  map[uint32]*wasmExtern
	access api.Module // has functions to use a table with (see [wasmState.table])

	// fn is a function for the scripts, make makes one to call, and free
	// are those that are not running: each runs one call at a time.
	fn   goja.Value
	make func() api.Function
	free []api.Function
}

// wasmThrow is the error of a script function that a module called.
type wasmThrow struct{ err error }

func (t *wasmThrow) Error() string { return "script: " + t.err.Error() }

// throw throws an error of the given class of WebAssembly.
func (w *wasmState) throw(class, format string, args ...any) {
	vm := w.e.vm
	ctor, ok := goja.AssertConstructor(w.errors.Get(class))
	if !ok {
		panic(vm.NewTypeError(fmt.Sprintf(format, args...)))
	}
	o, err := ctor(nil, vm.ToValue(fmt.Sprintf(format, args...)))
	if err != nil {
		panic(err)
	}
	panic(o)
}

// stopWasm stops the modules that are running, as the page is closed or
// its task has run for too long.
func (e *Engine) stopWasm() { e.wasm.stopped.Store(true) }

// errStopped is the error of a module that was stopped.
var errStopped = errors.New("the module was stopped")

// start makes the runtime, when it is first used.
func (w *wasmState) start() {
	if w.runtime != nil {
		return
	}
	w.refIDs = map[*goja.Object]uint64{}
	w.runtime = wazero.NewRuntimeWithConfig(context.Background(), wazero.NewRuntimeConfig().
		WithCoreFeatures(api.CoreFeaturesV2|experimental.CoreFeaturesTailCall|experimental.CoreFeaturesExtendedConst|experimental.CoreFeaturesExceptionHandling).
		WithDebugInfoEnabled(false))
	_, err := w.runtime.NewHostModuleBuilder("check").NewFunctionBuilder().WithGoFunction(api.GoFunc(func(context.Context, []uint64) {
		if w.stopped.Load() {
			panic(errStopped)
		}
	}), nil, nil).Export("f").Instantiate(context.Background())
	if err != nil {
		panic(w.e.vm.NewGoError(err))
	}
}

// compile compiles a module; it can be called on any goroutine.
func (w *wasmState) compile(b []byte) (*wasmModule, error) {
	m, err := wasm.Parse(b)
	if err != nil {
		return nil, err
	}
	if b, err = wasm.AddChecks(b); err != nil {
		return nil, err
	}
	c, err := w.runtime.CompileModule(experimental.WithCompilationWorkers(context.Background(), 4), b)
	if err != nil {
		return nil, err
	}
	return &wasmModule{m, c}, nil
}

// addModule adds a compiled module, returning its id.
func (w *wasmState) addModule(m *wasmModule) int {
	for _, t := range m.Types {
		if !slices.ContainsFunc(w.types, t.Equal) {
			w.types = append(w.types, t)
		}
	}
	w.modules = append(w.modules, m)
	return len(w.modules) - 1
}

func (w *wasmState) addExtern(x *wasmExtern) *wasmExtern {
	x.id = len(w.externs)
	w.externs = append(w.externs, x)
	if x.Kind == wasm.Memory {
		w.mems = append(w.mems, x)
	}
	return x
}

// refresh detaches the buffers of the memories that have grown.
func (w *wasmState) refresh() {
	for _, x := range w.mems {
		if x.buf != nil && x.mod.ExportedMemory(x.name).Size() != x.size {
			x.buf.Detach()
			x.buf = nil
		}
	}
}

// ref returns the number of a value of the scripts for a module, and value
// the value of a number.
func (w *wasmState) ref(v goja.Value) uint64 {
	if goja.IsNull(v) {
		return 0
	}
	o, isObject := v.(*goja.Object)
	if id := w.refIDs[o]; isObject && id != 0 {
		return id
	}
	w.refs = append(w.refs, v)
	id := uint64(len(w.refs))
	if isObject {
		w.refIDs[o] = id
	}
	return id
}

func (w *wasmState) value(t wasm.ValueType, bits uint64) goja.Value {
	vm := w.e.vm
	switch t {
	case wasm.I32:
		return vm.ToValue(int32(bits))
	case wasm.I64:
		return vm.ToValue(big.NewInt(int64(bits)))
	case wasm.F32:
		return vm.ToValue(float64(math.Float32frombits(uint32(bits))))
	case wasm.F64:
		return vm.ToValue(math.Float64frombits(bits))
	case wasm.Externref:
		if bits > 0 && bits <= uint64(len(w.refs)) {
			return w.refs[bits-1]
		}
	case wasm.V128:
		panic(vm.NewTypeError("a v128 cannot be used by a script"))
	}
	return goja.Null()
}

// two32 is for the conversion of numbers to integers of 32 bits.
const two32 = 1 << 32

// bits returns the bits of the given value as one of the given type.
func (w *wasmState) bits(t wasm.ValueType, v goja.Value) uint64 {
	switch t {
	case wasm.I32:
		if i, ok := v.Export().(int64); ok {
			return uint64(uint32(i))
		}
		f := v.ToNumber().ToFloat()
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return 0
		}
		return uint64(uint32(int64(math.Mod(math.Trunc(f), two32))))
	case wasm.I64:
		switch i := v.Export().(type) {
		case *big.Int:
			return new(big.Int).And(i, new(big.Int).SetUint64(math.MaxUint64)).Uint64()
		case bool:
			if i {
				return 1
			}
			return 0
		}
		panic(w.e.vm.NewTypeError("Cannot convert %s to a BigInt", v.String()))
	case wasm.F32:
		return uint64(math.Float32bits(float32(v.ToNumber().ToFloat())))
	case wasm.F64:
		return math.Float64bits(v.ToNumber().ToFloat())
	case wasm.Externref:
		return w.ref(v)
	case wasm.Funcref:
		if goja.IsNull(v) {
			return 0
		}
	}
	panic(w.e.vm.NewTypeError("the value cannot be passed to WebAssembly"))
}

// rethrow throws the given error of a module that ran to the scripts.
func (w *wasmState) rethrow(err error) {
	if err == nil {
		return
	}
	if t, ok := errors.AsType[*wasmThrow](err); ok {
		panic(t.err)
	}
	if errors.Is(err, errStopped) {
		w.throw("RuntimeError", "%v", errStopped)
	}
	msg, _, _ := strings.Cut(err.Error(), "\n")
	msg = strings.TrimPrefix(msg, "wasm error: ")
	if msg == "stack overflow" {
		w.overflow()
	}
	w.throw("RuntimeError", "%s", msg)
}

// function returns the given function for the scripts.
func (w *wasmState) function(x *wasmExtern) goja.Value {
	if x.fn != nil {
		return x.fn
	}
	size := max(len(x.Func.Params), len(x.Func.Results))
	x.fn = w.e.vm.ToValue(func(call goja.FunctionCall) goja.Value {
		var buf [16]uint64
		stack := buf[:]
		if size > len(buf) {
			stack = make([]uint64, size)
		}
		stack = stack[:size]
		for i, t := range x.Func.Params {
			stack[i] = w.bits(t, call.Argument(i))
		}
		w.call(x, stack)
		switch n := len(x.Func.Results); n {
		case 0:
			return goja.Undefined()
		case 1:
			return w.value(x.Func.Results[0], stack[0])
		default:
			vs := make([]any, n)
			for i, t := range x.Func.Results {
				vs[i] = w.value(t, stack[i])
			}
			return w.e.vm.NewArray(vs...)
		}
	})
	return x.fn
}

// maxWasmDepth is the most calls of modules by scripts that they call, in
// each other (each has a stack of its own).
const maxWasmDepth = 500

// overflow throws the error of too many calls in each other.
func (w *wasmState) overflow() {
	ctor, _ := goja.AssertConstructor(w.e.vm.Get("RangeError"))
	o, err := ctor(nil, w.e.vm.ToValue("Maximum call stack size exceeded"))
	if err != nil {
		panic(err)
	}
	panic(o)
}

// call calls the given function, with its arguments and then its results on
// the given stack.
func (w *wasmState) call(x *wasmExtern, stack []uint64) {
	if w.depth >= maxWasmDepth {
		w.overflow()
	}
	if w.depth == 0 && !w.e.Closed() {
		w.stopped.Store(false)
	}
	w.depth++
	defer func() { w.depth-- }()
	var f api.Function
	if n := len(x.free); n > 0 {
		f, x.free = x.free[n-1], x.free[:n-1]
	} else {
		f = x.make()
	}
	err := f.CallWithStack(context.Background(), stack)
	if err == nil {
		x.free = append(x.free, f)
	}
	w.refresh()
	w.rethrow(err)
}

// link returns the modules that have the given values for the imports of the
// given module, by the names of the modules that it imports. A value is the
// function of a script, the id of an extern, or the value of a global.
func (w *wasmState) link(m *wasmModule, vals []goja.Value) map[string]api.Module {
	ctx, vm := context.Background(), w.e.vm
	w.hosts++
	hostName := fmt.Sprintf("host %d", w.hosts)
	host := w.runtime.NewHostModuleBuilder(hostName)
	froms := map[string]api.Module{}
	builders := map[string]*wasm.Builder{}
	seen := map[[2]string]bool{}
	hosted := false
	for i, im := range m.Imports {
		bd := builders[im.Module]
		if bd == nil {
			bd = &wasm.Builder{}
			builders[im.Module] = bd
		}
		if seen[[2]string{im.Module, im.Name}] {
			continue
		}
		seen[[2]string{im.Module, im.Name}] = true
		v := vals[i]
		if im.Kind == wasm.Global {
			if _, isID := v.Export().(string); !isID { // a value
				if im.Mutable {
					w.throw("LinkError", "import %q %q: a mutable global must be a WebAssembly.Global", im.Module, im.Name)
				}
				if im.Value == wasm.Externref && !goja.IsNull(v) {
					w.throw("LinkError", "import %q %q: a value for an externref global is not supported", im.Module, im.Name)
				}
				if _, isBig := v.Export().(*big.Int); isBig != (im.Value == wasm.I64) {
					w.throw("LinkError", "import %q %q: the value is not of the type of the global", im.Module, im.Name)
				}
				bd.Export(im.Name, wasm.Global, bd.Global(im.Type, w.bits(im.Value, v)))
				continue
			}
		}
		if f, ok := goja.AssertFunction(v); ok {
			name := fmt.Sprint(i)
			w.host(host, name, im.Func, f)
			hosted = true
			bd.Export(im.Name, wasm.Func, bd.Import(hostName, name, im.Type))
			continue
		}
		x := w.externs[int(v.ToInteger())]
		if x.name == "" {
			panic(vm.NewTypeError("import %q %q: a function of a table is not supported", im.Module, im.Name))
		}
		from := fmt.Sprintf("extern %d", x.id)
		froms[from] = x.mod
		bd.Export(im.Name, im.Kind, bd.Import(from, x.name, im.Type))
	}
	if hosted {
		// (it is found by its name, which no other has)
		if _, err := host.Instantiate(ctx); err != nil {
			w.throw("LinkError", "%v", err)
		}
	}
	mods := map[string]api.Module{}
	for name, bd := range builders {
		mods[name] = w.build(bd, froms, "LinkError")
	}
	return mods
}

// build makes the module of the given builder, which imports from the given
// ones; an error is one of the given class.
func (w *wasmState) build(bd *wasm.Builder, froms map[string]api.Module, class string) api.Module {
	ctx := experimental.WithImportResolver(context.Background(), func(name string) api.Module { return froms[name] })
	mod, err := w.runtime.InstantiateWithConfig(ctx, bd.Bytes(), wazero.NewModuleConfig().WithName("").WithStartFunctions())
	if err != nil {
		w.throw(class, "%v", err)
	}
	return mod
}

// host adds the given function of the scripts to a module, with the given
// name and type.
func (w *wasmState) host(b wazero.HostModuleBuilder, name string, t wasm.FuncType, f goja.Callable) {
	if slices.Contains(t.Params, wasm.V128) || slices.Contains(t.Results, wasm.V128) {
		f = func(goja.Value, ...goja.Value) (goja.Value, error) {
			return nil, w.e.vm.Try(func() { panic(w.e.vm.NewTypeError("a v128 cannot be used by a script")) })
		}
	}
	vm := w.e.vm
	b.NewFunctionBuilder().WithGoFunction(api.GoFunc(func(_ context.Context, stack []uint64) {
		args := make([]goja.Value, len(t.Params))
		var v goja.Value
		var err error
		if ex := vm.Try(func() {
			w.refresh()
			for i, p := range t.Params {
				args[i] = w.value(p, stack[i])
			}
			if v, err = f(goja.Undefined(), args...); err != nil {
				return
			}
			switch len(t.Results) {
			case 0:
			case 1:
				stack[0] = w.bits(t.Results[0], v)
			default:
				o := v.ToObject(vm)
				for i, r := range t.Results {
					stack[i] = w.bits(r, o.Get(fmt.Sprint(i)))
				}
			}
		}); ex != nil {
			err = ex
		}
		if err != nil {
			panic(&wasmThrow{err})
		}
	}), valueTypes(t.Params), valueTypes(t.Results)).Export(name)
}

func valueTypes(ts []wasm.ValueType) []api.ValueType {
	r := make([]api.ValueType, len(ts))
	for i, t := range ts {
		r[i] = api.ValueType(t)
	}
	return r
}

// instantiate makes an instance of the given module, returning the kind and
// id of each export.
func (w *wasmState) instantiate(m *wasmModule, vals []goja.Value) []any {
	mods := w.link(m, vals)
	ctx := experimental.WithImportResolver(context.Background(), func(name string) api.Module { return mods[name] })
	inst, err := w.runtime.InstantiateModule(ctx, m.compiled, wazero.NewModuleConfig().WithName("").WithStartFunctions())
	if err != nil {
		w.throw("LinkError", "%v", err)
	}
	check := &wasmExtern{Type: wasm.Type{Kind: wasm.Table, Value: wasm.Funcref, Min: 1, Max: 1, HasMax: true}, mod: inst, name: wasm.CheckTable}
	w.setElement(check, 0, &wasmExtern{Type: wasm.Type{Kind: wasm.Func}, name: "f"})
	if inst.ExportedFunction(wasm.Start) != nil {
		w.call(&wasmExtern{make: func() api.Function { return inst.ExportedFunction(wasm.Start) }}, nil)
	}
	var kinds [wasm.Tag + 1][]int // the imports of each kind
	for i, im := range m.Imports {
		kinds[im.Kind] = append(kinds[im.Kind], i)
	}
	type key struct {
		kind  wasm.Kind
		index int
	}
	have := map[key]*wasmExtern{} // (it can have several names)
	var res []any
	for _, ex := range m.Exports {
		if ex.Kind == wasm.Tag { // (there is no WebAssembly.Tag)
			continue
		}
		x := have[key{ex.Kind, ex.Index}]
		if x == nil && ex.Index < len(kinds[ex.Kind]) {
			// what is imported is as it was
			if v := vals[kinds[ex.Kind][ex.Index]]; v != nil {
				if _, isFunc := goja.AssertFunction(v); !isFunc && ex.Kind != wasm.Global {
					x = w.externs[int(v.ToInteger())]
				} else if s, isID := v.Export().(string); isID {
					x = w.externs[int(w.e.vm.ToValue(s).ToInteger())]
				}
			}
		}
		if x == nil {
			x = w.addExtern(&wasmExtern{Type: ex.Type, mod: inst, name: ex.Name, index: ex.Index})
			if ex.Kind == wasm.Func {
				x.make = func() api.Function { return inst.ExportedFunction(x.name) }
			}
		}
		have[key{ex.Kind, ex.Index}] = x
		res = append(res, ex.Name, int(ex.Kind), x.id)
	}
	return res
}

// table returns a module with the functions size, get, set and grow for the
// given table, those of functions with only null for set and grow.
func (w *wasmState) table(x *wasmExtern) api.Module {
	if x.access != nil {
		return x.access
	}
	bd := &wasm.Builder{}
	bd.Import("t", x.name, x.Type)
	i32, val := []wasm.ValueType{wasm.I32}, []wasm.ValueType{x.Value}
	ref := []byte{0x20, 0} // local.get 0
	if x.Value == wasm.Funcref {
		val, ref = nil, []byte{0xD0, byte(wasm.Funcref)} // ref.null
	} else {
		bd.Export("get", wasm.Func, bd.Function(wasm.FuncType{Params: i32, Results: val}, 0x20, 0, 0x25, 0))
	}
	n := byte(len(val)) // (the value is first, if any)
	bd.Export("size", wasm.Func, bd.Function(wasm.FuncType{Results: i32}, 0xFC, 16, 0))
	bd.Export("set", wasm.Func, bd.Function(wasm.FuncType{Params: append(slices.Clone(val), wasm.I32)}, append(append([]byte{0x20, n}, ref...), 0x26, 0)...))
	bd.Export("grow", wasm.Func, bd.Function(wasm.FuncType{Params: append(slices.Clone(val), wasm.I32), Results: i32}, append(append(slices.Clone(ref), 0x20, n), 0xFC, 15, 0)...))
	x.access = w.build(bd, map[string]api.Module{"t": x.mod}, "RuntimeError")
	return x.access
}

// useTable calls the given function for a table, with the given arguments.
func (w *wasmState) useTable(x *wasmExtern, name string, args ...uint64) uint64 {
	r, err := w.table(x).ExportedFunction(name).Call(context.Background(), args...)
	if err != nil {
		panic(w.e.vm.ToValue("RangeError")) // (made one by the prelude)
	}
	if len(r) == 0 {
		return 0
	}
	return r[0]
}

// element returns the function of a table at the given index, or nil.
func (w *wasmState) element(x *wasmExtern, at uint32) *wasmExtern {
	if f := x.elems[at]; f != nil {
		return f
	}
	for _, t := range w.types {
		look := func() (f api.Function) {
			defer func() { recover() }() // (it is null, or of another type)
			return table.LookupFunction(x.mod, uint32(x.index), at, valueTypes(t.Params), valueTypes(t.Results))
		}
		if f := look(); f != nil {
			fx := w.addExtern(&wasmExtern{Type: wasm.Type{Kind: wasm.Func, Func: t}, make: look, free: []api.Function{f}})
			if x.elems == nil {
				x.elems = map[uint32]*wasmExtern{}
			}
			x.elems[at] = fx
			return fx
		}
	}
	return nil
}

// setElement sets the function of a table at the given index: only code of
// a module that has both can do so.
func (w *wasmState) setElement(x *wasmExtern, at uint32, f *wasmExtern) {
	if f.name == "" {
		panic(w.e.vm.NewTypeError("a function of a table cannot be set in another"))
	}
	bd := &wasm.Builder{}
	from, froms := "f", map[string]api.Module{"t": x.mod, "f": f.mod}
	if f.mod == nil { // that of the checks
		from = "check"
	}
	fi := bd.Import(from, f.name, f.Type)
	bd.Import("t", x.name, x.Type)
	bd.Declare(fi)
	bd.Export("set", wasm.Func, bd.Function(wasm.FuncType{Params: []wasm.ValueType{wasm.I32}}, 0x20, 0, 0xD2, byte(fi), 0x26, 0))
	mod := w.build(bd, froms, "RuntimeError")
	if _, err := mod.ExportedFunction("set").Call(context.Background(), uint64(at)); err != nil {
		panic(w.e.vm.ToValue("RangeError"))
	}
	if x.elems == nil {
		x.elems = map[uint32]*wasmExtern{}
	}
	x.elems[at] = f
}

// defineWasm defines the functions of WebAssembly for webassembly.js.
func (e *Engine) defineWasm(set func(name string, f func(call goja.FunctionCall) goja.Value)) {
	vm, w := e.vm, &e.wasm
	w.e = e
	set("wasmLoad", func(call goja.FunctionCall) goja.Value {
		w.start()
		prog, err := goja.Compile("webassembly.js", webassemblySource, false)
		if err == nil {
			var v goja.Value
			if v, err = vm.RunProgram(prog); err == nil {
				return v
			}
		}
		panic(vm.NewGoError(err))
	})
	set("wasmErrors", func(call goja.FunctionCall) goja.Value {
		w.errors = call.Argument(0).ToObject(vm)
		return nil
	})
	data := func(v goja.Value) []byte { return slices.Clone(v.Export().(goja.ArrayBuffer).Bytes()) }
	id := func(call goja.FunctionCall) *wasmExtern { return w.externs[int(call.Argument(0).ToInteger())] }
	u32 := func(v goja.Value) uint32 { return uint32(v.ToInteger()) }

	// wasmCompile(buffer) compiles a module, returning its id;
	// wasmCompileAsync(buffer, resolve, reject) does so without stopping the
	// scripts, giving the id, or the message of the error.
	set("wasmCompile", func(call goja.FunctionCall) goja.Value {
		defer e.pauseLimit()()
		m, err := w.compile(data(call.Argument(0)))
		if err != nil {
			w.throw("CompileError", "%v", err)
		}
		return vm.ToValue(w.addModule(m))
	})
	set("wasmCompileAsync", func(call goja.FunctionCall) goja.Value {
		b := data(call.Argument(0))
		resolve, _ := goja.AssertFunction(call.Argument(1))
		reject, _ := goja.AssertFunction(call.Argument(2))
		go func() {
			m, err := w.compile(b)
			e.Post(func() {
				if err != nil {
					reject(goja.Undefined(), vm.ToValue(err.Error()))
					return
				}
				resolve(goja.Undefined(), vm.ToValue(w.addModule(m)))
			})
		}()
		return nil
	})
	// wasmTypes(module) returns the module, name, kind and whether it is a
	// mutable global of each import, and the name and kind of each export.
	set("wasmTypes", func(call goja.FunctionCall) goja.Value {
		m := w.modules[int(call.Argument(0).ToInteger())]
		var ims, exs []any
		for _, im := range m.Imports {
			ims = append(ims, im.Module, im.Name, im.Kind.String())
		}
		for _, ex := range m.Exports {
			exs = append(exs, ex.Name, ex.Kind.String())
		}
		return vm.NewArray(vm.NewArray(ims...), vm.NewArray(exs...))
	})
	set("wasmCustom", func(call goja.FunctionCall) goja.Value {
		var bs []any
		for _, b := range w.modules[int(call.Argument(0).ToInteger())].Custom[call.Argument(1).String()] {
			bs = append(bs, vm.NewArrayBuffer(slices.Clone(b)))
		}
		return vm.NewArray(bs...)
	})
	set("wasmInstantiate", func(call goja.FunctionCall) goja.Value {
		o := call.Argument(1).ToObject(vm)
		m := w.modules[int(call.Argument(0).ToInteger())]
		vals := make([]goja.Value, len(m.Imports))
		for i := range vals {
			vals[i] = o.Get(fmt.Sprint(i))
		}
		return vm.NewArray(w.instantiate(m, vals)...)
	})
	set("wasmIsRefs", func(call goja.FunctionCall) goja.Value { return vm.ToValue(id(call).Value != wasm.Funcref) })
	set("wasmIsExport", func(call goja.FunctionCall) goja.Value { return vm.ToValue(id(call).name != "") })
	set("wasmFunction", func(call goja.FunctionCall) goja.Value { return w.function(id(call)) })

	// wasmNew(kind, value type, mutable, min, max, value) makes an extern.
	set("wasmNew", func(call goja.FunctionCall) goja.Value {
		t := wasm.Type{Kind: wasm.Kind(call.Argument(0).ToInteger()), Value: wasm.ValueType(call.Argument(1).ToInteger()), Mutable: call.Argument(2).ToBoolean(), Min: u32(call.Argument(3))}
		if v := call.Argument(4); !goja.IsUndefined(v) {
			t.Max, t.HasMax = u32(v), true
		}
		bd := &wasm.Builder{}
		var ref uint64
		switch t.Kind {
		case wasm.Memory:
			bd.Export("x", t.Kind, bd.Memory(t))
		case wasm.Table:
			bd.Export("x", t.Kind, bd.Table(t))
		default:
			v := w.bits(t.Value, call.Argument(5))
			if t.Value == wasm.Externref {
				if ref = v; ref != 0 && !t.Mutable {
					panic(vm.NewTypeError("a constant externref global is not supported"))
				}
			}
			bd.Export("x", t.Kind, bd.Global(t, v))
		}
		x := w.addExtern(&wasmExtern{Type: t, mod: w.build(bd, nil, "RuntimeError"), name: "x"})
		if ref != 0 {
			x.mod.ExportedGlobal("x").(api.MutableGlobal).Set(ref)
		}
		return vm.ToValue(x.id)
	})

	set("wasmBuffer", func(call goja.FunctionCall) goja.Value {
		x := id(call)
		if x.buf == nil {
			mem := x.mod.ExportedMemory(x.name)
			x.size = mem.Size()
			b, _ := mem.Read(0, x.size) // (it is that of the memory)
			ab := vm.NewArrayBuffer(b)
			x.buf = &ab
		}
		return vm.ToValue(*x.buf)
	})
	// wasmGrowMemory returns the pages that there were, or -1.
	set("wasmGrowMemory", func(call goja.FunctionCall) goja.Value {
		x := id(call)
		old, ok := x.mod.ExportedMemory(x.name).Grow(u32(call.Argument(1)))
		if !ok {
			return vm.ToValue(-1)
		}
		if x.buf != nil { // (also for 0)
			x.buf.Detach()
			x.buf = nil
		}
		return vm.ToValue(old)
	})
	set("wasmGlobal", func(call goja.FunctionCall) goja.Value {
		x := id(call)
		return w.value(x.Value, x.mod.ExportedGlobal(x.name).Get())
	})
	set("wasmSetGlobal", func(call goja.FunctionCall) goja.Value {
		x := id(call)
		m, ok := x.mod.ExportedGlobal(x.name).(api.MutableGlobal)
		if !ok || !x.Mutable {
			panic(vm.NewTypeError("the global is not mutable"))
		}
		m.Set(w.bits(x.Value, call.Argument(1)))
		return nil
	})

	set("wasmTableSize", func(call goja.FunctionCall) goja.Value {
		return vm.ToValue(uint32(w.useTable(id(call), "size")))
	})
	// wasmTableGet returns the id of a function (or null), or the value.
	set("wasmTableGet", func(call goja.FunctionCall) goja.Value {
		x, at := id(call), u32(call.Argument(1))
		if x.Value != wasm.Funcref {
			return w.value(x.Value, w.useTable(x, "get", uint64(at)))
		}
		if f := w.element(x, at); f != nil {
			return vm.ToValue(f.id)
		}
		return goja.Null()
	})
	// (the value of a table of functions is the id of one, or null)
	set("wasmTableSet", func(call goja.FunctionCall) goja.Value {
		x, at, v := id(call), u32(call.Argument(1)), call.Argument(2)
		switch {
		case x.Value != wasm.Funcref:
			w.useTable(x, "set", w.ref(v), uint64(at))
		case goja.IsNull(v):
			delete(x.elems, at)
			w.useTable(x, "set", uint64(at))
		default:
			w.setElement(x, at, w.externs[int(v.ToInteger())])
		}
		return nil
	})
	set("wasmTableGrow", func(call goja.FunctionCall) goja.Value {
		x, n := id(call), uint64(u32(call.Argument(1)))
		if x.Value != wasm.Funcref {
			return vm.ToValue(int32(w.useTable(x, "grow", w.ref(call.Argument(2)), n)))
		}
		return vm.ToValue(int32(w.useTable(x, "grow", n)))
	})
}
