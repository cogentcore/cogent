// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

//go:build !js

package webgl

import (
	"image"

	"github.com/oliverbestmann/webgpu/wgpu"
)

// attachment is an image that is drawn to: that of a level and a layer of
// a texture.
type attachment struct {
	tex          *Texture
	level, layer int

	// rb is the renderbuffer that has the texture, if any, and target what
	// it was attached with otherwise.
	rb     *Renderbuffer
	target uint32

	// resolve is the texture for the result of samples, for the canvas.
	resolve *Texture
}

// Renderbuffer is a renderbuffer.
type Renderbuffer struct {
	Handle
	tex  *Texture // or nil if it has no size
	made bool
}

// Framebuffer is a framebuffer object.
type Framebuffer struct {
	Handle
	color          [maxAttachments]attachment
	depth, stencil attachment
	draw           [maxAttachments]bool // the attachments that are drawn to
	read           int                  // or -1
	bound          bool

	// target is what is drawn to, as of gen.
	target *target
	gen    uint64
}

// colorTarget is a color attachment of a [target].
type colorTarget struct {
	tex, resolved *Texture
	level, layer  int
	view, resolve *textureView
	draw          bool
}

// target is what is drawn to. It has no pointers but those that are
// compared, as an equal one is the same.
type target struct {
	canvas     bool
	w, h       int
	samples    int
	colors     [maxAttachments]colorTarget
	n          int // of colors
	depth      *Texture
	depthLevel int
	depthLayer int
	depthView  *textureView
}

// defaultFramebuffer is that of the canvas. If it has samples, color is
// drawn to and display has their result; otherwise they are the same.
type defaultFramebuffer struct {
	color, display, depth *Texture
	target                *target

	// fresh is whether it is to be cleared before it is used, resized
	// whether the size of the canvas may be another, and drawn whether it
	// changed since it was shown.
	fresh, resized, drawn bool
}

// CreateFramebuffer returns a new framebuffer.
func (c *Context) CreateFramebuffer() *Framebuffer {
	return &Framebuffer{Handle: c.handle(), draw: [maxAttachments]bool{true}}
}

// DeleteFramebuffer deletes a framebuffer.
func (c *Context) DeleteFramebuffer(fb *Framebuffer) {
	if fb == nil {
		return
	}
	fb.deleted = true
	if c.drawFB == fb {
		c.drawFB = nil
	}
	if c.readFB == fb {
		c.readFB = nil
	}
}

// BindFramebuffer sets the framebuffer for drawing, reading or both; nil
// is that of the canvas.
func (c *Context) BindFramebuffer(target uint32, fb *Framebuffer) {
	if fb != nil && fb.deleted {
		c.fail(INVALID_OPERATION, "bindFramebuffer: it is deleted")
		return
	}
	switch {
	case target == FRAMEBUFFER:
		c.drawFB, c.readFB = fb, fb
	case target == DRAW_FRAMEBUFFER && c.opts.Version == 2:
		c.drawFB = fb
	case target == READ_FRAMEBUFFER && c.opts.Version == 2:
		c.readFB = fb
	default:
		c.fail(INVALID_ENUM, "bindFramebuffer: 0x%X", target)
		return
	}
	if fb != nil {
		fb.bound = true
	}
}

// boundFramebuffer returns the one for the target, or fails if it is that
// of the canvas.
func (c *Context) boundFramebuffer(what string, target uint32) *Framebuffer {
	fb := c.drawFB
	switch target {
	case FRAMEBUFFER, DRAW_FRAMEBUFFER:
	case READ_FRAMEBUFFER:
		fb = c.readFB
	default:
		c.fail(INVALID_ENUM, "%s: 0x%X", what, target)
		return nil
	}
	if fb == nil {
		c.fail(INVALID_OPERATION, "%s: no framebuffer is bound", what)
	}
	return fb
}

// detach removes the attachments for which is returns true.
func (fb *Framebuffer) detach(is func(a *attachment) bool) {
	for i := range fb.color {
		if is(&fb.color[i]) {
			fb.color[i] = attachment{}
		}
	}
	if is(&fb.depth) {
		fb.depth = attachment{}
	}
	if is(&fb.stencil) {
		fb.stencil = attachment{}
	}
}

