// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

// Package wasm reads the types of the imports and exports of WebAssembly
// modules, and writes small modules that have or pass on memories, tables,
// and globals, which the runtime (wazero) does not have a way to make or to
// import otherwise.
package wasm

import (
	"errors"
	"fmt"
	"slices"
)

// Kind is the kind of an import or export.
type Kind byte

const (
	Func Kind = iota
	Table
	Memory
	Global
	Tag
)

func (k Kind) String() string {
	return [...]string{"function", "table", "memory", "global", "tag"}[min(k, Tag)]
}

// ValueType is the type of a value.
type ValueType byte

const (
	I32       ValueType = 0x7F
	I64       ValueType = 0x7E
	F32       ValueType = 0x7D
	F64       ValueType = 0x7C
	V128      ValueType = 0x7B
	Funcref   ValueType = 0x70
	Externref ValueType = 0x6F
)

// FuncType is the type of a function.
type FuncType struct {
	Params, Results []ValueType
}

// Equal returns whether the types are the same.
func (t FuncType) Equal(o FuncType) bool {
	return slices.Equal(t.Params, o.Params) && slices.Equal(t.Results, o.Results)
}

// Type is the type of an import or export.
type Type struct {
	Kind Kind

	// Func is that of a function.
	Func FuncType

	// Value is the type of a global, or of the elements of a table.
	Value ValueType

	// Mutable is whether a global is.
	Mutable bool

	// Min and Max are the limits of a table or memory, with the Max only
	// if HasMax.
	Min, Max uint32
	HasMax   bool
	Shared   bool
}

// Import is an import of a module.
type Import struct {
	Module, Name string
	Type
}

// Export is an export of a module.
type Export struct {
	Name string

	// Index is that in the space of its kind, in which the imports are
	// first.
	Index int
	Type
}

// Module is what is known of a module.
type Module struct {
	Types   []FuncType
	Imports []Import
	Exports []Export

	// Custom has the custom sections, by name.
	Custom map[string][][]byte

	// spaces are the types of all of each kind, imports first.
	spaces [Tag + 1][]Type
}

// Header is what modules start with.
var Header = []byte{0, 'a', 's', 'm', 1, 0, 0, 0}

// reader reads the parts of a module; it panics with an error at the end.
type reader struct{ b []byte }

var errEnd = errors.New("unexpected end")

func (r *reader) take(n int) []byte {
	if n < 0 || n > len(r.b) {
		panic(errEnd)
	}
	b := r.b[:n]
	r.b = r.b[n:]
	return b
}

func (r *reader) byte() byte { return r.take(1)[0] }

func (r *reader) u32() uint32 {
	var v uint64
	for shift := 0; ; shift += 7 {
		b := r.byte()
		v |= uint64(b&0x7F) << shift
		if b < 0x80 {
			break
		}
		if shift >= 28 {
			panic(errors.New("the integer is too long"))
		}
	}
	return uint32(v)
}

func (r *reader) bytes() []byte  { return r.take(int(r.u32())) }
func (r *reader) string() string { return string(r.bytes()) }

func (r *reader) values() []ValueType {
	b := r.bytes()
	vs := make([]ValueType, len(b))
	for i, v := range b {
		vs[i] = ValueType(v)
	}
	return vs
}

func (r *reader) limits(t *Type) {
	flags := r.byte()
	t.Min = r.u32()
	if t.HasMax = flags&1 != 0; t.HasMax {
		t.Max = r.u32()
	}
	t.Shared = flags&2 != 0
}

// typ reads the type of an import, or of a definition, of the given kind.
func (r *reader) typ(k Kind, m *Module) Type {
	t := Type{Kind: k}
	switch k {
	case Func, Tag:
		if k == Tag {
			r.byte()
		}
		i := int(r.u32())
		if i >= len(m.Types) {
			panic(fmt.Errorf("there is no type %d", i))
		}
		t.Func = m.Types[i]
	case Table:
		t.Value = ValueType(r.byte())
		r.limits(&t)
	case Memory:
		r.limits(&t)
	case Global:
		t.Value = ValueType(r.byte())
		t.Mutable = r.byte() == 1
	default:
		panic(fmt.Errorf("unknown kind %d", k))
	}
	return t
}

// constant skips a constant expression.
func (r *reader) constant() {
	for {
		switch op := r.byte(); op {
		case 0x0B: // end
			return
		case 0x41, 0x42: // i32.const, i64.const
			for r.byte() >= 0x80 {
			}
		case 0x43:
			r.take(4)
		case 0x44:
			r.take(8)
		case 0x23, 0xD0, 0xD2: // global.get, ref.null, ref.func
			r.u32()
		case 0xFD: // v128.const
			r.u32()
			r.take(16)
		case 0x6A, 0x6B, 0x6C, 0x7C, 0x7D, 0x7E: // (of extended constants)
		default:
			panic(fmt.Errorf("unknown instruction 0x%x in a constant", op))
		}
	}
}

// Parse reads a module, without checking the code of its functions.
func Parse(b []byte) (m *Module, err error) {
	defer func() {
		if r := recover(); r != nil {
			e, ok := r.(error)
			if !ok {
				panic(r)
			}
			m, err = nil, e
		}
	}()
	if len(b) < 8 || !slices.Equal(b[:4], Header[:4]) {
		return nil, errors.New("expected magic word 00 61 73 6d")
	}
	if !slices.Equal(b[4:8], Header[4:]) {
		return nil, errors.New("expected version 01 00 00 00")
	}
	m = &Module{Custom: map[string][][]byte{}}
	add := func(t Type) { m.spaces[t.Kind] = append(m.spaces[t.Kind], t) }
	all := &reader{b[8:]}
	for len(all.b) > 0 {
		id := all.byte()
		r := &reader{all.bytes()}
		if id == 0 {
			name := r.string()
			m.Custom[name] = append(m.Custom[name], r.b)
			continue
		}
		each := func(f func()) {
			for range r.u32() {
				f()
			}
		}
		switch id {
		case 1:
			each(func() {
				if form := r.byte(); form != 0x60 {
					panic(fmt.Errorf("unknown type form 0x%x", form))
				}
				m.Types = append(m.Types, FuncType{r.values(), r.values()})
			})
		case 2:
			each(func() {
				im := Import{Module: r.string(), Name: r.string()}
				im.Type = r.typ(Kind(r.byte()), m)
				m.Imports = append(m.Imports, im)
				add(im.Type)
			})
		case 3:
			each(func() { add(r.typ(Func, m)) })
		case 4:
			each(func() { add(r.typ(Table, m)) })
		case 5:
			each(func() { add(r.typ(Memory, m)) })
		case 6:
			each(func() {
				add(r.typ(Global, m))
				r.constant()
			})
		case 13:
			each(func() { add(r.typ(Tag, m)) })
		case 7:
			each(func() {
				ex := Export{Name: r.string()}
				k := Kind(r.byte())
				ex.Index = int(r.u32())
				if k > Tag || ex.Index >= len(m.spaces[k]) {
					panic(fmt.Errorf("the export %q does not exist", ex.Name))
				}
				ex.Type = m.spaces[k][ex.Index]
				m.Exports = append(m.Exports, ex)
			})
		}
	}
	return m, nil
}
