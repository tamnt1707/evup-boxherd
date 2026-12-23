package cli_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"boxherd/internal/testenv"
)

type modelReply struct {
	State string `json:"state"`
	Model string `json:"model"`
}

// lastArgs is what the machine's Claude was last started with.
func lastArgs(t *testing.T, c *testenv.Client) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(c.Bin, "args"))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	return lines[len(lines)-1]
}

func TestModel(t *testing.T) {
	newHost(t)
	c := pair(t, "mini")
	ok(t, "awake", "mini", "off")

	// The machine's own default: no flag, and the model Claude reports.
	got := decode[modelReply](t, ok(t, "run", "mini", "hi", "--name", "plain", "--json"))
	if strings.Contains(lastArgs(t, c), "--model") || got.Model != "claude-default-test" {
		t.Errorf("run = %+v, args %q", got, lastArgs(t, c))
	}

	got = decode[modelReply](t, ok(t, "run", "mini", "hi", "--name", "chosen", "--model", "haiku", "--json"))
	if !strings.Contains(lastArgs(t, c), "--model haiku") || got.Model != "claude-haiku-test" {
		t.Errorf("run = %+v, args %q", got, lastArgs(t, c))
	}
	// A reply keeps the job's model, until it names another.
	ok(t, "reply", "chosen", "again")
	if !strings.Contains(lastArgs(t, c), "--model haiku") {
		t.Errorf("reply args %q", lastArgs(t, c))
	}
	ok(t, "reply", "chosen", "again", "--model", "opus")
	ok(t, "reply", "chosen", "again")
	if !strings.Contains(lastArgs(t, c), "--model opus") {
		t.Errorf("reply args %q", lastArgs(t, c))
	}
	if out := ok(t, "logs", "chosen"); !strings.Contains(out, "claude-haiku-test") || !strings.Contains(out, "claude-opus-test") {
		t.Errorf("logs = %q", out)
	}

	for _, bad := range []string{"gpt", "--dangerously-skip-permissions", "opus;ls", "Opus"} {
		stdout, _, code := boxherd(t, "", "run", "mini", "hi", "--name", "bad", "--model="+bad, "--json")
		if code == 0 || decode[errorReply](t, stdout).Error.Code != "bad_model" {
			t.Errorf("--model=%s: %d %s", bad, code, stdout)
		}
	}
	// Nothing was started or reserved by those.
	ok(t, "run", "mini", "hi", "--name", "bad")
}
