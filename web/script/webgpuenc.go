// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

//go:build !js

package script

import (
	"encoding/binary"

	"github.com/dop251/goja"
	"github.com/oliverbestmann/webgpu/wgpu"
)

// The encoders of WebGPU, whose commands are recorded, and encoded when the
// encoder is finished.

// gpuUses are the resources that commands use, which have to be usable when
// they are submitted.
type gpuUses struct {
	buffers  map[*gpuBuffer]struct{}
	textures map[*gpuTexture]struct{}
	groups   map[*gpuGroup]struct{}
}

func gpuUse[T comparable](m *map[T]struct{}, v T) {
	if *m == nil {
		*m = map[T]struct{}{}
	}
	(*m)[v] = struct{}{}
}

// invalid returns what is wrong with the resources, if anything.
func (u *gpuUses) invalid() string {
	buffer := func(b *gpuBuffer) string {
		if b.buf == nil || b.destroyed {
			return "a buffer is destroyed"
		}
		if b.state != "unmapped" {
			return "a buffer is mapped"
		}
		return ""
	}
	for b := range u.buffers {
		if s := buffer(b); s != "" {
			return s
		}
	}
	for t := range u.textures {
		if !t.usable() {
			return "a texture is destroyed"
		}
	}
	for g := range u.groups {
		for _, b := range g.buffers {
			if s := buffer(b); s != "" {
				return s
			}
		}
		for _, t := range g.textures {
			if !t.usable() {
				return "a texture is destroyed"
			}
		}
	}
	return ""
}

// gpuCommands is a GPUCommandBuffer.
type gpuCommands struct {
	dev       *gpuDevice
	buf       *wgpu.CommandBuffer // nil if invalid
	uses      gpuUses
	submitted bool
}

// gpuEncoder is a GPUCommandEncoder.
type gpuEncoder struct {
	dev      *gpuDevice
	commands []func(enc *wgpu.CommandEncoder) error
	uses     gpuUses
	err      string // the first error
	open     *gpuPass
	finished bool
}

func (c *gpuEncoder) fail(what, msg string) {
	if c.err == "" {
		c.err = what + ": " + msg
	}
}

// add records a command, unless the encoder cannot have it.
func (c *gpuEncoder) add(what string, f func(enc *wgpu.CommandEncoder) error) {
	switch {
	case c.finished:
		c.dev.raise("validation", what+": the encoder is finished")
	case c.open != nil:
		c.fail(what, "a pass is open")
	default:
		c.commands = append(c.commands, f)
	}
}

func (c *gpuEncoder) buffer(what string, b *gpuBuffer) {
	if b.buf == nil {
		c.fail(what, "the buffer is invalid")
	}
	gpuUse(&c.uses.buffers, b)
}

func (c *gpuEncoder) texture(what string, t *gpuTexture) {
	if t.tex == nil {
		c.fail(what, "the texture is invalid")
	}
	gpuUse(&c.uses.textures, t)
}

// finish encodes the commands.
func (c *gpuEncoder) finish(label string) *gpuCommands {
	d := c.dev
	out := &gpuCommands{dev: d}
	if c.finished {
		d.raise("validation", "finish: the encoder is finished already")
		return out
	}
	if c.open != nil {
		c.fail("finish", "a pass is open")
	}
	c.finished = true
	if c.err != "" {
		d.raise("validation", c.err)
		return out
	}
	// (what is destroyed cannot be encoded in all cases)
	if bad := c.uses.invalid(); bad != "" && bad != "a buffer is mapped" {
		d.raise("validation", "finish: "+bad)
		return out
	}
	if d.check("finish", func() error {
		enc, err := d.dev.TryCreateCommandEncoder(&wgpu.CommandEncoderDescriptor{Label: label})
		if err != nil {
			return err
		}
		defer enc.Release()
		for _, f := range c.commands {
			if err := f(enc); err != nil {
				return err
			}
		}
		out.buf, err = enc.TryFinish(&wgpu.CommandBufferDescriptor{Label: label})
		return err
	}) {
		out.uses = c.uses
	} else {
		out.buf = nil
	}
	c.commands = nil
	return out
}

