// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

//go:build !js

package script

import (
	_ "embed"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"weak"

	"cogentcore.org/cogent/web/gpuscope"
	"cogentcore.org/core/gpu"
	"github.com/dop251/goja"
	"github.com/oliverbestmann/webgpu/wgpu"
	"golang.org/x/net/html"
)

// WebGPU for the scripts of pages (navigator.gpu). Each page has devices of
// its own on the GPU of the app. The classes are in webgpu.js, which is
// loaded when a page first uses them, with their methods from here (see
// defineGPU). The objects of the scripts have their Go value as those of
// canvases do (see [Engine.setRef]).
//
// An error of wgpu-native that nothing gets ends the app, as do some wrong
// uses of its functions, so nothing that a page does reaches it unchecked:
// all calls are in [gpuDevice.check], which gets their errors, and what
// ends the app in any case is checked before (as submitting commands that
// use a destroyed buffer). The commands of encoders are recorded, and are
// only encoded when the encoder is finished, so that those that are not
// valid give one error then, as in browsers. For the errors, the page has
// the error scopes and events of WebGPU, made here.

//go:embed webgpu.js
var webgpuSource string

// gpuState has the WebGPU state of an engine, used in tasks.
type gpuState struct {
	// protos has the prototypes of the classes by their name, and hooks
	// the functions of webgpu.js that are called from here.
	protos map[string]*goja.Object
	hooks  *goja.Object

	canvases map[*html.Node]*gpuCanvas

	gl glState

	// devices are those of the page, with the mutex of the engine.
	devices []*gpuDevice
}

// pageGPU is the GPU of the devices of pages, which is found once.
var pageGPU = sync.OnceValues(func() (*gpu.GPU, error) { return gpu.TryNewGPU(nil) })

// gpuDevice is a GPUDevice of a page (and its GPUQueue).
type gpuDevice struct {
	e     *Engine
	dev   *wgpu.Device
	queue *wgpu.Queue
	obj   *goja.Object

	// webgl is whether it is for WebGL, of which the page knows nothing.
	webgl bool

	// mu is held for the calls whose errors are gotten, as the scopes for
	// them are those of the device.
	mu sync.Mutex

	// scopes are the error scopes of the page.
	scopes []gpuErrorScope

	// lost is whether the device was destroyed or lost, after which it
	// does nothing, and onLost resolves its lost promise.
	lost   bool
	onLost goja.Callable

	// logged is the number of errors that were logged.
	logged int

	// waiting is the number of callbacks that are waited for, for which
	// the device is polled, and closed is whether the page is.
	waiting atomic.Int32
	polling atomic.Bool
	closed  atomic.Bool

	// allocated is the size of the resources made since the last garbage
	// collection that was run for them (see [gpuDevice.allocate]).
	allocated uint64
}

type gpuErrorScope struct {
	filter, message string
	failed          bool
}

// check calls the given function, which uses the device, returning whether
// there were no errors, of which the page is told (with what was done).
func (d *gpuDevice) check(what string, f func() error) bool {
	if d.lost {
		return false
	}
	err := d.do(f)
	if err == nil {
		return true
	}
	kind := "validation"
	var ge *gpuscope.Error
	if errors.As(err, &ge) && ge.OutOfMemory {
		kind = "out-of-memory"
	}
	d.raise(kind, what+": "+err.Error())
	return false
}

// do calls the given function and returns the errors of the device in it,
// or its panics (as those of the wgpu package). It can be called in any
// goroutine.
func (d *gpuDevice) do(f func() error) (err error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	defer func() {
		if r := recover(); r != nil {
			if re, ok := r.(error); ok {
				err = re
			} else {
				err = fmt.Errorf("%v", r)
			}
		}
	}()
	return gpuscope.Do(d.dev, f)
}

