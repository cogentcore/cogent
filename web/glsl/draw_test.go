// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

//go:build !js

package glsl

import (
	"encoding/binary"
	"slices"
	"testing"

	"github.com/oliverbestmann/webgpu/wgpu"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// draw draws with the given program on 4 x 4 pixels, returning those,
// with the first row that is stored first.
func draw(t *testing.T, vs, fs string, opts Options, vertices, instances uint32, cull wgpu.CullMode, set func(st *Stage, buf []byte)) [16][4]byte {
	t.Helper()
	const size = 4
	p, err := Translate(vs, fs, opts)
	require.NoError(t, err)
	ad, err := wgpu.CreateInstance(nil).RequestAdapter(&wgpu.RequestAdapterOptions{})
	if err != nil {
		t.Skip(err)
	}
	dev, err := ad.RequestDevice(nil)
	require.NoError(t, err)
	var mods [2]*wgpu.ShaderModule
	var entries []wgpu.BindGroupEntry
	for i, st := range []*Stage{&p.Vertex, &p.Fragment} {
		mods[i], err = dev.TryCreateShaderModule(&wgpu.ShaderModuleDescriptor{GLSLSource: &wgpu.ShaderSourceGLSL{Code: st.Code, ShaderStage: []wgpu.ShaderStage{wgpu.ShaderStageVertex, wgpu.ShaderStageFragment}[i]}})
		require.NoError(t, err, st.Code)
		if st.Size == 0 {
			continue
		}
		data := make([]byte, st.Size)
		if st.Viewport >= 0 {
			put(data, st.Viewport, size, size)
		}
		set(st, data)
		buf, err := dev.TryCreateBufferInit(&wgpu.BufferInitDescriptor{Contents: data, Usage: wgpu.BufferUsageStorage})
		require.NoError(t, err)
		entries = append(entries, wgpu.BindGroupEntry{Binding: uint32(i), Buffer: buf, Size: wgpu.WholeSize})
	}
	pl, err := dev.TryCreateRenderPipeline(&wgpu.RenderPipelineDescriptor{
		Vertex:      wgpu.VertexState{Module: mods[0], EntryPoint: "main"},
		Primitive:   wgpu.PrimitiveState{Topology: wgpu.PrimitiveTopologyTriangleList, FrontFace: wgpu.FrontFaceCW, CullMode: cull},
		Multisample: wgpu.MultisampleState{Count: 1, Mask: 0xFFFFFFFF},
		Fragment:    &wgpu.FragmentState{Module: mods[1], EntryPoint: "main", Targets: []wgpu.ColorTargetState{{Format: wgpu.TextureFormatRGBA8Unorm, WriteMask: wgpu.ColorWriteMaskAll}}},
	})
	require.NoError(t, err)
	tex, err := dev.TryCreateTexture(&wgpu.TextureDescriptor{Size: wgpu.Extent3D{Width: size, Height: size, DepthOrArrayLayers: 1}, MipLevelCount: 1, SampleCount: 1, Dimension: wgpu.TextureDimension2D, Format: wgpu.TextureFormatRGBA8Unorm, Usage: wgpu.TextureUsageRenderAttachment | wgpu.TextureUsageCopySrc})
	require.NoError(t, err)
	enc, err := dev.TryCreateCommandEncoder(nil)
	require.NoError(t, err)
	pass := enc.BeginRenderPass(&wgpu.RenderPassDescriptor{ColorAttachments: []wgpu.RenderPassColorAttachment{{View: tex.CreateView(nil), LoadOp: wgpu.LoadOpClear, StoreOp: wgpu.StoreOpStore}}})
	pass.SetPipeline(pl)
	if len(entries) > 0 {
		bg, err := dev.TryCreateBindGroup(&wgpu.BindGroupDescriptor{Layout: pl.GetBindGroupLayout(0), Entries: entries})
		require.NoError(t, err)
		pass.SetBindGroup(0, bg, nil)
	}
	pass.Draw(vertices, instances, 0, 0)
	pass.End()
	read, err := dev.TryCreateBuffer(&wgpu.BufferDescriptor{Size: 256 * size, Usage: wgpu.BufferUsageCopyDst | wgpu.BufferUsageMapRead})
	require.NoError(t, err)
	enc.CopyTextureToBuffer(tex.AsImageCopy(), &wgpu.TexelCopyBufferInfo{Buffer: read, Layout: wgpu.TexelCopyBufferLayout{BytesPerRow: 256, RowsPerImage: size}}, &wgpu.Extent3D{Width: size, Height: size, DepthOrArrayLayers: 1})
	dev.GetQueue().Submit(enc.Finish(nil))
	read.MapAsync(wgpu.MapModeRead, 0, 256*size, func(s wgpu.MapAsyncStatus) { require.Equal(t, wgpu.MapAsyncStatusSuccess, s) })
	dev.Poll(true, nil)
	var px [16][4]byte
	data := read.GetMappedRange(0, 256*size)
	for i := range px {
		copy(px[i][:], data[i/size*256+i%size*4:])
	}
	return px
}

// fullVertex covers all with a triangle that is a front face.
const fullVertex = `#version 300 es
void main() { gl_Position = vec4(gl_VertexID == 1 ? 3.0 : -1.0, gl_VertexID == 2 ? 3.0 : -1.0, 0.0, 1.0); }`

// TestDrawRows tests that the first row is that at the bottom in WebGL,
// where depth is from 0, and which faces are the front ones.
func TestDrawRows(t *testing.T) {
	px := draw(t, fullVertex, `#version 300 es
precision highp float;
out vec4 c;
void main() { c = vec4(gl_FragCoord.xyz, gl_FrontFacing ? 4.0 : 0.0) / 4.0; }`, Options{}, 3, 1, wgpu.CullModeBack, nil)
	assert.Equal(t, [4]byte{32, 32, 32, 255}, px[0])
	assert.Equal(t, [4]byte{223, 32, 32, 255}, px[3])
	assert.Equal(t, [4]byte{32, 223, 32, 255}, px[12])
}

// TestDrawUniforms tests that the shader has the uniforms where they are
// said to be.
func TestDrawUniforms(t *testing.T) {
	px := draw(t, fullVertex, `#version 300 es
precision highp float;
struct Light { vec3 color; float power; vec2 at[2]; };
uniform float w[3];
uniform Light lights[2];
uniform bvec2 on;
uniform mat3 m;
uniform mat2 ms[2];
uniform bool flags[2];
uniform mat4x2 wide;
out vec4 c;
void main() {
	c = vec4(w[2] * 100.0 + lights[1].color.z * 10.0 + lights[1].at[1].y, m[2][1] * 100.0 + ms[1][1][0], on.y && !on.x && flags[1] ? 200.0 : 1.0, wide[3][1]) / 255.0;
}`, Options{}, 3, 1, wgpu.CullModeNone, func(st *Stage, buf []byte) {
		at := map[string]Value{}
		for _, u := range st.Uniforms {
			at[u.Name] = u
		}
		put(buf, at["w[0]"].Offset+2*at["w[0]"].Stride, 1)
		put(buf, at["lights[1].color"].Offset+8, 2)
		put(buf, at["lights[1].at[0]"].Offset+at["lights[1].at[0]"].Stride+4, 3)
		put(buf, at["m"].Offset+2*at["m"].ColumnStride+4, 1)
		put(buf, at["ms[0]"].Offset+at["ms[0]"].Stride+at["ms[0]"].ColumnStride, 45)
		put(buf, at["wide"].Offset+3*at["wide"].ColumnStride+4, 67)
		binary.LittleEndian.PutUint32(buf[at["on"].Offset+4:], 1)
		binary.LittleEndian.PutUint32(buf[at["flags[0]"].Offset+at["flags[0]"].Stride:], 1)
	})
	assert.Equal(t, [4]byte{123, 145, 200, 67}, px[5])
}

// TestDrawStructArguments tests uniforms that are structs with arrays, as
// arguments of functions (which were not found, as their arrays had other
// strides than those of the parameters), and where their members are.
func TestDrawStructArguments(t *testing.T) {
	px := draw(t, fullVertex, `#version 300 es
precision highp float;
struct One { float x; };
struct Layer { float width; float y; float z; float u; float v; };
struct Profile { Layer layers[2]; float w[2]; };
struct Air { vec3 sun; float r; Profile low; One one; float after; Profile high; };
uniform One first;
uniform float second;
uniform Air air;
uniform float last[2];
out vec4 c;
float f(const Layer l) { return l.v; }
float f(const Profile p) { const Layer ls[2] = p.layers; float[2] w = p.w; return f(ls[1]) + w[1]; }
float f(const Air a, const float s) { return f(a.high) * s + a.after; }
void main() {
	c = vec4(f(air, 10.0), second + first.x, last[1], f(air.low)) / 255.0;
}`, Options{}, 3, 1, wgpu.CullModeNone, func(st *Stage, buf []byte) {
		for name, v := range map[string]float32{"first.x": 100, "second": 5, "air.high.layers[1].v": 3, "air.after": 7, "air.low.layers[1].v": 90, "air.r": 1} {
			i := slices.IndexFunc(st.Uniforms, func(u Value) bool { return u.Name == name })
			require.GreaterOrEqual(t, i, 0, name)
			put(buf, st.Uniforms[i].Offset, v)
		}
		for name, v := range map[string]float32{"air.high.w[0]": 4, "air.low.w[0]": 2, "last[0]": 60} {
			i := slices.IndexFunc(st.Uniforms, func(u Value) bool { return u.Name == name })
			require.GreaterOrEqual(t, i, 0, name)
			put(buf, st.Uniforms[i].Offset+st.Uniforms[i].Stride, v)
		}
	})
	assert.Equal(t, [4]byte{77, 105, 60, 92}, px[5])
}

// TestDrawOverloadOrder tests that a function that calls another of the same
// name is after it, in a shader with prototypes.
func TestDrawOverloadOrder(t *testing.T) {
	px := draw(t, fullVertex, `#version 300 es
precision highp float;
out vec4 c;
float late(float x);
float f(float x) { return x + 1.0; }
float f(float x, float y) { return f(x) * f(y); }
void main() { c = vec4(f(2.0, 3.0), late(1.0), 0.0, 255.0) / 255.0; }
float late(float x) { return f(x, x); }`, Options{}, 3, 1, wgpu.CullModeNone, func(st *Stage, buf []byte) {})
	assert.Equal(t, [4]byte{12, 4, 0, 255}, px[5])
}

// TestDrawPoints tests a point of 2 pixels, in the middle at the left.
func TestDrawPoints(t *testing.T) {
	px := draw(t, "void main() { gl_Position = vec4(-0.5, 0.0, 0.0, 1.0); gl_PointSize = 2.0; }",
		"precision highp float; void main() { gl_FragColor = vec4(gl_PointCoord, 1.0, 1.0); }", Options{Points: true}, 6, 1, wgpu.CullModeNone, func(*Stage, []byte) {})
	var none [4]byte
	row := func(y int) [][4]byte { return px[4*y : 4*y+4] }
	assert.Equal(t, [][4]byte{none, none, none, none}, row(0))
	assert.Equal(t, [][4]byte{{64, 191, 255, 255}, {191, 191, 255, 255}, none, none}, row(1))
	assert.Equal(t, [][4]byte{{64, 64, 255, 255}, {191, 64, 255, 255}, none, none}, row(2))
}
