// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

//go:build !js

package webgl

import (
	"encoding/binary"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	"cogentcore.org/cogent/web/glsl"
	"github.com/oliverbestmann/webgpu/wgpu"
)

// Shader is a shader.
type Shader struct {
	Handle
	Type   uint32
	Source string

	// compiled is the source when it was compiled, without errors if ok.
	compiled, log string
	ok            bool

	// checked is whether the compiler of the GPU checked it, which is done
	// when a program is linked, or when the page asks for errors before.
	checked bool
}

// uniform is a uniform of a program, by the name that WebGL gives it.
type uniform struct {
	name       string
	typ        glsl.Type
	scalar     glsl.Scalar
	cols, rows int
	count      int
	at         [2]glsl.Value // in each stage
	in         [2]bool
	textures   []int // for a sampler: the indexes of the textures

	// for those in blocks
	block  int // or -1
	offset int
}

// Uniform is the location of a uniform of a program.
type Uniform struct {
	Handle
	prog  *Program
	link  int
	u     *uniform
	index int
}

// Program is a program.
type Program struct {
	Handle
	shaders   []*Shader
	locations map[string]int
	linked    bool
	log       string
	link      int // the number of times that it was linked

	uniforms []*uniform
	attribs  []glsl.Attribute
	blocks   []glsl.Block
	textures []glsl.Texture
	vs, fs   string // what was linked, for points
	opts     glsl.Options

	// data has the uniforms of each stage, the changes of which are counted.
	data    [2][]byte
	version [2]uint64

	// units has the unit of each texture, and bindings that of each block.
	units    []int
	bindings []int

	// variants are the program for other primitives and for points.
	variants [2]*variant
}

// variant is a program as it is on the GPU.
type variant struct {
	id        uint32
	prog      *Program
	glsl      *glsl.Program
	modules   [2]*wgpu.ShaderModule
	group     *wgpu.BindGroupLayout
	layouts   map[uint32]*programLayout
	pipelines map[pipelineKey]*wgpu.RenderPipeline

	// what was last used for the uniforms: see [Context.uniformData]
	last uniformUse
}

// programLayout is the layout of a program for some textures that cannot
// be filtered.
type programLayout struct {
	id       uint32
	textures *wgpu.BindGroupLayout
	pipeline *wgpu.PipelineLayout
}

// extensionMacros has the extensions that shaders can use, which are part
// of WebGL 2.
var extensionMacros = []string{"GL_OES_standard_derivatives", "GL_EXT_shader_texture_lod", "GL_EXT_frag_depth", "GL_EXT_draw_buffers"}

// CreateShader returns a new shader of the given type, or nil.
func (c *Context) CreateShader(typ uint32) *Shader {
	if typ != VERTEX_SHADER && typ != FRAGMENT_SHADER {
		c.fail(INVALID_ENUM, "createShader: 0x%X", typ)
		return nil
	}
	return &Shader{Handle: c.handle(), Type: typ}
}

// DeleteShader deletes a shader.
func (c *Context) DeleteShader(s *Shader) {
	if s != nil {
		s.deleted = true
	}
}

// CompileShader compiles a shader.
func (c *Context) CompileShader(s *Shader) {
	s.compiled, s.log = s.Source, ""
	err := glsl.Check(s.Source, s.Type == FRAGMENT_SHADER, c.shaderOptions())
	s.checked = false
	if s.ok = err == nil; !s.ok {
		s.log = err.Error() + "\n"
	}
}

// check finds the errors of a shader that has none so far with the compiler
// of the GPU.
func (c *Context) check(s *Shader) {
	if !s.ok || s.checked {
		return
	}
	s.checked = true
	stage := wgpu.ShaderStageVertex
	if s.Type == FRAGMENT_SHADER {
		stage = wgpu.ShaderStageFragment
	}
	st, err := glsl.TranslateOne(s.compiled, s.Type == FRAGMENT_SHADER, c.shaderOptions())
	if err == nil {
		err = c.opts.Compile(func() error {
			_, err := c.dev.TryCreateShaderModule(&wgpu.ShaderModuleDescriptor{GLSLSource: &wgpu.ShaderSourceGLSL{Code: st.Code, ShaderStage: stage}})
			return err
		})
	}
	if err != nil {
		s.ok, s.log = false, err.Error()+"\n"
	}
}

