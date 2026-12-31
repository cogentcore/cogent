// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

//go:build !js

package script

import (
	_ "embed"
	"image"
	"log/slog"
	"slices"
	"strconv"
	"unsafe"

	"cogentcore.org/cogent/web/canvas2d"
	"cogentcore.org/cogent/web/glsl"
	"cogentcore.org/cogent/web/webgl"
	"github.com/dop251/goja"
	"github.com/oliverbestmann/webgpu/wgpu"
	"golang.org/x/net/html"
)

// WebGL 1 and 2 for the scripts of pages, which the webgl package does with
// WebGPU. The contexts of a page have one device, and are shown as those of
// WebGPU are (see [gpuCanvas]). The classes are in webgl.js, with their
// methods from here: the functions of this file take the arguments of the
// methods of WebGL, which are documented there.

//go:embed webgl.js
var webglSource string

// glState has the WebGL state of an engine.
type glState struct {
	dev      *gpuDevice
	contexts []*glContext
	protos   map[string]*goja.Object // of the objects
	arrays   map[string]goja.Value   // the constructors of typed arrays
}

// glContext is a WebGLRenderingContext or WebGL2RenderingContext.
type glContext struct {
	*webgl.Context
	canvas *gpuCanvas
	lost   bool
}

// mostGLContexts is the number of contexts that a page can have, after
// which the oldest are lost, as in browsers.
const mostGLContexts = 16

// glDevice returns the device of the contexts of the page, or nil.
func (e *Engine) glDevice() *gpuDevice {
	if d := e.gpu.gl.dev; d != nil {
		return d
	}
	gp, err := pageGPU()
	if err != nil {
		e.logf(slog.LevelWarn, "WebGL: %v", err)
		return nil
	}
	d := &gpuDevice{e: e, webgl: true}
	limits := webgl.Limits(gp.GPU.GetLimits())
	d.dev, err = gp.GPU.RequestDevice(&wgpu.DeviceDescriptor{Label: "page WebGL", RequiredLimits: &limits, RequiredFeatures: webgl.Features(gp.GPU.HasFeature),
		DeviceLostCallback: d.lostCallback(func(d *gpuDevice, message string) {
			e := d.e
			e.logf(slog.LevelWarn, "WebGL: the device was lost: %s", message)
			d.lost = true
			for _, c := range slices.Clone(e.gpu.gl.contexts) {
				e.loseGL(c)
			}
			e.gpu.gl.dev = nil
		})})
	if err != nil {
		e.logf(slog.LevelWarn, "WebGL: %v", err)
		return nil
	}
	d.queue = d.dev.GetQueue()
	e.mu.Lock()
	e.gpu.devices = append(e.gpu.devices, d)
	d.closed.Store(e.closed)
	e.mu.Unlock()
	e.gpu.gl.dev = d
	return d
}

// newGLContext makes the given object a context for a canvas, returning
// whether it can be.
func (e *Engine) newGLContext(obj goja.Value, node *html.Node, canvas *goja.Object, version int, at webgl.Attributes) bool {
	d := e.glDevice()
	if d == nil {
		return false
	}
	gc := &gpuCanvas{e: e, node: node, obj: canvas, dev: d, format: wgpu.TextureFormatRGBA8Unorm, opaque: !at.Alpha, flip: true, straight: at.Alpha && !at.PremultipliedAlpha}
	c := &glContext{canvas: gc}
	opts := webgl.Options{Version: version, Attributes: at, Do: d.do, Size: gc.size,
		Compile:   func(f func() error) error { defer e.pauseLimit()(); return d.do(f) },
		Allocated: func(size int) { d.allocate(uint64(size)) },
		Log:       func(msg string) { e.logf(slog.LevelWarn, "%s", msg) }}
	if gp, err := pageGPU(); err == nil {
		info := gp.GPU.GetInfo()
		opts.Vendor, opts.Renderer = info.Vendor, info.Device
	}
	c.Context = webgl.NewContext(d.dev, d.queue, opts)
	gc.gl = c
	e.setRef(obj, c)
	if node != nil {
		if e.gpu.canvases == nil {
			e.gpu.canvases = map[*html.Node]*gpuCanvas{}
		}
		e.gpu.canvases[node] = gc
	}
	st := &e.gpu.gl
	st.contexts = append(st.contexts, c)
	if len(st.contexts) > mostGLContexts {
		e.logf(slog.LevelWarn, "WebGL: too many contexts, the oldest is lost")
		e.loseGL(st.contexts[0])
	}
	return true
}

// loseGL makes the context lost, for good.
func (e *Engine) loseGL(c *glContext) {
	if c.lost {
		return
	}
	c.lost = true
	c.canvas.tex, c.canvas.again, c.canvas.buffers = nil, false, nil
	if !c.canvas.dev.lost {
		c.Release()
	}
	if c.canvas.node != nil {
		delete(e.gpu.canvases, c.canvas.node)
	}
	st := &e.gpu.gl
	st.contexts = slices.DeleteFunc(st.contexts, func(o *glContext) bool { return o == c })
	e.dispatchGL(c.canvas.obj, "webglcontextlost")
}

// dispatchGL sends a simple event to the object, which can be canceled.
func (e *Engine) dispatchGL(o *goja.Object, typ string) {
	f, ok := goja.AssertFunction(e.gpu.gl.arrays["dispatch"])
	if !ok {
		return
	}
	e.Post(func() {
		_, err := f(goja.Undefined(), o, e.vm.ToValue(typ))
		e.reportError(err)
	})
}

// presentGL shows what was drawn on a canvas with WebGL.
func (c *gpuCanvas) presentGL() {
	tex := c.gl.Present(false)
	if tex == nil {
		return
	}
	w, h := c.gl.DrawingBufferSize()
	if w != c.w || h != c.h {
		c.w, c.h, c.buffers = w, h, nil
	}
	c.tex = tex
	c.present()
}

// gpuResized tells a context that the size of its canvas was set.
func (e *Engine) gpuResized(n *html.Node) {
	if c := e.gpu.canvases[n]; c != nil && c.gl != nil {
		c.resizedGL()
	}
}

func (c *gpuCanvas) resizedGL() {
	c.tex, c.again = nil, false // (its texture is dropped)
	c.gl.Resized()
}

