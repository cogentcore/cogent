// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

//go:build !js

package webgl

import (
	"encoding/binary"
	"fmt"
	"math"
	"strings"

	"cogentcore.org/cogent/web/glsl"
	"github.com/oliverbestmann/webgpu/wgpu"
)

// pass is a render pass that is recorded.
type pass struct {
	target *target

	// what it starts with, instead of what there was
	clearColors              uint8
	colors                   [maxAttachments]wgpu.Color
	clearDepth, clearStencil bool
	depth                    float32
	stencil                  uint32

	draws    []drawCall
	vertices []vertexBuffer
}

type vertexBuffer struct {
	buf    *wgpu.Buffer
	offset uint64
}

// drawCall is a draw that is recorded, with all that it needs.
type drawCall struct {
	pipeline *wgpu.RenderPipeline
	groups   [2]*wgpu.BindGroup
	offsets  [2]uint32
	nOffsets int

	// those of the vertices of the pass
	vertexStart, vertexCount int

	index       *wgpu.Buffer
	indexFormat wgpu.IndexFormat

	first, count             uint32
	firstInstance, instances uint32

	viewport [6]float32
	scissor  [4]uint32
	blend    [4]float32
	stencil  uint32
}

// chunk is a buffer for data that is only for the draws of a batch.
type chunk struct {
	data []byte
	used int
	gpu  *wgpu.Buffer
	id   uint32
}

const (
	chunkSize  = 1 << 20
	chunkAlign = 256
	mostChunks = 64 // in a batch
	keptChunks = 8
	mostGroups = 2048
)

// arena returns n bytes of a chunk, the offset of which is for uniforms.
func (c *Context) arena(n int) (*chunk, int) {
	for ; c.chunk < len(c.chunks); c.chunk++ {
		ch := c.chunks[c.chunk]
		if at := (ch.used + chunkAlign - 1) &^ (chunkAlign - 1); at+n <= len(ch.data) {
			ch.used = at + n
			return ch, at
		}
	}
	c.ids++
	ch := &chunk{data: make([]byte, max(chunkSize, (n+3)&^3)), used: n, id: c.ids}
	if !c.do("buffer", func() (err error) {
		ch.gpu, err = c.dev.TryCreateBuffer(&wgpu.BufferDescriptor{Size: uint64(len(ch.data)), Usage: bufferUsage | wgpu.BufferUsageStorage})
		return err
	}) {
		return nil, 0
	}
	c.chunks = append(c.chunks, ch)
	return ch, 0
}

// begin returns the pass that is recorded for the target, starting one if
// it is another. If the canvas is to be cleared, it is.
func (c *Context) begin(t *target) *pass {
	if t.canvas {
		c.def.drawn = true
		if c.def.fresh {
			c.def.fresh = false
			p := c.newPass(t)
			p.clearColors, p.clearDepth, p.clearStencil = 1, true, true
			p.depth = 1
			if !c.opts.Attributes.Alpha {
				p.colors[0].A = 1
			}
			return p
		}
	}
	if c.pass != nil && c.pass.target == t {
		return c.pass
	}
	return c.newPass(t)
}

func (c *Context) newPass(t *target) *pass {
	p := &pass{target: t}
	c.passes = append(c.passes, p)
	c.pass = p
	for i := range t.colors[:t.n] {
		if ct := &t.colors[i]; ct.tex != nil {
			ct.tex.lastUse = c.batch
			if ct.resolved != nil {
				ct.resolved.lastUse = c.batch
			}
		}
	}
	if t.depth != nil {
		t.depth.lastUse = c.batch
	}
	return p
}

// encode runs commands.
func (c *Context) encode(f func(enc *wgpu.CommandEncoder) error) error {
	enc, err := c.dev.TryCreateCommandEncoder(nil)
	if err != nil {
		return err
	}
	if err := f(enc); err != nil {
		return err
	}
	buf, err := enc.TryFinish(nil)
	if err != nil {
		return err
	}
	c.queue.Submit(buf)
	return nil
}

// Flush runs what is recorded.
func (c *Context) Flush() {
	passes, chunks, dead := c.passes, c.chunks, c.dead
	if len(passes) == 0 && len(dead) == 0 {
		return
	}
	c.passes, c.pass, c.dead, c.chunk = nil, nil, nil, 0
	c.batch++
	c.do("drawing", func() error {
		for _, ch := range chunks {
			if ch.used == 0 {
				continue
			}
			if err := c.queue.TryWriteBuffer(ch.gpu, 0, ch.data[:min((ch.used+3)&^3, len(ch.data))]); err != nil {
				return err
			}
		}
		if len(passes) == 0 {
			return nil
		}
		return c.encode(func(enc *wgpu.CommandEncoder) error {
			for _, p := range passes {
				if err := p.encode(enc); err != nil {
					return err
				}
			}
			return nil
		})
	})
	for _, ch := range chunks {
		ch.used = 0
	}
	if len(chunks) > keptChunks {
		for _, ch := range chunks[keptChunks:] {
			dead = append(dead, ch.gpu)
		}
		clear(chunks[keptChunks:])
		c.chunks = chunks[:keptChunks]
	}
	for _, d := range dead {
		d.Destroy()
	}
	if len(c.groups)+len(c.uniGroups) > mostGroups {
		// (many of which are of what is gone)
		clear(c.groups)
		clear(c.uniGroups)
	}
}

