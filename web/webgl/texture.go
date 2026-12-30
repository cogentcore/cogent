// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

//go:build !js

package webgl

import (
	"encoding/binary"
	"math/bits"
	"slices"

	"github.com/oliverbestmann/webgpu/wgpu"
)

// Texture is a texture, or the image of a [Renderbuffer] or of the canvas.
type Texture struct {
	Handle
	target uint32 // or 0 before it is bound

	gpu     *wgpu.Texture
	f       *textureFormat
	w, h, d int // of level 0; d is the depth or number of layers
	levels  int // that gpu has
	samples int

	// internal is the format that it was given.
	internal  uint32
	immutable bool

	// have has the bits of the levels that are defined, for each face.
	have [6]uint32

	// pending has the images of levels that do not fit with level 0,
	// which may be defined after them.
	pending map[[2]int]*pendingImage

	sampling          samplerState
	baseLevel, maxLvl int
	views             map[viewKey]*textureView
	lastUse           uint64
}

type pendingImage struct {
	w, h, d int
	f       *textureFormat
	texels  []byte
}

type viewKey struct {
	base, levels, layer, layers int
	dim                         wgpu.TextureViewDimension
	aspect                      wgpu.TextureAspect
}

// textureView is a view, with an id that no other has.
type textureView struct {
	*wgpu.TextureView
	id uint32
}

// samplerState is how a texture is sampled.
type samplerState struct {
	min, mag, wrapS, wrapT, wrapR uint32
	compareMode, compareFunc      uint32
	minLOD, maxLOD, anisotropy    float32
}

// Sampler is a sampler object.
type Sampler struct {
	Handle
	samplerState
}

// samplerKey is what a sampler of the GPU is made of.
type samplerKey struct {
	samplerState
	nearest, shadow bool
}

type gpuSampler struct {
	*wgpu.Sampler
	id uint32
}

func defaultSampling() samplerState {
	return samplerState{min: NEAREST_MIPMAP_LINEAR, mag: LINEAR, wrapS: REPEAT, wrapT: REPEAT, wrapR: REPEAT, compareMode: NONE, compareFunc: LEQUAL, minLOD: -1000, maxLOD: 1000, anisotropy: 1}
}

// CreateTexture returns a new texture.
func (c *Context) CreateTexture() *Texture {
	return &Texture{Handle: c.handle(), samples: 1, sampling: defaultSampling(), maxLvl: 1000}
}

// DeleteTexture deletes a texture.
func (c *Context) DeleteTexture(t *Texture) {
	if t == nil || t.deleted {
		return
	}
	t.deleted = true
	for i := range c.units {
		for j := range c.units[i].tex {
			if c.units[i].tex[j] == t {
				c.units[i].tex[j] = nil
			}
		}
	}
	for _, fb := range []*Framebuffer{c.drawFB, c.readFB} {
		if fb != nil {
			fb.detach(func(a *attachment) bool { return a.tex == t })
		}
	}
	c.gen++
	c.drop(t)
}

// drop drops the images of a texture.
func (c *Context) drop(t *Texture) {
	if t.gpu != nil {
		c.dead = append(c.dead, t.gpu)
	}
	t.gpu, t.f, t.views, t.have = nil, nil, nil, [6]uint32{}
	t.w, t.h, t.d, t.levels = 0, 0, 0, 0
	c.gen++
}

// ActiveTexture sets the texture unit, from TEXTURE0.
func (c *Context) ActiveTexture(u uint32) {
	if u < TEXTURE0 || u >= TEXTURE0+maxUnits {
		c.fail(INVALID_ENUM, "activeTexture: 0x%X", u)
		return
	}
	c.activeUnit = int(u - TEXTURE0)
}

func targetIndex(target uint32) int {
	return slices.Index([]uint32{TEXTURE_2D, TEXTURE_CUBE_MAP, TEXTURE_3D, TEXTURE_2D_ARRAY}, target)
}

// BindTexture binds a texture to the active unit.
func (c *Context) BindTexture(target uint32, t *Texture) {
	i := targetIndex(target)
	if i < 0 || (i > 1 && c.opts.Version == 1) {
		c.fail(INVALID_ENUM, "bindTexture: 0x%X", target)
		return
	}
	if t != nil {
		if t.deleted || (t.target != 0 && t.target != target) {
			c.fail(INVALID_OPERATION, "bindTexture: the texture is deleted or of another target")
			return
		}
		if t.target == 0 {
			t.target = target
		}
	}
	c.units[c.activeUnit].tex[i] = t
}

// bound returns the texture for the target, which can be a face of a cube
// map, and the index of that.
func (c *Context) boundTexture(what string, target uint32) (t *Texture, face int) {
	i := targetIndex(target)
	if target >= TEXTURE_CUBE_MAP_POSITIVE_X && target <= TEXTURE_CUBE_MAP_NEGATIVE_Z {
		i, face = 1, int(target-TEXTURE_CUBE_MAP_POSITIVE_X)
	}
	if i < 0 {
		c.fail(INVALID_ENUM, "%s: 0x%X", what, target)
		return nil, 0
	}
	if t = c.units[c.activeUnit].tex[i]; t == nil {
		c.fail(INVALID_OPERATION, "%s: no texture is bound", what)
	}
	return
}

// BoundTexture returns the texture of the active unit, or nil.
func (c *Context) BoundTexture(target uint32) *Texture {
	return c.units[c.activeUnit].tex[targetIndex(target)]
}

// TexParameter sets a parameter of the texture that is bound.
func (c *Context) TexParameter(target, p uint32, v float64) {
	if targetIndex(target) < 0 {
		c.fail(INVALID_ENUM, "texParameter: 0x%X", target)
		return
	}
	t, _ := c.boundTexture("texParameter", target)
	if t == nil {
		return
	}
	switch p {
	case TEXTURE_BASE_LEVEL, TEXTURE_MAX_LEVEL:
		if v < 0 {
			c.fail(INVALID_VALUE, "texParameter: level %v", v)
			return
		}
		if p == TEXTURE_BASE_LEVEL {
			t.baseLevel = int(v)
		} else {
			t.maxLvl = int(min(v, 1000))
		}
	default:
		c.samplerParameter("texParameter", &t.sampling, p, v)
	}
}