// raise tells the page of an error: its innermost error scope for it, or
// else with an uncapturederror event and in the console.
func (d *gpuDevice) raise(kind, message string) {
	if d.lost {
		return
	}
	for i := len(d.scopes) - 1; i >= 0; i-- {
		s := &d.scopes[i]
		if s.filter != kind {
			continue
		}
		if !s.failed {
			s.failed, s.message = true, message
		}
		return
	}
	const most = 20
	if d.logged < most {
		d.e.logf(slog.LevelWarn, "WebGPU %s error: %s", kind, message)
	} else if d.logged == most {
		d.e.logf(slog.LevelWarn, "WebGPU: too many errors, no more are shown")
	}
	d.logged++
	if d.webgl {
		return
	}
	d.e.Post(func() { d.e.gpuHook("uncaptured", d.obj, kind, message) })
}

// lostCallback returns the callback of the wgpu device for when it is lost,
// other than by the page, which calls the given function in a task of the
// page. It does not hold the device (or the page): the wgpu package keeps the
// callback for as long as the program runs, and with it, it kept each page
// that had a device in memory, with all of its resources of the GPU, as the
// examples of threejs.org, at 100 MB each.
func (d *gpuDevice) lostCallback(lost func(d *gpuDevice, message string)) wgpu.DeviceLostCallback {
	w := weak.Make(d)
	return func(reason wgpu.DeviceLostReason, message string) {
		d := w.Value()
		if d == nil || reason != wgpu.DeviceLostReasonUnknown || d.closed.Load() {
			return
		}
		d.e.Post(func() { lost(d, message) })
	}
}

// lose makes the device lost, for the given reason of WebGPU.
func (d *gpuDevice) lose(reason, message string) {
	if d.lost {
		return
	}
	d.lost = true
	if d.onLost != nil {
		d.onLost(goja.Undefined(), d.e.vm.ToValue(reason), d.e.vm.ToValue(message))
	}
}

// wait has the device polled until the returned function is called, for a
// callback of it.
func (d *gpuDevice) wait() (done func()) {
	d.waiting.Add(1)
	if d.polling.CompareAndSwap(false, true) {
		go d.poll()
	}
	return sync.OnceFunc(func() { d.waiting.Add(-1) })
}

// poll polls the device while callbacks are waited for: also once the page is
// closed, for at most closedPoll, as the wgpu package keeps a callback, and
// the page with it, until it is called.
func (d *gpuDevice) poll() {
	const closedPoll = 10 * time.Second
	var end time.Time // of polling a closed page
	pause := 100 * time.Microsecond
	for {
		if d.closed.Load() {
			if end.IsZero() {
				end = time.Now().Add(closedPoll)
			} else if time.Now().After(end) {
				return
			}
		}
		n := d.waiting.Load()
		if n == 0 {
			d.polling.Store(false)
			if d.waiting.Load() == 0 || !d.polling.CompareAndSwap(false, true) {
				return
			}
			continue
		}
		d.dev.Poll(false, nil)
		if d.waiting.Load() < n {
			pause = 100 * time.Microsecond
			continue
		}
		time.Sleep(pause)
		pause = min(pause*3/2, 4*time.Millisecond)
	}
}

// allocate records the size of a resource that was made. As the garbage
// collector does not know the memory that resources of the GPU have, it is
// run for those that pages do not destroy.
func (d *gpuDevice) allocate(size uint64) {
	d.allocated += size
	if d.allocated > 512<<20 {
		d.allocated = 0
		go runtime.GC()
	}
}

// closeGPU ends the use of the GPU, as the page is closed.
func (e *Engine) closeGPU() {
	e.mu.Lock()
	ds := e.gpu.devices
	e.mu.Unlock()
	if len(ds) == 0 {
		return
	}
	for _, d := range ds {
		d.closed.Store(true)
	}
	time.AfterFunc(time.Second, runtime.GC) // (its resources are released)
}

