package web

import (
	"context"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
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
	var launched [][]string
	a.s.sys.openTerminal = func(_ []string, argv ...string) error {
		launched = append(launched, argv)
		return nil
	}

	var got terminalAnswer
	// Nothing sent by the page may reach the command.
	a.call("POST", "/api/token/terminal", `{"command":"rm -rf /","claude":"/tmp/evil"}`, &got)
	if !got.Opened || got.Command != "claude setup-token" {
		t.Errorf("got %+v", got)
	}
	if len(launched) != 1 || !slices.Equal(launched[0], []string{"/fake/claude", "setup-token"}) {
		t.Errorf("launched %q", launched)
	}

	a.s.sys.openTerminal = func([]string, ...string) error { return errors.New("no terminal") }
	a.call("POST", "/api/token/terminal", "", &got)
	if got.Opened || got.Command != "claude setup-token" {
		t.Errorf("failed opener: got %+v", got)
	}

	a.s.sys.findClaude = func() string { return "" }
	a.s.sys.openTerminal = func([]string, ...string) error {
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
	a.s.sys.openTerminal = func([]string, ...string) error {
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
	err := openInTerminal(t.Context(), "darwin", nil, []string{claude, "setup-token"}, func(ctx context.Context, path string) error {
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
	if err := openInTerminal(t.Context(), "darwin", nil, []string{"/fake/claude"}, keep, 10*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the script to be removed", gone)

	// Not opened: removed at once.
	err := openInTerminal(t.Context(), "darwin", nil, []string{"/fake/claude"}, func(ctx context.Context, path string) error {
		_ = keep(ctx, path)
		return errors.New("refused")
	}, time.Hour)
	if err == nil || !gone() {
		t.Errorf("err %v, removed %v", err, gone())
	}
}

func TestNoTerminalOutsideMacOS(t *testing.T) {
	isolate(t)
	err := openInTerminal(t.Context(), "linux", nil, []string{"/fake/claude"}, func(context.Context, string) error {
		t.Error("opened")
		return nil
	}, time.Hour)
	if err == nil || !strings.Contains(err.Error(), "terminal") {
		t.Errorf("got %v", err)
	}
}

func TestLoginTerminal(t *testing.T) {
	a, _ := hostWith(t)
	a.s.sys.cli.exe = func() (string, error) { return "/Apps/My Boxherd", nil }
	a.s.sys.cli.link = filepath.Join(t.TempDir(), "boxherd")
	var env, argv []string
	a.s.sys.openTerminal = func(e []string, v ...string) error {
		env, argv = e, v
		return nil
	}
	t.Setenv("BOXHERD_HOME", core.Home())

	var got terminalAnswer
	// Nothing sent by the page may reach the command.
	a.call("POST", "/api/machines/gpu/login/terminal", `{"command":"rm -rf /","alias":"x;id"}`, &got)
	if !got.Opened || !slices.Equal(argv, []string{"/Apps/My Boxherd", "setup", "gpu", "--login"}) {
		t.Fatalf("%+v %q", got, argv)
	}
	if !slices.Equal(env, []string{"BOXHERD_HOME=" + core.Home()}) {
		t.Errorf("env %q", env)
	}
	// The command to copy runs even where there is no "boxherd" on PATH.
	if !strings.Contains(got.Command, "'/Apps/My Boxherd' setup gpu --login") ||
		!strings.HasPrefix(got.Command, "BOXHERD_HOME=") {
		t.Errorf("command %q", got.Command)
	}

	argv = nil
	a.fails("POST", "/api/machines/nope/login/terminal", "", 404, "unknown_machine")
	a.fails("POST", "/api/machines/x%3Bid/login/terminal", "", 404, "unknown_machine")
	if argv != nil {
		t.Errorf("opened %q", argv)
	}
	a.s.sys.openTerminal = func([]string, ...string) error { return errors.New("no terminal") }
	a.call("POST", "/api/machines/gpu/login/terminal", "", &got)
	if got.Opened || got.Command == "" {
		t.Errorf("%+v", got)
	}
}

func TestTerminalScriptPassesTheStateDirectory(t *testing.T) {
	isolate(t)
	record := filepath.Join(t.TempDir(), "out")
	exe := filepath.Join(t.TempDir(), "it's boxherd")
	if err := os.WriteFile(exe, []byte("#!/bin/sh\nprintf '%s|' \"$BOXHERD_HOME\" \"$@\" > \""+record+"\"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	home := `/tmp/a "b" $(id) 'c'`
	err := openInTerminal(t.Context(), "darwin", []string{"BOXHERD_HOME=" + home}, []string{exe, "setup", "gpu", "--login"},
		func(ctx context.Context, path string) error { return exec.CommandContext(ctx, path).Run() }, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(record); err != nil || string(got) != home+"|setup|gpu|--login|" {
		t.Errorf("got %q, %v", got, err)
	}
}
