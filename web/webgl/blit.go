// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

//go:build !js

package webgl

import (
	"encoding/binary"
	"math"
	"strings"

	"github.com/oliverbestmann/webgpu/wgpu"
)

// blitKind is how a blit reads its source.
type blitKind int

const (
	blitNearest blitKind = iota
	blitLinear
	blitInt
	blitUint
	blitDepth
	blitDepthSamples
)

type blitKey struct {
	kind    blitKind
	format  wgpu.TextureFormat
	samples int
	noAlpha bool
}

// blitOp is a blit that is ready to be run.
type blitOp struct {
	pipeline *wgpu.RenderPipeline
	group    *wgpu.BindGroup
	view     *textureView
	resolve  *textureView
	depth    bool
	stencil  bool
	rect     [4]int
}

const blitShader = `
struct Rects {
	map: vec4<f32>,
	bounds: vec4<f32>,
}
@group(0) @binding(0) var<uniform> rects: Rects;
@group(0) @binding(1) var source: TEXTURE;
@group(0) @binding(2) var filtered: sampler;

@vertex fn vertex(@builtin(vertex_index) i: u32) -> @builtin(position) vec4<f32> {
	return vec4<f32>(f32(i & 1u) * 4.0 - 1.0, f32(i >> 1u) * 4.0 - 1.0, 0.0, 1.0);
}

@fragment fn fragment(@builtin(position) pos: vec4<f32>) -> RESULT {
	let at = pos.xy * rects.map.xy + rects.map.zw;
	if (any(at < rects.bounds.xy) || any(at >= rects.bounds.zw)) {
		discard;
	}
	return VALUE;
}
`

// blitPipeline returns the pipeline for a kind of blit.
func (c *Context) blitPipeline(k blitKey) *wgpu.RenderPipeline {
	if p := c.blits[k]; p != nil {
		return p
	}
	texture, result, value := "texture_2d<f32>", "@location(0) vec4<f32>", "textureLoad(source, vec2<i32>(at), 0)"
	tl := wgpu.TextureBindingLayout{SampleType: wgpu.TextureSampleTypeUnfilterableFloat, ViewDimension: wgpu.TextureViewDimension2D}
	switch k.kind {
	case blitLinear:
		value = "textureSampleLevel(source, filtered, at / vec2<f32>(textureDimensions(source)), 0.0)"
		tl.SampleType = wgpu.TextureSampleTypeFloat
	case blitInt:
		texture, result = "texture_2d<i32>", "@location(0) vec4<i32>"
		tl.SampleType = wgpu.TextureSampleTypeSint
	case blitUint:
		texture, result = "texture_2d<u32>", "@location(0) vec4<u32>"
		tl.SampleType = wgpu.TextureSampleTypeUint
	case blitDepth:
		texture, result = "texture_depth_2d", "@builtin(frag_depth) f32"
		tl.SampleType = wgpu.TextureSampleTypeDepth
	case blitDepthSamples:
		texture, result = "texture_depth_multisampled_2d", "@builtin(frag_depth) f32"
		tl.SampleType, tl.Multisampled = wgpu.TextureSampleTypeDepth, true
	}
	src := strings.NewReplacer("TEXTURE", texture, "RESULT", result, "VALUE", value).Replace(blitShader)
	var p *wgpu.RenderPipeline
	if !c.do("blit", func() (err error) {
		m := c.blitModules[k.kind]
		if m == nil {
			m, err = c.dev.TryCreateShaderModule(&wgpu.ShaderModuleDescriptor{WGSLSource: &wgpu.ShaderSourceWGSL{Code: src}})
			if err != nil {
				return err
			}
			c.blitModules[k.kind] = m
		}
		group, err := c.dev.TryCreateBindGroupLayout(&wgpu.BindGroupLayoutDescriptor{Entries: []wgpu.BindGroupLayoutEntry{
			{Binding: 0, Visibility: wgpu.ShaderStageFragment, Buffer: wgpu.BufferBindingLayout{Type: wgpu.BufferBindingTypeUniform}},
			{Binding: 1, Visibility: wgpu.ShaderStageFragment, Texture: tl},
			{Binding: 2, Visibility: wgpu.ShaderStageFragment, Sampler: wgpu.SamplerBindingLayout{Type: wgpu.SamplerBindingTypeFiltering}}}})
		if err != nil {
			return err
		}
		layout, err := c.dev.TryCreatePipelineLayout(&wgpu.PipelineLayoutDescriptor{BindGroupLayouts: []*wgpu.BindGroupLayout{group}})
		if err != nil {
			return err
		}
		d := &wgpu.RenderPipelineDescriptor{Layout: layout, Vertex: wgpu.VertexState{Module: m, EntryPoint: "vertex"}, Fragment: &wgpu.FragmentState{Module: m, EntryPoint: "fragment"},
			Primitive: wgpu.PrimitiveState{Topology: wgpu.PrimitiveTopologyTriangleList}, Multisample: wgpu.MultisampleState{Count: uint32(k.samples), Mask: 0xFFFFFFFF}}
		if k.kind >= blitDepth {
			keep := wgpu.StencilFaceState{Compare: wgpu.CompareFunctionAlways, FailOp: wgpu.StencilOperationKeep, DepthFailOp: wgpu.StencilOperationKeep, PassOp: wgpu.StencilOperationKeep}
			d.DepthStencil = &wgpu.DepthStencilState{Format: k.format, DepthWriteEnabled: wgpu.OptionalBoolTrue, DepthCompare: wgpu.CompareFunctionAlways, StencilFront: keep, StencilBack: keep}
		} else {
			mask := wgpu.ColorWriteMaskAll
			if k.noAlpha {
				mask &^= wgpu.ColorWriteMaskAlpha
			}
			d.Fragment.Targets = []wgpu.ColorTargetState{{Format: k.format, WriteMask: mask}}
		}
		p, err = c.dev.TryCreateRenderPipeline(d)
		return err
	}) {
		return nil
	}
	c.blits[k] = p
	return p
}

