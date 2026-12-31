// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

//go:build !js

// Package webgl does WebGL 1 and 2 with WebGPU.
//
// A [Context] has the state of WebGL, and records what is drawn as render
// passes, which are run when their result is needed, or a buffer or texture
// that they use changes ([Context.Flush]). What WebGPU makes in advance for
// drawing, as pipelines and bind groups, is made when it is first used and
// kept. Shaders are translated by the glsl package.
//
// The rows of all textures are in the order of WebGL, from the bottom, so
// that the image of the canvas is to be flipped to show it.
//
// Not supported are transform feedback, drawing to slices of 3D textures,
// and instances of points. Occlusion queries have the result that all is
// visible.
package webgl

import (
	"fmt"
	"math"

	"cogentcore.org/cogent/web/glsl"
	"github.com/oliverbestmann/webgpu/wgpu"
)

// Attributes are those that a context is made with.
type Attributes struct {
	Alpha, Depth, Stencil, Antialias          bool
	PremultipliedAlpha, PreserveDrawingBuffer bool
}

// DefaultAttributes returns the attributes for those that are not given.
func DefaultAttributes() Attributes {
	return Attributes{Alpha: true, Depth: true, Antialias: true, PremultipliedAlpha: true}
}

// Options are the options for [NewContext].
type Options struct {
	// Version is that of WebGL: 1 or 2.
	Version int

	Attributes Attributes

	// Do calls the given function, which uses the device, returning its
	// error, or that of the device in it.
	Do func(f func() error) error

	// Size returns the size of the canvas.
	Size func() (w, h int)

	// Compile is as Do, for making programs, which can take long when the
	// system has not compiled them before. It is Do if not set.
	Compile func(func() error) error

	// Log logs a message, for what is wrong with what a page does.
	Log func(msg string)

	// Allocated is told of the size of what was made on the GPU, if set.
	Allocated func(size int)

	// Vendor and Renderer are the names of the GPU.
	Vendor, Renderer string
}

// allocated tells of the size of what was made.
func (c *Context) allocated(size int) {
	if c.opts.Allocated != nil {
		c.opts.Allocated(size)
	}
}

// Image is an image for a texture, with rows from the top of RGBA pixels.
type Image struct {
	Pix          []byte
	W, H, Stride int

	// Premultiplied is whether the colors are multiplied by the alpha.
	Premultiplied bool
}

// Handle is what the objects of WebGL have in common.
type Handle struct {
	// Object is for the user of the package, for the object of a script.
	Object any

	id      uint32
	deleted bool
}

// GetHandle returns the handle of an object.
func (h *Handle) GetHandle() *Handle { return h }

// Deleted returns whether the object was deleted.
func (h *Handle) Deleted() bool { return h.deleted }

// faceState is the state of the stencil test for a face.
type faceState struct {
	fn, ref, readMask, writeMask uint32
	fail, depthFail, pass        uint32
}

// renderState is the state for drawing that is of a pipeline.
type renderState struct {
	blend                      bool
	srcRGB, dstRGB, srcA, dstA uint32
	eqRGB, eqA                 uint32
	colorMask                  uint8
	depthTest, depthMask       bool
	depthFunc                  uint32
	stencilTest                bool
	front, back                faceState
	cull                       bool
	cullFace, frontFace        uint32
	offset                     bool
	offsetFactor, offsetUnits  float32
	alphaToCoverage            bool
}

// pixelState is the state for the layout of pixels in memory.
type pixelState struct {
	flipY, premultiply                       bool
	alignment, rowLength, imageHeight        int
	skipPixels, skipRows, skipImages         int
	packAlignment, packRowLength             int
	packSkipPixels, packSkipRows, colorspace int
}

const (
	maxAttribs     = 16
	maxUnits       = 32
	maxStageUnits  = 16
	maxAttachments = 8
	maxUniformBufs = 24
)

// unit is a texture unit.
type unit struct {
	tex     [4]*Texture // by targetIndex
	sampler *Sampler
}

