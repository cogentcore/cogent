// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package wasm

import (
	"fmt"
	"slices"
)

// The names of what [AddChecks] exports.
const (
	// CheckTable is a table with the function to call at 0.
	CheckTable = "\x00check"

	// Start is the start function, if there is one.
	Start = "\x00start"
)

// checkEvery is the number of turns of loops for each check.
const checkEvery = 1 << 14

// AddChecks returns the given module with code that calls a function every
// so many turns of its loops, which can stop it, and which lets the Go
// runtime stop the goroutine: it can not while compiled code runs, which would
// hold up the garbage collection, and so all of the program. (wazero can
// check for that itself, but at each turn, with which loops are up to 25
// times slower.)
//
// The function, which has no parameters or results, must be put in
// [CheckTable] before any function is called, so [Start] is to be called
// after that, instead of by the runtime.
func AddChecks(b []byte) (res []byte, err error) {
	m, err := Parse(b)
	if err != nil {
		return nil, err
	}
	defer func() {
		if r := recover(); r != nil {
			e, ok := r.(error)
			if !ok {
				panic(r)
			}
			res, err = nil, e
		}
	}()
	// (all is added at the end of its section, so that no index changes)
	typ, table, global := len(m.Types), len(m.spaces[Table]), len(m.spaces[Global])
	exports := section{1, append(appendBytes(nil, []byte(CheckTable)), appendU32([]byte{byte(Table)}, uint32(table))...)}

	type sect struct {
		id byte
		b  []byte
	}
	var sects []sect
	for all := (&reader{b[8:]}); len(all.b) > 0; {
		s := sect{all.byte(), all.bytes()}
		if s.id == 8 {
			f := (&reader{s.b}).u32()
			exports.add(append(appendBytes(nil, []byte(Start)), appendU32([]byte{byte(Func)}, f)...)...)
			continue
		}
		sects = append(sects, s)
	}
	// order is the order of the sections
	order := []byte{1, 2, 3, 4, 5, 13, 6, 7, 8, 9, 12, 10, 11}
	add := func(id byte, items section) {
		at := len(sects)
		for i, s := range sects {
			if s.id == id {
				r := &reader{s.b}
				n := r.u32()
				sects[i].b = append(appendU32(nil, n+uint32(items.n)), append(slices.Clone(r.b), items.b...)...)
				return
			}
			if s.id != 0 && slices.Index(order, s.id) > slices.Index(order, id) {
				at = min(at, i)
			}
		}
		sects = slices.Insert(sects, at, sect{id, append(appendU32(nil, uint32(items.n)), items.b...)})
	}
	add(1, section{1, []byte{0x60, 0, 0}})
	add(4, section{1, []byte{byte(Funcref), 1, 1, 1}})
	add(6, section{1, append(constant([]byte{byte(I32), 1}, checkEvery), 0x0B)})
	add(7, exports)

	get, set := appendU32([]byte{0x23}, uint32(global)), appendU32([]byte{0x24}, uint32(global))
	check := slices.Concat(get, []byte{0x41, 1, 0x6B}, set, get, // global -= 1
		[]byte{0x45, 0x04, 0x40}, constant(nil, checkEvery), set, // if global == 0 { global = checkEvery
		appendU32(appendU32([]byte{0x41, 0, 0x11}, uint32(typ)), uint32(table)), []byte{0x0B}) // table[0]() }
	res = slices.Clone(Header)
	for _, s := range sects {
		if s.id == 10 {
			r := &reader{s.b}
			n := r.u32()
			code := make([]byte, 0, len(s.b)*9/8)
			code = appendU32(code, n)
			for range n {
				code = appendBytes(code, checkedBody(r.bytes(), check))
			}
			s.b = code
		}
		res = appendBytes(append(res, s.id), s.b)
	}
	return res, nil
}

// constant appends the instruction for a constant that is not negative.
func constant(b []byte, v uint32) []byte {
	b = append(b, 0x41)
	for v >= 0x40 {
		b = append(b, byte(v)|0x80)
		v >>= 7
	}
	return append(b, byte(v))
}

// checkedBody returns the given body of a function with the given code at
// the start of each loop.
func checkedBody(b, check []byte) []byte {
	r := &reader{b}
	for range r.u32() { // the locals
		r.u32()
		r.byte()
	}
	var res []byte
	from := 0
	for len(r.b) > 0 {
		op := r.byte()
		r.immediates(op)
		if op == 0x03 {
			at := len(b) - len(r.b)
			res = append(append(res, b[from:at]...), check...)
			from = at
		}
	}
	if from == 0 {
		return b
	}
	return append(res, b[from:]...)
}

// leb skips an integer of any size.
func (r *reader) leb() {
	for r.byte() >= 0x80 {
	}
}

func (r *reader) lebs(n int) {
	for range n {
		r.leb()
	}
}

// immediates skips what follows the given opcode in an instruction.
func (r *reader) immediates(op byte) {
	switch {
	case op == 0x0E: // br_table
		r.lebs(int(r.u32()) + 1)
	case op == 0x1C: // select
		r.bytes()
	case op == 0x1F: // try_table
		r.leb()
		for range r.u32() {
			if r.byte() < 2 {
				r.leb()
			}
			r.leb()
		}
	case op == 0x43:
		r.take(4)
	case op == 0x44:
		r.take(8)
	case op == 0x11, op == 0x13, op >= 0x28 && op <= 0x3E: // indirect calls, and memory
		r.lebs(2)
	case op >= 0x02 && op <= 0x04, op == 0x08, op == 0x0C, op == 0x0D, op == 0x10, op == 0x12,
		op >= 0x20 && op <= 0x26, op >= 0x3F && op <= 0x42, op == 0xD0, op == 0xD2:
		r.leb()
	case op == 0xFC:
		switch sub := r.u32(); {
		case sub < 8:
		case sub == 8, sub == 10, sub == 12, sub == 14:
			r.lebs(2)
		case sub < 18:
			r.leb()
		default:
			panic(fmt.Errorf("unknown instruction 0xfc %d", sub))
		}
	case op == 0xFD:
		switch sub := r.u32(); {
		case sub < 12, sub == 92, sub == 93:
			r.lebs(2)
		case sub < 14:
			r.take(16)
		case sub >= 21 && sub <= 34:
			r.byte()
		case sub >= 84 && sub <= 91:
			r.lebs(2)
			r.byte()
		}
	case op <= 0x01, op == 0x05, op == 0x0A, op == 0x0B, op == 0x0F, op == 0x1A, op == 0x1B, op >= 0x45 && op <= 0xC4, op == 0xD1:
	default:
		panic(fmt.Errorf("unknown instruction 0x%x", op))
	}
}
