package web

import (
	"context"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"

	"boxherd/internal/core"
	"boxherd/internal/host"
	"boxherd/internal/update"
)

// commandLink is where Settings puts the boxherd command.
const commandLink = "/usr/local/bin/boxherd"

// commandSystem is where the command goes and what it points to. No request
// can change either.
type commandSystem struct {
	link   string
	exe    func() (string, error)
	dialog func() bool // whether elevate has a dialog to show
	goos   string
	// readOnly reports whether a file is on a volume that cannot be written to.
	readOnly func(path string) bool
}

func realCommandSystem() commandSystem {
	return commandSystem{
		link: commandLink,
		exe:  os.Executable,
		dialog: func() bool {
			if runtime.GOOS == "darwin" {
				return true
			}
			_, err := exec.LookPath("pkexec")
			return err == nil
		},
		goos:     runtime.GOOS,
		readOnly: update.ReadOnly,
	}
}

// commandView is what Settings shows about the command.
type commandView struct {
	// State is "none", "installed" (our link), "self" (this binary is there
	// itself), "link" (a link to something else), "file" (not ours to touch) or
	// "unavailable" (this binary will not stay where it is).
	State  string `json:"state"`
	Path   string `json:"path"`
	Target string `json:"target,omitempty"` // of another link
	Shadow string `json:"shadow,omitempty"` // another boxherd found first
}

// commandResult is the answer to a change. Manual is what the person has to
// run themselves, when there is no way to ask for administrator rights.
type commandResult struct {
	Manual string `json:"manual,omitempty"`
}

// inspect reports the state of the command and the binary it should run.
func (c commandSystem) inspect() (commandView, string, error) {
	v := commandView{State: "none", Path: c.link}
	exe, err := c.exe()
	if err != nil {
		return v, "", err
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	self, _ := os.Stat(exe) // nil matches nothing
	same := func(path string) bool {
		info, err := os.Stat(path)
		return err == nil && self != nil && os.SameFile(info, self)
	}

	info, err := os.Lstat(c.link)
	switch {
	case errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR):
	case err != nil:
		return v, "", err
	case info.Mode()&fs.ModeSymlink != 0:
		if same(c.link) {
			v.State = "installed"
			break
		}
		v.State = "link"
		if v.Target, err = os.Readlink(c.link); err != nil {
			return v, "", err
		}
	case same(c.link):
		v.State = "self"
	default:
		v.State = "file"
	}
	// A disk image, or the copy macOS runs a downloaded app from, goes away.
	if (v.State == "none" || v.State == "link") && c.goos == "darwin" &&
		(c.readOnly(exe) || strings.Contains(exe, "/AppTranslocation/")) {
		v.State = "unavailable"
	}
	// ~/.local/bin usually comes before /usr/local/bin in PATH.
	if home, err := os.UserHomeDir(); err == nil && v.State != "unavailable" {
		other := filepath.Join(home, ".local", "bin", "boxherd")
		if info, err := os.Stat(other); err == nil && info.Mode().IsRegular() && info.Mode()&0o111 != 0 && other != c.link && !same(other) {
			v.Shadow = other
		}
	}
	return v, exe, nil
}

func (s *server) postCommand(r *http.Request) (any, error) {
	var in struct {
		Replace bool `json:"replace"` // replace a link to something else
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	s.command.Lock()
	defer s.command.Unlock()
	c := s.sys.cli
	v, exe, err := c.inspect()
	if err != nil {
		return nil, err
	}
	switch {
	case v.State == "installed" || v.State == "self":
		return commandResult{}, nil
	case v.State == "unavailable":
		return nil, core.E("command_unavailable")
	case v.State == "file" || v.State == "link" && !in.Replace:
		return nil, core.E("command_taken", "path", c.link)
	}

	dir, link := filepath.Dir(c.link), host.ShellQuote(c.link)
	// The script checks again: things may change while the password is typed.
	// It never writes over a file.
	script := "mkdir -p " + host.ShellQuote(dir) + " && [ ! -e " + link + " ] && [ ! -L " + link + " ] && ln -s "
	if v.State == "link" {
		script = "{ [ -L " + link + " ] || [ ! -e " + link + " ]; } && ln -sfn "
	}
	script += host.ShellQuote(exe) + " " + link
	return s.change(r.Context(), script, func() error {
		if v.State == "link" {
			return relink(exe, c.link)
		}
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
		return os.Symlink(exe, c.link) // fails rather than overwrite
	})
}

// relink points an existing link at exe in one step.
func relink(exe, link string) error {
	tmp := link + "." + core.RandomHex(8)
	if err := os.Symlink(exe, tmp); err != nil {
		return err
	}
	defer os.Remove(tmp) // already gone after a successful rename
	info, err := os.Lstat(link)
	if err != nil {
		return err
	}
	if info.Mode()&fs.ModeSymlink == 0 {
		return core.E("command_taken", "path", link)
	}
	return os.Rename(tmp, link)
}

func (s *server) deleteCommand(r *http.Request) (any, error) {
	s.command.Lock()
	defer s.command.Unlock()
	c := s.sys.cli
	v, _, err := c.inspect()
	if err != nil {
		return nil, err
	}
	if v.State != "installed" {
		return nil, core.E("command_not_ours", "path", c.link)
	}
	target, err := os.Readlink(c.link)
	if err != nil {
		return nil, err
	}
	link := host.ShellQuote(c.link)
	script := "[ -L " + link + " ] && [ \"$(readlink " + link + ")\" = " + host.ShellQuote(target) + " ] && rm -f " + link
	return s.change(r.Context(), script, func() error { return os.Remove(c.link) })
}

// change tries without rights first, then runs script as administrator.
func (s *server) change(ctx context.Context, script string, direct func() error) (any, error) {
	err := direct()
	if !errors.Is(err, fs.ErrPermission) {
		return commandResult{}, err
	}
	manual := commandResult{Manual: "sudo sh -c " + host.ShellQuote(script)}
	c := s.sys.cli
	if !c.dialog() {
		return manual, nil
	}
	err = s.sys.elevate(ctx, script)
	switch {
	case err == nil:
		return commandResult{}, nil
	// pkexec also fails where nothing can show its dialog, as over SSH.
	case c.goos != "darwin" && core.AsError(err).Code != "elevate_cancelled":
		return manual, nil
	}
	return nil, err
}
