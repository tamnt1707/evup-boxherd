package pairing

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"net"
	"net/netip"
	"strconv"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"

	"boxherd/internal/core"
)

// RequestTTL is how long a request to join waits for both people.
const RequestTTL = 2 * time.Minute

// Offer is the client's end of a key exchange with a host: a code to compare,
// then the connection to pair over.
type Offer struct {
	Code    string
	Host    Info
	HostKey ssh.PublicKey // the host's SSH key, as bound into the code
	Secret  []byte
	Addr    netip.Addr // of the host, as dialled
	Local   netip.Addr // of this machine on that connection

	conn net.Conn
	w    *wire
	done chan struct{}
	once sync.Once
}

// Send writes one message of the pairing exchange.
func (o *Offer) Send(m core.PairMsg) error { return o.w.enc.Encode(m) }

// Messages delivers what the host sends; it closes when the connection ends.
func (o *Offer) Messages() <-chan core.PairMsg { return o.w.msgs }

// SetDeadline bounds the connection, as pairing takes longer than the exchange.
func (o *Offer) SetDeadline(t time.Time) { _ = o.conn.SetDeadline(t) }

// Close ends the connection; it is safe to call more than once.
func (o *Offer) Close() {
	o.once.Do(func() {
		close(o.done)
		_ = o.conn.Close()
	})
}

// HostError turns a refusal from the host into an error. Only known codes are
// taken: nothing else the host says is shown.
func HostError(code string) error {
	switch code {
	case "request_rejected", "request_expired", "host_busy":
		return core.E(code)
	}
	return core.E("bad_pairing")
}

func dial(ctx context.Context, address string, timeout time.Duration) (net.Conn, error) {
	d := net.Dialer{Timeout: timeout}
	return d.DialContext(ctx, "tcp", address)
}

// Ask exchanges keys with the host listening at address. name is how this
// machine calls itself to the host's owner.
func Ask(ctx context.Context, address, name string) (offer *Offer, err error) {
	conn, err := dial(ctx, address, 8*time.Second)
	if err != nil {
		return nil, core.E("host_not_listening", "addr", address)
	}
	defer func() {
		if err != nil {
			_ = conn.Close()
		}
	}()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	_ = conn.SetDeadline(time.Now().Add(RequestTTL + 10*time.Second))

	key, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, nonceSize)
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	name = CleanName(name)
	pub := key.PublicKey().Bytes()
	commit := commitment(pub, nonce, name)
	w := newWire(conn)
	if w.enc.Encode(message{Type: "join", Name: name, Commit: commit}) != nil {
		return nil, core.E("host_closed")
	}
	var answer message
	if w.dec.Decode(&answer) != nil {
		return nil, core.E("host_closed")
	}
	if answer.Error != "" {
		return nil, HostError(answer.Error)
	}
	if answer.Info == nil || len(answer.Nonce) != nonceSize {
		return nil, core.E("bad_pairing")
	}
	// The transcript holds what was sent; only what is shown is cleaned.
	info, ok := answer.Info.clean()
	if !ok {
		return nil, core.E("bad_pairing")
	}
	hostKey, _, _, _, err := ssh.ParseAuthorizedKey([]byte(answer.HostKey))
	if err != nil {
		return nil, core.E("bad_pairing")
	}
	secret, code, err := derive(key, answer.Key, transcript{
		name: name, commit: commit, info: *answer.Info, hostKey: answer.Key, hostNonce: answer.Nonce,
		sshKey: answer.HostKey, clientKey: pub, clientNonce: nonce,
	})
	if err != nil {
		return nil, err
	}
	if w.enc.Encode(message{Key: pub, Nonce: nonce}) != nil {
		return nil, core.E("host_closed")
	}
	o := &Offer{Code: code, Host: info, HostKey: hostKey, Secret: secret, Addr: addrOf(conn.RemoteAddr()),
		Local: addrOf(conn.LocalAddr()), conn: conn, w: w, done: make(chan struct{})}
	w.stream(o.done)
	return o, nil
}

func addrOf(a net.Addr) netip.Addr {
	p, err := netip.ParseAddrPort(a.String())
	if err != nil {
		return netip.Addr{}
	}
	return p.Addr().Unmap()
}

// Address joins a host address with the discovery port.
func Address(host string, port int) string { return net.JoinHostPort(host, strconv.Itoa(port)) }
