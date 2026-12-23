package cli

import (
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"boxherd/internal/core"
	"boxherd/internal/update"
)

// fakeRelease serves version 9.0.0 and points the command at a program in a
// temporary directory, never at the test binary.
func fakeRelease(t *testing.T) (program string) {
	t.Helper()
	isolate(t)
	const script = "#!/bin/sh\necho '{\"version\":\"9.0.0\"}'\n"
	name := "boxherd-" + runtime.GOOS + "-" + runtime.GOARCH
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/latest"):
			fmt.Fprint(w, `{"tag_name":"v9.0.0"}`)
		case strings.HasSuffix(r.URL.Path, "/SHA256SUMS"):
			fmt.Fprintf(w, "%x  %s\n", sha256.Sum256([]byte(script)), name)
		default:
			fmt.Fprint(w, script)
		}
	}))
	t.Cleanup(server.Close)
	program = filepath.Join(t.TempDir(), "boxherd")
	if err := os.WriteFile(program, []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	old := newUpdater
	t.Cleanup(func() { newUpdater = old })
	newUpdater = func() *update.Client {
		c := old()
		c.API, c.Web, c.Current = server.URL, server.URL, "1.0.0"
		c.Exe = func() (string, error) { return program, nil }
		c.Service = func(string) (bool, error) { return true, nil }
		return c
	}
	return program
}

func TestUpdate(t *testing.T) {
	program := fakeRelease(t)
	changed := func() bool {
		b, err := os.ReadFile(program)
		if err != nil {
			t.Fatal(err)
		}
		return strings.Contains(string(b), "9.0.0")
	}
	for _, tt := range []struct {
		args    string
		exit    int
		output  string
		changed bool
	}{
		{"update --check", core.ExitOK, "Version 9.0.0 is available", false},
		{"update --check --json", core.ExitOK, `"available": true`, false},
		{"update", core.ExitError, "--yes", false}, // no terminal to ask on
		{"update --yes", core.ExitOK, "Updated to 9.0.0", true},
		{"update --yes", core.ExitOK, "already", true},
	} {
		stdout, stderr, code := run(t, strings.Fields(tt.args)...)
		if code != tt.exit || !strings.Contains(stdout+stderr, tt.output) || changed() != tt.changed {
			t.Errorf("boxherd %s: exit %d, changed %v, output %q %q", tt.args, code, changed(), stdout, stderr)
		}
	}
}

func TestUpdateWithoutARelease(t *testing.T) {
	isolate(t)
	old := newUpdater
	t.Cleanup(func() { newUpdater = old })
	newUpdater = func() *update.Client {
		c := old()
		c.API, c.Current = "http://127.0.0.1:1", "1.0.0"
		return c
	}
	stdout, stderr, code := run(t, "update")
	if code != core.ExitError || !strings.Contains(stderr, "Could not check") {
		t.Errorf("exit %d, %q %q", code, stdout, stderr)
	}
}

// A build of one's own is never replaced, and nothing is asked for it.
func TestUpdateOfADevelopmentBuild(t *testing.T) {
	program := fakeRelease(t)
	fake := newUpdater
	for current, want := range map[string]string{"0.0.0-dev": "development build", "1.0.0-rc.1": "cannot be compared"} {
		newUpdater = func() *update.Client {
			c := fake()
			c.Current, c.API = current, "http://127.0.0.1:1"
			return c
		}
		for _, args := range []string{"update --check", "update --yes"} {
			stdout, stderr, code := run(t, strings.Fields(args)...)
			if code != core.ExitOK || !strings.Contains(stdout, want) || strings.Contains(stdout, "up to date") {
				t.Errorf("%s %s: exit %d, %q %q", current, args, code, stdout, stderr)
			}
		}
	}
	if b, err := os.ReadFile(program); err != nil || strings.Contains(string(b), "9.0.0") {
		t.Errorf("replaced: %v", err)
	}
}