func (c *Context) samplerParameter(what string, s *samplerState, p uint32, v float64) {
	e := uint32(int64(v))
	oneOf := func(to *uint32, vs ...uint32) {
		if !slices.Contains(vs, e) {
			c.fail(INVALID_ENUM, "%s: 0x%X for 0x%X", what, e, p)
			return
		}
		*to = e
	}
	wrap := []uint32{REPEAT, CLAMP_TO_EDGE, MIRRORED_REPEAT}
	switch p {
	case TEXTURE_MIN_FILTER:
		oneOf(&s.min, NEAREST, LINEAR, NEAREST_MIPMAP_NEAREST, LINEAR_MIPMAP_NEAREST, NEAREST_MIPMAP_LINEAR, LINEAR_MIPMAP_LINEAR)
	case TEXTURE_MAG_FILTER:
		oneOf(&s.mag, NEAREST, LINEAR)
	case TEXTURE_WRAP_S:
		oneOf(&s.wrapS, wrap...)
	case TEXTURE_WRAP_T:
		oneOf(&s.wrapT, wrap...)
	case TEXTURE_WRAP_R:
		oneOf(&s.wrapR, wrap...)
	case TEXTURE_COMPARE_MODE:
		oneOf(&s.compareMode, NONE, COMPARE_REF_TO_TEXTURE)
	case TEXTURE_COMPARE_FUNC:
		oneOf(&s.compareFunc, NEVER, LESS, EQUAL, LEQUAL, GREATER, NOTEQUAL, GEQUAL, ALWAYS)
	case TEXTURE_MIN_LOD:
		s.minLOD = float32(v)
	case TEXTURE_MAX_LOD:
		s.maxLOD = float32(v)
	case TEXTURE_MAX_ANISOTROPY_EXT:
		if !(v >= 1) {
			c.fail(INVALID_VALUE, "%s: anisotropy %v", what, v)
			return
		}
		s.anisotropy = float32(min(v, maxAnisotropy))
	default:
		c.fail(INVALID_ENUM, "%s: 0x%X", what, p)
	}
}

const maxAnisotropy = 16

// GetTexParameter returns a parameter of the texture that is bound.
func (c *Context) GetTexParameter(target, p uint32) any {
	t, _ := c.boundTexture("getTexParameter", target)
	if t == nil {
		return nil
	}
	switch p {
	case TEXTURE_BASE_LEVEL:
		return t.baseLevel
	case TEXTURE_MAX_LEVEL:
		return t.maxLvl
	case TEXTURE_IMMUTABLE_FORMAT:
		return t.immutable
	case TEXTURE_IMMUTABLE_LEVELS:
		if t.immutable {
			return t.levels
		}
		return 0
	}
	return c.getSampling("getTexParameter", &t.sampling, p)
}

func (c *Context) getSampling(what string, s *samplerState, p uint32) any {
	switch p {
	case TEXTURE_MIN_FILTER:
		return s.min
	case TEXTURE_MAG_FILTER:
		return s.mag
	case TEXTURE_WRAP_S:
		return s.wrapS
	case TEXTURE_WRAP_T:
		return s.wrapT
	case TEXTURE_WRAP_R:
		return s.wrapR
	case TEXTURE_COMPARE_MODE:
		return s.compareMode
	case TEXTURE_COMPARE_FUNC:
		return s.compareFunc
	case TEXTURE_MIN_LOD:
		return s.minLOD
	case TEXTURE_MAX_LOD:
		return s.maxLOD
	case TEXTURE_MAX_ANISOTROPY_EXT:
		return s.anisotropy
	}
	c.fail(INVALID_ENUM, "%s: 0x%X", what, p)
	return nil
}

// CreateSampler returns a new sampler.
func (c *Context) CreateSampler() *Sampler {
	return &Sampler{Handle: c.handle(), samplerState: defaultSampling()}
}

// DeleteSampler deletes a sampler.
func (c *Context) DeleteSampler(s *Sampler) {
	if s == nil {
		return
	}
	s.deleted = true
	for i := range c.units {
		if c.units[i].sampler == s {
			c.units[i].sampler = nil
		}
	}
}

// BindSampler sets the sampler of a unit, or none.
func (c *Context) BindSampler(unit int, s *Sampler) {
	if unit < 0 || unit >= maxUnits {
		c.fail(INVALID_VALUE, "bindSampler: unit %d", unit)
		return
	}
	if s != nil && s.deleted {
		c.fail(INVALID_OPERATION, "bindSampler: it is deleted")
		return
	}
	c.units[unit].sampler = s
}

// SamplerParameter sets a parameter of a sampler.
func (c *Context) SamplerParameter(s *Sampler, p uint32, v float64) {
	c.samplerParameter("samplerParameter", &s.samplerState, p, v)
}

// GetSamplerParameter returns a parameter of a sampler.
func (c *Context) GetSamplerParameter(s *Sampler, p uint32) any {
	return c.getSampling("getSamplerParameter", &s.samplerState, p)
}

// layers returns the number of layers of the texture for WebGPU.
func (t *Texture) layers() int {
	switch t.target {
	case TEXTURE_CUBE_MAP:
		return 6
	case TEXTURE_2D_ARRAY:
		return t.d
	}
	return 1
}

// size returns the size of a level.
func (t *Texture) size(level int) (w, h, d int) {
	w, h, d = max(t.w>>level, 1), max(t.h>>level, 1), t.d
	if t.target == TEXTURE_3D {
		d = max(t.d>>level, 1)
	}
	return
}

