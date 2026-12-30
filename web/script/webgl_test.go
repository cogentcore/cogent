// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

//go:build !js

package script

import (
	"image"
	"image/color"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// glSetup has functions for the tests of WebGL: ctx returns a context for
// the canvas c, program one that draws the attribute pos, quad the vertices
// of all of the canvas, and px the pixel at x and y from the bottom.
const glSetup = `
	const c = document.getElementById("c");
	const ctx = (type = "webgl", opts) => c.getContext(type, opts);
	const program = (gl, vs, fs) => {
		const p = gl.createProgram();
		for (const [type, src] of [[gl.VERTEX_SHADER, vs], [gl.FRAGMENT_SHADER, fs]]) {
			const s = gl.createShader(type);
			gl.shaderSource(s, src);
			gl.compileShader(s);
			if (!gl.getShaderParameter(s, gl.COMPILE_STATUS)) throw new Error(gl.getShaderInfoLog(s));
			gl.attachShader(p, s);
		}
		gl.bindAttribLocation(p, 0, "pos");
		gl.linkProgram(p);
		if (!gl.getProgramParameter(p, gl.LINK_STATUS)) throw new Error(gl.getProgramInfoLog(p));
		gl.useProgram(p);
		return p;
	};
	const vs = "attribute vec2 pos; varying vec2 uv; void main() { uv = pos * 0.5 + 0.5; gl_Position = vec4(pos, 0.0, 1.0); }";
	const flat = "precision mediump float; uniform vec4 color; void main() { gl_FragColor = color; }";
	const textured = "precision mediump float; varying vec2 uv; uniform sampler2D tex; void main() { gl_FragColor = texture2D(tex, uv); }";
	const quad = gl => {
		gl.bindBuffer(gl.ARRAY_BUFFER, gl.createBuffer());
		gl.bufferData(gl.ARRAY_BUFFER, new Float32Array([-1, -1, 1, -1, -1, 1, 1, 1]), gl.STATIC_DRAW);
		gl.enableVertexAttribArray(0);
		gl.vertexAttribPointer(0, 2, gl.FLOAT, false, 0, 0);
	};
	const px = (gl, x, y) => { const b = new Uint8Array(4); gl.readPixels(x, y, 1, 1, gl.RGBA, gl.UNSIGNED_BYTE, b); return Array.from(b).join(); };
`

// TestWebGL tests the WebGL API of pages.
func TestWebGL(t *testing.T) {
	for _, tt := range []struct{ name, src, want string }{
		{"classes", `const gl = ctx(); return [gl instanceof WebGLRenderingContext, gl === ctx("experimental-webgl"), gl.canvas === c, ctx("webgl2"), ctx("2d"), gl.TRIANGLES, WebGLRenderingContext.FLOAT, WebGL2RenderingContext.R8,
			gl.drawingBufferWidth, "drawArraysInstanced" in gl, Object.keys(gl.getContextAttributes()).length, gl.getError()].join()`, "true,true,true,,,4,5126,33321,64,false,10,0"},
		{"parameters", `const gl = ctx("webgl2"); const b = gl.createBuffer(); gl.bindBuffer(gl.ARRAY_BUFFER, b);
			return [gl.getParameter(gl.ARRAY_BUFFER_BINDING) === b, gl.getParameter(gl.CURRENT_PROGRAM), gl.getParameter(gl.VIEWPORT).join("/"), gl.getParameter(gl.VERSION).slice(0, 9), gl.getParameter(gl.COLOR_WRITEMASK).join("/"),
				gl.getParameter(gl.MAX_TEXTURE_SIZE) >= 4096, gl.getInternalformatParameter(gl.RENDERBUFFER, gl.RGBA8, gl.SAMPLES)[0], gl.isBuffer(b), (gl.deleteBuffer(b), gl.isBuffer(b)), gl.isBuffer(null), gl.getError(), gl.getParameter(1), gl.getError()].join()`,
			"true,,0/0/64/32,WebGL 2.0,true/true/true/true,true,4,true,false,false,0,,1280"},
		{"uniforms", `const gl = ctx(); const p = program(gl, vs, "precision mediump float; uniform vec4 color; uniform mat2 m[2]; uniform bool on; uniform sampler2D t; varying vec2 uv; void main() { gl_FragColor = on ? color + vec4(m[1] * uv, m[0][1]) : texture2D(t, uv); }");
			const at = n => gl.getUniformLocation(p, n), names = [];
			for (let i = 0; i < gl.getProgramParameter(p, gl.ACTIVE_UNIFORMS); i++) { const u = gl.getActiveUniform(p, i); names.push(u.name + ":" + u.type + ":" + u.size); }
			gl.uniform4fv(at("color"), [1, 2, 3, 4]); gl.uniformMatrix2fv(at("m"), false, new Float32Array([1, 2, 3, 4, 5, 6, 7, 8])); gl.uniform1i(at("on"), true); gl.uniform1i(at("t"), 3); gl.uniform1f(null, 1);
			return [names.sort().join(" "), gl.getUniform(p, at("color")).join("/"), gl.getUniform(p, at("m[1]")).join("/"), gl.getUniform(p, at("on")), gl.getUniform(p, at("t")), at("none"), gl.getAttribLocation(p, "pos"), gl.getError(), (gl.uniform1f(at("color"), 1), gl.getError())].join()`,
			"color:35666:1 m[0]:35674:2 on:35670:1 t:35678:1,1/2/3/4,5/6/7/8,true,3,,0,0,1282"},
		{"errors", `const gl = ctx(); const shader = (type, src) => { const s = gl.createShader(type); gl.shaderSource(s, src); gl.compileShader(s); return s; };
			const bad = shader(gl.FRAGMENT_SHADER, "void main() { gl_FragColor = nothing; }");
			const p = gl.createProgram(); gl.attachShader(p, shader(gl.VERTEX_SHADER, vs)); gl.attachShader(p, shader(gl.FRAGMENT_SHADER, "void main() { gl_FragColor = nothing; }")); gl.linkProgram(p);
			let e; try { gl.compileShader(null); } catch (x) { e = x.name; } let f; try { WebGLRenderingContext.prototype.flush.call({}); } catch (x) { f = x.name; } let k; try { new WebGLBuffer(); } catch (x) { k = x.name; }
			return [gl.getShaderParameter(bad, gl.COMPILE_STATUS), gl.getShaderInfoLog(bad).length > 0, gl.getProgramParameter(p, gl.LINK_STATUS), gl.getProgramInfoLog(p) === "", e, f, k].join()`, "false,true,false,false,TypeError,TypeError,TypeError"},
		{"sources", `const gl = ctx(); quad(gl); program(gl, vs, textured);
			const o = new OffscreenCanvas(2, 2), x = o.getContext("2d"); x.fillStyle = "red"; x.fillRect(0, 0, 2, 1); x.fillStyle = "rgba(0, 0, 255, 0.5)"; x.fillRect(0, 1, 2, 1);
			gl.bindTexture(gl.TEXTURE_2D, gl.createTexture()); gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MIN_FILTER, gl.NEAREST); gl.texParameteri(gl.TEXTURE_2D, gl.TEXTURE_MAG_FILTER, gl.NEAREST);
			const out = [], draw = () => { gl.drawArrays(gl.TRIANGLE_STRIP, 0, 4); out.push(px(gl, 5, 5), px(gl, 5, 25)); };
			gl.texImage2D(gl.TEXTURE_2D, 0, gl.RGBA, gl.RGBA, gl.UNSIGNED_BYTE, o); draw();
			gl.pixelStorei(gl.UNPACK_FLIP_Y_WEBGL, true); gl.pixelStorei(gl.UNPACK_PREMULTIPLY_ALPHA_WEBGL, true); gl.texImage2D(gl.TEXTURE_2D, 0, gl.RGBA, gl.RGBA, gl.UNSIGNED_BYTE, x.getImageData(0, 0, 2, 2)); draw();
			gl.texSubImage2D(gl.TEXTURE_2D, 0, 0, 0, gl.RGBA, gl.UNSIGNED_BYTE, new ImageData(new Uint8ClampedArray(8).fill(255), 2, 1)); draw();
			return out.join("|") + gl.getError()`, "255,0,0,255|0,0,255,128|0,0,128,128|255,0,0,255|255,255,255,255|255,0,0,2550"},
		{"extensions", `const gl = ctx(); const names = gl.getSupportedExtensions(), a = gl.getExtension("angle_instanced_arrays"), v = gl.getExtension("OES_vertex_array_object");
			quad(gl); const p = program(gl, "attribute vec2 pos; attribute float at; void main() { gl_Position = vec4(pos.x * 0.5 + at, pos.y, 0.0, 1.0); }", flat); gl.uniform4f(gl.getUniformLocation(p, "color"), 0, 1, 0, 1);
			const o = v.createVertexArrayOES(); v.bindVertexArrayOES(o); quad(gl); const i = gl.getAttribLocation(p, "at"); gl.bindBuffer(gl.ARRAY_BUFFER, gl.createBuffer()); gl.bufferData(gl.ARRAY_BUFFER, new Float32Array([-0.5, 0.5]), gl.STATIC_DRAW);
			gl.enableVertexAttribArray(i); gl.vertexAttribPointer(i, 1, gl.FLOAT, false, 0, 0); a.vertexAttribDivisorANGLE(i, 1); a.drawArraysInstancedANGLE(gl.TRIANGLE_STRIP, 0, 4, 2);
			return [names.includes("OES_texture_float"), gl.getExtension("nothing"), a === gl.getExtension("ANGLE_instanced_arrays"), v.isVertexArrayOES(o), px(gl, 1, 1), px(gl, 60, 1), gl.getError()].join()`, "true,,true,true,0,255,0,255,0,255,0,255,0"},
		{"snapshots", `const gl = ctx("webgl2", { alpha: false }); gl.enable(gl.SCISSOR_TEST); gl.scissor(0, 0, 64, 16); gl.clearColor(1, 0, 0, 1); gl.clear(gl.COLOR_BUFFER_BIT);
			const x = new OffscreenCanvas(64, 32).getContext("2d"); x.drawImage(c, 0, 0); const at = y => Array.from(x.getImageData(3, y, 1, 1).data).join();
			return [at(1), at(30), c.toDataURL().length > 100].join("|")`, "0,0,0,255|255,0,0,255|true"},
		{"resize", `const gl = ctx(); quad(gl); const p = program(gl, vs, flat); gl.uniform4f(gl.getUniformLocation(p, "color"), 0, 0, 1, 1); gl.drawArrays(gl.TRIANGLE_STRIP, 0, 4); const a = px(gl, 1, 1);
			c.width = 80; const b = px(gl, 1, 1), w = gl.drawingBufferWidth; gl.viewport(0, 0, 80, 32); gl.drawArrays(gl.TRIANGLE_STRIP, 0, 4); return [a, b, w, px(gl, 79, 31), gl.getError()].join("|")`, "0,0,255,255|0,0,0,0|80|0,0,255,255|0"},
		{"buffers", `const gl = ctx("webgl2"); const b = gl.createBuffer(); gl.bindBuffer(gl.COPY_WRITE_BUFFER, b); gl.bufferData(gl.COPY_WRITE_BUFFER, new Uint16Array([1, 2, 3, 4]), gl.STATIC_DRAW, 1, 2); gl.bufferSubData(gl.COPY_WRITE_BUFFER, 2, new Uint16Array([9, 8]), 1);
			const out = new Uint16Array(3); gl.getBufferSubData(gl.COPY_WRITE_BUFFER, 0, out, 1); const s = gl.fenceSync(gl.SYNC_GPU_COMMANDS_COMPLETE, 0);
			return [out.join("/"), gl.clientWaitSync(s, 0, 0) === gl.ALREADY_SIGNALED, gl.isSync(s), gl.getError()].join()`, "0/2/8,true,true,0"},
		{"pack buffer", `const gl = ctx("webgl2"); gl.clearColor(0, 1, 0, 1); gl.clear(gl.COLOR_BUFFER_BIT); gl.bindBuffer(gl.PIXEL_PACK_BUFFER, gl.createBuffer()); gl.bufferData(gl.PIXEL_PACK_BUFFER, 8, gl.STREAM_READ);
			gl.readPixels(0, 0, 1, 1, gl.RGBA, gl.UNSIGNED_BYTE, 4); const out = new Uint8Array(8); gl.getBufferSubData(gl.PIXEL_PACK_BUFFER, 0, out); return out.join()`, "0,0,0,0,0,255,0,255"},
		{"lost", `const gl = ctx(); const got = new Promise(r => c.addEventListener("webglcontextlost", e => r(e instanceof WebGLContextEvent))); gl.getExtension("WEBGL_lose_context").loseContext(); return [await got, gl.isContextLost(), gl.getError(), gl.getContextAttributes()].join()`, "true,true,37442,"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, _, run := gpuEngine(t)
			assert.Equal(t, tt.want, run(glSetup+tt.src))
		})
	}
}

