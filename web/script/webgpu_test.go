// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

//go:build !js

package script

import (
	"image"
	"image/color"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// gpuEngine returns an engine for a document with canvases, and a function
// that runs the body of an async function with the device dev, returning
// its result as a string.
func gpuEngine(t *testing.T) (e *Engine, frame func(id string) *image.RGBA, run func(src string) string) {
	if _, err := pageGPU(); err != nil {
		t.Skip(err)
	}
	e, frame = canvasEngine(t, `<html><body><canvas id="c" width="64" height="32"></canvas><canvas id="d" width="300" height="150"></canvas></body></html>`)
	t.Cleanup(e.Close)
	run = func(src string) string {
		t.Helper()
		_, err := e.RunString(`var result = null; (async () => {
	globalThis.dev = globalThis.dev || await (await navigator.gpu.requestAdapter()).requestDevice();
	` + src + `
})().then(v => { result = "=" + (typeof v === "string" ? v : JSON.stringify(v)); }, e => { result = "!" + e.name + ": " + e.message; })`)
		require.NoError(t, err)
		for range 500 {
			v, err := e.RunString("result")
			require.NoError(t, err)
			if s, ok := v.(string); ok {
				if s[0] == '=' {
					return s[1:]
				}
				return s
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatal("no result")
		return ""
	}
	return
}

const gpuTriangle = "`" + `
struct Out { @builtin(position) pos: vec4f, @location(0) color: vec4f }
@vertex fn vs(@builtin(vertex_index) i: u32) -> Out {
	var p = array(vec2f(-1, -1), vec2f(3, -1), vec2f(-1, 3));
	return Out(vec4f(p[i], 0, 1), vec4f(0, 1, 0, 1));
}
override red: f32 = 0;
@fragment fn fs(v: Out) -> @location(0) vec4f { return vec4f(red, v.color.gba); }
` + "`"

// TestWebGPUCanvas tests drawing on a canvas with WebGPU, which the app
// gets the image of, as do the functions of canvases.
func TestWebGPUCanvas(t *testing.T) {
	_, frame, run := gpuEngine(t)
	assert.Equal(t, `[true,"rgba8unorm",true,true]`, run(`return ["gpu" in navigator, navigator.gpu.getPreferredCanvasFormat(), dev.limits.maxBindGroups >= 4, dev.features.has("core-features-and-limits")]`))
	for _, format := range []string{"rgba8unorm", "bgra8unorm", "rgba16float"} {
		got := run(`
	const c = document.getElementById("c"), ctx = c.getContext("webgpu");
	ctx.configure({ device: dev, format: "` + format + `" });
	const module = dev.createShaderModule({ code: ` + gpuTriangle + ` });
	const pipeline = dev.createRenderPipeline({ layout: "auto", vertex: { module }, fragment: { module, constants: { red: 1 }, targets: [{ format: "` + format + `" }] } });
	const tex = ctx.getCurrentTexture();
	const enc = dev.createCommandEncoder();
	const pass = enc.beginRenderPass({ colorAttachments: [{ view: tex.createView(), loadOp: "clear", storeOp: "store", clearValue: { r: 0, g: 0, b: 1, a: 1 } }] });
	pass.setPipeline(pipeline);
	pass.setScissorRect(0, 0, 32, 32);
	pass.draw(3);
	pass.end();
	dev.queue.submit([enc.finish()]);
	const o = document.createElement("canvas").getContext("2d");
	o.drawImage(c, 0, 0);
	return [tex === ctx.getCurrentTexture(), c.getContext("2d"), c.getContext("webgpu") === ctx, tex.width, Array.from(o.getImageData(31, 5, 2, 1).data), c.toDataURL().length > 100];`)
		assert.Equal(t, `[true,null,true,64,[255,255,0,255,0,0,255,255],true]`, got)
		var im *image.RGBA
		for range 300 {
			if im = frame("c"); im != nil {
				break
			}
			time.Sleep(5 * time.Millisecond)
		}
		require.NotNil(t, im, format)
		assert.Equal(t, image.Pt(64, 32), im.Rect.Size())
		assert.Equal(t, color.RGBA{255, 255, 0, 255}, im.RGBAAt(10, 10), format)
		assert.Equal(t, color.RGBA{0, 0, 255, 255}, im.RGBAAt(40, 10), format)
	}
}

// TestWebGPUAnimation tests that the frames of an animation are shown, and
// in the end the last one, also as the canvas changes its size.
func TestWebGPUAnimation(t *testing.T) {
	_, frame, run := gpuEngine(t)
	run(`
	const c = document.getElementById("d"), ctx = c.getContext("webgpu");
	ctx.configure({ device: dev, format: "rgba8unorm", alphaMode: "premultiplied" });
	for (let i = 0; i <= 30; i++) {
		if (i === 20) c.width = 200;
		const enc = dev.createCommandEncoder();
		enc.beginRenderPass({ colorAttachments: [{ view: ctx.getCurrentTexture(), loadOp: "clear", storeOp: "store", clearValue: [i / 60, 0, 0, 0.5] }] }).end();
		dev.queue.submit([enc.finish()]);
		await new Promise(r => requestAnimationFrame(r));
	}`)
	assert.Eventually(t, func() bool {
		im := frame("d")
		return im != nil && im.Rect.Dx() == 200 && im.RGBAAt(3, 3) == color.RGBA{128, 0, 0, 128}
	}, 3*time.Second, 5*time.Millisecond)
}

// TestWebGPUCompute tests buffers, their mapping, and compute shaders.
func TestWebGPUCompute(t *testing.T) {
	_, _, run := gpuEngine(t)
	got := run(`
	const module = dev.createShaderModule({ code: "@group(0) @binding(0) var<storage, read_write> v: array<u32>; @id(7) override k: u32; @compute @workgroup_size(4) fn main(@builtin(global_invocation_id) i: vec3u) { v[i.x] = v[i.x] * k; }" });
	const pipeline = await dev.createComputePipelineAsync({ layout: "auto", compute: { module, constants: { 7: 3 } } });
	const buf = dev.createBuffer({ size: 32, usage: GPUBufferUsage.STORAGE | GPUBufferUsage.COPY_SRC, mappedAtCreation: true });
	const range = buf.getMappedRange();
	new Uint32Array(range).set([1, 2, 3, 4, 5, 6, 7, 8]);
	buf.unmap();
	const read = dev.createBuffer({ size: 32, usage: GPUBufferUsage.MAP_READ | GPUBufferUsage.COPY_DST });
	const group = dev.createBindGroup({ layout: pipeline.getBindGroupLayout(0), entries: [{ binding: 0, resource: { buffer: buf } }] });
	const enc = dev.createCommandEncoder(), pass = enc.beginComputePass();
	pass.setPipeline(pipeline);
	pass.setBindGroup(0, group);
	pass.dispatchWorkgroups(2);
	pass.end();
	enc.copyBufferToBuffer(buf, 0, read, 0, 32);
	dev.queue.submit([enc.finish()]);
	dev.queue.writeBuffer(buf, 0, new Uint16Array([9, 9, 9, 9]), 1, 2);
	await dev.queue.onSubmittedWorkDone();
	await read.mapAsync(GPUMapMode.READ);
	const out = Array.from(new Uint32Array(read.getMappedRange(8, 16)));
	const state = read.mapState;
	read.unmap();
	return [range.byteLength, out, state, read.mapState, read.size];`)
	assert.Equal(t, `[0,[9,12,15,18],"mapped","unmapped",32]`, got)
}

// TestWebGPUDraw tests textures, vertex and index buffers, depth, bundles
// and images.
func TestWebGPUDraw(t *testing.T) {
	_, _, run := gpuEngine(t)
	got := run(`
	const src = new OffscreenCanvas(2, 2), g = src.getContext("2d");
	g.fillStyle = "#f00"; g.fillRect(0, 0, 2, 1); g.fillStyle = "#00f"; g.fillRect(0, 1, 2, 1);
	const tex = dev.createTexture({ size: [2, 2], format: "rgba8unorm", usage: GPUTextureUsage.TEXTURE_BINDING | GPUTextureUsage.COPY_DST | GPUTextureUsage.RENDER_ATTACHMENT });
	dev.queue.copyExternalImageToTexture({ source: src, flipY: true }, { texture: tex }, [2, 2]);
	const module = dev.createShaderModule({ code: "@group(0) @binding(0) var t: texture_2d<f32>; @group(0) @binding(1) var s: sampler; @group(0) @binding(2) var<uniform> z: f32;" +
		"struct O { @builtin(position) p: vec4f, @location(0) uv: vec2f } @vertex fn vs(@location(0) p: vec2f) -> O { return O(vec4f(p, z, 1), vec2f(p.x + 1, 1 - p.y) / 2); }" +
		"@fragment fn fs(o: O) -> @location(0) vec4f { return textureSample(t, s, o.uv); }" });
	const layout = dev.createBindGroupLayout({ entries: [{ binding: 0, visibility: 2, texture: {} }, { binding: 1, visibility: 2, sampler: {} }, { binding: 2, visibility: 1, buffer: { hasDynamicOffset: true } }] });
	const pipeline = dev.createRenderPipeline({ layout: dev.createPipelineLayout({ bindGroupLayouts: [layout] }),
		vertex: { module, entryPoint: "vs", buffers: [{ arrayStride: 8, attributes: [{ format: "float32x2", offset: 0, shaderLocation: 0 }] }] },
		fragment: { module, entryPoint: "fs", targets: [{ format: "rgba8unorm", blend: { color: { srcFactor: "src-alpha", dstFactor: "one-minus-src-alpha" }, alpha: {} } }] },
		depthStencil: { format: "depth24plus", depthWriteEnabled: true, depthCompare: "less" }, primitive: { cullMode: "none" } });
	const vb = dev.createBuffer({ size: 32, usage: GPUBufferUsage.VERTEX | GPUBufferUsage.COPY_DST });
	dev.queue.writeBuffer(vb, 0, new Float32Array([-1, -1, 1, -1, -1, 1, 1, 1]));
	const ib = dev.createBuffer({ size: 12, usage: GPUBufferUsage.INDEX | GPUBufferUsage.COPY_DST });
	dev.queue.writeBuffer(ib, 0, new Uint16Array([0, 1, 2, 2, 1, 3]).buffer);
	const ub = dev.createBuffer({ size: 260, usage: GPUBufferUsage.UNIFORM | GPUBufferUsage.COPY_DST });
	const group = dev.createBindGroup({ layout, entries: [{ binding: 0, resource: tex.createView() }, { binding: 1, resource: dev.createSampler() }, { binding: 2, resource: { buffer: ub, size: 4 } }] });
	const be = dev.createRenderBundleEncoder({ colorFormats: ["rgba8unorm"], depthStencilFormat: "depth24plus" });
	be.setPipeline(pipeline); be.setBindGroup(0, group, [256]); be.setVertexBuffer(0, vb); be.setIndexBuffer(ib, "uint16"); be.drawIndexed(6);
	const bundle = be.finish();
	const out = dev.createTexture({ size: { width: 4, height: 4 }, format: "rgba8unorm", usage: GPUTextureUsage.COPY_SRC | GPUTextureUsage.RENDER_ATTACHMENT });
	const depth = dev.createTexture({ size: [4, 4], format: "depth24plus", usage: GPUTextureUsage.RENDER_ATTACHMENT });
	const read = dev.createBuffer({ size: 1024, usage: GPUBufferUsage.MAP_READ | GPUBufferUsage.COPY_DST });
	const enc = dev.createCommandEncoder();
	const pass = enc.beginRenderPass({ colorAttachments: [{ view: out.createView(), loadOp: "clear", storeOp: "store" }],
		depthStencilAttachment: { view: depth.createView(), depthLoadOp: "clear", depthStoreOp: "discard", depthClearValue: 1 } });
	pass.executeBundles([bundle]);
	pass.end();
	enc.copyTextureToBuffer({ texture: out }, { buffer: read, bytesPerRow: 256 }, [4, 4]);
	dev.queue.submit([enc.finish()]);
	await read.mapAsync(GPUMapMode.READ);
	const px = new Uint8Array(read.getMappedRange());
	return [Array.from(px.slice(0, 4)), Array.from(px.slice(3 * 256 + 12, 3 * 256 + 16))];`)
	assert.Equal(t, `[[0,0,255,255],[255,0,0,255]]`, got)
}

// TestWebGPUErrors tests that what is not valid gives errors to the page,
// and does not end the app.
func TestWebGPUErrors(t *testing.T) {
	_, _, run := gpuEngine(t)
	const setup = `
	const errors = [];
	const scope = async (name, f) => {
		dev.pushErrorScope("validation"); dev.pushErrorScope("out-of-memory");
		try { await f(); } catch (e) { errors.push(name + " threw " + e.name); }
		const oom = await dev.popErrorScope(), err = await dev.popErrorScope();
		errors.push(name + " " + (oom ? oom.constructor.name : err ? err.constructor.name : "ok"));
	};
	const U = GPUBufferUsage, T = GPUTextureUsage;
	const buffer = (usage = U.COPY_DST | U.COPY_SRC | U.VERTEX | U.INDEX | U.INDIRECT | U.STORAGE, size = 64) => dev.createBuffer({ size, usage });
	const texture = (usage = T.RENDER_ATTACHMENT | T.COPY_DST, more) => dev.createTexture(Object.assign({ size: [4, 4], format: "rgba8unorm", usage }, more));
	const module = dev.createShaderModule({ code: ` + gpuTriangle + ` });
	const pipeline = dev.createRenderPipeline({ layout: "auto", vertex: { module }, fragment: { module, targets: [{ format: "rgba8unorm" }] } });
	const pass = f => { const enc = dev.createCommandEncoder(), p = enc.beginRenderPass({ colorAttachments: [{ view: texture().createView(), loadOp: "clear", storeOp: "store" }] }); f(p, enc); p.end(); dev.queue.submit([enc.finish()]); };
	const encode = f => { const enc = dev.createCommandEncoder(); f(enc); dev.queue.submit([enc.finish()]); };
`
	// each is invalid in one way
	bad := []string{
		`dev.createShaderModule({ code: "fn x( {" })`,
		`dev.createRenderPipeline({ layout: "auto", vertex: { module: dev.createShaderModule({ code: "bad" }) } })`,
		`dev.createRenderPipeline({ layout: "auto", vertex: { module, entryPoint: "none" } })`,
		`dev.createRenderPipeline({ layout: "auto", vertex: { module }, depthStencil: { format: "rgba8unorm", depthWriteEnabled: true, depthCompare: "less" } })`,
		`dev.createRenderPipeline({ layout: "auto", vertex: { module }, depthStencil: { format: "rgba8unorm" } })`,
		`dev.createRenderPipeline({ layout: "auto", vertex: { module }, multisample: { count: 3 } })`,
		`dev.createRenderPipeline({ layout: "auto", vertex: { module, constants: { none: 1 } } })`,
		`dev.createComputePipeline({ layout: "auto", compute: { module } })`,
		`buffer(0)`, `buffer(1 << 20)`, `buffer(U.MAP_READ | U.MAP_WRITE)`, `buffer(U.VERTEX, 2 ** 40)`,
		`texture(0)`, `texture(1 << 12)`, `texture(4, { size: [0, 4] })`, `texture(4, { size: [100000, 4] })`, `texture(4, { mipLevelCount: 0 })`, `texture(4, { mipLevelCount: 20 })`,
		`texture(4, { sampleCount: 5 })`, `texture(4, { format: "bc1-rgba-unorm" })`, `texture(4, { format: "astc-4x4-unorm", size: [3, 3] })`,
		`texture().createView({ mipLevelCount: 0 })`, `texture().createView({ baseMipLevel: 7 })`, `texture().createView({ format: "r8unorm" })`, `texture().createView({ dimension: "cube" })`,
		`dev.createSampler({ maxAnisotropy: 0 })`, `dev.createSampler({ lodMinClamp: -1 })`, `dev.createSampler({ maxAnisotropy: 4 })`,
		`dev.createBindGroupLayout({ entries: [{ binding: 0, visibility: 2 }] })`, `dev.createBindGroupLayout({ entries: [{ binding: 0, visibility: 99, buffer: {} }] })`,
		`dev.createBindGroupLayout({ entries: [{ binding: 0, visibility: 2, buffer: {} }, { binding: 0, visibility: 2, buffer: {} }] })`,
		`pipeline.getBindGroupLayout(9)`,
		`dev.createBindGroup({ layout: dev.createBindGroupLayout({ entries: [{ binding: 0, visibility: 4, buffer: { type: "storage" } }] }), entries: [{ binding: 0, resource: { buffer: buffer(), size: 0 } }] })`,
		`dev.createBindGroup({ layout: dev.createBindGroupLayout({ entries: [{ binding: 0, visibility: 4, buffer: { type: "storage" } }] }), entries: [{ binding: 0, resource: { buffer: buffer(), offset: 4096 } }] })`,
		`dev.createBindGroup({ layout: dev.createBindGroupLayout({ entries: [{ binding: 0, visibility: 4, buffer: {} }] }), entries: [] })`,
		`dev.createQuerySet({ type: "occlusion", count: 100000 })`, `dev.createQuerySet({ type: "timestamp", count: 2 })`,
		`pass(p => p.draw(3))`,
		`pass(p => { p.setPipeline(pipeline); p.setViewport(0, 0, 1000, 1000, 0, 5); p.draw(3); })`,
		`pass(p => { p.setPipeline(pipeline); p.setScissorRect(0, 0, 1000, 1000); p.draw(3); })`,
		`pass(p => { p.setPipeline(pipeline); p.drawIndexed(3); })`,
		`pass(p => { p.setPipeline(pipeline); p.setIndexBuffer(buffer(), "uint16", 3); p.drawIndexed(3); })`,
		`pass(p => { p.setPipeline(pipeline); p.drawIndirect(buffer(), 62); })`,
		`pass(p => { p.setPipeline(pipeline); p.setVertexBuffer(99, buffer()); p.draw(3); })`,
		`pass(p => { p.end(); p.draw(3); })`, `pass((p, enc) => enc.finish())`, `pass((p, enc) => { enc.beginComputePass(); })`,
		`pass(p => { const b = buffer(); p.setPipeline(pipeline); p.setVertexBuffer(0, b); p.draw(3); b.destroy(); })`,
		`encode(enc => { const b = buffer(); enc.copyBufferToBuffer(b, 0, b, 0, 64); })`,
		`encode(enc => { enc.copyBufferToBuffer(buffer(), 0, buffer(), 60, 64); })`,
		`encode(enc => { enc.copyBufferToTexture({ buffer: buffer(), bytesPerRow: 0 }, { texture: texture() }, [4, 4]); })`,
		`encode(enc => { enc.copyBufferToTexture({ buffer: buffer(), bytesPerRow: 16 }, { texture: texture() }, [4, 4]); })`,
		`encode(enc => { enc.copyTextureToBuffer({ texture: texture() }, { buffer: buffer(), bytesPerRow: 256 }, [9, 9]); })`,
		`encode(enc => { enc.copyTextureToTexture({ texture: texture(T.COPY_SRC) }, { texture: texture(T.COPY_DST, { format: "r8unorm" }) }, [4, 4]); })`,
		`encode(enc => { enc.clearBuffer(buffer(), 2, 4); })`,
		`encode(enc => { const t = texture(T.COPY_SRC); t.destroy(); enc.copyTextureToTexture({ texture: t }, { texture: texture() }, [4, 4]); })`,
		`encode(enc => { enc.beginComputePass().end(); const p = enc.beginComputePass(); p.dispatchWorkgroups(1); p.end(); })`,
		`encode(enc => { enc.beginRenderPass({ colorAttachments: [] }).end(); })`,
		`encode(enc => { enc.beginRenderPass({ colorAttachments: [{ view: texture(T.COPY_DST | T.TEXTURE_BINDING).createView(), loadOp: "clear", storeOp: "store" }] }).end(); })`,
		`{ const enc = dev.createCommandEncoder(), c = enc.finish(); dev.queue.submit([c]); dev.queue.submit([c]); }`,
		`{ const enc = dev.createCommandEncoder(), c = enc.finish(); dev.queue.submit([c, c]); }`,
		`{ const b = buffer(U.MAP_WRITE | U.COPY_SRC); const enc = dev.createCommandEncoder(); enc.copyBufferToBuffer(b, 0, buffer(), 0, 64); await b.mapAsync(2); dev.queue.submit([enc.finish()]); }`,
		`dev.queue.writeBuffer(buffer(), 60, new Uint8Array(8))`, `dev.queue.writeBuffer(buffer(), 2, new Uint8Array(8))`,
		`{ const b = buffer(); b.destroy(); dev.queue.writeBuffer(b, 0, new Uint8Array(8)); }`,
		`dev.queue.writeTexture({ texture: texture() }, new Uint8Array(4), { bytesPerRow: 16 }, [4, 4])`,
		`dev.queue.writeTexture({ texture: texture() }, new Uint8Array(64), { bytesPerRow: 0 }, [4, 4])`,
		`dev.queue.writeTexture({ texture: texture() }, new Uint8Array(64), {}, [4, 4])`,
		`dev.queue.writeTexture({ texture: texture(), mipLevel: 5 }, new Uint8Array(64), { bytesPerRow: 16 }, [4, 4])`,
	}
	for _, src := range bad {
		if !strings.HasPrefix(src, "{") {
			src += ";"
		}
		got := run(setup + `await scope("", async () => { ` + src + ` }); return errors.join();`)
		assert.True(t, got == " GPUValidationError" || got == " GPUOutOfMemoryError", "%s: %s", src, got)
	}
	// those that throw, or reject
	for src, want := range map[string]string{
		`dev.createTexture({ size: [1, 1], format: "none", usage: 4 })`:                                "TypeError",
		`dev.createBuffer({ size: 5, usage: 8, mappedAtCreation: true })`:                              "RangeError",
		`dev.createBuffer({ size: -5, usage: 8 })`:                                                     "TypeError",
		`dev.createBindGroup({})`:                                                                      "TypeError",
		`dev.queue.submit([{}])`:                                                                       "TypeError",
		`dev.queue.writeBuffer(buffer(), 0, new Uint8Array(3))`:                                        "OperationError",
		`buffer().getMappedRange()`:                                                                    "OperationError",
		`dev.createCommandEncoder.call({})`:                                                            "TypeError",
		`new GPUDevice()`:                                                                              "TypeError",
		`await buffer().mapAsync(1)`:                                                                   "OperationError",
		`const b = buffer(U.MAP_READ); const p = b.mapAsync(1); b.unmap(); await p`:                    "AbortError",
		`const b = buffer(U.MAP_READ); const p = b.mapAsync(1); b.destroy(); await p`:                  "AbortError",
		`await dev.createRenderPipelineAsync({ layout: "auto", vertex: { module, entryPoint: "x" } })`: "GPUPipelineError",
		`for (;;) await dev.popErrorScope()`:                                                           "OperationError",
		`document.getElementById("c").getContext("webgpu").getCurrentTexture()`:                        "InvalidStateError",
	} {
		got := run(setup + `dev.pushErrorScope("validation"); dev.pushErrorScope("out-of-memory"); try { ` + src + `; return "none"; } catch (e) { return e.name; }`)
		assert.Equal(t, want, got, src)
	}
	assert.Equal(t, `["GPUValidationError",true,true,1]`, run(`
	const got = new Promise(r => { dev.onuncapturederror = e => r([e.error.constructor.name, e.error instanceof GPUValidationError, e.error.message.length > 0]); });
	const m = dev.createShaderModule({ code: "fn a() {}\nbad" });
	while (await dev.popErrorScope().then(() => true, () => false));
	dev.createBuffer({ size: 4, usage: 0 });
	return [...await got, (await m.getCompilationInfo()).messages.length];`))

	// what is done after the device is destroyed does nothing
	assert.Equal(t, `["destroyed",true]`, run(`
	const b = dev.createBuffer({ size: 4, usage: 8 });
	dev.destroy();
	dev.queue.writeBuffer(b, 0, new Uint8Array(4));
	const enc = dev.createCommandEncoder();
	enc.clearBuffer(b);
	dev.queue.submit([enc.finish()]);
	dev.createTexture({ size: [4, 4], format: "rgba8unorm", usage: 4 }).createView();
	const info = await dev.lost;
	return [info.reason, info instanceof GPUDeviceLostInfo];`))
}

func TestSetOverrides(t *testing.T) {
	code := `// override a = 1;
override a: f32 = 2.0; @id(3) override b: u32; override c = true; override d: i32 = a * 2;`
	got, err := setOverrides(code, map[string]float64{"a": 5, "3": 6, "c": 0})
	require.NoError(t, err)
	assert.Equal(t, `override a: f32 = 5.0; @id(3) override b: u32 = 6u; override c: bool = false; override d: i32 = a * 2;`, strings.TrimSpace(got))
	_, err = setOverrides(code, map[string]float64{"none": 5})
	assert.Error(t, err)
	_, err = setOverrides(code, map[string]float64{"d": 1.5})
	assert.Error(t, err)
}

func TestHalfFloat(t *testing.T) {
	for i := range 256 {
		f := float32(i) / 255
		assert.InDelta(t, f, halfFloat(toHalf(f)), 0.0005)
	}
	assert.Equal(t, uint16(0x3c00), toHalf(1))
}