func (c *Context) shaderOptions() glsl.Options {
	if c.opts.Version == 1 {
		return glsl.Options{Extensions: extensionMacros}
	}
	return glsl.Options{}
}

// ShaderParameter returns a parameter of a shader.
func (c *Context) ShaderParameter(s *Shader, p uint32) any {
	switch p {
	case SHADER_TYPE:
		return s.Type
	case DELETE_STATUS:
		return s.deleted
	case COMPILE_STATUS:
		c.check(s)
		return s.ok
	}
	c.fail(INVALID_ENUM, "getShaderParameter: 0x%X", p)
	return nil
}

// ShaderLog returns the errors of the shader.
func (c *Context) ShaderLog(s *Shader) string {
	c.check(s)
	return s.log
}

// CreateProgram returns a new program.
func (c *Context) CreateProgram() *Program {
	return &Program{Handle: c.handle(), locations: map[string]int{}}
}

// DeleteProgram deletes a program.
func (c *Context) DeleteProgram(p *Program) {
	if p != nil {
		p.deleted = true
	}
}

// AttachShader adds a shader to a program.
func (c *Context) AttachShader(p *Program, s *Shader) {
	if slices.ContainsFunc(p.shaders, func(o *Shader) bool { return o.Type == s.Type }) {
		c.fail(INVALID_OPERATION, "attachShader: there is a shader of the type already")
		return
	}
	p.shaders = append(p.shaders, s)
}

// DetachShader removes a shader from a program.
func (c *Context) DetachShader(p *Program, s *Shader) {
	i := slices.Index(p.shaders, s)
	if i < 0 {
		c.fail(INVALID_OPERATION, "detachShader: the shader is not of the program")
		return
	}
	p.shaders = slices.Delete(p.shaders, i, i+1)
}

// Shaders returns the shaders of a program.
func (p *Program) Shaders() []*Shader { return p.shaders }

// BindAttribLocation sets the location that an attribute has when the
// program is next linked.
func (c *Context) BindAttribLocation(p *Program, i int, name string) {
	if c.checkAttrib("bindAttribLocation", i) {
		p.locations[name] = i
	}
}

