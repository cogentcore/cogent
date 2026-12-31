// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

//go:build !js

package webgl

import (
	"encoding/binary"
	"math"

	"github.com/oliverbestmann/webgpu/wgpu"
)

// component is the type of the components of the pixels of a texture.
type component int

const (
	unorm8 component = iota
	snorm8
	uint8s
	int8s
	uint16s
	int16s
	uint32s
	int32s
	float16s
	float32s
	packed1010102
	packed1010102ui
)

func (k component) bytes() int {
	switch k {
	case unorm8, snorm8, uint8s, int8s:
		return 1
	case uint16s, int16s, float16s:
		return 2
	}
	return 4
}

// integer returns whether the values are integers.
func (k component) integer() bool {
	return (k >= uint8s && k <= int32s) || k == packed1010102ui
}

// textureFormat is a format of textures.
type textureFormat struct {
	gpu    wgpu.TextureFormat
	comp   component
	comps  int
	bytes  int // of a pixel, or a block
	block  [2]int
	sample wgpu.TextureSampleType

	// noAlpha is whether WebGL has no alpha for it, though it has here,
	// which is always 1.
	noAlpha                    bool
	render, filter, blend      bool
	depth, stencil, compressed bool
}

func colorFormat(gpu wgpu.TextureFormat, comp component, comps int) *textureFormat {
	f := &textureFormat{gpu: gpu, comp: comp, comps: comps, bytes: comp.bytes() * comps, block: [2]int{1, 1}, sample: wgpu.TextureSampleTypeFloat, render: true, filter: true, blend: true}
	switch comp {
	case packed1010102, packed1010102ui:
		f.bytes = 4
	case snorm8:
		f.render = false
	}
	if comp.integer() {
		f.filter, f.blend = false, false
		f.sample = wgpu.TextureSampleTypeUint
		if comp == int8s || comp == int16s || comp == int32s {
			f.sample = wgpu.TextureSampleTypeSint
		}
	}
	return f
}

func without(f *textureFormat) *textureFormat {
	f.noAlpha = true
	return f
}

func depthFormat(gpu wgpu.TextureFormat, depth, stencil bool, bytes int) *textureFormat {
	return &textureFormat{gpu: gpu, bytes: bytes, block: [2]int{1, 1}, sample: wgpu.TextureSampleTypeDepth, render: true, depth: depth, stencil: stencil}
}

func compressedFormat(gpu wgpu.TextureFormat, w, h, bytes int) *textureFormat {
	return &textureFormat{gpu: gpu, bytes: bytes, block: [2]int{w, h}, sample: wgpu.TextureSampleTypeFloat, filter: true, compressed: true}
}

