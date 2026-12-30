// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

//go:build !js

package script

import (
	"encoding/binary"
	"errors"
	"image"
	"math"

	"cogentcore.org/cogent/web/canvas2d"
	"github.com/dop251/goja"
	"github.com/oliverbestmann/webgpu/wgpu"
	"golang.org/x/net/html"
)

// The canvases that pages draw on with WebGPU. The texture of a canvas is
// on the device of the page, so what is drawn is copied from it to an image
// for the app after each task that draws, without waiting for the GPU: the
// image is shown when it is there (see [Options.Canvas]).

// gpuCanvas is a GPUCanvasContext.
type gpuCanvas struct {
	e *Engine

	// node is the canvas element, or nil for an OffscreenCanvas, and
	// obj the object of it.
	node *html.Node
	obj  *goja.Object

	// the configuration (none for no dev)
	dev    *gpuDevice
	format wgpu.TextureFormat
	usage  uint32
	views  []wgpu.TextureFormat
	opaque bool

	// gl is the context if it is for WebGL, for which flip is whether the
	// first row is that at the bottom, and straight whether the colors are
	// not premultiplied. The texture is that of the context.
	gl             *glContext
	flip, straight bool

	// tex is the texture that is drawn on, of the given size, and current
	// the one that the script has for it, until it is shown.
	tex     *wgpu.Texture
	w, h    int
	current *gpuTexture
	object  *goja.Object

	// copying is the number of copies of the texture on their way, of
	// which there are at most 2, and again whether another is needed then.
	copying int
	again   bool

	// frames is the number of copies made, and ready the image to show,
	// if any, that is of the frame of the number shown.
	frames, shown int
	ready         *image.RGBA
	buffers       []*wgpu.Buffer
}

// bytesPerPixel returns that of the formats of canvases.
func (c *gpuCanvas) bytesPerPixel() int {
	if c.format == wgpu.TextureFormatRGBA16Float {
		return 8
	}
	return 4
}

// size returns the size of the canvas.
func (c *gpuCanvas) size() (w, h int) {
	const most = 16384
	return min(most, max(1, int(c.obj.Get("width").ToInteger()))), min(most, max(1, int(c.obj.Get("height").ToInteger())))
}

// texture returns the texture to draw on, for the script.
func (c *gpuCanvas) texture() goja.Value {
	w, h := c.size()
	if c.object != nil && w == c.w && h == c.h {
		return c.object
	}
	d := c.dev
	if c.current != nil {
		c.current.destroyed = true
	}
	c.again = false
	usage := wgpu.TextureUsage(c.usage) | wgpu.TextureUsageCopySrc | wgpu.TextureUsageRenderAttachment
	if c.tex != nil && (w != c.w || h != c.h) {
		c.release()
	}
	c.w, c.h = w, h
	d.check("getCurrentTexture", func() (err error) {
		if c.tex == nil { // (which is transparent)
			c.tex, err = d.dev.TryCreateTexture(&wgpu.TextureDescriptor{Label: "canvas", Usage: usage, Dimension: wgpu.TextureDimension2D,
				Size: wgpu.Extent3D{Width: uint32(w), Height: uint32(h), DepthOrArrayLayers: 1}, Format: c.format, MipLevelCount: 1, SampleCount: 1, ViewFormats: c.views})
			if err != nil {
				c.tex = nil
			}
			return err
		}
		view, err := c.tex.TryCreateView(nil)
		if err != nil {
			return err
		}
		enc, err := d.dev.TryCreateCommandEncoder(nil)
		if err != nil {
			return err
		}
		pass, err := enc.TryBeginRenderPass(&wgpu.RenderPassDescriptor{ColorAttachments: []wgpu.RenderPassColorAttachment{{View: view, LoadOp: wgpu.LoadOpClear, StoreOp: wgpu.StoreOpStore}}})
		if err != nil {
			return err
		}
		if err := pass.TryEnd(); err != nil {
			return err
		}
		return c.submit(enc)
	})
	c.current = &gpuTexture{dev: d, tex: c.tex, size: wgpu.Extent3D{Width: uint32(w), Height: uint32(h), DepthOrArrayLayers: 1}, mips: 1, samples: 1, dimension: "2d", format: c.format, usage: c.usage}
	c.object = c.e.gpuObject("GPUTexture", c.current, gpuDesc{c.e, nil})
	return c.object
}