// newBlit returns a blit from a rectangle of an image to one of another,
// each from x0, y0 to x1, y1, where the ends can be before the starts. The
// source has one sample, except for depth.
func (c *Context) newBlit(src, dst *attachment, from, to [4]int, scissor *[4]int, linear bool) *blitOp {
	st, dt := src.tex, dst.tex
	k := blitKey{format: dt.f.gpu, samples: dt.samples, noAlpha: dt.f.noAlpha}
	aspect := wgpu.TextureAspectAll
	switch {
	case st.f.depth:
		k.kind, aspect = blitDepth, wgpu.TextureAspectDepthOnly
		if st.samples > 1 {
			k.kind = blitDepthSamples
		}
	case st.f.sample == wgpu.TextureSampleTypeSint:
		k.kind = blitInt
	case st.f.sample == wgpu.TextureSampleTypeUint:
		k.kind = blitUint
	case linear && st.f.filter:
		k.kind = blitLinear
	}
	p := c.blitPipeline(k)
	sv := c.layerView(st, src.level, src.layer, aspect)
	op := &blitOp{pipeline: p, view: c.layerView(dt, dst.level, dst.layer, wgpu.TextureAspectAll), depth: dt.f.depth, stencil: dt.f.stencil}
	if dst.resolve != nil {
		op.resolve = c.layerView(dst.resolve, 0, 0, wgpu.TextureAspectAll)
	}
	w, h, _ := dt.size(dst.level)
	x0, x1, y0, y1 := min(to[0], to[2]), max(to[0], to[2]), min(to[1], to[3]), max(to[1], to[3])
	if scissor != nil {
		x0, y0, x1, y1 = max(x0, scissor[0]), max(y0, scissor[1]), min(x1, scissor[0]+scissor[2]), min(y1, scissor[1]+scissor[3])
	}
	op.rect = [4]int{max(x0, 0), max(y0, 0), min(x1, w), min(y1, h)}
	if p == nil || sv == nil || op.view == nil || op.rect[0] >= op.rect[2] || op.rect[1] >= op.rect[3] {
		return nil
	}
	sw, sh, _ := st.size(src.level)
	sx := float64(from[2]-from[0]) / float64(to[2]-to[0])
	sy := float64(from[3]-from[1]) / float64(to[3]-to[1])
	vals := []float64{sx, sy, float64(from[0]) - float64(to[0])*sx, float64(from[1]) - float64(to[1])*sy,
		float64(max(min(from[0], from[2]), 0)), float64(max(min(from[1], from[3]), 0)), float64(min(max(from[0], from[2]), sw)), float64(min(max(from[1], from[3]), sh))}
	data := make([]byte, 32)
	for i, v := range vals {
		binary.LittleEndian.PutUint32(data[4*i:], math.Float32bits(float32(v)))
	}
	if !c.do("blit", func() error {
		if c.blitSampler == nil {
			s, err := c.dev.TryCreateSampler(&wgpu.SamplerDescriptor{AddressModeU: wgpu.AddressModeClampToEdge, AddressModeV: wgpu.AddressModeClampToEdge, AddressModeW: wgpu.AddressModeClampToEdge,
				MagFilter: wgpu.FilterModeLinear, MinFilter: wgpu.FilterModeLinear, MipmapFilter: wgpu.MipmapFilterModeNearest, LodMaxClamp: 32, MaxAnisotropy: 1})
			if err != nil {
				return err
			}
			c.blitSampler = s
		}
		buf, err := c.dev.TryCreateBufferInit(&wgpu.BufferInitDescriptor{Contents: data, Usage: wgpu.BufferUsageUniform})
		if err != nil {
			return err
		}
		c.dead = append(c.dead, buf)
		op.group, err = c.dev.TryCreateBindGroup(&wgpu.BindGroupDescriptor{Layout: p.GetBindGroupLayout(0), Entries: []wgpu.BindGroupEntry{
			{Binding: 0, Buffer: buf, Size: uint64(len(data))}, {Binding: 1, TextureView: sv.TextureView}, {Binding: 2, Sampler: c.blitSampler}}})
		return err
	}) {
		return nil
	}
	return op
}

