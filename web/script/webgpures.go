// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

//go:build !js

package script

import (
	"math"
	"regexp"
	"strconv"

	"github.com/dop251/goja"
	"github.com/oliverbestmann/webgpu/wgpu"
)

// The resources of WebGPU that devices make. One that is not valid has no
// value of the wgpu package: what uses it fails, as in browsers.

// gpuBuffer is a GPUBuffer.
type gpuBuffer struct {
	dev       *gpuDevice
	buf       *wgpu.Buffer
	size      uint64
	usage     uint32
	destroyed bool

	// state is its mapState, of which writes is whether what was mapped
	// is written back.
	state  string
	writes bool

	// mapped is a copy of the part that is mapped, at offset, of which
	// ranges are the parts that the script has.
	mapped []byte
	offset uint64
	ranges []gpuRange

	// mapping is the number of times that it was mapped or unmapped, and
	// pending the promise of mapAsync.
	mapping int
	pending gpuPromise
}

// gpuRange is a mapped range of a buffer.
type gpuRange struct {
	start, end uint64
	buf        goja.ArrayBuffer
}

// gpuTexture is a GPUTexture.
type gpuTexture struct {
	dev           *gpuDevice
	tex           *wgpu.Texture
	size          wgpu.Extent3D
	mips, samples uint32
	dimension     string
	format        wgpu.TextureFormat
	usage         uint32
	destroyed     bool

	// drawn is whether commands that use it were submitted.
	drawn bool
}

func (t *gpuTexture) usable() bool { return t.tex != nil && !t.destroyed }

// gpuView is a GPUTextureView.
type gpuView struct {
	view *wgpu.TextureView
	tex  *gpuTexture
}

type gpuSampler struct{ s *wgpu.Sampler }
type gpuGroupLayout struct{ l *wgpu.BindGroupLayout }
type gpuPipelineLayout struct{ l *wgpu.PipelineLayout }
type gpuRenderPipeline struct{ p *wgpu.RenderPipeline }
type gpuComputePipeline struct{ p *wgpu.ComputePipeline }
type gpuQueries struct {
	q         *wgpu.QuerySet
	typ       string
	count     uint32
	destroyed bool
}

// gpuGroup is a GPUBindGroup, with the resources that it has.
type gpuGroup struct {
	g        *wgpu.BindGroup
	buffers  []*gpuBuffer
	textures []*gpuTexture
}

// unmap ends the mapping of the buffer, writing what the script has written
// if write is set.
func (b *gpuBuffer) unmap(write bool) {
	was := b.state
	if was == "unmapped" {
		return
	}
	b.state = "unmapped"
	b.mapping++
	for _, r := range b.ranges {
		r.buf.Detach()
	}
	mapped := b.mapped
	b.ranges, b.mapped = nil, nil
	if b.buf != nil && !b.destroyed {
		b.dev.check("unmap", func() error {
			if was == "mapped" && write && b.writes && len(mapped) > 0 {
				copy(b.buf.GetMappedRange(uint(b.offset), uint(len(mapped))), mapped)
			}
			return b.buf.TryUnmap()
		})
	}
	if was == "pending" {
		b.dev.e.gpuReject(b.pending, "AbortError", "the buffer was unmapped")
	}
}

// mapAsync maps the given part of the buffer.
func (b *gpuBuffer) mapAsync(p gpuPromise, mode uint32, offset, size uint64) {
	d := b.dev
	bad := ""
	switch {
	case d.lost || b.buf == nil || b.destroyed:
		bad = "the buffer is invalid or destroyed"
	case b.state != "unmapped":
		bad = "the buffer is mapped already"
	case mode != uint32(wgpu.MapModeRead) && mode != uint32(wgpu.MapModeWrite):
		bad = "invalid mode"
	case mode == uint32(wgpu.MapModeRead) && b.usage&uint32(wgpu.BufferUsageMapRead) == 0, mode == uint32(wgpu.MapModeWrite) && b.usage&uint32(wgpu.BufferUsageMapWrite) == 0:
		bad = "the usage of the buffer does not have the mode"
	case offset%8 != 0 || size%4 != 0 || offset > b.size || size > b.size-offset:
		bad = "invalid offset or size"
	}
	if bad != "" {
		d.raise("validation", "mapAsync: "+bad)
		d.e.gpuReject(p, "OperationError", bad)
		return
	}
	b.state, b.pending, b.offset, b.writes = "pending", p, offset, mode == uint32(wgpu.MapModeWrite)
	b.mapping++
	id := b.mapping
	finish := func(ok bool) {
		if b.mapping != id { // (unmapped meanwhile)
			return
		}
		if !ok {
			b.state = "unmapped"
			b.mapping++
			d.e.gpuReject(p, "OperationError", "the buffer could not be mapped")
			return
		}
		b.mapped = make([]byte, size)
		if size > 0 {
			copy(b.mapped, b.buf.GetMappedRange(uint(offset), uint(size)))
		}
		b.state = "mapped"
		p.resolve(goja.Undefined())
	}
	done := d.wait()
	if !d.check("mapAsync", func() error {
		return b.buf.TryMapAsync(wgpu.MapMode(mode), offset, size, func(status wgpu.MapAsyncStatus) {
			done()
			d.e.Post(func() { finish(status == wgpu.MapAsyncStatusSuccess) })
		})
	}) {
		done()
		finish(false)
	}
}

