// The classes of WebGL, whose methods are in Go (see webgl.go), loaded when
// a page first uses them. h has what they need of the prelude.
(function (D, h) {
	"use strict";
	const { EventTarget, Event, canvasSource, ImageData } = h;
	const illegal = () => new TypeError("Illegal constructor");
	const globals = {}, protos = {};
	const newClass = name => {
		const c = ({ [name]: class { constructor() { throw illegal(); } } })[name];
		Object.defineProperty(c.prototype, Symbol.toStringTag, { value: name, configurable: true });
		globals[name] = c;
		return c;
	};
	const objects = ["Buffer", "Texture", "Program", "Shader", "Framebuffer", "Renderbuffer", "VertexArrayObject", "Sampler", "Query", "Sync", "TransformFeedback", "UniformLocation", "ActiveInfo", "ShaderPrecisionFormat"];
	for (const k of objects) protos["WebGL" + k] = newClass("WebGL" + k).prototype;
	class WebGLContextEvent extends Event {
		constructor(type, init) { super(type, init); this.statusMessage = init && init.statusMessage || ""; }
	}
	globals.WebGLContextEvent = WebGLContextEvent;

	// all has the methods of both versions, of which those here are for WebGL
	// 2 only.
	const all = {};
	D.glInit(protos, { Float32Array, Int32Array, Uint32Array, dispatch: (o, type) => o.dispatchEvent(new WebGLContextEvent(type, { cancelable: true })) }, all);
	const methods2 = new Set(`beginQuery beginTransformFeedback bindBufferBase bindBufferRange bindSampler bindTransformFeedback bindVertexArray blitFramebuffer clearBufferfi
		clearBufferfv clearBufferiv clearBufferuiv clientWaitSync compressedTexImage3D compressedTexSubImage3D copyBufferSubData copyTexSubImage3D createQuery createSampler
		createTransformFeedback createVertexArray deleteQuery deleteSampler deleteSync deleteTransformFeedback deleteVertexArray drawArraysInstanced drawBuffers
		drawElementsInstanced drawRangeElements endQuery endTransformFeedback fenceSync framebufferTextureLayer getActiveUniformBlockName getActiveUniformBlockParameter
		getActiveUniforms getBufferSubData getFragDataLocation getIndexedParameter getInternalformatParameter getQuery getQueryParameter getSamplerParameter getSyncParameter
		getTransformFeedbackVarying getUniformBlockIndex getUniformIndices invalidateFramebuffer invalidateSubFramebuffer isQuery isSampler isSync isTransformFeedback
		isVertexArray pauseTransformFeedback readBuffer renderbufferStorageMultisample resumeTransformFeedback samplerParameterf samplerParameteri texImage3D texStorage2D
		texStorage3D texSubImage3D transformFeedbackVaryings uniform1ui uniform1uiv uniform2ui uniform2uiv uniform3ui uniform3uiv uniform4ui uniform4uiv uniformBlockBinding
		uniformMatrix2x3fv uniformMatrix2x4fv uniformMatrix3x2fv uniformMatrix3x4fv uniformMatrix4x2fv uniformMatrix4x3fv vertexAttribDivisor vertexAttribI4i vertexAttribI4iv
		vertexAttribI4ui vertexAttribI4uiv vertexAttribIPointer waitSync`.split(/\s+/));

	// sourceOf returns the image of a source for a texture, as arguments of
	// _texImage, or null for one that is not loaded.
	const sourceOf = src => {
		if (src instanceof ImageData) return [src.data, src.width, src.height];
		const s = canvasSource(src);
		return s && [s.image, s.width, s.height];
	};
	const isSource = v => typeof v === "object" && v !== null && !ArrayBuffer.isView(v) && !(v instanceof ArrayBuffer);
	const { texImage2D, texSubImage2D, texImage3D, texSubImage3D, _texImage, _texSubImage } = all;
	const none = () => {};
	const more = {
		texImage2D(target, level, internal, a, b, c, format, type, data) {
			if (arguments.length <= 6) {
				if (!isSource(c)) throw new TypeError("the source is not an image");
				format = a; type = b; data = c;
			} else if (!isSource(data)) return texImage2D.apply(this, arguments);
			const s = sourceOf(data);
			if (s) _texImage.call(this, target, level, internal, format, type, ...s);
		},
		texSubImage2D(target, level, x, y, a, b, c, type, data) {
			let format = c;
			if (arguments.length <= 7) {
				if (!isSource(c)) throw new TypeError("the source is not an image");
				format = a; type = b; data = c;
			} else if (!isSource(data)) return texSubImage2D.apply(this, arguments);
			const s = sourceOf(data);
			if (s) _texSubImage.call(this, target, level, x, y, 0, format, type, ...s);
		},
		texImage3D(target, level, internal, w, h, d, border, format, type, data) {
			if (!isSource(data)) return texImage3D.apply(this, arguments);
			const s = sourceOf(data);
			if (!s) return;
			texImage3D.call(this, target, level, internal, w, h, d, border, format, type, null);
			_texSubImage.call(this, target, level, 0, 0, 0, format, type, ...s);
		},
		texSubImage3D(target, level, x, y, z, w, h, d, format, type, data) {
			if (!isSource(data)) return texSubImage3D.apply(this, arguments);
			const s = sourceOf(data);
			if (s) _texSubImage.call(this, target, level, x, y, z, format, type, ...s);
		},
		getContextAttributes() { return this._lost ? null : { ...this._attributes }; },
		getShaderPrecisionFormat(shader, type) {
			const int = type >= 0x8DF3;
			return Object.assign(Object.create(protos.WebGLShaderPrecisionFormat), int ? { rangeMin: 31, rangeMax: 30, precision: 0 } : { rangeMin: 127, rangeMax: 127, precision: 23 });
		},
		getSupportedExtensions() { return Object.keys(extensionsOf(this)); },
		getExtension(name) {
			name = String(name).toLowerCase();
			const exts = extensionsOf(this), key = Object.keys(exts).find(k => k.toLowerCase() === name);
			if (!key) return null;
			const ext = exts[key];
			if (typeof ext === "function") exts[key] = Object.freeze(ext(this));
			return exts[key];
		},
		makeXRCompatible() { return Promise.resolve(); },
		drawingBufferStorage: none,

		// Commands are done in order, so that what is waited for is done.
		fenceSync() { return Object.create(protos.WebGLSync); },
		deleteSync(s) { if (s) s._deleted = true; },
		clientWaitSync() { this.flush(); return 0x911A; },
		waitSync: none,
		getSyncParameter(s, p) { return { 0x9112: 0x9116, 0x9113: 0x9117, 0x9114: 0x9119, 0x9115: 0 }[p]; },

		// Transform feedback is not supported.
		createTransformFeedback() { return Object.create(protos.WebGLTransformFeedback); },
		deleteTransformFeedback(t) { if (t) t._deleted = true; },
		bindTransformFeedback: none,
		transformFeedbackVaryings: none,
		beginTransformFeedback() { D.log && D.log("warn", "WebGL: transform feedback is not supported"); },
		endTransformFeedback: none,
		pauseTransformFeedback: none,
		resumeTransformFeedback: none,
		getTransformFeedbackVarying() { return null; },
	};
	for (const k of objects.slice(0, -3)) {
		const name = "is" + k.replace("Object", ""), c = globals["WebGL" + k];
		if (k === "Sync" || k === "TransformFeedback") more[name] = o => o instanceof c && !o._deleted;
		else more[name] = function (o) { return o instanceof c && all._is.call(this, o); };
	}
	Object.assign(all, more);

	// The extensions of each version: their constants, and functions that are
	// methods of WebGL 2. Those that are made have the object in place of the
	// function that makes them.
	const methodsOf = (gl, o, suffix, names) => {
		for (const n of names) o[n + suffix] = (...a) => all[n].apply(gl, a);
		return o;
	};
	const empty = () => ({});
	const extensions = {
		1: {
			ANGLE_instanced_arrays: gl => methodsOf(gl, { VERTEX_ATTRIB_ARRAY_DIVISOR_ANGLE: 0x88FE }, "ANGLE", ["drawArraysInstanced", "drawElementsInstanced", "vertexAttribDivisor"]),
			EXT_blend_minmax: () => ({ MIN_EXT: 0x8007, MAX_EXT: 0x8008 }),
			EXT_frag_depth: empty, EXT_shader_texture_lod: empty, OES_element_index_uint: empty, OES_standard_derivatives: () => ({ FRAGMENT_SHADER_DERIVATIVE_HINT_OES: 0x8B8B }),
			EXT_sRGB: () => ({ SRGB_EXT: 0x8C40, SRGB_ALPHA_EXT: 0x8C42, SRGB8_ALPHA8_EXT: 0x8C43, FRAMEBUFFER_ATTACHMENT_COLOR_ENCODING_EXT: 0x8210 }),
			OES_texture_float: empty, OES_texture_half_float: () => ({ HALF_FLOAT_OES: 0x8D61 }), OES_texture_half_float_linear: empty,
			OES_vertex_array_object: gl => {
				const o = methodsOf(gl, { VERTEX_ARRAY_BINDING_OES: 0x85B5 }, "OES", ["createVertexArray", "deleteVertexArray", "bindVertexArray", "isVertexArray"]);
				return o;
			},
			WEBGL_color_buffer_float: () => ({ RGBA32F_EXT: 0x8814, FRAMEBUFFER_ATTACHMENT_COMPONENT_TYPE_EXT: 0x8211, UNSIGNED_NORMALIZED_EXT: 0x8C17 }),
			WEBGL_depth_texture: () => ({ UNSIGNED_INT_24_8_WEBGL: 0x84FA }),
			WEBGL_draw_buffers: gl => {
				const o = { MAX_COLOR_ATTACHMENTS_WEBGL: 0x8CDF, MAX_DRAW_BUFFERS_WEBGL: 0x8824 };
				for (let i = 0; i < 16; i++) { o["COLOR_ATTACHMENT" + i + "_WEBGL"] = 0x8CE0 + i; o["DRAW_BUFFER" + i + "_WEBGL"] = 0x8825 + i; }
				return methodsOf(gl, o, "WEBGL", ["drawBuffers"]);
			},
		},
		2: { EXT_color_buffer_float: empty },
		both: {
			EXT_color_buffer_half_float: () => ({ RGBA16F_EXT: 0x881A, RGB16F_EXT: 0x881B, FRAMEBUFFER_ATTACHMENT_COMPONENT_TYPE_EXT: 0x8211, UNSIGNED_NORMALIZED_EXT: 0x8C17 }),
			EXT_texture_filter_anisotropic: () => ({ TEXTURE_MAX_ANISOTROPY_EXT: 0x84FE, MAX_TEXTURE_MAX_ANISOTROPY_EXT: 0x84FF }),
			WEBGL_debug_renderer_info: () => ({ UNMASKED_VENDOR_WEBGL: 0x9245, UNMASKED_RENDERER_WEBGL: 0x9246 }),
			WEBGL_lose_context: gl => ({
				loseContext() { gl._lost = true; all._lose.call(gl); },
				restoreContext: none,
			}),
		},
	};
	function extensionsOf(gl) {
		if (gl._lost) return {};
		if (gl._extensions) return gl._extensions;
		const exts = { ...extensions[gl._version], ...extensions.both };
		if (all._filterFloat.call(gl)) exts.OES_texture_float_linear = empty;
		if (all._blendFloat.call(gl)) exts.EXT_float_blend = empty;
		const cs = all._compressions.call(gl);
		for (const k in cs) {
			const c = cs[k];
			if (k === "WEBGL_compressed_texture_astc") c.getSupportedProfiles = () => ["ldr"];
			exts[k] = () => c;
		}
		Object.defineProperty(gl, "_extensions", { value: exts });
		return exts;
	}

	const classes = {};
	for (const version of [1, 2]) {
		const c = classes[version] = newClass(version === 1 ? "WebGLRenderingContext" : "WebGL2RenderingContext");
		for (const [k, v] of Object.entries(D.glConstants(version))) {
			const d = { value: v, enumerable: true };
			Object.defineProperty(c, k, d);
			Object.defineProperty(c.prototype, k, d);
		}
		for (const k in all) {
			if (version === 1 && methods2.has(k)) continue;
			Object.defineProperty(c.prototype, k, { value: all[k], writable: true, configurable: true, enumerable: k[0] !== "_" });
		}
		Object.defineProperties(c.prototype, {
			drawingBufferWidth: { get() { return all._width.call(this); }, configurable: true, enumerable: true },
			drawingBufferHeight: { get() { return all._height.call(this); }, configurable: true, enumerable: true },
			drawingBufferColorSpace: { get() { return "srgb"; }, set: none, configurable: true, enumerable: true },
			unpackColorSpace: { get() { return "srgb"; }, set: none, configurable: true, enumerable: true },
			drawingBufferFormat: { get() { return 0x8058; }, configurable: true, enumerable: true },
		});
	}

	// newContext returns a context of a version for a canvas, or null if there
	// can be none.
	const newContext = (canvas, id, version, opts) => {
		const attributes = { alpha: true, antialias: true, depth: true, desynchronized: false, failIfMajorPerformanceCaveat: false, powerPreference: "default", premultipliedAlpha: true, preserveDrawingBuffer: false, stencil: false, xrCompatible: false };
		if (opts && typeof opts === "object") {
			for (const k in attributes) if (opts[k] !== undefined) attributes[k] = k === "powerPreference" ? String(opts[k]) : !!opts[k];
		}
		const gl = Object.create(classes[version].prototype);
		if (!D.glContext(gl, id, canvas, version, attributes)) return null;
		Object.defineProperties(gl, { canvas: { value: canvas, enumerable: true }, _version: { value: version }, _attributes: { value: attributes }, _lost: { value: false, writable: true } });
		return gl;
	};
	return { globals, newContext };
})
