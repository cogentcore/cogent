// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

//go:build !js

package glsl

import (
	"strings"
	"testing"

	"github.com/oliverbestmann/webgpu/wgpu"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestDrawBuiltins tests that the built-in functions work with the GPU,
// for which some are only translated when a pipeline is made: each
// expression is true.
func TestDrawBuiltins(t *testing.T) {
	tests := `near(radians(180.0), 3.14159)
near(degrees(3.14159265), 180.0)
near(sin(a) * sin(a) + cos(a) * cos(a), 1.0)
near(tan(a), sin(a) / cos(a))
near(asin(sin(a)), a) && near(acos(cos(a)), a) && near(atan(tan(a)), a) && near(atan(a, 1.0), atan(a))
near(sinh(a), (exp(a) - exp(-a)) / 2.0) && near(cosh(a), (exp(a) + exp(-a)) / 2.0) && near(tanh(a), sinh(a) / cosh(a))
near(asinh(sinh(a)), a) && near(acosh(cosh(a)), a) && near(atanh(tanh(a)), a)
near(pow(a, 2.0), 0.25) && near(exp(log(a)), a) && near(exp2(log2(a)), a)
near(sqrt(a * a), a) && near(inversesqrt(a * a), 2.0)
near(abs(-a), a) && abs(-i) == i && near(sign(-a), -1.0) && sign(-i) == -1
near(floor(a + 1.0), 1.0) && near(trunc(-a - 1.0), -1.0) && near(ceil(a), 1.0) && near(fract(a + 1.0), a)
near(round(a + 0.2), 1.0) && near(roundEven(a + 2.0), 2.0)
near(mod(a + 1.0, 1.0), a) && near(mod(-a, 2.0), 1.5) && all(equal(mod(vec2(3.0 * a), 1.0), vec2(0.5)))
near(min(a, 1.0), a) && max(i, 5) == 5 && min(uint(i), 2u) == 2u && clamp(i, 0, 2) == 2 && near(clamp(a, 1.0, 2.0), 1.0)
near(mix(0.0, a, 0.5), 0.25) && near(mix(1.0, 2.0, i == 3), 2.0) && mix(vec2(1.0), vec2(2.0), bvec2(i == 3, false)) == vec2(2.0, 1.0)
near(step(a, 1.0), 1.0) && near(smoothstep(0.0, 1.0, a), 0.5)
!isnan(a) && !isinf(a)
floatBitsToInt(1.0 + a - a) == 0x3f800000 && floatBitsToUint(1.0 + a - a) == 0x3f800000u && near(intBitsToFloat(0x3f000000 + i - 3), a) && near(uintBitsToFloat(0x3f000000u), a)
near(unpackSnorm2x16(packSnorm2x16(vec2(a, -a))).y, -a)
near(unpackUnorm2x16(packUnorm2x16(vec2(a))).x, a)
near(unpackHalf2x16(packHalf2x16(vec2(a, 3.0))).y, 3.0)
near(length(vec2(3.0, 4.0) * a), 2.5) && near(distance(vec3(a), vec3(0.0)), a * sqrt(3.0)) && near(dot(vec2(a), vec2(1.0)), 1.0)
near(cross(vec3(1.0, 0.0, 0.0), vec3(0.0, a, 0.0)).z, a) && near(length(normalize(vec3(a))), 1.0)
near(faceforward(vec3(a), vec3(1.0), vec3(1.0)).x, -a) && near(reflect(vec2(a, -a), vec2(0.0, 1.0)).y, a) && near(refract(vec3(0.0, -1.0, 0.0), vec3(0.0, 1.0, 0.0), a).y, -1.0)
near(length(a), a)
near(distance(a, 1.0), 0.5)
near(dot(a, 2.0), 1.0)
near(normalize(-a), -1.0)
near(reflect(a, 1.0), -a)
near(faceforward(a, 1.0, 1.0), -a)
near(refract(-1.0, 1.0, a), -1.0)
near(matrixCompMult(mat2(a), mat2(2.0))[1][1], 1.0)
near(outerProduct(vec2(a, 1.0), vec2(2.0, 4.0))[1][0], 2.0) && near(outerProduct(vec3(a), vec2(2.0))[1][2], 1.0)
near(transpose(m2)[1][0], m2[0][1]) && near(transpose(mat2x3(1.0, 2.0, 3.0, 4.0, 5.0, 6.0))[2][1], 6.0)
near(determinant(m2), 2.0) && near(determinant(m3), 14.0) && near(determinant(m4), 48.0)
near2(m2 * inverse(m2)) && near2(inverse(m2) * m2)
near3(m3 * inverse(m3)) && near3(inverse(m3) * m3)
near4(m4 * inverse(m4)) && near4(inverse(m4) * m4)
all(lessThan(vec2(a), vec2(1.0))) && any(greaterThan(ivec2(i, 0), ivec2(2))) && all(lessThanEqual(vec3(a), vec3(a))) && all(greaterThanEqual(uvec2(3u), uvec2(i)))
all(equal(ivec2(i), ivec2(3))) && any(notEqual(vec2(a, 1.0), vec2(a))) && all(not(bvec2(i == 2)))
near(dFdx(p.x), 1.0) && near(dFdy(p.y), 1.0) && near(fwidth(p.x), 1.0)
near(parts(a + 1.0), a + 1.0)
near(gl_DepthRange.far + gl_DepthRange.diff - gl_DepthRange.near, 2.0)
near(later(a), 6.0) && near(later(vec2(a)), 1.0)
i % 2 == 1 && (i << 2) == 12 && (i ^ 1) == 2 && (~i) == -4 && (i & 2) == 2 && (i | 4) == 7 && uint(i) >> 1u == 1u`
	for _, e := range strings.Split(tests, "\n") {
		t.Run(e, func(t *testing.T) {
			fs := `#version 300 es
precision highp float; precision highp int;
uniform float a; uniform int i; const float scale = 3.0;
out vec4 c;
bool near(float x, float y) { return abs(x - y) < 0.002; }
bool near2(mat2 m) { for (int x = 0; x < 2; x++) for (int y = 0; y < 2; y++) if (!near(m[x][y], x == y ? 1.0 : 0.0)) return false; return true; }
bool near3(mat3 m) { for (int x = 0; x < 3; x++) for (int y = 0; y < 3; y++) if (!near(m[x][y], x == y ? 1.0 : 0.0)) return false; return true; }
bool near4(mat4 m) { for (int x = 0; x < 4; x++) for (int y = 0; y < 4; y++) if (!near(m[x][y], x == y ? 1.0 : 0.0)) return false; return true; }
float later(float x); float later(vec2 x);
float third(const in float x);
float parts(float x) { float w; float f = modf(x, w); return f + w; }
void main() {
	vec2 p = gl_FragCoord.xy;
	mat2 m2 = mat2(2.0, 1.0, 2.0, 2.0) * (2.0 * a);
	mat3 m3 = mat3(2.0, 1.0, 0.0, 2.0, 4.0, 1.0, 2.0, 0.0, 2.0 + a - 0.5);
	mat4 m4 = mat4(2.0, 0.0, 0.0, 0.0, 1.0, 4.0, 0.0, 0.0, 3.0, 5.0, 2.0, 0.0, 7.0, 8.0, 9.0, 6.0 * a);
	c = ` + e + ` ? vec4(1.0) : vec4(1.0, 0.0, 0.0, 1.0);
}
float later(float x) { return third(x) * scale; }
float later(vec2 x) { return x.x + x.y; }
float third(const in float x) { return x + 1.5; }`
			px := draw(t, fullVertex, fs, Options{}, 3, 1, wgpu.CullModeNone, func(st *Stage, buf []byte) {
				for _, u := range st.Uniforms {
					switch u.Name {
					case "a":
						put(buf, u.Offset, 0.5)
					case "i":
						buf[u.Offset] = 3
					}
				}
			})
			assert.Equal(t, [4]byte{255, 255, 255, 255}, px[5])
		})
	}
}

// TestTextureBuiltins tests that pipelines can be made with the functions
// for textures, other than textureGrad for a cube (which naga translates to
// what is for 2D textures for Metal), and texture for textures of integers
// (which naga does not allow, unlike texelFetch).
func TestTextureBuiltins(t *testing.T) {
	ad, err := wgpu.CreateInstance(nil).RequestAdapter(&wgpu.RequestAdapterOptions{})
	if err != nil {
		t.Skip(err)
	}
	dev, err := ad.RequestDevice(nil)
	require.NoError(t, err)
	tests := `texture(s, p.xy)
texture(s, p.xy, 1.0)
texture(v, p)
texture(q, p)
texture(q, p, 1.0)
texture(l, p)
vec4(texture(z, p))
vec4(texture(zq, vec4(p, 0.5)))
vec4(texture(zl, vec4(p, 0.5)))
textureLod(s, p.xy, 1.0)
textureLod(v, p, 1.0)
textureLod(q, p, 1.0)
textureLod(l, p, 1.0)
vec4(textureLod(z, p, 0.0))
textureProj(s, p)
textureProj(s, vec4(p, 2.0))
textureProj(v, vec4(p, 2.0))
vec4(textureProj(z, vec4(p, 2.0)))
textureProjLod(s, p, 1.0)
textureGrad(s, p.xy, p.xy, p.yx)
textureGrad(l, p, p.xy, p.yx)
textureProjGrad(s, p, p.xy, p.yx)
textureOffset(s, p.xy, ivec2(1, -1))
textureOffset(l, p, ivec2(1))
textureOffset(v, p, ivec3(1))
vec4(textureOffset(z, p, ivec2(1)))
textureLodOffset(s, p.xy, 1.0, ivec2(1))
textureGradOffset(s, p.xy, p.xy, p.yx, ivec2(1))
textureProjOffset(s, p, ivec2(1))
textureProjLodOffset(s, p, 1.0, ivec2(1))
texelFetch(s, ivec2(p.xy), 0)
texelFetch(v, ivec3(p), 0)
texelFetch(l, ivec3(p), 0)
texelFetchOffset(s, ivec2(p.xy), 0, ivec2(1))
vec4(texelFetch(is, ivec2(p.xy), 0))
vec4(texelFetch(us, ivec2(p.xy), 0))
vec4(textureSize(s, 0), textureSize(q, 0))
vec4(textureSize(v, 0), textureSize(l, 0).z)
vec4(vec2(textureSize(z, 0)), vec2(textureSize(zq, 0)))`
	for _, e := range strings.Split(tests, "\n") {
		t.Run(e, func(t *testing.T) {
			p, err := Translate(fullVertex, `#version 300 es
precision highp float; precision highp int;
precision highp sampler3D; precision highp sampler2DArray; precision highp sampler2DShadow; precision highp samplerCubeShadow; precision highp sampler2DArrayShadow; precision highp isampler2D; precision highp usampler2D;
uniform sampler2D s; uniform sampler3D v; uniform samplerCube q; uniform sampler2DArray l; uniform sampler2DShadow z; uniform samplerCubeShadow zq; uniform sampler2DArrayShadow zl; uniform isampler2D is; uniform usampler2D us;
out vec4 c;
void main() { vec3 p = gl_FragCoord.xyz * 0.1; c = `+e+`; }`, Options{})
			require.NoError(t, err)
			var mods [2]*wgpu.ShaderModule
			for i, st := range []*Stage{&p.Vertex, &p.Fragment} {
				mods[i], err = dev.TryCreateShaderModule(&wgpu.ShaderModuleDescriptor{GLSLSource: &wgpu.ShaderSourceGLSL{Code: st.Code, ShaderStage: []wgpu.ShaderStage{wgpu.ShaderStageVertex, wgpu.ShaderStageFragment}[i]}})
				require.NoError(t, err)
			}
			_, err = dev.TryCreateRenderPipeline(&wgpu.RenderPipelineDescriptor{
				Vertex:      wgpu.VertexState{Module: mods[0], EntryPoint: "main"},
				Primitive:   wgpu.PrimitiveState{Topology: wgpu.PrimitiveTopologyTriangleList},
				Multisample: wgpu.MultisampleState{Count: 1, Mask: 0xFFFFFFFF},
				Fragment:    &wgpu.FragmentState{Module: mods[1], EntryPoint: "main", Targets: []wgpu.ColorTargetState{{Format: wgpu.TextureFormatRGBA8Unorm, WriteMask: wgpu.ColorWriteMaskAll}}},
			})
			assert.NoError(t, err)
		})
	}
}