// gpuPass is a GPURenderPassEncoder, a GPUComputePassEncoder, or a
// GPURenderBundleEncoder or its GPURenderBundle, which are those with no
// encoder: the commands of a bundle are encoded in the passes that run it.
type gpuPass struct {
	dev     *gpuDevice
	enc     *gpuEncoder
	uses    *gpuUses
	render  []func(p *wgpu.RenderPassEncoder)
	compute []func(p *wgpu.ComputePassEncoder)
	err     string
	ended   bool
}

func (p *gpuPass) fail(what, msg string) {
	if p.err == "" {
		p.err = what + ": " + msg
	}
}

// usable returns whether the pass can have more commands.
func (p *gpuPass) usable(what string) bool {
	if p.ended {
		if p.enc != nil && !p.enc.finished {
			p.enc.fail(what, "the pass has ended")
		} else {
			p.dev.raise("validation", what+": the pass has ended")
		}
		return false
	}
	return true
}

func (p *gpuPass) buffer(what string, b *gpuBuffer) bool {
	if b.buf == nil {
		p.fail(what, "the buffer is invalid")
		return false
	}
	gpuUse(&p.uses.buffers, b)
	return true
}

// end ends the pass, whose commands are then those of its encoder.
func (p *gpuPass) end() {
	if !p.usable("end") {
		return
	}
	p.ended = true
	p.enc.open = nil
	if p.err != "" && p.enc.err == "" {
		p.enc.err = p.err
	}
}