// submit runs the commands of the given encoder.
func (c *gpuCanvas) submit(enc *wgpu.CommandEncoder) error {
	cb, err := enc.TryFinish(nil)
	if err != nil {
		return err
	}
	c.dev.queue.Submit(cb)
	cb.Release()
	enc.Release()
	return nil
}

// release releases the texture, as another is needed.
func (c *gpuCanvas) release() {
	if c.current != nil {
		c.current.destroyed = true
	}
	c.current, c.object, c.again = nil, nil, false
	if c.tex != nil {
		c.tex.Destroy()
		c.tex = nil
	}
	c.buffers = nil
}

// stride returns the size of the rows of copies of the texture.
func (c *gpuCanvas) stride() int { return (c.w*c.bytesPerPixel() + 255) &^ 255 }

// copy starts a copy of the texture, which done is called with in another
// goroutine, or with nil if it failed. It returns whether it has started.
func (c *gpuCanvas) copy(done func(im *image.RGBA, buf *wgpu.Buffer)) bool {
	d := c.dev
	var buf *wgpu.Buffer
	if n := len(c.buffers); n > 0 {
		buf, c.buffers = c.buffers[n-1], c.buffers[:n-1]
	}
	finished := d.wait()
	w, h, stride, opaque, format := c.w, c.h, c.stride(), c.opaque, c.format
	size := stride * h
	ok := d.check("canvas", func() (err error) {
		if buf == nil {
			buf, err = d.dev.TryCreateBuffer(&wgpu.BufferDescriptor{Label: "canvas", Usage: wgpu.BufferUsageCopyDst | wgpu.BufferUsageMapRead, Size: uint64(size)})
			if err != nil {
				return err
			}
		}
		enc, err := d.dev.TryCreateCommandEncoder(nil)
		if err != nil {
			return err
		}
		err = enc.TryCopyTextureToBuffer(&wgpu.TexelCopyTextureInfo{Texture: c.tex, Aspect: wgpu.TextureAspectAll},
			&wgpu.TexelCopyBufferInfo{Buffer: buf, Layout: wgpu.TexelCopyBufferLayout{BytesPerRow: uint32(stride), RowsPerImage: uint32(h)}},
			&wgpu.Extent3D{Width: uint32(w), Height: uint32(h), DepthOrArrayLayers: 1})
		if err != nil {
			return err
		}
		if err := c.submit(enc); err != nil {
			return err
		}
		return buf.TryMapAsync(wgpu.MapModeRead, 0, uint64(size), func(status wgpu.MapAsyncStatus) {
			finished()
			go func() { // (not in the callback, in which the device is polled)
				if status != wgpu.MapAsyncStatusSuccess || d.closed.Load() {
					done(nil, nil)
					return
				}
				var im *image.RGBA
				if d.do(func() error {
					im = canvasPixels(buf.GetMappedRange(0, uint(size)), w, h, stride, format, opaque, c.flip, c.straight)
					return buf.TryUnmap()
				}) != nil {
					done(nil, nil)
					return
				}
				done(im, buf)
			}()
		})
	})
	if !ok {
		finished()
	}
	return ok
}

