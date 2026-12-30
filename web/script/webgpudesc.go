// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

//go:build !js

package script

import (
	"fmt"
	"math"
	"reflect"
	"strings"
	"sync"

	"github.com/dop251/goja"
	"github.com/oliverbestmann/webgpu/wgpu"
)

// gpuDesc reads a descriptor (dictionary) of WebGPU, whose object is nil if
// it is not given.
type gpuDesc struct {
	e *Engine
	o *goja.Object
}

func (e *Engine) gpuDesc(v goja.Value) gpuDesc {
	if isNone(v) {
		return gpuDesc{e, nil}
	}
	o, ok := v.(*goja.Object)
	if !ok {
		panic(e.vm.NewTypeError("the value is not an object"))
	}
	return gpuDesc{e, o}
}

// get returns the given member, or nil if it is not given (or null).
func (d gpuDesc) get(name string) goja.Value {
	if d.o == nil {
		return nil
	}
	if v := d.o.Get(name); !isNone(v) {
		return v
	}
	return nil
}

// value returns the given member, which throws if it is not given.
func (d gpuDesc) value(name string) goja.Value {
	v := d.get(name)
	if v == nil {
		panic(d.e.vm.NewTypeError("the member %s is needed", name))
	}
	return v
}

func (d gpuDesc) sub(name string) gpuDesc { return d.e.gpuDesc(d.get(name)) }

func (d gpuDesc) str(name string) string {
	if v := d.get(name); v != nil {
		return v.String()
	}
	return ""
}

func (d gpuDesc) flag(name string) bool {
	v := d.get(name)
	return v != nil && v.ToBoolean()
}

func (d gpuDesc) float(name string, def float64) float64 {
	if v := d.get(name); v != nil {
		return v.ToFloat()
	}
	return def
}

func (d gpuDesc) u32(name string, def uint32) uint32 {
	return uint32(d.e.gpuInt(d.get(name), uint64(def), math.MaxUint32))
}
func (d gpuDesc) u64(name string, def uint64) uint64 { return d.e.gpuInt(d.get(name), def, 1<<53) }

func (d gpuDesc) list(name string) []goja.Value { return d.e.gpuList(d.get(name)) }

// gpuInt returns the given integer of a script, which throws if it is
// negative or more than most, or the default if it is not given.
func (e *Engine) gpuInt(v goja.Value, def, most uint64) uint64 {
	if v == nil || goja.IsUndefined(v) {
		return def
	}
	f := math.Trunc(v.ToFloat())
	if !(f >= 0 && f <= float64(most)) {
		panic(e.vm.NewTypeError("the value %s is out of range", v.String()))
	}
	return uint64(f)
}

// gpuList returns the values of the given sequence.
func (e *Engine) gpuList(v goja.Value) []goja.Value {
	if isNone(v) {
		return nil
	}
	var vs []goja.Value
	e.vm.ForOf(v, func(c goja.Value) bool {
		vs = append(vs, c)
		return true
	})
	return vs
}

// isList returns whether the given value is a sequence, not a dictionary.
func (e *Engine) isList(v goja.Value) bool {
	o, ok := v.(*goja.Object)
	return ok && !isNone(o.GetSymbol(goja.SymIterator))
}

// gpuArgs are the arguments of a method.
type gpuArgs struct {
	e  *Engine
	vs []goja.Value
}

func (a gpuArgs) at(i int) goja.Value {
	if i < len(a.vs) {
		return a.vs[i]
	}
	return goja.Undefined()
}

func (a gpuArgs) u32(i int, def uint32) uint32 {
	return uint32(a.e.gpuInt(a.at(i), uint64(def), math.MaxUint32))
}
func (a gpuArgs) u64(i int, def uint64) uint64 { return a.e.gpuInt(a.at(i), def, 1<<53) }

// gpuEnumValue is a type of the names of WebGPU, numbered without gaps.
type gpuEnumValue interface {
	~uint32
	fmt.Stringer
}

// gpuEnums has the values by name of the types of names (see enumNamed).
var gpuEnums sync.Map

// enumNamed returns the value of the given name.
func enumNamed[T gpuEnumValue](name string) (T, bool) {
	t := reflect.TypeFor[T]()
	m, ok := gpuEnums.Load(t)
	if !ok {
		values := map[string]T{}
		for v := T(1); v.String() != ""; v++ {
			if s := v.String(); s != "undefined" && s != "binding-not-used" {
				values[s] = v
			}
		}
		m, _ = gpuEnums.LoadOrStore(t, values)
	}
	v, ok := m.(map[string]T)[name]
	return v, ok
}

// gpuEnum returns the value of the name of the given member, or the default
// if it is not given. It throws for one that is not a name of its type.
func gpuEnum[T gpuEnumValue](d gpuDesc, member string, def T) T {
	v := d.get(member)
	if v == nil {
		return def
	}
	return gpuName[T](d.e, v)
}