// LinkProgram links a program.
func (c *Context) LinkProgram(p *Program) {
	p.linked, p.log = false, ""
	p.link++
	p.uniforms, p.attribs, p.blocks, p.textures, p.units, p.bindings = nil, nil, nil, nil, nil, nil
	p.variants = [2]*variant{}
	var src [2]string
	for i, typ := range []uint32{VERTEX_SHADER, FRAGMENT_SHADER} {
		j := slices.IndexFunc(p.shaders, func(s *Shader) bool { return s.Type == typ })
		switch {
		case j < 0:
			p.log = "a shader is missing\n"
			return
		case !p.shaders[j].ok:
			p.log = "a shader is not compiled\n"
			return
		}
		src[i] = p.shaders[j].compiled
	}
	p.vs, p.fs = src[0], src[1]
	p.opts = c.shaderOptions()
	p.opts.Locations = map[string]int{}
	for k, v := range p.locations {
		p.opts.Locations[k] = v
	}
	v, err := c.newVariant(p, false)
	if err != nil {
		p.log = err.Error() + "\n"
		return
	}
	for _, s := range p.shaders {
		s.checked = true
	}
	p.linked = true
	p.variants[0] = v
	g := v.glsl
	p.attribs, p.blocks, p.textures = g.Attributes, g.Blocks, g.Textures
	p.units, p.bindings = make([]int, len(g.Textures)), make([]int, len(g.Blocks))
	byName := map[string]*uniform{}
	for i, st := range []*glsl.Stage{&g.Vertex, &g.Fragment} {
		p.data[i] = make([]byte, st.Size)
		p.version[i]++
		for _, val := range st.Uniforms {
			u := byName[val.Name]
			if u == nil {
				u = &uniform{name: val.Name, typ: val.Type, scalar: val.Scalar, cols: val.Columns, rows: val.Rows, count: val.Count, block: -1, offset: -1}
				byName[val.Name] = u
				p.uniforms = append(p.uniforms, u)
			} else if u.typ != val.Type || u.count != val.Count {
				p.linked = false
				p.log = "types of uniform '" + val.Name + "' differ between VERTEX and FRAGMENT shaders\n"
				return
			}
			u.at[i], u.in[i] = val, true
		}
	}
	for i, t := range g.Textures {
		name := t.Name
		if at := strings.LastIndexByte(name, '['); at >= 0 {
			name = name[:at] + "[0]"
		}
		u := byName[name]
		if u == nil {
			u = &uniform{name: name, typ: t.Type, scalar: glsl.Sampler, cols: 1, rows: 1, block: -1, offset: -1}
			byName[name] = u
			p.uniforms = append(p.uniforms, u)
		}
		u.textures = append(u.textures, i)
		u.count++
	}
	for i, b := range g.Blocks {
		for _, val := range b.Values {
			p.uniforms = append(p.uniforms, &uniform{name: val.Name, typ: val.Type, scalar: val.Scalar, cols: val.Columns, rows: val.Rows, count: val.Count, at: [2]glsl.Value{val, val}, block: i, offset: val.Offset})
		}
	}
}

// newVariant translates the program and makes its shaders and layouts.
func (c *Context) newVariant(p *Program, points bool) (*variant, error) {
	opts := p.opts
	opts.Points = points
	g, err := glsl.Translate(p.vs, p.fs, opts)
	if err != nil {
		return nil, err
	}
	for i, n := range []int{0, 1} {
		used := 0
		for _, t := range g.Textures {
			if (n == 0 && t.Vertex) || (n == 1 && t.Fragment) {
				used++
			}
		}
		if used > maxStageUnits {
			return nil, fmt.Errorf("there are too many samplers in the %s shader", []string{"vertex", "fragment"}[i])
		}
	}
	c.ids++
	v := &variant{id: c.ids, prog: p, glsl: g, layouts: map[uint32]*programLayout{}, pipelines: map[pipelineKey]*wgpu.RenderPipeline{}}
	stages := []wgpu.ShaderStage{wgpu.ShaderStageVertex, wgpu.ShaderStageFragment}
	var entries []wgpu.BindGroupLayoutEntry
	err = c.opts.Compile(func() (err error) {
		for i, st := range []*glsl.Stage{&g.Vertex, &g.Fragment} {
			v.modules[i], err = c.dev.TryCreateShaderModule(&wgpu.ShaderModuleDescriptor{GLSLSource: &wgpu.ShaderSourceGLSL{Code: st.Code, ShaderStage: stages[i]}})
			if err != nil {
				return err
			}
			if st.Size > 0 {
				entries = append(entries, wgpu.BindGroupLayoutEntry{Binding: uint32(i), Visibility: stages[i],
					Buffer: wgpu.BufferBindingLayout{Type: wgpu.BufferBindingTypeReadOnlyStorage, HasDynamicOffset: true, MinBindingSize: uint64(st.Size)}})
			}
		}
		for _, b := range g.Blocks {
			entries = append(entries, wgpu.BindGroupLayoutEntry{Binding: uint32(b.Binding), Visibility: visibility(b.Vertex, b.Fragment),
				Buffer: wgpu.BufferBindingLayout{Type: wgpu.BufferBindingTypeUniform, MinBindingSize: uint64(b.Size)}})
		}
		v.group, err = c.dev.TryCreateBindGroupLayout(&wgpu.BindGroupLayoutDescriptor{Entries: entries})
		return err
	})
	if err != nil {
		return nil, err
	}
	return v, nil
}

