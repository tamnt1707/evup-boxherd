package web

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"boxherd/internal/core"
	"boxherd/internal/host"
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
		return elevateError(string(out))
	}
	return nil
}

// elevateError tells a dialog the person closed from a command that failed.
func elevateError(out string) *core.Error {
	// What osascript and pkexec say when the dialog is cancelled.
	if strings.Contains(out, "(-128)") || strings.Contains(out, "Request dismissed") {
		return core.E("elevate_cancelled")
	}
	return core.E("elevate_failed", "detail", strings.TrimSpace(out))
}

// setupTokenCommand is what the Get a token button runs, and what the UI shows
// when it cannot. It is fixed: nothing from a request reaches it.
const setupTokenCommand = "claude setup-token"

// terminalScriptLifetime is how long the terminal has to start the script.
const terminalScriptLifetime = time.Minute

// openTerminal runs a command in a terminal window, for the person to sign in
// there. Boxherd does not see what is typed or printed.
func openTerminal(env []string, argv ...string) error {
	return openInTerminal(context.Background(), runtime.GOOS, env, argv,
		func(ctx context.Context, path string) error {
			return exec.CommandContext(ctx, "/usr/bin/open", path).Run()
		}, terminalScriptLifetime)
}

// terminalScript runs argv with env added. Every value is quoted.
func terminalScript(env, argv []string) string {
	script := "#!/bin/sh\nrm -f -- \"$0\"\n"
	for _, pair := range env {
		name, value, _ := strings.Cut(pair, "=")
		script += "export " + name + "=" + host.ShellQuote(value) + "\n"
	}
	words := make([]string, len(argv))
	for i, a := range argv {
		words[i] = host.ShellQuote(a)
	}
	return script + "exec " + strings.Join(words, " ") + "\n"
}

// openInTerminal writes a script that only this user can read and hands it to
// open. A .command file needs no permission to control Terminal. The script
// removes itself when it runs, and is removed after lifetime if it never does.
func openInTerminal(ctx context.Context, goos string, env, argv []string,
	open func(context.Context, string) error, lifetime time.Duration,
) error {
	if goos != "darwin" {
		return errors.New("no terminal to open on " + goos)
	}
	path := core.Path("terminal-" + core.RandomHex(8) + ".command")
	if err := core.WriteFile(path, []byte(terminalScript(env, argv)), 0o700); err != nil {
		return err
	}
	remove := func() { _ = os.Remove(path) }
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := open(ctx, path); err != nil {
		remove()
		return err
	}
	time.AfterFunc(lifetime, remove)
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