// mappedRange returns the given part of what is mapped to the script.
func (b *gpuBuffer) mappedRange(offset uint64, size goja.Value) goja.Value {
	e := b.dev.e
	end := b.offset + uint64(len(b.mapped))
	if b.state != "mapped" || offset%8 != 0 || offset < b.offset || offset > end {
		e.throwDOM("OperationError", "the range of the buffer is not mapped")
	}
	n := e.gpuInt(size, end-offset, 1<<53)
	if n%4 != 0 || n > end-offset {
		e.throwDOM("OperationError", "the range of the buffer is not mapped")
	}
	for _, r := range b.ranges {
		if offset < r.end && r.start < offset+n {
			e.throwDOM("OperationError", "the range of the buffer was gotten before")
		}
	}
	at := offset - b.offset
	ab := e.vm.NewArrayBuffer(b.mapped[at : at+n : at+n])
	b.ranges = append(b.ranges, gpuRange{offset, offset + n, ab})
	return e.vm.ToValue(ab)
}

var wgslPosition = regexp.MustCompile(`:(\d+):(\d+)`)

// hasDepth and hasStencil return whether the given format has these.
func hasDepth(f wgpu.TextureFormat) bool {
	switch f {
	case wgpu.TextureFormatDepth16Unorm, wgpu.TextureFormatDepth24Plus, wgpu.TextureFormatDepth24PlusStencil8, wgpu.TextureFormatDepth32Float, wgpu.TextureFormatDepth32FloatStencil8:
		return true
	}
	return false
}

