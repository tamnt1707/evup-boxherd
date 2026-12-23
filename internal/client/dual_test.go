package client

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"os"
	"slices"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"boxherd/internal/core"
)

// dual makes this temporary machine a host with a token of its own.
func dual(t *testing.T) {
	t.Helper()
	cfg := core.LoadConfig()
	cfg.HostID = "h-own"
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}
	for file, content := range map[string]string{"claude-token": "host-token", "id_ed25519": "key", "registry.db": "db"} {
		if err := core.WriteFile(core.Path(file), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func wantHostFiles(t *testing.T) {
	t.Helper()
	for file, content := range map[string]string{"claude-token": "host-token", "id_ed25519": "key", "registry.db": "db"} {
		if b, err := os.ReadFile(core.Path(file)); err != nil || string(b) != content {
			t.Errorf("%s = %q, %v", file, b, err)
		}
	}
	if cfg := core.LoadConfig(); cfg.HostID != "h-own" {
		t.Errorf("config = %+v", cfg)
	}
}

func tokenOf(env []string) string {
	i := slices.IndexFunc(env, func(kv string) bool { return len(kv) > 24 && kv[:24] == "CLAUDE_CODE_OAUTH_TOKEN=" })
	if i < 0 {
		return ""
	}
	return env[i][24:]
}

func TestJobsUseTheClientToken(t *testing.T) {
	isolate(t)
	t.Setenv("CLAUDE_CODE_OAUTH_TOKEN", "")
	dual(t)
	if got := tokenOf(claudeEnv("/opt/c/claude")); got != "" {
		t.Errorf("token = %q: the host's token is not for jobs from above", got)
	}
	if err := core.WriteFile(core.ClientTokenPath(), []byte("upstream-token\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := tokenOf(claudeEnv("/opt/c/claude")); got != "upstream-token" {
		t.Errorf("token = %q", got)
	}
}

// A job that starts just as the program is updated must still find its token.
func TestJobFindsTheTokenOfAnOldClient(t *testing.T) {
	isolate(t)
	t.Setenv("CLAUDE_CODE_OAUTH_TOKEN", "")
	old := `{"role":"client","host_id":"h-up","host_addr":"100.64.0.1","alias":"mini"}`
	for file, content := range map[string]string{"config.json": old, "claude-token": "upstream-token"} {
		if err := core.WriteFile(core.Path(file), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if got := tokenOf(claudeEnv("/opt/c/claude")); got != "upstream-token" {
		t.Errorf("token = %q", got)
	}
}

func TestHostJoinsAndLeaves(t *testing.T) {
	joinable(t)
	dual(t)
	invite := scriptedHost(t, func() bool { return true })
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := Join(ctx, JoinOptions{Invite: invite, Alias: "mini"}); err != nil {
		t.Fatal(err)
	}
	wantHostFiles(t)
	if cfg := core.LoadConfig(); !cfg.IsClient() || cfg.Paired.HostID != "h-test" || cfg.Paired.Alias != "mini-2" {
		t.Fatalf("config = %+v", cfg.Paired)
	}
	if err := core.WriteFile(core.ClientTokenPath(), []byte("upstream-token\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Leave(); err != nil {
		t.Fatal(err)
	}
	wantHostFiles(t)
	if cfg := core.LoadConfig(); cfg.IsClient() {
		t.Errorf("still paired: %+v", cfg.Paired)
	}
	if _, err := os.Stat(core.ClientTokenPath()); !os.IsNotExist(err) {
		t.Errorf("the client token stayed: %v", err)
	}
}

func TestCannotJoinOwnInvite(t *testing.T) {
	joinable(t)
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	block, err := ssh.MarshalPrivateKey(private, "boxherd")
	if err != nil {
		t.Fatal(err)
	}
	if err := core.WriteFile(core.Path("id_ed25519"), pem.EncodeToMemory(block), 0o600); err != nil {
		t.Fatal(err)
	}
	key, err := ssh.NewPublicKey(public)
	if err != nil {
		t.Fatal(err)
	}
	invite := core.Invite{Addrs: []string{"127.0.0.1"}, Port: 1, Secret: make([]byte, 32),
		Fingerprint: ssh.FingerprintSHA256(key), Expires: time.Now().Add(time.Minute).Unix()}.Encode()
	_, err = Join(context.Background(), JoinOptions{Invite: invite, Alias: "mini"})
	if core.AsError(err).Code != "own_invite" {
		t.Fatalf("err = %v", err)
	}
	if b, _ := os.ReadFile(core.AuthorizedKeysPath()); len(b) != 0 {
		t.Errorf("authorized_keys = %s", b)
	}
}
