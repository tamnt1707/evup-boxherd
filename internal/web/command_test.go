package web

import (
	"context"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"boxherd/internal/core"
)

// commandHost is a server whose binary and link are in temporary directories,
// with names that would break an unquoted shell command.
func commandHost(t *testing.T) (a *api, link, exe string) {
	t.Helper()
	a = newAPI(t)
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	exe = filepath.Join(root, `My "Apps" it's $HOME;x`, "Boxherd")
	writeExecutable(t, exe)
	link = filepath.Join(root, "usr local", "bin", "boxherd")
	a.s.sys.cli.link = link
	a.s.sys.cli.exe = func() (string, error) { return exe, nil }
	a.s.sys.elevate = func(context.Context, string) error {
		t.Error("asked for administrator rights")
		return nil
	}
	return a, link, exe
}

func writeExecutable(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
}

func symlink(t *testing.T, target, link string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
}

func commandState(a *api) commandView {
	a.t.Helper()
	var v struct {
		Command *commandView `json:"command"`
	}
	a.call("GET", "/api/state", "", &v)
	if v.Command == nil {
		a.t.Fatal("no command in the state")
	}
	return *v.Command
}

func pointsTo(t *testing.T, link, want string) {
	t.Helper()
	if got, err := os.Readlink(link); err != nil || got != want {
		t.Errorf("link is %q (%v), want %q", got, err, want)
	}
}

func TestCommandInstallAndRemove(t *testing.T) {
	a, link, exe := commandHost(t)
	if got := commandState(a); got != (commandView{State: "none", Path: link}) {
		t.Errorf("before: %+v", got)
	}
	// The directory does not exist yet.
	a.call("POST", "/api/command", `{}`, nil)
	pointsTo(t, link, exe)
	if got := commandState(a); got.State != "installed" {
		t.Errorf("installed: %+v", got)
	}
	a.call("POST", "/api/command", `{}`, nil) // again changes nothing
	a.call("DELETE", "/api/command", "", nil)
	if _, err := os.Lstat(link); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("still there: %v", err)
	}
	a.fails("DELETE", "/api/command", "", http.StatusBadRequest, "command_not_ours")
}

func TestCommandTakesNoPath(t *testing.T) {
	a, link, _ := commandHost(t)
	a.fails("POST", "/api/command", `{"path":"/tmp/evil"}`, http.StatusBadRequest, "bad_request")
	if _, err := os.Lstat(link); err == nil {
		t.Error("installed")
	}
}

func TestCommandAnotherLink(t *testing.T) {
	a, link, exe := commandHost(t)
	other := filepath.Join(t.TempDir(), "gone")
	symlink(t, other, link)

	if got := commandState(a); got.State != "link" || got.Target != other {
		t.Errorf("got %+v", got)
	}
	a.fails("POST", "/api/command", `{}`, http.StatusBadRequest, "command_taken")
	a.fails("DELETE", "/api/command", "", http.StatusBadRequest, "command_not_ours")
	pointsTo(t, link, other)

	a.call("POST", "/api/command", `{"replace":true}`, nil)
	pointsTo(t, link, exe)
	if left, _ := os.ReadDir(filepath.Dir(link)); len(left) != 1 {
		t.Errorf("left behind: %v", left)
	}
}

func TestCommandNeverOverwritesAFile(t *testing.T) {
	a, link, _ := commandHost(t)
	writeExecutable(t, link)

	if got := commandState(a); got.State != "file" {
		t.Errorf("got %+v", got)
	}
	a.fails("POST", "/api/command", `{"replace":true}`, http.StatusBadRequest, "command_taken")
	a.fails("DELETE", "/api/command", "", http.StatusBadRequest, "command_not_ours")
	if b, err := os.ReadFile(link); err != nil || string(b) != "#!/bin/sh\n" {
		t.Errorf("file changed: %q %v", b, err)
	}
}

// A binary installed at the link's place without the app is already there.
func TestCommandIsTheBinaryItself(t *testing.T) {
	a, link, _ := commandHost(t)
	writeExecutable(t, link)
	a.s.sys.cli.exe = func() (string, error) { return link, nil }
	if got := commandState(a); got.State != "self" {
		t.Errorf("got %+v", got)
	}
	a.call("POST", "/api/command", `{}`, nil)
	a.fails("DELETE", "/api/command", "", http.StatusBadRequest, "command_not_ours")
	if info, err := os.Lstat(link); err != nil || !info.Mode().IsRegular() {
		t.Errorf("binary changed: %v %v", info, err)
	}
}

func TestCommandFromADiskImage(t *testing.T) {
	a, link, _ := commandHost(t)
	a.s.sys.cli.goos = "darwin"
	a.s.sys.cli.readOnly = func(path string) bool { return strings.HasPrefix(path, "/Volumes/Boxherd/") }
	a.s.sys.cli.exe = func() (string, error) { return "/Volumes/Disk/Boxherd.app/Contents/MacOS/Boxherd", nil }
	if got := commandState(a); got.State != "none" {
		t.Errorf("a disk that can be written to: %+v", got)
	}
	for _, exe := range []string{
		"/Volumes/Boxherd/Boxherd.app/Contents/MacOS/Boxherd",
		"/private/var/folders/x/T/AppTranslocation/1A2B/d/Boxherd.app/Contents/MacOS/Boxherd",
	} {
		a.s.sys.cli.exe = func() (string, error) { return exe, nil }
		if got := commandState(a); got.State != "unavailable" {
			t.Errorf("%s: %+v", exe, got)
		}
		a.fails("POST", "/api/command", `{}`, http.StatusBadRequest, "command_unavailable")
		if _, err := os.Lstat(link); err == nil {
			t.Error("installed")
		}
	}
}