// gpuResourceMethods defines the methods that make resources, and those of
// the resources.
func (e *Engine) gpuResourceMethods() {
	vm := e.vm
	on := e.gpuMethods("GPUDevice")
	// create adds a method that makes an object of the given class.
	create := func(name, class string, f func(d *gpuDevice, ds gpuDesc) any) {
		on(name, func(this goja.Value, a gpuArgs) goja.Value {
			d, ds := gpuRef[*gpuDevice](e, this), e.gpuDesc(a.at(0))
			return e.gpuObject(class, f(d, ds), ds)
		})
	}

	create("createBuffer", "GPUBuffer", func(d *gpuDevice, ds gpuDesc) any {
		b := &gpuBuffer{dev: d, size: e.gpuInt(ds.value("size"), 0, 1<<53), usage: ds.u32("usage", 0), state: "unmapped"}
		atCreation := ds.flag("mappedAtCreation")
		if atCreation {
			if b.size%4 != 0 {
				o, err := vm.New(vm.Get("RangeError"), vm.ToValue("the size of a buffer that is mapped at its creation has to be a multiple of 4"))
				if err != nil {
					panic(err)
				}
				panic(o)
			}
			if b.size > 1<<32 {
				e.throwDOM("OperationError", "the buffer is too large")
			}
		}
		if b.usage == 0 || b.usage >= uint32(wgpu.BufferUsageQueryResolve)<<1 {
			d.raise("validation", "createBuffer: invalid usage")
		} else if d.check("createBuffer", func() (err error) {
			// wgpu makes the parts of a buffer zero as they are first used, but
			// not those that are at a dynamic offset, so that a shader could read
			// what was in the memory before: as it is mapped, all of it is zero.
			const bound = uint32(wgpu.BufferUsageUniform | wgpu.BufferUsageStorage)
			zero := !atCreation && b.usage&bound != 0 && b.size > 0 && b.size%4 == 0
			b.buf, err = d.dev.TryCreateBuffer(&wgpu.BufferDescriptor{Label: ds.str("label"), Usage: wgpu.BufferUsage(b.usage), Size: b.size, MappedAtCreation: atCreation || zero})
			if err == nil && zero {
				err = b.buf.TryUnmap()
			}
			return
		}) {
			d.allocate(b.size)
		} else {
			b.buf = nil
		}
		if atCreation {
			b.state, b.writes, b.mapped = "mapped", true, make([]byte, b.size)
		}
		return b
	})
	create("createTexture", "GPUTexture", func(d *gpuDevice, ds gpuDesc) any {
		t := &gpuTexture{dev: d, size: e.gpuExtent(ds.value("size")), mips: ds.u32("mipLevelCount", 1), samples: ds.u32("sampleCount", 1),
			dimension: ds.str("dimension"), format: gpuName[wgpu.TextureFormat](e, ds.value("format")), usage: ds.u32("usage", 0)}
		if t.dimension == "" {
			t.dimension = "2d"
		}
		desc := &wgpu.TextureDescriptor{Label: ds.str("label"), Usage: wgpu.TextureUsage(t.usage), Dimension: gpuEnum(ds, "dimension", wgpu.TextureDimension2D),
			Size: t.size, Format: t.format, MipLevelCount: t.mips, SampleCount: t.samples}
		for _, v := range ds.list("viewFormats") {
			desc.ViewFormats = append(desc.ViewFormats, gpuName[wgpu.TextureFormat](e, v))
		}
		switch {
		case t.usage == 0 || t.usage >= uint32(wgpu.TextureUsageTransientAttachment):
			d.raise("validation", "createTexture: invalid usage")
		case t.mips == 0 || t.samples == 0 || t.size.Width == 0 || t.size.Height == 0 || t.size.DepthOrArrayLayers == 0:
			d.raise("validation", "createTexture: the size, mipLevelCount or sampleCount is 0")
		case d.check("createTexture", func() (err error) {
			t.tex, err = d.dev.TryCreateTexture(desc)
			return
		}):
			d.allocate(uint64(t.size.Width) * uint64(t.size.Height) * uint64(t.size.DepthOrArrayLayers) * uint64(t.samples) * 4)
		default:
			t.tex = nil
		}
		return t
	})
	on("createSampler", func(this goja.Value, a gpuArgs) goja.Value {
		d, ds := gpuRef[*gpuDevice](e, this), e.gpuDesc(a.at(0))
		s := &gpuSampler{}
		desc := &wgpu.SamplerDescriptor{Label: ds.str("label"),
			AddressModeU: gpuEnum(ds, "addressModeU", wgpu.AddressModeClampToEdge),
			AddressModeV: gpuEnum(ds, "addressModeV", wgpu.AddressModeClampToEdge),
			AddressModeW: gpuEnum(ds, "addressModeW", wgpu.AddressModeClampToEdge),
			MagFilter:    gpuEnum(ds, "magFilter", wgpu.FilterModeNearest), MinFilter: gpuEnum(ds, "minFilter", wgpu.FilterModeNearest),
			MipmapFilter: gpuEnum(ds, "mipmapFilter", wgpu.MipmapFilterModeNearest),
			LodMinClamp:  float32(ds.float("lodMinClamp", 0)), LodMaxClamp: float32(ds.float("lodMaxClamp", 32)),
			Compare: gpuEnum(ds, "compare", wgpu.CompareFunctionUndefined), MaxAnisotropy: uint16(min(ds.u32("maxAnisotropy", 1), 16))}
		if desc.MaxAnisotropy == 0 {
			d.raise("validation", "createSampler: maxAnisotropy is 0")
		} else if !d.check("createSampler", func() (err error) { s.s, err = d.dev.TryCreateSampler(desc); return }) {
			s.s = nil
		}
		return e.gpuObject("GPUSampler", s, ds)
	})
	create("createShaderModule", "GPUShaderModule", func(d *gpuDevice, ds gpuDesc) any {
		s := &gpuShader{code: ds.value("code").String()}
		if !d.lost {
			err := d.do(func() (err error) {
				s.mod, err = d.dev.TryCreateShaderModule(&wgpu.ShaderModuleDescriptor{Label: ds.str("label"), WGSLSource: &wgpu.ShaderSourceWGSL{Code: s.code}})
				return
			})
			if err != nil {
				s.mod, s.err = nil, err.Error()
				d.raise("validation", "createShaderModule: "+s.err)
			}
		}
		return s
	})
	create("createBindGroupLayout", "GPUBindGroupLayout", func(d *gpuDevice, ds gpuDesc) any {
		l, desc, bad := &gpuGroupLayout{}, e.groupLayout(ds), ""
		for _, en := range desc.Entries {
			if en.Visibility > 7 {
				bad = "invalid visibility"
			}
			if en.Buffer.Type == 0 && en.Sampler.Type == 0 && en.Texture.SampleType == 0 && en.StorageTexture.Access == 0 {
				bad = "an entry has no type of binding that is supported"
			}
		}
		if bad != "" {
			d.raise("validation", "createBindGroupLayout: "+bad)
		} else if !d.check("createBindGroupLayout", func() (err error) { l.l, err = d.dev.TryCreateBindGroupLayout(desc); return }) {
			l.l = nil
		}
		return l
	})
	create("createPipelineLayout", "GPUPipelineLayout", func(d *gpuDevice, ds gpuDesc) any {
		l := &gpuPipelineLayout{}
		desc := &wgpu.PipelineLayoutDescriptor{Label: ds.str("label")}
		bad := ""
		for _, v := range ds.list("bindGroupLayouts") {
			if isNone(v) {
				bad = "null bind group layouts are not supported"
				continue
			}
			g := gpuRef[*gpuGroupLayout](e, v)
			if g.l == nil {
				bad = "a bind group layout is invalid"
			}
			desc.BindGroupLayouts = append(desc.BindGroupLayouts, g.l)
		}
		if bad != "" {
			d.raise("validation", "createPipelineLayout: "+bad)
		} else if !d.check("createPipelineLayout", func() (err error) { l.l, err = d.dev.TryCreatePipelineLayout(desc); return }) {
			l.l = nil
		}
		return l
	})
	create("createBindGroup", "GPUBindGroup", func(d *gpuDevice, ds gpuDesc) any { return d.bindGroup(ds) })
	create("createRenderPipeline", "GPURenderPipeline", func(d *gpuDevice, ds gpuDesc) any {
		p, err := d.renderPipeline(ds)
		if err != "" {
			d.raise("validation", "createRenderPipeline: "+err)
		}
		return p
	})
	create("createComputePipeline", "GPUComputePipeline", func(d *gpuDevice, ds gpuDesc) any {
		p, err := d.computePipeline(ds)
		if err != "" {
			d.raise("validation", "createComputePipeline: "+err)
		}
		return p
	})
	// (the promises of these are rejected for an error, with no other)
	on("_pipelineAsync", func(this goja.Value, a gpuArgs) goja.Value {
		d, ds, p := gpuRef[*gpuDevice](e, this), e.gpuDesc(a.at(0)), e.gpuPromise(a.at(2), a.at(3))
		class, ref, err := "GPURenderPipeline", any(nil), ""
		if a.at(1).ToBoolean() {
			class = "GPUComputePipeline"
			ref, err = d.computePipeline(ds)
		} else {
			ref, err = d.renderPipeline(ds)
		}
		if err != "" {
			e.gpuReject(p, "GPUPipelineError", err)
		} else {
			p.resolve(goja.Undefined(), e.gpuObject(class, ref, ds))
		}
		return nil
	})
	create("createQuerySet", "GPUQuerySet", func(d *gpuDevice, ds gpuDesc) any {
		q := &gpuQueries{typ: ds.value("type").String(), count: ds.u32("count", 0)}
		desc := &wgpu.QuerySetDescriptor{Label: ds.str("label"), Type: gpuName[wgpu.QueryType](e, ds.value("type")), Count: q.count}
		if !d.check("createQuerySet", func() (err error) { q.q, err = d.dev.TryCreateQuerySet(desc); return }) {
			q.q = nil
		}
		return q
	})

	on = e.gpuMethods("GPUBuffer")
	on("_mapAsync", func(this goja.Value, a gpuArgs) goja.Value {
		b := gpuRef[*gpuBuffer](e, this)
		offset := a.u64(3, 0)
		b.mapAsync(e.gpuPromise(a.at(0), a.at(1)), a.u32(2, 0), offset, a.u64(4, max(b.size, offset)-offset))
		return nil
	})
	on("getMappedRange", func(this goja.Value, a gpuArgs) goja.Value {
		b := gpuRef[*gpuBuffer](e, this)
		return b.mappedRange(a.u64(0, 0), a.at(1))
	})
	on("unmap", func(this goja.Value, a gpuArgs) goja.Value { gpuRef[*gpuBuffer](e, this).unmap(true); return nil })
	on("destroy", func(this goja.Value, a gpuArgs) goja.Value {
		b := gpuRef[*gpuBuffer](e, this)
		b.unmap(false)
		if b.buf != nil && !b.destroyed {
			b.buf.Destroy()
		}
		b.destroyed = true
		return nil
	})
	gpuGetters(e, "GPUBuffer", map[string]func(b *gpuBuffer) any{
		"size":     func(b *gpuBuffer) any { return b.size },
		"usage":    func(b *gpuBuffer) any { return b.usage },
		"mapState": func(b *gpuBuffer) any { return b.state },
	})

	on = e.gpuMethods("GPUTexture")
	on("createView", func(this goja.Value, a gpuArgs) goja.Value {
		t, ds := gpuRef[*gpuTexture](e, this), e.gpuDesc(a.at(0))
		v := &gpuView{tex: t}
		desc := &wgpu.TextureViewDescriptor{Label: ds.str("label"), Format: gpuEnum(ds, "format", wgpu.TextureFormatUndefined),
			Dimension: gpuEnum(ds, "dimension", wgpu.TextureViewDimensionUndefined), BaseMipLevel: ds.u32("baseMipLevel", 0),
			MipLevelCount: ds.u32("mipLevelCount", wgpu.MipLevelCountUndefined), BaseArrayLayer: ds.u32("baseArrayLayer", 0),
			ArrayLayerCount: ds.u32("arrayLayerCount", wgpu.ArrayLayerCountUndefined), Aspect: gpuEnum(ds, "aspect", wgpu.TextureAspectAll)}
		switch {
		case !t.usable():
			t.dev.raise("validation", "createView: the texture is invalid or destroyed")
		case desc.MipLevelCount == 0 || desc.ArrayLayerCount == 0:
			t.dev.raise("validation", "createView: mipLevelCount or arrayLayerCount is 0")
		case !t.dev.check("createView", func() (err error) { v.view, err = t.tex.TryCreateView(desc); return }):
			v.view = nil
		}
		return e.gpuObject("GPUTextureView", v, ds)
	})
	on("destroy", func(this goja.Value, a gpuArgs) goja.Value {
		if t := gpuRef[*gpuTexture](e, this); !t.destroyed {
			t.destroyed = true
			if t.tex != nil {
				t.tex.Destroy()
			}
		}
		return nil
	})
	gpuGetters(e, "GPUTexture", map[string]func(t *gpuTexture) any{
		"width":              func(t *gpuTexture) any { return t.size.Width },
		"height":             func(t *gpuTexture) any { return t.size.Height },
		"depthOrArrayLayers": func(t *gpuTexture) any { return t.size.DepthOrArrayLayers },
		"mipLevelCount":      func(t *gpuTexture) any { return t.mips },
		"sampleCount":        func(t *gpuTexture) any { return t.samples },
		"dimension":          func(t *gpuTexture) any { return t.dimension },
		"format":             func(t *gpuTexture) any { return t.format.String() },
		"usage":              func(t *gpuTexture) any { return t.usage },
	})

	for _, class := range []string{"GPURenderPipeline", "GPUComputePipeline"} {
		e.gpuMethods(class)("_groupLayout", func(this goja.Value, a gpuArgs) goja.Value {
			d := gpuRef[*gpuDevice](e, a.at(0))
			i := a.u32(1, 0)
			l := &gpuGroupLayout{}
			var get func(uint32) *wgpu.BindGroupLayout
			switch p := e.refOf(this).(type) {
			case *gpuRenderPipeline:
				if p.p != nil {
					get = p.p.GetBindGroupLayout
				}
			case *gpuComputePipeline:
				if p.p != nil {
					get = p.p.GetBindGroupLayout
				}
			}
			if get == nil {
				d.raise("validation", "getBindGroupLayout: the pipeline is invalid")
			} else if !d.check("getBindGroupLayout", func() error { l.l = get(i); return nil }) {
				l.l = nil
			}
			return e.gpuObject("GPUBindGroupLayout", l, gpuDesc{e, nil})
		})
	}
	// _messages returns the message of the error of the module, if any,
	// with its line and column.
	e.gpuMethods("GPUShaderModule")("_messages", func(this goja.Value, a gpuArgs) goja.Value {
		s := gpuRef[*gpuShader](e, this)
		if s.err == "" {
			return vm.NewArray()
		}
		line, col := 0, 0
		if m := wgslPosition.FindStringSubmatch(s.err); m != nil {
			line, _ = strconv.Atoi(m[1])
			col, _ = strconv.Atoi(m[2])
		}
		return vm.NewArray(s.err, line, col)
	})
	e.gpuMethods("GPUQuerySet")("destroy", func(this goja.Value, a gpuArgs) goja.Value {
		gpuRef[*gpuQueries](e, this).destroyed = true
		return nil
	})
	gpuGetters(e, "GPUQuerySet", map[string]func(q *gpuQueries) any{
		"type":  func(q *gpuQueries) any { return q.typ },
		"count": func(q *gpuQueries) any { return q.count },
	})
}