func (c *Context) attach(what string, target, point uint32, a attachment) {
	fb := c.boundFramebuffer(what, target)
	if fb == nil {
		return
	}
	switch {
	case point >= COLOR_ATTACHMENT0 && point < COLOR_ATTACHMENT0+maxAttachments:
		fb.color[point-COLOR_ATTACHMENT0] = a
	case point == DEPTH_ATTACHMENT:
		fb.depth = a
	case point == STENCIL_ATTACHMENT:
		fb.stencil = a
	case point == DEPTH_STENCIL_ATTACHMENT:
		fb.depth, fb.stencil = a, a
	default:
		c.fail(INVALID_ENUM, "%s: 0x%X", what, point)
		return
	}
	c.gen++
}

// FramebufferTexture attaches an image of a texture, or none if t is nil.
// The target of the texture may be a face of a cube map; otherwise layer is
// that of an array.
func (c *Context) FramebufferTexture(target, point, texTarget uint32, t *Texture, level, layer int) {
	const what = "framebufferTexture"
	if t == nil {
		c.attach(what, target, point, attachment{})
		return
	}
	if texTarget >= TEXTURE_CUBE_MAP_POSITIVE_X && texTarget <= TEXTURE_CUBE_MAP_NEGATIVE_Z {
		layer = int(texTarget - TEXTURE_CUBE_MAP_POSITIVE_X)
	}
	if t.target == 0 || level < 0 || layer < 0 {
		c.fail(INVALID_OPERATION, "%s: the texture was never bound, or level %d, layer %d", what, level, layer)
		return
	}
	c.attach(what, target, point, attachment{tex: t, level: level, layer: layer, target: texTarget})
}

// FramebufferRenderbuffer attaches a renderbuffer, or none if it is nil.
func (c *Context) FramebufferRenderbuffer(target, point uint32, rb *Renderbuffer) {
	c.attach("framebufferRenderbuffer", target, point, attachment{rb: rb})
}

// CreateRenderbuffer returns a new renderbuffer.
func (c *Context) CreateRenderbuffer() *Renderbuffer { return &Renderbuffer{Handle: c.handle()} }

// DeleteRenderbuffer deletes a renderbuffer.
func (c *Context) DeleteRenderbuffer(rb *Renderbuffer) {
	if rb == nil || rb.deleted {
		return
	}
	rb.deleted = true
	if c.renderbuffer == rb {
		c.renderbuffer = nil
	}
	for _, fb := range []*Framebuffer{c.drawFB, c.readFB} {
		if fb != nil {
			fb.detach(func(a *attachment) bool { return a.rb == rb })
		}
	}
	c.gen++
	if rb.tex != nil {
		c.drop(rb.tex)
	}
}

// BindRenderbuffer binds a renderbuffer.
func (c *Context) BindRenderbuffer(rb *Renderbuffer) {
	if rb != nil {
		if rb.deleted {
			c.fail(INVALID_OPERATION, "bindRenderbuffer: it is deleted")
			return
		}
		rb.made = true
	}
	c.renderbuffer = rb
}

// RenderbufferStorage sets the size of the renderbuffer, with the given
// number of samples or more, or none for 0.
func (c *Context) RenderbufferStorage(samples int, internal uint32, w, h int) {
	const what = "renderbufferStorage"
	rb := c.renderbuffer
	if rb == nil {
		c.fail(INVALID_OPERATION, "%s: none is bound", what)
		return
	}
	f := c.format(internal, 0)
	if f == nil || !f.render {
		c.fail(INVALID_ENUM, "%s: the format 0x%X", what, internal)
		return
	}
	if w < 0 || h < 0 || samples < 0 {
		c.fail(INVALID_VALUE, "%s: %d by %d, %d samples", what, w, h, samples)
		return
	}
	t := rb.tex
	if t == nil {
		t = &Texture{target: TEXTURE_2D}
		rb.tex = t
	}
	n := 1
	if samples > 1 {
		n = 4
	}
	if w == 0 || h == 0 {
		c.drop(t)
		return
	}
	if t.gpu != nil && t.f == f && t.w == w && t.h == h && t.samples == n {
		t.internal = internal
		return // (what is in it is undefined)
	}
	t.samples = n
	if c.allocate(t, f, w, h, 1, 1) {
		t.internal = internal
		if f.noAlpha {
			c.clearTexels(t, 0, 0, 1)
		}
	}
}

