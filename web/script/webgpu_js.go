// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

//go:build js

package script

import (
	"github.com/dop251/goja"
	"golang.org/x/net/html"
)

// gpuState is empty, as pages have no WebGPU on the web.
type gpuState struct{}

func (e *Engine) defineGPU(set func(name string, f func(call goja.FunctionCall) goja.Value)) {}

func (e *Engine) closeGPU() {}

func (e *Engine) presentGPUCanvases() {}

func (e *Engine) gpuResized(n *html.Node) {}