// glArgs are the arguments of a method of WebGL.
type glArgs struct {
	e  *Engine
	vs []goja.Value
}

func (a glArgs) at(i int) goja.Value {
	if i < len(a.vs) {
		return a.vs[i]
	}
	return goja.Undefined()
}

func (a glArgs) u32(i int) uint32  { return uint32(a.num(i)) }
func (a glArgs) i32(i int) int32   { return int32(a.num(i)) }
func (a glArgs) f32(i int) float32 { return float32(a.at(i).ToFloat()) }
func (a glArgs) bool(i int) bool   { return a.at(i).ToBoolean() }
func (a glArgs) none(i int) bool   { return i >= len(a.vs) || isNone(a.vs[i]) }
func (a glArgs) num(i int) int {
	if i >= len(a.vs) {
		return 0
	}
	return int(a.vs[i].ToInteger())
}

// f32s returns 4 values, for the given number of them from argument i.
func (a glArgs) f32s(i, n int) (v [4]float32) {
	for j := range n {
		v[j] = a.f32(i + j)
	}
	return
}

// glRef returns the object of the given argument, or nil for null.
func glRef[T any](a glArgs, i int) (r T) {
	if a.none(i) {
		return
	}
	r, ok := a.e.refOf(a.vs[i]).(T)
	if !ok {
		panic(a.e.vm.NewTypeError("argument %d is not of the type that is needed (%T)", i+1, r))
	}
	return r
}

// glNeed returns the object of the given argument, which cannot be null.
func glNeed[T any](a glArgs, i int) T {
	if a.none(i) {
		panic(a.e.vm.NewTypeError("argument %d is null", i+1))
	}
	return glRef[T](a, i)
}

// bytes returns the bytes of the buffer or view of argument i, from the
// given offset in elements in argument from, and of the length after it, if
// they are there. It is nil for null.
func (a glArgs) bytes(i, from int) []byte {
	if a.none(i) {
		return nil
	}
	data, unit := a.e.gpuData(a.vs[i])
	if data == nil {
		data = []byte{}
	}
	off, n := a.num(from)*int(unit), len(data)
	if off < 0 || off > len(data) {
		panic(a.e.vm.NewTypeError("the offset is more than the size of the data"))
	}
	if l := a.num(from + 1); l > 0 {
		n = off + l*int(unit)
	}
	if n > len(data) {
		panic(a.e.vm.NewTypeError("the length is more than the size of the data"))
	}
	return data[off:n]
}

// glList returns the values of argument i, a typed array of T or an array,
// and the range of them as for bytes.
func glList[T float32 | int32 | uint32](a glArgs, i, from int) []T {
	var vals []T
	switch v := a.at(i).Export().(type) {
	case []T:
		vals = v
	default:
		if a.none(i) {
			panic(a.e.vm.NewTypeError("argument %d is null", i+1))
		}
		o := a.vs[i].ToObject(a.e.vm)
		n := int(o.Get("length").ToInteger())
		vals = make([]T, n)
		for j := range vals {
			x := o.Get(strconv.Itoa(j))
			if isNone(x) {
				continue
			}
			switch p := any(&vals[j]).(type) {
			case *float32:
				*p = float32(x.ToFloat())
			case *int32:
				*p = int32(x.ToInteger())
			case *uint32:
				*p = uint32(x.ToInteger())
			}
		}
	}
	off, n := a.num(from), a.num(from+1)
	if off < 0 || off > len(vals) || n < 0 || off+n > len(vals) {
		return nil // (which is an error for WebGL)
	}
	if n > 0 {
		return vals[off : off+n]
	}
	return vals[off:]
}

// bitsOf returns the values as they are in memory.
func bitsOf[T float32 | int32 | uint32](v []T) []uint32 {
	if len(v) == 0 {
		return nil
	}
	return unsafe.Slice((*uint32)(unsafe.Pointer(&v[0])), len(v))
}

// glObject returns the object of a class for a value of the webgl package,
// or null for none.
func (e *Engine) glObject(class string, h *webgl.Handle, ref any) goja.Value {
	if h.Object == nil {
		h.Object = e.setRef(e.vm.CreateObject(e.gpu.gl.protos[class]), ref)
	}
	return h.Object.(*goja.Object)
}

// glValue returns the value for a script of one of the webgl package.
func (e *Engine) glValue(v any) goja.Value {
	array := func(name string, vals any) goja.Value {
		o, err := e.vm.New(e.gpu.gl.arrays[name], e.vm.ToValue(vals))
		if err != nil {
			panic(err)
		}
		return o
	}
	list := func(n int, at func(i int) any) []any {
		vs := make([]any, n)
		for i := range vs {
			vs[i] = at(i)
		}
		return vs
	}
	switch v := v.(type) {
	case nil:
		return goja.Null()
	case uint32:
		return e.vm.ToValue(int64(v))
	case float32:
		return e.vm.ToValue(float64(v))
	case []float32:
		return array("Float32Array", list(len(v), func(i int) any { return float64(v[i]) }))
	case []int32:
		return array("Int32Array", list(len(v), func(i int) any { return int64(v[i]) }))
	case []uint32:
		return array("Uint32Array", list(len(v), func(i int) any { return int64(v[i]) }))
	case []bool:
		return e.vm.NewArray(list(len(v), func(i int) any { return v[i] })...)
	case *webgl.Buffer:
		if v == nil {
			return goja.Null()
		}
		return e.glObject("WebGLBuffer", &v.Handle, v)
	case *webgl.Texture:
		return e.glObject("WebGLTexture", &v.Handle, v)
	case *webgl.Program:
		return e.glObject("WebGLProgram", &v.Handle, v)
	case *webgl.Shader:
		return e.glObject("WebGLShader", &v.Handle, v)
	case *webgl.Framebuffer:
		return e.glObject("WebGLFramebuffer", &v.Handle, v)
	case *webgl.Renderbuffer:
		return e.glObject("WebGLRenderbuffer", &v.Handle, v)
	case *webgl.VertexArray:
		return e.glObject("WebGLVertexArrayObject", &v.Handle, v)
	case *webgl.Sampler:
		return e.glObject("WebGLSampler", &v.Handle, v)
	case *webgl.Query:
		return e.glObject("WebGLQuery", &v.Handle, v)
	}
	return e.vm.ToValue(v)
}