// gpuHook calls the given function of webgpu.js.
func (e *Engine) gpuHook(name string, args ...any) goja.Value {
	f, ok := goja.AssertFunction(e.gpu.hooks.Get(name))
	if !ok {
		return goja.Undefined()
	}
	vals := make([]goja.Value, len(args))
	for i, a := range args {
		vals[i] = e.vm.ToValue(a)
	}
	v, err := f(goja.Undefined(), vals...)
	e.reportError(err)
	return v
}

// gpuObject returns a new object of the given class with its Go value, and
// the label of the given descriptor.
func (e *Engine) gpuObject(class string, ref any, ds gpuDesc) *goja.Object {
	o := e.vm.CreateObject(e.gpu.protos[class])
	e.setRef(o, ref)
	o.Set("label", ds.str("label"))
	return o
}

// gpuRef returns the Go value of the given object of a script, or throws.
func gpuRef[T any](e *Engine, v goja.Value) T {
	r, ok := e.refOf(v).(T)
	if !ok {
		panic(e.vm.NewTypeError("the value is not of the type that is needed (%T)", r))
	}
	return r
}

// isNone returns whether the given value is undefined or null.
func isNone(v goja.Value) bool { return v == nil || goja.IsUndefined(v) || goja.IsNull(v) }

// gpuFeatures returns the standard names of the given features.
func gpuFeatures(fs []wgpu.FeatureName) []string {
	names := []string{"core-features-and-limits"}
	for _, f := range fs {
		s := f.String()
		if s != "" && s != names[0] && !strings.HasPrefix(s, "native-") {
			names = append(names, s)
		}
	}
	return names
}

// gpuLimits calls the given function with the name and value of each limit
// of WebGPU of the given ones.
func gpuLimits(l *wgpu.Limits, f func(name string, v reflect.Value)) {
	rv := reflect.ValueOf(l).Elem()
	for i := range rv.NumField() {
		name := rv.Type().Field(i).Name
		switch name {
		case "MaxNonSamplerBindings", "MaxBindingArrayElementsPerShaderStage", "MaxBindingArraySamplerElementsPerShaderStage", "MaxInterStageShaderComponents":
			continue // (not of WebGPU)
		}
		f(strings.ToLower(name[:1])+name[1:], rv.Field(i))
	}
}

func (e *Engine) limitsObject(l wgpu.Limits) *goja.Object {
	o := e.vm.NewObject()
	gpuLimits(&l, func(name string, v reflect.Value) {
		n := v.Uint()
		if v.Kind() == reflect.Uint32 && uint32(n) == wgpu.LimitU32Undefined && name == "maxImmediateSize" {
			n = 0
		}
		o.Set(name, float64(min(n, 1<<53-1)))
	})
	return o
}

// gpuPromise calls the given function to settle a promise of a page, in a
// task.
type gpuPromise struct {
	resolve, reject goja.Callable
}

func (e *Engine) gpuPromise(res, rej goja.Value) gpuPromise {
	a, _ := goja.AssertFunction(res)
	b, _ := goja.AssertFunction(rej)
	return gpuPromise{a, b}
}

func (e *Engine) gpuReject(p gpuPromise, name, msg string) {
	p.reject(goja.Undefined(), e.vm.ToValue(name), e.vm.ToValue(msg))
}