func (p *pass) encode(enc *wgpu.CommandEncoder) error {
	t := p.target
	d := &wgpu.RenderPassDescriptor{ColorAttachments: make([]wgpu.RenderPassColorAttachment, t.n)}
	for i := range d.ColorAttachments {
		ct := &t.colors[i]
		if ct.tex == nil {
			continue
		}
		a := wgpu.RenderPassColorAttachment{View: ct.view.TextureView, LoadOp: wgpu.LoadOpLoad, StoreOp: wgpu.StoreOpStore}
		if ct.resolve != nil {
			a.ResolveTarget = ct.resolve.TextureView
		}
		if p.clearColors&(1<<i) != 0 {
			a.LoadOp, a.ClearValue = wgpu.LoadOpClear, p.colors[i]
		}
		d.ColorAttachments[i] = a
	}
	if t.depth != nil {
		a := &wgpu.RenderPassDepthStencilAttachment{View: t.depthView.TextureView}
		if t.depth.f.depth {
			a.DepthLoadOp, a.DepthStoreOp = wgpu.LoadOpLoad, wgpu.StoreOpStore
			if p.clearDepth {
				a.DepthLoadOp, a.DepthClearValue = wgpu.LoadOpClear, p.depth
			}
		}
		if t.depth.f.stencil {
			a.StencilLoadOp, a.StencilStoreOp = wgpu.LoadOpLoad, wgpu.StoreOpStore
			if p.clearStencil {
				a.StencilLoadOp, a.StencilClearValue = wgpu.LoadOpClear, p.stencil
			}
		}
		d.DepthStencilAttachment = a
	}
	enco, err := enc.TryBeginRenderPass(d)
	if err != nil {
		return err
	}
	var last drawCall // (of which nothing is set)
	var bound []vertexBuffer
	for i := range p.draws {
		dc := &p.draws[i]
		first := i == 0
		if first || dc.pipeline != last.pipeline {
			enco.SetPipeline(dc.pipeline)
		}
		if first || dc.groups[0] != last.groups[0] || dc.offsets != last.offsets || dc.nOffsets != last.nOffsets {
			enco.SetBindGroup(0, dc.groups[0], dc.offsets[:dc.nOffsets])
		}
		if dc.groups[1] != nil && dc.groups[1] != last.groups[1] {
			enco.SetBindGroup(1, dc.groups[1], nil)
		}
		if first || dc.viewport != last.viewport {
			v := dc.viewport
			enco.SetViewport(v[0], v[1], v[2], v[3], v[4], v[5])
		}
		if first || dc.scissor != last.scissor {
			s := dc.scissor
			enco.SetScissorRect(s[0], s[1], s[2], s[3])
		}
		if first || dc.blend != last.blend {
			b := dc.blend
			enco.SetBlendConstant(&wgpu.Color{R: float64(b[0]), G: float64(b[1]), B: float64(b[2]), A: float64(b[3])})
		}
		if first || dc.stencil != last.stencil {
			enco.SetStencilReference(dc.stencil)
		}
		for j, vb := range p.vertices[dc.vertexStart : dc.vertexStart+dc.vertexCount] {
			if j < len(bound) && bound[j] == vb {
				continue
			}
			enco.SetVertexBuffer(uint32(j), vb.buf, vb.offset, vb.buf.GetSize()-vb.offset)
			if j < len(bound) {
				bound[j] = vb
			} else {
				bound = append(bound, vb)
			}
		}
		if dc.index == nil {
			enco.Draw(dc.count, dc.instances, dc.first, dc.firstInstance)
		} else {
			if dc.index != last.index || dc.indexFormat != last.indexFormat {
				enco.SetIndexBuffer(dc.index, dc.indexFormat, 0, dc.index.GetSize())
			}
			enco.DrawIndexed(dc.count, dc.instances, dc.first, 0, dc.firstInstance)
		}
		// (a clear has no second group, vertices or indexes)
		group, index, format := last.groups[1], last.index, last.indexFormat
		last = *dc
		if last.groups[1] == nil {
			last.groups[1] = group
		}
		if last.index == nil {
			last.index, last.indexFormat = index, format
		}
	}
	return enco.TryEnd()
}

// clip returns the part of the target that is in the scissor box, or false
// if there is none.
func (c *Context) clip(t *target) ([4]uint32, bool) {
	x0, y0, x1, y1 := 0, 0, t.w, t.h
	if c.scissorTest {
		s := c.scissor
		x0, y0, x1, y1 = max(s[0], 0), max(s[1], 0), min(s[0]+s[2], t.w), min(s[1]+s[3], t.h)
	}
	if x0 >= x1 || y0 >= y1 {
		return [4]uint32{}, false
	}
	return [4]uint32{uint32(x0), uint32(y0), uint32(x1 - x0), uint32(y1 - y0)}, true
}

// Clear clears the framebuffer.
func (c *Context) Clear(mask uint32) {
	const what = "clear"
	if mask&^(COLOR_BUFFER_BIT|DEPTH_BUFFER_BIT|STENCIL_BUFFER_BIT) != 0 {
		c.fail(INVALID_VALUE, "%s: 0x%X", what, mask)
		return
	}
	t := c.currentTarget(what)
	if t == nil || c.rasterizerDiscard {
		return
	}
	colors := uint8(0)
	if mask&COLOR_BUFFER_BIT != 0 {
		for i := range t.colors[:t.n] {
			if ct := &t.colors[i]; ct.tex != nil && ct.draw && !ct.tex.f.comp.integer() {
				colors |= 1 << i
			}
		}
	}
	var bits [4]uint32
	for i, v := range c.clearColor {
		bits[i] = math.Float32bits(v)
	}
	c.clear(t, colors, bits, mask&DEPTH_BUFFER_BIT != 0, mask&STENCIL_BUFFER_BIT != 0, c.clearDepth, c.clearStencil)
}

// ClearBuffer clears a color attachment, for the bits of values that are of
// the given type.
func (c *Context) ClearBuffer(i int, scalar glsl.Scalar, bits [4]uint32) {
	const what = "clearBuffer"
	t := c.currentTarget(what)
	if t == nil {
		return
	}
	if i < 0 || i >= maxAttachments {
		c.fail(INVALID_VALUE, "%s: %d", what, i)
		return
	}
	ct := &t.colors[i]
	if ct.tex == nil || !ct.draw {
		return
	}
	if scalarOf(ct.tex.f) != scalar {
		c.fail(INVALID_OPERATION, "%s: the attachment has another type", what)
		return
	}
	c.clear(t, 1<<i, bits, false, false, 0, 0)
}

// ClearDepthStencil clears depth and stencil.
func (c *Context) ClearDepthStencil(depth, stencil bool, d float32, s int32) {
	if t := c.currentTarget("clearBuffer"); t != nil {
		c.clear(t, 0, [4]uint32{}, depth, stencil, clamp(d), s)
	}
}

// scalarOf returns the type of the values of a format.
func scalarOf(f *textureFormat) glsl.Scalar {
	switch f.sample {
	case wgpu.TextureSampleTypeSint:
		return glsl.Int
	case wgpu.TextureSampleTypeUint:
		return glsl.Uint
	}
	return glsl.Float
}

