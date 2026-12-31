// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

// Package glsl translates the shaders of WebGL (GLSL ES 1.00 and 3.00) to
// the GLSL that WebGPU implementations read (that of Vulkan, 4.50), with
// what a program needs to draw with them: where its uniforms, attributes
// and textures are.
//
// The differences between them are:
//   - Uniforms are in a buffer, one for each stage, at group 0 and binding 0
//     (vertex) or 1 (fragment). It is a storage buffer, the layout of which
//     has no padding between the elements of arrays.
//   - A sampler is a texture and a sampler, at group 1.
//   - Attributes and varyings have locations, one for each column of a
//     matrix and for each element of an array.
//   - Depth is from 0 to 1, not -1 to 1, and the first row is at the top.
//     Drawing is upside down, so that the rows of textures that are drawn
//     to, and gl_FragCoord, are as in WebGL: the front faces are then the
//     others, and what is shown is to be flipped.
//   - Points are one pixel in size, so that they are drawn as squares: see
//     [Options.Points].
package glsl

import (
	"fmt"
	"maps"
	"slices"
	"strings"
)

// Options are the options for [Translate].
type Options struct {
	// Locations has the locations of attributes that are given.
	Locations map[string]int

	// Extensions has the names of the extensions that are defined.
	Extensions []string

	// Points is whether it is for drawing points, each of which is an
	// instance of 6 vertices, with its attributes for each instance.
	Points bool
}

// Attribute is an attribute of the vertex shader.
type Attribute struct {
	Name string
	Type Type

	// Scalar is the type of its components, and Columns the number of
	// locations from Location.
	Scalar            Scalar
	Location, Columns int
}

// Texture is a sampler of a program, the texture of which is at the given
// binding of group 1, and the sampler at the next.
type Texture struct {
	Name     string
	Type     Type
	Binding  int
	Vertex   bool // whether the vertex shader has it
	Fragment bool // whether the fragment shader has it
}

// Block is a uniform block of a program, in a uniform buffer at the given
// binding of group 0.
type Block struct {
	Name     string
	Binding  int
	Size     int
	Vertex   bool
	Fragment bool
	Values   []Value
}

// Stage is a translated shader.
type Stage struct {
	// Code is the GLSL.
	Code string

	// Size is the size of its buffer of uniforms, which has the Uniforms;
	// it is 0 if it has none.
	Size     int
	Uniforms []Value

	// Viewport is the offset of the size of the viewport in pixels, a vec2,
	// in the buffer, for points; -1 if there is none.
	Viewport int
}

// Program is a translated program.
type Program struct {
	Vertex, Fragment Stage
	Attributes       []Attribute
	Textures         []Texture
	Blocks           []Block

	// Outputs has the types of the outputs of the fragment shader by
	// location, which are empty for those that it does not have.
	Outputs []Scalar

	// OutputNames has the names of the outputs, where those of an array
	// have the same.
	OutputNames []string
}

// variable is a global variable of a shader.
type variable struct {
	field
	quals    []string // as flat
	location int      // -1 if it has none
}

// block is a uniform block of a shader.
type block struct {
	name, inst string
	fields     []field
	body       []token
}

// shader is a shader that has been read.
type shader struct {
	fragment bool
	version  int
	structs  map[string][]field
	consts   map[string]int

	// head has the structs and constants, which come before the uniforms,
	// and body has the rest.
	head, body [][]token

	uniforms, in, out []variable
	blocks            []block

	// funcs has the functions that have parameters that are
	// samplers.
	funcs map[string]bool
}

// dropped has the qualifiers that there is no use for.
var dropped = map[string]bool{"highp": true, "mediump": true, "lowp": true, "invariant": true, "precise": true}

// renamed has the names that are not reserved in WebGL, but are here.
var renamed = map[string]bool{"sample": true, "buffer": true, "shared": true, "patch": true, "subroutine": true, "coherent": true, "restrict": true, "readonly": true, "writeonly": true, "texture1D": true, "sampler": true, "samplerShadow": true, "texture3D": true, "texture2DArray": true, "main": true, "dmat2": true, "atomic_uint": true}

// newFunctions has the functions that GLSL ES 1.00 does not have, which its
// shaders may have their own of, and later those that 3.00 does not have.
var (
	newFunctions   = strings.Fields("inverse transpose determinant outerProduct round roundEven trunc sinh cosh tanh asinh acosh atanh modf isnan isinf texture textureLod textureProj textureGrad textureProjLod textureProjGrad textureSize textureOffset texelFetch floatBitsToInt floatBitsToUint intBitsToFloat uintBitsToFloat packHalf2x16 unpackHalf2x16 packSnorm2x16 packUnorm2x16 unpackSnorm2x16 unpackUnorm2x16")
	laterFunctions = strings.Fields("fma ldexp frexp bitCount bitfieldExtract bitfieldInsert bitfieldReverse findLSB findMSB textureGather textureQueryLod textureQueryLevels interpolateAtCentroid barrier packUnorm4x8 packSnorm4x8 unpackUnorm4x8 unpackSnorm4x8 noise1 noise2 noise3 noise4 memoryBarrier dFdxFine dFdyFine fwidthFine dFdxCoarse dFdyCoarse fwidthCoarse")
)

// oldFunctions has the functions of GLSL ES 1.00 that have other names.
var oldFunctions = map[string]string{
	"texture2D": "texture", "textureCube": "texture", "texture2DProj": "textureProj",
	"texture2DLod": "textureLod", "texture2DProjLod": "textureProjLod", "textureCubeLod": "textureLod",
	"texture2DLodEXT": "textureLod", "texture2DProjLodEXT": "textureProjLod", "textureCubeLodEXT": "textureLod",
	"texture2DGradEXT": "textureGrad", "texture2DProjGradEXT": "textureProjGrad", "textureCubeGradEXT": "textureGrad",
	"shadow2DEXT": "texture", "shadow2DProjEXT": "textureProj",
}

