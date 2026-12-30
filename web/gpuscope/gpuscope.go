// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

//go:build !js

// Package gpuscope gets the errors of the calls of a WebGPU device, those
// of running out of memory too, which otherwise end the app: wgpu-native
// panics for an error that no error scope gets, and the wgpu package only
// has scopes for the validation errors of some of its functions.
package gpuscope

/*
#include <stddef.h>
#include <stdint.h>
#include <string.h>

// (the declarations of webgpu.h that are used, which is in the module of
// the wgpu package, whose library this is linked with)
typedef struct { const char* data; size_t length; } gpuscopeString;
typedef struct { uint64_t id; } gpuscopeFuture;
typedef struct {
	void* nextInChain;
	uint32_t mode;
	void (*callback)(uint32_t status, uint32_t type, gpuscopeString message, void* userdata1, void* userdata2);
	void* userdata1;
	void* userdata2;
} gpuscopeCallbackInfo;

extern void wgpuDevicePushErrorScope(void* device, uint32_t filter);
extern gpuscopeFuture wgpuDevicePopErrorScope(void* device, gpuscopeCallbackInfo info);

typedef struct { uint32_t type; size_t length; char message[4096]; } gpuscopeError;

static void gpuscopeGot(uint32_t status, uint32_t type, gpuscopeString message, void* userdata1, void* userdata2) {
	gpuscopeError* err = (gpuscopeError*)userdata1;
	err->type = type;
	err->length = 0;
	if (message.data == NULL) return;
	size_t n = message.length == SIZE_MAX ? strlen(message.data) : message.length;
	if (n > sizeof(err->message)) n = sizeof(err->message);
	memcpy(err->message, message.data, n);
	err->length = n;
}

static void gpuscopePush(void* device, uint32_t filter) { wgpuDevicePushErrorScope(device, filter); }

static void gpuscopePop(void* device, gpuscopeError* err) {
	gpuscopeCallbackInfo info = {NULL, 3, gpuscopeGot, err, NULL};
	err->type = 1;
	wgpuDevicePopErrorScope(device, info);
}
*/
import "C"

import (
	"runtime"
	"strings"
	"unsafe"

	"github.com/oliverbestmann/webgpu/wgpu"
)

// Error is an error of a device.
type Error struct {
	Message string

	// OutOfMemory is whether it is that the device ran out of memory, and
	// not that what was asked of it is not valid.
	OutOfMemory bool
}

func (e *Error) Error() string { return e.Message }

// the filters of the error scopes, and the types of errors
const (
	filterValidation  = 1
	filterOutOfMemory = 2

	typeNoError     = 1
	typeOutOfMemory = 3
)

// Do calls the given function, returning the first error of the calls of
// the given device in it, or else the one that it returns. The scopes of
// errors are those of the device, so only one goroutine can use Do for a
// device at a time.
func Do(dev *wgpu.Device, f func() error) (err error) {
	// (the first field of a device is its reference)
	ref := *(*unsafe.Pointer)(unsafe.Pointer(dev))
	// (the scopes of later versions of WebGPU are those of a thread)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	C.gpuscopePush(ref, filterOutOfMemory)
	C.gpuscopePush(ref, filterValidation)
	defer func() {
		var first *Error
		for range 2 {
			var ce C.gpuscopeError
			C.gpuscopePop(ref, &ce)
			if ce._type != typeNoError && first == nil {
				first = &Error{Message: strings.TrimSpace(C.GoStringN(&ce.message[0], C.int(ce.length))), OutOfMemory: ce._type == typeOutOfMemory}
			}
		}
		if first != nil {
			err = first
		}
		runtime.KeepAlive(dev)
	}()
	return f()
}
