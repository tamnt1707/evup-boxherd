package cli_test

import (
	"path/filepath"
	"strings"
	"testing"
)

// Claude's own advice is "/login", which means nothing to someone here.
func noSlashLogin(t *testing.T, what, out string) {
	t.Helper()
	if strings.Contains(out, "/login") {
		t.Errorf("%s tells to type /login: %q", what, out)
	}
}

func TestNotSignedIn(t *testing.T) {
	newHost(t)
	c := pair(t, "mini")
	writeFile(t, filepath.Join(c.Bin, "logged-out"), "")

	// Without a terminal nothing can be signed in; say what to do.
	stdout, stderr, code := boxherd(t, "", "setup", "mini", "--login", "--json")
	if code != 6 || decode[errorReply](t, stdout).Error.Code != "not_signed_in" {
		t.Fatalf("setup: %d %s %s", code, stdout, stderr)
	}
	_, stderr, _ = boxherd(t, "", "setup", "mini", "--login")
	if !strings.Contains(stderr, "boxherd setup mini --login") {
		t.Errorf("setup = %q", stderr)
	}
	noSlashLogin(t, "setup", stdout+stderr)

	boxherd(t, "sk-ant-oat01-rejected-0123456789\n", "token", "set")
	stdout, stderr, code = boxherd(t, "", "setup", "mini", "--json")
	if code != 6 || decode[errorReply](t, stdout).Error.Code != "token_invalid" {
		t.Errorf("setup with a rejected token: %d %s", code, stdout)
	}
	noSlashLogin(t, "setup with a token", stdout+stderr)
}

func TestJobOfASignedOutMachine(t *testing.T) {
	newHost(t)
	pair(t, "mini")
	ok(t, "awake", "mini", "off")

	stdout, stderr, code := boxherd(t, "", "run", "mini", "SIGNEDOUT", "--name", "gone")
	if code != 6 || !strings.Contains(stderr, "boxherd setup mini --login") {
		t.Errorf("run: %d %q %q", code, stdout, stderr)
	}
	noSlashLogin(t, "run", stdout+stderr)
	for _, args := range [][]string{{"logs", "gone"}, {"wait", "gone", "--json"}, {"reply", "gone", "again"}} {
		stdout, stderr, _ := boxherd(t, "", args...)
		noSlashLogin(t, args[0], stdout+stderr)
	}
}