// runBlit adds a blit to the encoder.
func (c *Context) runBlit(enc *wgpu.CommandEncoder, op *blitOp) error {
	d := &wgpu.RenderPassDescriptor{}
	if op.depth {
		d.DepthStencilAttachment = &wgpu.RenderPassDepthStencilAttachment{View: op.view.TextureView, DepthLoadOp: wgpu.LoadOpLoad, DepthStoreOp: wgpu.StoreOpStore}
		if op.stencil {
			d.DepthStencilAttachment.StencilLoadOp, d.DepthStencilAttachment.StencilStoreOp = wgpu.LoadOpLoad, wgpu.StoreOpStore
		}
	} else {
		a := wgpu.RenderPassColorAttachment{View: op.view.TextureView, LoadOp: wgpu.LoadOpLoad, StoreOp: wgpu.StoreOpStore}
		if op.resolve != nil {
			a.ResolveTarget = op.resolve.TextureView
		}
		d.ColorAttachments = []wgpu.RenderPassColorAttachment{a}
	}
	p, err := enc.TryBeginRenderPass(d)
	if err != nil {
		return err
	}
	p.SetPipeline(op.pipeline)
	p.SetBindGroup(0, op.group, nil)
	p.SetScissorRect(uint32(op.rect[0]), uint32(op.rect[1]), uint32(op.rect[2]-op.rect[0]), uint32(op.rect[3]-op.rect[1]))
	p.Draw(3, 1, 0, 0)
	return p.TryEnd()
}