func gpuName[T gpuEnumValue](e *Engine, v goja.Value) T {
	x, ok := enumNamed[T](v.String())
	if !ok {
		panic(e.vm.NewTypeError("%s is not a valid %s", v.String(), strings.TrimPrefix(reflect.TypeFor[T]().String(), "wgpu.")))
	}
	return x
}

// numbers returns the numbers of the given sequence or dictionary with the
// given members.
func (e *Engine) numbers(v goja.Value, defs []uint32, members ...string) []uint32 {
	out := append([]uint32{}, defs...)
	if isNone(v) {
		return out
	}
	if e.isList(v) {
		for i, x := range e.gpuList(v) {
			if i < len(out) {
				out[i] = uint32(e.gpuInt(x, 0, math.MaxUint32))
			}
		}
		return out
	}
	d := e.gpuDesc(v)
	for i, m := range members {
		out[i] = d.u32(m, out[i])
	}
	return out
}

// gpuExtent returns the given GPUExtent3D.
func (e *Engine) gpuExtent(v goja.Value) wgpu.Extent3D {
	if isNone(v) {
		panic(e.vm.NewTypeError("a size is needed"))
	}
	n := e.numbers(v, []uint32{0, 1, 1}, "width", "height", "depthOrArrayLayers")
	return wgpu.Extent3D{Width: n[0], Height: n[1], DepthOrArrayLayers: n[2]}
}

// gpuOrigin returns the given GPUOrigin3D.
func (e *Engine) gpuOrigin(v goja.Value) wgpu.Origin3D {
	n := e.numbers(v, []uint32{0, 0, 0}, "x", "y", "z")
	return wgpu.Origin3D{X: n[0], Y: n[1], Z: n[2]}
}

// gpuColor returns the given GPUColor.
func (e *Engine) gpuColor(v goja.Value) wgpu.Color {
	if isNone(v) {
		return wgpu.Color{}
	}
	if e.isList(v) {
		c := [4]float64{}
		for i, x := range e.gpuList(v) {
			if i < 4 {
				c[i] = x.ToFloat()
			}
		}
		return wgpu.Color{R: c[0], G: c[1], B: c[2], A: c[3]}
	}
	d := e.gpuDesc(v)
	return wgpu.Color{R: d.float("r", 0), G: d.float("g", 0), B: d.float("b", 0), A: d.float("a", 0)}
}

// gpuData returns the bytes of the given buffer or view, and the size of
// the units of its offsets.
func (e *Engine) gpuData(v goja.Value) (data []byte, unit uint64) {
	o, ok := v.(*goja.Object)
	if !ok {
		panic(e.vm.NewTypeError("the data is not a buffer"))
	}
	unit = 1
	if _, ok := o.Export().(goja.ArrayBuffer); !ok {
		if _, ok := o.Get("buffer").Export().(goja.ArrayBuffer); !ok {
			panic(e.vm.NewTypeError("the data is not a buffer"))
		}
		if n := o.Get("BYTES_PER_ELEMENT"); !isNone(n) {
			unit = uint64(n.ToInteger())
		}
	}
	return bytesOf(v), unit
}

// gpuTextureInfo returns the given GPUTexelCopyTextureInfo.
func (e *Engine) gpuTextureInfo(v goja.Value) (*wgpu.TexelCopyTextureInfo, *gpuTexture) {
	d := e.gpuDesc(v)
	t := gpuRef[*gpuTexture](e, d.value("texture"))
	return &wgpu.TexelCopyTextureInfo{Texture: t.tex, MipLevel: d.u32("mipLevel", 0), Origin: e.gpuOrigin(d.get("origin")),
		Aspect: gpuEnum(d, "aspect", wgpu.TextureAspectAll)}, t
}

// gpuBufferLayout returns the given GPUTexelCopyBufferLayout, or what is
// wrong with it.
func (e *Engine) gpuBufferLayout(d gpuDesc) (l wgpu.TexelCopyBufferLayout, bad string) {
	l = wgpu.TexelCopyBufferLayout{Offset: d.u64("offset", 0), BytesPerRow: d.u32("bytesPerRow", wgpu.CopyStrideUndefined),
		RowsPerImage: d.u32("rowsPerImage", wgpu.CopyStrideUndefined)}
	if l.BytesPerRow == 0 || l.RowsPerImage == 0 {
		bad = "bytesPerRow or rowsPerImage is 0"
	}
	return
}

// gpuBufferInfo returns the given GPUTexelCopyBufferInfo.
func (e *Engine) gpuBufferInfo(v goja.Value) (*wgpu.TexelCopyBufferInfo, *gpuBuffer, string) {
	d := e.gpuDesc(v)
	b := gpuRef[*gpuBuffer](e, d.value("buffer"))
	l, bad := e.gpuBufferLayout(d)
	return &wgpu.TexelCopyBufferInfo{Layout: l, Buffer: b.buf}, b, bad
}
