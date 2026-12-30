// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

package script

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	neturl "net/url"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"cogentcore.org/core/htmlcore/htmlengine"
	"github.com/dop251/goja"
	"github.com/gorilla/websocket"
	"golang.org/x/net/publicsuffix"
)

// The WebSockets of scripts (as for chats and live scores). Each has a
// goroutine that connects it and then reads its messages, which are
// dispatched to the WebSocket object of the prelude in tasks, and one that
// writes the messages that the script sends, in order, so that the script
// never waits for the network.

const (
	// socketCloseTimeout is how long the server is waited for to close a
	// WebSocket that the script has closed.
	socketCloseTimeout = 5 * time.Second

	// socketWriteTimeout is how long the sending of a message can take.
	socketWriteTimeout = 5 * time.Minute

	// socketMessageLimit is the size of the largest message received.
	socketMessageLimit = 256 << 20

	// socketPending is how many messages can wait for the script to get
	// them, before more are read from the network.
	socketPending = 64
)

// BlockURL, if set, returns whether the connections of scripts to the given
// URL that are not made with the [Transport] (those of WebSockets) are
// blocked (as for the content blocker of the app).
var BlockURL func(u *neturl.URL) bool

// socketMessage is a message to write to a WebSocket.
type socketMessage struct {
	typ  int // of websocket: TextMessage, BinaryMessage or CloseMessage
	data []byte
}

// scriptSocket is a WebSocket of a script.
type scriptSocket struct {
	e  *Engine
	id int

	// ctx is canceled when the WebSocket is done.
	ctx    context.Context
	cancel context.CancelFunc

	// received has an item for each message that waits for the script.
	received chan struct{}

	mu   sync.Mutex
	conn *websocket.Conn

	// queue has the messages to write, and buffered is the size of the data
	// of those that have not been written. wake is signaled when one is added.
	queue    []socketMessage
	buffered int
	wake     chan struct{}

	// closing is whether the script has closed it, after which nothing
	// more is queued.
	closing bool
}

// newSocket connects the WebSocket of the given id (of its object in the
// prelude) to the given URL, offering the given subprotocols.
func (e *Engine) newSocket(id int, u *neturl.URL, protocols []string) {
	ctx, cancel := context.WithCancel(context.Background())
	s := &scriptSocket{e: e, id: id, ctx: ctx, cancel: cancel,
		received: make(chan struct{}, socketPending), wake: make(chan struct{}, 1)}
	e.mu.Lock()
	if e.closed {
		e.mu.Unlock()
		cancel()
		return
	}
	if e.sockets == nil {
		e.sockets = map[int]*scriptSocket{}
	}
	e.sockets[id] = s
	e.mu.Unlock()
	go s.run(u, protocols)
}

// socket returns the WebSocket of the given id, or nil if it is done.
func (e *Engine) socket(id int) *scriptSocket {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.sockets[id]
}

// closeSockets closes the WebSockets, as the page is closed.
func (e *Engine) closeSockets() {
	e.mu.Lock()
	ss := e.sockets
	e.sockets = nil
	e.mu.Unlock()
	for _, s := range ss {
		s.mu.Lock()
		conn := s.conn
		s.mu.Unlock()
		s.cancel()
		if conn == nil {
			continue
		}
		go func() { // (going away, if the server can be told at once)
			conn.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseGoingAway, ""), time.Now().Add(100*time.Millisecond))
			conn.Close()
		}()
	}
}

// post calls the given method of the object of the WebSocket in a task,
// after which done, if not nil, is called.
func (s *scriptSocket) post(method string, done func(), args ...any) {
	s.e.Post(func() {
		if done != nil {
			defer done()
		}
		vals := make([]any, 0, len(args)+2)
		vals = append(vals, s.id, method)
		for _, a := range args {
			if b, ok := a.([]byte); ok {
				a = s.e.vm.NewArrayBuffer(b)
			}
			vals = append(vals, a)
		}
		s.e.callPrelude("socketEvent", vals...)
	})
}