// gpuEncoderMethods defines the methods of encoders.
func (e *Engine) gpuEncoderMethods() {
	on := e.gpuMethods("GPUDevice")
	on("createCommandEncoder", func(this goja.Value, a gpuArgs) goja.Value {
		return e.gpuObject("GPUCommandEncoder", &gpuEncoder{dev: gpuRef[*gpuDevice](e, this)}, e.gpuDesc(a.at(0)))
	})
	on("createRenderBundleEncoder", func(this goja.Value, a gpuArgs) goja.Value {
		ds := e.gpuDesc(a.at(0))
		ds.value("colorFormats")
		return e.gpuObject("GPURenderBundleEncoder", &gpuPass{dev: gpuRef[*gpuDevice](e, this), uses: &gpuUses{}}, ds)
	})
	e.gpuMethods("GPURenderBundleEncoder")("finish", func(this goja.Value, a gpuArgs) goja.Value {
		p := gpuRef[*gpuPass](e, this)
		b := &gpuPass{dev: p.dev, uses: p.uses, render: p.render, err: p.err, ended: true}
		if p.usable("finish") {
			p.ended = true
			if p.err != "" {
				p.dev.raise("validation", p.err)
			}
		}
		return e.gpuObject("GPURenderBundle", b, e.gpuDesc(a.at(0)))
	})

	on = e.gpuMethods("GPUCommandEncoder")
	on("finish", func(this goja.Value, a gpuArgs) goja.Value {
		ds := e.gpuDesc(a.at(0))
		return e.gpuObject("GPUCommandBuffer", gpuRef[*gpuEncoder](e, this).finish(ds.str("label")), ds)
	})
	on("beginRenderPass", func(this goja.Value, a gpuArgs) goja.Value {
		ds := e.gpuDesc(a.at(0))
		return e.gpuObject("GPURenderPassEncoder", gpuRef[*gpuEncoder](e, this).beginRender(ds), ds)
	})
	on("beginComputePass", func(this goja.Value, a gpuArgs) goja.Value {
		c, ds := gpuRef[*gpuEncoder](e, this), e.gpuDesc(a.at(0))
		p := &gpuPass{dev: c.dev, enc: c, uses: &c.uses}
		desc := &wgpu.ComputePassDescriptor{Label: ds.str("label"), TimestampWrites: c.timestamps(ds)}
		c.add("beginComputePass", func(enc *wgpu.CommandEncoder) error {
			cp := enc.BeginComputePass(desc)
			for _, f := range p.compute {
				f(cp)
			}
			err := cp.TryEnd()
			cp.Release()
			return err
		})
		if c.finished || c.open != nil {
			p.ended = true
		} else {
			c.open = p
		}
		return e.gpuObject("GPUComputePassEncoder", p, ds)
	})
	on("copyBufferToBuffer", func(this goja.Value, a gpuArgs) goja.Value {
		const what = "copyBufferToBuffer"
		c, src := gpuRef[*gpuEncoder](e, this), gpuRef[*gpuBuffer](e, a.at(0))
		var dst *gpuBuffer
		var from, to, size uint64
		if o, ok := e.refOf(a.at(1)).(*gpuBuffer); ok { // (source, destination, size)
			dst, size = o, a.u64(2, src.size)
		} else {
			from, dst, to = a.u64(1, 0), gpuRef[*gpuBuffer](e, a.at(2)), a.u64(3, 0)
			size = a.u64(4, max(src.size, from)-from)
		}
		c.buffer(what, src)
		c.buffer(what, dst)
		c.add(what, func(enc *wgpu.CommandEncoder) error {
			if size == 0 {
				return nil
			}
			return enc.TryCopyBufferToBuffer(src.buf, from, dst.buf, to, size)
		})
		return nil
	})
	on("copyBufferToTexture", func(this goja.Value, a gpuArgs) goja.Value {
		const what = "copyBufferToTexture"
		c := gpuRef[*gpuEncoder](e, this)
		src, b, bad := e.gpuBufferInfo(a.at(0))
		dst, t := e.gpuTextureInfo(a.at(1))
		size := e.gpuExtent(a.at(2))
		if bad != "" {
			c.fail(what, bad)
		}
		c.buffer(what, b)
		c.texture(what, t)
		c.add(what, func(enc *wgpu.CommandEncoder) error { return enc.TryCopyBufferToTexture(src, dst, &size) })
		return nil
	})
	on("copyTextureToBuffer", func(this goja.Value, a gpuArgs) goja.Value {
		const what = "copyTextureToBuffer"
		c := gpuRef[*gpuEncoder](e, this)
		src, t := e.gpuTextureInfo(a.at(0))
		dst, b, bad := e.gpuBufferInfo(a.at(1))
		size := e.gpuExtent(a.at(2))
		if bad != "" {
			c.fail(what, bad)
		}
		c.buffer(what, b)
		c.texture(what, t)
		c.add(what, func(enc *wgpu.CommandEncoder) error { return enc.TryCopyTextureToBuffer(src, dst, &size) })
		return nil
	})
	on("copyTextureToTexture", func(this goja.Value, a gpuArgs) goja.Value {
		const what = "copyTextureToTexture"
		c := gpuRef[*gpuEncoder](e, this)
		src, t := e.gpuTextureInfo(a.at(0))
		dst, o := e.gpuTextureInfo(a.at(1))
		size := e.gpuExtent(a.at(2))
		c.texture(what, t)
		c.texture(what, o)
		c.add(what, func(enc *wgpu.CommandEncoder) error { return enc.TryCopyTextureToTexture(src, dst, &size) })
		return nil
	})
	on("clearBuffer", func(this goja.Value, a gpuArgs) goja.Value {
		const what = "clearBuffer"
		c, b := gpuRef[*gpuEncoder](e, this), gpuRef[*gpuBuffer](e, a.at(0))
		from := a.u64(1, 0)
		size := a.u64(2, max(b.size, from)-from)
		c.buffer(what, b)
		c.add(what, func(enc *wgpu.CommandEncoder) error {
			if size == 0 {
				return nil
			}
			return enc.TryClearBuffer(b.buf, from, size)
		})
		return nil
	})
	on("resolveQuerySet", func(this goja.Value, a gpuArgs) goja.Value {
		const what = "resolveQuerySet"
		c, q, b := gpuRef[*gpuEncoder](e, this), gpuRef[*gpuQueries](e, a.at(0)), gpuRef[*gpuBuffer](e, a.at(3))
		first, count, to := a.u32(1, 0), a.u32(2, 0), a.u64(4, 0)
		if q.q == nil || q.destroyed {
			c.fail(what, "the query set is invalid or destroyed")
		}
		c.buffer(what, b)
		c.add(what, func(enc *wgpu.CommandEncoder) error {
			if count == 0 {
				return nil
			}
			return enc.TryResolveQuerySet(q.q, first, count, b.buf, to)
		})
		return nil
	})

	// (the groups and markers are only for debuggers)
	for _, class := range []string{"GPUCommandEncoder", "GPURenderPassEncoder", "GPUComputePassEncoder", "GPURenderBundleEncoder"} {
		on := e.gpuMethods(class)
		for _, name := range []string{"pushDebugGroup", "popDebugGroup", "insertDebugMarker"} {
			on(name, func(this goja.Value, a gpuArgs) goja.Value { return nil })
		}
	}
	e.gpuComputeMethods()
	e.gpuRenderMethods("GPURenderPassEncoder")
	e.gpuRenderMethods("GPURenderBundleEncoder")
	e.gpuRenderPassMethods()
}