// TestWebGLFrames tests that the app gets what is drawn on a canvas, from
// the top, in each frame, and with an alpha that is not premultiplied.
func TestWebGLFrames(t *testing.T) {
	_, frame, run := gpuEngine(t)
	run(glSetup + `const gl = ctx("webgl", { premultipliedAlpha: false }); globalThis.gl = gl; gl.enable(gl.SCISSOR_TEST); gl.scissor(0, 0, 64, 8); gl.clearColor(1, 0, 0, 0.5); gl.clear(gl.COLOR_BUFFER_BIT);`)
	wait := func(is func(im *image.RGBA) bool) *image.RGBA {
		t.Helper()
		var im *image.RGBA
		require.Eventually(t, func() bool { im = frame("c"); return im != nil && is(im) }, 5*time.Second, 5*time.Millisecond)
		return im
	}
	im := wait(func(im *image.RGBA) bool { return im.RGBAAt(5, 31).A > 0 })
	assert.Equal(t, color.RGBA{128, 0, 0, 128}, im.RGBAAt(5, 31))
	assert.Equal(t, color.RGBA{}, im.RGBAAt(5, 5))
	run(`gl.scissor(0, 24, 64, 8); gl.clearColor(0, 1, 0, 1); gl.clear(gl.COLOR_BUFFER_BIT);`)
	im = wait(func(im *image.RGBA) bool { return im.RGBAAt(5, 5).G > 0 })
	assert.Equal(t, color.RGBA{}, im.RGBAAt(5, 31)) // (cleared after it was shown)
	run(`gl.canvas.height = 10; gl.scissor(0, 0, 64, 32); gl.clear(gl.COLOR_BUFFER_BIT);`)
	im = wait(func(im *image.RGBA) bool { return im.Rect.Dy() == 10 })
	assert.Equal(t, color.RGBA{0, 255, 0, 255}, im.RGBAAt(5, 5))
}
