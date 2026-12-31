// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package wasm

import "slices"

// Builder writes a module. The imports of a kind must be added before the
// definitions of it.
type Builder struct {
	types                                                []FuncType
	imports, funcs, tables, mems, globals, exports, code section
	declared                                             []int
	counts                                               [Tag + 1]int
}

// section is a section, with the number of its items.
type section struct {
	n int
	b []byte
}

func (s *section) add(b ...byte) {
	s.n++
	s.b = append(s.b, b...)
}

func appendU32(b []byte, v uint32) []byte {
	for ; v >= 0x80; v >>= 7 {
		b = append(b, byte(v)|0x80)
	}
	return append(b, byte(v))
}

func appendBytes(b, s []byte) []byte { return append(appendU32(b, uint32(len(s))), s...) }

func values(b []byte, vs []ValueType) []byte {
	b = appendU32(b, uint32(len(vs)))
	for _, v := range vs {
		b = append(b, byte(v))
	}
	return b
}

// typ returns the index of the type of a function.
func (bd *Builder) typ(t FuncType) uint32 {
	i := slices.IndexFunc(bd.types, t.Equal)
	if i < 0 {
		i = len(bd.types)
		bd.types = append(bd.types, t)
	}
	return uint32(i)
}

func (bd *Builder) encode(t Type) []byte {
	limits := func(b []byte) []byte {
		if !t.HasMax {
			return appendU32(append(b, 0), t.Min)
		}
		return appendU32(appendU32(append(b, 1), t.Min), t.Max)
	}
	switch t.Kind {
	case Func:
		return appendU32(nil, bd.typ(t.Func))
	case Table:
		return limits([]byte{byte(t.Value)})
	case Memory:
		return limits(nil)
	}
	b := []byte{byte(t.Value), 0}
	if t.Mutable {
		b[1] = 1
	}
	return b
}

func (bd *Builder) index(k Kind) int {
	bd.counts[k]++
	return bd.counts[k] - 1
}

// Import adds an import, returning its index.
func (bd *Builder) Import(module, name string, t Type) int {
	b := appendBytes(appendBytes(nil, []byte(module)), []byte(name))
	bd.imports.add(append(append(b, byte(t.Kind)), bd.encode(t)...)...)
	return bd.index(t.Kind)
}

// Memory adds a memory, returning its index.
func (bd *Builder) Memory(t Type) int {
	bd.mems.add(bd.encode(t)...)
	return bd.index(Memory)
}

// Table adds a table, returning its index.
func (bd *Builder) Table(t Type) int {
	bd.tables.add(bd.encode(t)...)
	return bd.index(Table)
}

// Global adds a global with the given bits as its value (which is null for
// references), returning its index.
func (bd *Builder) Global(t Type, bits uint64) int {
	b := bd.encode(t)
	switch t.Value {
	case I32, I64:
		v := int64(bits)
		if b = append(b, 0x42); t.Value == I32 {
			b[len(b)-1] = 0x41
			v = int64(int32(bits))
		}
		for {
			c := byte(v & 0x7F)
			v >>= 7
			if (v == 0 && c&0x40 == 0) || (v == -1 && c&0x40 != 0) {
				b = append(b, c)
				break
			}
			b = append(b, c|0x80)
		}
	case F32, F64:
		n := 8
		if b = append(b, 0x44); t.Value == F32 {
			b[len(b)-1] = 0x43
			n = 4
		}
		for i := range n {
			b = append(b, byte(bits>>(8*i)))
		}
	case V128:
		b = append(append(b, 0xFD, 0x0C), make([]byte, 16)...)
	default:
		b = append(b, 0xD0, byte(t.Value))
	}
	bd.globals.add(append(b, 0x0B)...)
	return bd.index(Global)
}

// Function adds a function with the given instructions, without the end,
// returning its index.
func (bd *Builder) Function(t FuncType, code ...byte) int {
	bd.funcs.add(appendU32(nil, bd.typ(t))...)
	body := append(append([]byte{0}, code...), 0x0B)
	bd.code.add(appendBytes(nil, body)...)
	return bd.index(Func)
}

// Declare makes the given function one that code can refer to.
func (bd *Builder) Declare(f int) { bd.declared = append(bd.declared, f) }

// Export exports what has the given kind and index.
func (bd *Builder) Export(name string, k Kind, index int) {
	bd.exports.add(appendU32(append(appendBytes(nil, []byte(name)), byte(k)), uint32(index))...)
}

// Bytes returns the module.
func (bd *Builder) Bytes() []byte {
	b := slices.Clone(Header)
	var types, elems section
	for _, t := range bd.types {
		types.add(values(values([]byte{0x60}, t.Params), t.Results)...)
	}
	if len(bd.declared) > 0 {
		e := appendU32([]byte{3, 0}, uint32(len(bd.declared)))
		for _, f := range bd.declared {
			e = appendU32(e, uint32(f))
		}
		elems.add(e...)
	}
	for _, s := range []struct {
		id byte
		*section
	}{{1, &types}, {2, &bd.imports}, {3, &bd.funcs}, {4, &bd.tables}, {5, &bd.mems}, {6, &bd.globals}, {7, &bd.exports}, {9, &elems}, {10, &bd.code}} {
		if s.n > 0 {
			b = appendBytes(append(b, s.id), append(appendU32(nil, uint32(s.n)), s.b...))
		}
	}
	return b
}