// timestamps returns the timestampWrites of the given descriptor of a pass.
func (c *gpuEncoder) timestamps(ds gpuDesc) *wgpu.PassTimestampWrites {
	t := ds.sub("timestampWrites")
	if t.o == nil {
		return nil
	}
	q := gpuRef[*gpuQueries](c.dev.e, t.value("querySet"))
	if q.q == nil || q.destroyed {
		c.fail("timestampWrites", "the query set is invalid or destroyed")
	}
	return &wgpu.PassTimestampWrites{QuerySet: q.q, BeginningOfPassWriteIndex: t.u32("beginningOfPassWriteIndex", wgpu.QuerySetIndexUndefined),
		EndOfPassWriteIndex: t.u32("endOfPassWriteIndex", wgpu.QuerySetIndexUndefined)}
}

// view returns the view of the given value for a pass: a texture view, or a
// texture for all of it.
func (c *gpuEncoder) view(v goja.Value) *wgpu.TextureView {
	const what = "beginRenderPass"
	e := c.dev.e
	if t, ok := e.refOf(v).(*gpuTexture); ok {
		c.texture(what, t)
		var view *wgpu.TextureView
		if !t.usable() || !c.dev.check(what, func() (err error) { view, err = t.tex.TryCreateView(nil); return }) {
			c.fail(what, "a texture is invalid")
		}
		return view
	}
	w := gpuRef[*gpuView](e, v)
	if w.view == nil {
		c.fail(what, "a texture view is invalid")
	}
	c.texture(what, w.tex)
	return w.view
}

// beginRender begins a render pass.
func (c *gpuEncoder) beginRender(ds gpuDesc) *gpuPass {
	const what = "beginRenderPass"
	e := c.dev.e
	p := &gpuPass{dev: c.dev, enc: c, uses: &c.uses}
	desc := &wgpu.RenderPassDescriptor{Label: ds.str("label"), TimestampWrites: c.timestamps(ds)}
	for _, v := range ds.list("colorAttachments") {
		a := e.gpuDesc(v) // (null for one that is not used)
		at := wgpu.RenderPassColorAttachment{}
		if a.o != nil {
			at = wgpu.RenderPassColorAttachment{View: c.view(a.value("view")), LoadOp: gpuEnum(a, "loadOp", wgpu.LoadOpLoad),
				StoreOp: gpuEnum(a, "storeOp", wgpu.StoreOpStore), ClearValue: e.gpuColor(a.get("clearValue"))}
			if r := a.get("resolveTarget"); r != nil {
				at.ResolveTarget = c.view(r)
			}
			if a.get("depthSlice") != nil {
				c.fail(what, "depthSlice is not supported")
			}
		}
		desc.ColorAttachments = append(desc.ColorAttachments, at)
	}
	if a := ds.sub("depthStencilAttachment"); a.o != nil {
		// (an operation is only given for the parts that the format has)
		desc.DepthStencilAttachment = &wgpu.RenderPassDepthStencilAttachment{View: c.view(a.value("view")),
			DepthLoadOp: gpuEnum(a, "depthLoadOp", wgpu.LoadOpUndefined), DepthStoreOp: gpuEnum(a, "depthStoreOp", wgpu.StoreOpUndefined),
			DepthClearValue: float32(a.float("depthClearValue", 0)), DepthReadOnly: a.flag("depthReadOnly"),
			StencilLoadOp: gpuEnum(a, "stencilLoadOp", wgpu.LoadOpUndefined), StencilStoreOp: gpuEnum(a, "stencilStoreOp", wgpu.StoreOpUndefined),
			StencilClearValue: a.u32("stencilClearValue", 0), StencilReadOnly: a.flag("stencilReadOnly")}
		if v := desc.DepthStencilAttachment.DepthClearValue; !(v >= 0 && v <= 1) {
			c.fail(what, "depthClearValue is not from 0 to 1")
		}
	}
	if ds.get("occlusionQuerySet") != nil {
		c.fail(what, "occlusion queries are not supported")
	}
	c.add(what, func(enc *wgpu.CommandEncoder) error {
		rp, err := enc.TryBeginRenderPass(desc)
		if err != nil {
			return err
		}
		for _, f := range p.render {
			f(rp)
		}
		err = rp.TryEnd()
		rp.Release()
		return err
	})
	if c.finished || c.open != nil {
		p.ended = true
	} else {
		c.open = p
	}
	return p
}