// RenderbufferParameter returns a parameter of the renderbuffer.
func (c *Context) RenderbufferParameter(p uint32) any {
	const what = "getRenderbufferParameter"
	rb := c.renderbuffer
	if rb == nil {
		c.fail(INVALID_OPERATION, "%s: none is bound", what)
		return nil
	}
	t := rb.tex
	if t == nil || t.f == nil {
		if p == RENDERBUFFER_INTERNAL_FORMAT {
			return uint32(RGBA4)
		}
		return 0
	}
	switch p {
	case RENDERBUFFER_WIDTH:
		return t.w
	case RENDERBUFFER_HEIGHT:
		return t.h
	case RENDERBUFFER_INTERNAL_FORMAT:
		return t.internal
	case RENDERBUFFER_SAMPLES:
		if t.samples == 1 {
			return 0
		}
		return t.samples
	case RENDERBUFFER_RED_SIZE, RENDERBUFFER_GREEN_SIZE, RENDERBUFFER_BLUE_SIZE, RENDERBUFFER_ALPHA_SIZE:
		return t.f.bitsOf(int(p - RENDERBUFFER_RED_SIZE))
	case RENDERBUFFER_DEPTH_SIZE:
		return t.f.bitsOf(4)
	case RENDERBUFFER_STENCIL_SIZE:
		return t.f.bitsOf(5)
	}
	c.fail(INVALID_ENUM, "%s: 0x%X", what, p)
	return nil
}

// bitsOf returns the bits of a component: red, green, blue, alpha, depth
// and stencil.
func (f *textureFormat) bitsOf(i int) int {
	switch {
	case i == 4 && f.depth:
		if f.gpu == wgpu.TextureFormatDepth16Unorm {
			return 16
		}
		return 24
	case i == 5 && f.stencil:
		return 8
	case i >= f.comps || (i == 3 && f.noAlpha):
		return 0
	case f.comp == packed1010102 || f.comp == packed1010102ui:
		return []int{10, 10, 10, 2}[i]
	}
	return 8 * f.comp.bytes()
}

// image returns the texture of an attachment, or nil if there is none.
func (a *attachment) image() *Texture {
	if a.rb != nil {
		return a.rb.tex
	}
	return a.tex
}

// makeTarget returns what a framebuffer draws to, or nil with why it
// cannot be.
func (c *Context) makeTarget(fb *Framebuffer) (*target, uint32) {
	t := &target{}
	status := uint32(FRAMEBUFFER_COMPLETE)
	add := func(a *attachment, depth, stencil bool) (*Texture, *textureView) {
		tex := a.image()
		if tex == nil || tex.gpu == nil || a.level >= tex.levels || (a.rb == nil && a.layer >= tex.layers()) || !tex.f.render || tex.target == TEXTURE_3D ||
			(depth && !tex.f.depth) || (stencil && !tex.f.stencil) || (!depth && !stencil && (tex.f.depth || tex.f.stencil)) {
			status = FRAMEBUFFER_INCOMPLETE_ATTACHMENT
			if tex != nil && tex.target == TEXTURE_3D {
				status = FRAMEBUFFER_UNSUPPORTED
			}
			return nil, nil
		}
		w, h, _ := tex.size(a.level)
		switch {
		case t.w == 0:
			t.w, t.h, t.samples = w, h, tex.samples
		case t.w != w || t.h != h:
			status = FRAMEBUFFER_INCOMPLETE_DIMENSIONS
			return nil, nil
		case t.samples != tex.samples:
			status = FRAMEBUFFER_INCOMPLETE_MULTISAMPLE
			return nil, nil
		}
		v := c.layerView(tex, a.level, a.layer, wgpu.TextureAspectAll)
		if v == nil {
			status = FRAMEBUFFER_UNSUPPORTED
		}
		return tex, v
	}
	for i := range fb.color {
		a := &fb.color[i]
		if a.tex == nil && a.rb == nil {
			continue
		}
		tex, v := add(a, false, false)
		if v == nil {
			return nil, status
		}
		t.colors[i] = colorTarget{tex: tex, level: a.level, layer: a.layer, view: v, draw: fb.draw[i]}
		t.n = i + 1
	}
	d, s := &fb.depth, &fb.stencil
	hasD, hasS := d.tex != nil || d.rb != nil, s.tex != nil || s.rb != nil
	if hasD && hasS && (d.image() != s.image() || d.level != s.level || d.layer != s.layer) {
		return nil, FRAMEBUFFER_UNSUPPORTED
	}
	if hasD || hasS {
		a := d
		if !hasD {
			a = s
		}
		tex, v := add(a, hasD, hasS)
		if v == nil {
			return nil, status
		}
		t.depth, t.depthView, t.depthLevel, t.depthLayer = tex, v, a.level, a.layer
	}
	if t.w == 0 {
		return nil, FRAMEBUFFER_INCOMPLETE_MISSING_ATTACHMENT
	}
	return t, status
}

