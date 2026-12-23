package client

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"boxherd/internal/core"
)

// scriptedHost speaks the host's side of pairing up to the client's answer, then
// runs then and, if it returns true, accepts. It returns the invite.
func scriptedHost(t *testing.T, then func() (accept bool)) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	public := testPublicKey(t)
	key, _, _, _, err := ssh.ParseAuthorizedKey([]byte(public))
	if err != nil {
		t.Fatal(err)
	}
	secret := []byte("0123456789abcdef0123456789abcdef")
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	go func() {
		conn, err := l.Accept()
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		enc, dec := json.NewEncoder(conn), json.NewDecoder(conn)
		var first, second core.PairMsg
		if dec.Decode(&first) != nil {
			return
		}
		body, _ := json.Marshal(core.HostHello{HostID: "h-test", PublicKey: public, Addrs: []string{"127.0.0.1"}})
		nonce := []byte("host-nonce-0123456789")
		_ = enc.Encode(core.PairMsg{Nonce: nonce, Body: body, MAC: core.MAC(secret, []byte("host"), first.Nonce, nonce, body)})
		if dec.Decode(&second) != nil {
			return
		}
		if !then() {
			<-release // keep the connection open, silently
			return
		}
		result, _ := json.Marshal(core.PairResult{Alias: "mini-2"})
		_ = enc.Encode(core.PairMsg{Body: result, MAC: core.MAC(secret, []byte("result"), first.Nonce, nonce, result)})
	}()
	return core.Invite{
		Addrs: []string{"127.0.0.1"}, Port: l.Addr().(*net.TCPAddr).Port, Secret: secret,
		Fingerprint: ssh.FingerprintSHA256(key), Expires: time.Now().Add(time.Minute).Unix(),
	}.Encode()
}

// joinable makes a temporary machine on which the SSH server appears to run.
func joinable(t *testing.T) {
	t.Helper()
	home := isolate(t)
	sshd, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sshd.Close() })
	_, port, _ := net.SplitHostPort(sshd.Addr().String())
	t.Setenv("BOXHERD_SSH_PORT", port)
	keys := filepath.Join(home, "hostkeys")
	if err := core.WriteFile(filepath.Join(keys, "ssh_host_ed25519_key.pub"), []byte(testPublicKey(t)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("BOXHERD_HOSTKEY_DIR", keys)
}

func TestJoinCancelledWhileWaitingForTheHost(t *testing.T) {
	joinable(t)
	ctx, cancel := context.WithCancel(context.Background())
	invite := scriptedHost(t, func() bool { cancel(); return false })
	done := make(chan error, 1)
	go func() {
		_, err := Join(ctx, JoinOptions{Invite: invite, Alias: "mini"})
		done <- err
	}()
	select {
	case err := <-done:
		if core.AsError(err).Code != "cancelled" {
			t.Errorf("err = %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("a cancelled join did not return")
	}
	if b, _ := os.ReadFile(core.AuthorizedKeysPath()); len(b) != 0 {
		t.Errorf("the host's key stayed: %s", b)
	}
	if cfg := core.LoadConfig(); cfg.IsClient() || cfg.IsHost() {
		t.Errorf("config = %+v", cfg)
	}
}

func TestJoinKeepsSettingsChangedMeanwhile(t *testing.T) {
	for _, accept := range []bool{true, false} {
		joinable(t)
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		invite := scriptedHost(t, func() bool {
			c := core.LoadConfig()
			c.Lang, c.Theme, c.Awake = "vi", "dark", "off"
			if err := c.Save(); err != nil {
				t.Error(err)
			}
			if !accept {
				cancel()
			}
			return accept
		})
		res, err := Join(ctx, JoinOptions{Invite: invite, Alias: "mini"})
		cfg := core.LoadConfig()
		if cfg.Lang != "vi" || cfg.Theme != "dark" || cfg.Awake != "off" {
			t.Errorf("accept=%v: settings were overwritten: %+v", accept, cfg)
		}
		if accept && (err != nil || res.Alias != "mini-2" || cfg.Pairing().Alias != "mini-2" || !cfg.IsClient()) {
			t.Errorf("join: %+v %+v %v", res, cfg, err)
		}
		if !accept && (err == nil || cfg.IsClient()) {
			t.Errorf("cancelled join: %+v %v", cfg, err)
		}
	}
}

// A machine without Tailscale also lets the host in from the subnet it reaches
// it through; with Tailscale nothing changes.
func TestInviteJoinWithoutTailscale(t *testing.T) {
	for _, tt := range []struct{ tailscale, lan, from string }{
		{"127.0.0.1", "127.0.0.1/8", `from="127.0.0.1",`},
		{"", "127.0.0.1/8", `from="127.0.0.1,127.0.0.0/8",`},
		{"", "", `from="127.0.0.1",`},
	} {
		joinable(t)
		t.Setenv("BOXHERD_ADDRS", tt.tailscale)
		t.Setenv("BOXHERD_LAN", tt.lan)
		invite := scriptedHost(t, func() bool { return true })
		if _, err := Join(context.Background(), JoinOptions{Invite: invite, Alias: "mini"}); err != nil {
			t.Fatal(err)
		}
		b, _ := os.ReadFile(core.AuthorizedKeysPath())
		if !strings.HasPrefix(string(b), tt.from) {
			t.Errorf("tailscale %q, lan %q: %s", tt.tailscale, tt.lan, b)
		}
	}
}