func (c *Context) clear(t *target, colors uint8, bits [4]uint32, depth, stencil bool, d float32, s int32) {
	depth = depth && t.depth != nil && t.depth.f.depth && c.state.depthMask
	stencilMask := uint8(c.state.front.writeMask)
	stencil = stencil && t.depth != nil && t.depth.f.stencil && stencilMask != 0
	if c.state.colorMask == 0 {
		colors = 0
	}
	if (colors == 0 && !depth && !stencil) || (c.scissorTest && (c.scissor[2] == 0 || c.scissor[3] == 0)) {
		return
	}
	box, ok := c.clip(t)
	if !ok {
		return
	}
	p := c.begin(t)
	if box == [4]uint32{0, 0, uint32(t.w), uint32(t.h)} {
		// All that is written completely is done by starting a pass.
		var all uint8
		for i := range t.colors[:t.n] {
			if colors&(1<<i) != 0 && (c.state.colorMask == 15 || (c.state.colorMask == 7 && t.colors[i].tex.f.noAlpha)) {
				all |= 1 << i
			}
		}
		if all != 0 || depth || (stencil && stencilMask == 0xFF) {
			if len(p.draws) > 0 {
				p = c.newPass(t)
			}
			for i := range t.colors[:t.n] {
				if all&(1<<i) != 0 {
					p.colors[i] = clearValue(t.colors[i].tex.f, bits)
				}
			}
			p.clearColors |= all
			colors &^= all
			if depth {
				p.clearDepth, p.depth, depth = true, d, false
			}
			if stencil && stencilMask == 0xFF {
				p.clearStencil, p.stencil, stencil = true, uint32(s)&0xFF, false
			}
		}
		if colors == 0 && !depth && !stencil {
			return
		}
	}
	c.drawClear(t, p, box, colors, bits, depth, stencil, d, s)
}

func clearValue(f *textureFormat, bits [4]uint32) wgpu.Color {
	var v [4]float64
	for i, b := range bits {
		switch scalarOf(f) {
		case glsl.Int:
			v[i] = float64(int32(b))
		case glsl.Uint:
			v[i] = float64(b)
		default:
			v[i] = float64(math.Float32frombits(b))
			if f.comp == unorm8 || f.comp == packed1010102 {
				v[i] = min(max(v[i], 0), 1)
			}
		}
	}
	if f.noAlpha {
		v[3] = 1
	}
	return wgpu.Color{R: v[0], G: v[1], B: v[2], A: v[3]}
}

// clearKey is what a pipeline for clearing is made of.
type clearKey struct {
	formats     [maxAttachments]wgpu.TextureFormat
	masks       [maxAttachments]wgpu.ColorWriteMask
	n, samples  int
	depthFormat wgpu.TextureFormat
	depth       bool
	stencil     uint8
	types       [maxAttachments]glsl.Scalar
}

// drawClear clears a part of a target by drawing.
func (c *Context) drawClear(t *target, p *pass, box [4]uint32, colors uint8, bits [4]uint32, depth, stencil bool, d float32, s int32) {
	k := clearKey{n: t.n, samples: t.samples, depth: depth}
	for i := range t.colors[:t.n] {
		ct := &t.colors[i]
		if ct.tex == nil {
			continue
		}
		k.formats[i], k.types[i] = ct.tex.f.gpu, scalarOf(ct.tex.f)
		if colors&(1<<i) != 0 {
			k.masks[i] = c.writeMask(ct.tex.f)
		}
	}
	if t.depth != nil {
		k.depthFormat = t.depth.f.gpu
	}
	if stencil {
		k.stencil = uint8(c.state.front.writeMask)
	}
	pl := c.clearPipeline(k)
	ch, at := c.arena(32)
	if pl == nil || ch == nil {
		return
	}
	for i, b := range bits {
		binary.LittleEndian.PutUint32(ch.data[at+4*i:], b)
	}
	binary.LittleEndian.PutUint32(ch.data[at+16:], math.Float32bits(d))
	g := c.clearGroups[ch.gpu]
	if g == nil {
		if !c.do("clear", func() (err error) {
			g, err = c.dev.TryCreateBindGroup(&wgpu.BindGroupDescriptor{Layout: c.clearLayout, Entries: []wgpu.BindGroupEntry{{Binding: 0, Buffer: ch.gpu, Size: 32}}})
			return err
		}) {
			return
		}
		if len(c.clearGroups) > 2*keptChunks {
			clear(c.clearGroups)
		}
		c.clearGroups[ch.gpu] = g
	}
	p.draws = append(p.draws, drawCall{pipeline: pl, groups: [2]*wgpu.BindGroup{g}, offsets: [2]uint32{uint32(at)}, nOffsets: 1, count: 3, instances: 1,
		viewport: [6]float32{0, 0, float32(t.w), float32(t.h), 0, 1}, scissor: box, stencil: uint32(s) & 0xFF})
}

const clearShader = `
struct Values {
	color: vec4<u32>,
	depth: vec4<f32>,
}
@group(0) @binding(0) var<storage, read> values: Values;

@vertex fn vertex(@builtin(vertex_index) i: u32) -> @builtin(position) vec4<f32> {
	return vec4<f32>(f32(i & 1u) * 4.0 - 1.0, f32(i >> 1u) * 4.0 - 1.0, values.depth.x, 1.0);
}
`

func (c *Context) clearPipeline(k clearKey) *wgpu.RenderPipeline {
	if p, ok := c.clears[k]; ok {
		return p
	}
	var out, ret strings.Builder
	var targets []wgpu.ColorTargetState
	for i := range k.n {
		targets = append(targets, wgpu.ColorTargetState{Format: k.formats[i], WriteMask: k.masks[i]})
		if k.formats[i] == wgpu.TextureFormatUndefined {
			continue
		}
		typ := map[glsl.Scalar]string{glsl.Float: "f32", glsl.Int: "i32", glsl.Uint: "u32"}[k.types[i]]
		fmt.Fprintf(&out, "\t@location(%d) c%d: vec4<%s>,\n", i, i, typ)
		fmt.Fprintf(&ret, "\tout.c%d = bitcast<vec4<%s>>(values.color);\n", i, typ)
	}
	src := clearShader
	if out.Len() > 0 {
		src += "struct Colors {\n" + out.String() + "}\n@fragment fn fragment() -> Colors {\n\tvar out: Colors;\n" + ret.String() + "\treturn out;\n}\n"
	}
	var p *wgpu.RenderPipeline
	c.do("clear", func() (err error) {
		m := c.clearModule[out.String()]
		if m == nil {
			if m, err = c.dev.TryCreateShaderModule(&wgpu.ShaderModuleDescriptor{WGSLSource: &wgpu.ShaderSourceWGSL{Code: src}}); err != nil {
				return err
			}
			c.clearModule[out.String()] = m
		}
		if c.clearLayout == nil {
			c.clearLayout, err = c.dev.TryCreateBindGroupLayout(&wgpu.BindGroupLayoutDescriptor{Entries: []wgpu.BindGroupLayoutEntry{{Visibility: wgpu.ShaderStageVertex | wgpu.ShaderStageFragment,
				Buffer: wgpu.BufferBindingLayout{Type: wgpu.BufferBindingTypeReadOnlyStorage, HasDynamicOffset: true, MinBindingSize: 32}}}})
			if err != nil {
				return err
			}
		}
		layout, err := c.dev.TryCreatePipelineLayout(&wgpu.PipelineLayoutDescriptor{BindGroupLayouts: []*wgpu.BindGroupLayout{c.clearLayout}})
		if err != nil {
			return err
		}
		d := &wgpu.RenderPipelineDescriptor{Layout: layout, Vertex: wgpu.VertexState{Module: m, EntryPoint: "vertex"}, Primitive: wgpu.PrimitiveState{Topology: wgpu.PrimitiveTopologyTriangleList},
			Multisample: wgpu.MultisampleState{Count: uint32(k.samples), Mask: 0xFFFFFFFF}}
		if out.Len() > 0 {
			d.Fragment = &wgpu.FragmentState{Module: m, EntryPoint: "fragment", Targets: targets}
		}
		if k.depthFormat != 0 {
			face := wgpu.StencilFaceState{Compare: wgpu.CompareFunctionAlways, FailOp: wgpu.StencilOperationKeep, DepthFailOp: wgpu.StencilOperationKeep, PassOp: wgpu.StencilOperationKeep}
			if k.stencil != 0 {
				face.PassOp = wgpu.StencilOperationReplace
			}
			d.DepthStencil = &wgpu.DepthStencilState{Format: k.depthFormat, DepthWriteEnabled: optional(k.depth), DepthCompare: wgpu.CompareFunctionAlways, StencilFront: face, StencilBack: face, StencilReadMask: 0xFF, StencilWriteMask: uint32(k.stencil)}
		}
		p, err = c.dev.TryCreateRenderPipeline(d)
		if err != nil {
			p = nil
		}
		return err
	})
	c.clears[k] = p
	return p
}