// groupLayout returns the given GPUBindGroupLayoutDescriptor.
func (e *Engine) groupLayout(ds gpuDesc) *wgpu.BindGroupLayoutDescriptor {
	desc := &wgpu.BindGroupLayoutDescriptor{Label: ds.str("label")}
	for _, v := range ds.list("entries") {
		d := e.gpuDesc(v)
		en := wgpu.BindGroupLayoutEntry{Binding: d.u32("binding", 0), Visibility: wgpu.ShaderStage(d.u32("visibility", 0))}
		if b := d.sub("buffer"); b.o != nil {
			en.Buffer = wgpu.BufferBindingLayout{Type: gpuEnum(b, "type", wgpu.BufferBindingTypeUniform),
				HasDynamicOffset: b.flag("hasDynamicOffset"), MinBindingSize: b.u64("minBindingSize", 0)}
		}
		if s := d.sub("sampler"); s.o != nil {
			en.Sampler.Type = gpuEnum(s, "type", wgpu.SamplerBindingTypeFiltering)
		}
		if t := d.sub("texture"); t.o != nil {
			en.Texture = wgpu.TextureBindingLayout{SampleType: gpuEnum(t, "sampleType", wgpu.TextureSampleTypeFloat),
				ViewDimension: gpuEnum(t, "viewDimension", wgpu.TextureViewDimension2D), Multisampled: t.flag("multisampled")}
		}
		if t := d.sub("storageTexture"); t.o != nil {
			en.StorageTexture = wgpu.StorageTextureBindingLayout{Access: gpuEnum(t, "access", wgpu.StorageTextureAccessWriteOnly),
				Format: gpuName[wgpu.TextureFormat](e, t.value("format")), ViewDimension: gpuEnum(t, "viewDimension", wgpu.TextureViewDimension2D)}
		}
		desc.Entries = append(desc.Entries, en)
	}
	return desc
}

