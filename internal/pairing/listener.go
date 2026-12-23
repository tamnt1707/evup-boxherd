package pairing

import (
	"context"
	"crypto/ecdh"
	"crypto/hmac"
	"crypto/rand"
	"encoding/json"
	"net"
	"net/netip"
	"strconv"
	"sync"
	"time"

	"boxherd/internal/core"
)

// FindableFor is the longest a host stays findable after being switched on.
const FindableFor = 10 * time.Minute

// Limits on strangers. A join that reaches the host's answer counts against the
// exchange budget even when dropped: whoever sits between could otherwise keep
// trying until a code matched. With these, the chance stays near 30 in a
// million for each time the host is switched on.
const (
	maxPending        = 3
	maxConns          = 32
	maxConnsPerSource = 4
	maxExchanges      = 30
	maxPerSource      = 10
	maxDatagramsPerS  = 20
	maxFinished       = 10
	firstReadTimeout  = 5 * time.Second
)

// Request states.
const (
	Waiting   = "waiting"   // for the two people to compare the code
	Approved  = "approved"  // by the host's owner: waiting for the client, or pairing
	Paired    = "paired"    // done
	Failed    = "failed"    // pairing went wrong
	Rejected  = "rejected"  // by the host's owner, or by switching off
	Expired   = "expired"   // nobody decided in time
	Cancelled = "cancelled" // the client went away
)

// Request is one machine asking to join.
type Request struct {
	ID      string      `json:"id"`
	Name    string      `json:"name"` // as the machine calls itself: not checked
	Addr    string      `json:"addr"`
	Code    string      `json:"code"`
	Expires time.Time   `json:"expires"`
	State   string      `json:"state"`
	Alias   string      `json:"alias,omitempty"`
	Error   *core.Error `json:"error,omitempty"`
}

type pending struct {
	Request
	decision chan bool // the owner's answer, sent once
	decided  bool
}

// Session is a request that both people accepted, ready for the pairing
// exchange of an invite.
type Session struct {
	Secret []byte
	First  core.PairMsg // the client's nonce, already checked
	Source netip.Addr   // of the client
	Local  netip.Addr   // of this machine on the connection

	conn net.Conn
	w    *wire
}

// Send writes one message of the pairing exchange.
func (s *Session) Send(m core.PairMsg) error { return s.w.enc.Encode(m) }

// Receive waits for the next message; false when the connection ended.
func (s *Session) Receive() (core.PairMsg, bool) {
	m, ok := <-s.w.msgs
	return m, ok
}

// Options configures Listen.
type Options struct {
	Network Network
	Info    Info
	HostKey string        // the host's SSH public key
	TTL     time.Duration // 0 or more than FindableFor means FindableFor
	Wait    time.Duration // per request; 0 means RequestTTL
	// Pair finishes an accepted request and returns the machine's alias.
	Pair func(ctx context.Context, s *Session) (string, error)
	// Log, when set, hears of each request as it arrives and as it ends.
	Log func(Request)

	tick time.Duration // between looks at the wall clock; 0 means a second
}

// Listener is a host that lets itself be found, for a while.
type Listener struct {
	Port    int
	Addrs   []netip.Addr // it listens on
	Expires time.Time

	o      Options
	ctx    context.Context
	cancel context.CancelFunc
	done   chan struct{} // closed when nothing listens and no request is open
	wg     sync.WaitGroup
	closed chan struct{} // closed once the ports are free

	mu        sync.Mutex
	open      []interface{ Close() error }
	conns     map[netip.Addr]int
	total     int
	exchanges map[netip.Addr]int
	answered  int
	exhausted bool // a join was refused for the exchange budget
	requests  []*pending
	changed   chan struct{}
	second    int64 // of the datagrams counted
	datagrams int
}

