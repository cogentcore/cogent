// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

// The classes of WebAssembly, over the functions of webassembly.go: this is
// loaded when a page first uses it.
(function (D) {
	"use strict";
	const ID = Symbol("wasm");
	const errorClass = name => {
		const cls = { [name]: class extends Error {} }[name];
		Object.defineProperty(cls.prototype, "name", { value: name, configurable: true, writable: true });
		return cls;
	};
	const CompileError = errorClass("CompileError"), LinkError = errorClass("LinkError"), RuntimeError = errorClass("RuntimeError");
	D.wasmErrors({ CompileError, LinkError, RuntimeError });

	const kinds = ["function", "table", "memory", "global"];
	const valueTypes = { i32: 0x7F, i64: 0x7E, f32: 0x7D, f64: 0x7C, v128: 0x7B, anyfunc: 0x70, funcref: 0x70, externref: 0x6F };
	const objects = new Map(); // the objects of externs, by id
	const functionIDs = new WeakMap(); // the ids of functions

	// bytesOf returns the buffer of the bytes of a module.
	const bytesOf = b => {
		if (ArrayBuffer.isView(b)) return b.buffer.slice(b.byteOffset, b.byteOffset + b.byteLength);
		if (b instanceof ArrayBuffer) return b;
		throw new TypeError("the argument must be a buffer or a view of one");
	};
	// limit returns a limit of a memory or table.
	const limit = (v, name, most) => {
		v = Number(v);
		if (!(v >= 0 && v <= most)) throw new TypeError(name + " must be from 0 to " + most);
		return Math.trunc(v);
	};
	const limits = (desc, most) => {
		if (desc === null || typeof desc !== "object") throw new TypeError("the descriptor must be an object");
		const v = desc.initial !== undefined ? desc.initial : desc.minimum;
		if (v === undefined) throw new TypeError("the property 'initial' is required");
		const min = limit(v, "initial", most);
		const max = desc.maximum === undefined ? undefined : limit(desc.maximum, "maximum", 0xFFFFFFFF);
		if (max !== undefined && max < min) throw new RangeError("maximum is less than initial");
		return [min, max];
	};
	// ranged returns what f does, whose errors are RangeErrors.
	const ranged = (f, msg) => {
		try { return f(); } catch (e) { throw e === "RangeError" ? new RangeError(msg) : e; }
	};

	class Module {
		constructor(bytes) { this[ID] = D.wasmCompile(bytesOf(bytes)); }
		static imports(m) {
			const a = D.wasmTypes(m[ID])[0], r = [];
			for (let i = 0; i < a.length; i += 3) r.push({ module: a[i], name: a[i + 1], kind: a[i + 2] });
			return r;
		}
		static exports(m) {
			const a = D.wasmTypes(m[ID])[1], r = [];
			for (let i = 0; i < a.length; i += 2) r.push({ name: a[i], kind: a[i + 1] });
			return r;
		}
		static customSections(m, name) { return D.wasmCustom(m[ID], String(name)); }
	}

	class Memory {
		constructor(desc) {
			const [min, max] = limits(desc, 65536);
			if (desc.shared) throw new TypeError("shared memories are not supported");
			this[ID] = D.wasmNew(2, 0, false, min, max === undefined ? max : Math.min(max, 65536));
			objects.set(this[ID], this);
		}
		get buffer() { return D.wasmBuffer(this[ID]); }
		grow(n) {
			const old = D.wasmGrowMemory(this[ID], limit(n, "the pages", 0xFFFFFFFF));
			if (old < 0) throw new RangeError("the memory cannot grow by " + n + " pages");
			return old;
		}
	}

	class Table {
		constructor(desc, value) {
			const [min, max] = limits(desc, 10000000);
			const type = valueTypes[desc.element];
			if (type !== 0x70 && type !== 0x6F) throw new TypeError("the element must be 'anyfunc' or 'externref'");
			this[ID] = D.wasmNew(1, type, false, min, max);
			this._refs = type === 0x6F;
			objects.set(this[ID], this);
			if (value !== undefined && value !== null) for (let i = 0; i < min; i++) this.set(i, value);
		}
		get length() { return D.wasmTableSize(this[ID]); }
		get(i) {
			if (!(i >= 0 && i < this.length)) throw new RangeError("the index " + i + " is not in the table");
			const v = D.wasmTableGet(this[ID], i);
			return this._refs || v === null ? v : object(0, v);
		}
		set(i, v) {
			if (!(i >= 0 && i < this.length)) throw new RangeError("the index " + i + " is not in the table");
			ranged(() => D.wasmTableSet(this[ID], i, this._value(v, arguments.length < 2)), "the element cannot be set");
		}
		grow(n, v) {
			const f = this._value(v, arguments.length < 2);
			const old = D.wasmTableGrow(this[ID], limit(n, "the elements", 0xFFFFFFFF), f);
			if (old < 0) throw new RangeError("the table cannot grow by " + n);
			if (!this._refs && f !== null) for (let i = 0; i < n; i++) this.set(old + i, v);
			return old;
		}
		_value(v, none) {
			if (this._refs) return v;
			if (none || v === null) return null;
			const id = functionIDs.get(v);
			if (id === undefined) throw new TypeError("the element must be null or a function of WebAssembly");
			return id;
		}
	}

	class Global {
		constructor(desc, value) {
			if (desc === null || typeof desc !== "object") throw new TypeError("the descriptor must be an object");
			const type = valueTypes[desc.value];
			if (!type || type === 0x7B) throw new TypeError("the type of the global is not valid");
			if (value === undefined && type !== 0x6F) value = type === 0x7E ? BigInt(0) : type === 0x70 ? null : 0;
			this[ID] = D.wasmNew(3, type, !!desc.mutable, 0, undefined, value);
			objects.set(this[ID], this);
		}
		get value() { return D.wasmGlobal(this[ID]); }
		set value(v) { D.wasmSetGlobal(this[ID], v); }
		valueOf() { return this.value; }
	}

	// object returns the object of the extern of the given kind and id.
	const object = (kind, id) => {
		let o = objects.get(id);
		if (o) return o;
		if (kind === 0) {
			o = D.wasmFunction(id);
			functionIDs.set(o, id);
		} else {
			o = Object.create([null, Table, Memory, Global][kind].prototype);
			o[ID] = id;
			if (kind === 1) o._refs = D.wasmIsRefs(id);
		}
		objects.set(id, o);
		return o;
	};

	class Instance {
		constructor(m, imports) {
			if (!(m instanceof Module)) throw new TypeError("the argument must be a WebAssembly.Module");
			const need = D.wasmTypes(m[ID])[0], vals = [];
			if (need.length && (imports === null || typeof imports !== "object")) throw new TypeError("the imports must be an object");
			for (let i = 0; i < need.length; i += 3) {
				const [mod, name, kind] = [need[i], need[i + 1], need[i + 2]];
				const from = imports[mod], at = "import '" + mod + "' '" + name + "'";
				if (from === null || (typeof from !== "object" && typeof from !== "function")) throw new TypeError(at + ": the module is not an object or function");
				let v = from[name];
				if (kind === "tag") throw new LinkError(at + ": tags are not supported");
				if (kind === "function") {
					if (typeof v !== "function") throw new LinkError(at + ": a function is required");
					// (those of tables are called as those of scripts are)
					if (functionIDs.has(v) && D.wasmIsExport(functionIDs.get(v))) v = functionIDs.get(v);
				} else if (kind === "global" && (typeof v === "number" || typeof v === "bigint" || v === null)) {
				} else {
					if (!(v instanceof { table: Table, memory: Memory, global: Global }[kind])) throw new LinkError(at + ": a WebAssembly." + kind[0].toUpperCase() + kind.slice(1) + " is required");
					v = kind === "global" ? String(v[ID]) : v[ID];
				}
				vals.push(v);
			}
			const out = D.wasmInstantiate(m[ID], vals), exports = Object.create(null);
			for (let i = 0; i < out.length; i += 3) Object.defineProperty(exports, out[i], { value: object(out[i + 1], out[i + 2]), enumerable: true });
			Object.defineProperty(this, "exports", { value: Object.freeze(exports), enumerable: true, configurable: true });
		}
	}

	const compile = bytes => new Promise((resolve, reject) => {
		D.wasmCompileAsync(bytesOf(bytes), id => {
			const m = Object.create(Module.prototype);
			m[ID] = id;
			resolve(m);
		}, msg => reject(new CompileError(msg)));
	});
	const instantiate = (source, imports) => {
		if (source instanceof Module) return new Promise(resolve => resolve(new Instance(source, imports)));
		return compile(source).then(module => ({ module, instance: new Instance(module, imports) }));
	};
	// responseBytes returns the bytes of a response, for streaming.
	const responseBytes = async source => {
		const r = await source;
		if (!r || typeof r.arrayBuffer !== "function") throw new TypeError("the argument must be a Response");
		if (!r.ok) throw new TypeError("the response has the status " + r.status);
		const type = ((r.headers && r.headers.get("content-type")) || "").split(";")[0].trim().toLowerCase();
		if (type !== "application/wasm") throw new TypeError("the type of the response must be application/wasm, not '" + type + "'");
		return r.arrayBuffer();
	};
	const WebAssembly = {
		validate(bytes) {
			bytes = bytesOf(bytes);
			try { D.wasmCompile(bytes); return true; } catch (e) { return false; }
		},
		compile(bytes) { return compile(bytes); },
		instantiate(source, imports) { return instantiate(source, imports); },
		compileStreaming(source) { return responseBytes(source).then(compile); },
		instantiateStreaming(source, imports) { return responseBytes(source).then(b => instantiate(b, imports)); },
	};
	for (const [k, v] of Object.entries({ Module, Instance, Memory, Table, Global, CompileError, LinkError, RuntimeError })) {
		Object.defineProperty(WebAssembly, k, { value: v, writable: true, configurable: true });
		if (v.prototype && !(v.prototype instanceof Error)) Object.defineProperty(v.prototype, Symbol.toStringTag, { value: "WebAssembly." + k, configurable: true });
	}
	Object.defineProperty(WebAssembly, Symbol.toStringTag, { value: "WebAssembly", configurable: true });
	return WebAssembly;
})