// defineWebGL defines the functions of WebGL for the prelude: glLoad
// returns the function of webgl.js, glConstants(version) the constants of
// a version, and glInit(protos, arrays, methods) gives methods the methods
// of both versions. glContext(object, id, canvas, version, attributes)
// makes an object a context, returning whether it can be.
func (e *Engine) defineWebGL(set func(name string, f func(call goja.FunctionCall) goja.Value)) {
	vm := e.vm
	set("glLoad", func(call goja.FunctionCall) goja.Value {
		prog, err := goja.Compile("webgl.js", webglSource, false)
		if err == nil {
			var v goja.Value
			if v, err = vm.RunProgram(prog); err == nil {
				return v
			}
		}
		panic(vm.NewGoError(err))
	})
	set("glConstants", func(call goja.FunctionCall) goja.Value {
		o := vm.NewObject()
		for k, v := range webgl.Constants(int(call.Argument(0).ToInteger())) {
			o.Set(k, v)
		}
		return o
	})
	set("glInit", func(call goja.FunctionCall) goja.Value {
		st := &e.gpu.gl
		st.protos, st.arrays = map[string]*goja.Object{}, map[string]goja.Value{}
		for i, f := range []func(k string, v goja.Value){func(k string, v goja.Value) { st.protos[k] = v.ToObject(vm) }, func(k string, v goja.Value) { st.arrays[k] = v }} {
			o := call.Argument(i).ToObject(vm)
			for _, k := range o.Keys() {
				f(k, o.Get(k))
			}
		}
		e.glMethods(call.Argument(2).ToObject(vm))
		return goja.Undefined()
	})
	set("glContext", func(call goja.FunctionCall) goja.Value {
		at := call.Argument(4).ToObject(vm)
		on := func(name string) bool { return at.Get(name).ToBoolean() }
		return vm.ToValue(e.newGLContext(call.Argument(0), e.nodes.node(int(call.Argument(1).ToInteger())), call.Argument(2).ToObject(vm), int(call.Argument(3).ToInteger()),
			webgl.Attributes{Alpha: on("alpha"), Depth: on("depth"), Stencil: on("stencil"), Antialias: on("antialias"), PremultipliedAlpha: on("premultipliedAlpha"), PreserveDrawingBuffer: on("preserveDrawingBuffer")}))
	})
}

// glMethods defines the methods of contexts.
func (e *Engine) glMethods(proto *goja.Object) {
	// do is for methods that return nothing, and get for others.
	get := func(name string, f func(c *glContext, a glArgs) any) {
		e.method(proto, name, func(call goja.FunctionCall) goja.Value {
			return e.glValue(f(e.glOf(call.This), glArgs{e, call.Arguments}))
		})
	}
	do := func(name string, f func(c *glContext, a glArgs)) {
		e.method(proto, name, func(call goja.FunctionCall) goja.Value {
			f(e.glOf(call.This), glArgs{e, call.Arguments})
			return goja.Undefined()
		})
	}
	e.glStateMethods(do, get)
	e.glBufferMethods(do, get)
	e.glProgramMethods(do, get)
	e.glTextureMethods(do, get)
}

func (e *Engine) glOf(v goja.Value) *glContext {
	c, ok := e.refOf(v).(*glContext)
	if !ok {
		panic(e.vm.NewTypeError("Illegal invocation"))
	}
	return c
}

type (
	glDo  = func(name string, f func(c *glContext, a glArgs))
	glGet = func(name string, f func(c *glContext, a glArgs) any)
)