// Listen makes the host findable on its Tailscale and local addresses until
// ctx ends, Close, or the time runs out.
func Listen(ctx context.Context, o Options) (*Listener, error) {
	addrs := o.Network.listenAddrs()
	if len(addrs) == 0 {
		return nil, core.E("no_network")
	}
	if o.TTL <= 0 || o.TTL > FindableFor {
		o.TTL = FindableFor
	}
	if o.Wait <= 0 {
		o.Wait = RequestTTL
	}
	info := o.Info
	info.Name = CleanName(info.Name)
	o.Info = info

	l := &Listener{o: o, Port: o.Network.Port, Expires: time.Now().Add(o.TTL), done: make(chan struct{}), closed: make(chan struct{}),
		conns: map[netip.Addr]int{}, exchanges: map[netip.Addr]int{}, changed: make(chan struct{}, 1)}
	var accepting []net.Listener
	var failure error
	for _, a := range addrs {
		t, err := net.Listen("tcp", net.JoinHostPort(a.String(), strconv.Itoa(l.Port)))
		if err != nil {
			failure = err
			continue
		}
		l.Port = t.Addr().(*net.TCPAddr).Port
		accepting = append(accepting, t)
		l.open = append(l.open, t)
		l.Addrs = append(l.Addrs, a)
	}
	if len(accepting) == 0 {
		return nil, core.E("listen_failed", "detail", failure.Error())
	}
	l.ctx, l.cancel = context.WithDeadline(ctx, l.Expires)
	l.listenUDP()
	for _, t := range accepting {
		l.wg.Add(1)
		go l.accept(t)
	}
	go l.watchClock(o.tick)
	go func() {
		<-l.ctx.Done()
		l.mu.Lock()
		for _, c := range l.open {
			_ = c.Close()
		}
		l.mu.Unlock()
		close(l.closed)
		l.wg.Wait()
		close(l.done)
		l.notify()
	}()
	return l, nil
}

// past reports whether a time has come by the wall clock. Timers and contexts
// use the monotonic clock, which stands still while a Mac sleeps.
func past(t time.Time) bool { return !time.Now().Round(0).Before(t.Round(0)) }

func (l *Listener) watchClock(every time.Duration) {
	if every <= 0 {
		every = time.Second
	}
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		select {
		case <-l.ctx.Done():
			return
		case <-ticker.C:
			l.mu.Lock()
			l.overLocked()
			l.mu.Unlock()
		}
	}
}

// overLocked reports whether the time to be found is up, and stops listening
// when the wall clock says so first. l.mu is held.
func (l *Listener) overLocked() bool {
	if l.ctx.Err() == nil && !l.Expires.IsZero() && past(l.Expires) {
		l.cancel()
	}
	return l.ctx.Err() != nil
}

// listenUDP answers broadcast probes. A socket on an address does not hear the
// broadcast of its subnet, so each subnet's broadcast address has one too; no
// socket listens on every address. Failing here leaves TCP working.
func (l *Listener) listenUDP() {
	listen := func(a netip.Addr) *net.UDPConn {
		c, err := net.ListenUDP("udp4", net.UDPAddrFromAddrPort(netip.AddrPortFrom(a, uint16(l.Port)))) //nolint:gosec // a port
		if err != nil {
			return nil
		}
		l.open = append(l.open, c)
		return c
	}
	for _, p := range l.o.Network.LAN {
		if !p.Addr().Is4() || !allowedPeer(p.Addr()) {
			continue
		}
		unicast := listen(p.Addr())
		if unicast == nil {
			continue
		}
		l.wg.Add(1)
		go l.answer(unicast, unicast)
		if b, ok := broadcast(p); ok {
			if shared := listen(b); shared != nil {
				l.wg.Add(1)
				go l.answer(shared, unicast)
			}
		}
	}
}

// answer replies to the probes read from in, using out: a broadcast address
// cannot be the source of a reply.
func (l *Listener) answer(in, out *net.UDPConn) {
	defer l.wg.Done()
	buf := make([]byte, maxDatagram+1)
	for {
		n, from, err := in.ReadFromUDPAddrPort(buf)
		if err != nil {
			if l.ctx.Err() != nil {
				return
			}
			time.Sleep(100 * time.Millisecond)
			continue
		}
		var m message
		if n > maxDatagram || !allowedPeer(from.Addr()) || json.Unmarshal(buf[:n], &m) != nil || m.Type != "probe" || !l.allowDatagram() {
			continue
		}
		b, _ := json.Marshal(message{Info: &l.o.Info})
		_, _ = out.WriteToUDPAddrPort(b, from)
	}
}

func (l *Listener) allowDatagram() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.overLocked() {
		return false
	}
	if now := time.Now().Unix(); now != l.second {
		l.second, l.datagrams = now, 0
	}
	l.datagrams++
	return l.datagrams <= maxDatagramsPerS
}

