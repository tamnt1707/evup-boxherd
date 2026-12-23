package web

import (
	"context"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"boxherd/internal/core"
)

type terminalAnswer struct {
	Opened  bool   `json:"opened"`
	Command string `json:"command"`
}

func TestTokenTerminal(t *testing.T) {
	a, _ := hostWith(t)
	var launched []string
	a.s.sys.openTerminal = func(claude string) error {
		launched = append(launched, claude)
		return nil
	}

	var got terminalAnswer
	// Nothing sent by the page may reach the command.
	a.call("POST", "/api/token/terminal", `{"command":"rm -rf /","claude":"/tmp/evil"}`, &got)
	if !got.Opened || got.Command != "claude setup-token" {
		t.Errorf("got %+v", got)
	}
	if len(launched) != 1 || launched[0] != "/fake/claude" {
		t.Errorf("launched %q", launched)
	}

	a.s.sys.openTerminal = func(string) error { return errors.New("no terminal") }
	a.call("POST", "/api/token/terminal", "", &got)
	if got.Opened || got.Command != "claude setup-token" {
		t.Errorf("failed opener: got %+v", got)
	}

	a.s.sys.findClaude = func() string { return "" }
	a.s.sys.openTerminal = func(string) error {
		t.Error("opened a terminal without claude")
		return nil
	}
	a.call("POST", "/api/token/terminal", "", &got)
	if got.Opened || got.Command != "claude setup-token" {
		t.Errorf("no claude: got %+v", got)
	}
}

func TestTokenTerminalNeedsSessionToken(t *testing.T) {
	a, _ := hostWith(t)
	a.s.sys.openTerminal = func(string) error {
		t.Error("opened a terminal for a stranger")
		return nil
	}
	code, body := a.request("POST", "/api/token/terminal", "", func(r *http.Request) {
		r.Header.Del("Authorization")
	})
	if code != http.StatusUnauthorized {
		t.Errorf("got %d %s", code, body)
	}
}

func TestTerminalScript(t *testing.T) {
	isolate(t)
	// A stand-in for claude, at a path that needs quoting.
	dir := filepath.Join(t.TempDir(), `it's "my" $HOME dir`)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	claude := filepath.Join(dir, "claude")
	record := filepath.Join(t.TempDir(), "args")
	if err := os.WriteFile(claude, []byte("#!/bin/sh\nprintf '%s|' \"$#\" \"$@\" > \""+record+"\"\n"), 0o700); err != nil {
		t.Fatal(err)
	}

	var script string
	err := openInTerminal(t.Context(), "darwin", claude, func(ctx context.Context, path string) error {
		script = path
		info, err := os.Stat(path)
		if err != nil {
			return err
		}
		if info.Mode().Perm() != 0o700 || filepath.Ext(path) != ".command" || filepath.Dir(path) != core.Home() {
			t.Errorf("script %s has mode %v", path, info.Mode())
		}
		if out, err := exec.CommandContext(ctx, path).CombinedOutput(); err != nil {
			t.Errorf("script: %v %s", err, out)
		}
		return nil
	}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(record); err != nil || string(got) != "1|setup-token|" {
		t.Errorf("claude got %q, %v", got, err)
	}
	// It removes itself as soon as it runs.
	if _, err := os.Stat(script); !os.IsNotExist(err) {
		t.Errorf("script is still there: %v", err)
	}
}

func TestTerminalScriptIsRemoved(t *testing.T) {
	isolate(t)
	var script string
	keep := func(_ context.Context, path string) error { script = path; return nil }
	gone := func() bool { _, err := os.Stat(script); return os.IsNotExist(err) }

	// Never run by the terminal: removed after a while.
	if err := openInTerminal(t.Context(), "darwin", "/fake/claude", keep, 10*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the script to be removed", gone)

	// Not opened: removed at once.
	err := openInTerminal(t.Context(), "darwin", "/fake/claude", func(ctx context.Context, path string) error {
		_ = keep(ctx, path)
		return errors.New("refused")
	}, time.Hour)
	if err == nil || !gone() {
		t.Errorf("err %v, removed %v", err, gone())
	}
}

func TestNoTerminalOutsideMacOS(t *testing.T) {
	isolate(t)
	err := openInTerminal(t.Context(), "linux", "/fake/claude", func(context.Context, string) error {
		t.Error("opened")
		return nil
	}, time.Hour)
	if err == nil || !strings.Contains(err.Error(), "terminal") {
		t.Errorf("got %v", err)
	}
}