// sizedFormats has the formats by their internal format.
var sizedFormats = map[uint32]*textureFormat{
	R8: colorFormat(wgpu.TextureFormatR8Unorm, unorm8, 1), RG8: colorFormat(wgpu.TextureFormatRG8Unorm, unorm8, 2),
	RGB8: without(colorFormat(wgpu.TextureFormatRGBA8Unorm, unorm8, 4)), RGBA8: colorFormat(wgpu.TextureFormatRGBA8Unorm, unorm8, 4),
	RGB565: without(colorFormat(wgpu.TextureFormatRGBA8Unorm, unorm8, 4)), RGBA4: colorFormat(wgpu.TextureFormatRGBA8Unorm, unorm8, 4), RGB5_A1: colorFormat(wgpu.TextureFormatRGBA8Unorm, unorm8, 4),
	SRGB8: without(colorFormat(wgpu.TextureFormatRGBA8UnormSrgb, unorm8, 4)), SRGB8_ALPHA8: colorFormat(wgpu.TextureFormatRGBA8UnormSrgb, unorm8, 4),
	R8_SNORM: colorFormat(wgpu.TextureFormatR8Snorm, snorm8, 1), RG8_SNORM: colorFormat(wgpu.TextureFormatRG8Snorm, snorm8, 2),
	RGB8_SNORM: without(colorFormat(wgpu.TextureFormatRGBA8Snorm, snorm8, 4)), RGBA8_SNORM: colorFormat(wgpu.TextureFormatRGBA8Snorm, snorm8, 4),
	RGB10_A2: colorFormat(wgpu.TextureFormatRGB10A2Unorm, packed1010102, 4), RGB10_A2UI: colorFormat(wgpu.TextureFormatRGB10A2Uint, packed1010102ui, 4),
	R11F_G11F_B10F: without(colorFormat(wgpu.TextureFormatRGBA16Float, float16s, 4)), RGB9_E5: without(colorFormat(wgpu.TextureFormatRGBA16Float, float16s, 4)),
	R16F: colorFormat(wgpu.TextureFormatR16Float, float16s, 1), RG16F: colorFormat(wgpu.TextureFormatRG16Float, float16s, 2),
	RGB16F: without(colorFormat(wgpu.TextureFormatRGBA16Float, float16s, 4)), RGBA16F: colorFormat(wgpu.TextureFormatRGBA16Float, float16s, 4),
	R32F: colorFormat(wgpu.TextureFormatR32Float, float32s, 1), RG32F: colorFormat(wgpu.TextureFormatRG32Float, float32s, 2),
	RGB32F: without(colorFormat(wgpu.TextureFormatRGBA32Float, float32s, 4)), RGBA32F: colorFormat(wgpu.TextureFormatRGBA32Float, float32s, 4),
	R8UI: colorFormat(wgpu.TextureFormatR8Uint, uint8s, 1), RG8UI: colorFormat(wgpu.TextureFormatRG8Uint, uint8s, 2),
	RGB8UI: without(colorFormat(wgpu.TextureFormatRGBA8Uint, uint8s, 4)), RGBA8UI: colorFormat(wgpu.TextureFormatRGBA8Uint, uint8s, 4),
	R8I: colorFormat(wgpu.TextureFormatR8Sint, int8s, 1), RG8I: colorFormat(wgpu.TextureFormatRG8Sint, int8s, 2),
	RGB8I: without(colorFormat(wgpu.TextureFormatRGBA8Sint, int8s, 4)), RGBA8I: colorFormat(wgpu.TextureFormatRGBA8Sint, int8s, 4),
	R16UI: colorFormat(wgpu.TextureFormatR16Uint, uint16s, 1), RG16UI: colorFormat(wgpu.TextureFormatRG16Uint, uint16s, 2),
	RGB16UI: without(colorFormat(wgpu.TextureFormatRGBA16Uint, uint16s, 4)), RGBA16UI: colorFormat(wgpu.TextureFormatRGBA16Uint, uint16s, 4),
	R16I: colorFormat(wgpu.TextureFormatR16Sint, int16s, 1), RG16I: colorFormat(wgpu.TextureFormatRG16Sint, int16s, 2),
	RGB16I: without(colorFormat(wgpu.TextureFormatRGBA16Sint, int16s, 4)), RGBA16I: colorFormat(wgpu.TextureFormatRGBA16Sint, int16s, 4),
	R32UI: colorFormat(wgpu.TextureFormatR32Uint, uint32s, 1), RG32UI: colorFormat(wgpu.TextureFormatRG32Uint, uint32s, 2),
	RGB32UI: without(colorFormat(wgpu.TextureFormatRGBA32Uint, uint32s, 4)), RGBA32UI: colorFormat(wgpu.TextureFormatRGBA32Uint, uint32s, 4),
	R32I: colorFormat(wgpu.TextureFormatR32Sint, int32s, 1), RG32I: colorFormat(wgpu.TextureFormatRG32Sint, int32s, 2),
	RGB32I: without(colorFormat(wgpu.TextureFormatRGBA32Sint, int32s, 4)), RGBA32I: colorFormat(wgpu.TextureFormatRGBA32Sint, int32s, 4),

	DEPTH_COMPONENT16: depthFormat(wgpu.TextureFormatDepth16Unorm, true, false, 2), DEPTH_COMPONENT24: depthFormat(wgpu.TextureFormatDepth24Plus, true, false, 4),
	DEPTH_COMPONENT32F: depthFormat(wgpu.TextureFormatDepth32Float, true, false, 4), DEPTH24_STENCIL8: depthFormat(wgpu.TextureFormatDepth24PlusStencil8, true, true, 4),
	DEPTH32F_STENCIL8: depthFormat(wgpu.TextureFormatDepth32FloatStencil8, true, true, 8), STENCIL_INDEX8: depthFormat(wgpu.TextureFormatStencil8, false, true, 1),
}