func optional(b bool) wgpu.OptionalBool {
	if b {
		return wgpu.OptionalBoolTrue
	}
	return wgpu.OptionalBoolFalse
}

// writeMask returns the components that are written of a format.
func (c *Context) writeMask(f *textureFormat) wgpu.ColorWriteMask {
	m := wgpu.ColorWriteMask(c.state.colorMask)
	if f.noAlpha {
		m &^= wgpu.ColorWriteMaskAlpha
	}
	return m
}

// uniformUse is what was last used for the uniforms of a [variant].
type uniformUse struct {
	batch    uint64
	chunk    *chunk
	offsets  [2]int
	version  [2]uint64
	viewport [2]int
}

type uniformKey struct {
	variant, chunk uint32
	blocks         [maxUniformBufs][3]uint32
}

// uniformData copies the uniforms of the program that have changed for the
// draw, returning where they are.
func (c *Context) uniformData(v *variant) *uniformUse {
	p, u := v.prog, &v.last
	sizes := [2]int{v.glsl.Vertex.Size, v.glsl.Fragment.Size}
	vp := [2]int{c.viewport[2], c.viewport[3]}
	at := v.glsl.Vertex.Viewport
	current := u.batch == c.batch && u.chunk != nil
	var need [2]bool
	total := 0
	for i := range 2 {
		need[i] = sizes[i] > 0 && (!current || u.version[i] != p.version[i] || (i == 0 && at >= 0 && u.viewport != vp))
		if need[i] {
			total += (sizes[i] + chunkAlign - 1) &^ (chunkAlign - 1)
		}
	}
	if total == 0 && current {
		return u
	}
	ch, off := c.arena(total)
	if ch == nil {
		return nil
	}
	if current && ch != u.chunk {
		// (both stages are in the same one)
		u.chunk = nil
		return c.uniformData(v)
	}
	for i := range 2 {
		if !need[i] {
			continue
		}
		to := ch.data[off : off+sizes[i]]
		copy(to, p.data[i])
		if i == 0 && at >= 0 {
			binary.LittleEndian.PutUint32(to[at:], math.Float32bits(float32(vp[0])))
			binary.LittleEndian.PutUint32(to[at+4:], math.Float32bits(float32(vp[1])))
		}
		u.offsets[i], u.version[i] = off, p.version[i]
		off += (sizes[i] + chunkAlign - 1) &^ (chunkAlign - 1)
	}
	u.batch, u.chunk, u.viewport = c.batch, ch, vp
	return u
}

// uniformGroup returns the bind group for the uniforms.
func (c *Context) uniformGroup(v *variant, ch *chunk) *wgpu.BindGroup {
	k := uniformKey{variant: v.id, chunk: ch.id}
	for i := range v.glsl.Blocks {
		r := &c.uniformBufs[v.prog.bindings[i]]
		k.blocks[i] = [3]uint32{r.buf.gpuID, uint32(r.offset), 0}
	}
	if g := c.uniGroups[k]; g != nil {
		return g
	}
	var es []wgpu.BindGroupEntry
	for i, size := range []int{v.glsl.Vertex.Size, v.glsl.Fragment.Size} {
		if size > 0 {
			es = append(es, wgpu.BindGroupEntry{Binding: uint32(i), Buffer: ch.gpu, Size: uint64(size+3) &^ 3})
		}
	}
	for i := range v.glsl.Blocks {
		b := &v.glsl.Blocks[i]
		r := &c.uniformBufs[v.prog.bindings[i]]
		es = append(es, wgpu.BindGroupEntry{Binding: uint32(b.Binding), Buffer: r.buf.gpu, Offset: uint64(r.offset), Size: uint64(b.Size)})
	}
	var g *wgpu.BindGroup
	if !c.do("uniforms", func() (err error) {
		g, err = c.dev.TryCreateBindGroup(&wgpu.BindGroupDescriptor{Layout: v.group, Entries: es})
		return err
	}) {
		return nil
	}
	c.uniGroups[k] = g
	return g
}

// groupKey is a layout with the ids of views and samplers.
type groupKey struct {
	layout uint32
	ids    [2 * maxUnits]uint32
}

