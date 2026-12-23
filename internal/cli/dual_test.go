package cli_test

import (
	"path/filepath"
	"strings"
	"testing"

	"boxherd/internal/testenv"
)

const warning = "Whoever controls the host above this machine"

// A client takes the host role too: jobs from above keep their own token, and
// leaving keeps what the machine holds as a host.
func TestClientBecomesHostToo(t *testing.T) {
	newHost(t)
	c := pair(t, "mini")
	boxherd(t, token+"\n", "token", "set")
	ok(t, "setup", "mini")

	stdout, stderr, code := c.Boxherd("init", "--json")
	if code != 0 || !strings.Contains(stderr, warning) || !strings.Contains(stdout, `"host_id"`) {
		t.Fatalf("init on a client: %d\n%s%s", code, stdout, stderr)
	}
	decode[map[string]string](t, stdout)
	if _, stderr, code = c.Boxherd("init"); code != 0 || strings.Contains(stderr, warning) {
		t.Errorf("init twice: %d %q", code, stderr)
	}

	own := "sk-ant-oat01-own-host-token-0123456789\n"
	writeFile(t, filepath.Join(c.Home, ".boxherd", "claude-token"), own)
	ok(t, "run", "mini", "hi", "--name", "above")
	if env := c.Recorded("env"); !strings.Contains(env, "CLAUDE_CODE_OAUTH_TOKEN="+token) || strings.Contains(env, "own-host-token") {
		t.Error("a job from above did not use the token from above")
	}

	key := c.Read(".boxherd", "id_ed25519")
	if stdout, stderr, code := c.Boxherd("leave", "--yes"); code != 0 {
		t.Fatalf("leave: %s%s", stdout, stderr)
	}
	if c.Read(".boxherd", "claude-token") != own || key == "" || c.Read(".boxherd", "id_ed25519") != key {
		t.Error("leaving removed something of the host role")
	}
	if c.Read(".boxherd", "client-claude-token") != "" {
		t.Error("the token from above stayed")
	}
	if stdout, _, code := c.Boxherd("ls", "--json"); code != 0 {
		t.Errorf("no longer a host: %s", stdout)
	}
}

func TestHostJoinsAnotherHost(t *testing.T) {
	newHost(t)
	c := testenv.NewClient(t)
	if stdout, stderr, code := c.Boxherd("init"); code != 0 || strings.Contains(stderr, warning) {
		t.Fatalf("init: %d\n%s%s", code, stdout, stderr)
	}
	code, done := invite(t)
	stdout, stderr, exit := c.Boxherd("join", code, "--alias", "mini", "--json")
	if exit == 0 || decode[errorReply](t, stdout).Error.Code != "confirm_required" || !strings.Contains(stderr, warning) {
		t.Errorf("join without --yes: %d\n%s%s", exit, stdout, stderr)
	}
	stdout, stderr, exit = c.Boxherd("join", code, "--alias", "mini", "--yes")
	if exit != 0 || !strings.Contains(stderr, warning) {
		t.Fatalf("join: %d\n%s%s", exit, stdout, stderr)
	}
	if rest, exit := done(); exit != 0 {
		t.Fatalf("invite: %d %s", exit, rest)
	}
	if stdout, _, code := c.Boxherd("ls", "--json"); code != 0 {
		t.Errorf("no longer a host: %s", stdout)
	}
}

func TestCannotJoinOwnInvite(t *testing.T) {
	newHost(t)
	code, _ := invite(t)
	stdout, stderr, exit := boxherd(t, "", "join", code, "--yes", "--json")
	if exit != 1 || decode[errorReply](t, stdout).Error.Code != "own_invite" {
		t.Errorf("own invite: %d\n%s%s", exit, stdout, stderr)
	}
}