// targetOf returns what the framebuffer draws to, or nil if it is not
// complete.
func (c *Context) targetOf(fb *Framebuffer) (*target, uint32) {
	if fb == nil {
		if t := c.canvasTarget(); t != nil {
			return t, FRAMEBUFFER_COMPLETE
		}
		return nil, FRAMEBUFFER_UNSUPPORTED
	}
	if fb.target != nil && fb.gen == c.gen {
		return fb.target, FRAMEBUFFER_COMPLETE
	}
	t, status := c.makeTarget(fb)
	if t == nil {
		return nil, status
	}
	if fb.target == nil || *fb.target != *t {
		fb.target = t
	}
	fb.gen = c.gen
	return fb.target, status
}

// currentTarget returns what is drawn to, or fails, returning nil.
func (c *Context) currentTarget(what string) *target {
	t, status := c.targetOf(c.drawFB)
	if t == nil {
		c.fail(INVALID_FRAMEBUFFER_OPERATION, "%s: the framebuffer is not complete: 0x%X", what, status)
	}
	return t
}

// CheckFramebufferStatus returns the status of a framebuffer.
func (c *Context) CheckFramebufferStatus(target uint32) uint32 {
	fb := c.drawFB
	if target == READ_FRAMEBUFFER {
		fb = c.readFB
	}
	_, status := c.targetOf(fb)
	return status
}

// Resized tells the context that the size of the canvas was set, which
// clears it.
func (c *Context) Resized() { c.def.resized = true }

// canvasTarget returns the target for the canvas, making its images if
// that has another size.
func (c *Context) canvasTarget() *target {
	d := &c.def
	if d.target != nil && !d.resized {
		return d.target
	}
	d.resized = false
	w, h := c.opts.Size()
	most := int(c.limits.MaxTextureDimension2D)
	w, h = min(max(w, 1), most), min(max(h, 1), most)
	d.fresh, d.drawn = true, true
	if d.target != nil && d.target.w == w && d.target.h == h {
		return d.target
	}
	d.target = nil
	at := c.opts.Attributes
	f := sizedFormats[RGBA8]
	if !at.Alpha {
		f = sizedFormats[RGB8]
	}
	image := func(t **Texture, f *textureFormat, samples int) bool {
		if *t == nil {
			*t = &Texture{target: TEXTURE_2D, samples: samples}
		}
		return c.allocate(*t, f, w, h, 1, 1)
	}
	if !image(&d.display, f, 1) {
		return nil
	}
	t := &target{canvas: true, w: w, h: h, samples: 1, n: 1}
	d.color = d.display
	view := c.layerView(d.display, 0, 0, wgpu.TextureAspectAll)
	t.colors[0] = colorTarget{tex: d.display, view: view, draw: true}
	if at.Antialias {
		if d.color == d.display {
			d.color = nil
		}
		if !image(&d.color, f, 4) {
			return nil
		}
		t.samples = 4
		t.colors[0] = colorTarget{tex: d.color, view: c.layerView(d.color, 0, 0, wgpu.TextureAspectAll), resolved: d.display, resolve: view, draw: true}
	}
	if at.Depth || at.Stencil {
		df := sizedFormats[DEPTH_COMPONENT24]
		if at.Stencil {
			df = sizedFormats[DEPTH24_STENCIL8]
		}
		if !image(&d.depth, df, t.samples) {
			return nil
		}
		t.depth, t.depthView = d.depth, c.layerView(d.depth, 0, 0, wgpu.TextureAspectAll)
	}
	d.target = t
	return t
}

