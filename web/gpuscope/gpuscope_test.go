// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

//go:build !js

package gpuscope

import (
	"testing"

	"cogentcore.org/core/gpu"
	"github.com/oliverbestmann/webgpu/wgpu"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestDo tests that the errors of a device are returned, of which the last
// one would otherwise end the app.
func TestDo(t *testing.T) {
	gp, err := gpu.TryNewGPU(nil)
	if err != nil {
		t.Skip(err)
	}
	dev, err := gp.GPU.RequestDevice(nil)
	require.NoError(t, err)
	defer dev.Release()

	assert.NoError(t, Do(dev, func() error { return nil }))
	err = Do(dev, func() error {
		dev.TryCreateBuffer(&wgpu.BufferDescriptor{Size: 1 << 60, Usage: wgpu.BufferUsageCopyDst})
		return nil
	})
	_ = err // (the wgpu package gets the validation errors of this one)
	enc, err := dev.TryCreateCommandEncoder(nil)
	require.NoError(t, err)
	pass := enc.BeginComputePass(nil)
	err = Do(dev, func() error {
		pass.DispatchWorkgroups(1, 1, 1) // (with no pipeline)
		pass.End()
		_, err := enc.TryFinish(nil)
		return err
	})
	assert.ErrorContains(t, err, "pipeline")
}
