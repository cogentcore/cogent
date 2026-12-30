// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package script

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/dop251/goja"
)

// The requests of scripts. The response of an XMLHttpRequest is gotten
// whole. That of fetch is too if it comes at once, as most do, and is
// otherwise live: the script has the response once its headers are there,
// and gets its body as it comes (as the answers of chats, and feeds that
// do not end), with the readFetch and cancelFetch functions of the prelude.

const (
	// HeaderTimeout is how long the headers of a response are waited for.
	HeaderTimeout = 30 * time.Second

	// fetchGrace is how long the rest of a response is waited for after its
	// headers, before it is live, and fetchErrorGrace that of one with an
	// error status, whose body says why, for the console.
	fetchGrace      = 30 * time.Millisecond
	fetchErrorGrace = time.Second

	// fetchBuffer is how much of the body of a live response is gotten
	// before the script reads it.
	fetchBuffer = 1 << 20

	// fetchIdle is how long the next part of the body of a response is
	// waited for (see [Engine.fetchIdle]).
	fetchIdle = 5 * time.Minute
)

var (
	errHeaderTimeout = errors.New("timeout waiting for the response")
	errFetchIdle     = errors.New("timeout waiting for the rest of the response")
	errFetchCanceled = errors.New("the request was canceled")
)

// DoLive makes the given request with the given client, which has no
// Timeout, as that is of the whole response: only its headers have to come
// within the [HeaderTimeout]. The body has to be closed, which can be done
// while it is being read, which it stops.
func DoLive(client *http.Client, req *http.Request) (*http.Response, error) {
	ctx, cancel := context.WithCancelCause(req.Context())
	timer := time.AfterFunc(HeaderTimeout, func() { cancel(errHeaderTimeout) })
	resp, err := client.Do(req.WithContext(ctx))
	timer.Stop()
	if err != nil {
		if context.Cause(ctx) == errHeaderTimeout {
			err = errHeaderTimeout
		}
		cancel(nil)
		return nil, err
	}
	resp.Body = &liveBody{ReadCloser: resp.Body, cancel: func() { cancel(nil) }}
	return resp, nil
}

// liveBody is the body of a response of [DoLive]. Closing it cancels the
// request first, as the Close of the body waits for a Read of it.
type liveBody struct {
	io.ReadCloser
	cancel func()
}

func (lb *liveBody) Close() error {
	lb.cancel()
	return lb.ReadCloser.Close()
}

// fetchBody is the body of a response of fetch, which it reads as it comes
// (see [fetchBody.pump]), for the script to take.
type fetchBody struct {
	body io.ReadCloser

	// idle is how long the next part of the body is waited for.
	idle time.Duration

	// finished is closed when the body has been read, or stopped.
	finished chan struct{}

	mu   sync.Mutex
	cond *sync.Cond // for changes of the fields below

	// buf is what has been read and not taken.
	buf []byte

	// whole is whether all of the body is to be taken at once.
	whole bool

	// done is whether all of the body has been read, or has failed with err.
	done bool
	err  error
}

// newFetchBody returns a new fetchBody that reads the given body, waiting
// for each part of it for the given time.
func newFetchBody(body io.ReadCloser, idle time.Duration) *fetchBody {
	fb := &fetchBody{body: body, idle: idle, finished: make(chan struct{})}
	fb.cond = sync.NewCond(&fb.mu)
	go fb.pump()
	return fb
}

// pump reads the body until its end, waiting while there is a
// [fetchBuffer] of it that has not been taken.
func (fb *fetchBody) pump() {
	defer close(fb.finished)
	defer fb.body.Close()
	idle := time.AfterFunc(fb.idle, func() { fb.stop(errFetchIdle) })
	defer idle.Stop()
	b := make([]byte, 32<<10)
	for {
		idle.Reset(fb.idle)
		n, err := fb.body.Read(b)
		idle.Stop()
		fb.mu.Lock()
		if !fb.done {
			fb.buf = append(fb.buf, b[:n]...)
			if err != nil {
				fb.done = true
				if err != io.EOF {
					fb.err = err
				}
			}
			fb.cond.Broadcast()
		}
		for !fb.done && !fb.whole && len(fb.buf) >= fetchBuffer {
			fb.cond.Wait()
		}
		done := fb.done
		fb.mu.Unlock()
		if done {
			return
		}
	}
}