func (l *Listener) accept(t net.Listener) {
	defer l.wg.Done()
	for {
		conn, err := t.Accept()
		if err != nil {
			if l.ctx.Err() != nil {
				return
			}
			time.Sleep(100 * time.Millisecond)
			continue
		}
		source := addrOf(conn.RemoteAddr())
		l.mu.Lock()
		ok := !l.overLocked() && allowedPeer(source) && l.total < maxConns && l.conns[source] < maxConnsPerSource
		if ok {
			l.total++
			l.conns[source]++
			l.wg.Add(1)
		}
		l.mu.Unlock()
		if !ok {
			_ = conn.Close()
			continue
		}
		go func() {
			defer l.wg.Done()
			defer func() {
				_ = conn.Close()
				l.mu.Lock()
				defer l.mu.Unlock()
				l.total--
				if l.conns[source]--; l.conns[source] == 0 {
					delete(l.conns, source)
				}
			}()
			l.serve(conn, source)
		}()
	}
}

// reserve counts an exchange and reports whether the source may have one.
func (l *Listener) reserve(source netip.Addr) string {
	l.mu.Lock()
	defer l.mu.Unlock()
	open := 0
	for _, r := range l.requests {
		if r.State == Waiting || r.State == Approved {
			open++
			if r.Addr == source.String() {
				return "host_busy"
			}
		}
	}
	if l.answered >= maxExchanges || l.exchanges[source] >= maxPerSource {
		l.exhausted = true
		l.notify()
		return "host_busy"
	}
	if open >= maxPending {
		return "host_busy"
	}
	l.answered++
	l.exchanges[source]++
	return ""
}

// add registers a request, checking the limits again: others may have arrived
// during the exchange.
func (l *Listener) add(r *pending) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	open, finished := 0, 0
	for _, old := range l.requests {
		if old.State == Waiting || old.State == Approved {
			open++
			if old.Addr == r.Addr {
				return false
			}
		} else {
			finished++
		}
	}
	if open >= maxPending || l.overLocked() {
		return false
	}
	for i := 0; finished > maxFinished && i < len(l.requests); i++ {
		if s := l.requests[i].State; s != Waiting && s != Approved {
			l.requests = append(l.requests[:i], l.requests[i+1:]...)
			i--
			finished--
		}
	}
	l.requests = append(l.requests, r)
	return true
}

func (l *Listener) serve(conn net.Conn, source netip.Addr) {
	_ = conn.SetDeadline(time.Now().Add(firstReadTimeout))
	stop := context.AfterFunc(l.ctx, func() { _ = conn.SetReadDeadline(time.Now()) })
	w := newWire(conn)
	var first message
	if w.dec.Decode(&first) != nil {
		stop()
		return
	}
	switch first.Type {
	case "probe":
		stop()
		_ = w.enc.Encode(message{Info: &l.o.Info})
		return
	case "join":
	default:
		stop()
		return
	}
	if len(first.Commit) != 32 || first.Name != CleanName(first.Name) {
		stop()
		return
	}
	if refusal := l.reserve(source); refusal != "" {
		stop()
		_ = w.enc.Encode(message{Error: refusal})
		return
	}
	key, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		stop()
		return
	}
	nonce := make([]byte, nonceSize)
	if _, err := rand.Read(nonce); err != nil {
		stop()
		return
	}
	pub := key.PublicKey().Bytes()
	info := l.o.Info
	var reveal message
	if w.enc.Encode(message{Info: &info, Key: pub, Nonce: nonce, HostKey: l.o.HostKey}) != nil || w.dec.Decode(&reveal) != nil {
		stop()
		return
	}
	stop()
	if len(reveal.Nonce) != nonceSize || !hmac.Equal(first.Commit, commitment(reveal.Key, reveal.Nonce, first.Name)) {
		return
	}
	secret, code, err := derive(key, reveal.Key, transcript{
		name: first.Name, commit: first.Commit, info: info, hostKey: pub, hostNonce: nonce,
		sshKey: l.o.HostKey, clientKey: reveal.Key, clientNonce: reveal.Nonce,
	})
	if err != nil {
		return
	}
	name := first.Name
	if name == "" {
		name = source.String()
	}
	expires := time.Now().Add(l.o.Wait)
	r := &pending{decision: make(chan bool, 1), Request: Request{ID: core.RandomHex(8), Name: name, Addr: source.String(),
		Code: code, Expires: expires, State: Waiting}}
	if !l.add(r) {
		_ = w.enc.Encode(core.PairMsg{Error: "host_busy"})
		return
	}
	l.log(r)
	l.notify()
	_ = conn.SetDeadline(expires.Add(5 * time.Second))
	done := make(chan struct{})
	defer close(done)
	w.stream(done)

	confirm, state := l.decide(r, w, secret)
	if state != Approved {
		if state == Rejected || state == Expired {
			_ = w.enc.Encode(core.PairMsg{Error: map[string]string{Rejected: "request_rejected", Expired: "request_expired"}[state]})
		}
		l.finish(r, state, "", nil)
		return
	}
	// From here on it is the pairing exchange of an invite, which must not be
	// cut short by the host being switched off.
	_ = conn.SetDeadline(time.Now().Add(10 * time.Minute))
	alias, err := l.o.Pair(context.WithoutCancel(l.ctx), &Session{Secret: secret, First: confirm, Source: source,
		Local: addrOf(conn.LocalAddr()), conn: conn, w: w})
	if err != nil {
		l.finish(r, Failed, "", core.AsError(err))
		return
	}
	l.finish(r, Paired, alias, nil)
}