// defineGPU defines the functions of WebGPU for the prelude: gpuLoad
// returns the function of webgpu.js, and gpuInit(protos, hooks) gives the
// prototypes of its classes their methods.
func (e *Engine) defineGPU(set func(name string, f func(call goja.FunctionCall) goja.Value)) {
	vm := e.vm
	e.defineWebGL(set)
	set("gpuLoad", func(call goja.FunctionCall) goja.Value {
		prog, err := goja.Compile("webgpu.js", webgpuSource, false)
		if err == nil {
			var v goja.Value
			if v, err = vm.RunProgram(prog); err == nil {
				return v
			}
		}
		panic(vm.NewGoError(err))
	})
	set("gpuInit", func(call goja.FunctionCall) goja.Value {
		po := call.Argument(0).ToObject(vm)
		e.gpu.protos = map[string]*goja.Object{}
		for _, k := range po.Keys() {
			e.gpu.protos[k] = po.Get(k).ToObject(vm)
		}
		e.gpu.hooks = call.Argument(1).ToObject(vm)
		if e.gpu.canvases == nil {
			e.gpu.canvases = map[*html.Node]*gpuCanvas{}
		}
		e.gpuDeviceMethods()
		e.gpuResourceMethods()
		e.gpuEncoderMethods()
		e.gpuCanvasMethods()
		return goja.Undefined()
	})
	// gpuAdapter(resolve, reject) resolves with the names of the features
	// of the GPU, its limits, its vendor and architecture, and whether it
	// is one of software.
	set("gpuAdapter", func(call goja.FunctionCall) goja.Value {
		p := e.gpuPromise(call.Argument(0), call.Argument(1))
		go func() { // (it takes some time)
			gp, err := pageGPU()
			e.Post(func() {
				if err != nil {
					e.logf(slog.LevelWarn, "WebGPU: %v", err)
					p.resolve(goja.Undefined(), goja.Null())
					return
				}
				info := gp.GPU.GetInfo()
				token := func(s string) string {
					return strings.Trim(regexp.MustCompile(`[^a-z0-9]+`).ReplaceAllString(strings.ToLower(s), "-"), "-")
				}
				p.resolve(goja.Undefined(), vm.ToValue(gpuFeatures(gp.GPU.GetFeatures())), e.limitsObject(gp.GPU.GetLimits()),
					vm.ToValue(token(info.Vendor)), vm.ToValue(token(info.Architecture)), vm.ToValue(info.AdapterType == wgpu.AdapterTypeCPU))
			})
		}()
		return goja.Undefined()
	})
	// gpuDevice(resolve, reject, lost, descriptor) resolves with a new
	// device, its queue, and the names of its features and its limits.
	set("gpuDevice", func(call goja.FunctionCall) goja.Value {
		p := e.gpuPromise(call.Argument(0), call.Argument(1))
		e.newGPUDevice(p, call.Argument(2), e.gpuDesc(call.Argument(3)))
		return goja.Undefined()
	})
}

// newGPUDevice makes a device for the page.
func (e *Engine) newGPUDevice(p gpuPromise, lost goja.Value, ds gpuDesc) {
	gp, err := pageGPU()
	if err != nil {
		e.gpuReject(p, "OperationError", err.Error())
		return
	}
	desc := &wgpu.DeviceDescriptor{Label: "page"}
	for _, v := range ds.list("requiredFeatures") {
		name := v.String()
		if name == "core-features-and-limits" {
			continue
		}
		f, ok := gpuFeature(name)
		if !ok || !gp.GPU.HasFeature(f) {
			e.gpuReject(p, "TypeError", "the feature "+name+" is not supported")
			return
		}
		desc.RequiredFeatures = append(desc.RequiredFeatures, f)
	}
	has := gp.GPU.GetLimits()
	limits := defaultGPULimits(has)
	if want := ds.sub("requiredLimits"); want.o != nil {
		bad := ""
		hv := map[string]uint64{}
		gpuLimits(&has, func(name string, v reflect.Value) { hv[name] = v.Uint() })
		seen := map[string]bool{}
		gpuLimits(&limits, func(name string, v reflect.Value) {
			w := want.get(name)
			if w == nil {
				return
			}
			seen[name] = true
			n := uint64(max(w.ToFloat(), 0))
			if strings.HasPrefix(name, "min") {
				if n < hv[name] || n&(n-1) != 0 {
					bad = name
				}
				v.SetUint(min(n, v.Uint()))
				return
			}
			if n > hv[name] {
				bad = name
				return
			}
			v.SetUint(max(n, v.Uint()))
		})
		for _, k := range want.o.Keys() {
			if !seen[k] && want.get(k) != nil && !strings.HasSuffix(k, "Stage") {
				bad = k
			}
		}
		if bad != "" {
			e.gpuReject(p, "OperationError", "the limit "+bad+" is not supported")
			return
		}
	}
	desc.RequiredLimits = &limits
	d := &gpuDevice{e: e}
	d.onLost, _ = goja.AssertFunction(lost)
	desc.DeviceLostCallback = d.lostCallback(func(d *gpuDevice, message string) {
		d.e.logf(slog.LevelWarn, "WebGPU: the device was lost: %s", message)
		d.lose("unknown", message)
	})
	d.dev, err = gp.GPU.RequestDevice(desc)
	if err != nil {
		e.gpuReject(p, "OperationError", err.Error())
		return
	}
	d.queue = d.dev.GetQueue()
	e.mu.Lock()
	e.gpu.devices = append(e.gpu.devices, d)
	d.closed.Store(e.closed)
	e.mu.Unlock()
	d.obj = e.gpuObject("GPUDevice", d, ds)
	queue := e.gpuObject("GPUQueue", d, ds.sub("defaultQueue"))
	names := []string{}
	for _, f := range desc.RequiredFeatures {
		names = append(names, f.String())
	}
	p.resolve(goja.Undefined(), d.obj, queue, e.vm.ToValue(append(names, "core-features-and-limits")), e.limitsObject(d.dev.GetLimits()))
}