// fullLevels returns the number of levels for the size.
func (t *Texture) fullLevels() int {
	n := max(t.w, t.h)
	if t.target == TEXTURE_3D {
		n = max(n, t.d)
	}
	return bits.Len(uint(n))
}

// allocate makes the image of a texture, of zeros, with nothing that it had.
func (c *Context) allocate(t *Texture, f *textureFormat, w, h, d, levels int) bool {
	most := c.limits.MaxTextureDimension2D
	if t.target == TEXTURE_3D {
		most = c.limits.MaxTextureDimension3D
	}
	if uint32(max(w, h)) > most || (t.target == TEXTURE_3D && uint32(d) > most) || (t.target == TEXTURE_2D_ARRAY && uint32(d) > c.limits.MaxTextureArrayLayers) {
		c.fail(INVALID_VALUE, "a texture of %d by %d by %d is too large", w, h, d)
		return false
	}
	if w%f.block[0] != 0 || h%f.block[1] != 0 || (f.compressed && t.target == TEXTURE_3D) {
		c.fail(INVALID_OPERATION, "a compressed texture of %d by %d is not supported", w, h)
		return false
	}
	c.drop(t)
	t.f, t.w, t.h, t.d = f, w, h, d
	t.levels = min(levels, t.fullLevels())
	gpu := c.newTexture(t)
	if gpu == nil {
		t.f, t.w, t.h, t.d, t.levels = nil, 0, 0, 0, 0
		return false
	}
	t.gpu = gpu
	return true
}

// newTexture returns a texture of the GPU as it is for t.
func (c *Context) newTexture(t *Texture) (gpu *wgpu.Texture) {
	desc := &wgpu.TextureDescriptor{Usage: wgpu.TextureUsageCopySrc | wgpu.TextureUsageCopyDst | wgpu.TextureUsageTextureBinding, Dimension: wgpu.TextureDimension2D,
		Size: wgpu.Extent3D{Width: uint32(t.w), Height: uint32(t.h), DepthOrArrayLayers: uint32(t.layers())}, Format: t.f.gpu, MipLevelCount: uint32(t.levels), SampleCount: uint32(t.samples)}
	if t.target == TEXTURE_3D {
		desc.Dimension, desc.Size.DepthOrArrayLayers = wgpu.TextureDimension3D, uint32(t.d)
	} else if t.f.render {
		desc.Usage |= wgpu.TextureUsageRenderAttachment
	}
	c.do("texture", func() (err error) {
		gpu, err = c.dev.TryCreateTexture(desc)
		if err != nil {
			gpu = nil
		}
		return err
	})
	if gpu != nil {
		c.allocated(t.w * t.h * t.d * t.f.bytes / (t.f.block[0] * t.f.block[1]) * t.samples * min(t.levels, 2))
	}
	return gpu
}

// ensureLevels makes the texture have all levels.
func (c *Context) ensureLevels(t *Texture) bool {
	n := t.fullLevels()
	if t.levels >= n {
		return true
	}
	c.Flush()
	old, had := t.gpu, t.levels
	t.levels = n
	gpu := c.newTexture(t)
	if gpu == nil {
		t.levels = had
		return false
	}
	c.do("texture", func() error {
		return c.encode(func(enc *wgpu.CommandEncoder) error {
			for l := range had {
				w, h, d := t.size(l)
				if t.target != TEXTURE_3D {
					d = t.layers()
				}
				size := wgpu.Extent3D{Width: uint32((w + t.f.block[0] - 1) / t.f.block[0] * t.f.block[0]), Height: uint32((h + t.f.block[1] - 1) / t.f.block[1] * t.f.block[1]), DepthOrArrayLayers: uint32(d)}
				if err := enc.TryCopyTextureToTexture(&wgpu.TexelCopyTextureInfo{Texture: old, MipLevel: uint32(l)}, &wgpu.TexelCopyTextureInfo{Texture: gpu, MipLevel: uint32(l)}, &size); err != nil {
					return err
				}
			}
			return nil
		})
	})
	c.dead = append(c.dead, old)
	t.gpu, t.views = gpu, nil
	c.gen++
	return true
}

// view returns a view of a texture.
func (c *Context) view(t *Texture, k viewKey) *textureView {
	if v := t.views[k]; v != nil {
		return v
	}
	c.ids++
	v := &textureView{id: c.ids}
	if !c.do("texture view", func() (err error) {
		v.TextureView, err = t.gpu.TryCreateView(&wgpu.TextureViewDescriptor{Format: t.f.gpu, Dimension: k.dim, BaseMipLevel: uint32(k.base), MipLevelCount: uint32(k.levels),
			BaseArrayLayer: uint32(k.layer), ArrayLayerCount: uint32(k.layers), Aspect: k.aspect})
		return err
	}) {
		return nil
	}
	if t.views == nil {
		t.views = map[viewKey]*textureView{}
	}
	t.views[k] = v
	return v
}

// layerView returns the view of a level of a layer, for drawing to it or
// copying from it.
func (c *Context) layerView(t *Texture, level, layer int, aspect wgpu.TextureAspect) *textureView {
	return c.view(t, viewKey{level, 1, layer, 1, wgpu.TextureViewDimension2D, aspect})
}

// write writes texels, in rows of the format of the texture without any
// space between them.
func (c *Context) writeTexels(t *Texture, level, x, y, z, w, h, d int, texels []byte) {
	if w == 0 || h == 0 || d == 0 {
		return
	}
	if t.lastUse == c.batch {
		c.Flush()
	}
	bw, bh := t.f.block[0], t.f.block[1]
	row, rows := (w+bw-1)/bw*t.f.bytes, (h+bh-1)/bh
	if t.f.depth && t.f.gpu != wgpu.TextureFormatDepth16Unorm {
		c.fail(INVALID_OPERATION, "data for depth textures is only supported with 16 bits")
		return
	}
	c.do("texture data", func() error {
		return c.queue.TryWriteTexture(&wgpu.TexelCopyTextureInfo{Texture: t.gpu, MipLevel: uint32(level), Origin: wgpu.Origin3D{X: uint32(x), Y: uint32(y), Z: uint32(z)}}, texels,
			&wgpu.TexelCopyBufferLayout{BytesPerRow: uint32(row), RowsPerImage: uint32(rows)}, &wgpu.Extent3D{Width: uint32((w + bw - 1) / bw * bw), Height: uint32(rows * bh), DepthOrArrayLayers: uint32(d)})
	})
}

