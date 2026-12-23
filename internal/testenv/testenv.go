// Package testenv gives tests a host and clients on one machine: temporary home
// directories, an SSH server, a stand-in for Claude Code, and the test binary
// acting as boxherd. Nothing outside the temporary directories is touched.
package testenv

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	_ "embed"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"golang.org/x/crypto/ssh"

	"boxherd/internal/cli"
)

// actAsBoxherd makes a copy of the test binary run the CLI.
const actAsBoxherd = "BOXHERD_TEST_AS_BOXHERD"

// asTerminal makes that copy behave as if a person typed its input.
const asTerminal = "BOXHERD_TEST_AS_TERMINAL"

//go:embed fakeclaude.sh
var fakeClaude []byte

// Main is the TestMain of a package that uses this one. It also protects the
// real home directory from any test that forgets to set its own.
func Main(m *testing.M) {
	if os.Getenv(actAsBoxherd) == "1" {
		stdio := cli.System()
		if os.Getenv(asTerminal) == "1" {
			stdio.InTTY = true
		}
		os.Exit(cli.Run(context.Background(), os.Args[1:], stdio))
	}
	dir, err := os.MkdirTemp("", "boxherd-test")
	if err != nil {
		panic(err)
	}
	for k, v := range safeEnv(dir) {
		if err := os.Setenv(k, v); err != nil {
			panic(err)
		}
	}
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

func safeEnv(home string) map[string]string {
	return map[string]string{
		"HOME":               home,
		"BOXHERD_HOME":       filepath.Join(home, ".boxherd"),
		"BOXHERD_NO_SERVICE": "1",
		"BOXHERD_ADDRS":      "127.0.0.1",
		// Discovery stays on this machine.
		"BOXHERD_LAN":            "",
		"BOXHERD_PEERS":          "",
		"BOXHERD_DISCOVERY_PORT": "0",
		"BOXHERD_LANG":           "en",
		"LANG":                   "en_US.UTF-8",
		"LC_ALL":                 "",
		"ANTHROPIC_API_KEY":      "",
		"ANTHROPIC_AUTH_TOKEN":   "",
	}
}

// Home gives the test its own home directory and returns it.
func Home(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	for k, v := range safeEnv(home) {
		t.Setenv(k, v)
	}
	return home
}

// Claude installs the stand-in as bin/claude and returns the directory.
func Claude(t *testing.T) string {
	t.Helper()
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "claude"), fakeClaude, 0o700); err != nil { //nolint:gosec // it must be executable
		t.Fatal(err)
	}
	return bin
}

// Client is a machine to be managed: a home directory and an SSH server that
// runs commands in it.
type Client struct {
	Home string
	Bin  string // holds the fake claude and what it records
	Port int

	t       *testing.T
	hostDir string
	config  *ssh.ServerConfig

	mu       sync.Mutex
	listener net.Listener
	conns    []net.Conn
}

// NewClient starts a machine.
func NewClient(t *testing.T) *Client {
	t.Helper()
	c := &Client{t: t, Home: t.TempDir(), Bin: Claude(t), hostDir: t.TempDir()}
	signer := newSigner(t)
	public := ssh.MarshalAuthorizedKey(signer.PublicKey())
	if err := os.WriteFile(filepath.Join(c.hostDir, "ssh_host_ed25519_key.pub"), public, 0o600); err != nil {
		t.Fatal(err)
	}
	c.config = &ssh.ServerConfig{PublicKeyCallback: c.authorize}
	c.config.AddHostKey(signer)
	c.Start()
	t.Cleanup(c.Stop)
	return c
}

// HostKeyFile is where the machine reads the public host key of a type from
// when it tells the host its keys.
func (c *Client) HostKeyFile(kind string) string {
	return filepath.Join(c.hostDir, "ssh_host_"+kind+"_key.pub")
}

// Rekey gives the SSH server a new host key, as a reinstall would.
func (c *Client) Rekey() {
	c.t.Helper()
	config := &ssh.ServerConfig{PublicKeyCallback: c.authorize}
	config.AddHostKey(newSigner(c.t))
	c.mu.Lock()
	c.config = config
	c.mu.Unlock()
}

func newSigner(t *testing.T) ssh.Signer {
	t.Helper()
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(private)
	if err != nil {
		t.Fatal(err)
	}
	return signer
}

// Start makes the machine reachable again, on the same port as before.
func (c *Client) Start() {
	c.t.Helper()
	l, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(c.Port)))
	if err != nil {
		c.t.Fatal(err)
	}
	c.mu.Lock()
	c.listener, c.Port = l, l.Addr().(*net.TCPAddr).Port
	c.mu.Unlock()
	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			c.mu.Lock()
			c.conns = append(c.conns, conn)
			c.mu.Unlock()
			go c.serve(conn)
		}
	}()
}

