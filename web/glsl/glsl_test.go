// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package glsl

import (
	"encoding/binary"
	"math"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPreprocess(t *testing.T) {
	tests := []struct{ src, want string }{
		{"a // b\nc /* d\n e */ f", "a c f"},
		{"#define N 3\n#if N > 2 && defined(N) && !defined M\nN\n#else\nno\n#endif", "3"},
		{"#if 0\na\n#elif 1\nb\n#elif 1\nc\n#else\nd\n#endif", "b"},
		{"#if 0\n#if 1\na\n#else\nb\n#endif\n#endif\nc", "c"},
		{"#define F(a, b) (a * b)\nF(1, G(2, 3)) F", "( 1 * G ( 2 , 3 ) ) F"},
		{"#define F(x) x\n#define G F(\nF(\n1) F (2)", "1 2"},
		{"#define x x + y\n#define y x\nx", "x + x"},
		{"#define A (1)\nA", "( 1 )"},
		{"#ifdef GL_ES\n1.0e-3 .5 0x1Fu a.x\n#endif", "1.0e-3 .5 0x1Fu a . x"},
		{"#define A \\\n 1\nA __LINE__", "1 3"},
		{"#version 300 es\n__VERSION__", "300"},
		{"#undef GL_ES\n#ifndef GL_ES\nok\n#endif", "ok"},
	}
	for _, tt := range tests {
		got, _, err := preprocess(tt.src, nil)
		assert.NoError(t, err, tt.src)
		assert.Equal(t, tt.want, join(got), tt.src)
	}
	for src, want := range map[string]string{
		"\n#error bad thing": "0:2: #error: bad thing",
		"#if 1":              "#endif is missing",
		"#endif":             "there is no #if",
		"#define F(a) a\nF(": "do not end",
	} {
		_, _, err := preprocess(src, nil)
		assert.ErrorContains(t, err, want, src)
	}
}

const testVertex = `#version 300 es
uniform float scales[3];
uniform vec4 unused;
in vec4 pos, none;
in mat3 turn;
layout(location = 1) in ivec2 ids;
out mat3 vTurn;
flat out int vID;
void main() { gl_Position = pos * scales[1]; vTurn = turn; vID = ids.x + gl_VertexID; }`

// TestLayout tests where the uniforms, attributes and textures are.
func TestLayout(t *testing.T) {
	p, err := Translate(testVertex, `#version 300 es
precision highp float;
struct Light { vec3 color; float power; };
uniform Light lights[2];
uniform mat3 m;
uniform bool on;
uniform mat2 small[2];
uniform sampler2D a, b[2];
layout(std140) uniform Camera { vec3 eye; float far; float w[2]; } cam;
in mat3 vTurn;
flat in int vID;
out vec4 color;
vec4 get(sampler2D s, vec2 at) { return texture(s, at); }
void main() { color = get(b[1], cam.eye.xy) + texture(a, small[1][0]) + vec4(m * vTurn * lights[1].color, on ? cam.w[1] : 0.0); }`, Options{Locations: map[string]int{"pos": 2}})
	require.NoError(t, err)
	at := map[string][]int{}
	for _, u := range p.Fragment.Uniforms {
		at[u.Name] = []int{u.Offset, u.Count, u.Stride, u.ColumnStride}
	}
	assert.Equal(t, map[string][]int{
		"lights[0].color": {0, 1, 0, 16}, "lights[0].power": {12, 1, 0, 4}, "lights[1].color": {16, 1, 0, 16}, "lights[1].power": {28, 1, 0, 4},
		"m": {32, 1, 0, 16}, "on": {80, 1, 0, 4}, "small[0]": {88, 2, 16, 8},
	}, at)
	assert.Equal(t, 128, p.Fragment.Size)
	assert.Equal(t, 16, p.Vertex.Size)
	assert.Equal(t, []Attribute{{"pos", 0x8B52, Float, 2, 1}, {"ids", 0x8B53, Int, 1, 1}, {"turn", 0x8B5B, Float, 3, 3}}, p.Attributes)
	assert.Equal(t, []Texture{{"a", 0x8B5E, 0, false, true}, {"b[0]", 0x8B5E, 2, false, true}, {"b[1]", 0x8B5E, 4, false, true}}, p.Textures)
	require.Len(t, p.Blocks, 1)
	assert.Equal(t, 48, p.Blocks[0].Size)
	assert.Equal(t, "Camera.w[0]", p.Blocks[0].Values[2].Name)
	assert.Equal(t, []Scalar{Float}, p.Outputs)
}

func TestTranslateErrors(t *testing.T) {
	vs := "void main() { gl_Position = vec4(0); }"
	for fs, want := range map[string]string{
		"varying vec2 v; void main() { gl_FragColor = v.xyxy; }":                                          "varying v does not match",
		"uniform sampler2D s[2]; uniform int i; void main() { gl_FragColor = texture2D(s[i], vec2(0)); }": "must be constant",
		"void main() {":                               "it does not end",
		"uniform vec3 v":                              "a ; is missing",
		"uniform Foo f; void main() { f; }":           "undeclared type",
		"#version 300 es\nout vec4 c; void main() {}": "versions",
	} {
		_, err := Translate(vs, fs, Options{})
		assert.ErrorContains(t, err, want, fs)
	}
}

// TestOwnFunctions tests that functions of shaders that have the names of
// later ones are their own.
func TestOwnFunctions(t *testing.T) {
	p, err := Translate("void main() { gl_Position = vec4(0); }", "precision mediump float; float round(float x) { return x; } void main() { float sample = round(0.5); gl_FragColor = vec4(sample); }", Options{})
	require.NoError(t, err)
	assert.Contains(t, p.Fragment.Code, "webgl_round ( 0.5 )")
	assert.False(t, strings.Contains(p.Fragment.Code, "float sample"))
}

// put sets the value of a uniform in the given buffer.
func put(b []byte, at int, vs ...float32) {
	for i, v := range vs {
		binary.LittleEndian.PutUint32(b[at+4*i:], math.Float32bits(v))
	}
}