// textureGroup returns the layout of the program and the bind group for its
// textures.
func (c *Context) textureGroup(v *variant, t *target) (*programLayout, *wgpu.BindGroup) {
	var k groupKey
	var views [maxUnits]*textureView
	var samplers [maxUnits]*gpuSampler
	unfiltered := uint32(0)
	texs := v.glsl.Textures
	for i := range texs {
		view, tex, s, un := c.sampled(uint32(texs[i].Type), &c.units[v.prog.units[i]])
		if view == nil || s == nil {
			return nil, nil
		}
		if un {
			unfiltered |= 1 << i
		}
		if t.has(tex) {
			c.fail(INVALID_OPERATION, "the texture of %s is also drawn to", texs[i].Name)
			return nil, nil
		}
		tex.lastUse = c.batch
		views[i], samplers[i] = view, s
		k.ids[2*i], k.ids[2*i+1] = view.id, s.id
	}
	l := c.layout(v, unfiltered)
	if l == nil {
		return nil, nil
	}
	k.layout = l.id
	if g := c.groups[k]; g != nil {
		return l, g
	}
	var es []wgpu.BindGroupEntry
	for i := range texs {
		es = append(es, wgpu.BindGroupEntry{Binding: uint32(texs[i].Binding), TextureView: views[i].TextureView}, wgpu.BindGroupEntry{Binding: uint32(texs[i].Binding + 1), Sampler: samplers[i].Sampler})
	}
	var g *wgpu.BindGroup
	if !c.do("textures", func() (err error) {
		g, err = c.dev.TryCreateBindGroup(&wgpu.BindGroupDescriptor{Layout: l.textures, Entries: es})
		return err
	}) {
		return nil, nil
	}
	c.groups[k] = g
	return l, g
}

// has returns whether a level of the texture that is sampled is drawn to.
func (t *target) has(tex *Texture) bool {
	sampled := func(level int) bool {
		if tex.sampling.min == NEAREST || tex.sampling.min == LINEAR {
			return level == tex.baseLevel
		}
		return level >= tex.baseLevel && level <= tex.maxLvl
	}
	for i := range t.colors[:t.n] {
		if t.colors[i].tex == tex && sampled(t.colors[i].level) {
			return true
		}
	}
	return t.depth == tex && sampled(t.depthLevel)
}

// attribKey is the layout of an attribute.
type attribKey struct {
	format         wgpu.VertexFormat
	stride, offset uint16
	instance       bool
	location       uint8
}

// pipelineKey is what a pipeline of a program is made of.
type pipelineKey struct {
	state       renderState
	topology    wgpu.PrimitiveTopology
	strip       wgpu.IndexFormat
	attribs     [maxAttribs]attribKey
	n           int
	formats     [maxAttachments]wgpu.TextureFormat
	masks       [maxAttachments]wgpu.ColorWriteMask
	blends      uint8
	colors      int
	depthFormat wgpu.TextureFormat
	samples     int
	layout      uint32
}

// rangeKey is a range of indexes.
type rangeKey struct {
	typ           uint32
	offset, count int
}

type indexRange struct {
	gen uint64
	max int
}

// maxIndex returns the largest index of a range of a buffer.
func (c *Context) maxIndex(b *Buffer, k rangeKey) int {
	if r, ok := b.ranges[k]; ok && r.gen == b.gen {
		return r.max
	}
	most := -1
	data := b.data[k.offset:]
	restart := c.opts.Version == 2
	switch k.typ {
	case UNSIGNED_BYTE:
		for _, v := range data[:k.count] {
			if int(v) > most && (!restart || v != 0xFF) {
				most = int(v)
			}
		}
	case UNSIGNED_SHORT:
		for i := range k.count {
			if v := binary.LittleEndian.Uint16(data[2*i:]); int(v) > most && (!restart || v != 0xFFFF) {
				most = int(v)
			}
		}
	default:
		for i := range k.count {
			if v := binary.LittleEndian.Uint32(data[4*i:]); int(v) > most && (!restart || v != 0xFFFFFFFF) {
				most = int(v)
			}
		}
	}
	if b.ranges == nil || len(b.ranges) > 4096 {
		b.ranges = map[rangeKey]indexRange{}
	}
	b.ranges[k] = indexRange{b.gen, most}
	return most
}

// indexAt returns an index of a buffer.
func (b *Buffer) indexAt(typ uint32, offset, i int) uint32 {
	switch typ {
	case UNSIGNED_BYTE:
		return uint32(b.data[offset+i])
	case UNSIGNED_SHORT:
		return uint32(binary.LittleEndian.Uint16(b.data[offset+2*i:]))
	}
	return binary.LittleEndian.Uint32(b.data[offset+4*i:])
}

// DrawArrays draws vertices.
func (c *Context) DrawArrays(mode uint32, first, count, instances int) {
	const what = "drawArrays"
	if first < 0 || count < 0 || instances < 0 {
		c.fail(INVALID_VALUE, "%s: %d vertices from %d, %d instances", what, count, first, instances)
		return
	}
	c.draw(what, &drawing{mode: mode, first: first, count: count, instances: instances})
}

// DrawElements draws the vertices of indexes of the given type, from the
// given offset in bytes.
func (c *Context) DrawElements(mode uint32, count int, typ uint32, offset, instances int) {
	const what = "drawElements"
	if count < 0 || offset < 0 || instances < 0 {
		c.fail(INVALID_VALUE, "%s: %d indexes from %d, %d instances", what, count, offset, instances)
		return
	}
	if typ != UNSIGNED_BYTE && typ != UNSIGNED_SHORT && typ != UNSIGNED_INT {
		c.fail(INVALID_ENUM, "%s: 0x%X", what, typ)
		return
	}
	size := typeSize(typ)
	b := c.vao.index
	if b == nil || offset%size != 0 || (count > 0 && offset+count*size > len(b.data)) {
		c.fail(INVALID_OPERATION, "%s: there is no buffer of indexes, or it has less than %d from %d", what, count, offset)
		return
	}
	c.draw(what, &drawing{mode: mode, first: offset, count: count, instances: instances, typ: typ, index: b})
}

// drawing is what is drawn. With indexes, first is an offset in bytes.
type drawing struct {
	mode                    uint32
	first, count, instances int
	typ                     uint32
	index                   *Buffer

	// For points, which are instances, this is the instance that is drawn.
	instance int
}

