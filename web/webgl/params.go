// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

//go:build !js

package webgl

import "math"

// Parameter returns the value of a parameter of the context: a number,
// bool, string, slice of those, or an object, which can be nil.
func (c *Context) Parameter(p uint32) any {
	s, px, l := &c.state, &c.pixels, &c.limits
	two := c.opts.Version == 2
	object := func(o any, isNil bool) any {
		if isNil {
			return nil
		}
		return o
	}
	buffer := func(target uint32) any {
		b := c.BoundBuffer(target)
		return object(b, b == nil)
	}
	texture := func(target uint32) any {
		t := c.BoundTexture(target)
		return object(t, t == nil)
	}
	switch p {
	case VENDOR:
		return "Cogent Core"
	case RENDERER:
		return "Cogent Core WebGL on WebGPU"
	case VERSION:
		if two {
			return "WebGL 2.0 (OpenGL ES 3.0)"
		}
		return "WebGL 1.0 (OpenGL ES 2.0)"
	case SHADING_LANGUAGE_VERSION:
		if two {
			return "WebGL GLSL ES 3.00 (OpenGL ES GLSL ES 3.0)"
		}
		return "WebGL GLSL ES 1.0 (OpenGL ES GLSL ES 1.0)"
	case UNMASKED_VENDOR_WEBGL:
		return c.opts.Vendor
	case UNMASKED_RENDERER_WEBGL:
		return c.opts.Renderer

	case ACTIVE_TEXTURE:
		return uint32(TEXTURE0 + c.activeUnit)
	case ALIASED_LINE_WIDTH_RANGE:
		return []float32{1, 1}
	case ALIASED_POINT_SIZE_RANGE:
		return []float32{1, 1024}
	case ARRAY_BUFFER_BINDING:
		return buffer(ARRAY_BUFFER)
	case ELEMENT_ARRAY_BUFFER_BINDING:
		return buffer(ELEMENT_ARRAY_BUFFER)
	case BLEND, CULL_FACE, DEPTH_TEST, DITHER, POLYGON_OFFSET_FILL, SAMPLE_ALPHA_TO_COVERAGE, SAMPLE_COVERAGE, SCISSOR_TEST, STENCIL_TEST, RASTERIZER_DISCARD:
		return c.IsEnabled(p)
	case BLEND_COLOR:
		return c.blendColor[:]
	case BLEND_DST_ALPHA:
		return s.dstA
	case BLEND_DST_RGB:
		return s.dstRGB
	case BLEND_SRC_ALPHA:
		return s.srcA
	case BLEND_SRC_RGB:
		return s.srcRGB
	case BLEND_EQUATION_RGB:
		return s.eqRGB
	case BLEND_EQUATION_ALPHA:
		return s.eqA
	case COLOR_CLEAR_VALUE:
		return c.clearColor[:]
	case COLOR_WRITEMASK:
		return []bool{s.colorMask&1 != 0, s.colorMask&2 != 0, s.colorMask&4 != 0, s.colorMask&8 != 0}
	case COMPRESSED_TEXTURE_FORMATS:
		fs := []uint32{}
		for _, e := range c.Compressions() {
			for _, f := range e.Formats {
				fs = append(fs, f.Value)
			}
		}
		return fs
	case CULL_FACE_MODE:
		return s.cullFace
	case FRONT_FACE:
		return s.frontFace
	case CURRENT_PROGRAM:
		return object(c.program, c.program == nil)
	case DEPTH_CLEAR_VALUE:
		return c.clearDepth
	case DEPTH_FUNC:
		return s.depthFunc
	case DEPTH_RANGE:
		return c.depthRange[:]
	case DEPTH_WRITEMASK:
		return s.depthMask
	case FRAMEBUFFER_BINDING:
		return object(c.drawFB, c.drawFB == nil)
	case RENDERBUFFER_BINDING:
		return object(c.renderbuffer, c.renderbuffer == nil)
	case GENERATE_MIPMAP_HINT:
		return c.hint
	case LINE_WIDTH:
		return c.lineWidth
	case POLYGON_OFFSET_FACTOR:
		return s.offsetFactor
	case POLYGON_OFFSET_UNITS:
		return s.offsetUnits
	case SAMPLE_COVERAGE_INVERT:
		return c.coverageInvert
	case SAMPLE_COVERAGE_VALUE:
		return c.coverage
	case SCISSOR_BOX:
		return ints(c.scissor)
	case VIEWPORT:
		return ints(c.viewport)
	case STENCIL_CLEAR_VALUE:
		return c.clearStencil
	case STENCIL_FAIL:
		return s.front.fail
	case STENCIL_FUNC:
		return s.front.fn
	case STENCIL_PASS_DEPTH_FAIL:
		return s.front.depthFail
	case STENCIL_PASS_DEPTH_PASS:
		return s.front.pass
	case STENCIL_REF:
		return s.front.ref
	case STENCIL_VALUE_MASK:
		return s.front.readMask
	case STENCIL_WRITEMASK:
		return s.front.writeMask
	case STENCIL_BACK_FAIL:
		return s.back.fail
	case STENCIL_BACK_FUNC:
		return s.back.fn
	case STENCIL_BACK_PASS_DEPTH_FAIL:
		return s.back.depthFail
	case STENCIL_BACK_PASS_DEPTH_PASS:
		return s.back.pass
	case STENCIL_BACK_REF:
		return s.back.ref
	case STENCIL_BACK_VALUE_MASK:
		return s.back.readMask
	case STENCIL_BACK_WRITEMASK:
		return s.back.writeMask
	case TEXTURE_BINDING_2D:
		return texture(TEXTURE_2D)
	case TEXTURE_BINDING_CUBE_MAP:
		return texture(TEXTURE_CUBE_MAP)
	case PACK_ALIGNMENT:
		return px.packAlignment
	case UNPACK_ALIGNMENT:
		return px.alignment
	case UNPACK_COLORSPACE_CONVERSION_WEBGL:
		return px.colorspace
	case UNPACK_FLIP_Y_WEBGL:
		return px.flipY
	case UNPACK_PREMULTIPLY_ALPHA_WEBGL:
		return px.premultiply
	case VERTEX_ARRAY_BINDING:
		return object(c.vao, c.vao == c.defaultVAO)

	case RED_BITS, GREEN_BITS, BLUE_BITS, ALPHA_BITS, DEPTH_BITS, STENCIL_BITS, SAMPLES, SAMPLE_BUFFERS:
		t, _ := c.targetOf(c.drawFB)
		if t == nil {
			return 0
		}
		switch {
		case p == SAMPLES || p == SAMPLE_BUFFERS:
			if t.samples == 1 {
				return 0
			}
			if p == SAMPLE_BUFFERS {
				return 1
			}
			return t.samples
		case p == DEPTH_BITS || p == STENCIL_BITS:
			if t.depth == nil {
				return 0
			}
			return t.depth.f.bitsOf(int(p-DEPTH_BITS) + 4)
		case t.colors[0].tex == nil:
			return 0
		}
		return t.colors[0].tex.f.bitsOf(int(p - RED_BITS))
	case SUBPIXEL_BITS:
		return 4
	case IMPLEMENTATION_COLOR_READ_FORMAT, IMPLEMENTATION_COLOR_READ_TYPE:
		format, typ := uint32(RGBA), uint32(UNSIGNED_BYTE)
		if t, _ := c.targetOf(c.readFB); t != nil && t.colors[0].tex != nil {
			switch f := t.colors[0].tex.f; {
			case f.comp == float16s || f.comp == float32s:
				typ = FLOAT
			case scalarOf(f) != 0:
				format, typ = RGBA_INTEGER, INT
				if f.comp == uint8s || f.comp == uint16s || f.comp == uint32s {
					typ = UNSIGNED_INT
				}
			}
		}
		if p == IMPLEMENTATION_COLOR_READ_TYPE {
			return typ
		}
		return format

	case MAX_TEXTURE_SIZE, MAX_CUBE_MAP_TEXTURE_SIZE, MAX_RENDERBUFFER_SIZE:
		return l.MaxTextureDimension2D
	case MAX_VIEWPORT_DIMS:
		return []int32{int32(l.MaxTextureDimension2D), int32(l.MaxTextureDimension2D)}
	case MAX_COMBINED_TEXTURE_IMAGE_UNITS:
		return maxUnits
	case MAX_TEXTURE_IMAGE_UNITS, MAX_VERTEX_TEXTURE_IMAGE_UNITS:
		return maxStageUnits
	case MAX_VERTEX_ATTRIBS:
		return maxAttribs
	case MAX_VERTEX_UNIFORM_VECTORS, MAX_FRAGMENT_UNIFORM_VECTORS:
		return maxUniformVectors
	case MAX_VARYING_VECTORS:
		return maxVaryings
	case MAX_TEXTURE_MAX_ANISOTROPY_EXT:
		return maxAnisotropy
	case MAX_DRAW_BUFFERS, MAX_COLOR_ATTACHMENTS:
		return maxAttachments
	}
	if p >= DRAW_BUFFER0 && p < DRAW_BUFFER0+maxAttachments {
		i := p - DRAW_BUFFER0
		switch {
		case c.drawFB != nil && c.drawFB.draw[i]:
			return COLOR_ATTACHMENT0 + i
		case c.drawFB == nil && i == 0:
			return uint32(BACK)
		}
		return uint32(NONE)
	}
	if !two {
		c.fail(INVALID_ENUM, "getParameter: 0x%X", p)
		return nil
	}
	switch p {
	case COPY_READ_BUFFER_BINDING:
		return buffer(COPY_READ_BUFFER)
	case COPY_WRITE_BUFFER_BINDING:
		return buffer(COPY_WRITE_BUFFER)
	case PIXEL_PACK_BUFFER_BINDING:
		return buffer(PIXEL_PACK_BUFFER)
	case PIXEL_UNPACK_BUFFER_BINDING:
		return buffer(PIXEL_UNPACK_BUFFER)
	case UNIFORM_BUFFER_BINDING:
		return buffer(UNIFORM_BUFFER)
	case TRANSFORM_FEEDBACK_BUFFER_BINDING:
		return buffer(TRANSFORM_FEEDBACK_BUFFER)
	case TRANSFORM_FEEDBACK_BINDING:
		return nil
	case TRANSFORM_FEEDBACK_ACTIVE, TRANSFORM_FEEDBACK_PAUSED:
		return false
	case TEXTURE_BINDING_2D_ARRAY:
		return texture(TEXTURE_2D_ARRAY)
	case TEXTURE_BINDING_3D:
		return texture(TEXTURE_3D)
	case SAMPLER_BINDING:
		sm := c.units[c.activeUnit].sampler
		return object(sm, sm == nil)
	case READ_FRAMEBUFFER_BINDING:
		return object(c.readFB, c.readFB == nil)
	case READ_BUFFER:
		switch {
		case c.readFB == nil:
			return uint32(BACK)
		case c.readFB.read < 0:
			return uint32(NONE)
		}
		return uint32(COLOR_ATTACHMENT0 + c.readFB.read)
	case FRAGMENT_SHADER_DERIVATIVE_HINT:
		return c.derivativeHint
	case PACK_ROW_LENGTH:
		return px.packRowLength
	case PACK_SKIP_PIXELS:
		return px.packSkipPixels
	case PACK_SKIP_ROWS:
		return px.packSkipRows
	case UNPACK_ROW_LENGTH:
		return px.rowLength
	case UNPACK_IMAGE_HEIGHT:
		return px.imageHeight
	case UNPACK_SKIP_PIXELS:
		return px.skipPixels
	case UNPACK_SKIP_ROWS:
		return px.skipRows
	case UNPACK_SKIP_IMAGES:
		return px.skipImages
	case MAX_3D_TEXTURE_SIZE:
		return l.MaxTextureDimension3D
	case MAX_ARRAY_TEXTURE_LAYERS:
		return l.MaxTextureArrayLayers
	case MAX_CLIENT_WAIT_TIMEOUT_WEBGL, MAX_SERVER_WAIT_TIMEOUT:
		return 0
	case MAX_COMBINED_UNIFORM_BLOCKS, MAX_UNIFORM_BUFFER_BINDINGS:
		return maxUniformBufs
	case MAX_VERTEX_UNIFORM_BLOCKS, MAX_FRAGMENT_UNIFORM_BLOCKS:
		return min(l.MaxUniformBuffersPerShaderStage, 12)
	case MAX_VERTEX_UNIFORM_COMPONENTS, MAX_FRAGMENT_UNIFORM_COMPONENTS:
		return 4 * maxUniformVectors
	case MAX_COMBINED_VERTEX_UNIFORM_COMPONENTS, MAX_COMBINED_FRAGMENT_UNIFORM_COMPONENTS:
		return 4*maxUniformVectors + 12*maxBlockSize/4
	case MAX_UNIFORM_BLOCK_SIZE:
		return min(l.MaxUniformBufferBindingSize, maxBlockSize)
	case UNIFORM_BUFFER_OFFSET_ALIGNMENT:
		return l.MinUniformBufferOffsetAlignment
	case MAX_ELEMENT_INDEX:
		return uint32(math.MaxUint32)
	case MAX_ELEMENTS_INDICES, MAX_ELEMENTS_VERTICES:
		return 1 << 24
	case MAX_VERTEX_OUTPUT_COMPONENTS, MAX_VARYING_COMPONENTS, MAX_FRAGMENT_INPUT_COMPONENTS:
		return 4 * maxVaryings
	case MIN_PROGRAM_TEXEL_OFFSET:
		return -8
	case MAX_PROGRAM_TEXEL_OFFSET:
		return 7
	case MAX_SAMPLES:
		return 4
	case MAX_TEXTURE_LOD_BIAS:
		return 2
	case MAX_TRANSFORM_FEEDBACK_INTERLEAVED_COMPONENTS:
		return 64
	case MAX_TRANSFORM_FEEDBACK_SEPARATE_ATTRIBS, MAX_TRANSFORM_FEEDBACK_SEPARATE_COMPONENTS:
		return 4
	}
	c.fail(INVALID_ENUM, "getParameter: 0x%X", p)
	return nil
}

