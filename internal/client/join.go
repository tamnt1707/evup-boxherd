package client

import (
	"bytes"
	"context"
	"crypto/hmac"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"os/user"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"

	"boxherd/internal/core"
	"boxherd/internal/pairing"
)

// JoinOptions drives Join. The callbacks let the CLI and the UI show progress.
type JoinOptions struct {
	// Invite, or Address (host:port) of a host that lets itself be found.
	Invite  string
	Address string
	Alias   string
	// Confirm asks the person whether the host shows the same code. It is
	// required with Address, and returns when ctx ends.
	Confirm func(ctx context.Context, c Compare) error
	// Stage reports progress: connecting, compare, waiting_approval,
	// enabling_ssh, manual_ssh, verifying, service.
	Stage func(stage string)
	// Elevate runs a shell command with administrator rights.
	Elevate func(ctx context.Context, command string) error
}

// Compare is what a person checks before joining a host found on the network.
type Compare struct {
	Code string `json:"code"`
	Host string `json:"host"` // its name, as it calls itself
	Addr string `json:"addr"`
}

// JoinResult reports a finished pairing.
type JoinResult struct {
	Alias   string      `json:"alias"`
	Host    string      `json:"host"`
	Warning *core.Error `json:"warning,omitempty"`
}

func sshPort() int {
	if p, err := strconv.Atoi(os.Getenv("BOXHERD_SSH_PORT")); err == nil {
		return p
	}
	return 22
}

func sshListening() bool {
	c, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(sshPort())), time.Second)
	if err != nil {
		return false
	}
	c.Close()
	return true
}

// SSHCommand is the command that turns the SSH server on, or "" when it is on.
func SSHCommand() (string, error) {
	if sshListening() {
		return "", nil
	}
	if runtime.GOOS == "darwin" {
		return "systemsetup -f -setremotelogin on", nil
	}
	if _, err := exec.LookPath("sshd"); err != nil {
		if _, err := os.Stat("/usr/sbin/sshd"); err != nil {
			return "", core.E("sshd_missing")
		}
	}
	// The unit is "ssh" on Debian and Ubuntu, "sshd" elsewhere.
	return "systemctl enable --now ssh 2>/dev/null || systemctl enable --now sshd", nil
}

func waitSSH(ctx context.Context, d time.Duration) bool {
	for end := time.Now().Add(d); ; {
		if sshListening() {
			return true
		}
		if time.Now().After(end) || ctx.Err() != nil {
			return false
		}
		time.Sleep(time.Second)
	}
}

func enableSSH(ctx context.Context, o JoinOptions) error {
	command, err := SSHCommand()
	if err != nil || command == "" {
		return err
	}
	o.Stage("enabling_ssh")
	if o.Elevate != nil && o.Elevate(ctx, command) == nil && waitSSH(ctx, 10*time.Second) {
		return nil
	}
	// macOS can refuse without Full Disk Access: ask the person to do it.
	o.Stage("manual_ssh")
	if waitSSH(ctx, 3*time.Minute) {
		return nil
	}
	return core.E("ssh_not_enabled")
}

func hostKeys() ([]string, error) {
	dir := os.Getenv("BOXHERD_HOSTKEY_DIR")
	if dir == "" {
		dir = "/etc/ssh"
	}
	var out []string
	for _, t := range []string{"ed25519", "ecdsa", "rsa"} {
		b, err := os.ReadFile(dir + "/ssh_host_" + t + "_key.pub")
		if err != nil {
			continue
		}
		if k, _, _, _, err := ssh.ParseAuthorizedKey(b); err == nil {
			out = append(out, strings.TrimSpace(string(ssh.MarshalAuthorizedKey(k))))
		}
	}
	if len(out) == 0 {
		return nil, core.E("no_host_key", "path", dir)
	}
	return out, nil
}

// hostKeyWait allows for an SSH server that has only just been turned on:
// macOS creates its host keys when it first starts.
const hostKeyWait = 30 * time.Second

