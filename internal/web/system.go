package web

import (
	"context"
	"os/exec"
	"runtime"
	"strings"

	"boxherd/internal/core"
)

// elevateCommand asks the desktop for administrator rights. The shell command is
// passed as its own argument, so it is never quoted into another language.
func elevateCommand(goos, command string) (string, []string) {
	if goos == "darwin" {
		return "/usr/bin/osascript", []string{
			"-e", "on run argv",
			"-e", "do shell script (item 1 of argv) with administrator privileges",
			"-e", "end run",
			command,
		}
	}
	return "pkexec", []string{"/bin/sh", "-c", command}
}

// elevate runs command as administrator. The password goes to the system's own
// dialog and never reaches boxherd. On failure Join falls back to instructions.
func elevate(ctx context.Context, command string) error {
	name, args := elevateCommand(runtime.GOOS, command)
	out, err := exec.CommandContext(ctx, name, args...).CombinedOutput()
	if err != nil {
		return core.E("elevate_failed", "detail", strings.TrimSpace(string(out)))
	}
	return nil
}

func openBrowser(url string) {
	name := "xdg-open"
	if runtime.GOOS == "darwin" {
		name = "open"
	}
	cmd := exec.Command(name, url)
	if cmd.Start() == nil {
		go func() { _ = cmd.Wait() }()
	}
}