// Context is a WebGL context.
type Context struct {
	opts   Options
	dev    *wgpu.Device
	queue  *wgpu.Queue
	limits wgpu.Limits

	filterFloat, blendFloat bool
	features                map[wgpu.FeatureName]bool

	err    uint32
	logged int
	ids    uint32

	// the state
	state                renderState
	pixels               pixelState
	viewport             [4]int
	scissor              [4]int
	scissorTest, dither  bool
	depthRange           [2]float32
	blendColor           [4]float32
	clearColor           [4]float32
	clearDepth           float32
	clearStencil         int32
	lineWidth            float32
	coverage             float32
	coverageInvert       bool
	hint, derivativeHint uint32
	rasterizerDiscard    bool
	sampleCoverage       bool
	activeUnit           int
	units                [maxUnits]unit
	buffers              map[uint32]*Buffer
	uniformBufs          [maxUniformBufs]bufferRange
	vao, defaultVAO      *VertexArray
	attribs              [maxAttribs]constAttrib
	program              *Program
	renderbuffer         *Renderbuffer
	drawFB, readFB       *Framebuffer
	queries              map[uint32]*Query

	// what is drawn: see draw.go
	batch  uint64
	passes []*pass
	pass   *pass
	gen    uint64 // changes when images that can be drawn to do
	chunks []*chunk
	chunk  int
	dead   []destroyer
	def    defaultFramebuffer

	samplers    map[samplerKey]*gpuSampler
	groups      map[groupKey]*wgpu.BindGroup
	uniGroups   map[uniformKey]*wgpu.BindGroup
	clears      map[clearKey]*wgpu.RenderPipeline
	clearLayout *wgpu.BindGroupLayout
	clearGroups map[*wgpu.Buffer]*wgpu.BindGroup
	blits       map[blitKey]*wgpu.RenderPipeline
	dummies     map[dummyKey]*Texture
	clearModule map[string]*wgpu.ShaderModule
	blitModules map[blitKind]*wgpu.ShaderModule
	blitSampler *wgpu.Sampler
	floats      map[uint32]*textureFormat
}

type destroyer interface{ Destroy() }

// NewContext returns a new context on the given device, which has the
// features and limits of its adapter that [Features] and [Limits] return.
func NewContext(dev *wgpu.Device, queue *wgpu.Queue, opts Options) *Context {
	if opts.Compile == nil {
		opts.Compile = opts.Do
	}
	c := &Context{opts: opts, dev: dev, queue: queue, limits: dev.GetLimits(), features: map[wgpu.FeatureName]bool{},
		buffers: map[uint32]*Buffer{}, queries: map[uint32]*Query{}, samplers: map[samplerKey]*gpuSampler{}, groups: map[groupKey]*wgpu.BindGroup{}, uniGroups: map[uniformKey]*wgpu.BindGroup{},
		clears: map[clearKey]*wgpu.RenderPipeline{}, clearGroups: map[*wgpu.Buffer]*wgpu.BindGroup{}, blits: map[blitKey]*wgpu.RenderPipeline{}, dummies: map[dummyKey]*Texture{}, clearModule: map[string]*wgpu.ShaderModule{}, blitModules: map[blitKind]*wgpu.ShaderModule{}, floats: map[uint32]*textureFormat{}}
	for _, f := range Features(dev.HasFeature) {
		c.features[f] = true
	}
	c.filterFloat = c.features[wgpu.FeatureNameFloat32Filterable]
	c.blendFloat = c.features[wgpu.FeatureNameFloat32Blendable]
	c.defaultVAO = c.newVertexArray()
	c.vao = c.defaultVAO
	for i := range c.attribs {
		c.attribs[i] = constAttrib{scalar: glsl.Float, bits: [4]uint32{3: math.Float32bits(1)}}
	}
	face := faceState{fn: ALWAYS, readMask: 0xFFFFFFFF, writeMask: 0xFFFFFFFF, fail: KEEP, depthFail: KEEP, pass: KEEP}
	c.state = renderState{srcRGB: ONE, srcA: ONE, eqRGB: FUNC_ADD, eqA: FUNC_ADD, colorMask: 15, depthMask: true, depthFunc: LESS, front: face, back: face, cullFace: BACK, frontFace: CCW}
	c.pixels = pixelState{alignment: 4, packAlignment: 4, colorspace: BROWSER_DEFAULT_WEBGL}
	c.depthRange = [2]float32{0, 1}
	c.clearDepth, c.lineWidth, c.coverage = 1, 1, 1
	c.dither, c.gen = true, 1
	c.hint, c.derivativeHint = DONT_CARE, DONT_CARE
	c.batch = 1
	w, h := opts.Size()
	c.viewport, c.scissor = [4]int{0, 0, w, h}, [4]int{0, 0, w, h}
	c.def.fresh, c.def.resized = true, true
	return c
}