// defaultGPULimits returns the default limits of WebGPU, or those of the
// given ones of the GPU that are lower.
func defaultGPULimits(has wgpu.Limits) wgpu.Limits {
	l := wgpu.DefaultLimits() // (all undefined)
	std := wgpu.Limits{
		MaxTextureDimension1D: 8192, MaxTextureDimension2D: 8192, MaxTextureDimension3D: 2048, MaxTextureArrayLayers: 256,
		MaxBindGroups: 4, MaxBindingsPerBindGroup: 1000,
		MaxDynamicUniformBuffersPerPipelineLayout: 8, MaxDynamicStorageBuffersPerPipelineLayout: 4,
		MaxSampledTexturesPerShaderStage: 16, MaxSamplersPerShaderStage: 16, MaxStorageBuffersPerShaderStage: 8,
		MaxStorageTexturesPerShaderStage: 4, MaxUniformBuffersPerShaderStage: 12,
		MaxUniformBufferBindingSize: 65536, MaxStorageBufferBindingSize: 134217728,
		MinUniformBufferOffsetAlignment: 256, MinStorageBufferOffsetAlignment: 256,
		MaxVertexBuffers: 8, MaxBufferSize: 268435456, MaxVertexAttributes: 16, MaxVertexBufferArrayStride: 2048,
		MaxInterStageShaderVariables: 16, MaxColorAttachments: 8, MaxColorAttachmentBytesPerSample: 32,
		MaxComputeWorkgroupStorageSize: 16384, MaxComputeInvocationsPerWorkgroup: 256,
		MaxComputeWorkgroupSizeX: 256, MaxComputeWorkgroupSizeY: 256, MaxComputeWorkgroupSizeZ: 64,
		MaxComputeWorkgroupsPerDimension: 65535,
	}
	values := map[string]uint64{}
	gpuLimits(&std, func(name string, v reflect.Value) { values[name] = v.Uint() })
	hv := map[string]uint64{}
	gpuLimits(&has, func(name string, v reflect.Value) { hv[name] = v.Uint() })
	gpuLimits(&l, func(name string, v reflect.Value) {
		switch {
		case values[name] == 0:
		case strings.HasPrefix(name, "min"):
			v.SetUint(max(values[name], hv[name]))
		default:
			v.SetUint(min(values[name], hv[name]))
		}
	})
	return l
}

// gpuFeature returns the feature of the given standard name.
func gpuFeature(name string) (wgpu.FeatureName, bool) {
	return enumNamed[wgpu.FeatureName](name)
}