func visibility(vertex, fragment bool) wgpu.ShaderStage {
	var s wgpu.ShaderStage
	if vertex {
		s |= wgpu.ShaderStageVertex
	}
	if fragment {
		s |= wgpu.ShaderStageFragment
	}
	return s
}

// variant returns the program for points, or for others.
func (c *Context) variant(p *Program, points bool) *variant {
	i := 0
	if points {
		i = 1
	}
	if p.variants[i] == nil {
		v, err := c.newVariant(p, points)
		if err != nil {
			c.fail(INVALID_OPERATION, "points: %v", err)
			return nil
		}
		p.variants[i] = v
	}
	return p.variants[i]
}

// layout returns the layout for the textures, of which those with the bits
// of unfiltered cannot be filtered.
func (c *Context) layout(v *variant, unfiltered uint32) *programLayout {
	if l := v.layouts[unfiltered]; l != nil {
		return l
	}
	c.ids++
	l := &programLayout{id: c.ids}
	var entries []wgpu.BindGroupLayoutEntry
	for i, t := range v.glsl.Textures {
		st := samplerTypes[uint32(t.Type)]
		vis := visibility(t.Vertex, t.Fragment)
		tl := wgpu.TextureBindingLayout{SampleType: st.sample, ViewDimension: st.dimension}
		sl := wgpu.SamplerBindingTypeFiltering
		switch {
		case st.shadow:
			sl = wgpu.SamplerBindingTypeComparison
		case st.sample != wgpu.TextureSampleTypeFloat:
			sl = wgpu.SamplerBindingTypeNonFiltering
		case unfiltered&(1<<i) != 0:
			sl = wgpu.SamplerBindingTypeNonFiltering
			tl.SampleType = wgpu.TextureSampleTypeUnfilterableFloat
		}
		entries = append(entries, wgpu.BindGroupLayoutEntry{Binding: uint32(t.Binding), Visibility: vis, Texture: tl},
			wgpu.BindGroupLayoutEntry{Binding: uint32(t.Binding + 1), Visibility: vis, Sampler: wgpu.SamplerBindingLayout{Type: sl}})
	}
	if !c.do("program", func() (err error) {
		l.textures, err = c.dev.TryCreateBindGroupLayout(&wgpu.BindGroupLayoutDescriptor{Entries: entries})
		if err != nil {
			return err
		}
		l.pipeline, err = c.dev.TryCreatePipelineLayout(&wgpu.PipelineLayoutDescriptor{BindGroupLayouts: []*wgpu.BindGroupLayout{v.group, l.textures}})
		return err
	}) {
		return nil
	}
	v.layouts[unfiltered] = l
	return l
}

// UseProgram sets the program to draw with.
func (c *Context) UseProgram(p *Program) {
	if p != nil && !p.linked {
		c.fail(INVALID_OPERATION, "useProgram: the program is not linked")
		return
	}
	c.program = p
}

// ProgramLog returns the errors of linking the program.
func (c *Context) ProgramLog(p *Program) string { return p.log }

// ProgramParameter returns a parameter of a program.
func (c *Context) ProgramParameter(p *Program, n uint32) any {
	switch n {
	case DELETE_STATUS:
		return p.deleted
	case LINK_STATUS, VALIDATE_STATUS:
		return p.linked
	case ATTACHED_SHADERS:
		return len(p.shaders)
	case ACTIVE_ATTRIBUTES:
		return len(p.attribs)
	case ACTIVE_UNIFORMS:
		return len(p.uniforms)
	case ACTIVE_UNIFORM_BLOCKS:
		return len(p.blocks)
	case TRANSFORM_FEEDBACK_BUFFER_MODE:
		return uint32(INTERLEAVED_ATTRIBS)
	case TRANSFORM_FEEDBACK_VARYINGS:
		return 0
	}
	c.fail(INVALID_ENUM, "getProgramParameter: 0x%X", n)
	return nil
}