// Features returns the features of WebGPU that contexts use, of those that
// has returns true for.
func Features(has func(wgpu.FeatureName) bool) []wgpu.FeatureName {
	var fs []wgpu.FeatureName
	for _, f := range []wgpu.FeatureName{wgpu.FeatureNameFloat32Filterable, wgpu.FeatureNameFloat32Blendable, wgpu.FeatureNameDepth32FloatStencil8,
		wgpu.FeatureNameTextureCompressionBC, wgpu.FeatureNameTextureCompressionETC2, wgpu.FeatureNameTextureCompressionASTC} {
		if has(f) {
			fs = append(fs, f)
		}
	}
	return fs
}

// Limits returns the limits for the device of a context, of those of its
// adapter.
func Limits(has wgpu.Limits) wgpu.Limits {
	has.MaxTextureDimension2D = min(has.MaxTextureDimension2D, 16384)
	has.MaxVertexBuffers = min(has.MaxVertexBuffers, maxAttribs)
	return has
}

// do calls the given function, which uses the device, returning whether it
// had no error.
func (c *Context) do(what string, f func() error) bool {
	do := c.opts.Do
	if what == "program" {
		do = c.opts.Compile
	}
	if err := do(f); err != nil {
		c.fail(INVALID_OPERATION, "%s: %v", what, err)
		return false
	}
	return true
}

// fail records an error of WebGL, and logs why.
func (c *Context) fail(code uint32, format string, args ...any) {
	if c.err == 0 {
		c.err = code
	}
	const most = 32
	if c.logged < most {
		c.opts.Log("WebGL: " + errorNames[code] + ": " + fmt.Sprintf(format, args...))
	} else if c.logged == most {
		c.opts.Log("WebGL: too many errors, no more are shown")
	}
	c.logged++
}

var errorNames = map[uint32]string{INVALID_ENUM: "INVALID_ENUM", INVALID_VALUE: "INVALID_VALUE", INVALID_OPERATION: "INVALID_OPERATION",
	OUT_OF_MEMORY: "OUT_OF_MEMORY", INVALID_FRAMEBUFFER_OPERATION: "INVALID_FRAMEBUFFER_OPERATION"}

// GetError returns the first error since the last call.
func (c *Context) GetError() uint32 {
	err := c.err
	c.err = 0
	return err
}

// Version returns the version of WebGL of the context: 1 or 2.
func (c *Context) Version() int { return c.opts.Version }

// Attributes returns those of the context.
func (c *Context) Attributes() Attributes { return c.opts.Attributes }

// handle returns a new handle.
func (c *Context) handle() Handle {
	c.ids++
	return Handle{id: c.ids}
}

// clamp returns the value from 0 to 1.
func clamp(v float32) float32 { return min(max(v, 0), 1) } // (NaN stays)

// Enable enables or disables a capability.
func (c *Context) Enable(cp uint32, on bool) {
	if p := c.capability(cp); p != nil {
		*p = on
	}
}

// IsEnabled returns whether a capability is enabled.
func (c *Context) IsEnabled(cp uint32) bool {
	p := c.capability(cp)
	return p != nil && *p
}

func (c *Context) capability(cp uint32) *bool {
	switch cp {
	case BLEND:
		return &c.state.blend
	case CULL_FACE:
		return &c.state.cull
	case DEPTH_TEST:
		return &c.state.depthTest
	case STENCIL_TEST:
		return &c.state.stencilTest
	case SCISSOR_TEST:
		return &c.scissorTest
	case DITHER:
		return &c.dither
	case POLYGON_OFFSET_FILL:
		return &c.state.offset
	case SAMPLE_ALPHA_TO_COVERAGE:
		return &c.state.alphaToCoverage
	case SAMPLE_COVERAGE:
		return &c.sampleCoverage
	case RASTERIZER_DISCARD:
		if c.opts.Version == 2 {
			return &c.rasterizerDiscard
		}
	}
	c.fail(INVALID_ENUM, "invalid capability 0x%X", cp)
	return nil
}

