package pairing

import (
	"context"
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"io"
	"net"
	"net/netip"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"boxherd/internal/core"
)

// loopback is a network that never leaves this machine.
var loopback = Network{
	Tailscale: []netip.Addr{netip.MustParseAddr("127.0.0.1")},
	LAN:       []netip.Prefix{netip.MustParsePrefix("127.0.0.1/8")},
}

func sshKey(t *testing.T) string {
	t.Helper()
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	k, err := ssh.NewPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(k)))
}

type host struct {
	*Listener
	paired  atomic.Int32
	address string
	key     string
}

func listen(t *testing.T, edit func(*Options)) *host {
	t.Helper()
	h := &host{key: sshKey(t)}
	o := Options{Network: loopback, HostKey: h.key, Info: Info{Name: "studio", HostID: "h-test", Version: "0.1.0"},
		Pair: func(_ context.Context, s *Session) (string, error) {
			h.paired.Add(1)
			return "mini", s.Send(core.PairMsg{Body: []byte("done")})
		}}
	if edit != nil {
		edit(&o)
	}
	l, err := Listen(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		l.Close()
		select {
		case <-l.Done():
		case <-time.After(10 * time.Second):
			t.Error("the listener did not stop")
		}
	})
	h.Listener, h.address = l, Address("127.0.0.1", l.Port)
	return h
}

func ask(t *testing.T, address string) *Offer {
	t.Helper()
	o, err := Ask(context.Background(), address, "new-mini")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(o.Close)
	return o
}

func confirm(t *testing.T, o *Offer) {
	t.Helper()
	nonce := []byte(core.RandomHex(16))
	if err := o.Send(core.PairMsg{Nonce: nonce, MAC: ConfirmMAC(o.Secret, nonce)}); err != nil {
		t.Fatal(err)
	}
}