// Active is an active uniform or attribute.
type Active struct {
	Name string
	Type uint32
	Size int
}

// ActiveUniform returns the uniform of the given index, or nil.
func (c *Context) ActiveUniform(p *Program, i int) *Active {
	if i < 0 || i >= len(p.uniforms) {
		c.fail(INVALID_VALUE, "getActiveUniform: %d", i)
		return nil
	}
	u := p.uniforms[i]
	return &Active{u.name, uint32(u.typ), u.count}
}

// ActiveAttrib returns the attribute of the given index, or nil.
func (c *Context) ActiveAttrib(p *Program, i int) *Active {
	if i < 0 || i >= len(p.attribs) {
		c.fail(INVALID_VALUE, "getActiveAttrib: %d", i)
		return nil
	}
	return &Active{p.attribs[i].Name, uint32(p.attribs[i].Type), 1}
}

// AttribLocation returns the location of an attribute, or -1.
func (c *Context) AttribLocation(p *Program, name string) int {
	if !p.linked {
		c.fail(INVALID_OPERATION, "getAttribLocation: the program is not linked")
		return -1
	}
	for _, a := range p.attribs {
		if a.Name == name {
			return a.Location
		}
	}
	return -1
}

// UniformLocation returns the location of the uniform of the given name,
// or nil.
func (c *Context) UniformLocation(p *Program, name string) *Uniform {
	if !p.linked {
		c.fail(INVALID_OPERATION, "getUniformLocation: the program is not linked")
		return nil
	}
	base, index := name, 0
	if at := strings.LastIndexByte(name, '['); at >= 0 && strings.HasSuffix(name, "]") {
		n, err := strconv.Atoi(name[at+1 : len(name)-1])
		if err != nil || n < 0 {
			return nil
		}
		base, index = name[:at], n
	}
	for _, u := range p.uniforms {
		if u.block < 0 && (u.name == name || u.name == base+"[0]") && index < max(u.count, 1) {
			if u.name == name && base != name {
				index = 0
			}
			return &Uniform{Handle: c.handle(), prog: p, link: p.link, u: u, index: index}
		}
	}
	return nil
}

// uniform returns the uniform at the location, or nil if there is none or
// it is not of the program that is used.
func (c *Context) uniform(l *Uniform) *uniform {
	if l == nil {
		return nil
	}
	if l.prog != c.program || l.link != l.prog.link {
		c.fail(INVALID_OPERATION, "uniform: the location is not of the current program")
		return nil
	}
	return l.u
}

// SetUniform sets a uniform that is not a matrix to the given bits of
// values of the given type, of n components each.
func (c *Context) SetUniform(l *Uniform, scalar glsl.Scalar, n int, bits []uint32) {
	u := c.uniform(l)
	if u == nil {
		return
	}
	count := len(bits) / n
	switch {
	case len(bits) == 0 || len(bits)%n != 0:
		c.fail(INVALID_VALUE, "uniform: %d values for %s", len(bits), u.name)
		return
	case u.cols != 1 || u.rows != n || (count > 1 && u.count == 1 && !strings.HasSuffix(u.name, "]")),
		u.scalar != scalar && u.scalar != glsl.Bool && (u.scalar != glsl.Sampler || scalar != glsl.Int):
		c.fail(INVALID_OPERATION, "uniform: %s has another type", u.name)
		return
	}
	count = min(count, u.count-l.index)
	p := l.prog
	if u.scalar == glsl.Sampler {
		for i := range count {
			if bits[i] >= maxUnits {
				c.fail(INVALID_VALUE, "uniform: the texture unit %d", bits[i])
				return
			}
			p.units[u.textures[l.index+i]] = int(bits[i])
		}
		return
	}
	for st := range 2 {
		if !u.in[st] {
			continue
		}
		v, data := &u.at[st], p.data[st]
		changed := false
		for i := range count {
			at := v.Offset + (l.index+i)*v.Stride
			for j := range n {
				b := bits[i*n+j]
				if u.scalar == glsl.Bool {
					if b != 0 && (scalar != glsl.Float || math.Float32frombits(b) != 0) {
						b = 1
					} else {
						b = 0
					}
				}
				if binary.LittleEndian.Uint32(data[at+4*j:]) != b {
					binary.LittleEndian.PutUint32(data[at+4*j:], b)
					changed = true
				}
			}
		}
		if changed {
			p.version[st]++
		}
	}
}