// Stop takes the machine off the network. Jobs on it carry on.
func (c *Client) Stop() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.listener != nil {
		_ = c.listener.Close()
		c.listener = nil
	}
	for _, conn := range c.conns {
		_ = conn.Close()
	}
	c.conns = nil
}

// authorize accepts the keys listed in the machine's authorized_keys, as sshd would.
func (c *Client) authorize(_ ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
	rest, err := os.ReadFile(filepath.Join(c.Home, ".ssh", "authorized_keys"))
	if err != nil {
		return nil, err
	}
	for len(rest) > 0 {
		allowed, _, _, next, err := ssh.ParseAuthorizedKey(rest)
		if err != nil {
			break
		}
		if bytes.Equal(allowed.Marshal(), key.Marshal()) {
			return nil, nil
		}
		rest = next
	}
	return nil, errors.New("key not authorized")
}

// Env is the environment of processes on this machine.
func (c *Client) Env() []string {
	env := safeEnv(c.Home)
	env["PATH"] = c.Bin + ":" + os.Getenv("PATH")
	env["BOXHERD_SSH_PORT"] = strconv.Itoa(c.Port)
	env["BOXHERD_HOSTKEY_DIR"] = c.hostDir
	env["ANTHROPIC_API_KEY"] = "sk-ant-api-must-not-reach-claude"
	env["ANTHROPIC_AUTH_TOKEN"] = "must-not-reach-claude"
	env["ANTHROPIC_BASE_URL"] = "https://must-not-reach-claude.invalid"
	env[actAsBoxherd] = "1"
	env["GORACE"] = "atexit_sleep_ms=0" // the race detector pauses every exit for a second
	var out []string
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if _, replaced := env[k]; !replaced {
			out = append(out, kv)
		}
	}
	for k, v := range env {
		out = append(out, k+"="+v)
	}
	return out
}

// Terminal prepares a command on this machine that asks its questions on stdin.
func (c *Client) Terminal(args ...string) *exec.Cmd {
	c.t.Helper()
	exe, err := os.Executable()
	if err != nil {
		c.t.Fatal(err)
	}
	cmd := exec.Command(exe, args...)
	cmd.Env = append(c.Env(), asTerminal+"=1")
	return cmd
}

// Boxherd runs a command on this machine, as its user would.
func (c *Client) Boxherd(args ...string) (stdout, stderr string, code int) {
	c.t.Helper()
	exe, err := os.Executable()
	if err != nil {
		c.t.Fatal(err)
	}
	var out, errOut bytes.Buffer
	cmd := exec.Command(exe, args...)
	cmd.Env, cmd.Stdout, cmd.Stderr = c.Env(), &out, &errOut
	var exit *exec.ExitError
	if err := cmd.Run(); errors.As(err, &exit) {
		code = exit.ExitCode()
	} else if err != nil {
		c.t.Fatal(err)
	}
	return out.String(), errOut.String(), code
}

// Read returns a file of the machine, or "".
func (c *Client) Read(elem ...string) string {
	b, _ := os.ReadFile(filepath.Join(append([]string{c.Home}, elem...)...))
	return string(b)
}

// Recorded returns what the fake claude wrote down, or "".
func (c *Client) Recorded(name string) string {
	b, _ := os.ReadFile(filepath.Join(c.Bin, name))
	return string(b)
}

func (c *Client) serve(conn net.Conn) {
	c.mu.Lock()
	config := c.config
	c.mu.Unlock()
	server, channels, requests, err := ssh.NewServerConn(conn, config)
	if err != nil {
		_ = conn.Close()
		return
	}
	defer func() { _ = server.Close() }()
	go ssh.DiscardRequests(requests)
	for newChannel := range channels {
		channel, requests, err := newChannel.Accept()
		if err != nil {
			return
		}
		go c.session(channel, requests)
	}
}

func (c *Client) session(channel ssh.Channel, requests <-chan *ssh.Request) {
	defer func() { _ = channel.Close() }()
	for req := range requests {
		if req.Type != "exec" || len(req.Payload) < 4 {
			_ = req.Reply(false, nil)
			continue
		}
		_ = req.Reply(true, nil)
		cmd := exec.Command("/bin/sh", "-c", string(req.Payload[4:]))
		cmd.Env, cmd.Stdout, cmd.Stderr = c.Env(), channel, channel.Stderr()
		stdin, err := cmd.StdinPipe()
		if err != nil {
			return
		}
		if err := cmd.Start(); err != nil {
			return
		}
		go func() {
			_, _ = io.Copy(stdin, channel)
			_ = stdin.Close()
		}()
		status := make([]byte, 4)
		var exit *exec.ExitError
		if errors.As(cmd.Wait(), &exit) {
			binary.BigEndian.PutUint32(status, uint32(exit.ExitCode())) //nolint:gosec // exit codes are small
		}
		_, _ = channel.SendRequest("exit-status", false, status)
		return
	}
}
