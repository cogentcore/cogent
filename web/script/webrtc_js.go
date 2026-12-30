// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package script

import "github.com/dop251/goja"

// There are no RTCPeerConnections for pages on the web.

type rtcState struct{}

func (e *Engine) closeRTC() {}

func (e *Engine) defineRTC(set func(name string, f func(call goja.FunctionCall) goja.Value)) {}