// DrawingBufferSize returns the size of the images of the canvas.
func (c *Context) DrawingBufferSize() (w, h int) {
	if t := c.canvasTarget(); t != nil {
		return t.w, t.h
	}
	return 0, 0
}

// Present returns the image for the canvas, from the bottom row, if it has
// changed since the last call, or if always. Unless the drawing buffer is
// preserved, or it is not for showing, it is cleared before it is next
// drawn to.
func (c *Context) Present(always bool) *wgpu.Texture {
	c.Flush()
	d := &c.def
	if always {
		if c.canvasTarget() == nil {
			return nil
		}
		if d.fresh && d.drawn {
			c.begin(d.target)
			c.Flush()
		}
		return d.display.gpu
	}
	if d.target != nil && d.resized {
		c.canvasTarget()
	}
	if d.target == nil || !d.drawn {
		return nil
	}
	if d.fresh {
		c.begin(d.target)
		c.Flush()
	}
	d.drawn = false
	d.fresh = !c.opts.Attributes.PreserveDrawingBuffer
	return d.display.gpu
}

// DrawBuffers sets the attachments that are drawn to.
func (c *Context) DrawBuffers(bufs []uint32) {
	const what = "drawBuffers"
	fb := c.drawFB
	if fb == nil {
		if len(bufs) != 1 || (bufs[0] != BACK && bufs[0] != NONE) {
			c.fail(INVALID_OPERATION, "%s: the canvas has only BACK", what)
			return
		}
		if t := c.canvasTarget(); t != nil {
			t.colors[0].draw = bufs[0] == BACK
		}
		return
	}
	var draw [maxAttachments]bool
	for i, b := range bufs {
		switch {
		case b == NONE:
		case i < maxAttachments && b == COLOR_ATTACHMENT0+uint32(i):
			draw[i] = true
		default:
			c.fail(INVALID_OPERATION, "%s: 0x%X at %d", what, b, i)
			return
		}
	}
	fb.draw = draw
	c.gen++
}

// ReadBuffer sets the attachment that is read from.
func (c *Context) ReadBuffer(b uint32) {
	fb := c.readFB
	switch {
	case fb == nil:
		if b != BACK && b != NONE {
			c.fail(INVALID_OPERATION, "readBuffer: the canvas has only BACK")
		}
	case b == NONE:
		fb.read = -1
	case b >= COLOR_ATTACHMENT0 && b < COLOR_ATTACHMENT0+maxAttachments:
		fb.read = int(b - COLOR_ATTACHMENT0)
	default:
		c.fail(INVALID_ENUM, "readBuffer: 0x%X", b)
	}
}

// readSource returns the image that is read from, or fails, returning nil.
func (c *Context) readSource(what string) *attachment {
	t, status := c.targetOf(c.readFB)
	if t == nil {
		c.fail(INVALID_FRAMEBUFFER_OPERATION, "%s: the framebuffer is not complete: 0x%X", what, status)
		return nil
	}
	if c.readFB == nil {
		if c.def.fresh && c.def.drawn {
			c.begin(t) // (which clears it)
		}
		return &attachment{tex: c.def.display}
	}
	i := c.readFB.read
	if i < 0 || t.colors[i].tex == nil {
		c.fail(INVALID_OPERATION, "%s: there is no color to read", what)
		return nil
	}
	return &attachment{tex: t.colors[i].tex, level: t.colors[i].level, layer: t.colors[i].layer}
}

// readTexels returns texels of an image, in rows without any space.
func (c *Context) readTexels(a *attachment, x, y, w, h int) []byte {
	if a.tex.samples > 1 {
		c.fail(INVALID_OPERATION, "the framebuffer has samples, which cannot be read")
		return nil
	}
	return c.readback(a.tex, a.level, x, y, a.layer, w, h, 1)
}

// readLevel returns the texels of a level, with the given number of layers.
func (c *Context) readLevel(t *Texture, level, layer, depth int) []byte {
	w, h, _ := t.size(level)
	return c.readback(t, level, 0, 0, layer, w, h, depth)
}