// setGroup returns the arguments of setBindGroup, with whether there is a
// group to set.
func (e *Engine) setGroup(p *gpuPass, a gpuArgs) (index uint32, group *gpuGroup, offsets []uint32, ok bool) {
	const what = "setBindGroup"
	if !p.usable(what) {
		return
	}
	index = a.u32(0, 0)
	if isNone(a.at(1)) {
		return
	}
	group = gpuRef[*gpuGroup](e, a.at(1))
	if group.g == nil {
		p.fail(what, "the bind group is invalid")
		return
	}
	gpuUse(&p.uses.groups, group)
	switch {
	case len(a.vs) >= 5: // (data, start, length)
		data, unit := e.gpuData(a.at(2))
		start, n := a.u64(3, 0), a.u64(4, 0)
		if unit != 4 || start > uint64(len(data)/4) || n > uint64(len(data)/4)-start {
			panic(e.vm.NewTypeError("invalid offsets of a bind group"))
		}
		for i := start; i < start+n; i++ {
			offsets = append(offsets, binary.LittleEndian.Uint32(data[i*4:]))
		}
	default:
		for _, v := range e.gpuList(a.at(2)) {
			offsets = append(offsets, uint32(e.gpuInt(v, 0, 1<<32-1)))
		}
	}
	return index, group, offsets, true
}

func (e *Engine) gpuComputeMethods() {
	on := e.gpuMethods("GPUComputePassEncoder")
	on("end", func(this goja.Value, a gpuArgs) goja.Value { gpuRef[*gpuPass](e, this).end(); return nil })
	add := func(name string, f func(p *gpuPass, a gpuArgs) func(cp *wgpu.ComputePassEncoder)) {
		on(name, func(this goja.Value, a gpuArgs) goja.Value {
			p := gpuRef[*gpuPass](e, this)
			if p.usable(name) {
				if c := f(p, a); c != nil {
					p.compute = append(p.compute, c)
				}
			}
			return nil
		})
	}
	add("setPipeline", func(p *gpuPass, a gpuArgs) func(cp *wgpu.ComputePassEncoder) {
		pl := gpuRef[*gpuComputePipeline](e, a.at(0)).p
		if pl == nil {
			p.fail("setPipeline", "the pipeline is invalid")
			return nil
		}
		return func(cp *wgpu.ComputePassEncoder) { cp.SetPipeline(pl) }
	})
	add("setBindGroup", func(p *gpuPass, a gpuArgs) func(cp *wgpu.ComputePassEncoder) {
		i, g, offsets, ok := e.setGroup(p, a)
		if !ok {
			return nil
		}
		return func(cp *wgpu.ComputePassEncoder) { cp.SetBindGroup(i, g.g, offsets) }
	})
	add("dispatchWorkgroups", func(p *gpuPass, a gpuArgs) func(cp *wgpu.ComputePassEncoder) {
		x, y, z := a.u32(0, 0), a.u32(1, 1), a.u32(2, 1)
		return func(cp *wgpu.ComputePassEncoder) { cp.DispatchWorkgroups(x, y, z) }
	})
	add("dispatchWorkgroupsIndirect", func(p *gpuPass, a gpuArgs) func(cp *wgpu.ComputePassEncoder) {
		b, offset := gpuRef[*gpuBuffer](e, a.at(0)), a.u64(1, 0)
		if !p.buffer("dispatchWorkgroupsIndirect", b) {
			return nil
		}
		return func(cp *wgpu.ComputePassEncoder) { cp.DispatchWorkgroupsIndirect(b.buf, offset) }
	})
}