// limits has the constants for the limits, which are those of WebGL 2.
var limits = map[string]string{
	"gl_MaxVertexAttribs": "16", "gl_MaxVertexUniformVectors": "1024", "gl_MaxFragmentUniformVectors": "1024", "gl_MaxVaryingVectors": "15",
	"gl_MaxVertexOutputVectors": "16", "gl_MaxFragmentInputVectors": "15", "gl_MaxVertexTextureImageUnits": "16", "gl_MaxCombinedTextureImageUnits": "32",
	"gl_MaxTextureImageUnits": "16", "gl_MaxDrawBuffers": "4", "gl_MinProgramTexelOffset": "( - 8 )", "gl_MaxProgramTexelOffset": "7",
}

// find returns the index of the end of the group that the token at the
// given index opens, or -1.
func find(toks []token, at int) int {
	depth := 0
	for i := at; i < len(toks); i++ {
		switch toks[i].text {
		case "(", "[", "{":
			depth++
		case ")", "]", "}":
			if depth--; depth == 0 {
				return i
			}
		}
	}
	return -1
}

// split returns the parts of the tokens between commas that are not in
// parentheses.
func split(toks []token) [][]token {
	if len(toks) == 0 {
		return nil
	}
	var parts [][]token
	start := 0
	for i := 0; i < len(toks); i++ {
		switch toks[i].text {
		case "(", "[", "{":
			if end := find(toks, i); end > 0 {
				i = end
			}
		case ",":
			parts = append(parts, toks[start:i])
			start = i + 1
		}
	}
	return append(parts, toks[start:])
}

// parse reads a shader.
func parse(src string, fragment bool, opts *Options) (*shader, error) {
	toks, version, err := preprocess(src, opts.Extensions)
	if err != nil {
		return nil, err
	}
	s := &shader{fragment: fragment, version: version, structs: map[string][]field{}, consts: map[string]int{}, funcs: map[string]bool{}}
	s.rename(&toks)
	for i := 0; i < len(toks); {
		if toks[i].text == ";" {
			i++
			continue
		}
		// A declaration ends with a ; and a function with its body.
		start, end := i, -1
		function := false
		for j := i; j < len(toks) && end < 0; j++ {
			switch toks[j].text {
			case ";":
				end = j + 1
			case "(", "[", "{":
				e := find(toks, j)
				if e < 0 {
					return nil, fmt.Errorf("ERROR: 0:%d: '%s' : syntax error, it does not end", toks[j].line, toks[j].text)
				}
				if toks[j].text == "{" && j > start && toks[j-1].text == ")" {
					function = true
					end = e + 1
				}
				j = e
			}
		}
		if end < 0 {
			return nil, fmt.Errorf("ERROR: 0:%d: '%s' : syntax error, a ; is missing", toks[start].line, toks[start].text)
		}
		i = end
		stmt := toks[start:end]
		if function {
			s.function(stmt)
			continue
		}
		if err := s.declaration(stmt[:len(stmt)-1]); err != nil {
			return nil, fmt.Errorf("ERROR: 0:%d: %w", toks[start].line, err)
		}
	}
	s.order()
	s.used()
	return s, nil
}

// order drops the prototypes of functions, for which naga needs those that
// a function calls before it: they are moved there, after the variables.
func (s *shader) order() {
	open := func(toks []token) int {
		return slices.IndexFunc(toks, func(t token) bool { return t.text == "(" || t.text == "=" })
	}
	var vars, funcs [][]token
	byName := map[string][]int{}
	found := false
	for _, toks := range s.body {
		at := open(toks)
		switch {
		case toks[len(toks)-1].text == "}" && at > 0:
			byName[toks[at-1].text] = append(byName[toks[at-1].text], len(funcs))
			funcs = append(funcs, toks)
		case at > 1 && toks[at].text == "(" && find(toks, at) == len(toks)-2:
			found = true
		default:
			vars = append(vars, toks)
		}
	}
	if !found {
		return
	}
	s.body = vars
	done := make([]bool, len(funcs))
	var add func(i int)
	add = func(i int) {
		if done[i] {
			return
		}
		done[i] = true
		// (what its body calls: with its own name, the other functions of the
		// name were before it, also those that call it)
		body := funcs[i][slices.IndexFunc(funcs[i], func(t token) bool { return t.text == "{" }):]
		for j, t := range body {
			if j+1 < len(body) && body[j+1].text == "(" {
				for _, k := range byName[t.text] {
					add(k)
				}
			}
		}
		s.body = append(s.body, funcs[i])
	}
	for i := range funcs {
		add(i)
	}
}

// used drops the uniforms, and the inputs of the vertex shader, that are not
// used, which programs do not have in WebGL either.
func (s *shader) used() {
	names := map[string]bool{}
	for _, b := range s.body {
		for _, t := range b {
			names[t.text] = true
		}
	}
	unused := func(v variable) bool { return !names[v.name] }
	s.uniforms = slices.DeleteFunc(s.uniforms, unused)
	if !s.fragment {
		s.in = slices.DeleteFunc(s.in, unused)
	}
}