// clearTexels sets a level of a layer to zeros, or 1 for an alpha that
// WebGL does not have.
func (c *Context) clearTexels(t *Texture, level, layer, layers int) {
	w, h, d := t.size(level)
	if t.f.render && t.target != TEXTURE_3D {
		if t.f.depth || t.f.stencil {
			return
		}
		c.Flush()
		alpha := 0.0
		if t.f.noAlpha {
			alpha = 1
		}
		views := make([]*textureView, layers)
		for i := range views {
			if views[i] = c.layerView(t, level, layer+i, wgpu.TextureAspectAll); views[i] == nil {
				return
			}
		}
		c.do("texture", func() error {
			return c.encode(func(enc *wgpu.CommandEncoder) error {
				for _, v := range views {
					p, err := enc.TryBeginRenderPass(&wgpu.RenderPassDescriptor{ColorAttachments: []wgpu.RenderPassColorAttachment{{View: v.TextureView, LoadOp: wgpu.LoadOpClear, StoreOp: wgpu.StoreOpStore, ClearValue: wgpu.Color{A: alpha}}}})
					if err != nil {
						return err
					}
					if err := p.TryEnd(); err != nil {
						return err
					}
				}
				return nil
			})
		})
		return
	}
	if t.target != TEXTURE_3D {
		d = layers
	}
	texels := make([]byte, w*h*d*t.f.bytes)
	if t.f.noAlpha {
		for i := 0; i < len(texels); i += t.f.bytes {
			t.f.put(texels[i:], [4]float64{3: 1})
		}
	}
	c.writeTexels(t, level, 0, 0, layer, w, h, d, texels)
}

// define defines an image of a texture, with zeros if texels is nil.
func (c *Context) define(t *Texture, level, face, w, h, d int, internal uint32, f *textureFormat, texels []byte) {
	if t.immutable {
		c.fail(INVALID_OPERATION, "the texture has a fixed size")
		return
	}
	if level < 0 || level > 15 || w < 0 || h < 0 || d < 0 || (t.target == TEXTURE_CUBE_MAP && w != h) {
		c.fail(INVALID_VALUE, "an image of %d by %d by %d for level %d", w, h, d, level)
		return
	}
	layer, layers := face, 1
	if t.target == TEXTURE_2D_ARRAY {
		layers = d
	}
	set := func(level, face, w, h, d int, texels []byte) {
		if texels == nil {
			c.clearTexels(t, level, face, layers)
		} else {
			c.writeTexels(t, level, 0, 0, face, w, h, d, texels)
		}
		t.have[face] |= 1 << level
	}
	if level > 0 {
		if t.gpu != nil && t.f == f {
			if lw, lh, ld := t.size(level); level < t.fullLevels() && lw == w && lh == h && ld == d {
				if c.ensureLevels(t) {
					set(level, layer, w, h, d, texels)
				}
				return
			}
		}
		if t.pending == nil {
			t.pending = map[[2]int]*pendingImage{}
		}
		t.pending[[2]int{level, face}] = &pendingImage{w, h, d, f, texels}
		return
	}
	if w == 0 || h == 0 || d == 0 {
		c.drop(t)
		return
	}
	fresh := t.gpu == nil || t.f != f || t.w != w || t.h != h || t.d != d
	if fresh && !c.allocate(t, f, w, h, d, 1) {
		return
	}
	t.internal = internal
	if texels == nil && fresh && !f.noAlpha {
		t.have[face] |= 1 // (it is zeros)
	} else {
		set(0, layer, w, h, d, texels)
	}
	if len(t.pending) == 0 {
		return
	}
	for k, p := range t.pending {
		if k[1] != face {
			continue
		}
		delete(t.pending, k)
		if lw, lh, ld := t.size(k[0]); k[0] < t.fullLevels() && p.f == f && p.w == lw && p.h == lh && p.d == ld && c.ensureLevels(t) {
			set(k[0], layer, lw, lh, ld, p.texels)
		}
	}
}

// texelFormat returns the format for an image, or fails.
func (c *Context) texelFormat(what string, internal, format, typ uint32) *textureFormat {
	f := c.format(internal, typ)
	if f == nil || f.compressed {
		c.fail(INVALID_ENUM, "%s: the format 0x%X with 0x%X", what, internal, typ)
		return nil
	}
	if format != 0 && pixelBytes(format, typ) == 0 {
		c.fail(INVALID_ENUM, "%s: the format 0x%X with type 0x%X", what, format, typ)
		return nil
	}
	return f
}

// TexImage defines an image of a texture from pixels in memory, or with
// zeros if data is nil. The depth is 1 for those with 2 dimensions.
func (c *Context) TexImage(target uint32, level int, internal uint32, w, h, d int, format, typ uint32, data []byte) {
	const what = "texImage"
	t, face := c.boundTexture(what, target)
	if t == nil {
		return
	}
	f := c.texelFormat(what, internal, format, typ)
	if f == nil {
		return
	}
	var texels []byte
	if data != nil && w > 0 && h > 0 && d > 0 {
		if texels = c.unpack(what, f, format, typ, w, h, d, data); texels == nil {
			return
		}
	}
	c.define(t, level, face, w, h, d, internal, f, texels)
}