// stop stops the reading of the body, which fails with the given error, if
// it is not done.
func (fb *fetchBody) stop(err error) {
	fb.mu.Lock()
	defer fb.mu.Unlock()
	if fb.done {
		return
	}
	fb.done, fb.err, fb.buf = true, err, nil
	fb.cond.Broadcast()
	go fb.body.Close() // (which can wait)
}

// take waits for more of the body, or for all of the rest of it if whole,
// and returns it, with whether it is the end of it.
func (fb *fetchBody) take(whole bool) (data []byte, done bool, err error) {
	fb.mu.Lock()
	defer fb.mu.Unlock()
	if whole {
		fb.whole = true
		fb.cond.Broadcast()
	}
	for !fb.done && (whole || len(fb.buf) == 0) {
		fb.cond.Wait()
	}
	if fb.err != nil && (whole || len(fb.buf) == 0) {
		return nil, true, fb.err
	}
	data, fb.buf = fb.buf, nil
	fb.cond.Broadcast()
	return data, fb.done && fb.err == nil, nil
}

// scriptFetch is a request of fetch that is not done.
type scriptFetch struct {
	ctx    context.Context
	cancel context.CancelFunc
	body   *fetchBody // of a live response
}

// stop cancels the request.
func (sf *scriptFetch) stop() {
	sf.cancel()
	if sf.body != nil {
		sf.body.stop(errFetchCanceled)
	}
}

// takeFetch removes the request of the given id from those that are not
// done, and returns it, or nil if there is none.
func (e *Engine) takeFetch(id int) *scriptFetch {
	e.mu.Lock()
	defer e.mu.Unlock()
	sf := e.fetches[id]
	delete(e.fetches, id)
	return sf
}

// closeFetches cancels the requests that are not done.
func (e *Engine) closeFetches() {
	e.mu.Lock()
	fs := e.fetches
	e.fetches = nil
	e.mu.Unlock()
	for _, sf := range fs {
		sf.stop()
	}
}

// startFetch gets the given URL in another goroutine, for the callback of
// the given id (see the fetch function of the prelude), which is also that
// of the request. The response can be live only if live.
func (e *Engine) startFetch(id int, u, method string, headers []string, body []byte, hasBody, credentials, live bool) {
	ctx, cancel := context.WithCancel(context.Background())
	sf := &scriptFetch{ctx: ctx, cancel: cancel}
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		cancel()
		return
	}
	if e.fetches == nil {
		e.fetches = map[int]*scriptFetch{}
	}
	e.fetches[id] = sf
	e.mu.Unlock()
	go e.runFetch(id, sf, u, method, headers, body, hasBody, credentials, live)
}

// runFetch makes the request of [Engine.startFetch].
func (e *Engine) runFetch(id int, sf *scriptFetch, u, method string, headers []string, body []byte, hasBody, credentials, live bool) {
	start := time.Now()
	m := method
	if m == "" {
		m = "GET"
	}
	// failed requests are in the console, as in browsers (as those that a
	// captcha makes, which says only that something went wrong)
	fail := func(err error) {
		e.takeFetch(id)
		canceled := sf.ctx.Err() != nil // (by the script)
		sf.cancel()
		if !canceled {
			e.logf(slog.LevelWarn, "%s %s: %v", m, logURL(u), err)
		}
		e.callBack(id, 0, "", nil, nil, "", err.Error(), false)
	}
	resp, err := e.request(sf.ctx, u, method, headers, body, hasBody, credentials, live)
	if err != nil {
		fail(err)
		return
	}

	// all of the body, or the start of a live one
	var data []byte
	fb := newFetchBody(resp.Body, e.fetchIdle)
	e.mu.Lock()
	sf.body = fb
	e.mu.Unlock()
	if sf.ctx.Err() != nil {
		fb.stop(errFetchCanceled) // (canceled before it had the body)
	}
	if live {
		grace := fetchGrace
		if resp.StatusCode >= 400 {
			grace = fetchErrorGrace
		}
		select {
		case <-fb.finished:
			live = false
		case <-time.After(grace):
		}
	}
	if !live {
		data, _, err = fb.take(true)
	}
	if resp.StatusCode >= 400 {
		e.logf(slog.LevelWarn, "%s %s: %s%s", m, logURL(u), resp.Status, errorBody(resp, data))
	}
	if err != nil {
		fail(err)
		return
	}
	if !live {
		e.takeFetch(id)
		sf.cancel()
	}
	if e.tracing() {
		typ, size := "", fmt.Sprintf("%d bytes", len(data))
		if ct := resp.Header.Get("Content-Type"); ct != "" {
			typ = ", " + ct
		}
		if live {
			size = "live"
		}
		e.tracef("%s %s (%d bytes): %d, %s%s, %v", m, logURL(u), len(body), resp.StatusCode, size,
			typ, time.Since(start).Round(time.Millisecond))
	}
	var hs []any
	for k, vs := range resp.Header {
		hs = append(hs, strings.ToLower(k), strings.Join(vs, ", "))
	}
	final := u
	if resp.Request != nil && resp.Request.URL != nil {
		final = resp.Request.URL.String()
	}
	text := http.StatusText(resp.StatusCode)
	e.Post(func() {
		vm := e.vm
		_, err := e.callback(goja.Undefined(), vm.ToValue(id), vm.ToValue(resp.StatusCode), vm.ToValue(text),
			vm.NewArray(hs...), vm.ToValue(vm.NewArrayBuffer(data)), vm.ToValue(final), goja.Null(), vm.ToValue(live))
		e.reportError(err)
	})
}