// rename drops the qualifiers that there is no use for, and changes the
// names that are different.
func (s *shader) rename(toks *[]token) {
	in := *toks
	own := map[string]bool{}
	names := laterFunctions
	if s.version == 100 {
		names = append(slices.Clone(newFunctions), laterFunctions...)
	}
	for _, n := range names {
		own[n] = true
	}
	var out []token
	for i := 0; i < len(in); i++ {
		t := in[i]
		if i > 0 && in[i-1].text == "." {
			if renamed[t.text] {
				t.text = "webgl_" + t.text
			}
			out = append(out, t)
			continue
		}
		switch {
		case t.text == "precision":
			for i < len(in) && in[i].text != ";" {
				i++
			}
			continue
		case dropped[t.text]:
			// (invariant gl_Position; is a statement of its own)
			if t.text == "invariant" && i+2 < len(in) && in[i+2].text == ";" {
				i += 2
			}
			continue
		case t.text == "const" && i+1 < len(in) && (in[i+1].text == "in" || (len(out) > 0 && (out[len(out)-1].text == "(" || out[len(out)-1].text == ","))):
			continue // of a parameter
		case t.text == "void" && i > 0 && i+1 < len(in) && in[i-1].text == "(" && in[i+1].text == ")":
			continue
		case renamed[t.text] || own[t.text]:
			t.text = "webgl_" + t.text
		case builtins[t.text] != "" && i+1 < len(in) && in[i+1].text == "(":
			t.text = "webgl_es_" + t.text
		case s.version == 100 && oldFunctions[t.text] != "":
			t.text = oldFunctions[t.text]
		case limits[t.text] != "":
			t.text = limits[t.text]
		case t.text == "gl_DepthRange":
			t.text = "webgl_DepthRange"
		case t.text == "gl_VertexID":
			t.text = "webgl_VertexID"
		case t.text == "gl_InstanceID":
			t.text = "webgl_InstanceID"
		case t.text == "gl_PointSize":
			t.text = "webgl_PointSize"
		case t.text == "gl_PointCoord":
			t.text = "webgl_PointCoord"
		case t.text == "gl_FragDepthEXT":
			t.text = "gl_FragDepth"
		case t.text == "gl_FragColor":
			t.text = "webgl_FragColor"
		case t.text == "gl_FragData":
			t.text = "webgl_FragData"
		}
		out = append(out, t)
	}
	*toks = out
}

// integer returns the value of a constant expression.
func (s *shader) integer(toks []token) (int, error) {
	return evaluate(toks, func(name string) (int, bool) {
		v, ok := s.consts[name]
		return v, ok
	})
}

// arrays reads the sizes of arrays, as [2][3], at the given index,
// returning the index after them.
func (s *shader) arrays(toks []token, i int) ([]int, int, error) {
	var sizes []int
	for i < len(toks) && toks[i].text == "[" {
		end := find(toks, i)
		if end < 0 {
			return nil, i, fmt.Errorf("'[' : syntax error")
		}
		if end == i+1 {
			return nil, i, errUnsized
		}
		n, err := s.integer(toks[i+1 : end])
		if err != nil {
			return nil, i, err
		}
		if n <= 0 {
			return nil, i, fmt.Errorf("'%d' : array size must be greater than zero", n)
		}
		sizes = append(sizes, n)
		i = end + 1
	}
	return sizes, i, nil
}

var errUnsized = fmt.Errorf("an array has no size")

// fields reads the declaration of variables, or of the members of a
// struct or block.
func (s *shader) fields(toks []token) ([]field, error) {
	if len(toks) < 2 {
		return nil, fmt.Errorf("'%s' : syntax error", join(toks))
	}
	typ := toks[0].text
	outer, i, err := s.arrays(toks, 1)
	if err != nil {
		return nil, err
	}
	var fs []field
	for _, d := range split(toks[i:]) {
		if len(d) == 0 || !d[0].isIdent() {
			return nil, fmt.Errorf("'%s' : syntax error", join(toks))
		}
		inner, _, err := s.arrays(d, 1)
		if err != nil {
			return nil, err
		}
		fs = append(fs, field{name: d[0].text, typ: typ, array: append(inner, outer...)})
	}
	return fs, nil
}

// members reads the members of a struct or block, in its braces.
func (s *shader) members(toks []token) ([]field, error) {
	var fs []field
	start := 0
	for i, t := range toks {
		if t.text != ";" {
			continue
		}
		stmt := toks[start:i]
		start = i + 1
		if len(stmt) > 0 && stmt[0].text == "layout" {
			stmt = stmt[find(stmt, 1)+1:]
		}
		f, err := s.fields(stmt)
		if err != nil {
			return nil, err
		}
		fs = append(fs, f...)
	}
	return fs, nil
}

// function adds a function.
func (s *shader) function(toks []token) {
	open := slices.IndexFunc(toks, func(t token) bool { return t.text == "(" })
	if open > 0 {
		for _, p := range toks[open:find(toks, open)] {
			if t := basicTypes[p.text]; t != nil && t.scalar == Sampler {
				s.funcs[toks[open-1].text] = true
			}
		}
	}
	s.body = append(s.body, s.copyArrays(toks))
}

// copyArrays makes the declarations of variables that are arrays that are a
// member of a struct, as in T x[2] = s.xs;, copy each element: the arrays in
// structs have other strides, which makes them other types for naga.
func (s *shader) copyArrays(toks []token) []token {
	var out []token
	for i := 0; i < len(toks); i++ {
		out = append(out, toks[i])
		if t := toks[i].text; t != "{" && t != "}" && t != ";" {
			continue
		}
		rest := toks[i+1:]
		if len(rest) > 0 && rest[0].text == "const" {
			rest = rest[1:]
		}
		eq := slices.IndexFunc(rest, func(t token) bool { return t.text == "=" || t.text == ";" })
		if eq < 5 || rest[eq].text == ";" || !rest[0].isIdent() {
			continue
		}
		open := slices.IndexFunc(rest, func(t token) bool { return t.text == "[" })
		if open != 1 && (open != 2 || !rest[1].isIdent()) { // T[2] x or T x[2]
			continue
		}
		sizes, end, err := s.arrays(rest, open)
		if err != nil || len(sizes) != 1 || eq != end+2-open {
			continue
		}
		name := rest[1]
		if open == 1 {
			name = rest[end]
		}
		n := slices.IndexFunc(rest[eq:], func(t token) bool { return t.text == ";" })
		if n < 0 {
			continue
		}
		from := rest[eq+1 : eq+n]
		if !slices.ContainsFunc(from, func(t token) bool { return t.text == "." }) ||
			slices.ContainsFunc(from, func(t token) bool {
				return t.text != "." && t.text != "[" && t.text != "]" && !t.isIdent() && !isDigit(t.text[0])
			}) {
			continue
		}
		add := func(text string) { out = append(out, token{text: text, line: name.line}) }
		out = append(out, rest[:eq]...)
		add(";")
		for k := range sizes[0] {
			index := func() { add("["); add(fmt.Sprint(k)); add("]") }
			out = append(out, name)
			index()
			add("=")
			out = append(out, from...)
			index()
			if k < sizes[0]-1 {
				add(";")
			}
		}
		i = len(toks) - len(rest) + eq + n - 1 // (its ; is next)
	}
	return out
}