const (
	maxUniformVectors = 1024
	maxVaryings       = 15
	maxBlockSize      = 65536
)

func ints(v [4]int) []int32 {
	return []int32{int32(v[0]), int32(v[1]), int32(v[2]), int32(v[3])}
}

// IndexedParameter returns the value of a parameter of an indexed target.
func (c *Context) IndexedParameter(p uint32, i int) any {
	if i < 0 || i >= maxUniformBufs {
		c.fail(INVALID_VALUE, "getIndexedParameter: %d", i)
		return nil
	}
	switch r := &c.uniformBufs[i]; p {
	case UNIFORM_BUFFER_BINDING:
		if r.buf == nil {
			return nil
		}
		return r.buf
	case UNIFORM_BUFFER_START:
		return r.offset
	case UNIFORM_BUFFER_SIZE:
		return r.size
	case TRANSFORM_FEEDBACK_BUFFER_BINDING:
		return nil
	case TRANSFORM_FEEDBACK_BUFFER_START, TRANSFORM_FEEDBACK_BUFFER_SIZE:
		return 0
	}
	c.fail(INVALID_ENUM, "getIndexedParameter: 0x%X", p)
	return nil
}

// FormatSamples returns the numbers of samples of renderbuffers of the
// format.
func (c *Context) FormatSamples(internal uint32) []int32 {
	f := c.format(internal, 0)
	if f == nil || !f.render {
		c.fail(INVALID_ENUM, "getInternalformatParameter: 0x%X", internal)
		return nil
	}
	if f.comp.integer() {
		return []int32{}
	}
	return []int32{4}
}

// Has returns whether the context has what extensions depend on: filters
// of float textures, and blending with them.
func (c *Context) Has() (filterFloat, blendFloat bool) { return c.filterFloat, c.blendFloat }

// Release drops the images of the canvas, when the context is lost.
func (c *Context) Release() {
	c.Flush()
	for _, t := range []*Texture{c.def.color, c.def.display, c.def.depth} {
		if t != nil && t.gpu != nil {
			c.drop(t)
		}
	}
	c.def = defaultFramebuffer{resized: true, fresh: true}
	c.gen++
	c.Flush()
}