// SetMatrix sets a uniform that is a matrix, of the given size.
func (c *Context) SetMatrix(l *Uniform, cols, rows int, transpose bool, v []float32) {
	u := c.uniform(l)
	if u == nil {
		return
	}
	n := cols * rows
	count := len(v) / n
	switch {
	case len(v) == 0 || len(v)%n != 0 || (transpose && c.opts.Version == 1):
		c.fail(INVALID_VALUE, "uniformMatrix: %d values for %s", len(v), u.name)
		return
	case u.cols != cols || u.rows != rows || u.scalar != glsl.Float || (count > 1 && u.count == 1 && !strings.HasSuffix(u.name, "]")):
		c.fail(INVALID_OPERATION, "uniformMatrix: %s has another type", u.name)
		return
	}
	count = min(count, u.count-l.index)
	p := l.prog
	for st := range 2 {
		if !u.in[st] {
			continue
		}
		val, data := &u.at[st], p.data[st]
		changed := false
		for i := range count {
			m := v[i*n : (i+1)*n]
			at := val.Offset + (l.index+i)*val.Stride
			for j := range n {
				col, row := j/rows, j%rows
				f := m[j]
				if transpose {
					f = m[row*cols+col]
				}
				to := data[at+col*val.ColumnStride+row*4:]
				if b := math.Float32bits(f); binary.LittleEndian.Uint32(to) != b {
					binary.LittleEndian.PutUint32(to, b)
					changed = true
				}
			}
		}
		if changed {
			p.version[st]++
		}
	}
}

// GetUniform returns the value of a uniform: a number or bool, or a slice.
func (c *Context) GetUniform(p *Program, l *Uniform) any {
	if l == nil || l.prog != p || l.link != p.link {
		c.fail(INVALID_OPERATION, "getUniform: the location is not of the program")
		return nil
	}
	u := l.u
	if u.scalar == glsl.Sampler {
		return p.units[u.textures[l.index]]
	}
	st := 0
	if !u.in[0] {
		st = 1
	}
	v := &u.at[st]
	var bits []uint32
	for col := range u.cols {
		for row := range u.rows {
			bits = append(bits, binary.LittleEndian.Uint32(p.data[st][v.Offset+l.index*v.Stride+col*v.ColumnStride+row*4:]))
		}
	}
	switch u.scalar {
	case glsl.Bool:
		bs := make([]bool, len(bits))
		for i, b := range bits {
			bs[i] = b != 0
		}
		if len(bs) == 1 {
			return bs[0]
		}
		return bs
	case glsl.Int:
		is := make([]int32, len(bits))
		for i, b := range bits {
			is[i] = int32(b)
		}
		if len(is) == 1 {
			return is[0]
		}
		return is
	case glsl.Uint:
		if len(bits) == 1 {
			return bits[0]
		}
		return bits
	}
	fs := make([]float32, len(bits))
	for i, b := range bits {
		fs[i] = math.Float32frombits(b)
	}
	if len(fs) == 1 {
		return fs[0]
	}
	return fs
}