func (c *Context) draw(what string, d *drawing) {
	if d.mode > TRIANGLE_FAN {
		c.fail(INVALID_ENUM, "%s: 0x%X", what, d.mode)
		return
	}
	p := c.program
	if p == nil {
		c.fail(INVALID_OPERATION, "%s: no program is used", what)
		return
	}
	if len(c.queries) == 0 && c.rasterizerDiscard {
		return
	}
	t := c.currentTarget(what)
	if t == nil {
		return
	}
	least := []int{1, 2, 2, 2, 3, 3, 3}[d.mode]
	if d.count < least || d.instances == 0 || c.rasterizerDiscard {
		return
	}
	s := &c.state
	triangles := d.mode >= TRIANGLES
	if triangles && s.cull && s.cullFace == FRONT_AND_BACK {
		return
	}
	if s.stencilTest && (s.front.ref != s.back.ref || s.front.readMask != s.back.readMask || s.front.writeMask != s.back.writeMask) {
		c.fail(INVALID_OPERATION, "%s: the stencil references or masks of the faces differ", what)
		return
	}
	box, ok := c.clip(t)
	if !ok || c.viewport[2] == 0 || c.viewport[3] == 0 {
		return
	}
	if d.mode != POINTS {
		c.drawOne(what, t, d, box)
		return
	}
	if d.instances > 4096 {
		c.fail(INVALID_OPERATION, "%s: %d instances of points are not supported", what, d.instances)
		return
	}
	// Points are instances of 2 triangles, so that instances of them are
	// drawn one after another, as are indexes that are not consecutive.
	one := *d
	for i := range d.instances {
		one.instance = i
		if d.index == nil {
			if !c.drawOne(what, t, &one, box) {
				return
			}
			continue
		}
		at := func(i int) int { return int(d.index.indexAt(d.typ, d.first, i)) }
		for j := 0; j < d.count; {
			n := 1
			for j+n < d.count && at(j+n) == at(j)+n {
				n++
			}
			run := drawing{mode: POINTS, first: at(j), count: n, instances: 1, instance: i}
			if !c.drawOne(what, t, &run, box) {
				return
			}
			j += n
		}
	}
}

// drawOne records a draw, returning whether it can be.
func (c *Context) drawOne(what string, t *target, d *drawing, box [4]uint32) bool {
	points := d.mode == POINTS
	v := c.variant(c.program, points)
	if v == nil {
		return false
	}
	last := d.first + d.count - 1 // the last vertex
	if d.index != nil {
		last = c.maxIndex(d.index, rangeKey{d.typ, d.first, d.count})
	}
	if last < 0 {
		return true
	}

	// What gives data to the GPU is first, as it can flush what is
	// recorded, and then again for this batch.
	k := pipelineKey{samples: t.samples}
	var vertices [maxAttribs]vertexBuffer
	var l *programLayout
	var textures *wgpu.BindGroup
	for {
		batch := c.batch
		k.n = 0
		if !c.vertices(what, v, d, last, &k, &vertices) || !c.blocks(what, v) {
			return false
		}
		if d.index != nil && d.mode != TRIANGLE_FAN && d.mode != LINE_LOOP && d.typ != UNSIGNED_BYTE && !c.sync(d.index) {
			return false
		}
		if l, textures = c.textureGroup(v, t); l == nil {
			return false
		}
		if c.chunk >= mostChunks {
			c.Flush()
		}
		if c.batch == batch {
			break
		}
	}
	u := c.uniformData(v)
	if u == nil {
		return false
	}
	group := c.uniformGroup(v, u.chunk)
	if group == nil {
		return false
	}
	dc := drawCall{groups: [2]*wgpu.BindGroup{group, textures}, scissor: box, count: uint32(d.count), first: uint32(d.first), instances: uint32(d.instances)}
	for i, size := range []int{v.glsl.Vertex.Size, v.glsl.Fragment.Size} {
		if size > 0 {
			dc.offsets[dc.nOffsets] = uint32(u.offsets[i])
			dc.nOffsets++
		}
	}
	k.layout = l.id
	switch {
	case points:
		k.topology = wgpu.PrimitiveTopologyTriangleList
		dc.count, dc.first, dc.instances, dc.firstInstance = 6, 0, uint32(d.count), uint32(d.first)
	case !c.indexes(d, &k, &dc):
		return false
	}
	if !c.outputs(what, v, t, &k) {
		return false
	}
	k.state = c.pipelineState(t, k.blends, d.mode)
	if dc.pipeline = c.pipeline(v, l, &k); dc.pipeline == nil {
		return false
	}
	vp := c.viewport
	dc.viewport = [6]float32{float32(vp[0]), float32(vp[1]), float32(vp[2]), float32(vp[3]), c.depthRange[0], c.depthRange[1]}
	if k.state.stencilTest {
		dc.stencil = c.state.front.ref
	}
	if k.state.blend {
		dc.blend = c.blendColor
		for _, f := range []uint32{k.state.srcRGB, k.state.dstRGB} {
			if f == CONSTANT_ALPHA || f == ONE_MINUS_CONSTANT_ALPHA {
				dc.blend = [4]float32{dc.blend[3], dc.blend[3], dc.blend[3], dc.blend[3]}
			}
		}
	}
	ps := c.begin(t)
	dc.vertexStart, dc.vertexCount = len(ps.vertices), k.n
	ps.vertices = append(ps.vertices, vertices[:k.n]...)
	ps.draws = append(ps.draws, dc)
	return true
}

// vertices sets the attributes of the program: their layouts and buffers.
func (c *Context) vertices(what string, v *variant, d *drawing, last int, k *pipelineKey, bufs *[maxAttribs]vertexBuffer) bool {
	points := d.mode == POINTS
	for i := range v.glsl.Attributes {
		at := &v.glsl.Attributes[i]
		rows := attribRows(at)
		for loc := at.Location; loc < at.Location+at.Columns; loc++ {
			a := &c.vao.attribs[loc]
			ak := &k.attribs[k.n]
			*ak = attribKey{location: uint8(loc)}
			out := &bufs[k.n]
			k.n++
			if !a.enabled {
				var data [16]byte
				for j, b := range c.attribs[loc].bits {
					binary.LittleEndian.PutUint32(data[4*j:], b)
				}
				if !c.constant(at.Scalar, data[:], ak, out) {
					return false
				}
				continue
			}
			if a.buf == nil {
				c.fail(INVALID_OPERATION, "%s: no buffer is set for the attribute %s", what, at.Name)
				return false
			}
			if a.integer != (at.Scalar != glsl.Float) {
				c.fail(INVALID_OPERATION, "%s: the attribute %s has another type", what, at.Name)
				return false
			}
			size := a.size * typeSize(a.typ)
			if a.typ == UNSIGNED_INT_2_10_10_10_REV || a.typ == INT_2_10_10_10_REV {
				size = 4
			}
			stride := a.stride
			if stride == 0 {
				stride = size
			}
			// the last element that is used
			end := last
			if a.divisor > 0 {
				end = (d.instances - 1) / a.divisor
				if points {
					end = d.instance / a.divisor
				}
			}
			if a.offset+end*stride+size > len(a.buf.data) {
				c.fail(INVALID_OPERATION, "%s: the buffer of the attribute %s has too few values for %d", what, at.Name, end+1)
				return false
			}
			ck := convertKey{typ: a.typ, size: a.size, stride: stride, offset: a.offset, normalized: a.normalized, integer: a.integer}
			if points && a.divisor > 0 {
				ck.offset += end * stride
				if !c.constant(at.Scalar, convertAttrib(a.buf.data, ck, 1), ak, out) {
					return false
				}
				continue
			}
			ak.instance = points || a.divisor > 0
			ak.format = vertexFormat(a, rows)
			bytes := vertexFormatSize(ak.format)
			rest := a.offset & 3
			if ak.format != 0 && stride%4 == 0 && rest%min(4, max(bytes, 1)) == 0 && rest+bytes <= stride && a.divisor <= 1 {
				if !c.sync(a.buf) {
					return false
				}
				ak.stride, ak.offset = uint16(stride), uint16(rest)
				*out = vertexBuffer{a.buf.gpu, uint64(a.offset - rest)}
				continue
			}
			count := (len(a.buf.data)-a.offset-size)/stride + 1
			if a.divisor > 1 {
				ck.divisor, count = a.divisor, d.instances
			}
			gpu := c.convert(a.buf, ck, count)
			if gpu == nil {
				return false
			}
			ak.format, ak.stride = wideFormat(at.Scalar), 16
			*out = vertexBuffer{gpu, 0}
		}
	}
	return true
}