// run connects the WebSocket, and dispatches its messages to the script
// until it is closed.
func (s *scriptSocket) run(u *neturl.URL, protocols []string) {
	defer s.cancel()
	start := time.Now()
	conn, err := s.connect(u, protocols)
	if err != nil {
		if s.ctx.Err() == nil {
			s.e.logf(slog.LevelWarn, "WebSocket connection to %s failed: %v", logURL(u.String()), err)
		}
		s.finish(websocket.CloseAbnormalClosure, "", false, true)
		return
	}
	defer conn.Close()
	s.mu.Lock()
	s.conn = conn
	s.mu.Unlock()
	if s.ctx.Err() != nil { // closed as it connected
		s.finish(websocket.CloseAbnormalClosure, "", false, true)
		return
	}
	s.e.tracef("WebSocket %s connected in %v", logURL(u.String()), time.Since(start).Round(time.Millisecond))
	conn.SetReadLimit(socketMessageLimit)
	s.post("open", nil, conn.Subprotocol())
	go s.write(conn)
	for {
		typ, data, err := conn.ReadMessage()
		if err == nil && typ == websocket.TextMessage && !utf8.Valid(data) {
			conn.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseInvalidFramePayloadData, ""), time.Now().Add(time.Second))
			err = errors.New("a text message is not valid UTF-8")
		}
		if err != nil {
			var ce *websocket.CloseError
			if errors.As(err, &ce) && ce.Code != websocket.CloseAbnormalClosure {
				s.finish(ce.Code, ce.Text, true, false)
				return
			}
			if s.ctx.Err() == nil {
				s.e.logf(slog.LevelWarn, "WebSocket %s: %v", logURL(u.String()), err)
			}
			s.finish(websocket.CloseAbnormalClosure, "", false, true)
			return
		}
		select {
		case s.received <- struct{}{}:
		case <-s.ctx.Done():
			s.finish(websocket.CloseAbnormalClosure, "", false, true)
			return
		}
		var msg any = data
		if typ == websocket.TextMessage {
			msg = string(data)
		}
		s.post("message", func() { <-s.received }, msg)
	}
}

// connect opens the connection of the WebSocket.
func (s *scriptSocket) connect(u *neturl.URL, protocols []string) (*websocket.Conn, error) {
	page := s.e.opts.PageURL
	if BlockURL != nil && BlockURL(u) {
		return nil, errors.New("it is blocked")
	}
	if u.Scheme == "ws" && strings.HasPrefix(page, "https:") && !isLoopback(u.Hostname()) {
		return nil, errors.New("a page of https can not use a WebSocket that is not secure")
	}
	req := &http.Request{URL: u, Header: http.Header{}}
	htmlengine.SetRequestHeaders(req)
	req.Header.Del("Accept")
	req.Header.Set("Origin", origin(page))
	d := websocket.Dialer{Proxy: http.ProxyFromEnvironment, HandshakeTimeout: HeaderTimeout,
		Subprotocols: protocols, EnableCompression: true}
	if s.e.opts.Cookies != nil && sameSite(u, page) {
		d.Jar = s.e.opts.Cookies
	}
	conn, resp, err := d.DialContext(s.ctx, u.String(), req.Header)
	if err != nil {
		if resp != nil && errors.Is(err, websocket.ErrBadHandshake) {
			return nil, errors.New("the response is " + resp.Status)
		}
		return nil, err
	}
	if p := conn.Subprotocol(); p != "" && !slices.Contains(protocols, p) {
		conn.Close()
		return nil, errors.New("the server chose a subprotocol that was not offered: " + p)
	}
	return conn, nil
}