// Extension is an extension with formats of compressed textures.
type Extension struct {
	Name    string
	Formats []CompressedFormat
	feature wgpu.FeatureName
}

// CompressedFormat is a format of compressed textures.
type CompressedFormat struct {
	Name  string
	Value uint32
	f     *textureFormat
}

func block4(name string, v uint32, gpu wgpu.TextureFormat, bytes int) CompressedFormat {
	return CompressedFormat{name, v, compressedFormat(gpu, 4, 4, bytes)}
}

// compressions has the extensions of compressed textures.
var compressions = []Extension{
	{Name: "WEBGL_compressed_texture_s3tc", feature: wgpu.FeatureNameTextureCompressionBC, Formats: []CompressedFormat{
		block4("COMPRESSED_RGB_S3TC_DXT1_EXT", 0x83F0, wgpu.TextureFormatBC1RGBAUnorm, 8), block4("COMPRESSED_RGBA_S3TC_DXT1_EXT", 0x83F1, wgpu.TextureFormatBC1RGBAUnorm, 8),
		block4("COMPRESSED_RGBA_S3TC_DXT3_EXT", 0x83F2, wgpu.TextureFormatBC2RGBAUnorm, 16), block4("COMPRESSED_RGBA_S3TC_DXT5_EXT", 0x83F3, wgpu.TextureFormatBC3RGBAUnorm, 16)}},
	{Name: "WEBGL_compressed_texture_s3tc_srgb", feature: wgpu.FeatureNameTextureCompressionBC, Formats: []CompressedFormat{
		block4("COMPRESSED_SRGB_S3TC_DXT1_EXT", 0x8C4C, wgpu.TextureFormatBC1RGBAUnormSrgb, 8), block4("COMPRESSED_SRGB_ALPHA_S3TC_DXT1_EXT", 0x8C4D, wgpu.TextureFormatBC1RGBAUnormSrgb, 8),
		block4("COMPRESSED_SRGB_ALPHA_S3TC_DXT3_EXT", 0x8C4E, wgpu.TextureFormatBC2RGBAUnormSrgb, 16), block4("COMPRESSED_SRGB_ALPHA_S3TC_DXT5_EXT", 0x8C4F, wgpu.TextureFormatBC3RGBAUnormSrgb, 16)}},
	{Name: "EXT_texture_compression_rgtc", feature: wgpu.FeatureNameTextureCompressionBC, Formats: []CompressedFormat{
		block4("COMPRESSED_RED_RGTC1_EXT", 0x8DBB, wgpu.TextureFormatBC4RUnorm, 8), block4("COMPRESSED_SIGNED_RED_RGTC1_EXT", 0x8DBC, wgpu.TextureFormatBC4RSnorm, 8),
		block4("COMPRESSED_RED_GREEN_RGTC2_EXT", 0x8DBD, wgpu.TextureFormatBC5RGUnorm, 16), block4("COMPRESSED_SIGNED_RED_GREEN_RGTC2_EXT", 0x8DBE, wgpu.TextureFormatBC5RGSnorm, 16)}},
	{Name: "EXT_texture_compression_bptc", feature: wgpu.FeatureNameTextureCompressionBC, Formats: []CompressedFormat{
		block4("COMPRESSED_RGBA_BPTC_UNORM_EXT", 0x8E8C, wgpu.TextureFormatBC7RGBAUnorm, 16), block4("COMPRESSED_SRGB_ALPHA_BPTC_UNORM_EXT", 0x8E8D, wgpu.TextureFormatBC7RGBAUnormSrgb, 16),
		block4("COMPRESSED_RGB_BPTC_SIGNED_FLOAT_EXT", 0x8E8E, wgpu.TextureFormatBC6HRGBFloat, 16), block4("COMPRESSED_RGB_BPTC_UNSIGNED_FLOAT_EXT", 0x8E8F, wgpu.TextureFormatBC6HRGBUfloat, 16)}},
	{Name: "WEBGL_compressed_texture_etc", feature: wgpu.FeatureNameTextureCompressionETC2, Formats: []CompressedFormat{
		block4("COMPRESSED_R11_EAC", 0x9270, wgpu.TextureFormatEACR11Unorm, 8), block4("COMPRESSED_SIGNED_R11_EAC", 0x9271, wgpu.TextureFormatEACR11Snorm, 8),
		block4("COMPRESSED_RG11_EAC", 0x9272, wgpu.TextureFormatEACRG11Unorm, 16), block4("COMPRESSED_SIGNED_RG11_EAC", 0x9273, wgpu.TextureFormatEACRG11Snorm, 16),
		block4("COMPRESSED_RGB8_ETC2", 0x9274, wgpu.TextureFormatETC2RGB8Unorm, 8), block4("COMPRESSED_SRGB8_ETC2", 0x9275, wgpu.TextureFormatETC2RGB8UnormSrgb, 8),
		block4("COMPRESSED_RGB8_PUNCHTHROUGH_ALPHA1_ETC2", 0x9276, wgpu.TextureFormatETC2RGB8A1Unorm, 8), block4("COMPRESSED_SRGB8_PUNCHTHROUGH_ALPHA1_ETC2", 0x9277, wgpu.TextureFormatETC2RGB8A1UnormSrgb, 8),
		block4("COMPRESSED_RGBA8_ETC2_EAC", 0x9278, wgpu.TextureFormatETC2RGBA8Unorm, 16), block4("COMPRESSED_SRGB8_ALPHA8_ETC2_EAC", 0x9279, wgpu.TextureFormatETC2RGBA8UnormSrgb, 16)}},
	{Name: "WEBGL_compressed_texture_astc", feature: wgpu.FeatureNameTextureCompressionASTC, Formats: astcFormats()},
}

