// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package script

import (
	"bytes"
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

// The requests of scripts. A response is gotten whole if it comes at once,
// as most do, and is otherwise live: the script has the response once its
// headers are there, and gets its body as it comes (as the answers of
// chats, and feeds that do not end), with the readFetch and cancelFetch
// functions of the prelude. The body of a request can also be sent as the
// script writes it, with writeFetch.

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
// within the [HeaderTimeout] after the last of the body was sent. The body has to be closed, which can be done
// while it is being read, which it stops.
func DoLive(client *http.Client, req *http.Request) (*http.Response, error) {
	ctx, cancel := context.WithCancelCause(req.Context())
	timer := &headerTimer{timer: time.AfterFunc(HeaderTimeout, func() { cancel(errHeaderTimeout) })}
	req = req.WithContext(ctx)
	if req.Body != nil && req.Body != http.NoBody {
		req.Body = &sentBody{ReadCloser: req.Body, timer: timer}
	}
	resp, err := client.Do(req)
	timer.stop()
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

// headerTimer is the timer of the [HeaderTimeout] of a request.
type headerTimer struct {
	mu    sync.Mutex
	timer *time.Timer
	done  bool // whether the headers are there
}

// stop stops the timer for good.
func (ht *headerTimer) stop() {
	ht.mu.Lock()
	defer ht.mu.Unlock()
	ht.done = true
	ht.timer.Stop()
}

// sending pauses the timer while the next part of the body of the request
// is gotten, and restarts it after that.
func (ht *headerTimer) sending(getting bool) {
	ht.mu.Lock()
	defer ht.mu.Unlock()
	switch {
	case ht.done:
	case getting:
		ht.timer.Stop()
	default:
		ht.timer.Reset(HeaderTimeout)
	}
}

// sentBody is the body of a request, whose sending can take longer than
// the timeout of its response (as an upload).
type sentBody struct {
	io.ReadCloser
	timer *headerTimer
}

func (sb *sentBody) Read(b []byte) (int, error) {
	sb.timer.sending(true)
	defer sb.timer.sending(false)
	return sb.ReadCloser.Read(b)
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

// scriptFetch is a request that is not done.
type scriptFetch struct {
	ctx    context.Context
	cancel context.CancelFunc
	body   *fetchBody // of a live response

	// upload is what the script writes the body of the request to, if it
	// does (see [Engine.writeFetch]).
	upload *io.PipeWriter
}

// stop cancels the request.
func (sf *scriptFetch) stop() {
	sf.cancel()
	if sf.upload != nil {
		sf.upload.CloseWithError(errFetchCanceled)
	}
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
// of the request. Its body, if not nil, is written with [Engine.writeFetch]
// if upload. The response can be live only if live.
func (e *Engine) startFetch(id int, u, method string, headers []string, body []byte, upload, credentials, live bool) {
	ctx, cancel := context.WithCancel(context.Background())
	sf := &scriptFetch{ctx: ctx, cancel: cancel}
	var r io.Reader
	if upload {
		r, sf.upload = io.Pipe()
	} else if body != nil {
		r = bytes.NewReader(body)
	}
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
	go e.runFetch(id, sf, u, method, headers, r, credentials, live)
}

// runFetch makes the request of [Engine.startFetch].
func (e *Engine) runFetch(id int, sf *scriptFetch, u, method string, headers []string, body io.Reader, credentials, live bool) {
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
		sf.stop()
		if !canceled {
			e.logf(slog.LevelWarn, "%s %s: %v", m, logURL(u), err)
		}
		e.callBack(id, 0, "", nil, nil, "", err.Error(), false)
	}
	resp, err := e.request(sf.ctx, u, method, headers, body, credentials, live)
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
		sf.stop()
	}
	if e.tracing() {
		typ, size := "", fmt.Sprintf("%d bytes", len(data))
		if ct := resp.Header.Get("Content-Type"); ct != "" {
			typ = ", " + ct
		}
		if live {
			size = "live"
		}
		sent := "live"
		if sf.upload == nil {
			n := 0
			if br, ok := body.(*bytes.Reader); ok {
				n = int(br.Size())
			}
			sent = fmt.Sprintf("%d bytes", n)
		}
		e.tracef("%s %s (%s): %d, %s%s, %v", m, logURL(u), sent, resp.StatusCode, size,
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
			sf.stop()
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

// writeFetch writes the given data to the body of the request of the given
// id, or ends it if the data is nil, for the callback of the given id, which
// it calls with whether more can be written, once the data has been sent.
func (e *Engine) writeFetch(id, cb int, data []byte) {
	e.mu.Lock()
	sf := e.fetches[id]
	e.mu.Unlock()
	if sf == nil || sf.upload == nil {
		e.callBack(cb, false)
		return
	}
	go func() {
		if data == nil {
			sf.upload.Close()
			e.callBack(cb, false)
			return
		}
		_, err := sf.upload.Write(data)
		e.callBack(cb, err == nil)
	}()
}

// defineFetch defines the functions of requests for the prelude:
//
//   - fetch(callback, url, method, headers, body, credentials, live, upload) gets
//     the URL with the given method, headers (an array of names and values)
//     and body (a string, an ArrayBuffer or undefined), and calls the
//     callback with the status, status text, headers, body (an ArrayBuffer),
//     final URL, error, and whether the response is live, which it can only
//     be if live is true: then the body is gotten with readFetch. If upload
//     is true, the body of the request is written with writeFetch.
//   - readFetch(id, callback, whole) gets more of the body of the request
//     (whose id is that of its callback): see [Engine.readFetch].
//   - writeFetch(id, callback, data) writes the data (an ArrayBuffer) to
//     the body of the request, or ends it if it is undefined: see
//     [Engine.writeFetch].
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
		if b := call.Argument(4); !goja.IsUndefined(b) && !goja.IsNull(b) {
			body = append([]byte{}, bytesOf(b)...) // (not nil, and which the script can not change)
		}
		if err != nil {
			e.callBack(id, 0, "", nil, nil, "", err.Error(), false)
			return goja.Undefined()
		}
		e.startFetch(id, u, method, headers, body, call.Argument(7).ToBoolean(), call.Argument(5).ToBoolean(), call.Argument(6).ToBoolean())
		return goja.Undefined()
	})
	set("readFetch", func(call goja.FunctionCall) goja.Value {
		e.readFetch(int(call.Argument(0).ToInteger()), int(call.Argument(1).ToInteger()), call.Argument(2).ToBoolean())
		return goja.Undefined()
	})
	set("writeFetch", func(call goja.FunctionCall) goja.Value {
		var data []byte
		if b := call.Argument(2); !goja.IsUndefined(b) {
			data = append([]byte{}, bytesOf(b)...)
		}
		e.writeFetch(int(call.Argument(0).ToInteger()), int(call.Argument(1).ToInteger()), data)
		return goja.Undefined()
	})
	set("cancelFetch", func(call goja.FunctionCall) goja.Value {
		if sf := e.takeFetch(int(call.Argument(0).ToInteger())); sf != nil {
			sf.stop()
		}
		return goja.Undefined()
	})
}