// gpuRenderMethods defines the methods that render passes and the encoders
// of bundles have, for the given class.
func (e *Engine) gpuRenderMethods(class string) {
	add := e.gpuRenderAdder(class)
	add("setPipeline", func(p *gpuPass, a gpuArgs) func(rp *wgpu.RenderPassEncoder) {
		pl := gpuRef[*gpuRenderPipeline](e, a.at(0)).p
		if pl == nil {
			p.fail("setPipeline", "the pipeline is invalid")
			return nil
		}
		return func(rp *wgpu.RenderPassEncoder) { rp.SetPipeline(pl) }
	})
	add("setBindGroup", func(p *gpuPass, a gpuArgs) func(rp *wgpu.RenderPassEncoder) {
		i, g, offsets, ok := e.setGroup(p, a)
		if !ok {
			return nil
		}
		return func(rp *wgpu.RenderPassEncoder) { rp.SetBindGroup(i, g.g, offsets) }
	})
	add("setVertexBuffer", func(p *gpuPass, a gpuArgs) func(rp *wgpu.RenderPassEncoder) {
		slot, offset := a.u32(0, 0), a.u64(2, 0)
		if isNone(a.at(1)) {
			return nil
		}
		b := gpuRef[*gpuBuffer](e, a.at(1))
		size := a.u64(3, max(b.size, offset)-offset)
		if !p.buffer("setVertexBuffer", b) || size == 0 {
			return nil
		}
		return func(rp *wgpu.RenderPassEncoder) { rp.SetVertexBuffer(slot, b.buf, offset, size) }
	})
	add("setIndexBuffer", func(p *gpuPass, a gpuArgs) func(rp *wgpu.RenderPassEncoder) {
		b, format, offset := gpuRef[*gpuBuffer](e, a.at(0)), gpuName[wgpu.IndexFormat](e, a.at(1)), a.u64(2, 0)
		size := a.u64(3, max(b.size, offset)-offset)
		if !p.buffer("setIndexBuffer", b) || size == 0 {
			return nil
		}
		return func(rp *wgpu.RenderPassEncoder) { rp.SetIndexBuffer(b.buf, format, offset, size) }
	})
	add("draw", func(p *gpuPass, a gpuArgs) func(rp *wgpu.RenderPassEncoder) {
		n, instances, first, firstInstance := a.u32(0, 0), a.u32(1, 1), a.u32(2, 0), a.u32(3, 0)
		return func(rp *wgpu.RenderPassEncoder) { rp.Draw(n, instances, first, firstInstance) }
	})
	add("drawIndexed", func(p *gpuPass, a gpuArgs) func(rp *wgpu.RenderPassEncoder) {
		n, instances, first, firstInstance := a.u32(0, 0), a.u32(1, 1), a.u32(2, 0), a.u32(4, 0)
		base := int32(a.at(3).ToInteger())
		return func(rp *wgpu.RenderPassEncoder) { rp.DrawIndexed(n, instances, first, base, firstInstance) }
	})
	add("drawIndirect", func(p *gpuPass, a gpuArgs) func(rp *wgpu.RenderPassEncoder) {
		b, offset := gpuRef[*gpuBuffer](e, a.at(0)), a.u64(1, 0)
		if !p.buffer("drawIndirect", b) {
			return nil
		}
		return func(rp *wgpu.RenderPassEncoder) { rp.DrawIndirect(b.buf, offset) }
	})
	add("drawIndexedIndirect", func(p *gpuPass, a gpuArgs) func(rp *wgpu.RenderPassEncoder) {
		b, offset := gpuRef[*gpuBuffer](e, a.at(0)), a.u64(1, 0)
		if !p.buffer("drawIndexedIndirect", b) {
			return nil
		}
		return func(rp *wgpu.RenderPassEncoder) { rp.DrawIndexedIndirect(b.buf, offset) }
	})
}