// readFetch gets more of the body of the live response of the request of the
// given id, or all of the rest of it if whole, for the callback of the
// given id, which it calls with the data, whether it is done, and the error.
func (e *Engine) readFetch(id, cb int, whole bool) {
	e.mu.Lock()
	sf := e.fetches[id]
	e.mu.Unlock()
	if sf == nil || sf.body == nil {
		e.callBack(cb, nil, true, errFetchCanceled.Error())
		return
	}
	go func() {
		data, done, err := sf.body.take(whole)
		if done {
			e.takeFetch(id)
			sf.cancel()
		}
		if err != nil {
			e.callBack(cb, nil, true, err.Error())
			return
		}
		e.Post(func() {
			vm := e.vm
			_, err := e.callback(goja.Undefined(), vm.ToValue(cb), vm.ToValue(vm.NewArrayBuffer(data)), vm.ToValue(done), goja.Null())
			e.reportError(err)
		})
	}()
}

// defineFetch defines the functions of requests for the prelude:
//
//   - fetch(callback, url, method, headers, body, credentials, live) gets
//     the URL with the given method, headers (an array of names and values)
//     and body (a string, an ArrayBuffer or undefined), and calls the
//     callback with the status, status text, headers, body (an ArrayBuffer),
//     final URL, error, and whether the response is live, which it can only
//     be if live is true: then the body is gotten with readFetch.
//   - readFetch(id, callback, whole) gets more of the body of the request
//     (whose id is that of its callback): see [Engine.readFetch].
//   - cancelFetch(id) cancels the request.
func (e *Engine) defineFetch(set func(name string, f func(call goja.FunctionCall) goja.Value)) {
	set("fetch", func(call goja.FunctionCall) goja.Value {
		id := int(call.Argument(0).ToInteger())
		u, err := resolveURL(call.Argument(1).String(), e.baseURL())
		method := strings.ToUpper(call.Argument(2).String())
		var headers []string
		if h, ok := call.Argument(3).Export().([]any); ok {
			for _, v := range h {
				headers = append(headers, fmt.Sprint(v))
			}
		}
		var body []byte
		hasBody := false
		if b := call.Argument(4); !goja.IsUndefined(b) && !goja.IsNull(b) {
			hasBody = true
			body = bytesOf(b)
		}
		if err != nil {
			e.callBack(id, 0, "", nil, nil, "", err.Error(), false)
			return goja.Undefined()
		}
		e.startFetch(id, u, method, headers, body, hasBody, call.Argument(5).ToBoolean(), call.Argument(6).ToBoolean())
		return goja.Undefined()
	})
	set("readFetch", func(call goja.FunctionCall) goja.Value {
		e.readFetch(int(call.Argument(0).ToInteger()), int(call.Argument(1).ToInteger()), call.Argument(2).ToBoolean())
		return goja.Undefined()
	})
	set("cancelFetch", func(call goja.FunctionCall) goja.Value {
		if sf := e.takeFetch(int(call.Argument(0).ToInteger())); sf != nil {
			sf.stop()
		}
		return goja.Undefined()
	})
}
