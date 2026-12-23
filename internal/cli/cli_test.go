package cli

import (
	"bytes"
	"context"
	"flag"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"boxherd/internal/core"
	"boxherd/internal/i18n"
)

func TestParseInterleaved(t *testing.T) {
	for _, tt := range []struct {
		args, want []string
		name       string
		yes        bool
	}{
		{[]string{"a", "b"}, []string{"a", "b"}, "", false},
		{[]string{"--yes", "a", "--name", "n", "b"}, []string{"a", "b"}, "n", true},
		{[]string{"a", "--name=n"}, []string{"a"}, "n", false},
		{[]string{"a", "--", "--yes", "-x"}, []string{"a", "--yes", "-x"}, "", false},
		{[]string{"--", "--name"}, []string{"--name"}, "", false},
	} {
		f := flag.NewFlagSet("t", flag.ContinueOnError)
		name, yes := f.String("name", "", ""), f.Bool("yes", false, "")
		got, err := parseInterleaved(f, tt.args)
		if err != nil || !slices.Equal(got, tt.want) || *name != tt.name || *yes != tt.yes {
			t.Errorf("%q: %q name=%q yes=%v %v", tt.args, got, *name, *yes, err)
		}
	}
}

func run(t *testing.T, args ...string) (string, string, int) {
	t.Helper()
	var out, errOut bytes.Buffer
	code := Run(context.Background(), args, IO{In: strings.NewReader(""), Out: &out, Err: &errOut})
	return out.String(), errOut.String(), code
}

func isolate(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("BOXHERD_HOME", filepath.Join(home, ".boxherd"))
	t.Setenv("BOXHERD_LANG", "en")
}

func TestCommandLine(t *testing.T) {
	isolate(t)
	for _, tt := range []struct {
		args   string
		exit   int
		output string // expected on stdout or stderr
	}{
		{"", core.ExitOK, "Getting started"},
		{"--lang vi", core.ExitOK, "Bắt đầu"},
		{"--lang=vi help run", core.ExitOK, "Cách dùng: boxherd run"},
		{"help run", core.ExitOK, "--detach"},
		{"run --help", core.ExitOK, "--worktree"},
		{"version", core.ExitOK, "boxherd " + core.Version},
		{"--version", core.ExitOK, "boxherd "},
		{"version --json", core.ExitOK, `"version"`},
		{"--json version", core.ExitOK, `"version"`},
		{"nope", core.ExitUsage, "unknown command"},
		{"help nope", core.ExitUsage, "unknown command"},
		{"help agent", core.ExitUsage, "unknown command"},
		{"rename onlyone", core.ExitUsage, "wrong number"},
		{"ls --bogus", core.ExitUsage, "bogus"},
		{"--lang fr ls", core.ExitUsage, "en|vi"},
		{"ls", core.ExitError, "boxherd init"},
		{"ls --lang vi", core.ExitError, "boxherd init"},
		{"ls --json", core.ExitError, `"code":"not_host"`},
		{"token status", core.ExitError, "not a host"},
		{"join nonsense", core.ExitError, "not a valid invite"},
		{"leave", core.ExitError, "not paired"},
		{"awake off", core.ExitError, "not paired"},
		{"job-run x notanumber", core.ExitUsage, "job-run"},
	} {
		stdout, stderr, code := run(t, strings.Fields(tt.args)...)
		if code != tt.exit || !strings.Contains(stdout+stderr, tt.output) {
			t.Errorf("boxherd %s: exit %d, output %q %q", tt.args, code, stdout, stderr)
		}
	}
}

