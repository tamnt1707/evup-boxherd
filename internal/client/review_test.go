package client

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"boxherd/internal/core"
)

// stubs puts scripts on PATH, ahead of the system's tools.
func stubs(t *testing.T, scripts map[string]string) {
	t.Helper()
	bin := t.TempDir()
	for name, body := range scripts {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"+body+"\n"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin+":/bin:/usr/bin")
}

func TestTailRedactsBeforeCutting(t *testing.T) {
	const secret = "sk-ant-oat01-SECRETSECRETSECRET"
	for n := range len(secret) + 5 { // every place the cut can fall
		if got := tail("error "+secret+" end", n+1); strings.Contains(got, "SECRET") || strings.Contains(got, "CRET") {
			t.Fatalf("tail(%d) leaked: %q", n+1, got)
		}
	}
}

func TestJobStartNeedsARecentClaude(t *testing.T) {
	isolate(t)
	for script, want := range map[string]string{
		`echo "1.0.0 (Claude Code)"`: "claude_old",
		`exit 1`:                     "claude_failing",
	} {
		stubs(t, map[string]string{"claude": script})
		if _, err := StartJob(core.JobStart{Name: "a", Prompt: "p"}); core.AsError(err).Code != want {
			t.Errorf("%s: %v, want %s", script, err, want)
		}
	}
}

func TestRejectedLoginIsRemembered(t *testing.T) {
	isolate(t)
	stubs(t, map[string]string{"claude": `case "$1" in
--version) echo 2.1.300 ;;
auth) echo '{"loggedIn":true}' ;;
*) case "$*" in
   *"output-format json"*) echo '{"is_error":false,"result":"OK"}' ;;
   *) echo '{"type":"result","is_error":true,"result":"API Error: 401 authentication_error"}' ;;
   esac ;;
esac`})
	if err := (core.Config{Paired: &core.Pairing{HostID: "h-test"}, Awake: "off"}).Save(); err != nil {
		t.Fatal(err)
	}
	if err := core.WriteFile(tokenPath(), []byte("revoked\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if s := Status(context.Background()); !s.LoggedIn {
		t.Fatalf("before the job: %+v", s)
	}
	// Run one turn by hand: this process plays the detached runner.
	if err := core.WriteJSON(filepath.Join(jobDir("j"), "meta.json"), jobMeta{Name: "j", Dir: t.TempDir()}); err != nil {
		t.Fatal(err)
	}
	if err := core.WriteFile(filepath.Join(turnDir("j", 1), "prompt.txt"), []byte("hi"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := RunTurn("j", 1); err != nil {
		t.Fatal(err)
	}
	if s := Status(context.Background()); s.LoggedIn || s.Problem != "logged_out" {
		t.Errorf("after an auth failure: %+v", s)
	}
	if _, err := StartJob(core.JobStart{Name: "next", Prompt: "p"}); core.AsError(err).Code != "login_required" {
		t.Errorf("start: %v", err)
	}
	if _, err := Setup(context.Background(), SetupParams{Token: "fresh"}); err != nil {
		t.Fatal(err)
	}
	if s := Status(context.Background()); !s.LoggedIn || s.Problem != "" {
		t.Errorf("after setup: %+v", s)
	}
}

func TestWorktreeKeepsTheSubdirectory(t *testing.T) {
	isolate(t)
	repo := t.TempDir()
	run := func(args ...string) {
		cmd := exec.Command("git", append([]string{"-C", repo, "-c", "user.name=t", "-c", "user.email=t@example.invalid"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s", args, out)
		}
	}
	run("init", "-q")
	if err := core.WriteFile(filepath.Join(repo, "services", "api", "main.go"), []byte("package main\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	run("add", ".")
	run("commit", "-qm", "init")

	dir, err := addWorktree(filepath.Join(repo, "services", "api"), "one")
	if err != nil || !strings.HasSuffix(dir, filepath.Join("worktrees", "one", "services", "api")) {
		t.Fatalf("dir = %q, %v", dir, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "main.go")); err != nil {
		t.Error(err)
	}
	// A subdirectory with nothing committed does not exist in a worktree.
	empty := filepath.Join(repo, "scratch")
	if err := os.Mkdir(empty, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := addWorktree(empty, "two"); core.AsError(err).Code != "bad_dir" {
		t.Errorf("err = %v", err)
	}
	if _, err := os.Stat(core.Path("worktrees", "two")); !os.IsNotExist(err) {
		t.Error("the unusable worktree was left behind")
	}
}

func TestLingerFailureIsReported(t *testing.T) {
	isolate(t)
	stubs(t, map[string]string{"loginctl": "echo denied >&2; exit 1", "systemctl": "exit 0"})
	err := installSystemd("/x/boxherd", "")
	if e := core.AsError(err); e.Code != "linger_failed" || !strings.Contains(e.Args["detail"], "denied") {
		t.Errorf("err = %v", err)
	}
	stubs(t, map[string]string{"loginctl": "exit 0", "systemctl": "exit 0"})
	if err := installSystemd("/x/boxherd", ""); err != nil {
		t.Error(err)
	}
}

func TestWaitHostKeys(t *testing.T) {
	isolate(t)
	dir := t.TempDir()
	t.Setenv("BOXHERD_HOSTKEY_DIR", dir)
	if _, err := waitHostKeys(context.Background(), 0); core.AsError(err).Code != "no_host_key" {
		t.Fatalf("err = %v", err)
	}
	key := testPublicKey(t)
	go func() { // the SSH server creates its key a moment after starting
		time.Sleep(700 * time.Millisecond)
		_ = core.WriteFile(filepath.Join(dir, "ssh_host_ed25519_key.pub"), []byte(key+"\n"), 0o600)
	}()
	if keys, err := waitHostKeys(context.Background(), 10*time.Second); err != nil || len(keys) != 1 {
		t.Errorf("keys = %v, %v", keys, err)
	}
}