func astcFormats() (fs []CompressedFormat) {
	add := func(size string, w, h int, i uint32, linear, srgb wgpu.TextureFormat) {
		fs = append(fs, CompressedFormat{"COMPRESSED_RGBA_ASTC_" + size + "_KHR", 0x93B0 + i, compressedFormat(linear, w, h, 16)},
			CompressedFormat{"COMPRESSED_SRGB8_ALPHA8_ASTC_" + size + "_KHR", 0x93D0 + i, compressedFormat(srgb, w, h, 16)})
	}
	add("4x4", 4, 4, 0, wgpu.TextureFormatASTC4x4Unorm, wgpu.TextureFormatASTC4x4UnormSrgb)
	add("5x4", 5, 4, 1, wgpu.TextureFormatASTC5x4Unorm, wgpu.TextureFormatASTC5x4UnormSrgb)
	add("5x5", 5, 5, 2, wgpu.TextureFormatASTC5x5Unorm, wgpu.TextureFormatASTC5x5UnormSrgb)
	add("6x5", 6, 5, 3, wgpu.TextureFormatASTC6x5Unorm, wgpu.TextureFormatASTC6x5UnormSrgb)
	add("6x6", 6, 6, 4, wgpu.TextureFormatASTC6x6Unorm, wgpu.TextureFormatASTC6x6UnormSrgb)
	add("8x5", 8, 5, 5, wgpu.TextureFormatASTC8x5Unorm, wgpu.TextureFormatASTC8x5UnormSrgb)
	add("8x6", 8, 6, 6, wgpu.TextureFormatASTC8x6Unorm, wgpu.TextureFormatASTC8x6UnormSrgb)
	add("8x8", 8, 8, 7, wgpu.TextureFormatASTC8x8Unorm, wgpu.TextureFormatASTC8x8UnormSrgb)
	add("10x5", 10, 5, 8, wgpu.TextureFormatASTC10x5Unorm, wgpu.TextureFormatASTC10x5UnormSrgb)
	add("10x6", 10, 6, 9, wgpu.TextureFormatASTC10x6Unorm, wgpu.TextureFormatASTC10x6UnormSrgb)
	add("10x8", 10, 8, 10, wgpu.TextureFormatASTC10x8Unorm, wgpu.TextureFormatASTC10x8UnormSrgb)
	add("10x10", 10, 10, 11, wgpu.TextureFormatASTC10x10Unorm, wgpu.TextureFormatASTC10x10UnormSrgb)
	add("12x10", 12, 10, 12, wgpu.TextureFormatASTC12x10Unorm, wgpu.TextureFormatASTC12x10UnormSrgb)
	add("12x12", 12, 12, 13, wgpu.TextureFormatASTC12x12Unorm, wgpu.TextureFormatASTC12x12UnormSrgb)
	return
}

