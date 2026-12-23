package cli_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"boxherd/internal/cli"
	"boxherd/internal/testenv"
)

func TestMain(m *testing.M) { testenv.Main(m) }

const token = "sk-ant-oat01-test-token-0123456789"

// boxherd runs a host command in this process.
func boxherd(t *testing.T, stdin string, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	var out, errOut bytes.Buffer
	code = cli.Run(context.Background(), args, cli.IO{In: strings.NewReader(stdin), Out: &out, Err: &errOut})
	return out.String(), errOut.String(), code
}

// ok runs a host command that must succeed.
func ok(t *testing.T, args ...string) string {
	t.Helper()
	stdout, stderr, code := boxherd(t, "", args...)
	if code != 0 {
		t.Fatalf("boxherd %s: exit %d\n%s%s", strings.Join(args, " "), code, stdout, stderr)
	}
	return stdout
}

func decode[T any](t *testing.T, s string) T {
	t.Helper()
	var v T
	if err := json.Unmarshal([]byte(s), &v); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, s)
	}
	return v
}

type outcome struct {
	Name    string   `json:"name"`
	Machine string   `json:"machine"`
	State   string   `json:"state"`
	Turn    int      `json:"turn"`
	Result  string   `json:"result"`
	Error   string   `json:"error"`
	Denials []string `json:"denials"`
	Failure *struct {
		Code string `json:"code"`
	} `json:"failure"`
}

type machine struct {
	Alias     string `json:"alias"`
	Status    string `json:"status"`
	Problem   string `json:"problem"`
	LatencyMS int    `json:"latency_ms"`
	Report    *struct {
		Awake   string `json:"awake"`
		Login   string `json:"login"`
		Metrics *struct {
			CPUs     int    `json:"cpus"`
			MemTotal uint64 `json:"mem_total_bytes"`
		} `json:"metrics"`
	} `json:"report"`
}