// declaration reads a declaration that is not a function.
func (s *shader) declaration(toks []token) error {
	all := toks
	kind := ""
	loc := -1
	var quals []string
quals:
	for len(toks) > 0 {
		switch q := toks[0].text; q {
		case "layout":
			if len(toks) < 2 || find(toks, 1) < 0 {
				return fmt.Errorf("'layout' : syntax error")
			}
			end := find(toks, 1)
			for _, l := range split(toks[2:end]) {
				if len(l) > 2 && l[0].text == "location" {
					var err error
					if loc, err = s.integer(l[2:]); err != nil {
						return err
					}
				}
			}
			toks = toks[end:]
		case "attribute":
			kind = "in"
		case "varying":
			kind = "out"
			if s.fragment {
				kind = "in"
			}
		case "in", "out", "uniform", "const":
			kind = q
		case "flat", "centroid":
			quals = append(quals, q)
		case "smooth":
		default:
			break quals
		}
		toks = toks[1:]
	}
	if len(toks) == 0 {
		return nil // as for layout(std140) uniform;
	}
	// a struct, which may have variables too
	if toks[0].text == "struct" {
		open := slices.IndexFunc(toks, func(t token) bool { return t.text == "{" })
		if open < 0 {
			return fmt.Errorf("'struct' : syntax error")
		}
		name := token{text: fmt.Sprintf("webgl_struct%d", len(s.structs)), line: toks[0].line}
		if open > 1 {
			name = toks[1]
		}
		end := find(toks, open)
		fs, err := s.members(toks[open+1 : end])
		if err != nil {
			return err
		}
		s.structs[name.text] = fs
		def := append([]token{toks[0], name}, toks[open:end+1]...)
		s.head = append(s.head, append(def, token{text: ";"}))
		if end+1 == len(toks) {
			return nil
		}
		toks = append([]token{name}, toks[end+1:]...)
		all = toks
		if kind == "const" {
			all = append([]token{{text: "const"}}, toks...)
		}
	}
	if kind == "uniform" && len(toks) > 1 && toks[1].text == "{" {
		end := find(toks, 1)
		fs, err := s.members(toks[2:end])
		if err != nil {
			return err
		}
		b := block{name: toks[0].text, fields: fs, body: toks[1 : end+1]}
		if end+1 < len(toks) {
			if end+2 < len(toks) {
				return fmt.Errorf("'%s' : arrays of uniform blocks are not supported", b.name)
			}
			b.inst = toks[end+1].text
		}
		s.blocks = append(s.blocks, b)
		return nil
	}
	if kind == "const" || kind == "" {
		stmt := append(slices.Clone(all), token{text: ";"})
		if kind == "" {
			s.body = append(s.body, stmt)
			return nil
		}
		s.head = append(s.head, stmt)
		if toks[0].text == "int" || toks[0].text == "uint" {
			for _, d := range split(toks[1:]) {
				if len(d) > 2 && d[1].text == "=" {
					if v, err := s.integer(d[2:]); err == nil {
						s.consts[d[0].text] = v
					}
				}
			}
		}
		return nil
	}
	fs, err := s.fields(toks)
	if err != nil {
		return err
	}
	for _, f := range fs {
		v := variable{field: f, quals: quals, location: loc}
		switch kind {
		case "uniform":
			s.uniforms = append(s.uniforms, v)
		case "in":
			s.in = append(s.in, v)
		case "out":
			s.out = append(s.out, v)
		}
	}
	return nil
}

// textureName and samplerName are the names of the parts of a sampler.
func textureName(name string) string { return "webgl_t_" + name }
func samplerName(name string) string { return "webgl_s_" + name }

// textures returns the variables of the uniforms that are samplers, one
// for each element of an array.
func (s *shader) textures() []variable {
	var vs []variable
	for _, u := range s.uniforms {
		ti := basicTypes[u.typ]
		switch {
		case ti == nil || ti.scalar != Sampler:
		case len(u.array) > 0:
			for i := range u.array[0] {
				vs = append(vs, variable{field: field{name: fmt.Sprintf("%s[%d]", u.name, i), typ: u.typ}})
			}
		default:
			vs = append(vs, u)
		}
	}
	return vs
}

// elementName returns the name in the code for that of a sampler, which
// may be an element, as tex[1].
func elementName(name string) string {
	return strings.NewReplacer("[", "_", "]", "").Replace(name)
}