// bindGroup returns the bind group of the given descriptor.
func (d *gpuDevice) bindGroup(ds gpuDesc) *gpuGroup {
	g, bad := &gpuGroup{}, ""
	layout := gpuRef[*gpuGroupLayout](d.e, ds.value("layout"))
	if layout.l == nil {
		bad = "the layout is invalid"
	}
	desc := &wgpu.BindGroupDescriptor{Label: ds.str("label"), Layout: layout.l}
	for _, v := range ds.list("entries") {
		en := d.e.gpuDesc(v)
		out := wgpu.BindGroupEntry{Binding: en.u32("binding", 0)}
		res := en.value("resource")
		ref := d.e.refOf(res)
		offset, size := uint64(0), uint64(wgpu.WholeSize)
		if ref == nil { // a GPUBufferBinding
			r := d.e.gpuDesc(res)
			ref = gpuRef[*gpuBuffer](d.e, r.value("buffer"))
			offset, size = r.u64("offset", 0), r.u64("size", wgpu.WholeSize)
		}
		switch r := ref.(type) {
		case *gpuBuffer:
			if r.buf == nil {
				bad = "a buffer is invalid"
			} else if size == 0 || offset >= r.size {
				bad = "the size of a buffer binding is 0"
			}
			out.Buffer, out.Offset, out.Size = r.buf, offset, size
			g.buffers = append(g.buffers, r)
		case *gpuSampler:
			if r.s == nil {
				bad = "a sampler is invalid"
			}
			out.Sampler = r.s
		case *gpuView:
			if r.view == nil {
				bad = "a texture view is invalid"
			}
			out.TextureView = r.view
			g.textures = append(g.textures, r.tex)
		case *gpuTexture:
			if !r.usable() || !d.check("createBindGroup", func() (err error) { out.TextureView, err = r.tex.TryCreateView(nil); return }) {
				bad = "a texture is invalid"
			}
			g.textures = append(g.textures, r)
		default:
			panic(d.e.vm.NewTypeError("a resource is not of a type of bind groups"))
		}
		desc.Entries = append(desc.Entries, out)
	}
	if bad != "" {
		d.raise("validation", "createBindGroup: "+bad)
	} else if !d.check("createBindGroup", func() (err error) { g.g, err = d.dev.TryCreateBindGroup(desc); return }) {
		g.g = nil
	}
	return g
}

