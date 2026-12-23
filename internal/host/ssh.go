package host

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"

	"boxherd/internal/core"
)

func keyPath() string { return core.Path("id_ed25519") }

// signer loads the host key pair, creating it on first use.
func signer() (ssh.Signer, error) {
	b, err := os.ReadFile(keyPath())
	if errors.Is(err, os.ErrNotExist) {
		_, priv, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			return nil, err
		}
		block, err := ssh.MarshalPrivateKey(priv, "boxherd")
		if err != nil {
			return nil, err
		}
		b = pem.EncodeToMemory(block)
		if err := core.WriteFile(keyPath(), b, 0o600); err != nil {
			return nil, err
		}
		s, err := ssh.ParsePrivateKey(b)
		if err != nil {
			return nil, err
		}
		return s, core.WriteFile(keyPath()+".pub", ssh.MarshalAuthorizedKey(s.PublicKey()), 0o644)
	} else if err != nil {
		return nil, err
	}
	return ssh.ParsePrivateKey(b)
}

// ShellQuote makes s a single argument of a POSIX shell.
func ShellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// sshNetwork is how to reach a client at addr. A .local name also resolves to
// IPv6, but the client lets the host's key in from IPv4 addresses only.
func sshNetwork(addr string) string {
	if strings.HasSuffix(addr, ".local") {
		return "tcp4"
	}
	return "tcp"
}

func dialSSH(ctx context.Context, m *Machine) (*ssh.Client, error) {
	s, err := signer()
	if err != nil {
		return nil, err
	}
	pinned, _, _, _, err := ssh.ParseAuthorizedKey([]byte(m.HostKey))
	if err != nil {
		return nil, err
	}
	algos := []string{pinned.Type()}
	if pinned.Type() == ssh.KeyAlgoRSA {
		algos = []string{ssh.KeyAlgoRSASHA512, ssh.KeyAlgoRSASHA256}
	}
	cfg := &ssh.ClientConfig{User: m.User, Auth: []ssh.AuthMethod{ssh.PublicKeys(s)},
		HostKeyCallback: ssh.FixedHostKey(pinned), HostKeyAlgorithms: algos, Timeout: 8 * time.Second}
	addr := net.JoinHostPort(m.Addr, strconv.Itoa(m.Port))
	d := net.Dialer{Timeout: cfg.Timeout}
	conn, err := d.DialContext(ctx, sshNetwork(m.Addr), addr)
	if err != nil {
		return nil, core.E("offline", "name", m.Alias)
	}
	_ = conn.SetDeadline(time.Now().Add(15 * time.Second))
	c, chans, reqs, err := ssh.NewClientConn(conn, addr, cfg)
	if err != nil {
		conn.Close()
		switch {
		case strings.Contains(err.Error(), "host key mismatch"),
			strings.Contains(err.Error(), "no common algorithm for host key"):
			return nil, core.E("host_key_changed", "name", m.Alias)
		case strings.Contains(err.Error(), "unable to authenticate"):
			return nil, core.E("access_denied", "name", m.Alias)
		}
		return nil, core.E("offline", "name", m.Alias)
	}
	_ = conn.SetDeadline(time.Time{})
	return ssh.NewClient(c, chans, reqs), nil
}

// Call runs one operation on a client. Parameters travel over stdin, so nothing
// is quoted into a shell command and secrets never appear in a process list.
func Call(ctx context.Context, m *Machine, op string, params, out any) error {
	_, err := call(ctx, m, op, params, out)
	return err
}

// callInfo tells what happened to the connection of one call.
type callInfo struct {
	latency time.Duration // of the SSH connect and handshake
	sent    bool          // the request may have reached the client
}

// callTimeouts bound each operation, so that a machine that stops answering
// cannot hang the host.
var callTimeouts = map[string]time.Duration{
	"status":          30 * time.Second,
	"job.start":       90 * time.Second, // shorter than startGrace
	"job.start_model": 90 * time.Second,
	"setup":           10 * time.Minute,
	"leave":           2 * time.Minute, // it stops running jobs first
}

const defaultCallTimeout = time.Minute

// Limits on what a client may send back.
const (
	maxReply  = 64 << 20
	maxStderr = 64 << 10
)

// cappedBuffer keeps at most max bytes and drops the rest.
type cappedBuffer struct {
	bytes.Buffer
	max      int
	overflow bool
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	if room := b.max - b.Len(); len(p) > room {
		b.overflow = true
		b.Buffer.Write(p[:max(room, 0)])
		return len(p), nil
	}
	return b.Buffer.Write(p)
}

