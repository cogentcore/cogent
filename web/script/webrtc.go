// Copyright (c) 2026, Cogent Core. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in the LICENSE file.

//go:build !js

package script

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"maps"
	"net"
	"net/http"
	neturl "net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/dop251/goja"
	"github.com/google/uuid"
	"github.com/pion/ice/v4"
	"github.com/pion/logging"
	"github.com/pion/webrtc/v4"
	"github.com/pion/webrtc/v4/pkg/rtcerr"
)

// The RTCPeerConnections of scripts, which have data channels only (as for
// sending files and games between browsers), without audio and video: the
// media of an offer is rejected. The classes are in webrtc.js, which is
// loaded when a page first uses them.
//
// A page must not learn the addresses of this computer in its local network
// from its candidates (which trackers have used), so that, as in browsers:
//
//   - The address of a host candidate is a random name in .local, which
//     others in the local network resolve with multicast DNS, and which
//     the other connections of the app get from [localNames].
//   - The related address of other candidates is empty.
//   - Only the interface of the default route is used, so that the
//     addresses of others (as of a VPN) do not show.

//go:embed webrtc.js
var webrtcSource string

const (
	// maxPeers is how many connections a page can have.
	maxPeers = 256

	// rtcMessageSize is the size of the largest message of a data channel
	// that is received.
	rtcMessageSize = 256 << 10
)

// localNames has the names in .local of the connections of the app, with
// the address of this computer that each is for.
var localNames sync.Map

// rtcPeer is an RTCPeerConnection of a script. Its operations are done in
// order in a goroutine, so that the script never waits for them.
type rtcPeer struct {
	e  *Engine
	id int

	// make makes its pc, as at first and for a rollback.
	make func() (*webrtc.PeerConnection, error)

	// name is the name in .local of its host candidates.
	name string

	// ctx is canceled when it is closed.
	ctx    context.Context
	cancel context.CancelFunc

	// lastLocal is the last description that was created: as it is, and
	// as the script got it.
	lastLocal [2]string

	mu       sync.Mutex
	pc       *webrtc.PeerConnection
	ops      []func()
	wake     chan struct{}
	channels map[int]*rtcChannel
	remotes  int // the number of channels that the other side made

	// held has the events that wait for an operation, if holding.
	holding bool
	held    []func()
}

// rtcChannel is an RTCDataChannel of a script.
type rtcChannel struct {
	p  *rtcPeer
	id int // of its object: negative if the other side made it

	// what it is made with, if this side does
	label     string
	init      webrtc.DataChannelInit
	threshold uint64

	dc *webrtc.DataChannel // (with the lock of p)

	// received has an item for each message that waits for the script.
	received chan struct{}
}

// rtcConfig is what is used of an RTCConfiguration.
type rtcConfig struct {
	Servers []struct {
		URLs                 []string
		Username, Credential string
	}
	Relay bool // whether the iceTransportPolicy is relay
	Pool  uint8
}

// routeIPs returns the addresses of this computer on the interface of the
// default route, or the loopback one if there is none.
func routeIPs() (ips []net.IP, loopback bool) {
	// (connecting a UDP socket sends nothing)
	for _, to := range [][2]string{{"udp4", "8.8.8.8:53"}, {"udp6", "[2001:4860:4860::8888]:53"}} {
		conn, err := net.Dial(to[0], to[1])
		if err != nil {
			continue
		}
		if a, ok := conn.LocalAddr().(*net.UDPAddr); ok && !a.IP.IsLoopback() {
			ips = append(ips, a.IP)
		}
		conn.Close()
	}
	if len(ips) == 0 {
		return []net.IP{net.IPv4(127, 0, 0, 1)}, true
	}
	return ips, false
}

// usesProxy returns whether the page is gotten through a proxy, which its
// connections would go around, showing the address of this computer.
func usesProxy(page string) bool {
	u, err := neturl.Parse(page)
	if err != nil {
		return false
	}
	p, err := http.ProxyFromEnvironment(&http.Request{URL: u})
	return p != nil || err != nil
}