// canvasPixels returns the image of the given pixels of a texture, from
// their last row if flip is set, and premultiplied here if straight is.
func canvasPixels(px []byte, w, h, stride int, format wgpu.TextureFormat, opaque, flip, straight bool) *image.RGBA {
	im := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		row := y
		if flip {
			row = h - 1 - y
		}
		src, dst := px[row*stride:], im.Pix[y*im.Stride:][:w*4]
		switch format {
		case wgpu.TextureFormatBGRA8Unorm:
			src = src[:w*4]
			for x := 0; x < len(dst); x += 4 {
				dst[x], dst[x+1], dst[x+2], dst[x+3] = src[x+2], src[x+1], src[x], src[x+3]
			}
		case wgpu.TextureFormatRGBA16Float:
			for i := range dst {
				f := halfFloat(binary.LittleEndian.Uint16(src[i*2:]))
				dst[i] = uint8(min(max(f, 0), 1)*255 + 0.5) // (also for NaN)
			}
		default:
			copy(dst, src)
		}
		for x := 3; x < len(dst); x += 4 {
			if opaque {
				dst[x] = 255
				continue
			}
			// (the colors are premultiplied, so not more than the alpha)
			if a := dst[x]; a != 255 {
				if straight {
					for i := x - 3; i < x; i++ {
						dst[i] = uint8((uint32(dst[i])*uint32(a) + 127) / 255)
					}
					continue
				}
				dst[x-3], dst[x-2], dst[x-1] = min(dst[x-3], a), min(dst[x-2], a), min(dst[x-1], a)
			}
		}
	}
	return im
}

// halfFloat returns the given 16 bit float, with 0 for those not finite.
func halfFloat(b uint16) float32 {
	exp, frac := int(b>>10&31), float64(b&1023)
	v := 0.0
	switch exp {
	case 0:
		v = math.Ldexp(frac, -24)
	case 31:
		if frac == 0 {
			v = 65504
		}
	default:
		v = math.Ldexp(1024+frac, exp-25)
	}
	if b&0x8000 != 0 {
		v = -v
	}
	return float32(v)
}

// toHalf returns the 16 bit float of the given value from 0 to 1.
func toHalf(f float32) uint16 {
	if f <= 0 {
		return 0
	}
	frac, exp := math.Frexp(float64(f)) // f = frac * 2^exp, 0.5 <= frac < 1
	if exp < -13 {
		return uint16(math.Round(math.Ldexp(float64(f), 24)))
	}
	return uint16(exp+14)<<10 + uint16(math.Round((frac*2-1)*1024))
}

// present starts to show what was drawn on the canvas.
func (c *gpuCanvas) present() {
	const most = 2
	if c.copying >= most {
		c.again = true
		return
	}
	c.again = false
	c.frames++
	frame := c.frames
	size := c.stride() * c.h
	started := c.copy(func(im *image.RGBA, buf *wgpu.Buffer) {
		c.e.Post(func() { // (after which it is shown, by presentCanvases)
			c.copying--
			if im != nil && frame > c.shown {
				c.ready, c.shown = im, frame
			}
			if buf != nil && c.tex != nil && size == c.stride()*c.h {
				c.buffers = append(c.buffers, buf)
			}
			if c.again && c.tex != nil {
				c.present()
			}
		})
	})
	if started {
		c.copying++
	}
}

// presentGPUCanvases shows the canvases that were drawn on with WebGPU, and
// their images that have come, after each task.
func (e *Engine) presentGPUCanvases() {
	for _, c := range e.gpu.gl.contexts {
		if n := c.canvas.node; n != nil && e.opts.Canvas != nil && e.inDocument(n) {
			c.canvas.presentGL()
		} else {
			c.Flush()
		}
	}
	for n, c := range e.gpu.canvases {
		if c.current != nil && c.current.drawn && c.dev != nil {
			c.current.destroyed = true // (it is of this frame only)
			c.current, c.object = nil, nil
			if !c.dev.lost && e.opts.Canvas != nil && e.inDocument(n) {
				c.present()
			}
		}
		if im := c.ready; im != nil && e.opts.Canvas != nil && e.inDocument(n) {
			c.ready = nil
			e.opts.Canvas(n, im)
		}
	}
}