func call(ctx context.Context, m *Machine, op string, params, out any) (info callInfo, err error) {
	timeout, ok := callTimeouts[op]
	if !ok {
		timeout = defaultCallTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	raw, err := json.Marshal(params)
	if err != nil {
		return info, err
	}
	body, err := json.Marshal(core.Request{Op: op, Params: raw})
	if err != nil {
		return info, err
	}
	start := time.Now()
	client, err := dialSSH(ctx, m)
	if err != nil {
		return info, err
	}
	info.latency = time.Since(start)
	defer client.Close()
	stop := context.AfterFunc(ctx, func() { client.Close() })
	defer stop()
	session, err := client.NewSession()
	if err != nil {
		return info, core.E("offline", "name", m.Alias)
	}
	defer session.Close()
	stdout, stderr := &cappedBuffer{max: maxReply}, &cappedBuffer{max: maxStderr}
	session.Stdin, session.Stdout, session.Stderr = bytes.NewReader(body), stdout, stderr
	info.sent = true
	runErr := session.Run(ShellQuote(m.Exe) + " agent")
	if stdout.overflow {
		return info, core.E("agent_failed", "name", m.Alias, "detail", "reply too large")
	}
	var res core.Response
	if err := json.Unmarshal(lastLine(stdout.Bytes()), &res); err != nil {
		var exit *ssh.ExitError
		if runErr == nil || errors.As(runErr, &exit) {
			return info, core.E("agent_failed", "name", m.Alias, "detail", strings.TrimSpace(stderr.String()))
		}
		return info, core.E("offline", "name", m.Alias)
	}
	if res.Error != nil {
		if res.Error.Args == nil {
			res.Error.Args = map[string]string{}
		}
		if _, ok := res.Error.Args["machine"]; !ok {
			res.Error.Args["machine"] = m.Alias
		}
		return info, res.Error
	}
	if out == nil {
		return info, nil
	}
	return info, json.Unmarshal(res.Data, out)
}

// lastLine returns the answer in an agent's output. A login shell may print
// its own messages before it.
func lastLine(b []byte) []byte {
	b = bytes.TrimSpace(b)
	return b[bytes.LastIndexByte(b, '\n')+1:]
}

func knownHostAlias(m *Machine) string {
	return "boxherd-" + core.Slug(strings.TrimPrefix(m.ID, "SHA256:"))
}

// validAddr reports whether a is an IP address or a name on the local network.
func validAddr(a string) bool {
	if label, ok := strings.CutSuffix(a, ".local"); ok {
		return core.LocalNameLabel.MatchString(label)
	}
	_, err := netip.ParseAddr(a)
	return err == nil
}

// sshSafe reports whether a machine's values can be written into SSH
// configuration. They are checked when it pairs; this guards the file against
// an older or damaged registry, where one bad line would break every ssh call.
func sshSafe(m *Machine) bool {
	if !validAddr(m.Addr) {
		return false
	}
	key, _, _, rest, err := ssh.ParseAuthorizedKey([]byte(m.HostKey))
	return err == nil && len(rest) == 0 && strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key))) == m.HostKey &&
		core.ValidName(m.Alias) && userRE.MatchString(m.User) && m.Port > 0 && m.Port <= 65535
}

// writeSSHConfig regenerates the included ssh config so `ssh <alias>` works.
func writeSSHConfig(machines []*Machine) error {
	var cfg, known strings.Builder
	cfg.WriteString("# Written by boxherd. Changes here are overwritten.\n")
	for _, m := range machines {
		if !sshSafe(m) {
			continue
		}
		fmt.Fprintf(&cfg, "\nHost %s\n  HostName %s\n  Port %d\n  User %s\n  IdentityFile \"%s\"\n  IdentitiesOnly yes\n  HostKeyAlias %s\n  UserKnownHostsFile \"%s\"\n  StrictHostKeyChecking yes\n",
			m.Alias, m.Addr, m.Port, m.User, keyPath(), knownHostAlias(m), core.Path("known_hosts"))
		if sshNetwork(m.Addr) == "tcp4" {
			cfg.WriteString("  AddressFamily inet\n")
		}
		fmt.Fprintf(&known, "%s %s\n", knownHostAlias(m), m.HostKey)
	}
	if err := core.WriteFile(core.Path("known_hosts"), []byte(known.String()), 0o600); err != nil {
		return err
	}
	if err := core.WriteFile(core.Path("ssh_config"), []byte(cfg.String()), 0o600); err != nil {
		return err
	}
	return core.EnsureInclude(filepath.Join(core.UserHome(), ".ssh", "config"), core.Path("ssh_config"))
}