// pipelineLayout returns the layout of the given pipeline descriptor (nil
// for an automatic one), or what is wrong with it.
func (d *gpuDevice) pipelineLayout(ds gpuDesc) (*wgpu.PipelineLayout, string) {
	v := ds.value("layout")
	if _, ok := v.(*goja.Object); !ok {
		if v.String() != "auto" {
			panic(d.e.vm.NewTypeError("%s is not a layout", v.String()))
		}
		return nil, ""
	}
	l := gpuRef[*gpuPipelineLayout](d.e, v)
	if l.l == nil {
		return nil, "the layout is invalid"
	}
	return l.l, ""
}

func (d *gpuDevice) computePipeline(ds gpuDesc) (*gpuComputePipeline, string) {
	p := &gpuComputePipeline{}
	layout, bad := d.pipelineLayout(ds)
	stage := ds.sub("compute")
	stage.value("module")
	if bad != "" || d.lost {
		return p, bad
	}
	err := d.do(func() error {
		mod, entry, err := d.stage(stage, "compute")
		if err != nil {
			return err
		}
		p.p, err = d.dev.TryCreateComputePipeline(&wgpu.ComputePipelineDescriptor{Label: ds.str("label"), Layout: layout,
			Compute: wgpu.ProgrammableStageDescriptor{Module: mod, EntryPoint: entry}})
		return err
	})
	if err != nil {
		p.p, bad = nil, err.Error()
	}
	return p, bad
}