// decide waits until both the client has confirmed the code and the owner has
// approved, or something ends the request.
func (l *Listener) decide(r *pending, w *wire, secret []byte) (core.PairMsg, string) {
	timeout := time.NewTimer(time.Until(r.Expires))
	defer timeout.Stop()
	var confirm *core.PairMsg
	approved := false
	decision := r.decision
	for !approved || confirm == nil {
		select {
		case m, ok := <-w.msgs:
			// The client sends one message, its confirmation, and then waits.
			if !ok || confirm != nil || len(m.Nonce) < 16 || !hmac.Equal(m.MAC, ConfirmMAC(secret, m.Nonce)) {
				return core.PairMsg{}, Cancelled
			}
			confirm = &m
		case yes := <-decision:
			if !yes {
				return core.PairMsg{}, Rejected
			}
			approved, decision = true, nil
			l.notify()
		case <-timeout.C:
			return core.PairMsg{}, Expired
		case <-l.ctx.Done():
			return core.PairMsg{}, Rejected
		}
	}
	return *confirm, Approved
}

func (l *Listener) finish(r *pending, state, alias string, err *core.Error) {
	l.mu.Lock()
	r.State, r.Alias, r.Error = state, alias, err
	l.mu.Unlock()
	l.log(r)
	l.notify()
}

func (l *Listener) log(r *pending) {
	if l.o.Log == nil {
		return
	}
	l.mu.Lock()
	request := r.Request
	l.mu.Unlock()
	l.o.Log(request)
}

func (l *Listener) notify() {
	select {
	case l.changed <- struct{}{}:
	default:
	}
}

// Changed receives after the requests changed. It has one reader.
func (l *Listener) Changed() <-chan struct{} { return l.changed }

// Requests lists the open requests and the last finished ones, oldest first.
func (l *Listener) Requests() []Request {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]Request, 0, len(l.requests))
	for _, r := range l.requests {
		out = append(out, r.Request)
	}
	return out
}

// Decide is the owner's answer to the request with this id, which is new for
// every request: an answer cannot reach one the owner has not seen.
func (l *Listener) Decide(id string, approve bool) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, r := range l.requests {
		if r.ID != id || r.State != Waiting || r.decided || past(r.Expires) || l.overLocked() {
			continue
		}
		r.decided = true
		r.State = Rejected
		if approve {
			r.State = Approved
		}
		r.decision <- approve
		return nil
	}
	return core.E("request_gone")
}

// Listening reports whether the host can still be found.
func (l *Listener) Listening() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return !l.overLocked()
}

// Exhausted reports that a join was refused because too many have tried since
// the host was switched on. Only switching off and on allows more.
func (l *Listener) Exhausted() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.exhausted
}

// Close stops listening and refuses the requests still waiting. A pairing
// already approved by both sides carries on.
func (l *Listener) Close() { l.cancel() }

// Closed closes once nothing listens, while a pairing may still be going on.
func (l *Listener) Closed() <-chan struct{} { return l.closed }

// Done closes once nothing listens and every request has finished.
func (l *Listener) Done() <-chan struct{} { return l.done }