// isLoopback returns whether the given host is this computer.
func isLoopback(host string) bool {
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// sameSite returns whether the given URL is of the site of the given page:
// of its host, or of the same registered domain (as api.example.com for
// www.example.com). Browsers do not send the cookies of a site with the
// WebSockets of other sites by default.
func sameSite(u *neturl.URL, page string) bool {
	pu, err := neturl.Parse(page)
	if err != nil || pu.Host == "" {
		return false
	}
	a, b := strings.ToLower(u.Hostname()), strings.ToLower(pu.Hostname())
	if a == b {
		return true
	}
	if net.ParseIP(a) != nil || net.ParseIP(b) != nil {
		return false
	}
	da, erra := publicsuffix.EffectiveTLDPlusOne(a)
	db, errb := publicsuffix.EffectiveTLDPlusOne(b)
	return erra == nil && errb == nil && da == db
}

// finish tells the script that the WebSocket is closed, with an error event
// before if failed.
func (s *scriptSocket) finish(code int, reason string, clean, failed bool) {
	s.cancel()
	s.e.mu.Lock()
	delete(s.e.sockets, s.id)
	s.e.mu.Unlock()
	s.mu.Lock()
	s.closing = true
	s.queue = nil
	buffered := s.buffered
	s.mu.Unlock()
	s.post("closed", nil, code, reason, clean, failed, buffered)
}

// send queues the given message, unless the WebSocket is closed.
func (s *scriptSocket) send(msg socketMessage) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closing {
		return
	}
	s.queue = append(s.queue, msg)
	if msg.typ == websocket.CloseMessage {
		s.closing = true
	} else {
		s.buffered += len(msg.data)
	}
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// close closes the WebSocket for the script: after the messages that are
// queued, with the given close message, or at once if it is not connected.
func (s *scriptSocket) close(data []byte) {
	s.mu.Lock()
	connected := s.conn != nil
	s.mu.Unlock()
	if !connected {
		s.cancel()
		return
	}
	s.send(socketMessage{websocket.CloseMessage, data})
}

// write writes the queued messages, until the WebSocket is done.
func (s *scriptSocket) write(conn *websocket.Conn) {
	for {
		s.mu.Lock()
		if len(s.queue) == 0 {
			s.mu.Unlock()
			select {
			case <-s.wake:
				continue
			case <-s.ctx.Done():
				return
			}
		}
		msg := s.queue[0]
		s.queue[0] = socketMessage{}
		s.queue = s.queue[1:]
		s.mu.Unlock()
		if msg.typ == websocket.CloseMessage {
			if err := conn.WriteControl(msg.typ, msg.data, time.Now().Add(socketCloseTimeout)); err != nil && err != websocket.ErrCloseSent {
				conn.Close()
				return
			}
			select { // the server closes it, which the reader gets
			case <-time.After(socketCloseTimeout):
				conn.Close()
			case <-s.ctx.Done():
			}
			return
		}
		conn.SetWriteDeadline(time.Now().Add(socketWriteTimeout))
		if err := conn.WriteMessage(msg.typ, msg.data); err != nil {
			if err != websocket.ErrCloseSent { // (else the server is closing it)
				conn.Close() // the reader gets the error
			}
			return
		}
		s.mu.Lock()
		s.buffered -= len(msg.data)
		s.mu.Unlock()
	}
}

// socketURL returns the URL of a WebSocket for the given one of a script,
// or nil if it is not one of a WebSocket.
func (e *Engine) socketURL(s string) *neturl.URL {
	s, err := resolveURL(s, e.baseURL())
	if err != nil {
		return nil
	}
	u, err := neturl.Parse(s)
	if err != nil || strings.Contains(s, "#") {
		return nil
	}
	normalizeURL(u)
	switch u.Scheme {
	case "http":
		u.Scheme = "ws"
	case "https":
		u.Scheme = "wss"
	case "ws", "wss":
	default:
		return nil
	}
	if u.Host == "" {
		return nil
	}
	if u.Path == "" {
		u.Path = "/"
	}
	return u
}

// defineSockets defines the functions of WebSockets for the prelude, whose
// id is that of their objects in it:
//
//   - newSocket(id, url, protocols) connects a WebSocket, returning its
//     URL, or undefined if the given one is not one of a WebSocket.
//   - sendSocket(id, data) sends a string or an ArrayBuffer (or a view).
//   - socketBuffered(id) returns the size of the data not sent yet.
//   - closeSocket(id, code, reason) closes it, with a code of 0 for none.
//
// Its events are given to the socketEvent function of the prelude.
func (e *Engine) defineSockets(set func(name string, f func(call goja.FunctionCall) goja.Value)) {
	set("newSocket", func(call goja.FunctionCall) goja.Value {
		u := e.socketURL(call.Argument(1).String())
		if u == nil {
			return goja.Undefined()
		}
		var protocols []string
		if err := e.vm.ExportTo(call.Argument(2), &protocols); err != nil {
			return goja.Undefined()
		}
		e.newSocket(int(call.Argument(0).ToInteger()), u, protocols)
		return e.vm.ToValue(u.String())
	})
	set("sendSocket", func(call goja.FunctionCall) goja.Value {
		s := e.socket(int(call.Argument(0).ToInteger()))
		if s == nil {
			return goja.Undefined()
		}
		data := call.Argument(1)
		if str, ok := data.Export().(string); ok {
			s.send(socketMessage{websocket.TextMessage, []byte(strings.ToValidUTF8(str, "\uFFFD"))})
		} else { // (copied, as the script can change it)
			s.send(socketMessage{websocket.BinaryMessage, append([]byte{}, bytesOf(data)...)})
		}
		return goja.Undefined()
	})
	set("socketBuffered", func(call goja.FunctionCall) goja.Value {
		s := e.socket(int(call.Argument(0).ToInteger()))
		if s == nil {
			return e.vm.ToValue(0)
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		return e.vm.ToValue(s.buffered)
	})
	set("closeSocket", func(call goja.FunctionCall) goja.Value {
		if s := e.socket(int(call.Argument(0).ToInteger())); s != nil {
			var data []byte
			if code := int(call.Argument(1).ToInteger()); code != 0 {
				data = websocket.FormatCloseMessage(code, call.Argument(2).String())
			}
			s.close(data)
		}
		return goja.Undefined()
	})
}
