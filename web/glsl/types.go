// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package glsl

import (
	"fmt"
	"slices"
	"strings"
)

// Type is a type of a variable, with the value of its constant in WebGL.
type Type uint32

// Scalar is the type of the components of a [Type].
type Scalar int

const (
	Float Scalar = iota
	Int
	Uint
	Bool
	Sampler
)

// typeInfo describes a basic type.
type typeInfo struct {
	gl         Type
	scalar     Scalar
	cols, rows int

	// texture and sampler are the types of the parts of a sampler.
	texture, sampler string
}

// basicTypes has the basic types by name.
var basicTypes = map[string]*typeInfo{
	"float": {0x1406, Float, 1, 1, "", ""}, "vec2": {0x8B50, Float, 1, 2, "", ""}, "vec3": {0x8B51, Float, 1, 3, "", ""}, "vec4": {0x8B52, Float, 1, 4, "", ""},
	"int": {0x1404, Int, 1, 1, "", ""}, "ivec2": {0x8B53, Int, 1, 2, "", ""}, "ivec3": {0x8B54, Int, 1, 3, "", ""}, "ivec4": {0x8B55, Int, 1, 4, "", ""},
	"uint": {0x1405, Uint, 1, 1, "", ""}, "uvec2": {0x8DC6, Uint, 1, 2, "", ""}, "uvec3": {0x8DC7, Uint, 1, 3, "", ""}, "uvec4": {0x8DC8, Uint, 1, 4, "", ""},
	"bool": {0x8B56, Bool, 1, 1, "", ""}, "bvec2": {0x8B57, Bool, 1, 2, "", ""}, "bvec3": {0x8B58, Bool, 1, 3, "", ""}, "bvec4": {0x8B59, Bool, 1, 4, "", ""},
	"mat2": {0x8B5A, Float, 2, 2, "", ""}, "mat3": {0x8B5B, Float, 3, 3, "", ""}, "mat4": {0x8B5C, Float, 4, 4, "", ""},
	"mat2x2": {0x8B5A, Float, 2, 2, "", ""}, "mat3x3": {0x8B5B, Float, 3, 3, "", ""}, "mat4x4": {0x8B5C, Float, 4, 4, "", ""},
	"mat2x3": {0x8B65, Float, 2, 3, "", ""}, "mat2x4": {0x8B66, Float, 2, 4, "", ""}, "mat3x2": {0x8B67, Float, 3, 2, "", ""},
	"mat3x4": {0x8B68, Float, 3, 4, "", ""}, "mat4x2": {0x8B69, Float, 4, 2, "", ""}, "mat4x3": {0x8B6A, Float, 4, 3, "", ""},

	"sampler2D": {0x8B5E, Sampler, 0, 0, "texture2D", "sampler"}, "sampler3D": {0x8B5F, Sampler, 0, 0, "texture3D", "sampler"},
	"samplerCube": {0x8B60, Sampler, 0, 0, "textureCube", "sampler"}, "sampler2DArray": {0x8DC1, Sampler, 0, 0, "texture2DArray", "sampler"},
	"sampler2DShadow": {0x8B62, Sampler, 0, 0, "texture2D", "samplerShadow"}, "samplerCubeShadow": {0x8DC5, Sampler, 0, 0, "textureCube", "samplerShadow"},
	"sampler2DArrayShadow": {0x8DC4, Sampler, 0, 0, "texture2DArray", "samplerShadow"},
	"isampler2D":           {0x8DCA, Sampler, 0, 0, "itexture2D", "sampler"}, "isampler3D": {0x8DCB, Sampler, 0, 0, "itexture3D", "sampler"},
	"isamplerCube": {0x8DCC, Sampler, 0, 0, "itextureCube", "sampler"}, "isampler2DArray": {0x8DCF, Sampler, 0, 0, "itexture2DArray", "sampler"},
	"usampler2D": {0x8DD2, Sampler, 0, 0, "utexture2D", "sampler"}, "usampler3D": {0x8DD3, Sampler, 0, 0, "utexture3D", "sampler"},
	"usamplerCube": {0x8DD4, Sampler, 0, 0, "utextureCube", "sampler"}, "usampler2DArray": {0x8DD7, Sampler, 0, 0, "utexture2DArray", "sampler"},
}

// field is a member of a struct or of a block.
type field struct {
	name, typ string
	array     []int // the sizes of its array, outermost first
}

// layout has the rules for where the members of blocks are.
type layout struct {
	structs map[string][]field
	std140  bool // else std430
}

// hasArray returns whether the given type is a struct that has an array.
func (l *layout) hasArray(typ string) bool {
	return slices.ContainsFunc(l.structs[typ], func(f field) bool { return len(f.array) > 0 || l.hasArray(f.typ) })
}