// Every command and flag has help in every language, and so does every value
// whose translation key is built at run time.
func TestTranslationsAreComplete(t *testing.T) {
	isolate(t)
	for _, lang := range i18n.Languages {
		keys := i18n.Catalog(lang)
		var missing []string
		need := func(prefix string, names ...string) {
			for _, n := range names {
				if keys[prefix+n] == "" {
					missing = append(missing, prefix+n)
				}
			}
		}
		a := &app{ctx: context.Background(), p: i18n.New(lang), IO: IO{Out: io.Discard, Err: io.Discard}}
		for _, c := range commands() {
			if c.group == "" {
				continue
			}
			need("cli.cmd.", c.name)
			f, _ := a.flags(c)
			f.VisitAll(func(fl *flag.Flag) {
				name := fl.Name
				if k, ok := flagKeys[name]; ok {
					name = k
				}
				need("cli.flag.", name)
			})
		}
		need("cli.group.", groups...)
		need("cli.status.", "ready", "working", "attention", "offline")
		need("cli.state.", core.Running, core.Done, core.Failed, core.Stopped, core.Lost)
		need("cli.stage.", "connecting", "waiting_approval", "enabling_ssh", "manual_ssh", "verifying", "service")
		need("cli.awake.", "off", "jobs", "always")
		need("cli.problem.", "claude_missing", "claude_old", "claude_failing", "logged_out",
			"access_denied", "host_key_changed", "agent_failed", "not_paired", "internal")
		need("cli.ls.", "machine", "status", "latency", "cpu", "ram", "awake", "job", "about")
		need("cli.jobs.", "job", "machine", "state", "updated", "prompt")
		if len(missing) > 0 {
			t.Errorf("%s lacks %v", lang, missing)
		}
	}
}

func TestMessage(t *testing.T) {
	a := &app{p: i18n.New("en")}
	for _, tt := range []struct {
		err  *core.Error
		want string
	}{
		{core.E("unknown_machine", "name", "x", "valid", ""), `No machine named "x". Valid: —`},
		{core.E("claude_missing", "machine", "mini"), "mini: Claude Code is not installed there. Run `boxherd setup <alias>`."},
		{core.E("offline", "name", "mini", "machine", "mini"), "mini is offline or unreachable."},
		{core.E("no_such_code"), "no_such_code"},
		{core.E("test_failed", "detail", "a\x1b[31mb"), "The test prompt failed: a[31mb"},
	} {
		if got := a.message(tt.err); got != tt.want {
			t.Errorf("message(%v) = %q, want %q", tt.err, got, tt.want)
		}
	}
}

func TestFormatting(t *testing.T) {
	for d, want := range map[time.Duration]string{
		-time.Second: "0s", 59 * time.Second: "59s", 5 * time.Minute: "5m",
		25*time.Hour + time.Minute: "25h 1m", 72 * time.Hour: "3d",
	} {
		if got := (&app{p: i18n.New("en")}).age(d); got != want {
			t.Errorf("age(%v) = %q, want %q", d, got, want)
		}
	}
	if got := oneLine("a\n  b\x07c", 10); got != "a bc" {
		t.Errorf("oneLine = %q", got)
	}
	if got := oneLine("Tiếng Việt", 5); got != "Tiến…" {
		t.Errorf("oneLine = %q", got)
	}
}

func TestTableAlignsVietnamese(t *testing.T) {
	var out bytes.Buffer
	a := &app{IO: IO{Out: &out, OutTTY: true}}
	t.Setenv("NO_COLOR", "1")
	a.table([]string{"MÁY", "TRẠNG THÁI"}, [][]cell{{{text: "a"}, {text: "Sẵn sàng", color: green}}, {{text: "gpu-box"}, {text: "x"}}})
	want := "MÁY      TRẠNG THÁI\na        Sẵn sàng\ngpu-box  x\n"
	if out.String() != want {
		t.Errorf("table = %q, want %q", out.String(), want)
	}
	if err := os.Unsetenv("NO_COLOR"); err != nil {
		t.Fatal(err)
	}
	if a.style(true, green, "x") != "\x1b[32mx\x1b[0m" || a.style(false, green, "x") != "x" {
		t.Error("style")
	}
}