// Compressions returns the extensions of compressed textures that the
// context has.
func (c *Context) Compressions() []Extension {
	var es []Extension
	for _, e := range compressions {
		if c.features[e.feature] {
			es = append(es, e)
		}
	}
	return es
}

// format returns the format of textures with the given internal format,
// and for those with no size, the given type.
func (c *Context) format(internal, typ uint32) *textureFormat {
	if typ == HALF_FLOAT_OES {
		typ = HALF_FLOAT
	}
	pick := func(b, h, f uint32) uint32 {
		switch typ {
		case HALF_FLOAT:
			return h
		case FLOAT:
			return f
		}
		return b
	}
	switch internal {
	case RGBA:
		internal = pick(RGBA8, RGBA16F, RGBA32F)
	case RGB:
		internal = pick(RGB8, RGB16F, RGB32F)
	case LUMINANCE:
		internal = pick(RGB8, RGB16F, RGB32F)
	case LUMINANCE_ALPHA, ALPHA:
		internal = pick(RGBA8, RGBA16F, RGBA32F)
	case RED:
		internal = pick(R8, R16F, R32F)
	case RG:
		internal = pick(RG8, RG16F, RG32F)
	case DEPTH_COMPONENT:
		switch typ {
		case UNSIGNED_SHORT:
			internal = DEPTH_COMPONENT16
		case FLOAT:
			internal = DEPTH_COMPONENT32F
		default:
			internal = DEPTH_COMPONENT24
		}
	case DEPTH_STENCIL:
		internal = DEPTH24_STENCIL8
	case 0x8C40: // SRGB_EXT
		internal = SRGB8
	case 0x8C42: // SRGB_ALPHA_EXT
		internal = SRGB8_ALPHA8
	}
	if f := sizedFormats[internal]; f != nil {
		if internal == DEPTH32F_STENCIL8 && !c.features[wgpu.FeatureNameDepth32FloatStencil8] {
			return sizedFormats[DEPTH24_STENCIL8]
		}
		if f.comp == float32s {
			// (one for each, as they are compared)
			g := c.floats[internal]
			if g == nil {
				v := *f
				v.filter, v.blend = c.filterFloat, c.blendFloat
				g = &v
				c.floats[internal] = g
			}
			return g
		}
		return f
	}
	for _, e := range compressions {
		if c.features[e.feature] {
			for _, f := range e.Formats {
				if f.Value == internal {
					return f.f
				}
			}
		}
	}
	return nil
}

// channels returns the number of values that pixels of the given format
// have in memory, or 0 if it is not valid.
func channels(format uint32) int {
	switch format {
	case RED, RED_INTEGER, LUMINANCE, ALPHA, DEPTH_COMPONENT:
		return 1
	case RG, RG_INTEGER, LUMINANCE_ALPHA:
		return 2
	case RGB, RGB_INTEGER, 0x8C40:
		return 3
	case RGBA, RGBA_INTEGER, 0x8C42:
		return 4
	case DEPTH_STENCIL:
		return 1
	}
	return 0
}