func roundUp(n, align int) int { return (n + align - 1) / align * align }

// place returns the alignment and size of the given type.
func (l *layout) place(typ string, array []int) (align, size int, err error) {
	if len(array) > 0 {
		if align, size, err = l.place(typ, array[1:]); err != nil {
			return
		}
		if l.std140 {
			align = roundUp(align, 16)
		}
		return align, roundUp(size, align) * array[0], nil
	}
	if ti := basicTypes[typ]; ti != nil {
		if ti.scalar == Sampler {
			return 0, 0, fmt.Errorf("samplers in structs are not supported")
		}
		align = 4 * ti.rows
		if ti.rows == 3 {
			align = 16
		}
		if ti.cols == 1 {
			return align, 4 * ti.rows, nil
		}
		if l.std140 {
			align = 16
		}
		return align, align * ti.cols, nil
	}
	fields, ok := l.structs[typ]
	if !ok {
		return 0, 0, fmt.Errorf("'%s' : undeclared type", typ)
	}
	align = 4
	if l.std140 {
		align = 16
	}
	for _, f := range fields {
		a, s, err := l.place(f.typ, f.array)
		if err != nil {
			return 0, 0, err
		}
		align = max(align, a)
		size = roundUp(size, a) + s
	}
	return align, roundUp(size, align), nil
}

// Value is where a uniform is in its buffer.
type Value struct {
	// Name is its name in WebGL, as lights[1].color or weights[0].
	Name string

	// Type is its type, without its array.
	Type Type

	// Scalar is the type of its components, of which it has Columns
	// vectors of Rows.
	Scalar        Scalar
	Columns, Rows int

	// Count is the length of its array, or 1.
	Count int

	// Offset is where it is, in bytes. Stride is the distance between the
	// elements of its array, and ColumnStride that between its columns.
	Offset, Stride, ColumnStride int
}

// values appends the values of the given variable at the given offset.
func (l *layout) values(vs []Value, name, typ string, array []int, offset int) ([]Value, error) {
	ti := basicTypes[typ]
	if len(array) > 1 || (len(array) == 1 && ti == nil) {
		align, size, err := l.place(typ, array[1:])
		if err != nil {
			return nil, err
		}
		if l.std140 {
			align = roundUp(align, 16)
		}
		for i := range array[0] {
			if vs, err = l.values(vs, fmt.Sprintf("%s[%d]", name, i), typ, array[1:], offset+i*roundUp(size, align)); err != nil {
				return nil, err
			}
		}
		return vs, nil
	}
	if ti == nil {
		for _, f := range l.structs[typ] {
			a, s, err := l.place(f.typ, f.array)
			if err != nil {
				return nil, err
			}
			offset = roundUp(offset, a)
			if vs, err = l.values(vs, name+"."+f.name, f.typ, f.array, offset); err != nil {
				return nil, err
			}
			offset += s
		}
		return vs, nil
	}
	align, size, err := l.place(typ, nil)
	if err != nil {
		return nil, err
	}
	v := Value{Name: name, Type: ti.gl, Scalar: ti.scalar, Columns: ti.cols, Rows: ti.rows, Count: 1, Offset: offset, ColumnStride: align}
	if len(array) == 1 {
		if l.std140 {
			align = roundUp(align, 16)
		}
		v.Name += "[0]"
		v.Count = array[0]
		v.Stride = roundUp(size, align)
	}
	return append(vs, v), nil
}

// arrayText returns the code of the given sizes of an array.
func arrayText(array []int) string {
	var b strings.Builder
	for _, n := range array {
		fmt.Fprintf(&b, "[%d]", n)
	}
	return b.String()
}

// odd returns whether naga does not place the given type in a block as
// std140 does: the code that it makes for Metal has arrays without a
// stride, whose elements are next to each other, and structs that are not
// aligned to 16 bytes, and it has no matrices of 2 rows in std140.
func (l *layout) odd(typ string, array []int) bool {
	if len(array) > 0 {
		std430 := &layout{structs: l.structs}
		align, size, err := std430.place(typ, array[1:])
		return err != nil || roundUp(size, align)%16 != 0 || l.odd(typ, array[1:])
	}
	if ti := basicTypes[typ]; ti != nil {
		return ti.cols > 1 && ti.rows == 2
	}
	std430 := &layout{structs: l.structs}
	align, _, err := std430.place(typ, nil)
	return err != nil || align != 16 || slices.ContainsFunc(l.structs[typ], func(f field) bool { return l.odd(f.typ, f.array) })
}