// glStateMethods defines the methods for the state, drawing and queries.
func (e *Engine) glStateMethods(do glDo, get glGet) {
	do("enable", func(c *glContext, a glArgs) { c.Enable(a.u32(0), true) })
	do("disable", func(c *glContext, a glArgs) { c.Enable(a.u32(0), false) })
	get("isEnabled", func(c *glContext, a glArgs) any { return c.IsEnabled(a.u32(0)) })
	do("viewport", func(c *glContext, a glArgs) { c.Viewport(a.num(0), a.num(1), a.num(2), a.num(3)) })
	do("scissor", func(c *glContext, a glArgs) { c.Scissor(a.num(0), a.num(1), a.num(2), a.num(3)) })
	do("depthRange", func(c *glContext, a glArgs) { c.DepthRange(a.f32(0), a.f32(1)) })
	do("clearColor", func(c *glContext, a glArgs) { c.ClearColor(a.f32(0), a.f32(1), a.f32(2), a.f32(3)) })
	do("clearDepth", func(c *glContext, a glArgs) { c.ClearDepth(a.f32(0)) })
	do("clearStencil", func(c *glContext, a glArgs) { c.ClearStencil(a.i32(0)) })
	do("clear", func(c *glContext, a glArgs) { c.Clear(a.u32(0)) })
	do("colorMask", func(c *glContext, a glArgs) { c.ColorMask(a.bool(0), a.bool(1), a.bool(2), a.bool(3)) })
	do("depthMask", func(c *glContext, a glArgs) { c.DepthMask(a.bool(0)) })
	do("depthFunc", func(c *glContext, a glArgs) { c.DepthFunc(a.u32(0)) })
	do("cullFace", func(c *glContext, a glArgs) { c.CullFace(a.u32(0)) })
	do("frontFace", func(c *glContext, a glArgs) { c.FrontFace(a.u32(0)) })
	do("polygonOffset", func(c *glContext, a glArgs) { c.PolygonOffset(a.f32(0), a.f32(1)) })
	do("lineWidth", func(c *glContext, a glArgs) { c.LineWidth(a.f32(0)) })
	do("sampleCoverage", func(c *glContext, a glArgs) { c.SampleCoverage(a.f32(0), a.bool(1)) })
	do("hint", func(c *glContext, a glArgs) { c.Hint(a.u32(0), a.u32(1)) })
	do("pixelStorei", func(c *glContext, a glArgs) {
		if v, ok := a.at(1).Export().(bool); ok {
			n := 0
			if v {
				n = 1
			}
			c.PixelStore(a.u32(0), n)
			return
		}
		c.PixelStore(a.u32(0), a.num(1))
	})
	do("blendColor", func(c *glContext, a glArgs) { c.BlendColor(a.f32(0), a.f32(1), a.f32(2), a.f32(3)) })
	do("blendEquation", func(c *glContext, a glArgs) { c.BlendEquation(a.u32(0), a.u32(0)) })
	do("blendEquationSeparate", func(c *glContext, a glArgs) { c.BlendEquation(a.u32(0), a.u32(1)) })
	do("blendFunc", func(c *glContext, a glArgs) { c.BlendFunc(a.u32(0), a.u32(1), a.u32(0), a.u32(1)) })
	do("blendFuncSeparate", func(c *glContext, a glArgs) { c.BlendFunc(a.u32(0), a.u32(1), a.u32(2), a.u32(3)) })
	const both = webgl.FRONT_AND_BACK
	do("stencilFunc", func(c *glContext, a glArgs) { c.StencilFunc(both, a.u32(0), a.i32(1), a.u32(2)) })
	do("stencilFuncSeparate", func(c *glContext, a glArgs) { c.StencilFunc(a.u32(0), a.u32(1), a.i32(2), a.u32(3)) })
	do("stencilMask", func(c *glContext, a glArgs) { c.StencilMask(both, a.u32(0)) })
	do("stencilMaskSeparate", func(c *glContext, a glArgs) { c.StencilMask(a.u32(0), a.u32(1)) })
	do("stencilOp", func(c *glContext, a glArgs) { c.StencilOp(both, a.u32(0), a.u32(1), a.u32(2)) })
	do("stencilOpSeparate", func(c *glContext, a glArgs) { c.StencilOp(a.u32(0), a.u32(1), a.u32(2), a.u32(3)) })

	do("flush", func(c *glContext, a glArgs) { c.Flush() })
	do("finish", func(c *glContext, a glArgs) { c.Flush() })
	get("getError", func(c *glContext, a glArgs) any {
		if c.lost {
			return uint32(webgl.CONTEXT_LOST_WEBGL)
		}
		return c.GetError()
	})
	get("isContextLost", func(c *glContext, a glArgs) any { return c.lost })
	do("_lose", func(c *glContext, a glArgs) { e.loseGL(c) })
	do("_resized", func(c *glContext, a glArgs) { c.canvas.resizedGL() })
	do("_snapshot", func(c *glContext, a glArgs) {
		im := (*image.RGBA)(nil)
		if !c.lost {
			im = c.Image()
		}
		if im == nil {
			w, h := c.canvas.size()
			im = image.NewRGBA(image.Rect(0, 0, w, h))
		}
		e.setRef(a.at(0), canvas2d.NewImage(im))
	})
	get("_width", func(c *glContext, a glArgs) any { w, _ := c.DrawingBufferSize(); return w })
	get("_height", func(c *glContext, a glArgs) any { _, h := c.DrawingBufferSize(); return h })
	get("_filterFloat", func(c *glContext, a glArgs) any { f, _ := c.Has(); return f })
	get("_blendFloat", func(c *glContext, a glArgs) any { _, b := c.Has(); return b })
	// _compressions returns the extensions of compressed textures, with
	// their constants.
	get("_compressions", func(c *glContext, a glArgs) any {
		o := e.vm.NewObject()
		for _, x := range c.Compressions() {
			fs := e.vm.NewObject()
			for _, f := range x.Formats {
				fs.Set(f.Name, int64(f.Value))
			}
			o.Set(x.Name, fs)
		}
		return o
	})

	get("getParameter", func(c *glContext, a glArgs) any { return c.Parameter(a.u32(0)) })
	get("getIndexedParameter", func(c *glContext, a glArgs) any { return c.IndexedParameter(a.u32(0), a.num(1)) })
	get("getInternalformatParameter", func(c *glContext, a glArgs) any {
		if v := c.FormatSamples(a.u32(1)); v != nil {
			return v
		}
		return nil
	})

	do("drawArrays", func(c *glContext, a glArgs) { c.DrawArrays(a.u32(0), a.num(1), a.num(2), 1) })
	do("drawArraysInstanced", func(c *glContext, a glArgs) { c.DrawArrays(a.u32(0), a.num(1), a.num(2), a.num(3)) })
	do("drawElements", func(c *glContext, a glArgs) { c.DrawElements(a.u32(0), a.num(1), a.u32(2), a.num(3), 1) })
	do("drawElementsInstanced", func(c *glContext, a glArgs) { c.DrawElements(a.u32(0), a.num(1), a.u32(2), a.num(3), a.num(4)) })
	do("drawRangeElements", func(c *glContext, a glArgs) { c.DrawElements(a.u32(0), a.num(3), a.u32(4), a.num(5), 1) })

	get("createQuery", func(c *glContext, a glArgs) any { return c.CreateQuery() })
	do("deleteQuery", func(c *glContext, a glArgs) { c.DeleteQuery(glRef[*webgl.Query](a, 0)) })
	do("beginQuery", func(c *glContext, a glArgs) { c.BeginQuery(a.u32(0), glRef[*webgl.Query](a, 1)) })
	do("endQuery", func(c *glContext, a glArgs) { c.EndQuery(a.u32(0)) })
	get("getQuery", func(c *glContext, a glArgs) any {
		if q := c.CurrentQuery(a.u32(0)); q != nil {
			return q
		}
		return nil
	})
	get("getQueryParameter", func(c *glContext, a glArgs) any { return c.QueryParameter(glNeed[*webgl.Query](a, 0), a.u32(1)) })
}

