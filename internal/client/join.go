package client

import (
	"context"
	"crypto/hmac"
	"encoding/json"
	"net"
	"os"
	"os/exec"
	"os/user"
	"runtime"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"

	"boxherd/internal/core"
)

// JoinOptions drives Join. The callbacks let the CLI and the UI show progress.
type JoinOptions struct {
	Invite string
	Alias  string
	// Stage reports progress: connecting, enabling_ssh, manual_ssh, verifying, service.
	Stage func(stage string)
	// Elevate runs a shell command with administrator rights.
	Elevate func(ctx context.Context, command string) error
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

func authorizedLine(h core.HostHello) (string, error) {
	k, _, _, _, err := ssh.ParseAuthorizedKey([]byte(h.PublicKey))
	if err != nil {
		return "", core.E("bad_pairing")
	}
	for _, a := range h.Addrs {
		if net.ParseIP(a) == nil {
			return "", core.E("bad_pairing")
		}
	}
	return `from="` + strings.Join(h.Addrs, ",") + `",restrict,pty ` +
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
func OwnInvite(inv core.Invite) bool {
	b, err := os.ReadFile(core.Path("id_ed25519"))
	if err != nil {
		return false
	}
	key, err := ssh.ParsePrivateKey(b)
	return err == nil && ssh.FingerprintSHA256(key.PublicKey()) == inv.Fingerprint
}

// Join pairs this machine with the host that made the invite. Nothing on the
// system changes until the host has proved that it knows the secret. Cancelling
// ctx undoes what was changed.
func Join(ctx context.Context, o JoinOptions) (result *JoinResult, err error) {
	// A cancelled join fails in whatever it was doing; report the cause.
	defer func() {
		if err != nil && ctx.Err() != nil {
			err = core.E("cancelled")
		}
	}()
	inv, err := core.ParseInvite(o.Invite)
	if err != nil {
		return nil, err
	}
	if time.Now().Unix() > inv.Expires {
		return nil, core.E("invite_expired")
	}
	if o.Stage == nil {
		o.Stage = func(string) {}
	}
	if OwnInvite(inv) {
		return nil, core.E("own_invite")
	}
	cfg := core.LoadConfig()
	if o.Alias == "" {
		name, _ := os.Hostname()
		name, _, _ = strings.Cut(name, ".")
		o.Alias = core.Slug(name)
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
	enc, dec := json.NewEncoder(conn), json.NewDecoder(conn)

	nonceC := []byte(core.RandomHex(16))
	var hello core.PairMsg
	if err := enc.Encode(core.PairMsg{Nonce: nonceC}); err != nil {
		return nil, core.E("invite_closed")
	}
	if err := dec.Decode(&hello); err != nil {
		return nil, core.E("invite_closed")
	}
	if !hmac.Equal(hello.MAC, core.MAC(inv.Secret, []byte("host"), nonceC, hello.Nonce, hello.Body)) {
		return nil, core.E("bad_pairing")
	}
	var host core.HostHello
	if json.Unmarshal(hello.Body, &host) != nil {
		return nil, core.E("bad_pairing")
	}
	pub, _, _, _, err := ssh.ParseAuthorizedKey([]byte(host.PublicKey))
	if err != nil || ssh.FingerprintSHA256(pub) != inv.Fingerprint || !core.ValidName(host.HostID) {
		return nil, core.E("bad_pairing")
	}
	if cfg.IsClient() && cfg.Paired.HostID != host.HostID {
		return nil, core.E("already_paired", "host", cfg.Paired.Host)
	}
	line, err := authorizedLine(host)
	if err != nil {
		return nil, err
	}

	if err := enableSSH(ctx, o); err != nil {
		return nil, err
	}
	keys, err := waitHostKeys(ctx, hostKeyWait)
	if err != nil {
		return nil, err
	}
	if err := core.SetAuthorizedKey(core.AuthorizedKeysPath(), "boxherd:"+host.HostID, line); err != nil {
		return nil, err
	}
	previous := cfg.Paired
	current := core.Pairing{HostID: host.HostID, Host: hostAddr, Alias: o.Alias}
	if err := savePairing(&current); err != nil {
		return nil, err
	}
	undo := func() {
		if previous == nil { // an earlier pairing with this host keeps its key
			_ = core.SetAuthorizedKey(core.AuthorizedKeysPath(), "boxherd:"+host.HostID, "")
		}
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
		MemoryGB: memoryGB(), User: u.Username, Alias: o.Alias, Exe: exe, SSHPort: sshPort()})
	var done core.PairMsg
	err = enc.Encode(core.PairMsg{Body: body, MAC: core.MAC(inv.Secret, []byte("client"), nonceC, hello.Nonce, body)})
	if err == nil {
		err = dec.Decode(&done)
	}
	if err != nil {
		undo()
		return nil, core.E("invite_closed")
	}
	var res core.PairResult
	if !hmac.Equal(done.MAC, core.MAC(inv.Secret, []byte("result"), nonceC, hello.Nonce, done.Body)) || json.Unmarshal(done.Body, &res) != nil {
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
	out := &JoinResult{Alias: res.Alias, Host: hostAddr}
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