// pixelBytes returns the size of a pixel in memory of the given format and
// type, or 0 if it is not valid.
func pixelBytes(format, typ uint32) int {
	switch typ {
	case UNSIGNED_SHORT_5_6_5, UNSIGNED_SHORT_4_4_4_4, UNSIGNED_SHORT_5_5_5_1:
		return 2
	case UNSIGNED_INT_2_10_10_10_REV, UNSIGNED_INT_10F_11F_11F_REV, UNSIGNED_INT_5_9_9_9_REV, UNSIGNED_INT_24_8:
		return 4
	case FLOAT_32_UNSIGNED_INT_24_8_REV:
		return 8
	}
	return channels(format) * typeSize(typ)
}

// reader returns the function that reads a value of the given type, and its
// size.
func reader(typ uint32, normalized bool) (read func(b []byte) float64, size int) {
	div := func(f func(b []byte) float64, by float64) func(b []byte) float64 {
		if !normalized {
			return f
		}
		return func(b []byte) float64 { return max(f(b)/by, -1) }
	}
	size = typeSize(typ)
	switch typ {
	case UNSIGNED_BYTE:
		return div(func(b []byte) float64 { return float64(b[0]) }, 255), size
	case BYTE:
		return div(func(b []byte) float64 { return float64(int8(b[0])) }, 127), size
	case UNSIGNED_SHORT:
		return div(func(b []byte) float64 { return float64(binary.LittleEndian.Uint16(b)) }, 65535), size
	case SHORT:
		return div(func(b []byte) float64 { return float64(int16(binary.LittleEndian.Uint16(b))) }, 32767), size
	case UNSIGNED_INT:
		return div(func(b []byte) float64 { return float64(binary.LittleEndian.Uint32(b)) }, math.MaxUint32), size
	case INT:
		return div(func(b []byte) float64 { return float64(int32(binary.LittleEndian.Uint32(b))) }, math.MaxInt32), size
	case HALF_FLOAT, HALF_FLOAT_OES:
		return func(b []byte) float64 { return fromHalf(binary.LittleEndian.Uint16(b)) }, size
	default:
		return func(b []byte) float64 { return float64(math.Float32frombits(binary.LittleEndian.Uint32(b))) }, 4
	}
}

// fromHalf returns the value of a 16 bit float.
func fromHalf(b uint16) float64 {
	exp, frac := int(b>>10&31), float64(b&1023)
	var v float64
	switch exp {
	case 0:
		v = math.Ldexp(frac, -24)
	case 31:
		v = math.Inf(1)
		if frac != 0 {
			v = math.NaN()
		}
	default:
		v = math.Ldexp(1024+frac, exp-25)
	}
	if b&0x8000 != 0 {
		v = -v
	}
	return v
}

// toHalf returns the 16 bit float that is nearest to the value.
func toHalf(v float64) uint16 {
	b := math.Float32bits(float32(v))
	sign := uint16(b >> 16 & 0x8000)
	b &= 0x7FFFFFFF
	switch {
	case b > 0x7F800000:
		return sign | 0x7E00
	case b >= 0x477FF000:
		return sign | 0x7C00
	case b < 0x38800000: // (less than the smallest that is normal)
		return sign | uint16(math.RoundToEven(math.Ldexp(math.Abs(v), 24)))
	}
	b += 0xC8000000 + 0xFFF + b>>13&1 // (the exponent, and rounding)
	return sign | uint16(b>>13)
}