// snapshot returns the image of the canvas now, waiting for the GPU.
func (c *gpuCanvas) snapshot() *image.RGBA {
	w, h := c.size()
	if c.dev == nil || c.dev.lost || c.tex == nil || w != c.w || h != c.h {
		return image.NewRGBA(image.Rect(0, 0, w, h))
	}
	out := make(chan *image.RGBA, 1)
	if c.copy(func(im *image.RGBA, buf *wgpu.Buffer) { out <- im }) {
		c.dev.dev.Poll(true, nil)
		if im := <-out; im != nil {
			return im
		}
	}
	return image.NewRGBA(image.Rect(0, 0, w, h))
}

// gpuCanvasMethods defines the methods of GPUCanvasContext, and those of the
// images of canvases.
func (e *Engine) gpuCanvasMethods() {
	on := e.gpuMethods("GPUCanvasContext")
	// _init(id, canvas) makes the object the context of the given canvas.
	on("_init", func(this goja.Value, a gpuArgs) goja.Value {
		c := &gpuCanvas{e: e, node: e.nodes.node(int(a.at(0).ToInteger())), obj: a.at(1).ToObject(e.vm)}
		if c.node != nil {
			e.gpu.canvases[c.node] = c
		}
		e.setRef(this, c)
		return nil
	})
	on("_configure", func(this goja.Value, a gpuArgs) goja.Value {
		c, ds := gpuRef[*gpuCanvas](e, this), e.gpuDesc(a.at(0))
		d := gpuRef[*gpuDevice](e, ds.value("device"))
		format := gpuName[wgpu.TextureFormat](e, ds.value("format"))
		switch format {
		case wgpu.TextureFormatRGBA8Unorm, wgpu.TextureFormatBGRA8Unorm, wgpu.TextureFormatRGBA16Float:
		default:
			panic(e.vm.NewTypeError("%s is not a format of canvases", format.String()))
		}
		var views []wgpu.TextureFormat
		for _, v := range ds.list("viewFormats") {
			views = append(views, gpuName[wgpu.TextureFormat](e, v))
		}
		usage := ds.u32("usage", uint32(wgpu.TextureUsageRenderAttachment))
		if usage == 0 || usage >= uint32(wgpu.TextureUsageTransientAttachment) {
			d.raise("validation", "configure: invalid usage")
			return nil
		}
		c.release()
		c.dev, c.format, c.usage, c.views, c.opaque = d, format, usage, views, ds.str("alphaMode") != "premultiplied"
		return nil
	})
	on("unconfigure", func(this goja.Value, a gpuArgs) goja.Value {
		c := gpuRef[*gpuCanvas](e, this)
		c.release()
		c.dev = nil
		return nil
	})
	on("getCurrentTexture", func(this goja.Value, a gpuArgs) goja.Value {
		c := gpuRef[*gpuCanvas](e, this)
		if c.dev == nil {
			e.throwDOM("InvalidStateError", "the context is not configured")
		}
		return c.texture()
	})
	// _snapshot(object) makes the object an image of the canvas.
	on("_snapshot", func(this goja.Value, a gpuArgs) goja.Value {
		return e.setRef(a.at(0), canvas2d.NewImage(gpuRef[*gpuCanvas](e, this).snapshot()))
	})
}