func (c *Context) readback(t *Texture, level, x, y, z, w, h, d int) []byte {
	c.Flush()
	row := w * t.f.bytes
	stride := (row + 255) &^ 255
	size := uint64(stride * h * d)
	out := make([]byte, row*h*d)
	if !c.do("reading pixels", func() error {
		buf, err := c.dev.TryCreateBuffer(&wgpu.BufferDescriptor{Size: size, Usage: wgpu.BufferUsageCopyDst | wgpu.BufferUsageMapRead})
		if err != nil {
			return err
		}
		defer buf.Destroy()
		if err := c.encode(func(enc *wgpu.CommandEncoder) error {
			return enc.TryCopyTextureToBuffer(&wgpu.TexelCopyTextureInfo{Texture: t.gpu, MipLevel: uint32(level), Origin: wgpu.Origin3D{X: uint32(x), Y: uint32(y), Z: uint32(z)}},
				&wgpu.TexelCopyBufferInfo{Buffer: buf, Layout: wgpu.TexelCopyBufferLayout{BytesPerRow: uint32(stride), RowsPerImage: uint32(h)}}, &wgpu.Extent3D{Width: uint32(w), Height: uint32(h), DepthOrArrayLayers: uint32(d)})
		}); err != nil {
			return err
		}
		mapped := false
		if err := buf.TryMapAsync(wgpu.MapModeRead, 0, size, func(s wgpu.MapAsyncStatus) { mapped = s == wgpu.MapAsyncStatusSuccess }); err != nil {
			return err
		}
		c.dev.Poll(true, nil)
		if !mapped {
			return errNotMapped
		}
		src := buf.GetMappedRange(0, uint(size))
		for i := range h * d {
			copy(out[i*row:][:row], src[i*stride:])
		}
		return buf.TryUnmap()
	}) {
		return nil
	}
	return out
}

type constError string

func (e constError) Error() string { return string(e) }

const errNotMapped = constError("the pixels were not read")

// ReadPixels copies pixels of the framebuffer to dst, in the given format.
func (c *Context) ReadPixels(x, y, w, h int, format, typ uint32, dst []byte) {
	const what = "readPixels"
	src := c.readSource(what)
	if src == nil {
		return
	}
	f := src.tex.f
	px := pixelBytes(format, typ)
	comp, ok := componentOf(typ, f.comp.integer())
	packed := typ == UNSIGNED_INT_2_10_10_10_REV && f.bytes == 4 && f.comps == 4 && f.comp != unorm8
	if px == 0 || (!ok && !packed) || format == LUMINANCE || format == LUMINANCE_ALPHA || format == ALPHA {
		c.fail(INVALID_OPERATION, "%s: the format 0x%X with type 0x%X", what, format, typ)
		return
	}
	s := &c.pixels
	rowLen := w
	if s.packRowLength > 0 {
		rowLen = s.packRowLength
	}
	stride := (rowLen*px + s.packAlignment - 1) / s.packAlignment * s.packAlignment
	start := s.packSkipPixels*px + s.packSkipRows*stride
	if w < 0 || h < 0 {
		c.fail(INVALID_VALUE, "%s: %d by %d", what, w, h)
		return
	}
	if w == 0 || h == 0 {
		return
	}
	if need := start + (h-1)*stride + w*px; len(dst) < need {
		c.fail(INVALID_OPERATION, "%s: %d bytes of the %d that are needed", what, len(dst), need)
		return
	}
	fw, fh, _ := src.tex.size(src.level)
	x0, y0, x1, y1 := max(x, 0), max(y, 0), min(x+w, fw), min(y+h, fh)
	if x0 >= x1 || y0 >= y1 {
		return
	}
	texels := c.readTexels(src, x0, y0, x1-x0, y1-y0)
	if texels == nil {
		return
	}
	n := channels(format)
	row := (x1 - x0) * f.bytes
	same := packed || (comp == f.comp && n == f.comps)
	size := comp.bytes()
	for r := range y1 - y0 {
		from := texels[r*row:][:row]
		to := dst[start+(y0-y+r)*stride+(x0-x)*px:]
		if same {
			copy(to, from)
			continue
		}
		for i := range x1 - x0 {
			v := f.get(from[i*f.bytes:])
			for j := range n {
				comp.put(to[i*px+j*size:], v[j])
			}
		}
	}
}

