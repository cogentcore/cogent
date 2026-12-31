// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

//go:build !js

package webgl

import (
	"encoding/binary"
	"image"
	"image/color"
	"math"
	"strings"
	"sync"
	"testing"

	"cogentcore.org/cogent/web/glsl"
	"cogentcore.org/cogent/web/gpuscope"
	"github.com/oliverbestmann/webgpu/wgpu"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var testDevice = sync.OnceValues(func() (*wgpu.Device, error) {
	ad, err := wgpu.CreateInstance(nil).RequestAdapter(&wgpu.RequestAdapterOptions{})
	if err != nil {
		return nil, err
	}
	limits := Limits(ad.GetLimits())
	return ad.RequestDevice(&wgpu.DeviceDescriptor{RequiredFeatures: Features(ad.HasFeature), RequiredLimits: &limits})
})

// tester has a context, and fails for what it logs unless that is wanted.
type tester struct {
	*Context
	t      testing.TB
	logged []string
	w, h   int
}

func newTester(t testing.TB, version, w, h int, attrs Attributes) *tester {
	t.Helper()
	dev, err := testDevice()
	if dev == nil {
		t.Skip(err)
	}
	g := &tester{t: t, w: w, h: h}
	g.Context = NewContext(dev, dev.GetQueue(), Options{Version: version, Attributes: attrs, Do: func(f func() error) error { return gpuscope.Do(dev, f) }, Size: func() (int, int) { return g.w, g.h }, Log: func(msg string) { g.logged = append(g.logged, msg) }})
	return g
}

// ok fails if there was an error.
func (g *tester) ok() {
	g.t.Helper()
	if !assert.Empty(g.t, g.logged) || !assert.Equal(g.t, uint32(0), g.GetError()) {
		g.t.FailNow()
	}
}

// fails checks that there was the given error.
func (g *tester) fails(code uint32, text string) {
	g.t.Helper()
	assert.Equal(g.t, code, g.GetError())
	assert.Contains(g.t, strings.Join(g.logged, "\n"), text)
	g.logged = nil
}

func (g *tester) use(vs, fs string, locations ...string) *Program {
	g.t.Helper()
	p := g.CreateProgram()
	for i, src := range []string{vs, fs} {
		s := g.CreateShader([]uint32{VERTEX_SHADER, FRAGMENT_SHADER}[i])
		s.Source = src
		g.CompileShader(s)
		require.Equal(g.t, true, g.ShaderParameter(s, COMPILE_STATUS), g.ShaderLog(s))
		g.AttachShader(p, s)
	}
	for i, l := range locations {
		g.BindAttribLocation(p, i, l)
	}
	g.LinkProgram(p)
	require.Equal(g.t, true, g.ProgramParameter(p, LINK_STATUS), g.ProgramLog(p))
	g.UseProgram(p)
	return p
}

func floatData(v ...float32) []byte {
	b := make([]byte, 4*len(v))
	for i, f := range v {
		binary.LittleEndian.PutUint32(b[4*i:], math.Float32bits(f))
	}
	return b
}

func floatBits(v ...float32) []uint32 {
	b := make([]uint32, len(v))
	for i, f := range v {
		b[i] = math.Float32bits(f)
	}
	return b
}

// array sets an attribute to floats, returning its buffer.
func (g *tester) array(loc, size int, v ...float32) *Buffer {
	b := g.CreateBuffer()
	g.BindBuffer(ARRAY_BUFFER, b)
	g.BufferData(ARRAY_BUFFER, floatData(v...), 0, STATIC_DRAW)
	g.AttribPointer(loc, size, FLOAT, false, false, 0, 0)
	g.EnableAttrib(loc, true)
	return b
}

// pixels returns the pixels as letters, with the row at the bottom first.
func (g *tester) pixels(w, h int) string {
	g.t.Helper()
	px := make([]byte, 4*w*h)
	g.ReadPixels(0, 0, w, h, RGBA, UNSIGNED_BYTE, px)
	return letters(px, w)
}

func letters(px []byte, w int) string {
	var s strings.Builder
	names := map[[3]byte]byte{{0, 0, 0}: 'k', {255, 0, 0}: 'r', {0, 255, 0}: 'g', {0, 0, 255}: 'b', {255, 255, 255}: 'w', {255, 255, 0}: 'y', {0, 255, 255}: 'c', {255, 0, 255}: 'm'}
	for i := 0; i < len(px); i += 4 {
		if i > 0 && i/4%w == 0 {
			s.WriteByte(' ')
		}
		n, ok := names[[3]byte(px[i:])]
		switch {
		case px[i+3] == 0 && n == 'k':
			n = '.'
		case !ok:
			n = '?'
		}
		s.WriteByte(n)
	}
	return s.String()
}

const (
	flatVS  = "attribute vec2 pos; void main() { gl_Position = vec4(pos, 0.0, 1.0); }"
	flatFS  = "precision mediump float; uniform vec4 color; void main() { gl_FragColor = color; }"
	flat3VS = "#version 300 es\nin vec2 pos; void main() { gl_Position = vec4(pos, 0.0, 1.0); }"
)

var noAA = Attributes{Alpha: true, Depth: true, Stencil: true, PremultipliedAlpha: true}

func (g *tester) color(p *Program, v ...float32) {
	g.SetUniform(g.UniformLocation(p, "color"), glsl.Float, 4, floatBits(v...))
}

func TestPrimitives(t *testing.T) {
	g := newTester(t, 1, 4, 4, noAA)
	p := g.use(flatVS, flatFS, "pos")
	g.color(p, 1, 0, 0, 1)
	// the lower left quarter
	g.array(0, 2, -1, -1, 0, -1, 0, 0, -1, 0)
	draw := func(want string, f func()) {
		t.Helper()
		g.Clear(COLOR_BUFFER_BIT)
		f()
		assert.Equal(t, want, g.pixels(4, 4))
		g.ok()
	}
	quarter := "rr.. rr.. .... ...."
	draw(quarter, func() { g.DrawArrays(TRIANGLE_FAN, 0, 4, 1) })
	ib := g.CreateBuffer()
	g.BindBuffer(ELEMENT_ARRAY_BUFFER, ib)
	g.BufferData(ELEMENT_ARRAY_BUFFER, []byte{0, 1, 2, 0, 2, 3, 1, 0, 2, 3}, 0, STATIC_DRAW)
	draw(quarter, func() { g.DrawElements(TRIANGLES, 6, UNSIGNED_BYTE, 0, 1) })
	draw(quarter, func() { g.DrawElements(TRIANGLE_STRIP, 4, UNSIGNED_BYTE, 6, 1) })
	draw(quarter, func() {
		g.DrawElements(TRIANGLE_FAN, 3, UNSIGNED_BYTE, 0, 1)
		g.DrawElements(TRIANGLE_FAN, 3, UNSIGNED_BYTE, 3, 1)
	})
	g.BufferData(ELEMENT_ARRAY_BUFFER, []byte{9, 9, 0, 0, 1, 0, 2, 0, 0, 0, 2, 0, 3, 0}, 0, STATIC_DRAW)
	draw(quarter, func() { g.DrawElements(TRIANGLES, 6, UNSIGNED_SHORT, 2, 1) })

	// the attributes of the buffer change while draws are recorded
	draw("rrrr rrrr .... ....", func() {
		g.DrawArrays(TRIANGLE_FAN, 0, 4, 1)
		g.BufferSubData(ARRAY_BUFFER, 0, floatData(0, -1, 1, -1, 1, 0, 0, 0))
		g.DrawArrays(TRIANGLE_FAN, 0, 4, 1)
	})
	// (the corners are not at the centers of pixels, where it depends on the
	// driver whether the pixel is drawn)
	g.array(0, 2, -0.8, -0.8, 0.8, -0.8, 0.8, 0.8, -0.8, 0.8)
	draw("rrrr r..r r..r rrrr", func() { g.DrawArrays(LINE_LOOP, 0, 4, 1) })

	g.DrawArrays(TRIANGLES, 0, 6, 1)
	g.fails(INVALID_OPERATION, "too few")
	g.DrawElements(TRIANGLES, 9, UNSIGNED_SHORT, 0, 1)
	g.fails(INVALID_OPERATION, "indexes")
	g.BufferData(ELEMENT_ARRAY_BUFFER, []byte{0, 1, 7}, 0, STATIC_DRAW)
	g.DrawElements(TRIANGLES, 3, UNSIGNED_BYTE, 0, 1)
	g.fails(INVALID_OPERATION, "too few")
}

func TestPoints(t *testing.T) {
	g := newTester(t, 1, 4, 4, noAA)
	p := g.use("attribute vec2 pos; void main() { gl_Position = vec4(pos, 0.0, 1.0); gl_PointSize = 2.0; }",
		"precision mediump float; uniform vec4 color; void main() { gl_FragColor = vec4(gl_PointCoord.y < 0.5 ? 1.0 : 0.0, color.gba); }", "pos")
	g.color(p, 0, 1, 0, 1)
	g.array(0, 2, 9, 9, -0.5, -0.5, 0.5, 0.5)
	g.DrawArrays(POINTS, 1, 2, 1)
	assert.Equal(t, "gg.. yy.. ..gg ..yy", g.pixels(4, 4)) // (y is from the top)
	g.ok()
	g.Clear(COLOR_BUFFER_BIT)
	g.BindBuffer(ELEMENT_ARRAY_BUFFER, g.CreateBuffer())
	g.BufferData(ELEMENT_ARRAY_BUFFER, []byte{2, 0, 1}, 0, STATIC_DRAW)
	g.DrawElements(POINTS, 3, UNSIGNED_BYTE, 0, 1)
	assert.Equal(t, "gg.. yy.. ..gg ..yy", g.pixels(4, 4))
	g.Clear(COLOR_BUFFER_BIT)
	g.Viewport(2, 0, 2, 2)
	g.array(0, 2, 0, 0)
	g.DrawArrays(POINTS, 0, 1, 1)
	assert.Equal(t, "..gg ..yy .... ....", g.pixels(4, 4))
	g.ok()
}

func TestStateAndClears(t *testing.T) {
	g := newTester(t, 1, 4, 4, noAA)
	p := g.use(flatVS, flatFS, "pos")
	full := func() { g.DrawArrays(TRIANGLE_STRIP, 0, 4, 1) }
	g.array(0, 2, -1, -1, 1, -1, -1, 1, 1, 1)
	g.color(p, 0, 0, 1, 1)

	g.ClearColor(1, 0, 0, 1)
	g.Clear(COLOR_BUFFER_BIT)
	g.Enable(SCISSOR_TEST, true)
	g.Scissor(1, 0, 2, 1)
	full()
	assert.Equal(t, "rbbr rrrr rrrr rrrr", g.pixels(4, 4))
	g.Scissor(-1, 2, 2, 9)
	g.ClearColor(0, 1, 0, 1)
	g.ColorMask(false, true, false, true)
	g.Clear(COLOR_BUFFER_BIT)
	assert.Equal(t, "rbbr rrrr yrrr yrrr", g.pixels(4, 4))
	g.Enable(SCISSOR_TEST, false)
	g.ColorMask(true, true, true, true)
	g.ClearColor(0, 0, 0, 1)
	g.Clear(COLOR_BUFFER_BIT)

	// a viewport that is partly outside
	g.Viewport(2, 2, 4, 4)
	full()
	assert.Equal(t, "kkkk kkkk kkbb kkbb", g.pixels(4, 4))
	g.Viewport(-2, -2, 4, 4)
	full()
	assert.Equal(t, "bbkk bbkk kkbb kkbb", g.pixels(4, 4))
	g.Viewport(0, 0, 4, 4)

	// stencil: draw where it was set
	g.ClearStencil(0)
	g.Clear(COLOR_BUFFER_BIT | STENCIL_BUFFER_BIT)
	g.Enable(SCISSOR_TEST, true)
	g.Scissor(0, 0, 2, 2)
	g.ClearStencil(3)
	g.Clear(STENCIL_BUFFER_BIT)
	g.Enable(SCISSOR_TEST, false)
	g.Enable(STENCIL_TEST, true)
	g.StencilFunc(FRONT_AND_BACK, EQUAL, 3, 0xFF)
	full()
	assert.Equal(t, "bbkk bbkk kkkk kkkk", g.pixels(4, 4))
	g.Enable(STENCIL_TEST, false)

	// blending and depth
	g.Clear(COLOR_BUFFER_BIT | DEPTH_BUFFER_BIT)
	full()
	g.Enable(BLEND, true)
	g.BlendFunc(ONE, ONE, ONE, ONE)
	g.color(p, 1, 0, 0, 0)
	full()
	assert.Equal(t, "mmmm mmmm mmmm mmmm", g.pixels(4, 4))
	g.Enable(BLEND, false)
	g.Enable(DEPTH_TEST, true)
	g.ClearDepth(0.25) // (0 is at 0.5)
	g.Clear(COLOR_BUFFER_BIT | DEPTH_BUFFER_BIT)
	full()
	assert.Equal(t, "kkkk kkkk kkkk kkkk", g.pixels(4, 4))
	g.DepthFunc(GREATER)
	full()
	assert.Equal(t, "rrrr rrrr rrrr rrrr", g.pixels(4, 4))

	// culling: the strip is counterclockwise
	g.Enable(DEPTH_TEST, false)
	g.Clear(COLOR_BUFFER_BIT)
	g.Enable(CULL_FACE, true)
	full()
	assert.Equal(t, "rrrr rrrr rrrr rrrr", g.pixels(4, 4))
	g.Clear(COLOR_BUFFER_BIT)
	g.CullFace(FRONT)
	full()
	assert.Equal(t, "kkkk kkkk kkkk kkkk", g.pixels(4, 4))
	g.ok()
}

const (
	texVS = "attribute vec2 pos; varying vec2 uv; void main() { uv = pos * 0.5 + 0.5; gl_Position = vec4(pos, 0.0, 1.0); }"
	texFS = "precision mediump float; uniform sampler2D tex; varying vec2 uv; void main() { gl_FragColor = texture2D(tex, uv); }"
)

func (g *tester) texture(target uint32) *Texture {
	tex := g.CreateTexture()
	g.BindTexture(target, tex)
	g.TexParameter(target, TEXTURE_MIN_FILTER, NEAREST)
	g.TexParameter(target, TEXTURE_MAG_FILTER, NEAREST)
	return tex
}

func TestTextures(t *testing.T) {
	g := newTester(t, 1, 4, 4, noAA)
	g.use(texVS, texFS, "pos")
	g.array(0, 2, -1, -1, 1, -1, -1, 1, 1, 1)
	shows := func(want string) {
		t.Helper()
		g.DrawArrays(TRIANGLE_STRIP, 0, 4, 1)
		assert.Equal(t, want, g.pixels(4, 4))
		g.ok()
	}
	shows("kkkk kkkk kkkk kkkk") // (none is black)
	g.texture(TEXTURE_2D)
	g.TexImage(TEXTURE_2D, 0, RGBA, 2, 2, 1, RGBA, UNSIGNED_BYTE, []byte{255, 0, 0, 255, 0, 255, 0, 255, 0, 0, 255, 255, 255, 255, 255, 255})
	shows("rrgg rrgg bbww bbww")
	g.PixelStore(UNPACK_FLIP_Y_WEBGL, 1)
	g.TexImage(TEXTURE_2D, 0, RGB, 2, 2, 1, RGB, UNSIGNED_BYTE, []byte{255, 0, 0, 0, 255, 0, 9, 9, 0, 0, 255, 255, 255, 255})
	shows("bbww bbww rrgg rrgg")
	g.PixelStore(UNPACK_FLIP_Y_WEBGL, 0)
	g.TexSubImage(TEXTURE_2D, 0, 1, 0, 0, 1, 1, 1, RGB, UNSIGNED_SHORT_5_6_5, []byte{0, 0xF8})
	shows("bbrr bbrr rrgg rrgg")
	g.TexImage(TEXTURE_2D, 0, LUMINANCE, 2, 1, 1, LUMINANCE, FLOAT, floatData(1, 0))
	shows("wwkk wwkk wwkk wwkk")

	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.Set(0, 0, color.RGBA{255, 0, 0, 255})
	img.Set(1, 1, color.RGBA{0, 0, 128, 128}) // (premultiplied)
	g.TexImageSource(TEXTURE_2D, 0, RGBA, RGBA, UNSIGNED_BYTE, &Image{Pix: img.Pix, W: 2, H: 2, Stride: img.Stride, Premultiplied: true})
	shows("rr.. rr.. ..bb ..bb") // (the first row of the image is the first)

	// mipmaps: the average
	g.TexImage(TEXTURE_2D, 0, RGBA, 4, 4, 1, RGBA, UNSIGNED_BYTE, []byte(strings.Repeat("\xff\xff\xff\xff\x00\x00\x00\xff", 8)))
	g.GenerateMipmap(TEXTURE_2D)
	g.TexParameter(TEXTURE_2D, TEXTURE_MIN_FILTER, NEAREST_MIPMAP_NEAREST)
	g.Viewport(0, 0, 1, 1)
	g.DrawArrays(TRIANGLE_STRIP, 0, 4, 1)
	var px [4]byte
	g.ReadPixels(0, 0, 1, 1, RGBA, UNSIGNED_BYTE, px[:])
	assert.InDelta(t, 128, int(px[0]), 1)
	g.ok()

	// a texture that is drawn to, then used, then changed and used again
	g.Viewport(0, 0, 4, 4)
	fb, to := g.CreateFramebuffer(), g.texture(TEXTURE_2D)
	g.TexImage(TEXTURE_2D, 0, RGBA, 4, 4, 1, RGBA, UNSIGNED_BYTE, nil)
	g.BindFramebuffer(FRAMEBUFFER, fb)
	g.FramebufferTexture(FRAMEBUFFER, COLOR_ATTACHMENT0, TEXTURE_2D, to, 0, 0)
	assert.Equal(t, uint32(FRAMEBUFFER_COMPLETE), g.CheckFramebufferStatus(FRAMEBUFFER))
	g.DrawArrays(TRIANGLE_STRIP, 0, 4, 1)
	g.fails(INVALID_OPERATION, "also drawn to")
	g.ClearColor(0, 1, 0, 1)
	g.Clear(COLOR_BUFFER_BIT)
	g.TexSubImage(TEXTURE_2D, 0, 0, 0, 0, 1, 1, 1, RGBA, UNSIGNED_BYTE, []byte{255, 0, 0, 255})
	g.BindFramebuffer(FRAMEBUFFER, nil)
	shows("rggg gggg gggg gggg")
	g.BindFramebuffer(FRAMEBUFFER, fb)
	g.CopyTexSubImage(TEXTURE_2D, 0, 0, 0, 0, 0, 0, 4, 4) // (the same)
	g.logged, g.err = nil, 0
	other := g.texture(TEXTURE_2D)
	g.CopyTexImage(TEXTURE_2D, 0, RGB, -1, 0, 4, 4)
	g.BindFramebuffer(FRAMEBUFFER, nil)
	shows("krgg kggg kggg kggg")
	g.DeleteTexture(other)
	shows("kkkk kkkk kkkk kkkk")
}

func TestCubeAndUnits(t *testing.T) {
	g := newTester(t, 1, 2, 2, noAA)
	p := g.use("attribute vec2 pos; void main() { gl_Position = vec4(pos, 0.0, 1.0); }",
		"precision mediump float; uniform samplerCube cube; uniform sampler2D texs[2]; uniform vec3 dir; void main() { gl_FragColor = textureCube(cube, dir) + texture2D(texs[0], vec2(0.5)) + texture2D(texs[1], vec2(0.5)); }", "pos")
	g.array(0, 2, -1, -1, 1, -1, -1, 1, 1, 1)
	g.SetUniform(g.UniformLocation(p, "cube"), glsl.Int, 1, []uint32{3})
	g.SetUniform(g.UniformLocation(p, "texs"), glsl.Int, 1, []uint32{1, 5})
	assert.Equal(t, 5, g.GetUniform(p, g.UniformLocation(p, "texs[1]")))
	g.ActiveTexture(TEXTURE0 + 3)
	g.texture(TEXTURE_CUBE_MAP)
	for i := range 6 {
		g.TexImage(TEXTURE_CUBE_MAP_POSITIVE_X+uint32(i), 0, RGBA, 1, 1, 1, RGBA, UNSIGNED_BYTE, []byte{0, 0, uint8(i / 5 * 255), 255})
	}
	g.ActiveTexture(TEXTURE0 + 5)
	g.texture(TEXTURE_2D)
	g.TexImage(TEXTURE_2D, 0, RGBA, 1, 1, 1, RGBA, UNSIGNED_BYTE, []byte{255, 0, 0, 255})
	g.SetUniform(g.UniformLocation(p, "dir"), glsl.Float, 3, floatBits(0, 0, -1))
	g.DrawArrays(TRIANGLE_STRIP, 0, 4, 1)
	assert.Equal(t, "mm mm", g.pixels(2, 2))
	g.SetUniform(g.UniformLocation(p, "dir"), glsl.Float, 3, floatBits(0, 1, 0))
	g.DrawArrays(TRIANGLE_STRIP, 0, 4, 1)
	assert.Equal(t, "rr rr", g.pixels(2, 2))
	g.ok()
}

func TestInstancesAndBlocks(t *testing.T) {
	g := newTester(t, 2, 4, 4, noAA)
	p := g.use(`#version 300 es
		in vec2 pos; in vec2 offset; in vec4 tint; in uint kind; flat out vec4 v;
		layout(std140) uniform Scale { float unused; vec2 scale; };
		void main() { v = kind == 7u ? vec4(tint.rgb, 1.0) : vec4(0); gl_Position = vec4(pos * scale + offset, 0.0, 1.0); }`,
		"#version 300 es\nprecision highp float; flat in vec4 v; out vec4 o; void main() { o = v; }", "pos", "offset", "tint", "kind")
	g.array(0, 2, -1, -1, 1, -1, -1, 1, 1, 1)
	g.array(1, 2, -0.5, -0.5, 0.5, 0.5)
	g.AttribDivisor(1, 1)
	b := g.CreateBuffer()
	g.BindBuffer(ARRAY_BUFFER, b)
	g.BufferData(ARRAY_BUFFER, []byte{255, 0, 0, 0, 255, 0}, 0, STATIC_DRAW)
	g.AttribPointer(2, 3, UNSIGNED_BYTE, true, false, 0, 0) // (converted)
	g.EnableAttrib(2, true)
	g.AttribDivisor(2, 1)
	g.SetAttrib(3, glsl.Uint, [4]uint32{7})
	ub := g.CreateBuffer()
	g.BindBuffer(UNIFORM_BUFFER, ub)
	g.BufferData(UNIFORM_BUFFER, floatData(0, 0, 0.5, 0.5), 0, DYNAMIC_DRAW)
	g.BindBufferRange(UNIFORM_BUFFER, 2, ub, 0, 0)
	g.DrawArrays(TRIANGLE_STRIP, 0, 4, 2)
	g.fails(INVALID_OPERATION, "uniform block")
	g.UniformBlockBinding(p, int(g.UniformBlockIndex(p, "Scale")), 2)
	g.DrawArrays(TRIANGLE_STRIP, 0, 4, 2)
	assert.Equal(t, "rr.. rr.. ..gg ..gg", g.pixels(4, 4))
	g.Clear(COLOR_BUFFER_BIT)
	g.AttribDivisor(1, 2)
	g.DrawArrays(TRIANGLE_STRIP, 0, 4, 2) // (both are at the first)
	assert.Equal(t, "gg.. gg.. .... ....", g.pixels(4, 4))
	g.ok()
}

func TestFramebuffers(t *testing.T) {
	g := newTester(t, 2, 4, 4, DefaultAttributes())
	p := g.use(flat3VS, `#version 300 es
		precision highp float; precision highp int; uniform vec4 color; layout(location=0) out vec4 a; layout(location=1) out ivec4 b;
		void main() { a = color; b = ivec4(-5, 6, 7, 8); }`, "pos")
	g.color(p, 1, 0, 0, 1)
	g.array(0, 2, -1, -1, 1, -1, -1, 1, 1, 1)
	quad := func() { g.DrawArrays(TRIANGLE_STRIP, 0, 4, 1) }

	// more than one attachment, one of integers
	a, b := g.texture(TEXTURE_2D), g.texture(TEXTURE_2D)
	g.BindTexture(TEXTURE_2D, a)
	g.TexStorage(TEXTURE_2D, 1, RGBA16F, 4, 4, 1)
	g.BindTexture(TEXTURE_2D, b)
	g.TexStorage(TEXTURE_2D, 1, RGBA32I, 4, 4, 1)
	fb := g.CreateFramebuffer()
	g.BindFramebuffer(FRAMEBUFFER, fb)
	assert.Equal(t, uint32(FRAMEBUFFER_INCOMPLETE_MISSING_ATTACHMENT), g.CheckFramebufferStatus(FRAMEBUFFER))
	g.FramebufferTexture(FRAMEBUFFER, COLOR_ATTACHMENT0, TEXTURE_2D, a, 0, 0)
	g.FramebufferTexture(FRAMEBUFFER, COLOR_ATTACHMENT0+1, TEXTURE_2D, b, 0, 0)
	g.DrawBuffers([]uint32{COLOR_ATTACHMENT0, COLOR_ATTACHMENT0 + 1})
	g.ClearBuffer(0, glsl.Float, [4]uint32(floatBits(0, 9, 0, 1)))
	g.ClearBuffer(1, glsl.Int, [4]uint32{1, 2, 3, 4})
	g.ok()
	g.Enable(SCISSOR_TEST, true)
	g.Scissor(0, 0, 1, 1)
	quad()
	g.Enable(SCISSOR_TEST, false)
	px := make([]byte, 32)
	g.ReadPixels(0, 0, 2, 1, RGBA, FLOAT, px)
	assert.Equal(t, floatData(1, 0, 0, 1, 0, 9, 0, 1), px)
	g.ReadBuffer(COLOR_ATTACHMENT0 + 1)
	g.ReadPixels(0, 0, 2, 1, RGBA_INTEGER, INT, px)
	assert.Equal(t, uint32(0xFFFFFFFB), binary.LittleEndian.Uint32(px))
	assert.Equal(t, uint32(1), binary.LittleEndian.Uint32(px[16:]))
	g.ok()

	// samples, resolved to a texture and scaled to the canvas
	ms := g.CreateFramebuffer()
	g.BindFramebuffer(FRAMEBUFFER, ms)
	for i, f := range []uint32{RGBA8, DEPTH_COMPONENT24} {
		rb := g.CreateRenderbuffer()
		g.BindRenderbuffer(rb)
		g.RenderbufferStorage(4, f, 2, 2)
		g.FramebufferRenderbuffer(FRAMEBUFFER, []uint32{COLOR_ATTACHMENT0, DEPTH_ATTACHMENT}[i], rb)
	}
	g.Clear(COLOR_BUFFER_BIT | DEPTH_BUFFER_BIT)
	g.Viewport(0, 0, 1, 2)
	g.Enable(DEPTH_TEST, true)
	quad()
	g.Enable(DEPTH_TEST, false)
	one := g.CreateFramebuffer()
	g.BindFramebuffer(DRAW_FRAMEBUFFER, one)
	c, d := g.texture(TEXTURE_2D), g.texture(TEXTURE_2D)
	g.BindTexture(TEXTURE_2D, c)
	g.TexImage(TEXTURE_2D, 0, RGBA8, 2, 2, 1, RGBA, UNSIGNED_BYTE, nil)
	g.BindTexture(TEXTURE_2D, d)
	g.TexImage(TEXTURE_2D, 0, DEPTH_COMPONENT24, 2, 2, 1, DEPTH_COMPONENT, UNSIGNED_INT, nil)
	g.FramebufferTexture(DRAW_FRAMEBUFFER, COLOR_ATTACHMENT0, TEXTURE_2D, c, 0, 0)
	g.FramebufferTexture(DRAW_FRAMEBUFFER, DEPTH_ATTACHMENT, TEXTURE_2D, d, 0, 0)
	g.BlitFramebuffer([4]int{0, 0, 2, 2}, [4]int{0, 0, 2, 2}, COLOR_BUFFER_BIT|DEPTH_BUFFER_BIT, NEAREST)
	g.ok()
	g.BindFramebuffer(READ_FRAMEBUFFER, one)
	assert.Equal(t, "r. r.", g.pixels(2, 2))
	g.BindFramebuffer(DRAW_FRAMEBUFFER, nil)
	g.ClearColor(0, 0, 0, 1)
	g.Clear(COLOR_BUFFER_BIT)
	g.BlitFramebuffer([4]int{0, 0, 2, 2}, [4]int{4, 0, 0, 2}, COLOR_BUFFER_BIT, NEAREST)
	g.BindFramebuffer(READ_FRAMEBUFFER, nil)
	assert.Equal(t, "..rr ..rr kkkk kkkk", g.pixels(4, 4))
	g.ok()

	// a depth texture is sampled
	g.Viewport(0, 0, 4, 4)
	g.use("#version 300 es\nin vec2 pos; out vec2 uv; void main() { uv = pos * 0.5 + 0.5; gl_Position = vec4(pos, 0.0, 1.0); }",
		"#version 300 es\nprecision highp float; uniform sampler2D tex; in vec2 uv; out vec4 o; void main() { float d = texture(tex, uv).r; o = vec4(d < 0.75 ? 1.0 : 0.0, d < 0.25 ? 1.0 : 0.0, 0.0, 1.0); }", "pos")
	g.TexParameter(TEXTURE_2D, TEXTURE_MIN_FILTER, LINEAR)
	quad()
	assert.Equal(t, "rrkk rrkk rrkk rrkk", g.pixels(4, 4)) // (0.5, and 1 where it was cleared)
	g.ok()
}

func TestSamplersArraysAndShadow(t *testing.T) {
	g := newTester(t, 2, 2, 2, noAA)
	p := g.use(flat3VS, `#version 300 es
		precision highp float; precision highp sampler2DArray; precision highp sampler3D; precision highp sampler2DShadow; precision highp usampler2D;
		uniform sampler2DArray layers; uniform sampler3D volume; uniform sampler2DShadow shadow; uniform usampler2D ints; out vec4 o;
		void main() { o = vec4(texture(layers, vec3(0.5, 0.5, 1.0)).r, texture(volume, vec3(0.5, 0.5, 0.9)).g, texture(shadow, vec3(0.5, 0.5, 0.3)) * float(texelFetch(ints, ivec2(0), 0).r) / 300.0, 1.0); }`, "pos")
	g.array(0, 2, -1, -1, 1, -1, -1, 1, 1, 1)
	for i, n := range []string{"layers", "volume", "shadow", "ints"} {
		g.SetUniform(g.UniformLocation(p, n), glsl.Int, 1, []uint32{uint32(i)})
	}
	red, green := []byte{255, 0, 0, 255}, []byte{0, 255, 0, 255}
	g.texture(TEXTURE_2D_ARRAY)
	g.TexImage(TEXTURE_2D_ARRAY, 0, RGBA8, 1, 1, 2, RGBA, UNSIGNED_BYTE, append(append([]byte{}, green...), red...))
	g.ActiveTexture(TEXTURE0 + 1)
	g.texture(TEXTURE_3D)
	g.TexImage(TEXTURE_3D, 0, RGBA8, 1, 1, 2, RGBA, UNSIGNED_BYTE, append(append([]byte{}, red...), green...))
	g.GenerateMipmap(TEXTURE_3D)
	g.ActiveTexture(TEXTURE0 + 2)
	depth := g.texture(TEXTURE_2D)
	g.TexStorage(TEXTURE_2D, 1, DEPTH_COMPONENT32F, 1, 1, 1)
	g.TexParameter(TEXTURE_2D, TEXTURE_COMPARE_MODE, COMPARE_REF_TO_TEXTURE)
	fb := g.CreateFramebuffer()
	g.BindFramebuffer(FRAMEBUFFER, fb)
	g.FramebufferTexture(FRAMEBUFFER, DEPTH_ATTACHMENT, TEXTURE_2D, depth, 0, 0)
	g.ClearDepthStencil(true, false, 0.5, 0)
	g.BindFramebuffer(FRAMEBUFFER, nil)
	g.ActiveTexture(TEXTURE0 + 3)
	g.texture(TEXTURE_2D)
	g.TexImage(TEXTURE_2D, 0, R16UI, 1, 1, 1, RED_INTEGER, UNSIGNED_SHORT, []byte{300 & 255, 1})
	g.DrawArrays(TRIANGLE_STRIP, 0, 4, 1)
	assert.Equal(t, "ww ww", g.pixels(2, 2))
	g.ok()
}

func TestPresent(t *testing.T) {
	g := newTester(t, 1, 2, 2, Attributes{Alpha: true, Antialias: true, Depth: true})
	g.ClearColor(1, 1, 1, 0.5)
	assert.Nil(t, g.Present(false))
	g.Enable(SCISSOR_TEST, true)
	g.Scissor(0, 0, 2, 1)
	g.Clear(COLOR_BUFFER_BIT)
	img := g.Image()
	assert.Equal(t, color.RGBA{}, img.RGBAAt(0, 0))
	assert.Equal(t, color.RGBA{128, 128, 128, 128}, img.RGBAAt(0, 1)) // (premultiplied)
	assert.NotNil(t, g.Present(false))
	assert.Nil(t, g.Present(false))
	g.Scissor(0, 1, 1, 1)
	g.Clear(COLOR_BUFFER_BIT) // (what was shown is cleared)
	img = g.Image()
	assert.Equal(t, color.RGBA{}, img.RGBAAt(0, 1))
	assert.NotEqual(t, color.RGBA{}, img.RGBAAt(0, 0))
	g.w, g.h = 3, 1
	g.Resized()
	w, h := g.DrawingBufferSize()
	assert.Equal(t, [2]int{3, 1}, [2]int{w, h})
	assert.Equal(t, color.RGBA{}, g.Image().RGBAAt(0, 0))
	g.ok()
}

// TestBlockArrays tests the arrays and structs of uniform blocks, whose
// elements are at multiples of 16 bytes.
func TestBlockArrays(t *testing.T) {
	const vs = "#version 300 es\nin vec2 pos; void main() { gl_Position = vec4(pos, 0.0, 1.0); }"
	for _, c := range []struct {
		decl, expr string
		data       []float32
	}{
		{"layout(std140) uniform B { float w[2]; vec4 end; };", "vec4(w[1], end.x, 0, 1)", []float32{0, 9, 9, 9, 1, 9, 9, 9, 0}},
		{"struct L { vec3 c; float p; vec2 q; }; layout(std140) uniform B { L ls[2]; vec4 end; };", "vec4(ls[1].q.y, end.x, 0, 1)", []float32{0, 0, 0, 0, 0, 0, 9, 9, 0, 0, 0, 0, 0, 1, 9, 9, 0}},
		{"struct L { float p; }; layout(std140) uniform B { L a; float b; vec4 end; };", "vec4(b, end.x, 0, 1)", []float32{0, 9, 9, 9, 1, 9, 9, 9, 0}},
		{"struct L { float p; }; layout(std140) uniform B { L a[2]; vec4 end; } bl; float get(L l) { return l.p; }", "vec4(get(bl.a[1]), bl.end.x, 0, 1)", []float32{0, 9, 9, 9, 1, 9, 9, 9, 0}},
		{"layout(std140) uniform B { vec4 m[2]; vec2 v[2]; int i; bool on; bvec2 bs; uint n[2]; } b;", "vec4(b.m[1].y * b.v[1].x * float(b.i - 1065353215), b.on || !b.bs.y ? 1.0 : 0.0, 0, 1) * (b.n[1] == 1065353216u ? 1.0 : 0.0)",
			[]float32{0, 0, 9, 9, 0, 1, 9, 9, 0, 0, 9, 9, 1, 0, 9, 9, 1, 0, 0, 1, 0, 9, 9, 9, 1}},
		{"layout(std140) uniform B { mat2 m; float after; };", "vec4(m[1].y, after, 0, 1)", []float32{0, 0, 9, 9, 0, 1, 9, 9, 0}},
		{"layout(std140) uniform B { mat3 m; float after; };", "vec4(m[2][1], 1.0 - after, 0, 1)", []float32{0, 0, 0, 0, 0, 0, 0, 0, 0, 1, 0, 0, 1}},
	} {
		t.Run(c.decl, func(t *testing.T) {
			g := newTester(t, 2, 2, 2, noAA)
			p := g.use(vs, "#version 300 es\nprecision highp float;\n"+c.decl+"\nout vec4 o; void main() { o = "+c.expr+"; }", "pos")
			g.array(0, 2, -1, -1, 3, -1, -1, 3)
			ub := g.CreateBuffer()
			g.BindBuffer(UNIFORM_BUFFER, ub)
			g.BufferData(UNIFORM_BUFFER, floatData(append(c.data, make([]float32, 12)...)...), 0, DYNAMIC_DRAW)
			g.BindBufferRange(UNIFORM_BUFFER, 0, ub, 0, 0)
			g.UniformBlockBinding(p, int(g.UniformBlockIndex(p, "B")), 0)
			g.DrawArrays(TRIANGLES, 0, 3, 1)
			g.ok()
			assert.Equal(t, "rr rr", g.pixels(2, 2))
		})
	}
}