// gpuCopyImage does copyExternalImageToTexture, for the arguments of
// _copyImage.
func (e *Engine) gpuCopyImage(d *gpuDevice, a gpuArgs) {
	const what = "copyExternalImageToTexture"
	var im *canvas2d.Image
	switch x := e.refOf(a.at(0)).(type) {
	case *canvas2d.Image:
		im = x
	case *context2D:
		im = x.AsImage(false)
	}
	if im == nil {
		e.throwDOM("InvalidStateError", "the source has no image")
	}
	if im.Tainted {
		e.throwDOM("SecurityError", "the image is of another origin")
	}
	at := image.Pt(int(a.u32(1, 0)), int(a.u32(2, 0)))
	flip := a.at(3).ToBoolean()
	dst, t := e.gpuTextureInfo(a.at(4))
	premultiplied := e.gpuDesc(a.at(4)).flag("premultipliedAlpha")
	size := e.gpuExtent(a.at(5))
	w, h := int(size.Width), int(size.Height)
	r := image.Rectangle{at, at.Add(image.Pt(w, h))}
	if !r.In(image.Rectangle{Max: im.RGBA.Rect.Size()}) || size.DepthOrArrayLayers > 1 {
		e.throwDOM("OperationError", "the size is more than that of the source")
	}
	if !t.usable() {
		d.raise("validation", what+": the texture is invalid or destroyed")
		return
	}
	if r.Empty() || size.DepthOrArrayLayers == 0 {
		return
	}
	px, bpp, err := imageTexels(im.RGBA, r.Add(im.RGBA.Rect.Min), t.format, flip, premultiplied)
	if err != nil {
		d.raise("validation", what+": "+err.Error())
		return
	}
	d.check(what, func() error {
		return d.queue.TryWriteTexture(dst, px, &wgpu.TexelCopyBufferLayout{BytesPerRow: uint32(w * bpp), RowsPerImage: uint32(h)}, &size)
	})
}

// imageTexels returns the pixels of the given part of an image in the given
// format of textures, and their size, from the last row if flip is set.
func imageTexels(im *image.RGBA, r image.Rectangle, format wgpu.TextureFormat, flip, premultiplied bool) (px []byte, bpp int, err error) {
	switch format {
	case wgpu.TextureFormatRGBA8Unorm, wgpu.TextureFormatRGBA8UnormSrgb, wgpu.TextureFormatBGRA8Unorm, wgpu.TextureFormatBGRA8UnormSrgb:
		bpp = 4
	case wgpu.TextureFormatRGBA16Float:
		bpp = 8
	case wgpu.TextureFormatRGBA32Float:
		bpp = 16
	case wgpu.TextureFormatRG8Unorm:
		bpp = 2
	case wgpu.TextureFormatR8Unorm:
		bpp = 1
	default:
		return nil, 0, errors.New("images cannot be copied to the format " + format.String())
	}
	w, h := r.Dx(), r.Dy()
	px = make([]byte, w*h*bpp)
	var row = make([]byte, w*4)
	for y := range h {
		sy := y
		if flip {
			sy = h - 1 - y
		}
		copy(row, im.Pix[im.PixOffset(r.Min.X, r.Min.Y+sy):])
		if !premultiplied {
			for x := 0; x < len(row); x += 4 {
				if a := uint32(row[x+3]); a != 0 && a != 255 {
					for i := range 3 {
						row[x+i] = uint8(min(255, (uint32(row[x+i])*255+a/2)/a))
					}
				}
			}
		}
		out := px[y*w*bpp:][:w*bpp]
		switch format {
		case wgpu.TextureFormatRGBA8Unorm, wgpu.TextureFormatRGBA8UnormSrgb:
			copy(out, row)
		case wgpu.TextureFormatBGRA8Unorm, wgpu.TextureFormatBGRA8UnormSrgb:
			for x := 0; x < len(row); x += 4 {
				out[x], out[x+1], out[x+2], out[x+3] = row[x+2], row[x+1], row[x], row[x+3]
			}
		case wgpu.TextureFormatRGBA16Float:
			for i, v := range row {
				binary.LittleEndian.PutUint16(out[i*2:], toHalf(float32(v)/255))
			}
		case wgpu.TextureFormatRGBA32Float:
			for i, v := range row {
				binary.LittleEndian.PutUint32(out[i*4:], math.Float32bits(float32(v)/255))
			}
		default:
			for x := range w {
				copy(out[x*bpp:][:bpp], row[x*4:])
			}
		}
	}
	return px, bpp, nil
}