// TexImageSource defines an image of a texture from an image, the first
// row of which is that at the top.
func (c *Context) TexImageSource(target uint32, level int, internal, format, typ uint32, img *Image) {
	const what = "texImage"
	t, face := c.boundTexture(what, target)
	if t == nil {
		return
	}
	f := c.texelFormat(what, internal, format, typ)
	if f == nil {
		return
	}
	c.define(t, level, face, img.W, img.H, 1, internal, f, c.imageTexels(f, format, img))
}

// subImage returns the texture for changing a part of it, or nil.
func (c *Context) subImage(what string, target uint32, level, x, y, z, w, h, d int) (*Texture, int) {
	t, face := c.boundTexture(what, target)
	if t == nil {
		return nil, 0
	}
	if t.gpu == nil || level < 0 || level >= t.levels || t.have[face]&(1<<level) == 0 && !t.immutable {
		c.fail(INVALID_OPERATION, "%s: there is no level %d", what, level)
		return nil, 0
	}
	lw, lh, ld := t.size(level)
	if t.f.compressed {
		lw, lh = (lw+t.f.block[0]-1)/t.f.block[0]*t.f.block[0], (lh+t.f.block[1]-1)/t.f.block[1]*t.f.block[1]
	}
	if x < 0 || y < 0 || z < 0 || w < 0 || h < 0 || d < 0 || x+w > lw || y+h > lh || z+d > ld {
		c.fail(INVALID_VALUE, "%s: %d by %d by %d at %d, %d, %d of %d by %d by %d", what, w, h, d, x, y, z, lw, lh, ld)
		return nil, 0
	}
	if t.target == TEXTURE_CUBE_MAP {
		z = face
	}
	return t, z
}

// TexSubImage sets a part of an image of a texture.
func (c *Context) TexSubImage(target uint32, level, x, y, z, w, h, d int, format, typ uint32, data []byte) {
	const what = "texSubImage"
	t, z := c.subImage(what, target, level, x, y, z, w, h, d)
	if t == nil || w == 0 || h == 0 || d == 0 {
		return
	}
	if pixelBytes(format, typ) == 0 || t.f.compressed {
		c.fail(INVALID_ENUM, "%s: the format 0x%X with type 0x%X", what, format, typ)
		return
	}
	if texels := c.unpack(what, t.f, format, typ, w, h, d, data); texels != nil {
		c.writeTexels(t, level, x, y, z, w, h, d, texels)
	}
}

// TexSubImageSource sets a part of an image of a texture from an image.
func (c *Context) TexSubImageSource(target uint32, level, x, y, z int, format, typ uint32, img *Image) {
	t, z := c.subImage("texSubImage", target, level, x, y, z, img.W, img.H, 1)
	if t != nil && !t.f.compressed {
		c.writeTexels(t, level, x, y, z, img.W, img.H, 1, c.imageTexels(t.f, format, img))
	}
}

// TexStorage defines the images of all levels of a texture, for good.
func (c *Context) TexStorage(target uint32, levels int, internal uint32, w, h, d int) {
	const what = "texStorage"
	t, _ := c.boundTexture(what, target)
	if t == nil {
		return
	}
	f := c.format(internal, 0)
	switch {
	case f == nil:
		c.fail(INVALID_ENUM, "%s: the format 0x%X", what, internal)
		return
	case t.immutable:
		c.fail(INVALID_OPERATION, "%s: the texture has a fixed size already", what)
		return
	case levels < 1 || w < 1 || h < 1 || d < 1 || (t.target == TEXTURE_CUBE_MAP && w != h):
		c.fail(INVALID_VALUE, "%s: %d levels of %d by %d by %d", what, levels, w, h, d)
		return
	}
	if !c.allocate(t, f, w, h, d, levels) {
		return
	}
	t.internal, t.immutable, t.pending = internal, true, nil
	for i := range t.have {
		t.have[i] = 1<<t.levels - 1
	}
	if f.noAlpha {
		for l := range t.levels {
			c.clearTexels(t, l, 0, t.layers())
		}
	}
}

// CompressedTexImage defines an image of a texture from blocks.
func (c *Context) CompressedTexImage(target uint32, level int, internal uint32, w, h, d int, data []byte) {
	const what = "compressedTexImage"
	t, face := c.boundTexture(what, target)
	if t == nil {
		return
	}
	f := c.format(internal, 0)
	if f == nil || !f.compressed {
		c.fail(INVALID_ENUM, "%s: the format 0x%X", what, internal)
		return
	}
	if len(data) != f.dataSize(w, h, d) {
		c.fail(INVALID_VALUE, "%s: %d bytes for %d by %d", what, len(data), w, h)
		return
	}
	c.define(t, level, face, w, h, d, internal, f, slices.Clone(data))
}

func (f *textureFormat) dataSize(w, h, d int) int {
	return (w + f.block[0] - 1) / f.block[0] * ((h + f.block[1] - 1) / f.block[1]) * d * f.bytes
}

// CompressedTexSubImage sets a part of an image of a texture from blocks.
func (c *Context) CompressedTexSubImage(target uint32, level, x, y, z, w, h, d int, format uint32, data []byte) {
	const what = "compressedTexSubImage"
	t, z := c.subImage(what, target, level, x, y, z, w, h, d)
	if t == nil {
		return
	}
	if !t.f.compressed || x%t.f.block[0] != 0 || y%t.f.block[1] != 0 {
		c.fail(INVALID_OPERATION, "%s: the texture is not compressed, or %d, %d is in a block", what, x, y)
		return
	}
	if len(data) != t.f.dataSize(w, h, d) {
		c.fail(INVALID_VALUE, "%s: %d bytes for %d by %d", what, len(data), w, h)
		return
	}
	c.writeTexels(t, level, x, y, z, w, h, d, data)
}