// Viewport sets the viewport.
func (c *Context) Viewport(x, y, w, h int) {
	if w < 0 || h < 0 {
		c.fail(INVALID_VALUE, "viewport: negative size")
		return
	}
	most := int(c.limits.MaxTextureDimension2D)
	c.viewport = [4]int{x, y, min(w, most), min(h, most)}
}

// Scissor sets the scissor box.
func (c *Context) Scissor(x, y, w, h int) {
	if w < 0 || h < 0 {
		c.fail(INVALID_VALUE, "scissor: negative size")
		return
	}
	c.scissor = [4]int{x, y, w, h}
}

// DepthRange sets the range of depth.
func (c *Context) DepthRange(near, far float32) {
	if near > far {
		c.fail(INVALID_OPERATION, "depthRange: near is more than far")
		return
	}
	c.depthRange = [2]float32{clamp(near), clamp(far)}
}

// ClearColor sets the color for clearing.
func (c *Context) ClearColor(r, g, b, a float32) { c.clearColor = [4]float32{r, g, b, a} }

// ClearDepth sets the depth for clearing.
func (c *Context) ClearDepth(d float32) { c.clearDepth = clamp(d) }

// ClearStencil sets the stencil value for clearing.
func (c *Context) ClearStencil(s int32) { c.clearStencil = s }

// ColorMask sets which components are written.
func (c *Context) ColorMask(r, g, b, a bool) {
	c.state.colorMask = 0
	for i, on := range []bool{r, g, b, a} {
		if on {
			c.state.colorMask |= 1 << i
		}
	}
}

// DepthFunc sets the function of the depth test.
func (c *Context) DepthFunc(f uint32) {
	if compareFuncs[f] == 0 {
		c.fail(INVALID_ENUM, "depthFunc: 0x%X", f)
		return
	}
	c.state.depthFunc = f
}

// DepthMask sets whether depth is written.
func (c *Context) DepthMask(on bool) { c.state.depthMask = on }

// CullFace sets the faces that are culled.
func (c *Context) CullFace(f uint32) {
	if f != FRONT && f != BACK && f != FRONT_AND_BACK {
		c.fail(INVALID_ENUM, "cullFace: 0x%X", f)
		return
	}
	c.state.cullFace = f
}

// FrontFace sets which faces are the front ones.
func (c *Context) FrontFace(f uint32) {
	if f != CW && f != CCW {
		c.fail(INVALID_ENUM, "frontFace: 0x%X", f)
		return
	}
	c.state.frontFace = f
}

// PolygonOffset sets the offset of the depth of polygons.
func (c *Context) PolygonOffset(factor, units float32) {
	c.state.offsetFactor, c.state.offsetUnits = factor, units
}

// LineWidth sets the width of lines, which is not used, as in browsers.
func (c *Context) LineWidth(w float32) {
	if !(w > 0) {
		c.fail(INVALID_VALUE, "lineWidth: %v", w)
		return
	}
	c.lineWidth = w
}

// SampleCoverage sets the coverage of samples, which is not used.
func (c *Context) SampleCoverage(v float32, invert bool) {
	c.coverage, c.coverageInvert = clamp(v), invert
}

// Hint sets a hint.
func (c *Context) Hint(target, mode uint32) {
	switch target {
	case GENERATE_MIPMAP_HINT:
		c.hint = mode
	case FRAGMENT_SHADER_DERIVATIVE_HINT:
		c.derivativeHint = mode
	default:
		c.fail(INVALID_ENUM, "hint: 0x%X", target)
	}
}

// BlendColor sets the constant color of blending.
func (c *Context) BlendColor(r, g, b, a float32) { c.blendColor = [4]float32{r, g, b, a} }

// BlendEquation sets the equations of blending.
func (c *Context) BlendEquation(rgb, alpha uint32) {
	if blendOps[rgb] == 0 || blendOps[alpha] == 0 {
		c.fail(INVALID_ENUM, "blendEquation: 0x%X, 0x%X", rgb, alpha)
		return
	}
	c.state.eqRGB, c.state.eqA = rgb, alpha
}