// uses returns the tokens of a function or global variable with the uses
// of samplers and of uniforms that are bools changed.
func (s *shader) uses(toks []token) ([]token, error) {
	samplers := map[string]variable{}
	bools := map[string]variable{}
	for _, u := range s.uniforms {
		switch ti := basicTypes[u.typ]; {
		case ti == nil:
		case ti.scalar == Sampler:
			samplers[u.name] = u
		case ti.scalar == Bool:
			bools[u.name] = u
		}
	}
	var out []token
	add := func(line int, code string) {
		for _, t := range lex(code) {
			t.line = line
			out = append(out, t)
		}
	}
	at := 0
	// the parameters, which may be samplers and hide uniforms
	if len(toks) > 2 && toks[2].text == "(" {
		end := find(toks, 2)
		out = append(out, toks[:3]...)
		for i, p := range split(toks[3:end]) {
			if i > 0 {
				out = append(out, token{text: ",", line: toks[2].line})
			}
			q := p
			for len(q) > 0 && (q[0].text == "in" || q[0].text == "out" || q[0].text == "inout") {
				q = q[1:]
			}
			if len(q) == 0 {
				continue
			}
			ti := basicTypes[q[0].text]
			name := ""
			if len(q) > 1 {
				name = q[1].text
			}
			delete(bools, name)
			delete(samplers, name)
			if ti == nil || ti.scalar != Sampler {
				out = append(out, p...)
				continue
			}
			if len(q) > 2 {
				return nil, fmt.Errorf("ERROR: 0:%d: '%s' : arrays of samplers as parameters are not supported", q[0].line, name)
			}
			samplers[name] = variable{field: field{name: name, typ: q[0].text}}
			add(q[0].line, ti.texture+" "+textureName(name)+" , "+ti.sampler+" "+samplerName(name))
		}
		at = end
	}
	var calls []string // the function of each open parenthesis
	for i := at; i < len(toks); i++ {
		t := toks[i]
		if i > 0 && toks[i-1].text == "." {
			out = append(out, t)
			continue
		}
		switch t.text {
		case "(":
			name := ""
			if i > 0 {
				name = toks[i-1].text
			}
			calls = append(calls, name)
		case ")":
			if len(calls) > 0 {
				calls = calls[:len(calls)-1]
			}
		}
		if t.text == "webgl_FragData" && i+1 < len(toks) && toks[i+1].text == "[" {
			end := find(toks, i+1)
			n, err := s.integer(toks[i+2 : end])
			if err != nil {
				return nil, fmt.Errorf("ERROR: 0:%d: 'gl_FragData' : %w", t.line, err)
			}
			add(t.line, fmt.Sprintf("webgl_FragData%d", n))
			i = end
			continue
		}
		// The vertex shader has no derivatives to choose a level with, so
		// that it has the first one.
		if lod := map[string]string{"texture": "textureLod", "textureProj": "textureProjLod"}[t.text]; lod != "" && !s.fragment && i+1 < len(toks) && toks[i+1].text == "(" {
			end := find(toks, i+1)
			args := split(toks[i+2 : end])
			if len(args) >= 2 {
				call := []token{t, toks[i+1]}
				call[0].text = lod
				call = append(call, args[0]...)
				call = append(append(call, token{text: ",", line: t.line}), args[1]...)
				for _, z := range lex(", 0.0 )") {
					z.line = t.line
					call = append(call, z)
				}
				toks = append(append(slices.Clone(toks[:i]), call...), toks[end+1:]...)
				t = toks[i]
			}
		}
		if u, ok := samplers[t.text]; ok {
			name := t.text
			if len(u.array) > 0 {
				if i+1 >= len(toks) || toks[i+1].text != "[" {
					return nil, fmt.Errorf("ERROR: 0:%d: '%s' : arrays of samplers as arguments are not supported", t.line, t.text)
				}
				end := find(toks, i+1)
				n, err := s.integer(toks[i+2 : end])
				if err != nil {
					return nil, fmt.Errorf("ERROR: 0:%d: '%s' : the index of an array of samplers must be constant: %w", t.line, t.text, err)
				}
				name = fmt.Sprintf("%s_%d", name, n)
				i = end
			}
			if len(calls) > 0 && s.funcs[calls[len(calls)-1]] {
				add(t.line, textureName(name)+" , "+samplerName(name))
			} else {
				add(t.line, u.typ+" ( "+textureName(name)+" , "+samplerName(name)+" )")
			}
			continue
		}
		if u, ok := bools[t.text]; ok {
			use := []token{t}
			if i+1 < len(toks) && toks[i+1].text == "[" {
				end := find(toks, i+1)
				use = append(use, toks[i+1:end+1]...)
				i = end
			}
			if rows := basicTypes[u.typ].rows; rows > 1 {
				add(t.line, "notEqual (")
				out = append(out, use...)
				add(t.line, fmt.Sprintf(", ivec%d ( 0 ) )", rows))
			} else {
				add(t.line, "(")
				out = append(out, use...)
				add(t.line, "!= 0 )")
			}
			continue
		}
		out = append(out, t)
	}
	return out, nil
}

// has returns whether the shader has the given name.
func (s *shader) has(name string) bool {
	for _, b := range s.body {
		for _, t := range b {
			if t.text == name {
				return true
			}
		}
	}
	return false
}

// parts returns the variables with a location each for the given variable:
// itself, the columns of a matrix, or the elements of an array, with the
// code for each in the variable.
func (s *shader) parts(v variable) (typ string, names, code []string, err error) {
	ti := basicTypes[v.typ]
	if ti == nil || len(v.array) > 1 {
		return "", nil, nil, fmt.Errorf("'%s' : varyings that are structs or arrays of arrays are not supported", v.name)
	}
	typ = v.typ
	n := 1
	if len(v.array) > 0 {
		n = v.array[0]
	}
	if ti.cols > 1 {
		typ = fmt.Sprintf("vec%d", ti.rows)
	}
	if n == 1 && ti.cols == 1 && len(v.array) == 0 {
		return typ, []string{v.name}, []string{v.name}, nil
	}
	for i := range n {
		for c := range ti.cols {
			at := v.name
			if len(v.array) > 0 {
				at += fmt.Sprintf("[%d]", i)
			}
			if ti.cols > 1 {
				at += fmt.Sprintf("[%d]", c)
			}
			code = append(code, at)
			names = append(names, fmt.Sprintf("webgl_p_%s_%d", v.name, len(names)))
		}
	}
	return
}

// builder makes the code of a stage.
type builder struct {
	*shader
	head, before, after strings.Builder
}