// glBufferMethods defines the methods for buffers and attributes.
func (e *Engine) glBufferMethods(do glDo, get glGet) {
	get("createBuffer", func(c *glContext, a glArgs) any { return c.CreateBuffer() })
	do("deleteBuffer", func(c *glContext, a glArgs) { c.DeleteBuffer(glRef[*webgl.Buffer](a, 0)) })
	do("bindBuffer", func(c *glContext, a glArgs) { c.BindBuffer(a.u32(0), glRef[*webgl.Buffer](a, 1)) })
	do("bindBufferBase", func(c *glContext, a glArgs) { c.BindBufferRange(a.u32(0), a.num(1), glRef[*webgl.Buffer](a, 2), 0, 0) })
	do("bindBufferRange", func(c *glContext, a glArgs) {
		c.BindBufferRange(a.u32(0), a.num(1), glRef[*webgl.Buffer](a, 2), a.num(3), a.num(4))
	})
	do("bufferData", func(c *glContext, a glArgs) {
		if _, ok := a.at(1).(*goja.Object); ok {
			c.BufferData(a.u32(0), a.bytes(1, 3), 0, a.u32(2))
			return
		}
		if a.none(1) {
			c.BufferData(a.u32(0), nil, -1, 0) // (an error)
			return
		}
		c.BufferData(a.u32(0), nil, a.num(1), a.u32(2))
	})
	do("bufferSubData", func(c *glContext, a glArgs) { c.BufferSubData(a.u32(0), a.num(1), a.bytes(2, 3)) })
	do("copyBufferSubData", func(c *glContext, a glArgs) { c.CopyBufferSubData(a.u32(0), a.u32(1), a.num(2), a.num(3), a.num(4)) })
	do("getBufferSubData", func(c *glContext, a glArgs) { c.GetBufferSubData(a.u32(0), a.num(1), a.bytes(2, 3)) })
	get("getBufferParameter", func(c *glContext, a glArgs) any { return c.BufferParameter(a.u32(0), a.u32(1)) })

	get("createVertexArray", func(c *glContext, a glArgs) any { return c.CreateVertexArray() })
	do("deleteVertexArray", func(c *glContext, a glArgs) { c.DeleteVertexArray(glRef[*webgl.VertexArray](a, 0)) })
	do("bindVertexArray", func(c *glContext, a glArgs) { c.BindVertexArray(glRef[*webgl.VertexArray](a, 0)) })
	do("enableVertexAttribArray", func(c *glContext, a glArgs) { c.EnableAttrib(a.num(0), true) })
	do("disableVertexAttribArray", func(c *glContext, a glArgs) { c.EnableAttrib(a.num(0), false) })
	do("vertexAttribPointer", func(c *glContext, a glArgs) {
		c.AttribPointer(a.num(0), a.num(1), a.u32(2), a.bool(3), false, a.num(4), a.num(5))
	})
	do("vertexAttribIPointer", func(c *glContext, a glArgs) {
		c.AttribPointer(a.num(0), a.num(1), a.u32(2), false, true, a.num(3), a.num(4))
	})
	do("vertexAttribDivisor", func(c *glContext, a glArgs) { c.AttribDivisor(a.num(0), a.num(1)) })
	get("getVertexAttrib", func(c *glContext, a glArgs) any { return c.AttribParameter(a.num(0), a.u32(1)) })
	get("getVertexAttribOffset", func(c *glContext, a glArgs) any {
		return c.AttribParameter(a.num(0), webgl.VERTEX_ATTRIB_ARRAY_POINTER)
	})
	for n := 1; n <= 4; n++ {
		name := "vertexAttrib" + strconv.Itoa(n) + "f"
		set := func(c *glContext, i int, v [4]float32) {
			if n < 4 {
				v[3] = 1
			}
			c.SetAttrib(i, glsl.Float, [4]uint32(bitsOf(v[:])))
		}
		do(name, func(c *glContext, a glArgs) { set(c, a.num(0), a.f32s(1, n)) })
		do(name+"v", func(c *glContext, a glArgs) {
			var v [4]float32
			copy(v[:n], glList[float32](a, 1, 2))
			set(c, a.num(0), v)
		})
	}
	do("vertexAttribI4i", func(c *glContext, a glArgs) {
		c.SetAttrib(a.num(0), glsl.Int, [4]uint32{a.u32(1), a.u32(2), a.u32(3), a.u32(4)})
	})
	do("vertexAttribI4ui", func(c *glContext, a glArgs) {
		c.SetAttrib(a.num(0), glsl.Uint, [4]uint32{a.u32(1), a.u32(2), a.u32(3), a.u32(4)})
	})
	do("vertexAttribI4iv", func(c *glContext, a glArgs) {
		var v [4]uint32
		copy(v[:], bitsOf(glList[int32](a, 1, 2)))
		c.SetAttrib(a.num(0), glsl.Int, v)
	})
	do("vertexAttribI4uiv", func(c *glContext, a glArgs) {
		var v [4]uint32
		copy(v[:], glList[uint32](a, 1, 2))
		c.SetAttrib(a.num(0), glsl.Uint, v)
	})
}

