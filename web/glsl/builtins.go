// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package glsl

import (
	"fmt"
	"strings"
)

// builtins has the code of the built-in functions that the compiler of
// wgpu does not have, or not for all types, or not for all systems (as
// inverse for Metal), or gets wrong. They are added to the shaders that
// call them, by the name with webgl_es_ before it. All of them have tests
// in TestDrawBuiltins.
var builtins = map[string]string{
	"inverse": `mat2 NAME(mat2 m) { return mat2(m[1][1], -m[0][1], -m[1][0], m[0][0]) * (1.0 / (m[0][0] * m[1][1] - m[1][0] * m[0][1])); }
mat3 NAME(mat3 m) {
	vec3 a = cross(m[1], m[2]), b = cross(m[2], m[0]), c = cross(m[0], m[1]);
	return transpose(mat3(a, b, c)) * (1.0 / dot(m[0], a));
}
mat4 NAME(mat4 m) {
	float a0 = m[0][0] * m[1][1] - m[0][1] * m[1][0], a1 = m[0][0] * m[1][2] - m[0][2] * m[1][0], a2 = m[0][0] * m[1][3] - m[0][3] * m[1][0];
	float a3 = m[0][1] * m[1][2] - m[0][2] * m[1][1], a4 = m[0][1] * m[1][3] - m[0][3] * m[1][1], a5 = m[0][2] * m[1][3] - m[0][3] * m[1][2];
	float b0 = m[2][0] * m[3][1] - m[2][1] * m[3][0], b1 = m[2][0] * m[3][2] - m[2][2] * m[3][0], b2 = m[2][0] * m[3][3] - m[2][3] * m[3][0];
	float b3 = m[2][1] * m[3][2] - m[2][2] * m[3][1], b4 = m[2][1] * m[3][3] - m[2][3] * m[3][1], b5 = m[2][2] * m[3][3] - m[2][3] * m[3][2];
	return mat4(
		m[1][1] * b5 - m[1][2] * b4 + m[1][3] * b3, m[0][2] * b4 - m[0][1] * b5 - m[0][3] * b3, m[3][1] * a5 - m[3][2] * a4 + m[3][3] * a3, m[2][2] * a4 - m[2][1] * a5 - m[2][3] * a3,
		m[1][2] * b2 - m[1][0] * b5 - m[1][3] * b1, m[0][0] * b5 - m[0][2] * b2 + m[0][3] * b1, m[3][2] * a2 - m[3][0] * a5 - m[3][3] * a1, m[2][0] * a5 - m[2][2] * a2 + m[2][3] * a1,
		m[1][0] * b4 - m[1][1] * b2 + m[1][3] * b0, m[0][1] * b2 - m[0][0] * b4 - m[0][3] * b0, m[3][0] * a4 - m[3][1] * a2 + m[3][3] * a0, m[2][1] * a2 - m[2][0] * a4 - m[2][3] * a0,
		m[1][1] * b1 - m[1][0] * b3 - m[1][2] * b0, m[0][0] * b3 - m[0][1] * b1 + m[0][2] * b0, m[3][1] * a1 - m[3][0] * a3 - m[3][2] * a0, m[2][0] * a3 - m[2][1] * a1 + m[2][2] * a0
	) * (1.0 / (a0 * b5 - a1 * b4 + a2 * b3 + a3 * b2 - a4 * b1 + a5 * b0));
}
`,
	"outerProduct":   matrices("vec%[2]d", "vec%[1]d", "a * b[%d]"),
	"matrixCompMult": matrices("mat%[1]dx%[2]d", "mat%[1]dx%[2]d", "a[%[1]d] * b[%[1]d]"),
	"packSnorm2x16": `uint NAME(vec2 v) {
	ivec2 i = ivec2(roundEven(clamp(v, vec2(-1.0), vec2(1.0)) * 32767.0));
	return (uint(i.x) & 0xFFFFu) | (uint(i.y) << 16u);
}
`,
	"packUnorm2x16": `uint NAME(vec2 v) {
	uvec2 i = uvec2(roundEven(clamp(v, vec2(0.0), vec2(1.0)) * 65535.0));
	return i.x | (i.y << 16u);
}
`,
	"unpackSnorm2x16": "vec2 NAME(uint p) { return max(vec2(float(int(p << 16u) >> 16u), float(int(p) >> 16u)) / 32767.0, vec2(-1.0)); }\n",
	"unpackUnorm2x16": "vec2 NAME(uint p) { return vec2(float(p & 0xFFFFu), float(p >> 16u)) / 65535.0; }\n",
	"dot":             vectors("float", "%[1]s x, %[1]s y", "x * y", "dot(x, y)"),
	"normalize":       vectors("", "%s x", "sign(x)", "normalize(x)"),
	"reflect":         vectors("", "%[1]s i, %[1]s n", "i - 2.0 * n * i * n", "reflect(i, n)"),
	"faceforward":     vectors("", "%[1]s n, %[1]s i, %[1]s r", "r * i < 0.0 ? n : -n", "faceforward(n, i, r)"),
	"refract":         vectors("", "%[1]s i, %[1]s n, float eta", "refract(vec2(i, 0.0), vec2(n, 0.0), eta).x", "refract(i, n, eta)"),
}

// matrices returns a function for matrices of all sizes, of a and b, which
// have the given types for the numbers of columns and rows, with the given
// expression for the column of a number.
func matrices(a, b, column string) string {
	var s strings.Builder
	for cols := 2; cols <= 4; cols++ {
		for rows := 2; rows <= 4; rows++ {
			cs := make([]string, cols)
			for i := range cs {
				cs[i] = fmt.Sprintf(column, i)
			}
			typ := fmt.Sprintf("mat%dx%d", cols, rows)
			arg := func(f string) string {
				return strings.NewReplacer("%[1]d", fmt.Sprint(cols), "%[2]d", fmt.Sprint(rows)).Replace(f)
			}
			fmt.Fprintf(&s, "%s NAME(%s a, %s b) { return %s(%s); }\n", typ, arg(a), arg(b), typ, strings.Join(cs, ", "))
		}
	}
	return s.String()
}

// vectors returns a function for a float, with the given expression, and
// for vectors with another one, which returns the type of its arguments
// if ret is empty.
func vectors(ret, params, scalar, vector string) string {
	var s strings.Builder
	for _, typ := range []string{"float", "vec2", "vec3", "vec4"} {
		r, e := ret, vector
		if r == "" {
			r = typ
		}
		if typ == "float" {
			e = scalar
		}
		fmt.Fprintf(&s, "%s NAME(%s) { return %s; }\n", r, fmt.Sprintf(params, typ), e)
	}
	return s.String()
}