// variable declares a variable with the given qualifier, in or out, at
// the given location, returning the next one.
func (b *builder) variable(v variable, dir string, loc int) (int, error) {
	typ, names, code, err := b.parts(v)
	if err != nil {
		return 0, err
	}
	quals := strings.Join(v.quals, " ")
	if sc := basicTypes[typ].scalar; sc != Float && (dir == "out") != b.fragment {
		quals = "flat" // (attributes and outputs of fragments have none)
	}
	for i, n := range names {
		fmt.Fprintf(&b.head, "layout(location=%d) %s %s %s;\n", loc, quals, dir+" "+typ, n)
		loc++
		if n == code[i] {
			continue
		}
		if dir == "in" {
			fmt.Fprintf(&b.before, "\t%s = %s;\n", code[i], n)
		} else {
			fmt.Fprintf(&b.after, "\t%s = %s;\n", n, code[i])
		}
	}
	if names[0] != v.name {
		b.global(v)
	}
	return loc, nil
}

// global declares a variable that is not an input or output.
func (b *builder) global(v variable) {
	fmt.Fprintf(&b.head, "%s %s%s;\n", v.typ, v.name, arrayText(v.array))
}

// depthRange is gl_DepthRange, for the default range, which is what nearly
// all have.
const depthRange = `struct webgl_DepthRangeParameters { float near; float far; float diff; };
const webgl_DepthRangeParameters webgl_DepthRange = webgl_DepthRangeParameters(0.0, 1.0, 1.0);
`

const modf = `float modf(float x, out float i) { i = trunc(x); return x - i; }
vec2 modf(vec2 x, out vec2 i) { i = trunc(x); return x - i; }
vec3 modf(vec3 x, out vec3 i) { i = trunc(x); return x - i; }
vec4 modf(vec4 x, out vec4 i) { i = trunc(x); return x - i; }
`

// Translate translates the vertex and fragment shaders of a program. The
// errors are as the logs of WebGL have them.
func Translate(vertex, fragment string, opts Options) (*Program, error) {
	vs, err := parse(vertex, false, &opts)
	if err != nil {
		return nil, fmt.Errorf("vertex shader: %w", err)
	}
	fs, err := parse(fragment, true, &opts)
	if err != nil {
		return nil, fmt.Errorf("fragment shader: %w", err)
	}
	if vs.version != fs.version {
		return nil, fmt.Errorf("the versions of the shaders are not the same")
	}
	return (&Program{}).translate(&builder{shader: vs}, &builder{shader: fs}, opts)
}

// translate sets the program to that of the shaders, returning it.
func (p *Program) translate(vb, fb *builder, opts Options) (*Program, error) {
	if err := p.attributes(vb, &opts); err != nil {
		return nil, err
	}
	points, err := p.varyings(vb, fb)
	if err != nil {
		return nil, err
	}
	if err := p.outputs(fb); err != nil {
		return nil, err
	}
	for i, b := range []*builder{vb, fb} {
		if err := p.resources(b); err != nil {
			return nil, fmt.Errorf("%s shader: %w", []string{"vertex", "fragment"}[i], err)
		}
	}
	// the variables that are built in
	id, instance := "int(gl_VertexIndex)", "int(gl_InstanceIndex)"
	if opts.Points {
		id, instance = instance, "0"
		fmt.Fprintf(&vb.head, "layout(location=%d) out vec2 webgl_PointCoord;\n", points)
		fmt.Fprintf(&fb.head, "layout(location=%d) in vec2 webgl_PointCoord;\n", points)
		// Points are drawn as squares: the size is in pixels, and the first
		// row of their coordinates is at the top.
		vb.after.WriteString(`	const vec2 corners[6] = vec2[6](vec2(-1.0, -1.0), vec2(1.0, -1.0), vec2(-1.0, 1.0), vec2(-1.0, 1.0), vec2(1.0, -1.0), vec2(1.0, 1.0));
	vec2 corner = corners[int(gl_VertexIndex) % 6];
	webgl_PointCoord = vec2(corner.x * 0.5 + 0.5, 0.5 - corner.y * 0.5);
	gl_Position.xy += corner * webgl_PointSize / webgl_viewport * gl_Position.w;
`)
	} else if fb.has("webgl_PointCoord") {
		fb.head.WriteString("vec2 webgl_PointCoord;\n")
	}
	vb.head.WriteString("float webgl_PointSize = 1.0;\nint webgl_VertexID;\nint webgl_InstanceID;\n")
	fmt.Fprintf(&vb.before, "\twebgl_VertexID = %s;\n\twebgl_InstanceID = %s;\n", id, instance)
	vb.after.WriteString("\tgl_Position = vec4(gl_Position.x, -gl_Position.y, (gl_Position.z + gl_Position.w) * 0.5, gl_Position.w);\n")

	if p.Vertex, err = p.stage(vb, 0, opts.Points); err != nil {
		return nil, fmt.Errorf("vertex shader: %w", err)
	}
	if p.Fragment, err = p.stage(fb, 1, false); err != nil {
		return nil, fmt.Errorf("fragment shader: %w", err)
	}
	return p, nil
}

// attributes declares the attributes, at the locations that are given in
// the shader, else in the options, else those that are left.
func (p *Program) attributes(b *builder, opts *Options) error {
	var used [64]bool
	place := func(v variable) error {
		ti := basicTypes[v.typ]
		if ti == nil || len(v.array) > 0 {
			return fmt.Errorf("'%s' : attributes cannot be structs or arrays", v.name)
		}
		if v.location < 0 {
			for v.location = 0; slices.Contains(used[v.location:v.location+ti.cols], true); v.location++ {
			}
		}
		if v.location+ti.cols > 16 {
			return fmt.Errorf("there are too many attributes")
		}
		for c := range ti.cols {
			used[v.location+c] = true
		}
		p.Attributes = append(p.Attributes, Attribute{Name: v.name, Type: ti.gl, Scalar: ti.scalar, Location: v.location, Columns: ti.cols})
		_, err := b.variable(v, "in", v.location)
		return err
	}
	var rest []variable
	for _, v := range b.in {
		if l, ok := opts.Locations[v.name]; ok && v.location < 0 {
			v.location = l
		}
		if v.location < 0 {
			rest = append(rest, v)
		} else if err := place(v); err != nil {
			return err
		}
	}
	for _, v := range rest {
		if err := place(v); err != nil {
			return err
		}
	}
	return nil
}