// newPeer makes the RTCPeerConnection of the given id (of its object).
func (e *Engine) newPeer(id int, conf *rtcConfig) error {
	e.mu.Lock()
	n, closed := len(e.rtc.peers), e.closed
	e.mu.Unlock()
	if closed {
		return errClosed
	}
	if n >= maxPeers {
		return &rtcerr.UnknownError{Err: errors.New("Cannot create so many PeerConnections")}
	}
	ips, loopback := routeIPs()
	name := uuid.NewString() + ".local"
	var se webrtc.SettingEngine
	se.LoggerFactory = &logging.DefaultLoggerFactory{Writer: io.Discard, DefaultLogLevel: logging.LogLevelDisabled}
	se.SetICEMulticastDNSMode(ice.MulticastDNSModeQueryAndGather)
	se.SetMulticastDNSHostName(name)
	se.SetSCTPMaxMessageSize(rtcMessageSize)
	se.SetIncludeLoopbackCandidate(loopback)
	proxy := usesProxy(e.opts.PageURL)
	se.SetIPFilter(func(ip net.IP) bool {
		if proxy {
			return false
		}
		for _, i := range ips {
			if i.Equal(ip) {
				return true
			}
		}
		return false
	})
	wc := webrtc.Configuration{ICECandidatePoolSize: conf.Pool}
	if conf.Relay {
		wc.ICETransportPolicy = webrtc.ICETransportPolicyRelay
	}
	if proxy {
		e.logf(slog.LevelWarn, "RTCPeerConnection: there are no connections, as a proxy is used")
	}
	for _, s := range conf.Servers {
		is := webrtc.ICEServer{Username: s.Username, Credential: s.Credential}
		for _, u := range s.URLs {
			su, err := ice.ParseURL(u)
			if err != nil {
				return &rtcerr.SyntaxError{Err: err}
			}
			if proxy || (BlockURL != nil && BlockURL(&neturl.URL{Scheme: su.Scheme.String(), Host: su.Host})) {
				continue
			}
			is.URLs = append(is.URLs, u)
		}
		if len(is.URLs) > 0 {
			wc.ICEServers = append(wc.ICEServers, is)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	p := &rtcPeer{e: e, id: id, name: name, ctx: ctx, cancel: cancel, wake: make(chan struct{}, 1), channels: map[int]*rtcChannel{}}
	p.make = func() (*webrtc.PeerConnection, error) {
		return webrtc.NewAPI(webrtc.WithSettingEngine(se)).NewPeerConnection(wc)
	}
	var err error
	if p.pc, err = p.make(); err != nil {
		cancel()
		return err
	}
	localNames.Store(name, ips[0].String())
	p.listen(p.pc)
	e.mu.Lock()
	if e.rtc.peers == nil {
		e.rtc.peers = map[int]*rtcPeer{}
	}
	e.rtc.peers[id] = p
	closed = e.closed
	e.mu.Unlock()
	if closed { // meanwhile
		p.close()
		return errClosed
	}
	go p.run()
	return nil
}

// conn returns the connection, which a rollback replaces.
func (p *rtcPeer) conn() *webrtc.PeerConnection {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.pc
}

// listen gives the events of the given connection to the script, while it
// is that of the peer.
func (p *rtcPeer) listen(pc *webrtc.PeerConnection) {
	event := func(name string, args ...any) {
		if p.conn() == pc {
			p.event(name, args...)
		}
	}
	pc.OnNegotiationNeeded(func() { event("negotiationneeded") })
	pc.OnICECandidate(func(c *webrtc.ICECandidate) {
		if c == nil {
			event("icecandidate", "")
			return
		}
		ci := c.ToJSON()
		ci.Candidate = p.hideIPs(ci.Candidate)
		b, _ := json.Marshal(ci)
		event("icecandidate", string(b))
	})
	pc.OnICEGatheringStateChange(func(s webrtc.ICEGatheringState) { event("icegatheringstate", s.String()) })
	pc.OnICEConnectionStateChange(func(s webrtc.ICEConnectionState) { event("iceconnectionstate", s.String()) })
	pc.OnConnectionStateChange(func(s webrtc.PeerConnectionState) { event("connectionstate", s.String()) })
	pc.OnDataChannel(func(dc *webrtc.DataChannel) {
		p.mu.Lock()
		p.remotes++
		c := p.newChannel(-p.remotes)
		c.dc = dc
		p.mu.Unlock()
		init, _ := json.Marshal(map[string]any{"ordered": dc.Ordered(), "maxPacketLifeTime": dc.MaxPacketLifeTime(),
			"maxRetransmits": dc.MaxRetransmits(), "protocol": dc.Protocol(), "id": dc.ID()})
		p.event("datachannel", c.id, dc.Label(), string(init))
		c.listen(dc)
	})
}

// rollback undoes the offer that is pending. Pion does not support this,
// so that the connection is made again, with its data channels, which is
// the same if it has not been connected yet.
func (p *rtcPeer) rollback() error {
	old := p.conn()
	if old.SignalingState() == webrtc.SignalingStateStable {
		return &rtcerr.InvalidStateError{Err: errors.New("there is nothing to roll back")}
	}
	if old.CurrentLocalDescription() != nil || old.CurrentRemoteDescription() != nil {
		return &rtcerr.NotSupportedError{Err: errors.New("a connection that was connected can not be rolled back")}
	}
	pc, err := p.make()
	if err != nil {
		return err
	}
	p.mu.Lock()
	p.pc = pc
	ids := slices.Sorted(maps.Keys(p.channels))
	p.mu.Unlock()
	go old.Close()
	if p.ctx.Err() != nil { // closed meanwhile, with the old one
		go pc.Close()
		return p.ctx.Err()
	}
	p.listen(pc)
	for _, id := range ids {
		if c := p.channel(id); c != nil && id > 0 {
			if err := c.open(pc); err != nil {
				return err
			}
		}
	}
	return nil
}

// rtcState is the state of the connections of an engine.
type rtcState struct {
	peers map[int]*rtcPeer // those that are not closed (under e.mu)
	event goja.Callable    // the function of webrtc.js that gets events
}

// peer returns the connection of the given id, or nil if it is closed.
func (e *Engine) peer(id int) *rtcPeer {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.rtc.peers[id]
}

// closeRTC closes the connections, as the page is closed.
func (e *Engine) closeRTC() {
	e.mu.Lock()
	ps := e.rtc.peers
	e.rtc.peers = nil
	e.mu.Unlock()
	for _, p := range ps {
		p.close()
	}
}

// close closes the connection (in the background, as it can take a while).
func (p *rtcPeer) close() {
	p.cancel()
	p.e.mu.Lock()
	delete(p.e.rtc.peers, p.id)
	p.e.mu.Unlock()
	localNames.Delete(p.name)
	go p.conn().Close()
}

// run does the operations, until the connection is closed.
func (p *rtcPeer) run() {
	for {
		p.mu.Lock()
		if len(p.ops) == 0 {
			p.mu.Unlock()
			select {
			case <-p.wake:
				continue
			case <-p.ctx.Done():
				return
			}
		}
		op := p.ops[0]
		p.ops[0] = nil
		p.ops = p.ops[1:]
		p.mu.Unlock()
		if p.ctx.Err() != nil {
			return
		}
		op()
	}
}

// queue adds an operation.
func (p *rtcPeer) queue(op func()) {
	p.mu.Lock()
	p.ops = append(p.ops, op)
	p.mu.Unlock()
	select {
	case p.wake <- struct{}{}:
	default:
	}
}

// event gives an event to the script in a task, after the operation that
// is being done, if its result is to come first.
func (p *rtcPeer) event(name string, args ...any) { p.post(nil, name, args...) }

// post is event, with a function that is called after it, if not nil.
func (p *rtcPeer) post(done func(), name string, args ...any) {
	if p.ctx.Err() != nil {
		if done != nil {
			done()
		}
		return
	}
	send := func() {
		p.e.Post(func() {
			if done != nil {
				defer done()
			}
			vals := []goja.Value{p.e.vm.ToValue(p.id), p.e.vm.ToValue(name)}
			for _, a := range args {
				if b, ok := a.([]byte); ok {
					a = p.e.vm.NewArrayBuffer(b)
				}
				vals = append(vals, p.e.vm.ToValue(a))
			}
			_, err := p.e.rtc.event(goja.Undefined(), vals...)
			p.e.reportError(err)
		})
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.holding {
		p.held = append(p.held, send)
		return
	}
	send()
}

// do queues an operation that sets or creates a description, and then
// gives its result to the callback of the given id: the name and message
// of the error, the signaling state, and the type and text of a
// description. The events that it causes come after it, as in browsers
// (a script sends its offer to the other side before its candidates).
func (p *rtcPeer) do(cb int, f func() (*webrtc.SessionDescription, error)) {
	p.queue(func() {
		p.mu.Lock()
		p.holding = true
		p.mu.Unlock()
		desc, err := f()
		state := p.conn().SignalingState().String()
		switch {
		case p.ctx.Err() != nil: // (the promise is never settled)
		case err != nil:
			p.e.callBack(cb, rtcErrorName(err), err.Error(), state)
		case desc != nil:
			p.e.callBack(cb, "", "", state, desc.Type.String(), desc.SDP)
		default:
			p.e.callBack(cb, "", "", state)
		}
		p.mu.Lock()
		defer p.mu.Unlock()
		p.holding = false
		for _, h := range p.held {
			h()
		}
		p.held = nil
	})
}

// rtcErrorName returns the name of the DOM exception for the given error.
func rtcErrorName(err error) string {
	is := func(target any) bool { return errors.As(err, target) }
	switch {
	case is(new(*rtcerr.InvalidStateError)):
		return "InvalidStateError"
	case is(new(*rtcerr.InvalidAccessError)):
		return "InvalidAccessError"
	case is(new(*rtcerr.InvalidModificationError)):
		return "InvalidModificationError"
	case is(new(*rtcerr.NotSupportedError)):
		return "NotSupportedError"
	case is(new(*rtcerr.SyntaxError)):
		return "SyntaxError"
	case is(new(*rtcerr.TypeError)):
		return "TypeError"
	case is(new(*rtcerr.UnknownError)):
		return "UnknownError"
	}
	return "OperationError"
}

// candidateLine matches a candidate, with its address, its type, and its
// related address and port.
var candidateLine = regexp.MustCompile(`(candidate:\S+ \d+ \S+ \d+ )(\S+)( \d+ typ )(\S+)(?: raddr \S+ rport \d+)?`)

// hideIPs returns the given text (a candidate or a description of this
// side) without the addresses of this computer in the local network.
func (p *rtcPeer) hideIPs(s string) string {
	return candidateLine.ReplaceAllStringFunc(s, func(c string) string {
		m := candidateLine.FindStringSubmatch(c)
		if m[4] == "host" {
			return m[1] + p.name + m[3] + m[4]
		}
		zero := "0.0.0.0"
		if strings.Contains(m[2], ":") {
			zero = "::"
		}
		return m[1] + m[2] + m[3] + m[4] + " raddr " + zero + " rport 0"
	})
}

// resolveNames returns the given text (a candidate or a description of the
// other side) with the addresses of the names of the connections of the
// app itself (as those of a page to itself or to another tab), which do not
// need multicast DNS.
func resolveNames(s string) string {
	return candidateLine.ReplaceAllStringFunc(s, func(c string) string {
		m := candidateLine.FindStringSubmatch(c)
		if ip, ok := localNames.Load(strings.ToLower(m[2])); ok {
			return m[1] + ip.(string) + c[len(m[1])+len(m[2]):]
		}
		return c
	})
}

// create creates an offer or an answer.
func (p *rtcPeer) create(typ webrtc.SDPType, restart bool) (*webrtc.SessionDescription, error) {
	var desc webrtc.SessionDescription
	var err error
	if typ == webrtc.SDPTypeOffer {
		desc, err = p.conn().CreateOffer(&webrtc.OfferOptions{ICERestart: restart, OfferAnswerOptions: webrtc.OfferAnswerOptions{ICETricklingSupported: true}})
	} else {
		desc, err = p.conn().CreateAnswer(&webrtc.AnswerOptions{OfferAnswerOptions: webrtc.OfferAnswerOptions{ICETricklingSupported: true}})
	}
	if err != nil {
		return nil, err
	}
	raw := desc.SDP
	desc.SDP = p.hideIPs(raw)
	p.lastLocal = [2]string{raw, desc.SDP}
	return &desc, nil
}

// setLocal sets the local description: the one that was last created, or a
// new one if the given text is empty.
func (p *rtcPeer) setLocal(typ, sdp string, restart bool) error {
	if typ == "rollback" {
		return p.rollback()
	}
	t := webrtc.NewSDPType(typ)
	if typ == "" {
		t = webrtc.SDPTypeOffer
		if s := p.conn().SignalingState(); s == webrtc.SignalingStateHaveRemoteOffer || s == webrtc.SignalingStateHaveLocalPranswer {
			t = webrtc.SDPTypeAnswer
		}
	}
	if sdp == "" {
		if _, err := p.create(t, restart); err != nil {
			return err
		}
	} else if sdp != p.lastLocal[1] {
		// scripts change what they send to the other side (as its
		// bandwidth), which browsers allow, and which this side ignores
		p.e.tracef("RTCPeerConnection: the changes to the local description are ignored")
	}
	return p.conn().SetLocalDescription(webrtc.SessionDescription{Type: t, SDP: p.lastLocal[0]})
}

// setRemote sets the remote description.
func (p *rtcPeer) setRemote(typ, sdp string) error {
	if typ == "rollback" {
		return p.rollback()
	}
	t := webrtc.NewSDPType(typ)
	if t == webrtc.SDPTypeOffer && p.conn().SignalingState() == webrtc.SignalingStateHaveLocalOffer {
		// as both sides made offers, that of this side is rolled back
		if err := p.rollback(); err != nil {
			return err
		}
	}
	pc := p.conn()
	if err := pc.SetRemoteDescription(webrtc.SessionDescription{Type: t, SDP: resolveNames(sdp)}); err != nil {
		return err
	}
	for _, tr := range pc.GetTransceivers() { // audio and video are not received
		tr.Stop()
	}
	return nil
}

// newChannel adds a data channel that the other side made, with the lock.
func (p *rtcPeer) newChannel(id int) *rtcChannel {
	c := &rtcChannel{p: p, id: id, received: make(chan struct{}, socketPending)}
	p.channels[id] = c
	return c
}

// channel returns the data channel of the given id, or nil if there is none
// (as when it has not been made yet).
func (p *rtcPeer) channel(id int) *rtcChannel {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.channels[id]
}

// open makes the channel with the given connection.
func (c *rtcChannel) open(pc *webrtc.PeerConnection) error {
	init := c.init
	dc, err := pc.CreateDataChannel(c.label, &init)
	if err != nil {
		return err
	}
	c.p.mu.Lock()
	c.dc = dc
	c.p.mu.Unlock()
	dc.SetBufferedAmountLowThreshold(c.threshold)
	c.listen(dc)
	return nil
}

// channel returns the channel of Pion.
func (c *rtcChannel) channel() *webrtc.DataChannel {
	c.p.mu.Lock()
	defer c.p.mu.Unlock()
	return c.dc
}

// listen gives the events of the given channel of Pion to the script,
// while it is that of the channel.
func (c *rtcChannel) listen(dc *webrtc.DataChannel) {
	event := func(name string, args ...any) {
		if c.channel() == dc {
			c.p.event(name, append([]any{c.id}, args...)...)
		}
	}
	dc.OnOpen(func() {
		id := 0
		if i := dc.ID(); i != nil {
			id = int(*i)
		}
		event("open", id)
	})
	dc.OnClose(func() { event("closed") })
	dc.OnBufferedAmountLow(func() { event("bufferedamountlow") })
	dc.OnError(func(err error) { event("error", err.Error()) })
	dc.OnMessage(func(msg webrtc.DataChannelMessage) {
		select {
		case c.received <- struct{}{}:
		case <-c.p.ctx.Done():
			return
		}
		var data any = msg.Data
		if msg.IsString {
			data = strings.ToValidUTF8(string(msg.Data), "\uFFFD")
		} else if msg.Data == nil {
			data = []byte{}
		}
		c.p.post(func() { <-c.received }, "message", c.id, data)
	})
}

// closeChannel closes a data channel, once what it was sent has been.
func (c *rtcChannel) closeChannel() {
	dc := c.channel()
	open := dc.ReadyState() == webrtc.DataChannelStateOpen
	for open && dc.BufferedAmount() > 0 && dc.ReadyState() == webrtc.DataChannelStateOpen {
		select {
		case <-time.After(5 * time.Millisecond):
		case <-c.p.ctx.Done():
			return
		}
	}
	dc.Close()
	if !open { // (it has no event)
		c.p.event("closed", c.id)
	}
}

// defineRTC defines the functions of RTCPeerConnections for the prelude,
// whose ids are those of their objects: rtcLoad returns the function of
// webrtc.js, which uses the others.
func (e *Engine) defineRTC(set func(name string, f func(call goja.FunctionCall) goja.Value)) {
	vm := e.vm
	num := func(call goja.FunctionCall, i int) int { return int(call.Argument(i).ToInteger()) }
	text := func(call goja.FunctionCall, i int) string { return call.Argument(i).String() }
	set("rtcLoad", func(call goja.FunctionCall) goja.Value {
		prog, err := goja.Compile("webrtc.js", webrtcSource, false)
		if err == nil {
			var v goja.Value
			if v, err = vm.RunProgram(prog); err == nil {
				return v
			}
		}
		panic(vm.NewGoError(err))
	})
	// rtcEvents(f) sets the function that gets the events
	set("rtcEvents", func(call goja.FunctionCall) goja.Value {
		e.rtc.event, _ = goja.AssertFunction(call.Argument(0))
		return goja.Undefined()
	})
	// rtcNew(id, config) makes a connection
	set("rtcNew", func(call goja.FunctionCall) goja.Value {
		var conf rtcConfig
		err := json.Unmarshal([]byte(text(call, 1)), &conf)
		if err == nil {
			err = e.newPeer(num(call, 0), &conf)
		}
		if err != nil {
			e.throwDOM(rtcErrorName(err), "Failed to construct 'RTCPeerConnection': "+err.Error())
		}
		return goja.Undefined()
	})
	// rtcDo(id, callback, operation, type, sdp, restart) does an operation
	set("rtcDo", func(call goja.FunctionCall) goja.Value {
		p := e.peer(num(call, 0))
		if p == nil {
			return goja.Undefined()
		}
		op, typ, sdp, restart := text(call, 2), text(call, 3), text(call, 4), call.Argument(5).ToBoolean()
		p.do(num(call, 1), func() (*webrtc.SessionDescription, error) {
			switch op {
			case "offer":
				return p.create(webrtc.SDPTypeOffer, restart)
			case "answer":
				return p.create(webrtc.SDPTypeAnswer, false)
			case "local":
				return nil, p.setLocal(typ, sdp, restart)
			case "remote":
				return nil, p.setRemote(typ, sdp)
			}
			// a candidate
			var ci webrtc.ICECandidateInit
			if err := json.Unmarshal([]byte(sdp), &ci); err != nil {
				return nil, err
			}
			ci.Candidate = resolveNames(ci.Candidate)
			return nil, p.conn().AddICECandidate(ci)
		})
		return goja.Undefined()
	})
	// rtcLocal(id, pending) returns the type and the text of the local
	// description, with the candidates so far, or null
	set("rtcLocal", func(call goja.FunctionCall) goja.Value {
		p := e.peer(num(call, 0))
		if p == nil {
			return goja.Null()
		}
		desc := p.conn().CurrentLocalDescription()
		if call.Argument(1).ToBoolean() {
			desc = p.conn().PendingLocalDescription()
		}
		if desc == nil {
			return goja.Null()
		}
		return vm.NewArray(desc.Type.String(), p.hideIPs(desc.SDP))
	})
	set("rtcClose", func(call goja.FunctionCall) goja.Value {
		if p := e.peer(num(call, 0)); p != nil {
			p.close()
		}
		return goja.Undefined()
	})
	// rtcChannel(id, channel, label, init, threshold) makes a data channel
	set("rtcChannel", func(call goja.FunctionCall) goja.Value {
		p := e.peer(num(call, 0))
		if p == nil {
			return goja.Undefined()
		}
		id, label := num(call, 1), text(call, 2)
		var init webrtc.DataChannelInit
		json.Unmarshal([]byte(text(call, 3)), &init)
		p.queue(func() {
			c := &rtcChannel{p: p, id: id, label: label, init: init, received: make(chan struct{}, socketPending)}
			if err := c.open(p.conn()); err != nil {
				p.event("error", id, err.Error())
				p.event("closed", id)
				return
			}
			p.mu.Lock()
			p.channels[id] = c
			p.mu.Unlock()
		})
		return goja.Undefined()
	})
	// channelFunc defines a function of a data channel: f(id, channel, arg)
	channelFunc := func(name string, f func(c *rtcChannel, arg goja.Value) goja.Value) {
		set(name, func(call goja.FunctionCall) goja.Value {
			if p := e.peer(num(call, 0)); p != nil {
				if c := p.channel(num(call, 1)); c != nil {
					return f(c, call.Argument(2))
				}
			}
			return goja.Undefined()
		})
	}
	// rtcSend returns the message of the error, if any
	channelFunc("rtcSend", func(c *rtcChannel, data goja.Value) goja.Value {
		var err error
		if str, ok := data.Export().(string); ok {
			err = c.channel().SendText(strings.ToValidUTF8(str, "\uFFFD"))
		} else { // (copied, as the script can change it)
			err = c.channel().Send(append([]byte{}, bytesOf(data)...))
		}
		if err != nil {
			return vm.ToValue(err.Error())
		}
		return goja.Undefined()
	})
	channelFunc("rtcBuffered", func(c *rtcChannel, _ goja.Value) goja.Value { return vm.ToValue(int64(c.channel().BufferedAmount())) })
	channelFunc("rtcCloseChannel", func(c *rtcChannel, _ goja.Value) goja.Value {
		go c.closeChannel()
		return goja.Undefined()
	})
	set("rtcThreshold", func(call goja.FunctionCall) goja.Value {
		if p := e.peer(num(call, 0)); p != nil {
			id, v := num(call, 1), uint64(max(0, call.Argument(2).ToInteger()))
			p.queue(func() { // (after it is made)
				if c := p.channel(id); c != nil {
					c.threshold = v
					c.channel().SetBufferedAmountLowThreshold(v)
				}
			})
		}
		return goja.Undefined()
	})
}