// gpuRenderAdder returns a function that adds a method of render commands
// to the given class, for the function that returns the command, if any.
func (e *Engine) gpuRenderAdder(class string) func(name string, f func(p *gpuPass, a gpuArgs) func(rp *wgpu.RenderPassEncoder)) {
	on := e.gpuMethods(class)
	return func(name string, f func(p *gpuPass, a gpuArgs) func(rp *wgpu.RenderPassEncoder)) {
		on(name, func(this goja.Value, a gpuArgs) goja.Value {
			p := gpuRef[*gpuPass](e, this)
			if p.usable(name) {
				if c := f(p, a); c != nil {
					p.render = append(p.render, c)
				}
			}
			return nil
		})
	}
}

// gpuRenderPassMethods defines the methods that only render passes have.
func (e *Engine) gpuRenderPassMethods() {
	e.gpuMethods("GPURenderPassEncoder")("end", func(this goja.Value, a gpuArgs) goja.Value { gpuRef[*gpuPass](e, this).end(); return nil })
	add := e.gpuRenderAdder("GPURenderPassEncoder")
	add("setViewport", func(p *gpuPass, a gpuArgs) func(rp *wgpu.RenderPassEncoder) {
		v := floats(a.vs, 6)
		if !allFinite(v) {
			panic(e.vm.NewTypeError("the values of a viewport have to be finite"))
		}
		return func(rp *wgpu.RenderPassEncoder) {
			rp.SetViewport(float32(v[0]), float32(v[1]), float32(v[2]), float32(v[3]), float32(v[4]), float32(v[5]))
		}
	})
	add("setScissorRect", func(p *gpuPass, a gpuArgs) func(rp *wgpu.RenderPassEncoder) {
		x, y, w, h := a.u32(0, 0), a.u32(1, 0), a.u32(2, 0), a.u32(3, 0)
		return func(rp *wgpu.RenderPassEncoder) { rp.SetScissorRect(x, y, w, h) }
	})
	add("setBlendConstant", func(p *gpuPass, a gpuArgs) func(rp *wgpu.RenderPassEncoder) {
		c := e.gpuColor(a.at(0))
		return func(rp *wgpu.RenderPassEncoder) { rp.SetBlendConstant(&c) }
	})
	add("setStencilReference", func(p *gpuPass, a gpuArgs) func(rp *wgpu.RenderPassEncoder) {
		v := a.u32(0, 0)
		return func(rp *wgpu.RenderPassEncoder) { rp.SetStencilReference(v) }
	})
	add("beginOcclusionQuery", func(p *gpuPass, a gpuArgs) func(rp *wgpu.RenderPassEncoder) {
		p.fail("beginOcclusionQuery", "occlusion queries are not supported")
		return nil
	})
	add("endOcclusionQuery", func(p *gpuPass, a gpuArgs) func(rp *wgpu.RenderPassEncoder) { return nil })
	add("executeBundles", func(p *gpuPass, a gpuArgs) func(rp *wgpu.RenderPassEncoder) {
		var bs []*gpuPass
		for _, v := range e.gpuList(a.at(0)) {
			b := gpuRef[*gpuPass](e, v)
			if b.err != "" {
				p.fail("executeBundles", "a bundle is invalid")
				return nil
			}
			for x := range b.uses.buffers {
				gpuUse(&p.uses.buffers, x)
			}
			for x := range b.uses.groups {
				gpuUse(&p.uses.groups, x)
			}
			bs = append(bs, b)
		}
		return func(rp *wgpu.RenderPassEncoder) {
			for _, b := range bs {
				for _, f := range b.render {
					f(rp)
				}
			}
		}
	})
}