func TestCommandShadowedByAnother(t *testing.T) {
	a, _, exe := commandHost(t)
	other := filepath.Join(os.Getenv("HOME"), ".local", "bin", "boxherd")
	writeExecutable(t, other)
	if got := commandState(a); got.Shadow != other {
		t.Errorf("got %+v", got)
	}
	// The same binary under another name does not shadow itself.
	if err := os.Remove(other); err != nil {
		t.Fatal(err)
	}
	symlink(t, exe, other)
	if got := commandState(a); got.Shadow != "" {
		t.Errorf("got %+v", got)
	}
}

// locked makes dir unwritable and returns an elevate that, like an
// administrator, can write it and runs the command in a real shell.
func locked(t *testing.T, dir string) func(context.Context, string) error {
	t.Helper()
	if os.Getuid() == 0 {
		t.Skip("root writes anywhere")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
	return func(ctx context.Context, command string) error {
		if err := os.Chmod(dir, 0o755); err != nil {
			return err
		}
		defer func() { _ = os.Chmod(dir, 0o555) }()
		if out, err := exec.CommandContext(ctx, "/bin/sh", "-c", command).CombinedOutput(); err != nil {
			return core.E("elevate_failed", "detail", string(out))
		}
		return nil
	}
}

func TestCommandWithAdministratorRights(t *testing.T) {
	a, link, exe := commandHost(t)
	a.s.sys.elevate = locked(t, filepath.Dir(link))

	var got commandResult
	a.call("POST", "/api/command", `{}`, &got)
	if got.Manual != "" {
		t.Errorf("manual %q", got.Manual)
	}
	pointsTo(t, link, exe)
	a.call("DELETE", "/api/command", "", &got)
	if _, err := os.Lstat(link); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("still there: %v", err)
	}
}

func TestCommandReplaceWithAdministratorRights(t *testing.T) {
	a, link, exe := commandHost(t)
	// A link to a directory must be replaced, not filled.
	dir := t.TempDir()
	symlink(t, dir, link)
	a.s.sys.elevate = locked(t, filepath.Dir(link))
	a.call("POST", "/api/command", `{"replace":true}`, nil)
	pointsTo(t, link, exe)
	if left, _ := os.ReadDir(dir); len(left) != 0 {
		t.Errorf("written into the directory: %v", left)
	}
}

// Between the check and the password, something else may take the place.
func TestCommandScriptNeverOverwritesAFile(t *testing.T) {
	a, link, _ := commandHost(t)
	run := locked(t, filepath.Dir(link))
	a.s.sys.elevate = func(ctx context.Context, command string) error {
		if err := os.Chmod(filepath.Dir(link), 0o755); err != nil {
			return err
		}
		writeExecutable(t, link)
		return run(ctx, command)
	}
	for _, body := range []string{`{}`, `{"replace":true}`} {
		a.fails("POST", "/api/command", body, http.StatusBadRequest, "elevate_failed")
		if b, err := os.ReadFile(link); err != nil || string(b) != "#!/bin/sh\n" {
			t.Errorf("file changed: %q %v", b, err)
		}
		_ = os.Chmod(filepath.Dir(link), 0o755)
		_ = os.Remove(link)
		_ = os.Chmod(filepath.Dir(link), 0o555)
	}
}

func TestCommandPasswordCancelled(t *testing.T) {
	a, link, _ := commandHost(t)
	locked(t, filepath.Dir(link))
	a.s.sys.elevate = func(context.Context, string) error { return core.E("elevate_cancelled") }
	for _, goos := range []string{"darwin", "linux"} {
		a.s.sys.cli.goos = goos
		a.fails("POST", "/api/command", `{}`, http.StatusBadRequest, "elevate_cancelled")
		if got := commandState(a); got.State != "none" {
			t.Errorf("got %+v", got)
		}
	}
}

func TestCommandWithoutADialog(t *testing.T) {
	a, link, exe := commandHost(t)
	run := locked(t, filepath.Dir(link))
	a.s.sys.cli.goos = "linux"
	check := func() {
		t.Helper()
		var got commandResult
		a.call("POST", "/api/command", `{}`, &got)
		script, ok := strings.CutPrefix(got.Manual, "sudo ")
		if !ok {
			t.Fatalf("manual %q", got.Manual)
		}
		// What is shown to the person does the job when they run it.
		if err := run(t.Context(), script); err != nil {
			t.Fatal(err)
		}
		pointsTo(t, link, exe)
		a.s.sys.cli.dialog = func() bool { return true }
		a.s.sys.elevate = run
		a.call("DELETE", "/api/command", "", nil)
	}
	// No pkexec at all.
	a.s.sys.cli.dialog = func() bool { return false }
	check()
	// pkexec with nobody to show the dialog.
	a.s.sys.cli.dialog = func() bool { return true }
	a.s.sys.elevate = func(context.Context, string) error { return core.E("elevate_failed", "detail", "no agent") }
	check()
}

func TestElevateError(t *testing.T) {
	for out, want := range map[string]string{
		"0:1: execution error: User canceled. (-128)":                "elevate_cancelled",
		"Error executing command as another user: Request dismissed": "elevate_cancelled",
		"ln: File exists": "elevate_failed",
	} {
		if got := elevateError(out).Code; got != want {
			t.Errorf("%q: %s", out, got)
		}
	}
}