// readPixel returns the function that reads a pixel in memory of the given
// format and type, as 4 values: for colors that are not integers, those of
// a shader.
func readPixel(format, typ uint32, integer bool) func(b []byte) [4]float64 {
	switch typ {
	case UNSIGNED_SHORT_5_6_5:
		return func(b []byte) [4]float64 {
			v := binary.LittleEndian.Uint16(b)
			return [4]float64{float64(v>>11) / 31, float64(v>>5&63) / 63, float64(v&31) / 31, 1}
		}
	case UNSIGNED_SHORT_4_4_4_4:
		return func(b []byte) [4]float64 {
			v := binary.LittleEndian.Uint16(b)
			return [4]float64{float64(v>>12) / 15, float64(v>>8&15) / 15, float64(v>>4&15) / 15, float64(v&15) / 15}
		}
	case UNSIGNED_SHORT_5_5_5_1:
		return func(b []byte) [4]float64 {
			v := binary.LittleEndian.Uint16(b)
			return [4]float64{float64(v>>11) / 31, float64(v>>6&31) / 31, float64(v>>1&31) / 31, float64(v & 1)}
		}
	case UNSIGNED_INT_2_10_10_10_REV:
		return func(b []byte) [4]float64 { return unpack2101010(binary.LittleEndian.Uint32(b), false, !integer) }
	case UNSIGNED_INT_10F_11F_11F_REV:
		return func(b []byte) [4]float64 {
			v := binary.LittleEndian.Uint32(b)
			return [4]float64{fromHalf(uint16(v & 0x7FF << 4)), fromHalf(uint16(v >> 11 & 0x7FF << 4)), fromHalf(uint16(v >> 22 << 5)), 1}
		}
	case UNSIGNED_INT_5_9_9_9_REV:
		return func(b []byte) [4]float64 {
			v := binary.LittleEndian.Uint32(b)
			exp := int(v>>27) - 24
			return [4]float64{math.Ldexp(float64(v&511), exp), math.Ldexp(float64(v>>9&511), exp), math.Ldexp(float64(v>>18&511), exp), 1}
		}
	}
	read, size := reader(typ, !integer)
	n := channels(format)
	return func(b []byte) [4]float64 {
		v := [4]float64{3: 1}
		for i := range n {
			v[i] = read(b[i*size:])
		}
		switch format {
		case LUMINANCE:
			v = [4]float64{v[0], v[0], v[0], 1}
		case LUMINANCE_ALPHA:
			v = [4]float64{v[0], v[0], v[0], v[1]}
		case ALPHA:
			v = [4]float64{3: v[0]}
		}
		return v
	}
}

// put writes a pixel of the format of a texture.
func (f *textureFormat) put(b []byte, v [4]float64) {
	switch f.comp {
	case packed1010102:
		n := uint32(0)
		for i, x := range v {
			most := 1023.0
			if i == 3 {
				most = 3
			}
			n |= uint32(math.Round(min(max(x, 0), 1)*most)) << (10 * i)
		}
		binary.LittleEndian.PutUint32(b, n)
		return
	case packed1010102ui:
		binary.LittleEndian.PutUint32(b, uint32(v[0])|uint32(v[1])<<10|uint32(v[2])<<20|uint32(v[3])<<30)
		return
	}
	for i := range f.comps {
		f.comp.put(b[i*f.comp.bytes():], v[i])
	}
}

func (k component) put(b []byte, v float64) {
	switch k {
	case unorm8:
		b[0] = uint8(min(max(v, 0), 1)*255 + 0.5)
	case snorm8:
		b[0] = uint8(int8(math.Round(min(max(v, -1), 1) * 127)))
	case uint8s, int8s:
		b[0] = uint8(int64(v))
	case uint16s, int16s:
		binary.LittleEndian.PutUint16(b, uint16(int64(v)))
	case uint32s, int32s:
		binary.LittleEndian.PutUint32(b, uint32(int64(v)))
	case float16s:
		binary.LittleEndian.PutUint16(b, toHalf(v))
	default:
		binary.LittleEndian.PutUint32(b, math.Float32bits(float32(v)))
	}
}

// get returns the pixel of the format of a texture.
func (f *textureFormat) get(b []byte) [4]float64 {
	v := [4]float64{3: 1}
	if f.comp == packed1010102 || f.comp == packed1010102ui {
		return unpack2101010(binary.LittleEndian.Uint32(b), false, f.comp == packed1010102)
	}
	for i := range f.comps {
		p := b[i*f.comp.bytes():]
		switch f.comp {
		case unorm8:
			v[i] = float64(p[0]) / 255
		case snorm8:
			v[i] = max(float64(int8(p[0]))/127, -1)
		case uint8s:
			v[i] = float64(p[0])
		case int8s:
			v[i] = float64(int8(p[0]))
		case uint16s:
			v[i] = float64(binary.LittleEndian.Uint16(p))
		case int16s:
			v[i] = float64(int16(binary.LittleEndian.Uint16(p)))
		case uint32s:
			v[i] = float64(binary.LittleEndian.Uint32(p))
		case int32s:
			v[i] = float64(int32(binary.LittleEndian.Uint32(p)))
		case float16s:
			v[i] = fromHalf(binary.LittleEndian.Uint16(p))
		default:
			v[i] = float64(math.Float32frombits(binary.LittleEndian.Uint32(p)))
		}
	}
	return v
}

