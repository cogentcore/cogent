// The classes of WebGPU, whose other methods are in Go (see webgpu.go),
// loaded when a page first uses them. h has what they need of the prelude.
(function (D, h) {
	"use strict";
	const { domException, DOMException, EventTarget, Event, canvasSource, ImageData } = h;
	const illegal = () => new TypeError("Illegal constructor");
	const cls = {};
	for (const name of ["GPUAdapterInfo", "GPUAdapter", "GPUSupportedLimits", "GPUQueue", "GPUBuffer", "GPUTexture", "GPUTextureView", "GPUSampler",
		"GPUBindGroupLayout", "GPUBindGroup", "GPUPipelineLayout", "GPUShaderModule", "GPUCompilationInfo", "GPUCompilationMessage", "GPURenderPipeline",
		"GPUComputePipeline", "GPUQuerySet", "GPUCommandEncoder", "GPUCommandBuffer", "GPURenderPassEncoder", "GPUComputePassEncoder", "GPURenderBundleEncoder",
		"GPURenderBundle", "GPUCanvasContext", "GPUDeviceLostInfo", "GPUExternalTexture", "GPU"]) {
		cls[name] = ({ [name]: class { constructor() { throw illegal(); } } })[name];
		Object.defineProperty(cls[name].prototype, Symbol.toStringTag, { value: name, configurable: true });
	}
	// make returns an object of the given class, which has no constructor.
	const make = (c, props) => Object.assign(Object.create(c.prototype), props);
	class GPUDevice extends EventTarget { constructor() { throw illegal(); } }
	cls.GPUDevice = GPUDevice;
	class GPUSupportedFeatures extends Set { }
	class WGSLLanguageFeatures extends Set { }
	class GPUError {
		constructor(message) { this.message = String(message); }
	}
	class GPUValidationError extends GPUError { }
	class GPUOutOfMemoryError extends GPUError { }
	class GPUInternalError extends GPUError { }
	const newError = (kind, message) => new (kind === "out-of-memory" ? GPUOutOfMemoryError : kind === "internal" ? GPUInternalError : GPUValidationError)(message);
	class GPUPipelineError extends DOMException {
		constructor(message = "", options) { super(message, "GPUPipelineError"); this.reason = options && options.reason || "validation"; }
	}
	class GPUUncapturedErrorEvent extends Event {
		constructor(type, init) { super(type, init); this.error = init && init.error; }
	}
	const constants = {
		GPUBufferUsage: { MAP_READ: 1, MAP_WRITE: 2, COPY_SRC: 4, COPY_DST: 8, INDEX: 16, VERTEX: 32, UNIFORM: 64, STORAGE: 128, INDIRECT: 256, QUERY_RESOLVE: 512 },
		GPUTextureUsage: { COPY_SRC: 1, COPY_DST: 2, TEXTURE_BINDING: 4, STORAGE_BINDING: 8, RENDER_ATTACHMENT: 16 },
		GPUShaderStage: { VERTEX: 1, FRAGMENT: 2, COMPUTE: 4 },
		GPUColorWrite: { RED: 1, GREEN: 2, BLUE: 4, ALPHA: 8, ALL: 15 },
		GPUMapMode: { READ: 1, WRITE: 2 },
	};
	for (const k in constants) Object.freeze(constants[k]);

	// define adds methods to a class.
	const define = (c, methods) => {
		for (const m in methods) Object.defineProperty(c.prototype, m, { value: methods[m], writable: true, configurable: true, enumerable: true });
	};
	// settle returns a promise for the function, which is called with the
	// functions that settle it: an error has a name and a message.
	const settle = f => new Promise((resolve, reject) => f(resolve, (name, message) =>
		reject(name === "TypeError" ? new TypeError(message) : name === "GPUPipelineError" ? new GPUPipelineError(message) : domException(name, message))));

	const protos = {};
	for (const k in cls) protos[k] = cls[k].prototype;
	D.gpuInit(protos, {
		uncaptured(device, kind, message) { device.dispatchEvent(new GPUUncapturedErrorEvent("uncapturederror", { error: newError(kind, message), cancelable: true })); },
	});

	const adapterOf = (features, limits, vendor, architecture, fallback) => make(cls.GPUAdapter, {
		features: new GPUSupportedFeatures(features),
		limits: make(cls.GPUSupportedLimits, limits),
		info: make(cls.GPUAdapterInfo, { vendor, architecture, device: "", description: "", subgroupMinSize: 4, subgroupMaxSize: 128, isFallbackAdapter: fallback }),
		isFallbackAdapter: fallback,
		_used: false,
	});
	define(cls.GPU, {
		requestAdapter(options) {
			if (options && options.forceFallbackAdapter) return Promise.resolve(null);
			return new Promise((resolve, reject) => D.gpuAdapter((features, ...v) => resolve(features && adapterOf(features, ...v)), reject));
		},
		getPreferredCanvasFormat() { return "rgba8unorm"; },
	});
	define(cls.GPUAdapter, {
		requestDevice(descriptor = {}) {
			if (this._used) return Promise.reject(domException("OperationError", "the adapter was used for a device already"));
			let lost;
			const lostPromise = new Promise(resolve => { lost = (reason, message) => resolve(make(cls.GPUDeviceLostInfo, { reason, message })); });
			return settle((resolve, reject) => D.gpuDevice((device, queue, features, limits) => {
				this._used = true;
				for (const [k, value] of Object.entries({
					queue, features: new GPUSupportedFeatures(features), limits: make(cls.GPUSupportedLimits, limits), lost: lostPromise, adapterInfo: this.info,
				})) Object.defineProperty(device, k, { value, enumerable: true });
				resolve(device);
			}, reject, lost, descriptor));
		},
		requestAdapterInfo() { return Promise.resolve(this.info); },
	});
	const onerror = new WeakMap();
	Object.defineProperty(GPUDevice.prototype, "onuncapturederror", {
		get() { return onerror.get(this) || null; },
		set(f) {
			const old = onerror.get(this);
			if (old) this.removeEventListener("uncapturederror", old);
			if (typeof f === "function") { onerror.set(this, f); this.addEventListener("uncapturederror", f); } else onerror.delete(this);
		},
		configurable: true, enumerable: true,
	});
	define(GPUDevice, {
		popErrorScope() {
			const v = this._popErrorScope();
			if (!v) return Promise.reject(domException("OperationError", "there is no error scope"));
			return Promise.resolve(v.length ? newError(...v) : null);
		},
		createRenderPipelineAsync(descriptor) { return settle((resolve, reject) => this._pipelineAsync(descriptor, false, p => resolve(withDevice(p, this)), reject)); },
		createComputePipelineAsync(descriptor) { return settle((resolve, reject) => this._pipelineAsync(descriptor, true, p => resolve(withDevice(p, this)), reject)); },
		importExternalTexture() { throw domException("NotSupportedError", "external textures are not supported"); },
	});
	const devices = new WeakMap();
	const withDevice = (p, d) => { devices.set(p, d); return p; };
	for (const m of ["createRenderPipeline", "createComputePipeline"]) {
		const f = GPUDevice.prototype[m];
		define(GPUDevice, { [m](descriptor) { return withDevice(f.call(this, descriptor), this); } });
	}
	for (const c of [cls.GPURenderPipeline, cls.GPUComputePipeline]) define(c, { getBindGroupLayout(index) { return this._groupLayout(devices.get(this), index); } });
	define(cls.GPUShaderModule, {
		getCompilationInfo() {
			const [message, lineNum, linePos] = this._messages();
			const messages = message === undefined ? [] : [make(cls.GPUCompilationMessage, { message, type: "error", lineNum, linePos, offset: 0, length: 0 })];
			return Promise.resolve(make(cls.GPUCompilationInfo, { messages }));
		},
	});
	define(cls.GPUBuffer, {
		mapAsync(mode, offset, size) { return settle((resolve, reject) => this._mapAsync(resolve, reject, mode, offset, size)); },
	});
	define(cls.GPUQueue, {
		onSubmittedWorkDone() { return new Promise((resolve, reject) => this._onSubmittedWorkDone(resolve, reject)); },
		copyExternalImageToTexture(source, destination, size) {
			const src = source.source;
			const s = src instanceof ImageData ? { image: D.pixelsImage(src.data, src.width, src.height) } : canvasSource(src);
			if (!s) throw domException("InvalidStateError", "the source is not loaded");
			const o = source.origin || [];
			const [x = 0, y = 0] = typeof o[Symbol.iterator] === "function" ? o : [o.x, o.y];
			this._copyImage(s.image, x, y, !!source.flipY, destination, size);
		},
	});
	define(cls.GPUCanvasContext, {
		configure(configuration) {
			this._configure(configuration);
			this._configuration = Object.assign({ usage: 16, viewFormats: [], colorSpace: "srgb", toneMapping: { mode: "standard" }, alphaMode: "opaque" }, configuration);
		},
		getConfiguration() { return this._configuration || null; },
	});
	const unconfigure = cls.GPUCanvasContext.prototype.unconfigure;
	define(cls.GPUCanvasContext, { unconfigure() { unconfigure.call(this); this._configuration = null; } });

	const gpu = make(cls.GPU, { wgslLanguageFeatures: new WGSLLanguageFeatures(["readonly_and_readwrite_storage_textures", "packed_4x8_integer_dot_product", "pointer_composite_access"]) });
	return {
		gpu,
		globals: Object.assign({ GPUSupportedFeatures, WGSLLanguageFeatures, GPUError, GPUValidationError, GPUOutOfMemoryError, GPUInternalError, GPUPipelineError, GPUUncapturedErrorEvent }, cls, constants),
		// canvasContext returns the context of a canvas (with the id of an
		// element, or 0).
		canvasContext(canvas, id) {
			const c = Object.create(cls.GPUCanvasContext.prototype);
			Object.defineProperty(c, "canvas", { value: canvas, enumerable: true });
			c._init(id, canvas);
			return c;
		},
	};
})