// Image returns the image of the canvas, premultiplied and from the top.
func (c *Context) Image() *image.RGBA {
	if c.Present(true) == nil {
		return nil
	}
	t := c.def.display
	px := c.readback(t, 0, 0, 0, 0, t.w, t.h, 1)
	if px == nil {
		return nil
	}
	img := image.NewRGBA(image.Rect(0, 0, t.w, t.h))
	for y := range t.h {
		copy(img.Pix[y*img.Stride:][:4*t.w], px[(t.h-1-y)*4*t.w:])
	}
	if at := c.opts.Attributes; at.Alpha && !at.PremultipliedAlpha {
		premultiplyRow(img.Pix)
	}
	return img
}

// AttachmentParameter returns a parameter of an attachment.
func (c *Context) AttachmentParameter(target, point, p uint32) any {
	const what = "getFramebufferAttachmentParameter"
	fb := c.drawFB
	if target == READ_FRAMEBUFFER {
		fb = c.readFB
	}
	var a *attachment
	if fb == nil {
		if c.opts.Version == 1 || c.canvasTarget() == nil {
			c.fail(INVALID_OPERATION, "%s: no framebuffer is bound", what)
			return nil
		}
		a = &attachment{tex: c.def.display}
		if point == DEPTH || point == STENCIL {
			a.tex = c.def.depth
		}
	} else {
		switch {
		case point >= COLOR_ATTACHMENT0 && point < COLOR_ATTACHMENT0+maxAttachments:
			a = &fb.color[point-COLOR_ATTACHMENT0]
		case point == DEPTH_ATTACHMENT, point == DEPTH_STENCIL_ATTACHMENT:
			a = &fb.depth
		case point == STENCIL_ATTACHMENT:
			a = &fb.stencil
		default:
			c.fail(INVALID_ENUM, "%s: 0x%X", what, point)
			return nil
		}
	}
	t := a.image()
	switch {
	case p == FRAMEBUFFER_ATTACHMENT_OBJECT_TYPE:
		switch {
		case fb == nil:
			return uint32(FRAMEBUFFER_DEFAULT)
		case a.rb != nil:
			return uint32(RENDERBUFFER)
		case a.tex != nil:
			return uint32(TEXTURE)
		}
		return uint32(NONE)
	case p == FRAMEBUFFER_ATTACHMENT_OBJECT_NAME:
		if a.rb != nil {
			return a.rb
		}
		if a.tex != nil && fb != nil {
			return a.tex
		}
		return nil
	case t == nil:
		c.fail(INVALID_ENUM, "%s: nothing is attached", what)
		return nil
	case p == FRAMEBUFFER_ATTACHMENT_TEXTURE_LEVEL:
		return a.level
	case p == FRAMEBUFFER_ATTACHMENT_TEXTURE_CUBE_MAP_FACE:
		if t.target == TEXTURE_CUBE_MAP {
			return a.target
		}
		return 0
	case p == FRAMEBUFFER_ATTACHMENT_TEXTURE_LAYER:
		return a.layer
	case t.f == nil:
		return 0
	case p == FRAMEBUFFER_ATTACHMENT_COLOR_ENCODING:
		if t.f.gpu == wgpu.TextureFormatRGBA8UnormSrgb {
			return uint32(SRGB)
		}
		return uint32(LINEAR)
	case p == FRAMEBUFFER_ATTACHMENT_COMPONENT_TYPE:
		switch {
		case t.f.sample == wgpu.TextureSampleTypeSint:
			return uint32(INT)
		case t.f.sample == wgpu.TextureSampleTypeUint:
			return uint32(UNSIGNED_INT)
		case t.f.comp == float16s || t.f.comp == float32s:
			return uint32(FLOAT)
		}
		return uint32(UNSIGNED_NORMALIZED)
	case p >= FRAMEBUFFER_ATTACHMENT_RED_SIZE && p <= FRAMEBUFFER_ATTACHMENT_STENCIL_SIZE:
		return t.f.bitsOf(int(p - FRAMEBUFFER_ATTACHMENT_RED_SIZE))
	}
	c.fail(INVALID_ENUM, "%s: 0x%X", what, p)
	return nil
}