// glProgramMethods defines the methods for shaders, programs and uniforms.
func (e *Engine) glProgramMethods(do glDo, get glGet) {
	get("createShader", func(c *glContext, a glArgs) any {
		if s := c.CreateShader(a.u32(0)); s != nil {
			return s
		}
		return nil
	})
	shader := func(a glArgs) *webgl.Shader { return glNeed[*webgl.Shader](a, 0) }
	do("deleteShader", func(c *glContext, a glArgs) { c.DeleteShader(glRef[*webgl.Shader](a, 0)) })
	do("shaderSource", func(c *glContext, a glArgs) { shader(a).Source = a.at(1).String() })
	get("getShaderSource", func(c *glContext, a glArgs) any { return shader(a).Source })
	do("compileShader", func(c *glContext, a glArgs) { c.CompileShader(shader(a)) })
	get("getShaderParameter", func(c *glContext, a glArgs) any { return c.ShaderParameter(shader(a), a.u32(1)) })
	get("getShaderInfoLog", func(c *glContext, a glArgs) any { return c.ShaderLog(shader(a)) })

	program := func(a glArgs) *webgl.Program { return glNeed[*webgl.Program](a, 0) }
	get("createProgram", func(c *glContext, a glArgs) any { return c.CreateProgram() })
	do("deleteProgram", func(c *glContext, a glArgs) { c.DeleteProgram(glRef[*webgl.Program](a, 0)) })
	do("attachShader", func(c *glContext, a glArgs) { c.AttachShader(program(a), glNeed[*webgl.Shader](a, 1)) })
	do("detachShader", func(c *glContext, a glArgs) { c.DetachShader(program(a), glNeed[*webgl.Shader](a, 1)) })
	get("getAttachedShaders", func(c *glContext, a glArgs) any {
		vs := []any{}
		for _, s := range program(a).Shaders() {
			vs = append(vs, e.glValue(s))
		}
		return e.vm.NewArray(vs...)
	})
	do("bindAttribLocation", func(c *glContext, a glArgs) { c.BindAttribLocation(program(a), a.num(1), a.at(2).String()) })
	do("linkProgram", func(c *glContext, a glArgs) { c.LinkProgram(program(a)) })
	do("validateProgram", func(c *glContext, a glArgs) { program(a) })
	do("useProgram", func(c *glContext, a glArgs) { c.UseProgram(glRef[*webgl.Program](a, 0)) })
	get("getProgramParameter", func(c *glContext, a glArgs) any { return c.ProgramParameter(program(a), a.u32(1)) })
	get("getProgramInfoLog", func(c *glContext, a glArgs) any { return c.ProgramLog(program(a)) })
	active := func(v *webgl.Active) any {
		if v == nil {
			return nil
		}
		o := e.vm.CreateObject(e.gpu.gl.protos["WebGLActiveInfo"])
		o.Set("name", v.Name)
		o.Set("type", int64(v.Type))
		o.Set("size", v.Size)
		return o
	}
	get("getActiveAttrib", func(c *glContext, a glArgs) any { return active(c.ActiveAttrib(program(a), a.num(1))) })
	get("getActiveUniform", func(c *glContext, a glArgs) any { return active(c.ActiveUniform(program(a), a.num(1))) })
	get("getAttribLocation", func(c *glContext, a glArgs) any { return c.AttribLocation(program(a), a.at(1).String()) })
	get("getFragDataLocation", func(c *glContext, a glArgs) any { return c.FragDataLocation(program(a), a.at(1).String()) })
	get("getUniformLocation", func(c *glContext, a glArgs) any {
		if l := c.UniformLocation(program(a), a.at(1).String()); l != nil {
			return e.glObject("WebGLUniformLocation", &l.Handle, l)
		}
		return nil
	})
	get("getUniform", func(c *glContext, a glArgs) any { return c.GetUniform(program(a), glNeed[*webgl.Uniform](a, 1)) })
	get("getUniformBlockIndex", func(c *glContext, a glArgs) any { return c.UniformBlockIndex(program(a), a.at(1).String()) })
	do("uniformBlockBinding", func(c *glContext, a glArgs) { c.UniformBlockBinding(program(a), a.num(1), a.num(2)) })
	get("getActiveUniformBlockName", func(c *glContext, a glArgs) any {
		if s, ok := c.UniformBlockName(program(a), a.num(1)); ok {
			return s
		}
		return nil
	})
	get("getActiveUniformBlockParameter", func(c *glContext, a glArgs) any { return c.UniformBlockParameter(program(a), a.num(1), a.u32(2)) })
	get("getUniformIndices", func(c *glContext, a glArgs) any {
		vs := []any{}
		for _, v := range e.strings(a.at(1)) {
			vs = append(vs, int64(program(a).UniformIndex(v)))
		}
		return e.vm.NewArray(vs...)
	})
	get("getActiveUniforms", func(c *glContext, a glArgs) any {
		vs := []any{}
		for _, i := range glList[uint32](a, 1, 9) {
			vs = append(vs, e.glValue(c.UniformInfo(program(a), int(i), a.u32(2))))
		}
		return e.vm.NewArray(vs...)
	})

	loc := func(a glArgs) *webgl.Uniform { return glRef[*webgl.Uniform](a, 0) }
	for n := 1; n <= 4; n++ {
		name := "uniform" + strconv.Itoa(n)
		do(name+"f", func(c *glContext, a glArgs) {
			v := a.f32s(1, n)
			c.SetUniform(loc(a), glsl.Float, n, bitsOf(v[:n]))
		})
		for s, scalar := range map[string]glsl.Scalar{"i": glsl.Int, "ui": glsl.Uint} {
			do(name+s, func(c *glContext, a glArgs) {
				var v [4]uint32
				for i := range n {
					v[i] = a.u32(1 + i)
				}
				c.SetUniform(loc(a), scalar, n, v[:n])
			})
		}
		do(name+"fv", func(c *glContext, a glArgs) { c.SetUniform(loc(a), glsl.Float, n, bitsOf(glList[float32](a, 1, 2))) })
		do(name+"iv", func(c *glContext, a glArgs) { c.SetUniform(loc(a), glsl.Int, n, bitsOf(glList[int32](a, 1, 2))) })
		do(name+"uiv", func(c *glContext, a glArgs) { c.SetUniform(loc(a), glsl.Uint, n, glList[uint32](a, 1, 2)) })
	}
	for cols := 2; cols <= 4; cols++ {
		for rows := 2; rows <= 4; rows++ {
			name := "uniformMatrix" + strconv.Itoa(cols)
			if rows != cols {
				name += "x" + strconv.Itoa(rows)
			}
			do(name+"fv", func(c *glContext, a glArgs) { c.SetMatrix(loc(a), cols, rows, a.bool(1), glList[float32](a, 2, 3)) })
		}
	}
}

// strings returns the strings of an array.
func (e *Engine) strings(v goja.Value) []string {
	o := v.ToObject(e.vm)
	out := make([]string, int(o.Get("length").ToInteger()))
	for i := range out {
		out[i] = o.Get(strconv.Itoa(i)).String()
	}
	return out
}