func wideFormat(s glsl.Scalar) wgpu.VertexFormat {
	switch s {
	case glsl.Int:
		return wgpu.VertexFormatSint32x4
	case glsl.Uint:
		return wgpu.VertexFormatUint32x4
	}
	return wgpu.VertexFormatFloat32x4
}

// constant sets an attribute with one value for all vertices.
func (c *Context) constant(s glsl.Scalar, data []byte, ak *attribKey, out *vertexBuffer) bool {
	ch, at := c.arena(16)
	if ch == nil {
		return false
	}
	copy(ch.data[at:], data)
	ak.format = wideFormat(s)
	*out = vertexBuffer{ch.gpu, uint64(at)}
	return true
}

func attribRows(a *glsl.Attribute) int {
	switch uint32(a.Type) {
	case FLOAT, INT, UNSIGNED_INT, BOOL:
		return 1
	case FLOAT_VEC2, INT_VEC2, UNSIGNED_INT_VEC2, FLOAT_MAT2, FLOAT_MAT3x2, FLOAT_MAT4x2:
		return 2
	case FLOAT_VEC3, INT_VEC3, UNSIGNED_INT_VEC3, FLOAT_MAT3, FLOAT_MAT2x3, FLOAT_MAT4x3:
		return 3
	}
	return 4
}

func vertexFormatSize(f wgpu.VertexFormat) int {
	switch f {
	case wgpu.VertexFormatUint8, wgpu.VertexFormatSint8, wgpu.VertexFormatUnorm8, wgpu.VertexFormatSnorm8:
		return 1
	case wgpu.VertexFormatUint8x2, wgpu.VertexFormatSint8x2, wgpu.VertexFormatUnorm8x2, wgpu.VertexFormatSnorm8x2, wgpu.VertexFormatUint16, wgpu.VertexFormatSint16, wgpu.VertexFormatUnorm16, wgpu.VertexFormatSnorm16, wgpu.VertexFormatFloat16:
		return 2
	case wgpu.VertexFormatUint8x4, wgpu.VertexFormatSint8x4, wgpu.VertexFormatUnorm8x4, wgpu.VertexFormatSnorm8x4, wgpu.VertexFormatUint16x2, wgpu.VertexFormatSint16x2, wgpu.VertexFormatUnorm16x2, wgpu.VertexFormatSnorm16x2, wgpu.VertexFormatFloat16x2,
		wgpu.VertexFormatFloat32, wgpu.VertexFormatUint32, wgpu.VertexFormatSint32, wgpu.VertexFormatUnorm10_10_10_2:
		return 4
	case wgpu.VertexFormatFloat32x3, wgpu.VertexFormatUint32x3, wgpu.VertexFormatSint32x3:
		return 12
	case wgpu.VertexFormatFloat32x4, wgpu.VertexFormatUint32x4, wgpu.VertexFormatSint32x4:
		return 16
	}
	return 8
}

// blocks checks the buffers of uniform blocks, and gives their data to the
// GPU.
func (c *Context) blocks(what string, v *variant) bool {
	for i := range v.glsl.Blocks {
		b := &v.glsl.Blocks[i]
		r := &c.uniformBufs[v.prog.bindings[i]]
		if r.buf == nil || (r.size > 0 && (r.size+15)&^15 < b.Size) || r.offset+b.Size > (len(r.buf.data)+15)&^15 {
			c.fail(INVALID_OPERATION, "%s: the uniform block %s has no buffer, or a small one", what, b.Name)
			return false
		}
		if !c.sync(r.buf) {
			return false
		}
	}
	return true
}

// indexes sets the topology and the indexes of a draw, making them for the
// primitives that WebGPU does not have.
func (c *Context) indexes(d *drawing, k *pipelineKey, dc *drawCall) bool {
	k.topology = []wgpu.PrimitiveTopology{0, wgpu.PrimitiveTopologyLineList, wgpu.PrimitiveTopologyLineStrip, wgpu.PrimitiveTopologyLineStrip,
		wgpu.PrimitiveTopologyTriangleList, wgpu.PrimitiveTopologyTriangleStrip, wgpu.PrimitiveTopologyTriangleList}[d.mode]
	strip := d.mode == LINE_LOOP || d.mode == LINE_STRIP || d.mode == TRIANGLE_STRIP
	if d.mode == LINE_LOOP || d.mode == TRIANGLE_FAN {
		at := func(i int) uint32 {
			if d.index != nil {
				return d.index.indexAt(d.typ, d.first, i)
			}
			return uint32(d.first + i)
		}
		n := d.count + 1
		if d.mode == TRIANGLE_FAN {
			n = 3 * (d.count - 2)
		}
		ch, off := c.arena(4 * n)
		if ch == nil {
			return false
		}
		to := ch.data[off:]
		if d.mode == LINE_LOOP {
			for i := range n {
				binary.LittleEndian.PutUint32(to[4*i:], at(i%d.count))
			}
		} else {
			first := at(0)
			for i := range d.count - 2 {
				binary.LittleEndian.PutUint32(to[12*i:], first)
				binary.LittleEndian.PutUint32(to[12*i+4:], at(i+1))
				binary.LittleEndian.PutUint32(to[12*i+8:], at(i+2))
			}
		}
		dc.index, dc.indexFormat, dc.first, dc.count = ch.gpu, wgpu.IndexFormatUint32, uint32(off/4), uint32(n)
	} else if d.index != nil {
		switch d.typ {
		case UNSIGNED_BYTE:
			dc.index, dc.indexFormat, dc.first = c.convert(d.index, convertKey{}, 0), wgpu.IndexFormatUint16, uint32(d.first)
			if dc.index == nil {
				return false
			}
		case UNSIGNED_SHORT:
			dc.index, dc.indexFormat, dc.first = d.index.gpu, wgpu.IndexFormatUint16, uint32(d.first/2)
		default:
			dc.index, dc.indexFormat, dc.first = d.index.gpu, wgpu.IndexFormatUint32, uint32(d.first/4)
		}
	}
	if strip && dc.index != nil {
		k.strip = dc.indexFormat
	}
	return true
}