// CopyTexImage defines an image of a texture from the framebuffer.
func (c *Context) CopyTexImage(target uint32, level int, internal uint32, x, y, w, h int) {
	const what = "copyTexImage2D"
	t, face := c.boundTexture(what, target)
	if t == nil {
		return
	}
	src := c.readSource(what)
	if src == nil {
		return
	}
	f := c.format(internal, UNSIGNED_BYTE)
	if f == nil || f.compressed || f.depth {
		c.fail(INVALID_ENUM, "%s: the format 0x%X", what, internal)
		return
	}
	if src.tex == t { // (which may be made anew)
		if t = c.copyOf(src); t == nil {
			return
		}
		src = &attachment{tex: t, level: 0, layer: 0}
	}
	c.define(c.units[c.activeUnit].tex[targetIndex(map[bool]uint32{true: TEXTURE_CUBE_MAP, false: TEXTURE_2D}[target != TEXTURE_2D])], level, face, w, h, 1, internal, f, nil)
	c.copyTex(what, src, target, level, 0, 0, 0, x, y, w, h)
}

// CopyTexSubImage sets a part of an image of a texture from the
// framebuffer.
func (c *Context) CopyTexSubImage(target uint32, level, tx, ty, tz, x, y, w, h int) {
	const what = "copyTexSubImage"
	if src := c.readSource(what); src != nil {
		c.copyTex(what, src, target, level, tx, ty, tz, x, y, w, h)
	}
}

func (c *Context) copyTex(what string, src *attachment, target uint32, level, tx, ty, tz, x, y, w, h int) {
	t, layer := c.subImage(what, target, level, tx, ty, tz, w, h, 1)
	if t == nil {
		return
	}
	sw, sh, _ := src.tex.size(src.level)
	// what is outside of the framebuffer is not changed
	x0, y0, x1, y1 := max(x, 0), max(y, 0), min(x+w, sw), min(y+h, sh)
	if x0 >= x1 || y0 >= y1 {
		return
	}
	tx, ty, w, h = tx+x0-x, ty+y0-y, x1-x0, y1-y0
	single := t.internal == LUMINANCE || t.internal == LUMINANCE_ALPHA || t.internal == ALPHA
	switch {
	case t.target == TEXTURE_3D || single || (!t.f.render && src.tex.f.gpu != t.f.gpu):
		// (by way of the CPU)
		px := c.readTexels(src, x0, y0, w, h)
		if px == nil {
			return
		}
		sf := src.tex.f
		out := make([]byte, w*h*t.f.bytes)
		for i := range w * h {
			v := sf.get(px[i*sf.bytes:])
			switch t.internal {
			case LUMINANCE:
				v = [4]float64{v[0], v[0], v[0], 1}
			case LUMINANCE_ALPHA:
				v = [4]float64{v[0], v[0], v[0], v[3]}
			case ALPHA:
				v = [4]float64{3: v[3]}
			}
			t.f.put(out[i*t.f.bytes:], v)
		}
		c.writeTexels(t, level, tx, ty, layer, w, h, 1, out)
	default:
		c.blit(src, &attachment{tex: t, level: level, layer: layer}, [4]int{x0, y0, x1, y1}, [4]int{tx, ty, tx + w, ty + h}, nil, false)
	}
}

// copyOf returns a copy of an image.
func (c *Context) copyOf(src *attachment) *Texture {
	w, h, _ := src.tex.size(src.level)
	t := &Texture{target: TEXTURE_2D, samples: 1}
	if !c.allocate(t, src.tex.f, w, h, 1, 1) {
		return nil
	}
	c.blit(src, &attachment{tex: t}, [4]int{0, 0, w, h}, [4]int{0, 0, w, h}, nil, false)
	return t
}

// GenerateMipmap makes the levels of a texture after the base one.
func (c *Context) GenerateMipmap(target uint32) {
	const what = "generateMipmap"
	t, _ := c.boundTexture(what, target)
	if t == nil {
		return
	}
	base := t.baseLevel
	if t.gpu == nil || t.f.compressed || t.f.depth || t.f.comp.integer() || t.have[0]&(1<<base) == 0 || (t.target == TEXTURE_CUBE_MAP && !t.cube(base)) {
		c.fail(INVALID_OPERATION, "%s: the texture has no image, or its format cannot be filtered", what)
		return
	}
	if !t.immutable && !c.ensureLevels(t) {
		return
	}
	last := min(t.levels-1, max(t.maxLvl, base))
	if last <= base {
		return
	}
	defer func() {
		for i := range t.have {
			if t.have[i] != 0 {
				t.have[i] |= 1<<(last+1) - 1
			}
		}
	}()
	if t.target == TEXTURE_3D || !t.f.render {
		c.mipmapCPU(t, base, last)
		return
	}
	c.Flush()
	var ops []*blitOp
	for layer := range t.layers() {
		for l := base + 1; l <= last; l++ {
			sw, sh, _ := t.size(l - 1)
			w, h, _ := t.size(l)
			op := c.newBlit(&attachment{tex: t, level: l - 1, layer: layer}, &attachment{tex: t, level: l, layer: layer}, [4]int{0, 0, sw, sh}, [4]int{0, 0, w, h}, nil, t.f.filter)
			if op == nil {
				return
			}
			ops = append(ops, op)
		}
	}
	c.do(what, func() error {
		return c.encode(func(enc *wgpu.CommandEncoder) error {
			for _, op := range ops {
				if err := c.runBlit(enc, op); err != nil {
					return err
				}
			}
			return nil
		})
	})
}