// gpuMethods returns a function that adds methods to the given class.
func (e *Engine) gpuMethods(class string) func(name string, f func(this goja.Value, a gpuArgs) goja.Value) {
	proto := e.gpu.protos[class]
	return func(name string, f func(this goja.Value, a gpuArgs) goja.Value) {
		e.method(proto, name, func(call goja.FunctionCall) goja.Value {
			if v := f(call.This, gpuArgs{e, call.Arguments}); v != nil {
				return v
			}
			return goja.Undefined()
		})
	}
}

// gpuGetters adds read-only properties to the given class.
func gpuGetters[T any](e *Engine, class string, props map[string]func(o T) any) {
	for name, f := range props {
		get := e.vm.ToValue(func(call goja.FunctionCall) goja.Value { return e.vm.ToValue(f(gpuRef[T](e, call.This))) })
		e.gpu.protos[class].DefineAccessorProperty(name, get, nil, goja.FLAG_TRUE, goja.FLAG_TRUE)
	}
}

// gpuDeviceMethods defines the methods of GPUDevice and GPUQueue, but for
// those that make resources.
func (e *Engine) gpuDeviceMethods() {
	on := e.gpuMethods("GPUDevice")
	on("destroy", func(this goja.Value, a gpuArgs) goja.Value {
		gpuRef[*gpuDevice](e, this).lose("destroyed", "the device was destroyed")
		return nil
	})
	on("pushErrorScope", func(this goja.Value, a gpuArgs) goja.Value {
		d := gpuRef[*gpuDevice](e, this)
		f := a.at(0).String()
		if f != "validation" && f != "out-of-memory" && f != "internal" {
			panic(e.vm.NewTypeError("invalid filter of errors: %s", f))
		}
		d.scopes = append(d.scopes, gpuErrorScope{filter: f})
		return nil
	})
	// (returns null if there is no scope, or an array: empty for no error)
	on("_popErrorScope", func(this goja.Value, a gpuArgs) goja.Value {
		d := gpuRef[*gpuDevice](e, this)
		if len(d.scopes) == 0 {
			return goja.Null()
		}
		s := d.scopes[len(d.scopes)-1]
		d.scopes = d.scopes[:len(d.scopes)-1]
		if !s.failed || d.lost {
			return e.vm.NewArray()
		}
		return e.vm.NewArray(s.filter, s.message)
	})

	on = e.gpuMethods("GPUQueue")
	on("submit", func(this goja.Value, a gpuArgs) goja.Value {
		d := gpuRef[*gpuDevice](e, this)
		var cbs []*gpuCommands
		for _, v := range e.gpuList(a.at(0)) {
			cbs = append(cbs, gpuRef[*gpuCommands](e, v))
		}
		d.submit(cbs)
		return nil
	})
	on("_onSubmittedWorkDone", func(this goja.Value, a gpuArgs) goja.Value {
		d := gpuRef[*gpuDevice](e, this)
		p := e.gpuPromise(a.at(0), a.at(1))
		if d.lost {
			p.resolve(goja.Undefined())
			return nil
		}
		done := d.wait()
		d.queue.OnSubmittedWorkDone(func(wgpu.QueueWorkDoneStatus) {
			done()
			e.Post(func() { p.resolve(goja.Undefined()) })
		})
		return nil
	})
	on("writeBuffer", func(this goja.Value, a gpuArgs) goja.Value {
		d := gpuRef[*gpuDevice](e, this)
		b := gpuRef[*gpuBuffer](e, a.at(0))
		data, unit := e.gpuData(a.at(2))
		from := a.u64(3, 0) * unit
		if from > uint64(len(data)) {
			e.throwDOM("OperationError", "the offset is after the end of the data")
		}
		n := uint64(len(data)) - from
		if !isNone(a.at(4)) {
			n = a.u64(4, 0) * unit
		}
		if n > uint64(len(data))-from || n%4 != 0 {
			e.throwDOM("OperationError", "the size is not a multiple of 4 bytes that the data has")
		}
		switch {
		case b.buf == nil || b.destroyed:
			d.raise("validation", "writeBuffer: the buffer is invalid or destroyed")
		case b.state != "unmapped":
			d.raise("validation", "writeBuffer: the buffer is mapped")
		case n == 0:
		default:
			d.check("writeBuffer", func() error {
				return d.queue.TryWriteBuffer(b.buf, a.u64(1, 0), data[from:from+n])
			})
		}
		return nil
	})
	on("writeTexture", func(this goja.Value, a gpuArgs) goja.Value {
		d := gpuRef[*gpuDevice](e, this)
		dst, tex := e.gpuTextureInfo(a.at(0))
		data, _ := e.gpuData(a.at(1))
		layout, bad := e.gpuBufferLayout(e.gpuDesc(a.at(2)))
		size := e.gpuExtent(a.at(3))
		switch {
		case bad != "":
			d.raise("validation", "writeTexture: "+bad)
		case !tex.usable():
			d.raise("validation", "writeTexture: the texture is invalid or destroyed")
		case size.Width == 0 || size.Height == 0 || size.DepthOrArrayLayers == 0:
		case len(data) == 0 || layout.Offset >= uint64(len(data)):
			d.raise("validation", "writeTexture: there is not enough data")
		default:
			d.check("writeTexture", func() error { return d.queue.TryWriteTexture(dst, data, &layout, &size) })
		}
		return nil
	})
	// _copyImage(image, x, y, flipY, destination, size) copies an image
	// (of canvasSource), or fails for one that scripts cannot read.
	on("_copyImage", func(this goja.Value, a gpuArgs) goja.Value {
		e.gpuCopyImage(gpuRef[*gpuDevice](e, this), a)
		return nil
	})
}

