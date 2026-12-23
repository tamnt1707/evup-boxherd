package core

import (
	"bytes"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInvite(t *testing.T) {
	want := Invite{Addrs: []string{"100.64.0.1", "fd7a:115c:a1e0::1"}, Port: 4242, Secret: bytes.Repeat([]byte{7}, 32), Fingerprint: "SHA256:x", Expires: 99}
	got, err := ParseInvite("  " + want.Encode() + "\n")
	if err != nil {
		t.Fatal(err)
	}
	if got.Port != want.Port || got.Addrs[1] != want.Addrs[1] || !bytes.Equal(got.Secret, want.Secret) || got.Expires != want.Expires {
		t.Errorf("round trip = %+v", got)
	}

	short := want
	short.Secret = []byte("short")
	noAddr := want
	noAddr.Addrs = nil
	for name, code := range map[string]string{
		"empty":         "",
		"wrong prefix":  "bh2." + strings.TrimPrefix(want.Encode(), invitePrefix),
		"not base64":    invitePrefix + "!!!",
		"not JSON":      invitePrefix + base64.RawURLEncoding.EncodeToString([]byte("nope")),
		"short secret":  short.Encode(),
		"without hosts": noAddr.Encode(),
	} {
		if _, err := ParseInvite(code); AsError(err).Code != "bad_invite" {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}

func TestMAC(t *testing.T) {
	key := []byte("secret")
	base := MAC(key, []byte("ab"), []byte("c"))
	if !bytes.Equal(base, MAC(key, []byte("ab"), []byte("c"))) {
		t.Error("not deterministic")
	}
	for name, other := range map[string][]byte{
		"moved boundary": MAC(key, []byte("a"), []byte("bc")),
		"joined":         MAC(key, []byte("abc")),
		"other key":      MAC([]byte("other"), []byte("ab"), []byte("c")),
		"extra part":     MAC(key, []byte("ab"), []byte("c"), nil),
	} {
		if bytes.Equal(base, other) {
			t.Errorf("%s gives the same MAC", name)
		}
	}
}

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestSetAuthorizedKey(t *testing.T) {
	const marker = "boxherd:h-1"
	tests := []struct{ name, before, line, want string }{
		{"new file", "", "key " + marker, "key " + marker + "\n"},
		{"append", "mine a@b\n", "key " + marker, "mine a@b\nkey " + marker + "\n"},
		{"no final newline", "mine a@b", "key " + marker, "mine a@b\nkey " + marker + "\n"},
		{"replace", "old " + marker + "\n# note\n", "new " + marker, "# note\nnew " + marker + "\n"},
		{"remove", "a x\nold " + marker + "\nb y\n", "", "a x\nb y\n"},
		{"other host untouched", "k boxherd:h-10\n", "", "k boxherd:h-10\n"},
		{"crlf kept", "a x\r\n", "", "a x\r\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), ".ssh", "authorized_keys")
			if tt.before != "" {
				if err := WriteFile(path, []byte(tt.before), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if err := SetAuthorizedKey(path, marker, tt.line); err != nil {
				t.Fatal(err)
			}
			if got := read(t, path); got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
			if tt.before != "" && tt.before != tt.want && read(t, path+".boxherd-bak") != tt.before {
				t.Error("no backup of the original")
			}
		})
	}
}

func TestEnsureInclude(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "dotfiles", "config")
	link := filepath.Join(dir, "config")
	if err := WriteFile(target, []byte("Host a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	for range 2 { // the second call changes nothing
		if err := EnsureInclude(link, "/x y/ssh_config"); err != nil {
			t.Fatal(err)
		}
	}
	if got, want := read(t, target), "Include \"/x y/ssh_config\"\n\nHost a\n"; got != want {
		t.Errorf("config = %q, want %q", got, want)
	}
	if st, err := os.Lstat(link); err != nil || st.Mode()&os.ModeSymlink == 0 {
		t.Error("the symlink was replaced")
	}
	if st, err := os.Stat(target); err != nil || st.Mode().Perm() != 0o644 {
		t.Errorf("mode = %v, want the user's 0644", st.Mode())
	}
}

func TestWriteFileThroughDanglingLink(t *testing.T) {
	dir := t.TempDir()
	link := filepath.Join(dir, "link")
	if err := os.Symlink("target", link); err != nil {
		t.Fatal(err)
	}
	if err := WriteFile(link, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if read(t, filepath.Join(dir, "target")) != "x" {
		t.Error("did not write through the link")
	}
}

func TestNames(t *testing.T) {
	for s, want := range map[string]bool{
		"mini": true, "gpu-2": true, "0": true,
		"": false, "-a": false, "Mini": false, "a_b": false, "a b": false, "../x": false, "a:b": false, "@linux": false,
		strings.Repeat("a", 63): true, strings.Repeat("a", 64): false,
	} {
		if ValidName(s) != want {
			t.Errorf("ValidName(%q) = %v", s, !want)
		}
	}
	for in, want := range map[string]string{
		"Tam's MacBook Pro": "tam-s-macbook-pro", "  ": "box", "máy": "m-y",
		strings.Repeat("a", 39) + " b": strings.Repeat("a", 39),
	} {
		got := Slug(in)
		if got != want || !ValidName(got) {
			t.Errorf("Slug(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestErrorsAndRedaction(t *testing.T) {
	err := E("test_failed", "detail", "bad sk-ant-oat01-abc_DEF-1 token")
	if got := err.Error(); got != "test_failed detail=bad [redacted] token" {
		t.Errorf("Error() = %q", got)
	}
	for code, want := range map[string]int{
		"usage": ExitUsage, "job_failed": ExitJob, "job_lost": ExitJob, "offline": ExitOffline,
		"unknown_machine": ExitTarget, "login_required": ExitLogin, "anything": ExitError,
	} {
		if got := ExitCode(E(code)); got != want {
			t.Errorf("ExitCode(%s) = %d, want %d", code, got, want)
		}
	}
	if ExitCode(nil) != ExitOK || AsError(errors.New("x")).Code != "internal" {
		t.Error("nil or foreign errors")
	}
	if !IsAuthFailure("API Error: 401 nope") || IsAuthFailure("wrote 4012 lines") {
		t.Error("IsAuthFailure")
	}
}

func TestConfig(t *testing.T) {
	t.Setenv("BOXHERD_HOME", t.TempDir())
	if c := LoadConfig(); c.Awake != "jobs" || c.IsHost() || c.IsClient() {
		t.Errorf("default = %+v", c)
	}
	if err := (Config{HostID: "h-own", Awake: "off"}).Save(); err != nil {
		t.Fatal(err)
	}
	if c := LoadConfig(); !c.IsHost() || c.Awake != "off" {
		t.Errorf("loaded = %+v", c)
	}
}

func TestTailscaleAddrsOverride(t *testing.T) {
	t.Setenv("BOXHERD_ADDRS", "10.0.0.1,fd00::1")
	got, err := TailscaleAddrs()
	if err != nil || len(got) != 2 || got[1] != "fd00::1" {
		t.Errorf("got %v, %v", got, err)
	}
	t.Setenv("BOXHERD_ADDRS", "")
	if got, err := TailscaleAddrs(); err == nil {
		t.Errorf("empty override: %v", got)
	}
}

func TestBackupKeepsTheOriginal(t *testing.T) {
	path := filepath.Join(t.TempDir(), "authorized_keys")
	if err := WriteFile(path, []byte("original\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{"one boxherd:h", "two boxherd:h", ""} {
		if err := SetAuthorizedKey(path, "boxherd:h", line); err != nil {
			t.Fatal(err)
		}
	}
	if got := read(t, path+".boxherd-bak"); got != "original\n" {
		t.Errorf("backup = %q", got)
	}
}