// componentOf returns the component that is as the values of a type in
// memory, for writing them.
func componentOf(typ uint32, integer bool) (component, bool) {
	switch typ {
	case UNSIGNED_BYTE:
		if integer {
			return uint8s, true
		}
		return unorm8, true
	case BYTE:
		if integer {
			return int8s, true
		}
		return snorm8, true
	case UNSIGNED_SHORT:
		return uint16s, integer
	case SHORT:
		return int16s, integer
	case UNSIGNED_INT:
		return uint32s, integer
	case INT:
		return int32s, integer
	case HALF_FLOAT, HALF_FLOAT_OES:
		return float16s, !integer
	case FLOAT:
		return float32s, !integer
	}
	return 0, false
}

// samplerType is how a sampler of a shader gets textures.
type samplerType struct {
	target    uint32
	sample    wgpu.TextureSampleType
	dimension wgpu.TextureViewDimension
	shadow    bool
}

var samplerTypes = map[uint32]samplerType{
	SAMPLER_2D: {TEXTURE_2D, wgpu.TextureSampleTypeFloat, wgpu.TextureViewDimension2D, false}, SAMPLER_CUBE: {TEXTURE_CUBE_MAP, wgpu.TextureSampleTypeFloat, wgpu.TextureViewDimensionCube, false},
	SAMPLER_3D: {TEXTURE_3D, wgpu.TextureSampleTypeFloat, wgpu.TextureViewDimension3D, false}, SAMPLER_2D_ARRAY: {TEXTURE_2D_ARRAY, wgpu.TextureSampleTypeFloat, wgpu.TextureViewDimension2DArray, false},
	SAMPLER_2D_SHADOW: {TEXTURE_2D, wgpu.TextureSampleTypeDepth, wgpu.TextureViewDimension2D, true}, SAMPLER_CUBE_SHADOW: {TEXTURE_CUBE_MAP, wgpu.TextureSampleTypeDepth, wgpu.TextureViewDimensionCube, true},
	SAMPLER_2D_ARRAY_SHADOW: {TEXTURE_2D_ARRAY, wgpu.TextureSampleTypeDepth, wgpu.TextureViewDimension2DArray, true},
	INT_SAMPLER_2D:          {TEXTURE_2D, wgpu.TextureSampleTypeSint, wgpu.TextureViewDimension2D, false}, INT_SAMPLER_CUBE: {TEXTURE_CUBE_MAP, wgpu.TextureSampleTypeSint, wgpu.TextureViewDimensionCube, false},
	INT_SAMPLER_3D: {TEXTURE_3D, wgpu.TextureSampleTypeSint, wgpu.TextureViewDimension3D, false}, INT_SAMPLER_2D_ARRAY: {TEXTURE_2D_ARRAY, wgpu.TextureSampleTypeSint, wgpu.TextureViewDimension2DArray, false},
	UNSIGNED_INT_SAMPLER_2D: {TEXTURE_2D, wgpu.TextureSampleTypeUint, wgpu.TextureViewDimension2D, false}, UNSIGNED_INT_SAMPLER_CUBE: {TEXTURE_CUBE_MAP, wgpu.TextureSampleTypeUint, wgpu.TextureViewDimensionCube, false},
	UNSIGNED_INT_SAMPLER_3D: {TEXTURE_3D, wgpu.TextureSampleTypeUint, wgpu.TextureViewDimension3D, false}, UNSIGNED_INT_SAMPLER_2D_ARRAY: {TEXTURE_2D_ARRAY, wgpu.TextureSampleTypeUint, wgpu.TextureViewDimension2DArray, false},
}