func (d *gpuDevice) renderPipeline(ds gpuDesc) (*gpuRenderPipeline, string) {
	p := &gpuRenderPipeline{}
	e := d.e
	layout, bad := d.pipelineLayout(ds)
	desc := &wgpu.RenderPipelineDescriptor{Label: ds.str("label"), Layout: layout}

	vertex := ds.sub("vertex")
	vertex.value("module")
	for _, v := range vertex.list("buffers") {
		b := e.gpuDesc(v) // (null for one that is not used)
		l := wgpu.VertexBufferLayout{StepMode: wgpu.VertexStepModeVertex}
		if b.o != nil {
			l = wgpu.VertexBufferLayout{ArrayStride: b.u64("arrayStride", 0), StepMode: gpuEnum(b, "stepMode", wgpu.VertexStepModeVertex)}
		}
		for _, a := range b.list("attributes") {
			at := e.gpuDesc(a)
			l.Attributes = append(l.Attributes, wgpu.VertexAttribute{Format: gpuName[wgpu.VertexFormat](e, at.value("format")), Offset: at.u64("offset", 0), ShaderLocation: at.u32("shaderLocation", 0)})
		}
		desc.Vertex.Buffers = append(desc.Vertex.Buffers, l)
	}
	pr := ds.sub("primitive")
	desc.Primitive = wgpu.PrimitiveState{Topology: gpuEnum(pr, "topology", wgpu.PrimitiveTopologyTriangleList), StripIndexFormat: gpuEnum(pr, "stripIndexFormat", wgpu.IndexFormatUndefined),
		FrontFace: gpuEnum(pr, "frontFace", wgpu.FrontFaceCCW), CullMode: gpuEnum(pr, "cullMode", wgpu.CullModeNone)}
	ms := ds.sub("multisample")
	desc.Multisample = wgpu.MultisampleState{Count: ms.u32("count", 1), Mask: ms.u32("mask", math.MaxUint32), AlphaToCoverageEnabled: ms.flag("alphaToCoverageEnabled")}
	if desc.Multisample.Count == 0 {
		bad = "the count of samples is 0"
	}

	if s := ds.sub("depthStencil"); s.o != nil {
		face := func(f gpuDesc) wgpu.StencilFaceState {
			return wgpu.StencilFaceState{Compare: gpuEnum(f, "compare", wgpu.CompareFunctionAlways), FailOp: gpuEnum(f, "failOp", wgpu.StencilOperationKeep),
				DepthFailOp: gpuEnum(f, "depthFailOp", wgpu.StencilOperationKeep), PassOp: gpuEnum(f, "passOp", wgpu.StencilOperationKeep)}
		}
		st := &wgpu.DepthStencilState{Format: gpuName[wgpu.TextureFormat](e, s.value("format")), DepthCompare: gpuEnum(s, "depthCompare", wgpu.CompareFunctionUndefined),
			StencilFront: face(s.sub("stencilFront")), StencilBack: face(s.sub("stencilBack")), StencilReadMask: s.u32("stencilReadMask", math.MaxUint32),
			StencilWriteMask: s.u32("stencilWriteMask", math.MaxUint32), DepthBias: int32(s.float("depthBias", 0)),
			DepthBiasSlopeScale: float32(s.float("depthBiasSlopeScale", 0)), DepthBiasClamp: float32(s.float("depthBiasClamp", 0))}
		st.DepthWriteEnabled = wgpu.OptionalBoolFalse
		if s.flag("depthWriteEnabled") {
			st.DepthWriteEnabled = wgpu.OptionalBoolTrue
		}
		switch {
		case hasDepth(st.Format):
			if st.DepthCompare == wgpu.CompareFunctionUndefined {
				st.DepthCompare = wgpu.CompareFunctionAlways
			}
		case st.DepthWriteEnabled == wgpu.OptionalBoolTrue:
			bad = "depthWriteEnabled is set for a format without depth"
		default:
			st.DepthWriteEnabled = wgpu.OptionalBoolUndefined
		}
		desc.DepthStencil = st
	}

	fragment := ds.sub("fragment")
	if fragment.o != nil {
		fragment.value("module")
		desc.Fragment = &wgpu.FragmentState{}
		for _, v := range fragment.list("targets") {
			t := e.gpuDesc(v) // (null for one that is not used)
			if t.o == nil {
				desc.Fragment.Targets = append(desc.Fragment.Targets, wgpu.ColorTargetState{})
				continue
			}
			c := wgpu.ColorTargetState{Format: gpuName[wgpu.TextureFormat](e, t.value("format")), WriteMask: wgpu.ColorWriteMask(t.u32("writeMask", 15))}
			if c.WriteMask > wgpu.ColorWriteMaskAll {
				bad = "invalid writeMask"
			}
			if b := t.sub("blend"); b.o != nil {
				part := func(p gpuDesc) wgpu.BlendComponent {
					return wgpu.BlendComponent{Operation: gpuEnum(p, "operation", wgpu.BlendOperationAdd), SrcFactor: gpuEnum(p, "srcFactor", wgpu.BlendFactorOne), DstFactor: gpuEnum(p, "dstFactor", wgpu.BlendFactorZero)}
				}
				c.Blend = &wgpu.BlendState{Color: part(b.sub("color")), Alpha: part(b.sub("alpha"))}
			}
			desc.Fragment.Targets = append(desc.Fragment.Targets, c)
		}
	}
	if bad != "" || d.lost {
		return p, bad
	}
	err := d.do(func() (err error) {
		if desc.Vertex.Module, desc.Vertex.EntryPoint, err = d.stage(vertex, "vertex"); err != nil {
			return err
		}
		if desc.Fragment != nil {
			if desc.Fragment.Module, desc.Fragment.EntryPoint, err = d.stage(fragment, "fragment"); err != nil {
				return err
			}
		}
		p.p, err = d.dev.TryCreateRenderPipeline(desc)
		return err
	})
	if err != nil {
		p.p, bad = nil, err.Error()
	}
	return p, bad
}