// glTextureMethods defines the methods for textures and framebuffers. Those
// with pixels are given them as they are for buffers, or have a source that
// webgl.js makes an image of (with _ before the name).
func (e *Engine) glTextureMethods(do glDo, get glGet) {
	get("createTexture", func(c *glContext, a glArgs) any { return c.CreateTexture() })
	do("deleteTexture", func(c *glContext, a glArgs) { c.DeleteTexture(glRef[*webgl.Texture](a, 0)) })
	do("activeTexture", func(c *glContext, a glArgs) { c.ActiveTexture(a.u32(0)) })
	do("bindTexture", func(c *glContext, a glArgs) { c.BindTexture(a.u32(0), glRef[*webgl.Texture](a, 1)) })
	param := func(c *glContext, a glArgs) { c.TexParameter(a.u32(0), a.u32(1), a.at(2).ToFloat()) }
	do("texParameteri", param)
	do("texParameterf", param)
	get("getTexParameter", func(c *glContext, a glArgs) any { return c.GetTexParameter(a.u32(0), a.u32(1)) })
	do("generateMipmap", func(c *glContext, a glArgs) { c.GenerateMipmap(a.u32(0)) })
	get("createSampler", func(c *glContext, a glArgs) any { return c.CreateSampler() })
	do("deleteSampler", func(c *glContext, a glArgs) { c.DeleteSampler(glRef[*webgl.Sampler](a, 0)) })
	do("bindSampler", func(c *glContext, a glArgs) { c.BindSampler(a.num(0), glRef[*webgl.Sampler](a, 1)) })
	sampler := func(c *glContext, a glArgs) {
		c.SamplerParameter(glNeed[*webgl.Sampler](a, 0), a.u32(1), a.at(2).ToFloat())
	}
	do("samplerParameteri", sampler)
	do("samplerParameterf", sampler)
	get("getSamplerParameter", func(c *glContext, a glArgs) any { return c.GetSamplerParameter(glNeed[*webgl.Sampler](a, 0), a.u32(1)) })

	// data returns the pixels of an argument, which can be an offset in the
	// buffer for them, and whether they are valid.
	data := func(c *glContext, a glArgs, i int) ([]byte, bool) {
		if b := c.BoundBuffer(webgl.PIXEL_UNPACK_BUFFER); b != nil {
			d := c.BufferBytes(b, a.num(i))
			return d, d != nil
		}
		if a.none(i) {
			return nil, true
		}
		n, _ := a.e.gpuData(a.vs[i])
		off := a.num(i+1) * unitOf(a, i)
		if off < 0 || off > len(n) {
			panic(e.vm.NewTypeError("the offset is more than the size of the data"))
		}
		if n = n[off:]; n == nil {
			n = []byte{}
		}
		return n, true
	}
	// (target, level, internal, width, height, border, format, type, data, offset)
	do("texImage2D", func(c *glContext, a glArgs) {
		if d, ok := data(c, a, 8); ok {
			c.TexImage(a.u32(0), a.num(1), a.u32(2), a.num(3), a.num(4), 1, a.u32(6), a.u32(7), d)
		}
	})
	do("texImage3D", func(c *glContext, a glArgs) {
		if d, ok := data(c, a, 9); ok {
			c.TexImage(a.u32(0), a.num(1), a.u32(2), a.num(3), a.num(4), a.num(5), a.u32(7), a.u32(8), d)
		}
	})
	do("texSubImage2D", func(c *glContext, a glArgs) {
		if d, ok := data(c, a, 8); ok {
			c.TexSubImage(a.u32(0), a.num(1), a.num(2), a.num(3), 0, a.num(4), a.num(5), 1, a.u32(6), a.u32(7), d)
		}
	})
	do("texSubImage3D", func(c *glContext, a glArgs) {
		if d, ok := data(c, a, 10); ok {
			c.TexSubImage(a.u32(0), a.num(1), a.num(2), a.num(3), a.num(4), a.num(5), a.num(6), a.num(7), a.u32(8), a.u32(9), d)
		}
	})
	// _texImage(target, level, internal, format, type, image, width, height)
	do("_texImage", func(c *glContext, a glArgs) {
		c.TexImageSource(a.u32(0), a.num(1), a.u32(2), a.u32(3), a.u32(4), e.glImage(a, 5))
	})
	// _texSubImage(target, level, x, y, z, format, type, image, width, height)
	do("_texSubImage", func(c *glContext, a glArgs) {
		c.TexSubImageSource(a.u32(0), a.num(1), a.num(2), a.num(3), a.num(4), a.u32(5), a.u32(6), e.glImage(a, 7))
	})
	do("texStorage2D", func(c *glContext, a glArgs) { c.TexStorage(a.u32(0), a.num(1), a.u32(2), a.num(3), a.num(4), 1) })
	do("texStorage3D", func(c *glContext, a glArgs) { c.TexStorage(a.u32(0), a.num(1), a.u32(2), a.num(3), a.num(4), a.num(5)) })
	// packed is as data, where the size of data in a buffer is before the
	// offset.
	packed := func(c *glContext, a glArgs, i int) ([]byte, bool) {
		if b := c.BoundBuffer(webgl.PIXEL_UNPACK_BUFFER); b != nil {
			d := c.BufferBytes(b, a.num(i+1))
			if n := a.num(i); d != nil && n >= 0 && n <= len(d) {
				d = d[:n]
			}
			return d, d != nil
		}
		return glNeedBytes(a, i), true
	}
	do("compressedTexImage2D", func(c *glContext, a glArgs) {
		if d, ok := packed(c, a, 6); ok {
			c.CompressedTexImage(a.u32(0), a.num(1), a.u32(2), a.num(3), a.num(4), 1, d)
		}
	})
	do("compressedTexImage3D", func(c *glContext, a glArgs) {
		if d, ok := packed(c, a, 7); ok {
			c.CompressedTexImage(a.u32(0), a.num(1), a.u32(2), a.num(3), a.num(4), a.num(5), d)
		}
	})
	do("compressedTexSubImage2D", func(c *glContext, a glArgs) {
		if d, ok := packed(c, a, 7); ok {
			c.CompressedTexSubImage(a.u32(0), a.num(1), a.num(2), a.num(3), 0, a.num(4), a.num(5), 1, a.u32(6), d)
		}
	})
	do("compressedTexSubImage3D", func(c *glContext, a glArgs) {
		if d, ok := packed(c, a, 9); ok {
			c.CompressedTexSubImage(a.u32(0), a.num(1), a.num(2), a.num(3), a.num(4), a.num(5), a.num(6), a.num(7), a.u32(8), d)
		}
	})
	do("copyTexImage2D", func(c *glContext, a glArgs) {
		c.CopyTexImage(a.u32(0), a.num(1), a.u32(2), a.num(3), a.num(4), a.num(5), a.num(6))
	})
	do("copyTexSubImage2D", func(c *glContext, a glArgs) {
		c.CopyTexSubImage(a.u32(0), a.num(1), a.num(2), a.num(3), 0, a.num(4), a.num(5), a.num(6), a.num(7))
	})
	do("copyTexSubImage3D", func(c *glContext, a glArgs) {
		c.CopyTexSubImage(a.u32(0), a.num(1), a.num(2), a.num(3), a.num(4), a.num(5), a.num(6), a.num(7), a.num(8))
	})

	get("createFramebuffer", func(c *glContext, a glArgs) any { return c.CreateFramebuffer() })
	do("deleteFramebuffer", func(c *glContext, a glArgs) { c.DeleteFramebuffer(glRef[*webgl.Framebuffer](a, 0)) })
	do("bindFramebuffer", func(c *glContext, a glArgs) { c.BindFramebuffer(a.u32(0), glRef[*webgl.Framebuffer](a, 1)) })
	get("checkFramebufferStatus", func(c *glContext, a glArgs) any { return c.CheckFramebufferStatus(a.u32(0)) })
	do("framebufferTexture2D", func(c *glContext, a glArgs) {
		c.FramebufferTexture(a.u32(0), a.u32(1), a.u32(2), glRef[*webgl.Texture](a, 3), a.num(4), 0)
	})
	do("framebufferTextureLayer", func(c *glContext, a glArgs) {
		c.FramebufferTexture(a.u32(0), a.u32(1), 0, glRef[*webgl.Texture](a, 2), a.num(3), a.num(4))
	})
	do("framebufferRenderbuffer", func(c *glContext, a glArgs) {
		c.FramebufferRenderbuffer(a.u32(0), a.u32(1), glRef[*webgl.Renderbuffer](a, 3))
	})
	get("getFramebufferAttachmentParameter", func(c *glContext, a glArgs) any { return c.AttachmentParameter(a.u32(0), a.u32(1), a.u32(2)) })
	get("createRenderbuffer", func(c *glContext, a glArgs) any { return c.CreateRenderbuffer() })
	do("deleteRenderbuffer", func(c *glContext, a glArgs) { c.DeleteRenderbuffer(glRef[*webgl.Renderbuffer](a, 0)) })
	do("bindRenderbuffer", func(c *glContext, a glArgs) { c.BindRenderbuffer(glRef[*webgl.Renderbuffer](a, 1)) })
	do("renderbufferStorage", func(c *glContext, a glArgs) { c.RenderbufferStorage(0, a.u32(1), a.num(2), a.num(3)) })
	do("renderbufferStorageMultisample", func(c *glContext, a glArgs) { c.RenderbufferStorage(a.num(1), a.u32(2), a.num(3), a.num(4)) })
	get("getRenderbufferParameter", func(c *glContext, a glArgs) any { return c.RenderbufferParameter(a.u32(1)) })
	do("drawBuffers", func(c *glContext, a glArgs) { c.DrawBuffers(glList[uint32](a, 0, 9)) })
	do("readBuffer", func(c *glContext, a glArgs) { c.ReadBuffer(a.u32(0)) })
	do("blitFramebuffer", func(c *glContext, a glArgs) {
		c.BlitFramebuffer([4]int{a.num(0), a.num(1), a.num(2), a.num(3)}, [4]int{a.num(4), a.num(5), a.num(6), a.num(7)}, a.u32(8), a.u32(9))
	})
	do("invalidateFramebuffer", func(c *glContext, a glArgs) {})
	do("invalidateSubFramebuffer", func(c *glContext, a glArgs) {})
	color := func(c *glContext, a glArgs, s glsl.Scalar, v []uint32) {
		var bits [4]uint32
		copy(bits[:], v)
		c.ClearBuffer(a.num(1), s, bits)
	}
	do("clearBufferfv", func(c *glContext, a glArgs) {
		v := glList[float32](a, 2, 3)
		if a.u32(0) == webgl.DEPTH && len(v) > 0 {
			c.ClearDepthStencil(true, false, v[0], 0)
			return
		}
		color(c, a, glsl.Float, bitsOf(v))
	})
	do("clearBufferiv", func(c *glContext, a glArgs) {
		v := glList[int32](a, 2, 3)
		if a.u32(0) == webgl.STENCIL && len(v) > 0 {
			c.ClearDepthStencil(false, true, 0, v[0])
			return
		}
		color(c, a, glsl.Int, bitsOf(v))
	})
	do("clearBufferuiv", func(c *glContext, a glArgs) { color(c, a, glsl.Uint, glList[uint32](a, 2, 3)) })
	do("clearBufferfi", func(c *glContext, a glArgs) { c.ClearDepthStencil(true, true, a.f32(2), a.i32(3)) })
	do("readPixels", func(c *glContext, a glArgs) {
		if b := c.BoundBuffer(webgl.PIXEL_PACK_BUFFER); b != nil {
			c.ReadPixelsBuffer(a.num(0), a.num(1), a.num(2), a.num(3), a.u32(4), a.u32(5), b, a.num(6))
			return
		}
		if a.none(6) {
			panic(e.vm.NewTypeError("the pixels are null"))
		}
		dst, unit := e.gpuData(a.at(6))
		off := a.num(7) * int(unit)
		if off < 0 || off > len(dst) {
			panic(e.vm.NewTypeError("the offset is more than the size of the data"))
		}
		c.ReadPixels(a.num(0), a.num(1), a.num(2), a.num(3), a.u32(4), a.u32(5), dst[off:])
	})
	// isObject returns whether the argument is an object that is not
	// deleted.
	get("_is", func(c *glContext, a glArgs) any {
		h, ok := e.refOf(a.at(0)).(interface{ GetHandle() *webgl.Handle })
		return ok && !h.GetHandle().Deleted()
	})
}