// BlendFunc sets the factors of blending.
func (c *Context) BlendFunc(srcRGB, dstRGB, srcA, dstA uint32) {
	for _, f := range []uint32{srcRGB, dstRGB, srcA, dstA} {
		if blendFactors[f] == 0 {
			c.fail(INVALID_ENUM, "blendFunc: 0x%X", f)
			return
		}
	}
	c.state.srcRGB, c.state.dstRGB, c.state.srcA, c.state.dstA = srcRGB, dstRGB, srcA, dstA
}

// faces calls the given function with the state of the given faces.
func (c *Context) faces(face uint32, f func(s *faceState)) {
	switch face {
	case FRONT:
		f(&c.state.front)
	case BACK:
		f(&c.state.back)
	case FRONT_AND_BACK:
		f(&c.state.front)
		f(&c.state.back)
	default:
		c.fail(INVALID_ENUM, "invalid face 0x%X", face)
	}
}

// StencilFunc sets the stencil test of the given faces.
func (c *Context) StencilFunc(face, fn uint32, ref int32, mask uint32) {
	if compareFuncs[fn] == 0 {
		c.fail(INVALID_ENUM, "stencilFunc: 0x%X", fn)
		return
	}
	c.faces(face, func(s *faceState) { s.fn, s.ref, s.readMask = fn, uint32(min(max(ref, 0), 255)), mask })
}

// StencilMask sets the bits of the stencil that are written.
func (c *Context) StencilMask(face, mask uint32) {
	c.faces(face, func(s *faceState) { s.writeMask = mask })
}

// StencilOp sets what is done with the stencil.
func (c *Context) StencilOp(face, fail, depthFail, pass uint32) {
	for _, op := range []uint32{fail, depthFail, pass} {
		if stencilOps[op] == 0 {
			c.fail(INVALID_ENUM, "stencilOp: 0x%X", op)
			return
		}
	}
	c.faces(face, func(s *faceState) { s.fail, s.depthFail, s.pass = fail, depthFail, pass })
}

// PixelStore sets a parameter of the layout of pixels.
func (c *Context) PixelStore(p uint32, v int) {
	set := func(to *int) {
		if v < 0 {
			c.fail(INVALID_VALUE, "pixelStorei: %d", v)
			return
		}
		*to = v
	}
	align := func(to *int) {
		if v != 1 && v != 2 && v != 4 && v != 8 {
			c.fail(INVALID_VALUE, "pixelStorei: alignment %d", v)
			return
		}
		*to = v
	}
	s := &c.pixels
	switch p {
	case UNPACK_FLIP_Y_WEBGL:
		s.flipY = v != 0
	case UNPACK_PREMULTIPLY_ALPHA_WEBGL:
		s.premultiply = v != 0
	case UNPACK_COLORSPACE_CONVERSION_WEBGL:
		s.colorspace = v
	case UNPACK_ALIGNMENT:
		align(&s.alignment)
	case PACK_ALIGNMENT:
		align(&s.packAlignment)
	case UNPACK_ROW_LENGTH:
		set(&s.rowLength)
	case UNPACK_IMAGE_HEIGHT:
		set(&s.imageHeight)
	case UNPACK_SKIP_PIXELS:
		set(&s.skipPixels)
	case UNPACK_SKIP_ROWS:
		set(&s.skipRows)
	case UNPACK_SKIP_IMAGES:
		set(&s.skipImages)
	case PACK_ROW_LENGTH:
		set(&s.packRowLength)
	case PACK_SKIP_PIXELS:
		set(&s.packSkipPixels)
	case PACK_SKIP_ROWS:
		set(&s.packSkipRows)
	default:
		c.fail(INVALID_ENUM, "pixelStorei: 0x%X", p)
	}
}

