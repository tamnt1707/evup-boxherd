// Package cli is the command line interface of both roles.
package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"os"
	"regexp"
	"strings"

	"golang.org/x/term"

	"boxherd/internal/core"
	"boxherd/internal/i18n"
)

// IO is the terminal a command talks to. Tests replace it.
type IO struct {
	In       io.Reader
	Out, Err io.Writer

	InTTY, OutTTY, ErrTTY bool
	// ReadSecret reads a line from the terminal without echoing it.
	ReadSecret func(ctx context.Context) (string, error)
	// Interactive runs a program attached to the terminal.
	Interactive func(ctx context.Context, name string, args ...string) error
	// Discard drops what was typed and not read yet. Nil does nothing.
	Discard func()
}

// System is the process's own terminal.
func System() IO {
	tty := func(f *os.File) bool { return term.IsTerminal(int(f.Fd())) }
	return IO{
		In: os.Stdin, Out: os.Stdout, Err: os.Stderr,
		InTTY: tty(os.Stdin), OutTTY: tty(os.Stdout), ErrTTY: tty(os.Stderr),
		ReadSecret:  readSecret,
		Interactive: interactive,
		Discard:     func() { discardTerminalInput(int(os.Stdin.Fd())) },
	}
}

// app is the state of one invocation.
type app struct {
	IO
	ctx  context.Context
	p    *i18n.Printer
	json bool

	reader *bufio.Reader // of In, once a question has been asked
}

// command is one subcommand. setup registers its flags and returns its body.
type command struct {
	name  string
	group string // empty for commands hidden from help
	args  string // syntax shown in help
	min   int
	max   int // -1: any number
	setup func(a *app, f *flag.FlagSet) func(args []string) error
}

var groups = []string{"start", "machines", "jobs", "other"}

func commands() []command {
	return []command{
		{"init", "start", "", 0, 0, cmdInit},
		{"invite", "start", "[--ttl 10m]", 0, 0, cmdInvite},
		{"accept", "start", "[--ttl 10m]", 0, 0, cmdAccept},
		{"join", "start", "[<invite>|<address>] [--alias name] [--yes] [--list]", 0, 1, cmdJoin},
		{"setup", "start", "<alias> [--login]", 1, 1, cmdSetup},
		{"logout", "start", "<alias> [--yes]", 1, 1, cmdLogout},
		{"leave", "start", "[--yes]", 0, 0, cmdLeave},

		{"ls", "machines", "[--watch]", 0, 0, cmdList},
		{"describe", "machines", "<alias> <text>", 2, -1, cmdDescribe},
		{"tag", "machines", "<alias> [tag...]", 1, -1, cmdTag},
		{"rename", "machines", "<alias> <new>", 2, 2, cmdRename},
		{"awake", "machines", "[<alias>] off|jobs|always", 1, 2, cmdAwake},
		{"project", "machines", "add <alias>:<name> <path> | rm <alias>:<name> | ls [<alias>]", 1, 3, cmdProject},
		{"rm", "machines", "<alias> [--yes]", 1, 1, cmdRemove},
		{"forget", "machines", "<alias> [--yes]", 1, 1, cmdForget},

		{"run", "jobs", `<target> "<prompt>" [--name job] [--model m] [--detach] [--worktree]`, 2, 2, cmdRun},
		{"reply", "jobs", `<job> "<prompt>" [--model m] [--detach]`, 2, 2, cmdReply},
		{"jobs", "jobs", "", 0, 0, cmdJobs},
		{"logs", "jobs", "<job> [--follow] [--turn n]", 1, 1, cmdLogs},
		{"wait", "jobs", "<job>", 1, 1, cmdWait},
		{"stop", "jobs", "<job>", 1, 1, cmdStop},

		{"ui", "other", "[--port n] [--no-open]", 0, 0, cmdUI},
		{"mcp", "other", "", 0, 0, cmdMCP},
		{"update", "other", "[--check] [--yes]", 0, 0, cmdUpdate},
		{"token", "other", "set|clear|status", 1, 1, cmdToken},
		{"version", "other", "", 0, 0, cmdVersion},
		{"help", "other", "[command]", 0, 1, cmdHelp},

		// Run by boxherd itself.
		{"agent", "", "", 0, 0, cmdAgent},
		{"service", "", "", 0, 0, cmdService},
		{"job-run", "", "<job> <turn>", 2, 2, cmdJobRun},
	}
}

// reported is a failure the command has already shown; only its exit code is left.
type reported struct{ err error }

func (r reported) Error() string { return r.err.Error() }
func (r reported) Unwrap() error { return r.err }

// Run executes one command line and returns the exit code.
func Run(ctx context.Context, args []string, stdio IO) int {
	a := &app{IO: stdio, ctx: ctx}
	lang, langErr := language(args)
	a.p = i18n.New(lang)
	// Set early, so that a mistake in the command line is reported as asked.
	a.json = hasFlag(args, "json")

	err := langErr
	if err == nil {
		err = a.dispatch(args)
	}
	var done reported
	if err != nil && !errors.As(err, &done) {
		a.printError(err)
	}
	return core.ExitCode(err)
}

// commandName splits the command from a line that may start with global flags.
func commandName(args []string) (name string, rest []string) {
	for i := 0; i < len(args); i++ {
		switch arg := args[i]; {
		case arg == "--lang" || arg == "-lang":
			i++
		case strings.HasPrefix(arg, "-"):
		default:
			return arg, append(append([]string{}, args[:i]...), args[i+1:]...)
		}
	}
	return "", args
}