func unitOf(a glArgs, i int) int {
	_, unit := a.e.gpuData(a.vs[i])
	return int(unit)
}

func glNeedBytes(a glArgs, i int) []byte {
	if a.none(i) {
		panic(a.e.vm.NewTypeError("the data is null"))
	}
	return a.bytes(i, i+1)
}

// glImage returns the image of argument i: that of an object of the
// prelude, or the bytes of pixels that are not premultiplied, with their
// width and height in the next arguments.
func (e *Engine) glImage(a glArgs, i int) *webgl.Image {
	var im *canvas2d.Image
	switch x := e.refOf(a.at(i)).(type) {
	case *canvas2d.Image:
		im = x
	case *context2D:
		im = x.AsImage(false)
	default:
		w, h := a.num(i+1), a.num(i+2)
		data, _ := e.gpuData(a.at(i))
		if len(data) < 4*w*h {
			e.throwDOM("InvalidStateError", "the source has no image")
		}
		return &webgl.Image{Pix: data, W: w, H: h, Stride: 4 * w}
	}
	if im.Tainted {
		e.throwDOM("SecurityError", "the image is of another origin")
	}
	r := im.RGBA.Rect
	return &webgl.Image{Pix: im.RGBA.Pix[im.RGBA.PixOffset(r.Min.X, r.Min.Y):], W: r.Dx(), H: r.Dy(), Stride: im.RGBA.Stride, Premultiplied: true}
}