// varyings declares the varyings, which match by name, returning the
// location after them.
func (p *Program) varyings(vb, fb *builder) (int, error) {
	loc := 0
	for _, v := range fb.in {
		i := slices.IndexFunc(vb.out, func(o variable) bool { return o.name == v.name })
		if i < 0 {
			if fb.has(v.name) {
				return 0, fmt.Errorf("FRAGMENT varying %s does not match any VERTEX varying", v.name)
			}
			fb.global(v)
			continue
		}
		o := vb.out[i]
		if o.typ != v.typ || !slices.Equal(o.array, v.array) {
			return 0, fmt.Errorf("types of varying %s differ between VERTEX and FRAGMENT shaders", v.name)
		}
		o.quals = v.quals
		if _, err := vb.variable(o, "out", loc); err != nil {
			return 0, err
		}
		var err error
		if loc, err = fb.variable(v, "in", loc); err != nil {
			return 0, err
		}
	}
	// (those that the fragment shader does not have are only variables)
	for _, o := range vb.out {
		if !slices.ContainsFunc(fb.in, func(v variable) bool { return o.name == v.name }) {
			vb.global(o)
		}
	}
	return loc, nil
}

// outputs declares the outputs of the fragment shader.
func (p *Program) outputs(b *builder) error {
	outs := b.out
	if b.version == 100 {
		if b.has("webgl_FragColor") {
			outs = []variable{{field: field{name: "webgl_FragColor", typ: "vec4"}, location: 0}}
		} else if b.has("webgl_FragData") {
			for i := range 4 {
				outs = append(outs, variable{field: field{name: fmt.Sprintf("webgl_FragData%d", i), typ: "vec4"}, location: i})
			}
		}
	}
	next := 0
	for _, v := range outs {
		if v.location < 0 {
			v.location = next
		}
		var err error
		if next, err = b.variable(v, "out", v.location); err != nil {
			return err
		}
		for len(p.Outputs) < next {
			p.Outputs, p.OutputNames = append(p.Outputs, basicTypes[v.typ].scalar), append(p.OutputNames, v.name)
		}
	}
	return nil
}

// resources adds the textures and blocks of a stage, which are shared by
// name.
func (p *Program) resources(b *builder) error {
	for _, t := range b.textures() {
		i := slices.IndexFunc(p.Textures, func(o Texture) bool { return o.Name == t.name })
		ti := basicTypes[t.typ]
		if i < 0 {
			i = len(p.Textures)
			p.Textures = append(p.Textures, Texture{Name: t.name, Type: ti.gl, Binding: 2 * i})
		} else if p.Textures[i].Type != ti.gl {
			return fmt.Errorf("types of uniform '%s' differ between VERTEX and FRAGMENT shaders", t.name)
		}
		pt := &p.Textures[i]
		if b.fragment {
			pt.Fragment = true
		} else {
			pt.Vertex = true
		}
		name := elementName(t.name)
		fmt.Fprintf(&b.head, "layout(set=1, binding=%d) uniform %s %s;\nlayout(set=1, binding=%d) uniform %s %s;\n", pt.Binding, ti.texture, textureName(name), pt.Binding+1, ti.sampler, samplerName(name))
	}
	l := &layout{structs: b.structs, std140: true}
	for _, bl := range b.blocks {
		i := slices.IndexFunc(p.Blocks, func(o Block) bool { return o.Name == bl.name })
		if i < 0 {
			i = len(p.Blocks)
			nb := Block{Name: bl.name, Binding: 2 + i}
			l.structs[bl.name] = bl.fields
			prefix := ""
			if bl.inst != "" {
				prefix = bl.name + "."
			}
			vals, err := l.values(nil, "", bl.name, nil, 0)
			if err != nil {
				return err
			}
			for j := range vals {
				vals[j].Name = prefix + strings.TrimPrefix(vals[j].Name, ".")
			}
			nb.Values = vals
			if _, nb.Size, err = l.place(bl.name, nil); err != nil {
				return err
			}
			delete(l.structs, bl.name)
			p.Blocks = append(p.Blocks, nb)
		}
		pb := &p.Blocks[i]
		if b.fragment {
			pb.Fragment = true
		} else {
			pb.Vertex = true
		}
		if slices.ContainsFunc(bl.fields, func(f field) bool { return l.odd(f.typ, f.array) }) {
			b.unpack(bl, pb)
			continue
		}
		fmt.Fprintf(&b.head, "layout(std140, set=0, binding=%d) uniform webgl_b_%s %s %s;\n", pb.Binding, bl.name, join(bl.body), bl.inst)
	}
	return nil
}

