// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package wasm

import (
	"context"
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tetratelabs/wazero"
)

// TestBuildParse tests that a module that is built is valid, and is read as
// it was built.
func TestBuildParse(t *testing.T) {
	bd := &Builder{}
	ft := FuncType{[]ValueType{I32, F64}, []ValueType{I32}}
	fi := bd.Import("env", "f", Type{Kind: Func, Func: ft})
	im := bd.Import("env", "mem", Type{Kind: Memory, Min: 1, Max: 300, HasMax: true})
	tb := bd.Table(Type{Kind: Table, Value: Externref, Min: 200})
	vals := []uint64{0, 1, 63, 64, 127, 128, 1 << 31, math.MaxUint32, math.MaxUint64, 1 << 63}
	for i, v := range vals {
		g := bd.Global(Type{Kind: Global, Value: I64, Mutable: true}, v)
		bd.Export("g"+string(rune('0'+i)), Global, g)
	}
	neg := bd.Global(Type{Kind: Global, Value: I32}, math.MaxUint32-4)
	fl := bd.Global(Type{Kind: Global, Value: F64}, math.Float64bits(2.5))
	bd.Global(Type{Kind: Global, Value: Funcref}, 0)
	own := bd.Function(FuncType{nil, []ValueType{I32}}, 0x41, 7)
	bd.Declare(fi)
	bd.Export("own", Func, own)
	bd.Export("f", Func, fi)
	bd.Export("mem", Memory, im)
	bd.Export("tb", Table, tb)
	bd.Export("neg", Global, neg)
	bd.Export("fl", Global, fl)
	b := bd.Bytes()

	m, err := Parse(b)
	require.NoError(t, err)
	assert.Equal(t, []Import{{"env", "f", Type{Kind: Func, Func: ft}}, {"env", "mem", Type{Kind: Memory, Min: 1, Max: 300, HasMax: true}}}, m.Imports)
	require.Len(t, m.Exports, 16)
	assert.Equal(t, Export{"own", 1, Type{Kind: Func, Func: FuncType{[]ValueType{}, []ValueType{I32}}}}, m.Exports[10])
	assert.Equal(t, Export{"tb", 0, Type{Kind: Table, Value: Externref, Min: 200}}, m.Exports[13])

	ctx := context.Background()
	r := wazero.NewRuntime(ctx)
	_, err = r.CompileModule(ctx, b)
	require.NoError(t, err)

	for _, bad := range [][]byte{nil, []byte("\x00asm"), []byte("\x00asm\x02\x00\x00\x00"), b[:len(b)-3], append(append([]byte{}, Header...), 7, 5, 1, 1, 'x', 0, 9)} {
		_, err := Parse(bad)
		assert.Error(t, err)
	}
}

// TestAddChecks tests that the function of the checks is called by loops, and
// that the code is otherwise the same.
func TestAddChecks(t *testing.T) {
	i32 := []ValueType{I32}
	bd := &Builder{}
	// a sum, with a loop in a loop, after instructions with immediates
	bd.Export("sum", Func, bd.Function(FuncType{i32, i32},
		0x41, 0x83, 0x7F, 0x1A, 0x44, 0x03, 0x40, 0x03, 0x40, 0x03, 0x40, 0x03, 0x40, 0x1A, // constants with the bytes of a loop
		0x41, 0, 0x03, 0x00, // loop (param i32) (result i32)
		0x20, 0, 0x6A, 0x20, 0, 0x41, 1, 0x6B, 0x22, 0, 0x0D, 0, 0x0B))
	b := bd.Bytes()
	checked, err := AddChecks(b)
	require.NoError(t, err)

	ctx := context.Background()
	r := wazero.NewRuntime(ctx)
	calls := 0
	_, err = r.NewHostModuleBuilder("host").NewFunctionBuilder().WithFunc(func() {
		if calls++; calls == 7 {
			panic("stop")
		}
	}).Export("f").Instantiate(ctx)
	require.NoError(t, err)
	mod, err := r.InstantiateWithConfig(ctx, checked, wazero.NewModuleConfig().WithName("mod"))
	require.NoError(t, err)
	s := &Builder{}
	f := s.Import("host", "f", Type{Kind: Func})
	s.Import("mod", CheckTable, Type{Kind: Table, Value: Funcref, Min: 1, Max: 1, HasMax: true})
	s.Declare(f)
	s.Export("set", Func, s.Function(FuncType{}, 0x41, 0, 0xD2, byte(f), 0x26, 0))
	sm, err := r.InstantiateWithConfig(ctx, s.Bytes(), wazero.NewModuleConfig().WithName("set"))
	require.NoError(t, err)
	_, err = sm.ExportedFunction("set").Call(ctx)
	require.NoError(t, err)

	res, err := mod.ExportedFunction("sum").Call(ctx, 1000)
	require.NoError(t, err)
	assert.Equal(t, []uint64{500500}, res)
	assert.Equal(t, 0, calls)
	res, err = mod.ExportedFunction("sum").Call(ctx, 3*checkEvery)
	require.NoError(t, err)
	assert.Equal(t, uint32(3*checkEvery*(3*checkEvery+1)/2), uint32(res[0]))
	assert.Equal(t, 3, calls)
	_, err = mod.ExportedFunction("sum").Call(ctx, 1<<30)
	assert.ErrorContains(t, err, "stop")
}