func waitHostKeys(ctx context.Context, d time.Duration) ([]string, error) {
	for end := time.Now().Add(d); ; {
		keys, err := hostKeys()
		if err == nil || time.Now().After(end) {
			return keys, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
	}
}

// authorizedLine lets the host's key in from its addresses and, when a subnet
// is given, from that subnet of the local network this machine is in.
func authorizedLine(h core.HostHello, subnet netip.Prefix) (string, error) {
	k, _, _, _, err := ssh.ParseAuthorizedKey([]byte(h.PublicKey))
	if err != nil {
		return "", core.E("bad_pairing")
	}
	from := slices.Clone(h.Addrs)
	for _, a := range from {
		if net.ParseIP(a) == nil {
			return "", core.E("bad_pairing")
		}
	}
	// The subnet is this machine's own: a range is never taken from the host.
	if subnet.IsValid() {
		from = append(from, subnet.String())
	}
	if len(from) == 0 {
		return "", core.E("bad_pairing")
	}
	return `from="` + strings.Join(from, ",") + `",restrict,pty ` +
		strings.TrimSpace(string(ssh.MarshalAuthorizedKey(k))) + " boxherd:" + h.HostID, nil
}

// savePairing writes the pairing over the configuration as it is now: the
// rest, such as the language, can change while a join is under way.
func savePairing(p *core.Pairing) error {
	c := core.LoadConfig()
	c.Paired = p
	return c.Save()
}

// OwnInvite reports whether this machine made the invite: it names the key of
// the machine that did.
func OwnInvite(inv core.Invite) bool { return ownKey(inv.Fingerprint) }

// ownKey reports whether fingerprint is that of this machine's own host key.
func ownKey(fingerprint string) bool {
	b, err := os.ReadFile(core.Path("id_ed25519"))
	if err != nil {
		return false
	}
	key, err := ssh.ParsePrivateKey(b)
	return err == nil && ssh.FingerprintSHA256(key.PublicKey()) == fingerprint
}

// link is a connection to a host that this machine may pair over, however the
// two came to share the secret.
type link struct {
	secret      []byte
	fingerprint string       // of the SSH key the host must present
	hostID      string       // the host ID it must present; "" for any
	addr        string       // of the host
	subnet      netip.Prefix // set when the pairing goes over the local network
	nonce       []byte
	proof       []byte // of the confirmation, with a found host
	closed      string // error code when the connection ends early
	send        func(core.PairMsg) error
	receive     func() (core.PairMsg, error)
	// accepted runs once the host has answered, before anything changes.
	accepted func()
}

// Join pairs this machine with a host: the one that made the invite, or one
// found on the network. Nothing on the system changes until the host has proved
// that it knows the secret, which for a found host also means both people
// confirmed. Cancelling ctx undoes what was changed.
func Join(ctx context.Context, o JoinOptions) (result *JoinResult, err error) {
	// A cancelled join fails in whatever it was doing; report the cause.
	defer func() {
		if err != nil && ctx.Err() != nil {
			err = core.E("cancelled")
		}
	}()
	if o.Stage == nil {
		o.Stage = func(string) {}
	}
	if o.Alias == "" {
		o.Alias = core.Slug(core.ComputerName())
	}
	if o.Address != "" {
		return joinFound(ctx, o)
	}
	return joinInvite(ctx, o)
}

func joinInvite(ctx context.Context, o JoinOptions) (*JoinResult, error) {
	inv, err := core.ParseInvite(o.Invite)
	if err != nil {
		return nil, err
	}
	if time.Now().Unix() > inv.Expires {
		return nil, core.E("invite_expired")
	}
	if OwnInvite(inv) {
		return nil, core.E("own_invite")
	}
	if !core.ValidName(o.Alias) {
		return nil, core.E("bad_name", "name", o.Alias)
	}

	o.Stage("connecting")
	var conn net.Conn
	var hostAddr string
	for _, a := range inv.Addrs {
		d := net.Dialer{Timeout: 8 * time.Second}
		if conn, err = d.DialContext(ctx, "tcp", net.JoinHostPort(a, strconv.Itoa(inv.Port))); err == nil {
			hostAddr = a
			break
		}
	}
	if conn == nil {
		return nil, core.E("host_unreachable", "addr", strings.Join(inv.Addrs, ", "), "detail", err.Error())
	}
	defer conn.Close()
	// Cancelling must interrupt a read, so that the changes made so far are undone.
	defer context.AfterFunc(ctx, func() { _ = conn.Close() })()
	_ = conn.SetDeadline(time.Now().Add(10 * time.Minute))
	// Without Tailscale here, the host's SSH may arrive from somewhere else on
	// the local network than the addresses it names: a gateway, or its address
	// there. So its key is also let in from that network's subnet.
	var subnet netip.Prefix
	if !HasTailscale() {
		local, _ := netip.ParseAddrPort(conn.LocalAddr().String())
		subnet, _ = pairing.Local().Subnet(local.Addr())
	}
	enc, dec := json.NewEncoder(conn), json.NewDecoder(io.LimitReader(conn, 64<<10))
	return pair(ctx, o, link{
		secret: inv.Secret, fingerprint: inv.Fingerprint, addr: hostAddr, subnet: subnet, nonce: []byte(core.RandomHex(16)),
		closed: "invite_closed",
		send:   func(m core.PairMsg) error { return enc.Encode(m) },
		receive: func() (m core.PairMsg, err error) {
			return m, dec.Decode(&m)
		},
	})
}

// HasTailscale reports whether this machine has a Tailscale address.
func HasTailscale() bool {
	_, err := core.TailscaleAddrs()
	return err == nil
}

// joinFound exchanges keys with a host on the network, has the person compare
// the code, and pairs.
func joinFound(ctx context.Context, o JoinOptions) (*JoinResult, error) {
	if !core.ValidName(o.Alias) {
		return nil, core.E("bad_name", "name", o.Alias)
	}
	if o.Confirm == nil {
		return nil, core.E("confirm_required")
	}
	o.Stage("connecting")
	offer, err := pairing.Ask(ctx, o.Address, core.ComputerName())
	if err != nil {
		return nil, err
	}
	defer offer.Close()
	// Cancelling must interrupt a wait, so that the changes made so far are undone.
	defer context.AfterFunc(ctx, offer.Close)()

	fingerprint := ssh.FingerprintSHA256(offer.HostKey)
	if ownKey(fingerprint) {
		return nil, core.E("own_host")
	}
	if err := checkPaired(core.LoadConfig(), offer.Host.HostID, offer.HostKey); err != nil {
		return nil, err
	}

	o.Stage("compare")
	if err := compare(ctx, o, offer); err != nil {
		return nil, err
	}
	offer.SetDeadline(time.Now().Add(pairing.RequestTTL))

	nonce := []byte(core.RandomHex(16))
	subnet, _ := pairing.Local().Subnet(offer.Local)
	o.Stage("waiting_approval")
	return pair(ctx, o, link{
		secret: offer.Secret, fingerprint: fingerprint, hostID: offer.Host.HostID, addr: offer.Addr.String(),
		subnet: subnet, nonce: nonce, proof: pairing.ConfirmMAC(offer.Secret, nonce), closed: "host_closed",
		send: offer.Send,
		receive: func() (core.PairMsg, error) {
			m, ok := <-offer.Messages()
			switch {
			case !ok:
				return m, core.E("host_closed")
			case m.Error != "":
				return m, pairing.HostError(m.Error)
			}
			return m, nil
		},
		accepted: func() { offer.SetDeadline(time.Now().Add(10 * time.Minute)) },
	})
}

// compare waits for the person's answer, unless the host ends the request first.
func compare(ctx context.Context, o JoinOptions, offer *pairing.Offer) error {
	ctx, cancel := context.WithTimeout(ctx, pairing.RequestTTL)
	defer cancel()
	answer := make(chan error, 1)
	go func() {
		answer <- o.Confirm(ctx, Compare{Code: offer.Code, Host: offer.Host.Name, Addr: offer.Addr.String()})
	}()
	select {
	case err := <-answer:
		if err == nil && ctx.Err() != nil {
			return core.E("request_expired")
		}
		return err
	case m, ok := <-offer.Messages(): // it sends nothing before the confirmation
		if !ok {
			return core.E("host_closed")
		}
		return pairing.HostError(m.Error)
	case <-ctx.Done():
		return core.E("request_expired")
	}
}

// checkPaired refuses to replace the host above with another one, or with one
// that claims to be it but holds a different key.
func checkPaired(cfg core.Config, hostID string, key ssh.PublicKey) error {
	if !cfg.IsClient() {
		return nil
	}
	if cfg.Paired.HostID != hostID {
		return core.E("already_paired", "host", cfg.Paired.Host)
	}
	lines, err := core.AuthorizedKeyLines(core.AuthorizedKeysPath(), "boxherd:"+hostID)
	if err != nil {
		return err
	}
	for _, line := range lines {
		old, _, _, _, err := ssh.ParseAuthorizedKey([]byte(line))
		if err != nil || !bytes.Equal(old.Marshal(), key.Marshal()) {
			return core.E("already_paired", "host", cfg.Paired.Host)
		}
	}
	return nil
}

// pair runs the client's side of the pairing exchange and makes the changes.
func pair(ctx context.Context, o JoinOptions, l link) (*JoinResult, error) {
	cfg := core.LoadConfig()
	if err := l.send(core.PairMsg{Nonce: l.nonce, MAC: l.proof}); err != nil {
		return nil, core.E(l.closed)
	}
	// A refusal from a found host says why; anything else is a lost connection.
	receive := func() (core.PairMsg, error) {
		m, err := l.receive()
		var known *core.Error
		if err != nil && !errors.As(err, &known) {
			err = core.E(l.closed)
		}
		return m, err
	}
	hello, err := receive()
	if err != nil {
		return nil, err
	}
	if !hmac.Equal(hello.MAC, core.MAC(l.secret, []byte("host"), l.nonce, hello.Nonce, hello.Body)) {
		return nil, core.E("bad_pairing")
	}
	var host core.HostHello
	if json.Unmarshal(hello.Body, &host) != nil {
		return nil, core.E("bad_pairing")
	}
	pub, _, _, _, err := ssh.ParseAuthorizedKey([]byte(host.PublicKey))
	if err != nil || ssh.FingerprintSHA256(pub) != l.fingerprint || !core.ValidName(host.HostID) ||
		l.hostID != "" && host.HostID != l.hostID {
		return nil, core.E("bad_pairing")
	}
	if cfg.IsClient() && cfg.Paired.HostID != host.HostID {
		return nil, core.E("already_paired", "host", cfg.Paired.Host)
	}
	line, err := authorizedLine(host, l.subnet)
	if err != nil {
		return nil, err
	}
	if l.accepted != nil {
		l.accepted()
	}

	if err := enableSSH(ctx, o); err != nil {
		return nil, err
	}
	keys, err := waitHostKeys(ctx, hostKeyWait)
	if err != nil {
		return nil, err
	}
	marker := "boxherd:" + host.HostID
	before, err := core.AuthorizedKeyLines(core.AuthorizedKeysPath(), marker)
	if err != nil {
		return nil, err
	}
	if err := core.SetAuthorizedKey(core.AuthorizedKeysPath(), marker, line); err != nil {
		return nil, err
	}
	previous := cfg.Paired
	current := core.Pairing{HostID: host.HostID, Host: l.addr, Alias: o.Alias}
	if err := savePairing(&current); err != nil {
		return nil, err
	}
	undo := func() { // an earlier pairing with this host gets its line back
		_ = core.SetAuthorizedKey(core.AuthorizedKeysPath(), marker, strings.Join(before, "\n"))
		_ = savePairing(previous)
	}

	o.Stage("verifying")
	u, err := user.Current()
	if err != nil {
		undo()
		return nil, err
	}
	exe, err := os.Executable()
	if err != nil {
		undo()
		return nil, err
	}
	body, _ := json.Marshal(core.ClientHello{HostKeys: keys, OS: runtime.GOOS, Arch: runtime.GOARCH,
		MemoryGB: memoryGB(), User: u.Username, Alias: o.Alias, Exe: exe, SSHPort: sshPort(), LocalName: core.ComputerName()})
	var done core.PairMsg
	err = l.send(core.PairMsg{Body: body, MAC: core.MAC(l.secret, []byte("client"), l.nonce, hello.Nonce, body)})
	if err == nil {
		done, err = receive()
	}
	if err != nil {
		undo()
		return nil, core.E(l.closed)
	}
	var res core.PairResult
	if !hmac.Equal(done.MAC, core.MAC(l.secret, []byte("result"), l.nonce, hello.Nonce, done.Body)) || json.Unmarshal(done.Body, &res) != nil {
		undo()
		return nil, core.E("bad_pairing")
	}
	if res.Error != nil {
		undo()
		return nil, res.Error
	}
	current.Alias = res.Alias
	if err := savePairing(&current); err != nil {
		return nil, err
	}

	o.Stage("service")
	out := &JoinResult{Alias: res.Alias, Host: l.addr}
	err = InstallService()
	if err != nil {
		out.Warning = core.AsError(err)
	}
	if ServiceEnabled() && (err == nil || out.Warning.Code == "linger_failed") {
		if problem := checkAwake(); problem != "" {
			out.Warning = core.E("awake_refused", "detail", problem)
		}
	}
	return out, nil
}

// Scan looks for hosts that let themselves be found, over Tailscale and on the
// local network. This machine's own host is left out.
func Scan(ctx context.Context) []pairing.Found {
	return pairing.Scan(ctx, pairing.ScanOptions{Network: pairing.Local(), Peers: pairing.TailscalePeers(ctx),
		SkipID: core.LoadConfig().HostID})
}

// Leave removes the host's key, the token received from it and the background
// service. It works without the host, and leaves alone what this machine holds
// as a host itself.
func Leave() error {
	cfg := core.LoadConfig()
	if !cfg.IsClient() {
		return core.E("not_paired")
	}
	for _, j := range runningJobs() {
		_, _ = StopJob(j.Name)
	}
	if err := core.SetAuthorizedKey(core.AuthorizedKeysPath(), "boxherd:"+cfg.Paired.HostID, ""); err != nil {
		return err
	}
	if err := ClearToken(); err != nil {
		return err
	}
	RemoveService()
	if err := forgetRejectedLogin(); err != nil {
		return err
	}
	return savePairing(nil)
}