// UniformBlockIndex returns the index of a block, or [INVALID_INDEX].
func (c *Context) UniformBlockIndex(p *Program, name string) uint32 {
	for i, b := range p.blocks {
		if b.Name == name {
			return uint32(i)
		}
	}
	return INVALID_INDEX
}

// UniformBlockBinding sets which buffer a block has.
func (c *Context) UniformBlockBinding(p *Program, block, binding int) {
	if block < 0 || block >= len(p.blocks) || binding < 0 || binding >= maxUniformBufs {
		c.fail(INVALID_VALUE, "uniformBlockBinding: block %d, binding %d", block, binding)
		return
	}
	p.bindings[block] = binding
}

// UniformBlockName returns the name of a block.
func (c *Context) UniformBlockName(p *Program, i int) (string, bool) {
	if i < 0 || i >= len(p.blocks) {
		c.fail(INVALID_VALUE, "getActiveUniformBlockName: %d", i)
		return "", false
	}
	return p.blocks[i].Name, true
}

// UniformBlockParameter returns a parameter of a block.
func (c *Context) UniformBlockParameter(p *Program, i int, n uint32) any {
	if i < 0 || i >= len(p.blocks) {
		c.fail(INVALID_VALUE, "getActiveUniformBlockParameter: %d", i)
		return nil
	}
	b := &p.blocks[i]
	switch n {
	case UNIFORM_BLOCK_BINDING:
		return p.bindings[i]
	case UNIFORM_BLOCK_DATA_SIZE:
		return b.Size
	case UNIFORM_BLOCK_ACTIVE_UNIFORMS:
		return len(b.Values)
	case UNIFORM_BLOCK_ACTIVE_UNIFORM_INDICES:
		is := []uint32{}
		for j, u := range p.uniforms {
			if u.block == i {
				is = append(is, uint32(j))
			}
		}
		return is
	case UNIFORM_BLOCK_REFERENCED_BY_VERTEX_SHADER:
		return b.Vertex
	case UNIFORM_BLOCK_REFERENCED_BY_FRAGMENT_SHADER:
		return b.Fragment
	}
	c.fail(INVALID_ENUM, "getActiveUniformBlockParameter: 0x%X", n)
	return nil
}

// UniformIndex returns the index of the uniform of the given name, or
// [INVALID_INDEX].
func (p *Program) UniformIndex(name string) uint32 {
	for i, u := range p.uniforms {
		if u.name == name || u.name == name+"[0]" {
			return uint32(i)
		}
	}
	return INVALID_INDEX
}

// UniformInfo returns a parameter of the uniform of the given index.
func (c *Context) UniformInfo(p *Program, i int, n uint32) any {
	if i < 0 || i >= len(p.uniforms) {
		c.fail(INVALID_VALUE, "getActiveUniforms: %d", i)
		return nil
	}
	u := p.uniforms[i]
	inBlock := func(v int) int {
		if u.block < 0 {
			return -1
		}
		return v
	}
	switch n {
	case UNIFORM_TYPE:
		return uint32(u.typ)
	case UNIFORM_SIZE:
		return u.count
	case UNIFORM_BLOCK_INDEX:
		return u.block
	case UNIFORM_OFFSET:
		return u.offset
	case UNIFORM_ARRAY_STRIDE:
		return inBlock(u.at[0].Stride)
	case UNIFORM_MATRIX_STRIDE:
		if u.cols == 1 {
			return inBlock(0)
		}
		return inBlock(u.at[0].ColumnStride)
	case UNIFORM_IS_ROW_MAJOR:
		return false
	}
	c.fail(INVALID_ENUM, "getActiveUniforms: 0x%X", n)
	return nil
}

// FragDataLocation returns the location of an output of a program, or -1.
func (c *Context) FragDataLocation(p *Program, name string) int {
	if v := p.variants[0]; v != nil {
		for i, n := range v.glsl.OutputNames {
			if n == name {
				return i
			}
		}
	}
	return -1
}