// outputs sets the formats that are drawn to.
func (c *Context) outputs(what string, v *variant, t *target, k *pipelineKey) bool {
	k.colors = t.n
	for i := range t.colors[:t.n] {
		ct := &t.colors[i]
		if ct.tex == nil {
			continue
		}
		f := ct.tex.f
		k.formats[i] = f.gpu
		if i >= len(v.glsl.Outputs) || !ct.draw || c.state.colorMask == 0 {
			continue
		}
		if v.glsl.Outputs[i] != scalarOf(f) {
			c.fail(INVALID_OPERATION, "%s: the output %d of the program has another type than what it is drawn to", what, i)
			return false
		}
		k.masks[i] = c.writeMask(f)
		if f.blend {
			k.blends |= 1 << i
		}
	}
	if t.depth != nil {
		k.depthFormat = t.depth.f.gpu
	}
	return true
}

// pipelineState returns the state with what is not used as it is by
// default, so that it is the same.
func (c *Context) pipelineState(t *target, blends uint8, mode uint32) renderState {
	s := c.state
	s.colorMask = 0 // (it is in the masks)
	if !s.blend || blends == 0 {
		s.blend, s.srcRGB, s.dstRGB, s.srcA, s.dstA, s.eqRGB, s.eqA = false, 0, 0, 0, 0, 0, 0
	}
	if t.depth == nil || !t.depth.f.depth {
		s.depthTest = false
	}
	if !s.depthTest {
		s.depthMask, s.depthFunc = false, ALWAYS
	}
	if t.depth == nil || !t.depth.f.stencil {
		s.stencilTest = false
	}
	if !s.stencilTest {
		s.front, s.back = faceState{}, faceState{}
	}
	s.front.ref, s.back.ref = 0, 0
	if mode < TRIANGLES || !s.cull {
		s.cull, s.cullFace = false, 0
	}
	if mode < TRIANGLES || !s.offset || !s.depthTest {
		s.offset, s.offsetFactor, s.offsetUnits = false, 0, 0
	}
	s.alphaToCoverage = s.alphaToCoverage && t.samples > 1
	return s
}

// pipeline returns the pipeline for the key, or nil if it cannot be made.
func (c *Context) pipeline(v *variant, l *programLayout, k *pipelineKey) *wgpu.RenderPipeline {
	if p, ok := v.pipelines[*k]; ok {
		return p
	}
	s := &k.state
	d := &wgpu.RenderPipelineDescriptor{Layout: l.pipeline, Vertex: wgpu.VertexState{Module: v.modules[0], EntryPoint: "main"}, Fragment: &wgpu.FragmentState{Module: v.modules[1], EntryPoint: "main"},
		Primitive: wgpu.PrimitiveState{Topology: k.topology, StripIndexFormat: k.strip, FrontFace: wgpu.FrontFaceCW, CullMode: wgpu.CullModeNone}, Multisample: wgpu.MultisampleState{Count: uint32(k.samples), Mask: 0xFFFFFFFF, AlphaToCoverageEnabled: s.alphaToCoverage}}
	if s.frontFace == CW {
		// (they are drawn upside down)
		d.Primitive.FrontFace = wgpu.FrontFaceCCW
	}
	if s.cull {
		d.Primitive.CullMode = wgpu.CullModeBack
		if s.cullFace == FRONT {
			d.Primitive.CullMode = wgpu.CullModeFront
		}
	}
	for i := range k.attribs[:k.n] {
		a := &k.attribs[i]
		step := wgpu.VertexStepModeVertex
		if a.instance {
			step = wgpu.VertexStepModeInstance
		}
		d.Vertex.Buffers = append(d.Vertex.Buffers, wgpu.VertexBufferLayout{ArrayStride: uint64(a.stride), StepMode: step, Attributes: []wgpu.VertexAttribute{{Format: a.format, Offset: uint64(a.offset), ShaderLocation: uint32(a.location)}}})
	}
	var blend *wgpu.BlendState
	if s.blend {
		comp := func(eq, src, dst uint32) wgpu.BlendComponent {
			b := wgpu.BlendComponent{Operation: blendOps[eq], SrcFactor: blendFactors[src], DstFactor: blendFactors[dst]}
			if eq == MIN || eq == MAX {
				b.SrcFactor, b.DstFactor = wgpu.BlendFactorOne, wgpu.BlendFactorOne
			}
			return b
		}
		blend = &wgpu.BlendState{Color: comp(s.eqRGB, s.srcRGB, s.dstRGB), Alpha: comp(s.eqA, s.srcA, s.dstA)}
	}
	for i := range k.colors {
		ts := wgpu.ColorTargetState{Format: k.formats[i], WriteMask: k.masks[i]}
		if k.blends&(1<<i) != 0 {
			ts.Blend = blend
		}
		d.Fragment.Targets = append(d.Fragment.Targets, ts)
	}
	if k.depthFormat != 0 {
		face := func(f *faceState) wgpu.StencilFaceState {
			if !s.stencilTest {
				return wgpu.StencilFaceState{Compare: wgpu.CompareFunctionAlways, FailOp: wgpu.StencilOperationKeep, DepthFailOp: wgpu.StencilOperationKeep, PassOp: wgpu.StencilOperationKeep}
			}
			return wgpu.StencilFaceState{Compare: compareFuncs[f.fn], FailOp: stencilOps[f.fail], DepthFailOp: stencilOps[f.depthFail], PassOp: stencilOps[f.pass]}
		}
		d.DepthStencil = &wgpu.DepthStencilState{Format: k.depthFormat, DepthWriteEnabled: optional(s.depthMask), DepthCompare: compareFuncs[s.depthFunc], StencilFront: face(&s.front), StencilBack: face(&s.back),
			StencilReadMask: s.front.readMask & 0xFF, StencilWriteMask: s.front.writeMask & 0xFF, DepthBias: int32(s.offsetUnits), DepthBiasSlopeScale: s.offsetFactor}
	}
	var p *wgpu.RenderPipeline
	c.do("program", func() (err error) {
		p, err = c.dev.TryCreateRenderPipeline(d)
		if err != nil {
			p = nil
		}
		return err
	})
	v.pipelines[*k] = p
	return p
}