// mipmapCPU makes levels for those that cannot be drawn to.
func (c *Context) mipmapCPU(t *Texture, base, last int) {
	n := t.layers()
	if t.target == TEXTURE_3D {
		n = 1
	}
	b := t.f.bytes
	for layer := range n {
		_, _, sd := t.size(base)
		if t.target != TEXTURE_3D {
			sd = 1
		}
		sw, sh, _ := t.size(base)
		src := c.readLevel(t, base, layer, sd)
		if src == nil {
			return
		}
		for l := base + 1; l <= last; l++ {
			w, h, d := t.size(l)
			if t.target != TEXTURE_3D {
				d = 1
			}
			out := make([]byte, w*h*d*b)
			for z := range d {
				for y := range h {
					for x := range w {
						var sum [4]float64
						for i := range 8 {
							sx, sy, sz := min(2*x+i&1, sw-1), min(2*y+i>>1&1, sh-1), min(2*z+i>>2, sd-1)
							v := t.f.get(src[((sz*sh+sy)*sw+sx)*b:])
							for j := range sum {
								sum[j] += v[j] / 8
							}
						}
						t.f.put(out[((z*h+y)*w+x)*b:], sum)
					}
				}
			}
			c.writeTexels(t, l, 0, 0, layer, w, h, d, out)
			src, sw, sh, sd = out, w, h, d
		}
	}
}

// cube returns whether all faces have the level.
func (t *Texture) cube(level int) bool {
	for _, h := range t.have {
		if h&(1<<level) == 0 {
			return false
		}
	}
	return true
}

// sampled returns the view of the texture of a unit for a sampler of a
// shader, and its sampler, or nil if it fails. If there is no texture, or
// it has no images, it is black, as in WebGL. Whether the texture cannot
// be filtered is in unfiltered.
func (c *Context) sampled(typ uint32, u *unit) (v *textureView, t *Texture, s *gpuSampler, unfiltered bool) {
	st := samplerTypes[typ]
	t = u.tex[targetIndex(st.target)]
	state := defaultSampling()
	if t != nil {
		state = t.sampling
	}
	if u.sampler != nil {
		state = u.sampler.samplerState
	}
	usable := t != nil && t.gpu != nil
	base := 0
	if usable {
		base = min(t.baseLevel, t.levels-1)
		sample := t.f.sample
		if t.f.depth && !st.shadow {
			sample = wgpu.TextureSampleTypeFloat
		}
		usable = t.have[0]&(1<<base) != 0 && sample == st.sample && (t.target != TEXTURE_CUBE_MAP || t.cube(base))
	}
	if !usable {
		if t = c.dummy(typ); t == nil {
			return
		}
		base = 0
	}
	// the levels that there are, and are used
	levels := 1
	if state.min != NEAREST && state.min != LINEAR {
		have := t.have[0]
		if t.target == TEXTURE_CUBE_MAP {
			for _, h := range t.have[1:] {
				have &= h
			}
		}
		for l := base + 1; l < t.levels && l <= t.maxLvl && have&(1<<l) != 0; l++ {
			levels++
		}
	}
	aspect := wgpu.TextureAspectAll
	if t.f.depth {
		aspect = wgpu.TextureAspectDepthOnly
	}
	layers := t.layers()
	if v = c.view(t, viewKey{base, levels, 0, layers, st.dimension, aspect}); v == nil {
		return
	}
	unfiltered = st.sample == wgpu.TextureSampleTypeFloat && !t.f.filter
	k := samplerKey{samplerState: state, nearest: st.sample == wgpu.TextureSampleTypeSint || st.sample == wgpu.TextureSampleTypeUint || unfiltered, shadow: st.shadow}
	if !k.shadow {
		k.compareFunc = 0
	}
	k.compareMode = 0
	if s = c.samplers[k]; s == nil {
		s = c.newSampler(k)
	}
	return
}

func (c *Context) newSampler(k samplerKey) *gpuSampler {
	wrap := func(w uint32) wgpu.AddressMode {
		switch w {
		case CLAMP_TO_EDGE:
			return wgpu.AddressModeClampToEdge
		case MIRRORED_REPEAT:
			return wgpu.AddressModeMirrorRepeat
		}
		return wgpu.AddressModeRepeat
	}
	d := &wgpu.SamplerDescriptor{AddressModeU: wrap(k.wrapS), AddressModeV: wrap(k.wrapT), AddressModeW: wrap(k.wrapR), MagFilter: wgpu.FilterModeNearest, MinFilter: wgpu.FilterModeNearest,
		MipmapFilter: wgpu.MipmapFilterModeNearest, LodMinClamp: min(max(k.minLOD, 0), 32), MaxAnisotropy: 1}
	d.LodMaxClamp = max(min(k.maxLOD, 32), d.LodMinClamp)
	if !k.nearest {
		if k.mag == LINEAR {
			d.MagFilter = wgpu.FilterModeLinear
		}
		if k.min == LINEAR || k.min == LINEAR_MIPMAP_NEAREST || k.min == LINEAR_MIPMAP_LINEAR {
			d.MinFilter = wgpu.FilterModeLinear
		}
		if k.min == NEAREST_MIPMAP_LINEAR || k.min == LINEAR_MIPMAP_LINEAR {
			d.MipmapFilter = wgpu.MipmapFilterModeLinear
		}
		if k.mag == LINEAR && k.min == LINEAR_MIPMAP_LINEAR && !k.shadow {
			d.MaxAnisotropy = uint16(k.anisotropy)
		}
	}
	if k.shadow {
		d.Compare = compareFuncs[k.compareFunc]
	}
	c.ids++
	s := &gpuSampler{id: c.ids}
	if !c.do("sampler", func() (err error) {
		s.Sampler, err = c.dev.TryCreateSampler(d)
		return err
	}) {
		return nil
	}
	c.samplers[k] = s
	return s
}

// dummyKey is the kind of a texture for samplers that have none.
type dummyKey struct {
	target uint32
	sample wgpu.TextureSampleType
}

func (c *Context) dummy(typ uint32) *Texture {
	st := samplerTypes[typ]
	k := dummyKey{st.target, st.sample}
	if t := c.dummies[k]; t != nil {
		return t
	}
	internal := map[wgpu.TextureSampleType]uint32{wgpu.TextureSampleTypeFloat: RGB8, wgpu.TextureSampleTypeSint: RGB8I, wgpu.TextureSampleTypeUint: RGB8UI, wgpu.TextureSampleTypeDepth: DEPTH_COMPONENT16}[st.sample]
	t := &Texture{target: st.target, samples: 1, sampling: defaultSampling()}
	d := 1
	if !c.allocate(t, c.format(internal, 0), 1, 1, d, 1) {
		return nil
	}
	c.clearTexels(t, 0, 0, t.layers())
	for i := range t.have {
		t.have[i] = 1
	}
	c.dummies[k] = t
	return t
}