func TestTerminalBehaviour(t *testing.T) {
	isolate(t)
	var errOut bytes.Buffer
	newApp := func(input string) *app {
		return &app{ctx: context.Background(), p: i18n.New("en"), IO: IO{In: strings.NewReader(input), Out: io.Discard, Err: &errOut, InTTY: true, ErrTTY: true}}
	}
	for input, want := range map[string]string{"y\n": "", "YES\n": "", "có\n": "", "n\n": "cancelled", "\n": "cancelled", "": "cancelled"} {
		err := newApp(input).confirm("?", false)
		if got := ""; err != nil && core.AsError(err).Code != want || err == nil && want != got {
			t.Errorf("confirm(%q) = %v", input, err)
		}
	}
	a := newApp("")
	a.InTTY = false
	if err := a.confirm("?", false); core.AsError(err).Code != "confirm_required" {
		t.Errorf("piped confirm = %v", err)
	}

	errOut.Reset()
	stop := newApp("").progress("working")
	stop()
	if !strings.Contains(errOut.String(), "working") {
		t.Errorf("progress = %q", errOut.String())
	}

	a = newApp("")
	a.ReadSecret = func(context.Context) (string, error) { return "sk-ant-oat01-typed-in-secretly", nil }
	errOut.Reset()
	if err := a.askToken(); err != nil || strings.Contains(errOut.String(), "secretly") {
		t.Errorf("askToken: %v %q", err, errOut.String())
	}
}

func TestDescribeEvent(t *testing.T) {
	a := &app{p: i18n.New("en")}
	for line, want := range map[string]string{
		`{"type":"system","subtype":"init"}`:                                                                          "",
		`{"type":"user","message":{"content":"the prompt"}}`:                                                          "",
		`{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Edit","input":{"file_path":"a.go"}}]}}`: "  → Edit a.go",
		`{"type":"result","is_error":true,"result":"no"}`:                                                             "✘ no",
		`{"type":"result","result":"yes"}`:                                                                            "✔ yes",
		`not json`:                                                                                                    "",
	} {
		if got := strings.Join(a.describeEvent([]byte(line)), "\n"); got != want {
			t.Errorf("%s: %q, want %q", line, got, want)
		}
	}
}

func TestDurationsAndFlagErrorsAreTranslated(t *testing.T) {
	isolate(t)
	if got := (&app{p: i18n.New("vi")}).age(2*time.Hour + 5*time.Minute); got != "2 giờ 5 phút" {
		t.Errorf("age = %q", got)
	}
	for args, want := range map[string]string{
		"ls --bogus":         "không có tùy chọn --bogus",
		"logs x --turn":      "tùy chọn --turn cần một giá trị",
		"logs x --turn=two":  `giá trị "two" không hợp lệ cho tùy chọn --turn`,
		"ls --watch=perhaps": `giá trị "perhaps" không hợp lệ cho tùy chọn --watch`,
		"invite --ttl=soon":  `giá trị "soon" không hợp lệ cho tùy chọn --ttl`,
	} {
		_, stderr, code := run(t, append([]string{"--lang", "vi"}, strings.Fields(args)...)...)
		if code != core.ExitUsage || !strings.Contains(stderr, want) {
			t.Errorf("%s: %d %q, want %q", args, code, stderr, want)
		}
	}
}

func TestTableCellsCannotControlTheTerminal(t *testing.T) {
	var out bytes.Buffer
	a := &app{IO: IO{Out: &out}}
	a.table([]string{"A", "B"}, [][]cell{{{text: "x\x1b]0;title\x07\nfake row"}, {text: "y\u009b2J"}}})
	if got := out.String(); strings.ContainsAny(got, "\x1b\x07\u009b") || strings.Count(got, "\n") != 2 {
		t.Errorf("table = %q", got)
	}
	o := outcomeOf(&core.JobInfo{Name: "j\x1b[2J", State: "done\x07"}, "m")
	if o.Name != "j[2J" || o.State != "done" {
		t.Errorf("outcome = %+v", o)
	}
}