// submit runs the given commands.
func (d *gpuDevice) submit(cbs []*gpuCommands) {
	var bufs []*wgpu.CommandBuffer
	for i, c := range cbs {
		bad := ""
		switch {
		case c.buf == nil:
			bad = "a command buffer is invalid"
		case c.submitted:
			bad = "a command buffer was submitted before"
		case c.dev != d:
			bad = "a command buffer is of another device"
		default:
			bad = c.uses.invalid()
		}
		for _, o := range cbs[:i] {
			if o == c {
				bad = "a command buffer is there twice"
			}
		}
		if bad != "" {
			d.raise("validation", "submit: "+bad)
			return
		}
		bufs = append(bufs, c.buf)
	}
	for _, c := range cbs {
		c.submitted = true
		for t := range c.uses.textures {
			t.drawn = true
		}
		for g := range c.uses.groups {
			for _, t := range g.textures {
				t.drawn = true
			}
		}
	}
	if len(bufs) == 0 {
		return
	}
	d.check("submit", func() error {
		d.queue.Submit(bufs...)
		return nil
	})
	for _, c := range cbs {
		c.buf.Release()
		c.buf, c.uses = nil, gpuUses{}
	}
}

// overrideDecl matches the declarations of overrides in WGSL: the id, name,
// type and value.
var overrideDecl = regexp.MustCompile(`(?:@id\(\s*(\d+)[iu]?\s*\)\s*)?\boverride\s+([\pL_][\pL\pN_]*)\s*(?::\s*(\w+)\s*)?(?:=([^;]*))?;`)

// entryPoint matches the entry points of WGSL: the stage and name.
var entryPoint = regexp.MustCompile(`@(vertex|fragment|compute)\b[^{};]*?\bfn\s+([\pL_][\pL\pN_]*)`)

var wgslComments = regexp.MustCompile(`(?s)//[^\n]*|/\*.*?\*/`)

// gpuShader is a GPUShaderModule.
type gpuShader struct {
	mod  *wgpu.ShaderModule // nil if invalid
	code string
	err  string

	// variants has the modules with the constants of pipelines set.
	variants map[string]*wgpu.ShaderModule
}