// unpack returns pixels in memory as texels of the format, using the
// parameters for the layout, or fails, returning nil.
func (c *Context) unpack(what string, f *textureFormat, format, typ uint32, w, h, d int, data []byte) []byte {
	s := &c.pixels
	px := pixelBytes(format, typ)
	rowLen := w
	if s.rowLength > 0 {
		rowLen = s.rowLength
	}
	stride := (rowLen*px + s.alignment - 1) / s.alignment * s.alignment
	rows := h
	if s.imageHeight > 0 && d > 1 {
		rows = s.imageHeight
	}
	start := s.skipPixels*px + s.skipRows*stride
	if d > 1 {
		start += s.skipImages * stride * rows
	}
	if need := start + ((d-1)*rows+h-1)*stride + w*px; len(data) < need {
		c.fail(INVALID_OPERATION, "%s: %d bytes of the %d that are needed", what, len(data), need)
		return nil
	}
	data = data[start:]
	out := make([]byte, w*h*d*f.bytes)
	if f.depth {
		if f.gpu != wgpu.TextureFormatDepth16Unorm {
			return out // (see writeTexels)
		}
		read, _ := reader(typ, true)
		for i := range w * h * d {
			at := i/(w*h)*rows*stride + i/w%h*stride + i%w*px
			binary.LittleEndian.PutUint16(out[2*i:], uint16(read(data[at:])*65535+0.5))
		}
		return out
	}
	premultiply := s.premultiply && (format == RGBA || format == LUMINANCE_ALPHA)
	integer := f.comp.integer()
	comp, direct := componentOf(typ, integer)
	direct = direct && comp == f.comp && !premultiply && format != LUMINANCE && format != LUMINANCE_ALPHA && format != ALPHA
	n := channels(format)
	if typ == UNSIGNED_INT_2_10_10_10_REV && (f.comp == packed1010102 || f.comp == packed1010102ui) && !premultiply {
		direct, n = true, f.comps
	}
	bytes := typ == UNSIGNED_BYTE && f.comp == unorm8 && f.comps == 4
	read := readPixel(format, typ, integer)
	for z := range d {
		for y := range h {
			src := data[(z*rows+y)*stride:][:w*px]
			to := y
			if s.flipY {
				to = h - 1 - y
			}
			dst := out[(z*h+to)*w*f.bytes:][:w*f.bytes]
			switch {
			case direct && n == f.comps:
				copy(dst, src)
			case bytes && format == RGB:
				for x := range w {
					dst[4*x], dst[4*x+1], dst[4*x+2], dst[4*x+3] = src[3*x], src[3*x+1], src[3*x+2], 255
				}
			case bytes && format == RGBA && !f.noAlpha:
				copy(dst, src)
				if premultiply {
					premultiplyRow(dst)
				}
			default:
				for x := range w {
					v := read(src[x*px:])
					if premultiply {
						v[0], v[1], v[2] = v[0]*v[3], v[1]*v[3], v[2]*v[3]
					}
					if f.noAlpha {
						v[3] = 1
					}
					f.put(dst[x*f.bytes:], v)
				}
			}
		}
	}
	return out
}

func premultiplyRow(p []byte) {
	for i := 0; i+3 < len(p); i += 4 {
		if a := uint32(p[i+3]); a != 255 {
			for j := range 3 {
				p[i+j] = uint8((uint32(p[i+j])*a + 127) / 255)
			}
		}
	}
}

// imageTexels returns an image as texels of the format. Its first row,
// that at the top, is the first unless they are flipped, as WebGL has it.
func (c *Context) imageTexels(f *textureFormat, format uint32, img *Image) []byte {
	w, h := img.W, img.H
	out := make([]byte, w*h*f.bytes)
	plain := f.comp == unorm8 && f.comps == 4 && (format == RGBA || format == RGB || channels(format) == 0 || format == 0x8C40 || format == 0x8C42)
	var line []byte
	if !plain {
		line = make([]byte, 4*w)
	}
	read := readPixel(RGBA, UNSIGNED_BYTE, f.comp.integer())
	for y := range h {
		src := img.Pix[y*img.Stride:][:4*w]
		to := y
		if c.pixels.flipY {
			to = h - 1 - y
		}
		dst := out[to*w*f.bytes:][:w*f.bytes]
		px := dst
		if !plain {
			px = line
		}
		copy(px, src)
		if img.Premultiplied && !c.pixels.premultiply {
			unpremultiplyRow(px)
		} else if !img.Premultiplied && c.pixels.premultiply {
			premultiplyRow(px)
		}
		if plain {
			if f.noAlpha {
				for x := 3; x < len(px); x += 4 {
					px[x] = 255
				}
			}
			continue
		}
		for x := range w {
			v := read(line[4*x:])
			switch format {
			case LUMINANCE:
				v = [4]float64{v[0], v[0], v[0], 1}
			case LUMINANCE_ALPHA:
				v = [4]float64{v[0], v[0], v[0], v[3]}
			case ALPHA:
				v = [4]float64{3: v[3]}
			}
			if f.noAlpha {
				v[3] = 1
			}
			f.put(dst[x*f.bytes:], v)
		}
	}
	return out
}

func unpremultiplyRow(p []byte) {
	for i := 0; i+3 < len(p); i += 4 {
		if a := uint32(p[i+3]); a != 255 && a != 0 {
			for j := range 3 {
				p[i+j] = uint8(min((uint32(p[i+j])*255+a/2)/a, 255))
			}
		}
	}
}