func eventually(t *testing.T, what string, f func() bool) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); !f(); {
		if time.Now().After(end) {
			t.Fatal("timed out waiting for " + what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// request waits for the host's first request to reach a state.
func (h *host) request(t *testing.T, state string) Request {
	t.Helper()
	var r Request
	eventually(t, "a request "+state, func() bool {
		all := h.Requests()
		if len(all) == 0 {
			return false
		}
		r = all[0]
		return r.State == state
	})
	return r
}

func receive(t *testing.T, o *Offer) (core.PairMsg, bool) {
	t.Helper()
	select {
	case m, ok := <-o.Messages():
		return m, ok
	case <-time.After(10 * time.Second):
		t.Fatal("no message")
		return core.PairMsg{}, false
	}
}

func TestBothSidesMustConfirm(t *testing.T) {
	for _, hostFirst := range []bool{true, false} {
		h := listen(t, nil)
		o := ask(t, h.address)
		r := h.request(t, Waiting)
		if r.Code != o.Code || len(o.Code) != 6 || r.Name != "new-mini" || r.Addr != "127.0.0.1" {
			t.Fatalf("request %+v, client code %s", r, o.Code)
		}
		if o.Host.Name != "studio" || o.Host.HostID != "h-test" || strings.TrimSpace(string(ssh.MarshalAuthorizedKey(o.HostKey))) != h.key {
			t.Errorf("offer: %+v", o.Host)
		}
		first, second := func() {
			if err := h.Decide(r.ID, true); err != nil {
				t.Fatal(err)
			}
		}, func() { confirm(t, o) }
		if !hostFirst {
			first, second = second, first
		}
		first()
		time.Sleep(100 * time.Millisecond)
		if h.paired.Load() != 0 {
			t.Fatalf("paired after one confirmation only (host first: %v)", hostFirst)
		}
		second()
		if m, ok := receive(t, o); !ok || string(m.Body) != "done" {
			t.Fatalf("message %+v %v", m, ok)
		}
		if got := h.request(t, Paired); got.Alias != "mini" || h.paired.Load() != 1 {
			t.Errorf("request %+v, paired %d", got, h.paired.Load())
		}
		if err := h.Decide(r.ID, true); core.AsError(err).Code != "request_gone" {
			t.Errorf("deciding twice: %v", err)
		}
	}
}

func TestRejectExpireAndSwitchOff(t *testing.T) {
	for _, tt := range []struct{ name, state, code string }{
		{"reject", Rejected, "request_rejected"},
		{"expire", Expired, "request_expired"},
		{"off", Rejected, "request_rejected"},
	} {
		h := listen(t, func(o *Options) {
			if tt.name == "expire" {
				o.Wait = 200 * time.Millisecond
			}
		})
		o := ask(t, h.address)
		r := h.request(t, Waiting)
		confirm(t, o)
		switch tt.name {
		case "reject":
			if err := h.Decide(r.ID, false); err != nil {
				t.Fatal(err)
			}
		case "off":
			h.Close()
		}
		m, _ := receive(t, o)
		if core.AsError(HostError(m.Error)).Code != tt.code {
			t.Errorf("%s: host said %+v", tt.name, m)
		}
		h.request(t, tt.state)
		if h.paired.Load() != 0 {
			t.Errorf("%s: paired", tt.name)
		}
		if err := h.Decide(r.ID, true); err == nil {
			t.Errorf("%s: approved afterwards", tt.name)
		}
	}
}

func TestClientGoneLeavesNothing(t *testing.T) {
	h := listen(t, nil)
	o := ask(t, h.address)
	r := h.request(t, Waiting)
	o.Close()
	h.request(t, Cancelled)
	if err := h.Decide(r.ID, true); err == nil || h.paired.Load() != 0 {
		t.Error("a request whose client left could still be approved", err)
	}
}

func TestWrongConfirmation(t *testing.T) {
	h := listen(t, nil)
	o := ask(t, h.address)
	r := h.request(t, Waiting)
	_ = h.Decide(r.ID, true)
	nonce := []byte(core.RandomHex(16))
	if err := o.Send(core.PairMsg{Nonce: nonce, MAC: ConfirmMAC([]byte("another secret"), nonce)}); err != nil {
		t.Fatal(err)
	}
	h.request(t, Cancelled)
	if h.paired.Load() != 0 {
		t.Error("paired")
	}
}

// Someone in the middle runs one exchange with each side. The codes then differ,
// and what one side confirms is worth nothing to the other.
func TestRelayGetsDifferentCodes(t *testing.T) {
	h := listen(t, nil)
	relay := listen(t, func(o *Options) { o.Info = h.o.Info; o.HostKey = h.key })
	victim := ask(t, relay.address) // the client, led to the relay
	onward := ask(t, h.address)     // the relay, towards the real host
	a, b := relay.request(t, Waiting), h.request(t, Waiting)
	if a.Code != victim.Code || b.Code != onward.Code {
		t.Fatal("codes do not match their own exchange")
	}
	if victim.Code == b.Code {
		t.Errorf("the victim and the real host show the same code %s", b.Code)
	}
	if string(victim.Secret) == string(onward.Secret) {
		t.Error("same secret on both sides of the relay")
	}
	// Passing the victim's confirmation on does not pass the host's check.
	_ = h.Decide(b.ID, true)
	nonce := []byte(core.RandomHex(16))
	if err := onward.Send(core.PairMsg{Nonce: nonce, MAC: ConfirmMAC(victim.Secret, nonce)}); err != nil {
		t.Fatal(err)
	}
	h.request(t, Cancelled)
	if h.paired.Load() != 0 {
		t.Error("paired through a relay")
	}
}

// rewrite relays one connection, changing what passes.
func rewrite(t *testing.T, to string, change func(fromClient bool, m map[string]any)) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	go func() {
		client, err := l.Accept()
		if err != nil {
			return
		}
		server, err := net.Dial("tcp", to)
		if err != nil {
			return
		}
		pass := func(from, into net.Conn, fromClient bool) {
			defer func() { _ = into.Close() }()
			dec, enc := json.NewDecoder(from), json.NewEncoder(into)
			for {
				var m map[string]any
				if dec.Decode(&m) != nil {
					return
				}
				change(fromClient, m)
				if enc.Encode(m) != nil {
					return
				}
			}
		}
		go pass(client, server, true)
		pass(server, client, false)
	}()
	return l.Addr().String()
}

func TestTamperedExchange(t *testing.T) {
	other := sshKey(t)
	for name, change := range map[string]func(bool, map[string]any){
		"host's SSH key": func(fromClient bool, m map[string]any) {
			if !fromClient && m["host_key"] != nil {
				m["host_key"] = other
			}
		},
		"host's name": func(fromClient bool, m map[string]any) {
			if info, ok := m["info"].(map[string]any); ok && !fromClient {
				info["name"] = "studio "
			}
		},
	} {
		h := listen(t, nil)
		o := ask(t, rewrite(t, h.address, change))
		if r := h.request(t, Waiting); r.Code == o.Code {
			t.Errorf("changing the %s left the codes equal", name)
		}
	}
	// A client's name or key changed on the way no longer matches its commitment.
	h := listen(t, nil)
	o := ask(t, rewrite(t, h.address, func(fromClient bool, m map[string]any) {
		if fromClient && m["name"] != nil {
			m["name"] = "someone-else"
		}
	}))
	if _, ok := receive(t, o); ok {
		t.Error("the host kept the connection")
	}
	if got := h.Requests(); len(got) != 0 {
		t.Errorf("requests = %+v", got)
	}
}

func TestRevealMustMatchTheCommitment(t *testing.T) {
	h := listen(t, nil)
	conn, err := net.Dial("tcp", h.address)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	enc, dec := json.NewEncoder(conn), json.NewDecoder(conn)
	key, _ := ecdh.X25519().GenerateKey(rand.Reader)
	later, _ := ecdh.X25519().GenerateKey(rand.Reader)
	nonce := make([]byte, nonceSize)
	_ = enc.Encode(message{Type: "join", Name: "x", Commit: commitment(key.PublicKey().Bytes(), nonce, "x")})
	var answer message
	if err := dec.Decode(&answer); err != nil {
		t.Fatal(err)
	}
	_ = enc.Encode(message{Key: later.PublicKey().Bytes(), Nonce: nonce})
	if err := dec.Decode(&answer); err == nil {
		t.Error("the host went on")
	}
	if len(h.Requests()) != 0 {
		t.Error("a request without a matching commitment")
	}
}

func TestOneRequestPerAddressAndAnExchangeBudget(t *testing.T) {
	h := listen(t, nil)
	first := ask(t, h.address)
	h.request(t, Waiting)
	if _, err := Ask(context.Background(), h.address, "again"); core.AsError(err).Code != "host_busy" {
		t.Errorf("second request from one address: %v", err)
	}
	first.Close()
	// The host notes a request a moment after the client has its code.
	cancelled := func(n int) {
		t.Helper()
		eventually(t, "the request to close", func() bool {
			all := h.Requests()
			return len(all) == n && !slices.ContainsFunc(all, func(r Request) bool { return r.State != Cancelled })
		})
	}
	cancelled(1)
	// Trying over and over for a code that matches runs out.
	made := 1
	for range maxExchanges {
		o, err := Ask(context.Background(), h.address, "again")
		if err != nil {
			if core.AsError(err).Code != "host_busy" {
				t.Fatal(err)
			}
			break
		}
		made++
		o.Close()
		cancelled(made)
	}
	if made != maxPerSource {
		t.Errorf("%d exchanges from one address, want %d", made, maxPerSource)
	}
}

func TestAtMostThreePending(t *testing.T) {
	l := &Listener{ctx: context.Background(), exchanges: map[netip.Addr]int{}}
	source := func(i int) netip.Addr { return netip.AddrFrom4([4]byte{10, 0, 0, byte(i)}) }
	add := func(i int) bool {
		return l.add(&pending{Request: Request{ID: core.RandomHex(4), Addr: source(i).String(), State: Waiting}})
	}
	for i := range maxPending {
		if l.reserve(source(i)) != "" || !add(i) {
			t.Fatalf("request %d refused", i)
		}
	}
	if l.reserve(source(9)) != "host_busy" || add(9) {
		t.Error("a fourth request was taken")
	}
	l.finish(l.requests[0], Cancelled, "", nil)
	if l.reserve(source(9)) != "" || !add(9) {
		t.Error("a finished request kept its place")
	}
	// Strangers cannot use up more than the budget.
	for i := range 100 {
		if len(l.requests) > 0 {
			for _, r := range l.requests {
				r.State = Cancelled
			}
		}
		l.reserve(source(10 + i))
	}
	if l.answered != maxExchanges {
		t.Errorf("answered %d exchanges, want %d", l.answered, maxExchanges)
	}
}

func TestProbeSaysOnlyNameIDAndVersion(t *testing.T) {
	h := listen(t, nil)
	conn, err := net.Dial("tcp", h.address)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	_, _ = conn.Write([]byte(`{"type":"probe"}` + "\n"))
	b, _ := io.ReadAll(conn)
	if got := strings.TrimSpace(string(b)); got != `{"info":{"name":"studio","host_id":"h-test","version":"0.1.0"}}` {
		t.Errorf("probe answer: %s", got)
	}
}

func TestBadInput(t *testing.T) {
	h := listen(t, nil)
	for _, in := range []string{
		"garbage\n",
		`{"type":"join","commit":"AAAA"}` + "\n",
		`{"type":"nothing"}` + "\n",
		`{"type":"join","name":"` + strings.Repeat("a", 2*maxStream) + `"}` + "\n",
		`{"type":"join","name":"a\u001b[2J","commit":"` + strings.Repeat("A", 43) + `="}` + "\n",
	} {
		conn, err := net.Dial("tcp", h.address)
		if err != nil {
			t.Fatal(err)
		}
		_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
		_, _ = conn.Write([]byte(in))
		if b, _ := io.ReadAll(conn); len(b) != 0 {
			t.Errorf("answered %.40q with %s", in, b)
		}
		_ = conn.Close()
	}
	if len(h.Requests()) != 0 {
		t.Error("bad input made a request")
	}
}

func TestNothingListensWhenOff(t *testing.T) {
	h := listen(t, func(o *Options) { o.TTL = 200 * time.Millisecond })
	select {
	case <-h.Done():
	case <-time.After(10 * time.Second):
		t.Fatal("did not switch off by itself")
	}
	if c, err := net.DialTimeout("tcp", h.address, time.Second); err == nil {
		_ = c.Close()
		t.Error("still listening")
	}
	if h.Listening() {
		t.Error("says it is listening")
	}
}

func TestListenNeedsAPrivateNetwork(t *testing.T) {
	public := Network{Tailscale: []netip.Addr{netip.MustParseAddr("203.0.113.5")}}
	if _, err := Listen(context.Background(), Options{Network: public}); core.AsError(err).Code != "no_network" {
		t.Errorf("err = %v", err)
	}
	for _, a := range []string{"8.8.8.8", "203.0.113.5", "0.0.0.0", "2001:db8::1"} {
		if allowedPeer(netip.MustParseAddr(a)) {
			t.Errorf("%s may talk to discovery", a)
		}
	}
}

func TestScanFindsHostsBothWays(t *testing.T) {
	h := listen(t, nil)
	target := []netip.AddrPort{netip.MustParseAddrPort(h.address)}
	network := loopback
	network.Port = h.Port
	// Over UDP only, as on a local network.
	got := Scan(context.Background(), ScanOptions{Network: network, Broadcast: target, Wait: time.Second})
	if len(got) != 1 || got[0].Name != "studio" || got[0].Addr != "127.0.0.1" || got[0].Port != h.Port || got[0].Tailscale {
		t.Fatalf("UDP scan: %+v", got)
	}
	// Over TCP only, as to a Tailscale peer.
	got = Scan(context.Background(), ScanOptions{Network: Network{Port: h.Port}, Peers: []netip.Addr{netip.MustParseAddr("127.0.0.1")}})
	if len(got) != 1 || got[0].HostID != "h-test" {
		t.Fatalf("TCP scan: %+v", got)
	}
	// Both, and one entry. This machine's own host is left out.
	o := ScanOptions{Network: network, Broadcast: target, Wait: time.Second, Peers: []netip.Addr{netip.MustParseAddr("127.0.0.1")}}
	if got = Scan(context.Background(), o); len(got) != 1 {
		t.Errorf("both ways: %+v", got)
	}
	o.SkipID = "h-test"
	if got = Scan(context.Background(), o); len(got) != 0 {
		t.Errorf("own host listed: %+v", got)
	}
}

func TestMerge(t *testing.T) {
	f := func(id, name, addr string, ts bool) Found {
		return Found{Info: Info{Name: name, HostID: id, Version: "1"}, Addr: addr, Port: Port, Tailscale: ts}
	}
	got := merge([]Found{
		f("h-a", "mac", "192.168.1.5", false),
		f("h-b", "mac", "192.168.1.6", false),
		f("h-a", "mac", "100.64.0.5", true),
	}, "")
	if len(got) != 2 || got[0].Addr != "100.64.0.5" || got[1].Addr != "192.168.1.6" {
		t.Errorf("merge: %+v", got)
	}
	var many []Found
	for i := range 3 * maxHosts {
		many = append(many, f("h-"+strings.Repeat("x", i%60)+core.RandomHex(3), "n", "10.0.0.1", false))
	}
	if got := merge(many, ""); len(got) != maxHosts {
		t.Errorf("%d entries", len(got))
	}
}

func TestNamesFromTheNetwork(t *testing.T) {
	for in, want := range map[string]string{
		"studio": "studio", "  Máy chủ": "Máy chủ", "a\x1b[31mb\nc": "a[31mbc",
		"evil\u202etxt\u200b": "eviltxt", "\x00\x07": "", strings.Repeat("é", 100): strings.Repeat("é", maxName),
	} {
		if got := CleanName(in); got != want {
			t.Errorf("CleanName(%q) = %q, want %q", in, got, want)
		}
	}
	for _, bad := range []Info{{Name: "x", HostID: "BAD ID", Version: "1"}, {Name: "x", HostID: "h-a", Version: "1\n"}, {}} {
		if _, ok := bad.clean(); ok {
			t.Errorf("accepted %+v", bad)
		}
	}
	if i, ok := (Info{Name: "\n", HostID: "h-a", Version: "1"}).clean(); !ok || i.Name != "h-a" {
		t.Errorf("%+v %v", i, ok)
	}
}

func TestTailscalePeers(t *testing.T) {
	got := parsePeers([]byte(`{"Self":{"TailscaleIPs":["100.64.0.1"],"Online":true},"Peer":{
		"a":{"Online":true,"TailscaleIPs":["fd7a:115c:a1e0::2","100.64.0.2"]},
		"b":{"Online":false,"TailscaleIPs":["100.64.0.3"]},
		"c":{"Online":true,"TailscaleIPs":["8.8.8.8"]}}}`))
	if len(got) != 1 || got[0].String() != "100.64.0.2" {
		t.Errorf("peers = %v", got)
	}
	t.Setenv("BOXHERD_PEERS", "")
	if got := TailscalePeers(context.Background()); len(got) != 0 {
		t.Errorf("peers = %v", got)
	}
}

func TestSubnetAndBroadcast(t *testing.T) {
	n := Network{LAN: []netip.Prefix{netip.MustParsePrefix("192.168.7.20/24")}}
	if p, ok := n.Subnet(netip.MustParseAddr("::ffff:192.168.7.20")); !ok || p.String() != "192.168.7.0/24" {
		t.Errorf("subnet %v %v", p, ok)
	}
	for _, a := range []string{"100.64.0.2", "192.168.7.21", "127.0.0.1"} {
		if _, ok := n.Subnet(netip.MustParseAddr(a)); ok {
			t.Errorf("%s counted as local", a)
		}
	}
	if b, ok := broadcast(n.LAN[0]); !ok || b.String() != "192.168.7.255" {
		t.Errorf("broadcast %v", b)
	}
	t.Setenv("BOXHERD_ADDRS", "127.0.0.1")
	t.Setenv("BOXHERD_LAN", "")
	t.Setenv("BOXHERD_DISCOVERY_PORT", "0")
	if got := Local(); len(got.LAN) != 0 || got.Port != 0 || len(got.Tailscale) != 1 {
		t.Errorf("Local = %+v", got)
	}
}

func TestTarget(t *testing.T) {
	for in, want := range map[string]string{
		"100.64.0.2": "100.64.0.2:47771", "fd7a::1": "[fd7a::1]:47771", "10.0.0.1:99": "10.0.0.1:99",
		"studio.local": "studio.local:47771", "studio.tail.ts.net:5": "studio.tail.ts.net:5",
		"bh1.abc": "", "nonsense": "", "a b.local": "", "studio.local:0": "", "": "", "-x.local": "",
	} {
		if got, ok := Target(in, Port); got != want || ok != (want != "") {
			t.Errorf("Target(%q) = %q, %v", in, got, ok)
		}
	}
}

// The clock that stands still while a Mac sleeps must not keep it findable.
func TestSwitchesOffByTheWallClock(t *testing.T) {
	asleep := func(h *host) {
		h.mu.Lock()
		defer h.mu.Unlock()
		h.Expires = time.Now().Add(-time.Second).Round(0)
	}
	t.Run("by itself", func(t *testing.T) {
		h := listen(t, func(o *Options) { o.tick = 10 * time.Millisecond })
		asleep(h)
		select {
		case <-h.Done():
		case <-time.After(5 * time.Second):
			t.Fatal("still on")
		}
	})
	t.Run("before taking a connection", func(t *testing.T) {
		h := listen(t, func(o *Options) { o.tick = time.Hour })
		asleep(h)
		if h.Listening() {
			t.Error("says it is listening")
		}
		if o, err := Ask(context.Background(), h.address, "late"); err == nil {
			o.Close()
			t.Error("took a request after its time")
		}
		if len(h.Requests()) != 0 {
			t.Error("a request after its time")
		}
	})
}

func TestScanDropsAnswersFromOutsideTheSubnet(t *testing.T) {
	h := listen(t, nil)
	target := []netip.AddrPort{netip.MustParseAddrPort(h.address)}
	for subnet, want := range map[string]int{"127.0.0.0/8": 1, "10.1.2.0/24": 0} {
		var found []Found
		probeUDP(context.Background(), netip.MustParseAddr("127.0.0.1"), netip.MustParsePrefix(subnet), target,
			500*time.Millisecond, func(f Found) { found = append(found, f) })
		if len(found) != want {
			t.Errorf("subnet %s: %d answers, want %d", subnet, len(found), want)
		}
	}
}

func TestMergeKeepsLocalAddressesApart(t *testing.T) {
	f := func(addr string, ts bool) Found {
		return Found{Info: Info{Name: "mac", HostID: "h-a", Version: "1"}, Addr: addr, Port: Port, Tailscale: ts}
	}
	addrs := func(in ...Found) (out []string) {
		for _, f := range merge(in, "") {
			out = append(out, f.Addr)
		}
		return out
	}
	// Somebody answering with the real host's ID does not take its place.
	if got := addrs(f("192.168.1.66", false), f("192.168.1.5", false)); !slices.Equal(got, []string{"192.168.1.5", "192.168.1.66"}) {
		t.Errorf("two local: %v", got)
	}
	if got := addrs(f("192.168.1.5", false), f("100.64.0.5", true)); !slices.Equal(got, []string{"100.64.0.5"}) {
		t.Errorf("a pair: %v", got)
	}
	// With two local ones it cannot tell which belongs to the Tailscale one.
	got := addrs(f("192.168.1.66", false), f("100.64.0.5", true), f("192.168.1.5", false))
	if !slices.Equal(got, []string{"100.64.0.5", "192.168.1.5", "192.168.1.66"}) {
		t.Errorf("three: %v", got)
	}
	if got := addrs(f("192.168.1.5", false), f("192.168.1.5", false)); len(got) != 1 {
		t.Errorf("the same answer twice: %v", got)
	}
}

func TestOwnerHearsThatTheBudgetIsSpent(t *testing.T) {
	l := &Listener{ctx: context.Background(), exchanges: map[netip.Addr]int{}, changed: make(chan struct{}, 1)}
	source := netip.MustParseAddr("10.0.0.1")
	for i := range maxPerSource {
		if l.reserve(source) != "" || l.Exhausted() {
			t.Fatalf("exchange %d", i)
		}
	}
	// Being busy with a pending request is not the budget.
	busy := &Listener{ctx: context.Background(), exchanges: map[netip.Addr]int{}, changed: make(chan struct{}, 1)}
	busy.requests = []*pending{{Request: Request{Addr: source.String(), State: Waiting}}}
	if busy.reserve(source) != "host_busy" || busy.Exhausted() {
		t.Error("a pending request counted as the budget")
	}
	if l.reserve(source) != "host_busy" || !l.Exhausted() {
		t.Error("the owner is not told")
	}
	select {
	case <-l.Changed():
	default:
		t.Error("no change announced")
	}
}
