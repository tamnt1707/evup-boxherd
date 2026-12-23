package cli_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"boxherd/internal/testenv"
)

type logoutReply struct {
	Alias    string `json:"alias"`
	Removed  string `json:"removed"`
	LoggedIn bool   `json:"logged_in"`
}

// authLogouts counts the times the machine's Claude was told to log out.
func authLogouts(t *testing.T, c *testenv.Client) int {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(c.Bin, "logouts"))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return strings.Count(string(b), "logout")
}

func TestLogout(t *testing.T) {
	newHost(t)
	c := pair(t, "mini")
	boxherd(t, token+"\n", "token", "set")
	ok(t, "setup", "mini")
	if list := machines(t); list[0].Report.Login != "token" {
		t.Fatalf("login = %q, want token", list[0].Report.Login)
	}

	// Not without a yes.
	stdout, _, code := boxherd(t, "", "logout", "mini", "--json")
	if code == 0 || decode[errorReply](t, stdout).Error.Code != "confirm_required" {
		t.Fatalf("logout without --yes: %d %s", code, stdout)
	}
	if c.Read(".boxherd", "client-claude-token") == "" {
		t.Fatal("an unconfirmed logout removed the token")
	}

	// The shared token goes; the machine's own login is not touched.
	got := decode[logoutReply](t, ok(t, "logout", "mini", "--yes", "--json"))
	if got != (logoutReply{Alias: "mini", Removed: "token", LoggedIn: true}) {
		t.Errorf("logout = %+v", got)
	}
	if c.Read(".boxherd", "client-claude-token") != "" || authLogouts(t, c) != 0 {
		t.Error("removing the shared token did the wrong thing")
	}
	if list := machines(t); list[0].Report.Login != "own" {
		t.Errorf("login = %q, want own", list[0].Report.Login)
	}

	// Now the machine's own login, which is signed out there.
	got = decode[logoutReply](t, ok(t, "logout", "mini", "--yes", "--json"))
	if got != (logoutReply{Alias: "mini", Removed: "own"}) || authLogouts(t, c) != 1 {
		t.Errorf("logout = %+v, %d logouts", got, authLogouts(t, c))
	}
	if list := machines(t); list[0].Problem != "logged_out" || list[0].Report.Login != "" {
		t.Errorf("ls = %+v", list[0])
	}

	// Nothing left to do, and no question to answer.
	if out := ok(t, "logout", "mini"); !strings.Contains(out, "not signed in") {
		t.Errorf("logout again = %q", out)
	}
	if authLogouts(t, c) != 1 {
		t.Error("logged out twice")
	}
	if activity := readAll(t, c.Home); strings.Contains(activity, token) {
		t.Error("the token is left on the machine")
	}
}

func TestLogoutThatDoesNotTake(t *testing.T) {
	newHost(t)
	c := pair(t, "mini")
	writeFile(t, filepath.Join(c.Bin, "stays-logged-in"), "")
	_, stderr, code := boxherd(t, "", "logout", "mini", "--yes")
	if code == 0 || !strings.Contains(stderr, "still signed in") {
		t.Errorf("logout: %d %q", code, stderr)
	}
}

func TestLogoutWaitsForJobs(t *testing.T) {
	newHost(t)
	c := pair(t, "mini")
	boxherd(t, token+"\n", "token", "set")
	ok(t, "setup", "mini")
	ok(t, "awake", "mini", "off")
	ok(t, "run", "mini", "SLEEP", "--name", "long", "--detach")

	stdout, _, code := boxherd(t, "", "logout", "mini", "--yes", "--json")
	if code == 0 || decode[errorReply](t, stdout).Error.Code != "logout_busy" {
		t.Errorf("logout while a job runs: %d %s", code, stdout)
	}
	if c.Read(".boxherd", "client-claude-token") == "" || authLogouts(t, c) != 0 {
		t.Error("a refused logout changed the login")
	}
	ok(t, "stop", "long")
	ok(t, "logout", "mini", "--yes")
}