// stage returns the module and the entry point of the given stage (vertex,
// fragment or compute) of a pipeline, which has them in the given
// descriptor.
func (d *gpuDevice) stage(ds gpuDesc, stage string) (*wgpu.ShaderModule, string, error) {
	sh := gpuRef[*gpuShader](d.e, ds.value("module"))
	if sh.mod == nil {
		return nil, "", errors.New("the shader module is invalid")
	}
	entry := ds.str("entryPoint")
	if entry == "" {
		for _, m := range entryPoint.FindAllStringSubmatch(wgslComments.ReplaceAllString(sh.code, " "), -1) {
			if m[1] != stage {
				continue
			}
			if entry != "" {
				return nil, "", errors.New("the module has more than one entry point for " + stage)
			}
			entry = m[2]
		}
		if entry == "" {
			return nil, "", errors.New("the module has no entry point for " + stage)
		}
	}
	constants := ds.sub("constants")
	if constants.o == nil || len(constants.o.Keys()) == 0 {
		return sh.mod, entry, nil
	}
	values := map[string]float64{}
	for _, k := range constants.o.Keys() {
		values[k] = constants.o.Get(k).ToFloat()
	}
	code, err := setOverrides(sh.code, values)
	if err != nil {
		return nil, "", err
	}
	if m := sh.variants[code]; m != nil {
		return m, entry, nil
	}
	m, err := d.dev.TryCreateShaderModule(&wgpu.ShaderModuleDescriptor{WGSLSource: &wgpu.ShaderSourceWGSL{Code: code}})
	if err != nil {
		return nil, "", err
	}
	if sh.variants == nil {
		sh.variants = map[string]*wgpu.ShaderModule{}
	}
	sh.variants[code] = m
	return m, entry, nil
}

// setOverrides returns the given WGSL with the given values for its
// overrides, by their name or id: the constants of a pipeline, which the
// wgpu package does not have.
func setOverrides(code string, values map[string]float64) (string, error) {
	// (comments are kept, as spaces, for the positions in errors)
	code = wgslComments.ReplaceAllStringFunc(code, func(s string) string {
		return strings.Map(func(r rune) rune {
			if r == '\n' {
				return r
			}
			return ' '
		}, s)
	})
	set := map[string]bool{}
	var bad error
	code = overrideDecl.ReplaceAllStringFunc(code, func(s string) string {
		m := overrideDecl.FindStringSubmatch(s)
		key := m[2]
		if m[1] != "" {
			key = m[1]
		}
		v, ok := values[key]
		if !ok {
			return s
		}
		set[key] = true
		typ, val := m[3], ""
		if typ == "" { // that of its value
			def := strings.TrimSpace(m[4])
			switch {
			case def == "true" || def == "false":
				typ = "bool"
			case strings.HasSuffix(def, "u"):
				typ = "u32"
			case strings.HasSuffix(def, "h"):
				typ = "f16"
			case strings.ContainsAny(def, ".ef"):
				typ = "f32"
			default:
				typ = "i32"
			}
		}
		switch typ {
		case "bool":
			val = strconv.FormatBool(v != 0)
		case "i32", "u32":
			if v != float64(int64(v)) {
				bad = fmt.Errorf("the constant %s is not an integer", key)
			}
			val = strconv.FormatInt(int64(v), 10)
			if typ == "u32" {
				val += "u"
			}
		default:
			val = strconv.FormatFloat(v, 'g', -1, 64)
			if !strings.ContainsAny(val, ".e") {
				val += ".0"
			}
		}
		id := ""
		if m[1] != "" {
			id = "@id(" + m[1] + ") "
		}
		return id + "override " + m[2] + ": " + typ + " = " + val + ";"
	})
	for k := range values {
		if !set[k] {
			return "", fmt.Errorf("the shader has no constant %s", k)
		}
	}
	return code, bad
}
