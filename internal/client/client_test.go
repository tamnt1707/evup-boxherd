package client

import (
	"context"
	"encoding/json"
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"boxherd/internal/core"
)

// isolate keeps every test away from the real home directory and services.
func isolate(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("BOXHERD_HOME", filepath.Join(home, ".boxherd"))
	t.Setenv("BOXHERD_NO_SERVICE", "1")
	offline(t)
	return home
}

// offline keeps discovery away from the real network and Tailscale.
func offline(t *testing.T) {
	t.Setenv("BOXHERD_ADDRS", "127.0.0.1")
	t.Setenv("BOXHERD_LAN", "")
	t.Setenv("BOXHERD_PEERS", "")
	t.Setenv("BOXHERD_DISCOVERY_PORT", "0")
}

func TestClaudeEnv(t *testing.T) {
	isolate(t)
	t.Setenv("ANTHROPIC_API_KEY", "a")
	t.Setenv("ANTHROPIC_AUTH_TOKEN", "b")
	t.Setenv("ANTHROPIC_BASE_URL", "https://other.example")
	t.Setenv("CLAUDE_CODE_OAUTH_TOKEN", "inherited")
	get := func() map[string]string {
		env := map[string]string{}
		for _, kv := range claudeEnv("/opt/c/claude") {
			k, v, _ := strings.Cut(kv, "=")
			env[k] = v
		}
		return env
	}
	env := get()
	if _, ok := env["ANTHROPIC_API_KEY"]; ok {
		t.Error("ANTHROPIC_API_KEY kept")
	}
	if _, ok := env["ANTHROPIC_AUTH_TOKEN"]; ok {
		t.Error("ANTHROPIC_AUTH_TOKEN kept")
	}
	if env["CLAUDE_CODE_OAUTH_TOKEN"] != "inherited" || !strings.HasPrefix(env["PATH"], "/opt/c:") {
		t.Errorf("env = %q %q", env["CLAUDE_CODE_OAUTH_TOKEN"], env["PATH"])
	}
	if env["ANTHROPIC_BASE_URL"] != "https://other.example" {
		t.Error("ANTHROPIC_BASE_URL dropped from a machine using its own login")
	}
	if err := core.WriteFile(tokenPath(), []byte("shared\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := get()["CLAUDE_CODE_OAUTH_TOKEN"]; got != "shared" {
		t.Errorf("token = %q, want the stored one", got)
	}
	if _, ok := get()["ANTHROPIC_BASE_URL"]; ok {
		t.Error("ANTHROPIC_BASE_URL kept beside the shared token")
	}
}

func TestVersionLess(t *testing.T) {
	for _, tt := range []struct {
		a, b string
		want bool
	}{
		{"2.1.258", "2.1.259", true}, {"2.1.259", "2.1.259", false}, {"2.1.1000", "2.1.259", false},
		{"3.0.0", "2.1.259", false}, {"", "2.1.259", true}, {"2.1", "2.1.259", true},
	} {
		if got := versionLess(tt.a, tt.b); got != tt.want {
			t.Errorf("versionLess(%q, %q) = %v", tt.a, tt.b, got)
		}
	}
}

func TestClaudeArgs(t *testing.T) {
	got := claudeArgs(nil, "", "")
	if slices.Contains(got, "--resume") || slices.Contains(got, "--allowedTools") || slices.Contains(got, "--bare") || slices.Contains(got, "bypassPermissions") {
		t.Errorf("args = %v", got)
	}
	got = claudeArgs([]string{"Read", "Edit"}, "s1", "")
	if !strings.Contains(strings.Join(got, " "), "--allowedTools Read,Edit --resume s1") || slices.Contains(got, "--model") {
		t.Errorf("args = %v", got)
	}
	if got = claudeArgs(nil, "", "haiku"); !strings.Contains(strings.Join(got, " "), "--model haiku") {
		t.Errorf("args = %v", got)
	}
}

func TestOutcome(t *testing.T) {
	ok := &resultEvent{Result: "fine"}
	bad := &resultEvent{IsError: true, Subtype: "success", Result: "API Error"}
	for _, tt := range []struct {
		name    string
		result  *resultEvent
		exit    int
		stopped bool
		want    string
	}{
		{"answer", ok, 0, false, core.Done},
		{"answer then nonzero exit", ok, 1, false, core.Done},
		{"is_error despite success", bad, 0, false, core.Failed},
		{"no result", nil, 0, false, core.Lost},
		{"killed", nil, -1, false, core.Lost},
		{"crashed", nil, 2, false, core.Failed},
		{"stopped", ok, 0, true, core.Stopped},
	} {
		turn := core.Turn{ExitCode: tt.exit}
		if got := outcome(&turn, tt.result, "stderr text", tt.stopped); got != tt.want {
			t.Errorf("%s: %q, want %q", tt.name, got, tt.want)
		}
		if tt.result == bad && (turn.Result != "" || turn.Error != "API Error") {
			t.Errorf("%s: turn = %+v", tt.name, turn)
		}
	}
}

func TestTurnStateWithoutRunner(t *testing.T) {
	isolate(t)
	write := func(name string, v any) {
		if err := core.WriteJSON(filepath.Join(jobDir("j"), name), v); err != nil {
			t.Fatal(err)
		}
	}
	write("meta.json", jobMeta{Name: "j"})
	write("turns/1/turn.json", core.Turn{N: 1, State: core.Running})
	state := func() string {
		info, err := GetJob("j")
		if err != nil {
			t.Fatal(err)
		}
		return info.State
	}
	if got := state(); got != core.Lost {
		t.Errorf("dead runner = %q, want lost", got)
	}
	lock, ok := tryLock(filepath.Join(turnDir("j", 1), "lock"))
	if !ok {
		t.Fatal("cannot lock")
	}
	if got := state(); got != core.Running || len(runningJobs()) != 1 {
		t.Errorf("held lock = %q", got)
	}
	_ = lock.Close()
	write("turns/1/stop", nil)
	if got := state(); got != core.Stopped {
		t.Errorf("stopped before it could report = %q", got)
	}
}

func TestStartJobRefusals(t *testing.T) {
	home := isolate(t)
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte("#!/bin/sh\n[ \"$1\" = --version ] && echo 2.1.300 && exit\necho '{\"loggedIn\":true}'\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":/bin:/usr/bin")
	for _, tt := range []struct {
		req  core.JobStart
		want string
	}{
		{core.JobStart{Name: "Bad Name", Prompt: "p"}, "bad_name"},
		{core.JobStart{Name: "a", Prompt: "  "}, "empty_prompt"},
		{core.JobStart{Name: "a", Prompt: "p", Reply: true}, "unknown_job"},
		{core.JobStart{Name: "a", Prompt: "p", Dir: filepath.Join(home, "missing")}, "bad_dir"},
		{core.JobStart{Name: "a", Prompt: "p", Dir: home, Worktree: true}, "worktree_failed"},
	} {
		if _, err := StartJob(tt.req); core.AsError(err).Code != tt.want {
			t.Errorf("StartJob(%+v) = %v, want %s", tt.req, err, tt.want)
		}
	}
}

func TestJobEventsReadsWholeLinesOnly(t *testing.T) {
	isolate(t)
	log := filepath.Join(turnDir("j", 1), "events.jsonl")
	if err := core.WriteFile(log, []byte("{\"a\":1}\nnot json\n{\"b\":"), 0o600); err != nil {
		t.Fatal(err)
	}
	ev, err := JobEvents("j", 1, 0)
	if err != nil || len(ev.Lines) != 1 || ev.Offset != int64(len("{\"a\":1}\nnot json\n")) {
		t.Fatalf("events = %+v, %v", ev, err)
	}
	if ev, _ = JobEvents("j", 1, ev.Offset); len(ev.Lines) != 0 {
		t.Errorf("partial line returned: %s", ev.Lines)
	}
	if _, err := JobEvents("../x", 1, 0); err == nil {
		t.Error("path accepted as a name")
	}
}

func TestServe(t *testing.T) {
	isolate(t)
	ask := func(request string) core.Response {
		var out strings.Builder
		if err := Serve(strings.NewReader(request), &out); err != nil {
			t.Fatal(err)
		}
		var res core.Response
		if err := json.Unmarshal([]byte(out.String()), &res); err != nil {
			t.Fatal(err)
		}
		return res
	}
	if res := ask(`{"op":"status"}`); res.OK || res.Error.Code != "not_paired" {
		t.Errorf("unpaired: %+v", res)
	}
	if err := (core.Config{Paired: &core.Pairing{HostID: "h-test"}}).Save(); err != nil {
		t.Fatal(err)
	}
	for request, want := range map[string]string{
		`{"op":"nope"}`: "unknown_op",
		`garbage`:       "internal",
		`{"op":"awake","params":{"mode":"sometimes"}}`: "bad_awake",
	} {
		if res := ask(request); res.OK || res.Error.Code != want {
			t.Errorf("%s: %+v", request, res.Error)
		}
	}
	if res := ask(`{"op":"awake","params":{"mode":"always"}}`); !res.OK || core.LoadConfig().Awake != "always" {
		t.Errorf("awake: %+v", res)
	}
}

func TestAuthorizedLine(t *testing.T) {
	hello := core.HostHello{HostID: "h-1", Addrs: []string{"100.64.0.1", "fd7a::1"}}
	if _, err := authorizedLine(core.HostHello{PublicKey: "junk"}, netip.Prefix{}); err == nil {
		t.Error("bad key accepted")
	}
	hello.PublicKey = testPublicKey(t)
	line, err := authorizedLine(hello, netip.Prefix{})
	want := `from="100.64.0.1,fd7a::1",restrict,pty ` + hello.PublicKey + " boxherd:h-1"
	if err != nil || line != want {
		t.Errorf("line = %q, %v", line, err)
	}
	// Over the local network the subnet is added, also when the host has no
	// other address.
	subnet := netip.MustParsePrefix("192.168.7.0/24")
	line, err = authorizedLine(hello, subnet)
	if err != nil || !strings.HasPrefix(line, `from="100.64.0.1,fd7a::1,192.168.7.0/24",`) {
		t.Errorf("line = %q, %v", line, err)
	}
	hello.Addrs = nil
	line, err = authorizedLine(hello, subnet)
	if err != nil || !strings.HasPrefix(line, `from="192.168.7.0/24",`) {
		t.Errorf("line = %q, %v", line, err)
	}
	if _, err := authorizedLine(hello, netip.Prefix{}); err == nil {
		t.Error("a key that may be used from anywhere")
	}
	// A range is never taken from the host.
	hello.Addrs = []string{"0.0.0.0/0"}
	if _, err := authorizedLine(hello, netip.Prefix{}); err == nil {
		t.Error("the host named a range")
	}
	hello.Addrs = []string{`1.2.3.4",command="sh`}
	if _, err := authorizedLine(hello, netip.Prefix{}); err == nil {
		t.Error("an address that breaks out of from= was accepted")
	}
}

func TestLeaveWhenNotPaired(t *testing.T) {
	isolate(t)
	if err := Leave(); core.AsError(err).Code != "not_paired" {
		t.Errorf("err = %v", err)
	}
}

func TestKeeper(t *testing.T) {
	held, fail := 0, false
	k := &keeper{hold: func() (func(), error) {
		if fail {
			return func() {}, core.E("awake_refused", "detail", "polkit")
		}
		held++
		return func() { held-- }, nil
	}}
	for _, step := range []struct {
		mode string
		busy bool
		want int
	}{
		{"jobs", false, 0}, {"jobs", true, 1}, {"jobs", true, 1}, {"jobs", false, 0},
		{"always", false, 1}, {"off", true, 0},
	} {
		if k.update(step.mode, step.busy); held != step.want {
			t.Fatalf("%+v: held %d", step, held)
		}
	}
	fail = true
	if k.update("always", false); k.problem != "polkit" {
		t.Errorf("problem = %q", k.problem)
	}
	fail = false
	if k.update("always", false); held != 0 {
		t.Error("retried at once after a refusal")
	}
}

func TestService(t *testing.T) {
	isolate(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := (core.Config{Awake: "off"}).Save(); err != nil {
		t.Fatal(err)
	}
	if err := Service(ctx); err != nil && !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	var hb heartbeat
	if err := core.ReadJSON(core.Path("heartbeat.json"), &hb); err != nil || hb.Time.IsZero() {
		t.Errorf("heartbeat = %+v, %v", hb, err)
	}
	if !Status(context.Background()).Service {
		t.Error("status does not see the service")
	}
}

func TestServiceDefinitions(t *testing.T) {
	plist := launchAgent("/a & b/boxherd", "")
	if !strings.Contains(plist, "<string>/a &amp; b/boxherd</string>") || strings.Contains(plist, "BOXHERD_HOME") {
		t.Errorf("plist:\n%s", plist)
	}
	if !strings.Contains(launchAgent("/x", "/state"), "<string>/state</string>") {
		t.Error("plist lost BOXHERD_HOME")
	}
	unit := systemdUnit("/a b/boxherd", "/state")
	for _, want := range []string{`ExecStart="/a b/boxherd" service`, `Environment="BOXHERD_HOME=/state"`, "WantedBy=default.target"} {
		if !strings.Contains(unit, want) {
			t.Errorf("unit lacks %q:\n%s", want, unit)
		}
	}
	isolate(t)
	if err := InstallService(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(ServicePath()); !os.IsNotExist(err) {
		t.Error("BOXHERD_NO_SERVICE was ignored")
	}
}

func TestParsers(t *testing.T) {
	total, available := parseMeminfo("MemTotal:  16000 kB\nMemFree: 1 kB\nMemAvailable:  4000 kB\n")
	if total != 16000*1024 || available != 4000*1024 {
		t.Errorf("meminfo = %d %d", total, available)
	}
	busy, all := parseProcStat("cpu  10 0 20 60 10 0 0 0 5 0\ncpu0 1 1 1 1\n")
	if busy != 30 || all != 100 {
		t.Errorf("stat = %d %d", busy, all)
	}
	if b, a := parseProcStat("junk"); b != 0 || a != 0 {
		t.Error("junk parsed")
	}
	vm := "Mach Virtual Memory Statistics: (page size of 16384 bytes)\nPages free: 5.\nPages wired down: 10.\n" +
		"Pages purgeable: 2.\nAnonymous pages: 20.\nPages occupied by compressor: 4.\n\"Translation faults\": 1.\n"
	if got := parseVMStat(vm); got != (18+10+4)*16384 {
		t.Errorf("vm_stat = %d", got)
	}
	if parseVMStat("") != 0 || parseLoadavg("{ 1.50 1.0 0.5 }") != 1.5 || parseLoadavg("") != 0 {
		t.Error("vm_stat or loadavg")
	}
	if parseBoottime("{ sec = 1700000000, usec = 5 } Tue") != 1700000000 || parseBoottime("x") != 0 {
		t.Error("boottime")
	}
	if got := sumColumn(" 1.5\n 2,5\n"); got != 4 {
		t.Errorf("sum = %v", got)
	}
}

func TestCollectMetrics(t *testing.T) {
	isolate(t)
	m := collectMetrics(context.Background())
	if m.CPUs < 1 || m.MemTotalBytes == 0 || m.MemUsedBytes == 0 || m.MemUsedBytes > m.MemTotalBytes ||
		m.DiskTotalBytes == 0 || m.DiskFreeBytes > m.DiskTotalBytes || m.UptimeSeconds <= 0 || m.CPUPercent < 0 || m.CPUPercent > 100 {
		t.Errorf("metrics = %+v", m)
	}
}

func TestHold(t *testing.T) {
	release, err := hold([]string{"sleep", "30"})
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	release()
	if time.Since(start) > 5*time.Second {
		t.Error("release did not end the inhibitor")
	}
	_, err = hold([]string{"sh", "-c", "echo not allowed >&2; exit 1"})
	if e := core.AsError(err); e.Code != "awake_refused" || e.Args["detail"] != "not allowed" {
		t.Errorf("refused: %v", err)
	}
	if _, err := hold([]string{"/no/such/tool"}); core.AsError(err).Code != "awake_refused" {
		t.Errorf("missing tool: %v", err)
	}
	for goos, want := range map[string]string{"darwin": "/usr/bin/caffeinate -i -s -w 7", "linux": "--pid=7"} {
		if got := strings.Join(awakeCommand(goos, 7), " "); !strings.Contains(got, want) {
			t.Errorf("%s: %q", goos, got)
		}
	}
}