func (a *app) dispatch(args []string) error {
	name, rest := commandName(args)
	switch {
	case name == "" && hasFlag(args, "version"):
		name, rest = "version", nil
	case name == "":
		name, rest = "help", nil
	}
	for _, c := range commands() {
		if c.name == name {
			return a.execute(c, rest)
		}
	}
	return core.E("usage", "detail", a.p.T("cli.unknown_command", "name", name)+". "+a.p.T("cli.more"))
}

func (a *app) execute(c command, args []string) error {
	f, body := a.flags(c)
	positional, err := parseInterleaved(f, args)
	if errors.Is(err, flag.ErrHelp) {
		a.commandHelp(c)
		return nil
	}
	if err != nil {
		return core.E("usage", "detail", a.flagError(err))
	}
	if len(positional) < c.min || c.max >= 0 && len(positional) > c.max {
		return core.E("usage", "detail", a.p.T("cli.wrong_args", "name", c.name))
	}
	return body(positional)
}

func (a *app) flags(c command) (*flag.FlagSet, func([]string) error) {
	f := flag.NewFlagSet(c.name, flag.ContinueOnError)
	f.SetOutput(io.Discard)
	f.BoolVar(&a.json, "json", a.json, a.p.T("cli.flag.json"))
	f.String("lang", a.p.Lang, a.p.T("cli.flag.lang")) // read by language
	return f, c.setup(a, f)
}

// The flag package reports mistakes only as English sentences.
var flagErrors = []struct {
	key string
	re  *regexp.Regexp
}{
	{"unknown", regexp.MustCompile(`^flag provided but not defined: -(?P<flag>.+)$`)},
	{"missing", regexp.MustCompile(`^flag needs an argument: -(?P<flag>.+)$`)},
	{"invalid", regexp.MustCompile(`^invalid (?:boolean )?value (?P<value>".*") for (?:flag )?-(?P<flag>[^:]+):`)},
}

func (a *app) flagError(err error) string {
	for _, f := range flagErrors {
		match := f.re.FindStringSubmatch(err.Error())
		if match == nil {
			continue
		}
		var args []any
		for i, name := range f.re.SubexpNames()[1:] {
			value := match[i+1]
			switch name {
			case "flag":
				value = "--" + value
			case "value":
				value = strings.Trim(value, `"`)
			}
			args = append(args, name, value)
		}
		return a.p.T("cli.flagerr."+f.key, args...)
	}
	return err.Error()
}

// parseInterleaved accepts flags before, between and after positional
// arguments. Everything after "--" is positional.
func parseInterleaved(f *flag.FlagSet, args []string) ([]string, error) {
	var positional []string
	for {
		if err := f.Parse(args); err != nil {
			return nil, err
		}
		rest := f.Args()
		if used := len(args) - len(rest); used > 0 && args[used-1] == "--" {
			return append(positional, rest...), nil
		}
		if len(rest) == 0 {
			return positional, nil
		}
		positional = append(positional, rest[0])
		args = rest[1:]
	}
}

// flagValue finds a global flag before the whole line is parsed.
func flagValue(args []string, name string) (value string, found bool) {
	for i, arg := range args {
		if arg == "--" {
			break
		}
		key, v, hasValue := strings.Cut(strings.TrimLeft(arg, "-"), "=")
		if !strings.HasPrefix(arg, "-") || key != name {
			continue
		}
		if !hasValue && i+1 < len(args) {
			v = args[i+1]
		}
		value, found = v, true
	}
	return value, found
}

func hasFlag(args []string, name string) bool {
	for _, arg := range args {
		if arg == "--" {
			break
		}
		if strings.HasPrefix(arg, "-") && strings.TrimLeft(arg, "-") == name {
			return true
		}
	}
	return false
}

// language picks --lang, then BOXHERD_LANG, the saved setting and the system.
func language(args []string) (string, error) {
	saved := func() string {
		if v := os.Getenv("BOXHERD_LANG"); v != "" {
			return v
		}
		if v := core.LoadConfig().Lang; v != "" {
			return v
		}
		return i18n.Detect()
	}
	v, ok := flagValue(args, "lang")
	if !ok {
		return saved(), nil
	}
	if v != "en" && v != "vi" {
		return saved(), core.E("usage", "detail", "--lang en|vi")
	}
	return v, nil
}

// message renders an error in the user's language.
func (a *app) message(e *core.Error) string {
	var args []any
	for k, v := range e.Args {
		if k == "valid" && v == "" {
			v = "—"
		}
		args = append(args, k, v)
	}
	text := a.p.T("err."+e.Code, args...)
	if text == "err."+e.Code {
		text = e.Error()
	}
	if m := e.Args["machine"]; m != "" && !strings.Contains(text, m) {
		text = m + ": " + text
	}
	return clean(text)
}

// failure is an error as JSON output shows it.
type failure struct {
	Code    string            `json:"code"`
	Args    map[string]string `json:"args,omitempty"`
	Message string            `json:"message"`
}

func (a *app) failure(err error) *failure {
	e := core.AsError(err)
	return &failure{e.Code, e.Args, a.message(e)}
}

func (a *app) printError(err error) {
	// After Ctrl-C, whatever failed first is noise.
	if a.ctx.Err() != nil {
		err = core.E("interrupted")
	}
	if a.json {
		_ = json.NewEncoder(a.Out).Encode(map[string]any{"error": a.failure(err)})
		return
	}
	a.errorf("%s: %s", a.style(a.ErrTTY, red, a.p.T("cli.error")), a.message(core.AsError(err)))
}