// unpack declares a block that naga does not place as std140 does (see
// [layout.odd]) as an array of vectors, from which its members, as
// variables, are read first.
func (b *builder) unpack(bl block, pb *Block) {
	data := "webgl_d_" + bl.name
	fmt.Fprintf(&b.head, "layout(std140, set=0, binding=%d) uniform webgl_b_%s { vec4 %s[%d]; };\n", pb.Binding, bl.name, data, (pb.Size+15)/16)
	if bl.inst != "" {
		fmt.Fprintf(&b.head, "struct webgl_c_%s {\n", bl.name)
	}
	for _, f := range bl.fields {
		fmt.Fprintf(&b.head, "%s %s%s;\n", f.typ, f.name, arrayText(f.array))
	}
	if bl.inst != "" {
		fmt.Fprintf(&b.head, "};\nwebgl_c_%s %s;\n", bl.name, bl.inst)
	}
	for _, v := range pb.Values {
		name, isArray := strings.CutSuffix(v.Name, "[0]")
		if bl.inst != "" {
			name = bl.inst + strings.TrimPrefix(name, bl.name)
		}
		for i := range v.Count {
			el := name
			if isArray {
				el = fmt.Sprintf("%s[%d]", name, i)
			}
			for c := range v.Columns {
				at := v.Offset + i*v.Stride + c*v.ColumnStride
				from := fmt.Sprintf("%s[%d].%s", data, at/16, "xyzw"[at%16/4:][:v.Rows])
				switch v.Scalar {
				case Int:
					from = "floatBitsToInt(" + from + ")"
				case Uint:
					from = "floatBitsToUint(" + from + ")"
				case Bool:
					if from = "floatBitsToUint(" + from + ")"; v.Rows == 1 {
						from += " != 0u"
					} else {
						from = fmt.Sprintf("notEqual(%s, uvec%d(0u))", from, v.Rows)
					}
				}
				col := ""
				if v.Columns > 1 {
					col = fmt.Sprintf("[%d]", c)
				}
				fmt.Fprintf(&b.before, "\t%s%s = %s;\n", el, col, from)
			}
		}
	}
}

// stage returns the code of a stage, with its uniforms at the given
// binding, and the size of the viewport after them for points.
func (p *Program) stage(b *builder, binding int, points bool) (Stage, error) {
	st := Stage{Viewport: -1}
	var code strings.Builder
	code.WriteString("#version 450\n")
	write := func(toks []token) {
		line := 0
		for _, t := range toks {
			if t.line != line && line != 0 {
				code.WriteByte('\n')
			}
			line = t.line
			code.WriteString(t.text)
			code.WriteByte(' ')
		}
		code.WriteByte('\n')
	}
	for _, h := range b.shader.head {
		write(h)
	}
	l := &layout{structs: b.structs}
	var members strings.Builder
	add := func(typ string, array []int, name string) (int, error) {
		align, size, err := l.place(typ, array)
		if err != nil {
			return 0, fmt.Errorf("ERROR: 0:0: %w", err)
		}
		at := roundUp(st.Size, align)
		st.Size = at + size
		fmt.Fprintf(&members, "\t%s %s%s;\n", typ, name, arrayText(array))
		return at, nil
	}
	for _, u := range b.uniforms {
		ti := basicTypes[u.typ]
		typ := u.typ
		if ti != nil {
			switch ti.scalar {
			case Sampler:
				continue
			case Bool:
				typ = "int"
				if ti.rows > 1 {
					typ = fmt.Sprintf("ivec%d", ti.rows)
				}
			}
		}
		name, first := u.name, len(st.Uniforms)
		if l.hasArray(u.typ) {
			name = "webgl_u_" + name
		}
		at, err := add(typ, u.array, name)
		if err != nil {
			return st, err
		}
		if st.Uniforms, err = l.values(st.Uniforms, u.name, u.typ, u.array, at); err != nil {
			return st, err
		}
		if name == u.name {
			continue
		}
		// The arrays of structs have other strides in the buffer than where
		// the structs are declared, which makes them other types for naga, so
		// that no function takes them (as the atmosphere of three-geospatial:
		// Unknown function 'GetScattering'): the shader uses a copy.
		fmt.Fprintf(&b.head, "%s %s%s;\n", u.typ, u.name, arrayText(u.array))
		for _, v := range st.Uniforms[first:] {
			base, isArray := strings.CutSuffix(v.Name, "[0]")
			for i := range v.Count {
				el := base
				if isArray {
					el = fmt.Sprintf("%s[%d]", base, i)
				}
				fmt.Fprintf(&b.before, "\t%s = webgl_u_%s;\n", el, el)
			}
		}
	}
	if points {
		var err error
		if st.Viewport, err = add("vec2", nil, "webgl_viewport"); err != nil {
			return st, err
		}
	}
	if st.Size > 0 {
		st.Size = roundUp(st.Size, 16)
		fmt.Fprintf(&code, "layout(std430, set=0, binding=%d) readonly buffer webgl_uniforms {\n%s};\n", binding, members.String())
	}
	code.WriteString(b.head.String())
	if b.has("webgl_DepthRange") {
		code.WriteString(depthRange)
	}
	if b.has("modf") {
		code.WriteString(modf)
	}
	for _, name := range slices.Sorted(maps.Keys(builtins)) {
		if n := "webgl_es_" + name; b.has(n) {
			code.WriteString(strings.ReplaceAll(builtins[name], "NAME", n))
		}
	}
	for _, s := range b.body {
		u, err := b.uses(s)
		if err != nil {
			return st, err
		}
		write(u)
	}
	fmt.Fprintf(&code, "void main() {\n%s\twebgl_main();\n%s}\n", b.before.String(), b.after.String())
	st.Code = code.String()
	return st, nil
}

// Check returns the first error in a shader that is found without the other
// one of its program.
func Check(src string, fragment bool, opts Options) error {
	s, err := parse(src, fragment, &opts)
	if err != nil {
		return err
	}
	if !s.has("webgl_main") {
		return fmt.Errorf("ERROR: 0:1: 'main' : function missing")
	}
	return nil
}

// TranslateOne translates one shader without the other one of its program,
// for the errors that only a compiler of the code finds.
func TranslateOne(src string, fragment bool, opts Options) (*Stage, error) {
	s, err := parse(src, fragment, &opts)
	if err != nil {
		return nil, err
	}
	empty := "void main() {}"
	if s.version != 100 {
		empty = "#version 300 es\n" + empty
	}
	other, err := parse(empty, !fragment, &opts)
	if err != nil {
		return nil, err
	}
	vb, fb := &builder{shader: s}, &builder{shader: other}
	if fragment {
		other.out = slices.Clone(s.in)
		vb, fb = fb, vb
	}
	p := &Program{}
	st, err := p.translate(vb, fb, opts)
	if err != nil {
		return nil, err
	}
	if fragment {
		return &st.Fragment, nil
	}
	return &st.Vertex, nil
}