// the values of WebGPU for those of WebGL
var (
	compareFuncs = map[uint32]wgpu.CompareFunction{NEVER: wgpu.CompareFunctionNever, LESS: wgpu.CompareFunctionLess, EQUAL: wgpu.CompareFunctionEqual, LEQUAL: wgpu.CompareFunctionLessEqual,
		GREATER: wgpu.CompareFunctionGreater, NOTEQUAL: wgpu.CompareFunctionNotEqual, GEQUAL: wgpu.CompareFunctionGreaterEqual, ALWAYS: wgpu.CompareFunctionAlways}
	blendOps = map[uint32]wgpu.BlendOperation{FUNC_ADD: wgpu.BlendOperationAdd, FUNC_SUBTRACT: wgpu.BlendOperationSubtract, FUNC_REVERSE_SUBTRACT: wgpu.BlendOperationReverseSubtract,
		MIN: wgpu.BlendOperationMin, MAX: wgpu.BlendOperationMax}
	blendFactors = map[uint32]wgpu.BlendFactor{ZERO: wgpu.BlendFactorZero, ONE: wgpu.BlendFactorOne, SRC_COLOR: wgpu.BlendFactorSrc, ONE_MINUS_SRC_COLOR: wgpu.BlendFactorOneMinusSrc,
		SRC_ALPHA: wgpu.BlendFactorSrcAlpha, ONE_MINUS_SRC_ALPHA: wgpu.BlendFactorOneMinusSrcAlpha, DST_ALPHA: wgpu.BlendFactorDstAlpha, ONE_MINUS_DST_ALPHA: wgpu.BlendFactorOneMinusDstAlpha,
		DST_COLOR: wgpu.BlendFactorDst, ONE_MINUS_DST_COLOR: wgpu.BlendFactorOneMinusDst, SRC_ALPHA_SATURATE: wgpu.BlendFactorSrcAlphaSaturated,
		CONSTANT_COLOR: wgpu.BlendFactorConstant, ONE_MINUS_CONSTANT_COLOR: wgpu.BlendFactorOneMinusConstant, CONSTANT_ALPHA: wgpu.BlendFactorConstant, ONE_MINUS_CONSTANT_ALPHA: wgpu.BlendFactorOneMinusConstant}
	stencilOps = map[uint32]wgpu.StencilOperation{KEEP: wgpu.StencilOperationKeep, ZERO: wgpu.StencilOperationZero, REPLACE: wgpu.StencilOperationReplace, INCR: wgpu.StencilOperationIncrementClamp,
		DECR: wgpu.StencilOperationDecrementClamp, INVERT: wgpu.StencilOperationInvert, INCR_WRAP: wgpu.StencilOperationIncrementWrap, DECR_WRAP: wgpu.StencilOperationDecrementWrap}
)

// Query is a query, which is of nothing: see the package.
type Query struct {
	Handle
	target uint32
	ended  bool
}

// CreateQuery returns a new query.
func (c *Context) CreateQuery() *Query { return &Query{Handle: c.handle()} }

// BeginQuery begins a query.
func (c *Context) BeginQuery(target uint32, q *Query) {
	switch {
	case target != ANY_SAMPLES_PASSED && target != ANY_SAMPLES_PASSED_CONSERVATIVE:
		c.fail(INVALID_ENUM, "beginQuery: 0x%X is not supported", target)
	case q == nil || q.deleted || c.queries[target] != nil || (q.target != 0 && q.target != target):
		c.fail(INVALID_OPERATION, "beginQuery: invalid query")
	default:
		q.target, q.ended = target, false
		c.queries[target] = q
	}
}

// EndQuery ends a query.
func (c *Context) EndQuery(target uint32) {
	q := c.queries[target]
	if q == nil {
		c.fail(INVALID_OPERATION, "endQuery: no query is active")
		return
	}
	q.ended = true
	delete(c.queries, target)
}

// CurrentQuery returns the query that is active, if any.
func (c *Context) CurrentQuery(target uint32) *Query { return c.queries[target] }

// QueryParameter returns a parameter of a query: a bool or uint32.
func (c *Context) QueryParameter(q *Query, p uint32) any {
	if q == nil || !q.ended {
		c.fail(INVALID_OPERATION, "getQueryParameter: the query has not ended")
		return nil
	}
	if p == QUERY_RESULT_AVAILABLE {
		return true
	}
	return uint32(1)
}

// DeleteQuery deletes a query.
func (c *Context) DeleteQuery(q *Query) {
	if q != nil {
		q.deleted = true
		if c.queries[q.target] == q {
			delete(c.queries, q.target)
		}
	}
}