// blit copies a rectangle of an image to one of another, resolving its
// samples if it has them.
func (c *Context) blit(src, dst *attachment, from, to [4]int, scissor *[4]int, linear bool) {
	c.Flush()
	const what = "blit"
	st, dt := src.tex, dst.tex
	sw, sh, _ := st.size(src.level)
	dw, dh, _ := dt.size(dst.level)
	inside := func(r [4]int, w, h int) bool {
		return r[0] >= 0 && r[1] >= 0 && r[0] <= r[2] && r[1] <= r[3] && r[2] <= w && r[3] <= h
	}
	w, h := from[2]-from[0], from[3]-from[1]
	exact := scissor == nil && st.f == dt.f && w == to[2]-to[0] && h == to[3]-to[1] && inside(from, sw, sh) && inside(to, dw, dh)
	whole := exact && w == sw && h == sh && w == dw && h == dh
	if st.samples > 1 && !st.f.depth {
		if st.f.comp.integer() {
			c.fail(INVALID_OPERATION, "%s: samples of integers are not supported", what)
			return
		}
		to := dst
		if !whole || dt.samples > 1 {
			t := &Texture{target: TEXTURE_2D, samples: 1}
			if !c.allocate(t, st.f, sw, sh, 1, 1) {
				return
			}
			defer c.drop(t)
			to = &attachment{tex: t}
		}
		view, resolve := c.layerView(st, src.level, src.layer, wgpu.TextureAspectAll), c.layerView(to.tex, to.level, to.layer, wgpu.TextureAspectAll)
		if view == nil || resolve == nil {
			return
		}
		if !c.do(what, func() error {
			return c.encode(func(enc *wgpu.CommandEncoder) error {
				p, err := enc.TryBeginRenderPass(&wgpu.RenderPassDescriptor{ColorAttachments: []wgpu.RenderPassColorAttachment{{View: view.TextureView, ResolveTarget: resolve.TextureView, LoadOp: wgpu.LoadOpLoad, StoreOp: wgpu.StoreOpStore}}})
				if err != nil {
					return err
				}
				return p.TryEnd()
			})
		}) || to == dst {
			return
		}
		src, st = to, to.tex
	}
	same := st == dt && src.level == dst.level && src.layer == dst.layer
	if exact && !same && st.samples == dt.samples && dst.resolve == nil && (whole || (!st.f.depth && !st.f.stencil && st.samples == 1)) {
		c.do(what, func() error {
			return c.encode(func(enc *wgpu.CommandEncoder) error {
				return enc.TryCopyTextureToTexture(&wgpu.TexelCopyTextureInfo{Texture: st.gpu, MipLevel: uint32(src.level), Origin: wgpu.Origin3D{X: uint32(from[0]), Y: uint32(from[1]), Z: uint32(src.layer)}},
					&wgpu.TexelCopyTextureInfo{Texture: dt.gpu, MipLevel: uint32(dst.level), Origin: wgpu.Origin3D{X: uint32(to[0]), Y: uint32(to[1]), Z: uint32(dst.layer)}},
					&wgpu.Extent3D{Width: uint32(w), Height: uint32(h), DepthOrArrayLayers: 1})
			})
		})
		return
	}
	if same || !dt.f.render || (st.f.stencil && !st.f.depth) || st.f.depth != dt.f.depth || (st.f.comp.integer() && st.f.sample != dt.f.sample) || (!st.f.comp.integer() && dt.f.comp.integer()) {
		c.fail(INVALID_OPERATION, "%s: the images are the same or have formats that cannot be copied", what)
		return
	}
	if from[0] == from[2] || from[1] == from[3] || to[0] == to[2] || to[1] == to[3] {
		return
	}
	if op := c.newBlit(src, dst, from, to, scissor, linear); op != nil {
		c.do(what, func() error {
			return c.encode(func(enc *wgpu.CommandEncoder) error { return c.runBlit(enc, op) })
		})
	}
}

// BlitFramebuffer copies a rectangle of the framebuffer for reading to one
// of that for drawing.
func (c *Context) BlitFramebuffer(from, to [4]int, mask, filter uint32) {
	const what = "blitFramebuffer"
	if mask&^(COLOR_BUFFER_BIT|DEPTH_BUFFER_BIT|STENCIL_BUFFER_BIT) != 0 || (filter == LINEAR && mask&(DEPTH_BUFFER_BIT|STENCIL_BUFFER_BIT) != 0) {
		c.fail(INVALID_OPERATION, "%s: mask 0x%X, filter 0x%X", what, mask, filter)
		return
	}
	d := c.currentTarget(what)
	if d == nil {
		return
	}
	r, status := c.targetOf(c.readFB)
	if r == nil {
		c.fail(INVALID_FRAMEBUFFER_OPERATION, "%s: the framebuffer is not complete: 0x%X", what, status)
		return
	}
	if d.canvas {
		c.def.drawn = true
		if c.def.fresh {
			c.begin(d)
		}
	}
	var scissor *[4]int
	if c.scissorTest && (c.scissor[0] > 0 || c.scissor[1] > 0 || c.scissor[0]+c.scissor[2] < d.w || c.scissor[1]+c.scissor[3] < d.h) {
		s := c.scissor
		scissor = &s
	}
	if mask&COLOR_BUFFER_BIT != 0 && (c.readFB == nil || (c.readFB.read >= 0 && r.colors[c.readFB.read].tex != nil)) {
		src := c.readSource(what)
		if src == nil {
			return
		}
		for i := range d.colors[:d.n] {
			if ct := &d.colors[i]; ct.tex != nil && ct.draw {
				c.blit(src, &attachment{tex: ct.tex, level: ct.level, layer: ct.layer, resolve: ct.resolved}, from, to, scissor, filter == LINEAR)
			}
		}
	}
	if mask&DEPTH_BUFFER_BIT != 0 && r.depth != nil && d.depth != nil && r.depth.f.depth && d.depth.f.depth {
		c.blit(&attachment{tex: r.depth, level: r.depthLevel, layer: r.depthLayer}, &attachment{tex: d.depth, level: d.depthLevel, layer: d.depthLayer}, from, to, scissor, false)
	}
}