type errorReply struct {
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

// invite starts `boxherd invite` and returns the code and the rest of the run.
func invite(t *testing.T, args ...string) (code string, done func() (string, int)) {
	t.Helper()
	read, write := io.Pipe()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	t.Cleanup(cancel)
	exit := make(chan int, 1)
	go func() {
		code := cli.Run(ctx, append([]string{"invite", "--json"}, args...), cli.IO{Out: write, Err: io.Discard})
		_ = write.Close()
		exit <- code
	}()
	dec := json.NewDecoder(bufio.NewReader(read))
	var first struct {
		Invite string `json:"invite"`
	}
	if err := dec.Decode(&first); err != nil || first.Invite == "" {
		t.Fatalf("no invite: %v", err)
	}
	return first.Invite, func() (string, int) {
		rest, _ := io.ReadAll(io.MultiReader(dec.Buffered(), read))
		return string(rest), <-exit
	}
}

// pair makes this process the host and joins a new client named alias.
func pair(t *testing.T, alias string) *testenv.Client {
	t.Helper()
	c := testenv.NewClient(t)
	join(t, c, alias)
	return c
}

func join(t *testing.T, c *testenv.Client, alias string) {
	t.Helper()
	code, done := invite(t)
	stdout, stderr, exit := c.Boxherd("join", code, "--alias", alias, "--yes", "--json")
	if exit != 0 {
		t.Fatalf("join: exit %d\n%s%s", exit, stdout, stderr)
	}
	if rest, exit := done(); exit != 0 {
		t.Fatalf("invite: exit %d\n%s", exit, rest)
	}
}

func newHost(t *testing.T) string {
	t.Helper()
	home := testenv.Home(t)
	ok(t, "init")
	return home
}

func machines(t *testing.T) []machine { return decode[[]machine](t, ok(t, "ls", "--json")) }

func TestLifecycle(t *testing.T) {
	hostHome := newHost(t)
	// The user's own SSH configuration must survive.
	sshConfig := filepath.Join(hostHome, ".ssh", "config")
	writeFile(t, sshConfig, "Host example\n  User me\n")

	c := testenv.NewClient(t)
	writeFile(t, filepath.Join(c.Home, ".ssh", "authorized_keys"), "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOldKey me@laptop\n")
	join(t, c, "mini")

	authorized := c.Read(".ssh", "authorized_keys")
	if !strings.Contains(authorized, "me@laptop") || !strings.Contains(authorized, `from="127.0.0.1",restrict,pty ssh-ed25519 `) {
		t.Errorf("authorized_keys:\n%s", authorized)
	}
	config, err := os.ReadFile(sshConfig)
	if err != nil || !strings.HasPrefix(string(config), "Include ") || !strings.Contains(string(config), "Host example") {
		t.Errorf("ssh config: %v\n%s", err, config)
	}

	// The shared token is read from stdin, never from the arguments.
	if _, stderr, code := boxherd(t, token+"\n", "token", "set"); code != 0 {
		t.Fatalf("token set: %s", stderr)
	}
	ok(t, "setup", "mini")
	if got := c.Read(".boxherd", "client-claude-token"); got != token+"\n" {
		t.Errorf("client token = %q", got)
	}
	ok(t, "awake", "mini", "off")

	list := machines(t)
	if len(list) != 1 || list[0].Status != "ready" || list[0].LatencyMS < 1 {
		t.Fatalf("ls = %+v", list)
	}
	if r := list[0].Report; r == nil || r.Awake != "off" || r.Metrics == nil || r.Metrics.CPUs < 1 || r.Metrics.MemTotal == 0 {
		t.Errorf("report = %+v", list[0].Report)
	}
	for _, lang := range []string{"en", "vi"} {
		table := ok(t, "--lang", lang, "ls")
		if !strings.Contains(table, "mini") || strings.Contains(table, "cli.") {
			t.Errorf("%s table:\n%s", lang, table)
		}
	}

	project := filepath.Join(c.Home, "code", "app")
	writeFile(t, filepath.Join(project, "README"), "x")
	ok(t, "project", "add", "mini:app", "~/code/app", "--allow", "Bash(go test:*)", "--allow", "Read")

	// run prints only the answer; a second turn remembers the first.
	stdout := ok(t, "run", "mini:app", "remember the number 7", "--name", "first")
	if want := "first prompt was: remember the number 7\n"; stdout != want {
		t.Errorf("run printed %q, want %q", stdout, want)
	}
	stdout = ok(t, "reply", "first", "what was it?")
	if want := "first prompt was: remember the number 7\n"; stdout != want {
		t.Errorf("reply printed %q, want %q", stdout, want)
	}
	args := c.Recorded("args")
	for _, want := range []string{"--permission-mode acceptEdits", "--permission-prompts none", "--allowedTools Bash(go test:*),Read", "--resume session-"} {
		if !strings.Contains(args, want) {
			t.Errorf("claude arguments lack %q:\n%s", want, args)
		}
	}
	env := c.Recorded("env")
	if !strings.Contains(env, "CLAUDE_CODE_OAUTH_TOKEN="+token) {
		t.Error("claude did not get the token")
	}
	if strings.Contains(env, "must-not-reach-claude") || strings.Contains(env, "\nANTHROPIC_") {
		t.Error("ANTHROPIC_ credentials reached claude")
	}

	// The token appears in no argument, log or output.
	leak := ok(t, "run", "mini", "LEAK", "--name", "leak", "--json")
	logs := ok(t, "logs", "leak", "--json")
	activity, err := os.ReadFile(filepath.Join(hostHome, ".boxherd", "activity.log"))
	if err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{
		"claude arguments": c.Recorded("args"), "result": leak, "event log": logs, "activity log": string(activity),
		"job files": readAll(t, filepath.Join(c.Home, ".boxherd", "jobs")),
	} {
		if strings.Contains(text, token) {
			t.Errorf("the token is in the %s", name)
		}
	}

	human := ok(t, "logs", "first")
	for _, want := range []string{"Turn 1", "Turn 2", "> remember the number 7", "working on it", "→ Bash ls", "no such file"} {
		if !strings.Contains(human, want) {
			t.Errorf("logs lack %q:\n%s", want, human)
		}
	}
	if only := ok(t, "logs", "first", "--turn", "2", "--follow"); strings.Contains(only, "Turn 1") {
		t.Errorf("--turn 2 showed turn 1:\n%s", only)
	}
	if jobs := ok(t, "jobs"); !strings.Contains(jobs, "first") || !strings.Contains(jobs, "mini:app") {
		t.Errorf("jobs:\n%s", jobs)
	}

	ok(t, "rename", "mini", "box")
	ok(t, "describe", "box", "Máy", "chạy", "mô hình")
	ok(t, "tag", "box", "gpu,lab")
	if config, err := os.ReadFile(filepath.Join(hostHome, ".boxherd", "ssh_config")); err != nil || !strings.Contains(string(config), "Host box\n") {
		t.Errorf("ssh_config: %v\n%s", err, config)
	}
	if table := ok(t, "ls"); !strings.Contains(table, "Máy chạy mô hình @gpu @lab") {
		t.Errorf("ls:\n%s", table)
	}
	if projects := ok(t, "project", "ls", "box"); !strings.Contains(projects, "box:app") {
		t.Errorf("project ls:\n%s", projects)
	}
	ok(t, "project", "rm", "box:app")

	ok(t, "rm", "box", "--yes")
	if got := c.Read(".ssh", "authorized_keys"); strings.Contains(got, "boxherd:") || !strings.Contains(got, "me@laptop") {
		t.Errorf("authorized_keys after rm:\n%s", got)
	}
	if c.Read(".boxherd", "client-claude-token") != "" {
		t.Error("the token stayed on the removed machine")
	}
	if len(machines(t)) != 0 {
		t.Error("the machine is still listed")
	}
}

func TestJobEndings(t *testing.T) {
	newHost(t)
	pair(t, "mini")
	ok(t, "awake", "mini", "off")

	tests := []struct {
		prompt, state, errorHas string
		exit                    int
	}{
		{"FAIL please", "failed", "overloaded", 3},
		{"CRASH now", "failed", "boom", 3},
		{"LOST forever", "lost", "", 3},
		{"SILENT exit", "lost", "", 3},
		{"DENY one", "done", "", 0},
		{"EXPIRED login", "failed", "401", 6}, // last: it logs the machine out
	}
	for _, tt := range tests {
		t.Run(tt.prompt, func(t *testing.T) {
			name := "job-" + strings.ToLower(strings.Fields(tt.prompt)[0])
			stdout, stderr, code := boxherd(t, "", "run", "mini", tt.prompt, "--name", name, "--json")
			if code != tt.exit {
				t.Errorf("exit %d, want %d\n%s%s", code, tt.exit, stdout, stderr)
			}
			got := decode[outcome](t, stdout)
			if got.State != tt.state || !strings.Contains(got.Error, tt.errorHas) || tt.state != "done" && got.Result != "" {
				t.Errorf("outcome = %+v", got)
			}
			if tt.state == "done" && (len(got.Denials) != 1 || got.Denials[0] != "Bash: rm -rf build") {
				t.Errorf("denials = %v", got.Denials)
			}
		})
	}

	// A rejected login is remembered until setup succeeds.
	if list := machines(t); list[0].Status != "attention" || list[0].Problem != "logged_out" {
		t.Errorf("ls after an auth failure = %+v", list)
	}
	if _, _, code := boxherd(t, "", "run", "mini", "hi"); code != 6 {
		t.Errorf("run: exit %d, want 6", code)
	}
	boxherd(t, token+"\n", "token", "set")
	ok(t, "setup", "mini")
	if list := machines(t); list[0].Status != "ready" {
		t.Errorf("ls after setup = %+v", list)
	}
}

func TestStopBusyDirectoryAndOfflineHost(t *testing.T) {
	newHost(t)
	c := pair(t, "mini")
	ok(t, "awake", "mini", "off")
	project := filepath.Join(c.Home, "app")
	writeFile(t, filepath.Join(project, "README"), "x")
	ok(t, "project", "add", "mini:app", project)

	ok(t, "run", "mini:app", "SLEEP", "--name", "long", "--detach")
	if list := machines(t); list[0].Status != "working" {
		t.Errorf("status = %q, want working", list[0].Status)
	}
	for args, want := range map[string]string{
		"run mini:app again --name other": "dir_busy",
		"reply long again":                "job_running",
		"run mini hi --name long":         "job_exists",
	} {
		stdout, _, _ := boxherd(t, "", append(strings.Fields(args), "--json")...)
		if got := decode[errorReply](t, stdout).Error.Code; got != want {
			t.Errorf("%s: error %q, want %q", args, got, want)
		}
	}
	if stdout := ok(t, "stop", "long", "--json"); decode[outcome](t, stdout).State != "stopped" {
		t.Errorf("stop = %s", stdout)
	}
	if _, _, code := boxherd(t, "", "wait", "long"); code != 3 {
		t.Errorf("wait on a stopped job: exit %d", code)
	}

	// A job outlives the connection, and its result can be read later.
	ok(t, "run", "mini", "SLEEP", "--name", "away", "--detach")
	c.Stop()
	if list := machines(t); list[0].Status != "offline" {
		t.Errorf("status = %q, want offline", list[0].Status)
	}
	if _, _, code := boxherd(t, "", "run", "mini", "hi", "--name", "never"); code != 4 {
		t.Errorf("run on an offline machine: exit %d, want 4", code)
	}
	writeFile(t, filepath.Join(c.Bin, "wake"), "")
	c.Start()
	if stdout := ok(t, "wait", "away"); stdout != "woke up\n" {
		t.Errorf("wait = %q", stdout)
	}
	// The name of a job that never left the host is free again.
	ok(t, "run", "mini", "hi", "--name", "never")
}

func TestTagRunsOneJobPerMachine(t *testing.T) {
	newHost(t)
	for _, alias := range []string{"one", "two"} {
		pair(t, alias)
		ok(t, "awake", alias, "off")
		ok(t, "tag", alias, "farm")
	}
	got := decode[[]outcome](t, ok(t, "run", "@farm", "hello", "--name", "all", "--json"))
	if len(got) != 2 || got[0].Name != "all-one" || got[1].Name != "all-two" || got[1].State != "done" {
		t.Errorf("outcomes = %+v", got)
	}
}

func TestRemoveOfflineAndLeave(t *testing.T) {
	newHost(t)
	c := pair(t, "mini")
	c.Stop()
	if out := ok(t, "rm", "mini", "--yes"); !strings.Contains(out, "pending") {
		t.Errorf("rm offline = %q", out)
	}
	if _, _, code := boxherd(t, "", "run", "mini", "hi"); code == 0 {
		t.Error("a machine waiting for removal took a job")
	}
	c.Start()
	if list := machines(t); len(list) != 0 { // ls finishes the removal
		t.Errorf("ls = %+v", list)
	}
	if strings.Contains(c.Read(".ssh", "authorized_keys"), "boxherd:") {
		t.Error("the key stayed")
	}

	join(t, c, "mini")
	if stdout, stderr, code := c.Boxherd("leave", "--yes"); code != 0 {
		t.Fatalf("leave: %s%s", stdout, stderr)
	}
	if list := machines(t); list[0].Status != "attention" || list[0].Problem != "access_denied" {
		t.Errorf("after leave: %+v", list)
	}
	ok(t, "forget", "mini", "--yes")
}

func TestSetupProblems(t *testing.T) {
	newHost(t)
	c := pair(t, "mini")

	if _, stderr, code := boxherd(t, "", "setup", "mini"); code == 0 || !strings.Contains(stderr, "boxherd token set") {
		t.Errorf("setup without a token: %d %q", code, stderr)
	}
	boxherd(t, "sk-ant-oat01-rejected-0123456789\n", "token", "set")
	if _, _, code := boxherd(t, "", "setup", "mini"); code != 6 {
		t.Errorf("setup with a rejected token: exit %d, want 6", code)
	}
	if c.Read(".boxherd", "client-claude-token") != "" {
		t.Error("a rejected token was kept")
	}

	writeFile(t, filepath.Join(c.Bin, "logged-out"), "")
	if list := machines(t); list[0].Status != "attention" || list[0].Problem != "logged_out" {
		t.Errorf("ls = %+v", list)
	}
	if _, _, code := boxherd(t, "", "run", "mini", "hi"); code != 6 {
		t.Errorf("run while logged out: exit %d, want 6", code)
	}

	// An old release is replaced by the installer.
	writeFile(t, filepath.Join(c.Bin, "version"), "1.0.0 (Claude Code)\n")
	if list := machines(t); list[0].Problem != "claude_old" {
		t.Errorf("ls = %+v", list)
	}
	installed := filepath.Join(c.Home, ".local", "bin")
	t.Setenv("BOXHERD_CLAUDE_INSTALL", "mkdir -p "+installed+" && cp "+filepath.Join(c.Bin, "claude")+" "+installed+"/claude")
	boxherd(t, token+"\n", "token", "set")
	out := ok(t, "setup", "mini", "--json")
	if !strings.Contains(out, `"installed": true`) || !strings.Contains(out, installed) {
		t.Errorf("setup = %s", out)
	}
	ok(t, "token", "clear")
	if out := ok(t, "token", "status", "--json"); !strings.Contains(out, `"stored": false`) {
		t.Errorf("status = %s", out)
	}
}

func TestJoinRefusals(t *testing.T) {
	newHost(t)
	c := testenv.NewClient(t)
	refused := func(t *testing.T, want string, args ...string) {
		t.Helper()
		stdout, stderr, code := c.Boxherd(append(args, "--json")...)
		if code == 0 {
			t.Fatalf("%v succeeded", args)
		}
		if got := decode[errorReply](t, stdout).Error.Code; got != want {
			t.Errorf("%v: %q, want %q (%s)", args, got, want, stderr)
		}
		if c.Read(".ssh", "authorized_keys") != "" {
			t.Error("a refused join changed authorized_keys")
		}
	}

	code, done := invite(t, "--ttl", "1s")
	time.Sleep(2100 * time.Millisecond)
	refused(t, "invite_expired", "join", code, "--yes")
	if rest, exit := done(); exit == 0 || !strings.Contains(rest, "invite_expired") {
		t.Errorf("invite after expiry: %d %s", exit, rest)
	}

	code, done = invite(t)
	refused(t, "confirm_required", "join", code)
	stdout, stderr, exit := c.Boxherd("join", code, "--yes", "--alias", "mini")
	if exit != 0 || !strings.Contains(stderr, "Joining will change this machine") {
		t.Fatalf("join: %d\n%s%s", exit, stdout, stderr)
	}
	if rest, exit := done(); exit != 0 {
		t.Fatalf("invite: %s", rest)
	}
	// Used once: nobody can use it again.
	other := testenv.NewClient(t)
	stdout, _, exit = other.Boxherd("join", code, "--yes", "--json")
	if exit == 0 || decode[errorReply](t, stdout).Error.Code != "host_unreachable" {
		t.Errorf("reused invite: %d %s", exit, stdout)
	}
	if other.Read(".ssh", "authorized_keys") != "" {
		t.Error("a reused invite changed authorized_keys")
	}
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func readAll(t *testing.T, dir string) string {
	t.Helper()
	var all strings.Builder
	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(path)
		all.Write(b)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return all.String()
}

func TestChangedHostKeyIsRefused(t *testing.T) {
	newHost(t)
	c := pair(t, "mini")
	c.Rekey()
	if list := machines(t); list[0].Status != "attention" || list[0].Problem != "host_key_changed" {
		t.Errorf("ls = %+v", list)
	}
	_, stderr, code := boxherd(t, "", "run", "mini", "hi")
	if code == 0 || !strings.Contains(stderr, "boxherd forget mini") {
		t.Errorf("run: %d %q", code, stderr)
	}
}

func TestClientSide(t *testing.T) {
	newHost(t)
	c := pair(t, "mini")
	if stdout, stderr, code := c.Boxherd("awake", "always"); code != 0 {
		t.Fatalf("awake: %s%s", stdout, stderr)
	}
	if list := machines(t); list[0].Report.Awake != "always" {
		t.Errorf("awake = %q", list[0].Report.Awake)
	}
	for args, want := range map[string]int{"leave": 1, "awake maybe": 1, "invite": 1, "token status": 1} {
		if _, _, code := c.Boxherd(strings.Fields(args)...); code != want {
			t.Errorf("client %s: exit %d, want %d", args, code, want)
		}
	}
}

func TestSetupWithLoginOnTheMachine(t *testing.T) {
	newHost(t)
	c := pair(t, "mini")
	boxherd(t, token+"\n", "token", "set")
	ok(t, "setup", "mini")
	writeFile(t, filepath.Join(c.Bin, "logged-out"), "")

	var ran []string
	var out, errOut bytes.Buffer
	code := cli.Run(context.Background(), []string{"setup", "mini", "--login"}, cli.IO{
		In: strings.NewReader(""), Out: &out, Err: &errOut, InTTY: true,
		Interactive: func(_ context.Context, name string, args ...string) error {
			ran = append([]string{name}, args...)
			return os.Remove(filepath.Join(c.Bin, "logged-out")) // the person logs in
		},
	})
	if code != 0 {
		t.Fatalf("setup --login: %d\n%s%s", code, out.String(), errOut.String())
	}
	command := strings.Join(ran, " ")
	if !strings.HasPrefix(command, "ssh -F ") || !strings.HasSuffix(command, "-t mini '"+filepath.Join(c.Bin, "claude")+"' auth login") {
		t.Errorf("ran %q", command)
	}
	if c.Read(".boxherd", "client-claude-token") != "" {
		t.Error("the shared token would override the machine's own login")
	}
}

func TestInterruptedWaitLeavesTheJobRunning(t *testing.T) {
	newHost(t)
	c := pair(t, "mini")
	ok(t, "awake", "mini", "off")
	ok(t, "run", "mini", "SLEEP", "--name", "long", "--detach")

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	var out, errOut bytes.Buffer
	code := cli.Run(ctx, []string{"wait", "long"}, cli.IO{Out: &out, Err: &errOut})
	if code != 1 || !strings.Contains(errOut.String(), "boxherd wait long") {
		t.Errorf("wait: %d %q", code, errOut.String())
	}
	writeFile(t, filepath.Join(c.Bin, "wake"), "")
	if stdout := ok(t, "logs", "long", "--follow"); !strings.Contains(stdout, "woke up") {
		t.Errorf("logs --follow = %q", stdout)
	}
}

func TestWatchAndJobsWithAMachineAway(t *testing.T) {
	newHost(t)
	c := pair(t, "mini")
	ok(t, "awake", "mini", "off")
	ok(t, "run", "mini", "SLEEP", "--name", "long", "--detach")

	for _, args := range [][]string{{"ls", "--watch", "--json"}, {"ls", "--watch"}} {
		ctx, cancel := context.WithTimeout(context.Background(), 2500*time.Millisecond)
		var out, errOut bytes.Buffer
		code := cli.Run(ctx, append(args, "--interval", "1s"), cli.IO{Out: &out, Err: &errOut, OutTTY: !strings.Contains(args[len(args)-1], "json")})
		cancel()
		if code != 0 || strings.Count(out.String(), "mini") < 2 {
			t.Errorf("%v: %d %q %q", args, code, out.String(), errOut.String())
		}
	}

	if table := ok(t, "ls"); !strings.Contains(table, "long (") {
		t.Errorf("ls lacks the current job:\n%s", table)
	}
	c.Stop()
	if jobs := ok(t, "jobs"); !strings.Contains(jobs, "running") {
		t.Errorf("an unreachable machine's job lost its last state:\n%s", jobs)
	}
	if table := ok(t, "ls"); !strings.Contains(table, "Offline (seen ") || strings.Contains(table, "long (") {
		t.Errorf("offline row:\n%s", table)
	}
	writeFile(t, filepath.Join(c.Bin, "wake"), "")
	c.Start()
	ok(t, "wait", "long")
}

func TestJobsFinishesPendingRemovals(t *testing.T) {
	newHost(t)
	c := pair(t, "mini")
	c.Stop()
	ok(t, "rm", "mini", "--yes")
	c.Start()
	ok(t, "jobs")
	if strings.Contains(c.Read(".ssh", "authorized_keys"), "boxherd:") || len(machines(t)) != 0 {
		t.Error("the removal stayed pending")
	}
}

func TestPairingAndRenameKeepOffTheUsersSSHHosts(t *testing.T) {
	home := newHost(t)
	writeFile(t, filepath.Join(home, ".ssh", "config"), "Host mini Prod\n  User me\nHost *\n  Compression yes\nInclude extra\n")
	writeFile(t, filepath.Join(home, ".ssh", "extra"), "host=nas\n")
	pair(t, "mini")
	if list := machines(t); list[0].Alias != "mini-2" {
		t.Errorf("paired as %q, want mini-2", list[0].Alias)
	}
	for _, name := range []string{"prod", "nas", "mini"} {
		stdout, _, _ := boxherd(t, "", "rename", "mini-2", name, "--json")
		if got := decode[errorReply](t, stdout).Error.Code; got != "alias_in_ssh_config" {
			t.Errorf("rename to %s: %q", name, got)
		}
	}
	// Boxherd's own entries do not count, and "Host *" names no machine.
	ok(t, "rename", "mini-2", "box")
	ok(t, "rename", "box", "mini-2")
}

func TestRemovalThatCannotBeVerified(t *testing.T) {
	newHost(t)
	c := pair(t, "mini")
	writeFile(t, filepath.Join(c.Home, ".ssh", "authorized_keys"), "") // the key is refused from now on
	stdout, _, code := boxherd(t, "", "rm", "mini", "--yes", "--json")
	if code == 0 || decode[errorReply](t, stdout).Error.Code != "cleanup_unverified" {
		t.Errorf("rm: %d %s", code, stdout)
	}
	if len(machines(t)) != 1 {
		t.Fatal("a machine that may still hold the key and token was dropped")
	}
	ok(t, "forget", "mini", "--yes")
}

func TestActivityLogAndInviteJSONLines(t *testing.T) {
	home := newHost(t)
	c := testenv.NewClient(t)
	code, done := invite(t)
	if _, stderr, exit := c.Boxherd("join", code, "--alias", "mini", "--yes"); exit != 0 {
		t.Fatal(stderr)
	}
	rest, exit := done()
	if exit != 0 || rest != "{\"alias\":\"mini\"}\n" && rest != "\n{\"alias\":\"mini\"}\n" {
		t.Errorf("second line of invite --json = %q (%d)", rest, exit)
	}
	project := filepath.Join(c.Home, "app")
	writeFile(t, filepath.Join(project, "f"), "x")
	boxherd(t, token+"\n", "token", "set")
	ok(t, "describe", "mini", "builds")
	ok(t, "tag", "mini", "gpu")
	ok(t, "project", "add", "mini:app", project)
	ok(t, "project", "rm", "mini:app")
	ok(t, "token", "clear")
	log, err := os.ReadFile(filepath.Join(home, ".boxherd", "activity.log"))
	if err != nil {
		t.Fatal(err)
	}
	for _, action := range []string{"invite", "paired", "token_stored", "describe", "tag", "project_add", "project_rm", "token_removed"} {
		if !strings.Contains(string(log), `"action":"`+action+`"`) {
			t.Errorf("activity log lacks %q:\n%s", action, log)
		}
	}
	if strings.Contains(string(log), token) || strings.Contains(string(log), code) {
		t.Error("the activity log holds a secret")
	}
}
