package host

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"encoding/json"
	"io"
	"net"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode"

	"golang.org/x/crypto/ssh"

	"boxherd/internal/core"
)

var (
	userRE = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9._-]*\$?$`)
	archRE = regexp.MustCompile(`^[a-z0-9_]{1,16}$`)
)

func hasControl(s string) bool { return strings.ContainsFunc(s, unicode.IsControl) }

// InviteTTL is how long an invite stays valid, unless a shorter time is asked for.
const InviteTTL = 10 * time.Minute

// maxFailures is how many wrong proofs one address may send before it is
// ignored. The invite stays open: a stranger must not be able to close it.
const maxFailures = 5

// Invitation is an active invite with its pairing listener.
type Invitation struct {
	Code    string    `json:"invite"`
	Expires time.Time `json:"expires"`

	cancel    context.CancelFunc
	done      chan struct{}
	mu        sync.Mutex
	listeners []net.Listener
	used      bool
	failures  map[string]int // wrong proofs by source address
	alias     string
	err       error
}

// Wait blocks until a machine pairs or the invite ends, and returns its alias.
func (i *Invitation) Wait() (string, error) {
	<-i.done
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.alias, i.err
}

// State returns the outcome without blocking; finished is false while waiting.
func (i *Invitation) State() (finished bool, alias string, err error) {
	select {
	case <-i.done:
		alias, err = i.Wait()
		return true, alias, err
	default:
		return false, "", nil
	}
}

// Cancel closes the invite.
func (i *Invitation) Cancel() { i.cancel() }

// Invite creates a single-use invite that stays valid for InviteTTL.
func (h *Host) Invite(ctx context.Context) (*Invitation, error) {
	return h.InviteFor(ctx, InviteTTL)
}

// InviteFor creates a single-use invite and listens for it on the Tailscale
// addresses only, for as long as it is active.
func (h *Host) InviteFor(ctx context.Context, ttl time.Duration) (*Invitation, error) {
	s, err := signer()
	if err != nil {
		return nil, err
	}
	addrs, err := core.TailscaleAddrs()
	if err != nil {
		return nil, err
	}
	first, err := net.Listen("tcp", net.JoinHostPort(addrs[0], "0"))
	if err != nil {
		return nil, core.E("listen_failed", "detail", err.Error())
	}
	port := first.Addr().(*net.TCPAddr).Port
	listeners := []net.Listener{first}
	for _, a := range addrs[1:] {
		if l, err := net.Listen("tcp", net.JoinHostPort(a, itoa(port))); err == nil {
			listeners = append(listeners, l)
		}
	}
	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		return nil, err
	}
	expires := time.Now().Add(ttl)
	inv := core.Invite{Addrs: addrs, Port: port, Secret: secret, Fingerprint: ssh.FingerprintSHA256(s.PublicKey()), Expires: expires.Unix()}
	ctx, cancel := context.WithDeadline(ctx, expires)
	i := &Invitation{failures: map[string]int{}, Code: inv.Encode(), Expires: expires, cancel: cancel, done: make(chan struct{}), listeners: listeners}

	var wg sync.WaitGroup
	for _, l := range listeners {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				conn, err := l.Accept()
				if err != nil {
					return
				}
				wg.Add(1)
				go func() {
					defer wg.Done()
					h.handlePair(ctx, i, conn, secret, s, addrs)
				}()
			}
		}()
	}
	audit("invite", "", "expires "+expires.UTC().Format(time.RFC3339))
	go func() {
		<-ctx.Done()
		i.closeListeners()
		wg.Wait()
		i.mu.Lock()
		if i.alias == "" && i.err == nil {
			i.err = core.E("invite_expired")
			if ctx.Err() == context.Canceled {
				i.err = core.E("invite_cancelled")
			}
		}
		i.mu.Unlock()
		close(i.done)
	}()
	return i, nil
}

func (i *Invitation) closeListeners() {
	i.mu.Lock()
	defer i.mu.Unlock()
	for _, l := range i.listeners {
		l.Close()
	}
}

func (h *Host) handlePair(ctx context.Context, i *Invitation, conn net.Conn, secret []byte, s ssh.Signer, addrs []string) {
	defer conn.Close()
	source, _, _ := net.SplitHostPort(conn.RemoteAddr().String())
	if i.blocked(source) {
		return
	}
	_ = conn.SetDeadline(time.Now().Add(10 * time.Minute))
	stop := context.AfterFunc(ctx, func() {
		i.mu.Lock()
		used := i.used
		i.mu.Unlock()
		if !used {
			conn.Close()
		}
	})
	defer stop()
	enc, dec := json.NewEncoder(conn), json.NewDecoder(io.LimitReader(conn, 64<<10))
	var first core.PairMsg
	if dec.Decode(&first) != nil || len(first.Nonce) < 16 {
		return
	}
	done, alias, err := h.exchange(exchange{
		secret: secret, key: s, addrs: addrs, first: first,
		send: func(m core.PairMsg) error { return enc.Encode(m) },
		receive: func() (m core.PairMsg, ok bool) {
			return m, dec.Decode(&m) == nil
		},
		wrong: func() { i.fail(source) },
		claim: func() bool {
			i.mu.Lock()
			defer i.mu.Unlock()
			if i.used || time.Now().After(i.Expires) {
				return false
			}
			i.used = true // single use, whatever happens next
			return true
		},
		accept: func(body []byte) (string, error) {
			return h.accept(context.WithoutCancel(ctx), body, func(core.ClientHello) string { return source })
		},
	})
	if !done {
		return
	}
	i.mu.Lock()
	i.alias, i.err = alias, err
	i.mu.Unlock()
	i.cancel()
}

// exchange is the host's side of pairing over one connection, once the client's
// first message has been read. The secret comes from an invite, or from the key
// exchange of a request to join.
type exchange struct {
	secret  []byte
	key     ssh.Signer
	addrs   []string // of the host, for the client's from=
	first   core.PairMsg
	send    func(core.PairMsg) error
	receive func() (core.PairMsg, bool)
	wrong   func()      // a proof that does not hold
	claim   func() bool // false when this pairing may no longer happen
	accept  func(body []byte) (string, error)
}

// exchange reports done when the client proved itself and was answered, with
// the outcome.
func (h *Host) exchange(x exchange) (done bool, alias string, err error) {
	cfg := core.LoadConfig()
	body, _ := json.Marshal(core.HostHello{HostID: cfg.HostID, Addrs: x.addrs,
		PublicKey: strings.TrimSpace(string(ssh.MarshalAuthorizedKey(x.key.PublicKey())))})
	nonce := []byte(core.RandomHex(16))
	if x.send(core.PairMsg{Nonce: nonce, Body: body, MAC: core.MAC(x.secret, []byte("host"), x.first.Nonce, nonce, body)}) != nil {
		return false, "", nil
	}
	msg, ok := x.receive()
	if !ok {
		return false, "", nil
	}
	if !hmac.Equal(msg.MAC, core.MAC(x.secret, []byte("client"), x.first.Nonce, nonce, msg.Body)) {
		x.wrong()
		return false, "", nil
	}
	if !x.claim() {
		return false, "", nil
	}
	alias, err = x.accept(msg.Body)
	res := core.PairResult{Alias: alias}
	if err != nil {
		res = core.PairResult{Error: core.AsError(err)}
	}
	out, _ := json.Marshal(res)
	_ = x.send(core.PairMsg{Body: out, MAC: core.MAC(x.secret, []byte("result"), x.first.Nonce, nonce, out)})
	return true, alias, err
}

func (i *Invitation) blocked(source string) bool {
	i.mu.Lock()
	defer i.mu.Unlock()
	return i.failures[source] >= maxFailures
}

func (i *Invitation) fail(source string) {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.failures[source]++
}

// maxHostKeys bounds the keys a client can make the host try.
const maxHostKeys = 4

// parseClient checks everything a client says about itself: some of it ends up
// in SSH configuration and on the host's screen.
func parseClient(body []byte) (core.ClientHello, []ssh.PublicKey, error) {
	bad := core.E("bad_pairing")
	var c core.ClientHello
	if json.Unmarshal(body, &c) != nil || !userRE.MatchString(c.User) || !core.ValidName(c.Alias) ||
		c.SSHPort < 1 || c.SSHPort > 65535 || !archRE.MatchString(c.Arch) || hasControl(c.Exe) ||
		len(c.HostKeys) == 0 || len(c.HostKeys) > maxHostKeys {
		return c, nil, bad
	}
	if !core.LocalNameLabel.MatchString(c.LocalName) {
		c.LocalName = ""
	}
	if c.OS != "darwin" && c.OS != "linux" {
		return c, nil, core.E("unsupported_os")
	}
	var keys []ssh.PublicKey
	for _, line := range c.HostKeys {
		key, _, _, _, err := ssh.ParseAuthorizedKey([]byte(line))
		if err != nil {
			return c, nil, bad
		}
		keys = append(keys, key)
	}
	return c, keys, nil
}

// accept verifies over SSH that the client is who it claims to be, then records
// it. address says where the host should look for it.
func (h *Host) accept(ctx context.Context, body []byte, address func(core.ClientHello) string) (string, error) {
	c, keys, err := parseClient(body)
	if err != nil {
		return "", err
	}
	addr := address(c)
	// One at a time, so that two machines cannot take the same alias.
	h.pairing.Lock()
	defer h.pairing.Unlock()
	all, err := h.Store.Machines()
	if err != nil {
		return "", err
	}
	id := ssh.FingerprintSHA256(keys[0])
	m := &Machine{ID: id, Alias: c.Alias, Addr: addr, Port: c.SSHPort, User: c.User, OS: c.OS, Arch: c.Arch,
		Exe: c.Exe, Description: describe(c.OS, c.Arch, c.MemoryGB)}
	taken := userSSHHosts()
	for _, old := range all {
		if old.ID == id { // same machine paired again: keep what the owner set up
			m.Alias, m.Description, m.Tags, m.Projects = old.Alias, old.Description, old.Tags, old.Projects
			continue
		}
		taken[old.Alias] = true
	}
	for n, base := 2, m.Alias; taken[m.Alias]; n++ {
		m.Alias = base + "-" + itoa(n)
	}
	report, err := probe(ctx, m, keys)
	if err != nil {
		return "", err
	}
	// The ID comes from the first key the machine lists, which proves nothing: it
	// may be another machine's public key. A recorded machine is only replaced by
	// one that holds the key recorded for it.
	for _, old := range all {
		if old.ID == m.ID && old.HostKey != m.HostKey {
			audit("pairing_refused", old.Alias, addr+" holds another host key")
			return "", core.E("host_key_changed", "name", old.Alias)
		}
	}
	m.LastSeen, m.Report = time.Now().UTC(), report
	if err := h.Store.Put(m); err != nil {
		return "", err
	}
	audit("paired", m.Alias, addr)
	return m.Alias, h.syncSSHConfig()
}

// probe connects to a new client, pinning the first of its reported host keys
// that its SSH server proves to hold.
func probe(ctx context.Context, m *Machine, keys []ssh.PublicKey) (*core.MachineStatus, error) {
	var report core.MachineStatus
	var err error
	for _, key := range keys {
		m.HostKey = strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key)))
		for attempt := 0; attempt < 5; attempt++ {
			if err = Call(ctx, m, "status", struct{}{}, &report); err == nil {
				return &report, nil
			}
			if core.AsError(err).Code != "offline" {
				break
			}
			time.Sleep(time.Second) // the SSH server may only just have started
		}
		if core.AsError(err).Code != "host_key_changed" {
			break
		}
	}
	return nil, err
}

func describe(os, arch string, gb int) string {
	name := map[string]string{"darwin": "macOS", "linux": "Linux"}[os]
	if name == "" {
		name = os
	}
	s := name + " " + arch
	if gb > 0 {
		s += ", " + itoa(gb) + " GB"
	}
	return s
}
