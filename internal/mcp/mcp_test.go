package mcp_test

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"boxherd/internal/cli"
	"boxherd/internal/core"
	"boxherd/internal/host"
	"boxherd/internal/mcp"
	"boxherd/internal/testenv"
)

func TestMain(m *testing.M) { testenv.Main(m) }

const token = "sk-ant-oat01-test-token-0123456789"

// connect starts a server and a client that talk in memory.
func connect(t *testing.T) *sdk.ClientSession {
	t.Helper()
	ctx := context.Background()
	serverSide, clientSide := sdk.NewInMemoryTransports()
	server := mcp.NewServer(func(e *core.Error) string { return "message for " + e.Code + " " + e.Args["valid"] })
	ss, err := server.Connect(ctx, serverSide, nil)
	if err != nil {
		t.Fatal(err)
	}
	cs, err := sdk.NewClient(&sdk.Implementation{Name: "test", Version: "1"}, nil).Connect(ctx, clientSide, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cs.Close()
		_ = ss.Wait()
	})
	return cs
}

type reply struct {
	text    string
	isError bool

	// A failed call has an object here, a failed job Claude's text.
	RawError json.RawMessage `json:"error"`
	Error    *struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"-"`
	Name     string `json:"name"`
	Machine  string `json:"machine"`
	State    string `json:"state"`
	Turn     int    `json:"turn"`
	Result   string `json:"result"`
	Note     string `json:"note"`
	Log      string `json:"log"`
	Denials  []string
	Failure  *struct{ Code string }
	Machines []struct {
		Alias, Status, Description string
		Tags                       []string
		Projects                   []struct {
			Name, Path string
			Allow      []string
		}
		Load *struct {
			CPUs int `json:"cpus"`
		}
	}
	Jobs []struct {
		Name, Machine, State, Project string
		Failure                       *struct{ Code string }
	}
}

// call runs a tool and decodes its one JSON text answer.
func call(t *testing.T, cs *sdk.ClientSession, tool string, args map[string]any) reply {
	t.Helper()
	if args == nil {
		args = map[string]any{}
	}
	res, err := cs.CallTool(context.Background(), &sdk.CallToolParams{Name: tool, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", tool, err)
	}
	if len(res.Content) != 1 {
		t.Fatalf("%s: %d contents", tool, len(res.Content))
	}
	r := reply{text: res.Content[0].(*sdk.TextContent).Text, isError: res.IsError}
	if err := json.Unmarshal([]byte(r.text), &r); err != nil {
		t.Fatalf("%s: not JSON: %v\n%s", tool, err, r.text)
	}
	if r.isError {
		if err := json.Unmarshal(r.RawError, &r.Error); err != nil {
			t.Fatalf("%s: no error object: %s", tool, r.text)
		}
	}
	if strings.Contains(r.text, token) {
		t.Errorf("%s: the token is in the answer", tool)
	}
	return r
}

func ok(t *testing.T, cs *sdk.ClientSession, tool string, args map[string]any) reply {
	t.Helper()
	r := call(t, cs, tool, args)
	if r.isError {
		t.Fatalf("%s: %s", tool, r.text)
	}
	return r
}

func failsWith(t *testing.T, cs *sdk.ClientSession, code, tool string, args map[string]any) reply {
	t.Helper()
	r := call(t, cs, tool, args)
	if !r.isError || r.Error == nil || r.Error.Code != code || r.Error.Message == "" {
		t.Errorf("%s: want error %s, got %s", tool, code, r.text)
	}
	return r
}

func newHost(t *testing.T) *host.Host {
	t.Helper()
	testenv.Home(t)
	if err := host.Init(); err != nil {
		t.Fatal(err)
	}
	h, err := host.Open()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.Store.Close() })
	return h
}

// pair joins a new client to the host, with keep-awake off.
func pair(t *testing.T, h *host.Host, alias string) *testenv.Client {
	t.Helper()
	c := testenv.NewClient(t)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	inv, err := h.InviteFor(ctx, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	defer inv.Cancel()
	if out, errOut, code := c.Boxherd("join", inv.Code, "--alias", alias, "--yes"); code != 0 {
		t.Fatalf("join: %s%s", out, errOut)
	}
	if _, err := inv.Wait(); err != nil {
		t.Fatal(err)
	}
	if err := h.SetAwake(ctx, alias, "off"); err != nil {
		t.Fatal(err)
	}
	return c
}

func TestToolList(t *testing.T) {
	testenv.Home(t)
	res, err := connect(t).ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range res.Tools {
		names = append(names, tool.Name)
		if tool.Description == "" {
			t.Errorf("%s has no description", tool.Name)
		}
	}
	slices.Sort(names)
	want := []string{"get_job_log", "list_jobs", "list_machines", "reply_job", "run_job", "stop_job", "wait_job"}
	if !slices.Equal(names, want) {
		t.Errorf("tools = %v, want %v", names, want)
	}
}

func everyTool() map[string]map[string]any {
	return map[string]map[string]any{
		"list_machines": {},
		"list_jobs":     {},
		"run_job":       {"target": "mini", "prompt": "hi"},
		"reply_job":     {"name": "a", "prompt": "hi"},
		"wait_job":      {"name": "a"},
		"stop_job":      {"name": "a"},
		"get_job_log":   {"name": "a"},
	}
}

func TestNotHost(t *testing.T) {
	testenv.Home(t)
	cs := connect(t)
	for tool, args := range everyTool() {
		failsWith(t, cs, "not_host", tool, args)
	}
}

func TestJobs(t *testing.T) {
	h := newHost(t)
	cs := connect(t) // started before the machine exists: changes must be seen
	if got := ok(t, cs, "list_machines", nil); got.Machines == nil || len(got.Machines) != 0 {
		t.Errorf("list_machines = %s", got.text)
	}
	c := pair(t, h, "mini")
	if err := host.SetToken(token); err != nil {
		t.Fatal(err)
	}
	if _, err := h.Setup(context.Background(), "mini", true); err != nil {
		t.Fatal(err)
	}
	project := filepath.Join(c.Home, "app")
	if err := os.MkdirAll(project, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := h.AddProject(context.Background(), "mini", "app", project, []string{"Read"}); err != nil {
		t.Fatal(err)
	}
	description := "the small one"
	if err := h.Describe("mini", &description, []string{"farm"}); err != nil {
		t.Fatal(err)
	}

	list := ok(t, cs, "list_machines", nil)
	if len(list.Machines) != 1 {
		t.Fatalf("list_machines = %s", list.text)
	}
	m := list.Machines[0]
	if m.Alias != "mini" || m.Status != "ready" || m.Description != description || !slices.Equal(m.Tags, []string{"farm"}) ||
		m.Load == nil || m.Load.CPUs < 1 || len(m.Projects) != 1 || m.Projects[0].Name != "app" || !slices.Equal(m.Projects[0].Allow, []string{"Read"}) {
		t.Errorf("list_machines = %s", list.text)
	}
	for _, secret := range []string{"host_key", "ssh-ed25519", c.Home + "/.local"} {
		if strings.Contains(list.text, secret) {
			t.Errorf("list_machines shows %q", secret)
		}
	}

	started := ok(t, cs, "run_job", map[string]any{"target": "mini:app", "prompt": "remember 7", "name": "first"})
	if len(started.Jobs) != 1 || started.Jobs[0].Name != "first" || started.Jobs[0].Machine != "mini" {
		t.Fatalf("run_job = %s", started.text)
	}
	done := ok(t, cs, "wait_job", map[string]any{"name": "first"})
	if done.State != "done" || done.Result != "first prompt was: remember 7" || done.Turn != 1 || done.Machine != "mini" {
		t.Errorf("wait_job = %s", done.text)
	}
	if r := ok(t, cs, "reply_job", map[string]any{"name": "first", "prompt": "what was it?"}); r.Turn != 2 || r.Machine != "mini" {
		t.Errorf("reply_job = %s", r.text)
	}
	if r := ok(t, cs, "wait_job", map[string]any{"name": "first"}); r.Turn != 2 || r.State != "done" {
		t.Errorf("wait_job = %s", r.text)
	}

	log := ok(t, cs, "get_job_log", map[string]any{"name": "first"})
	for _, want := range []string{"Turn 1", "Turn 2", "> remember 7", "working on it", "→ Bash ls", "no such file"} {
		if !strings.Contains(log.Log, want) {
			t.Errorf("log lacks %q:\n%s", want, log.Log)
		}
	}
	if only := ok(t, cs, "get_job_log", map[string]any{"name": "first", "turn": 2}); strings.Contains(only.Log, "Turn 1") {
		t.Errorf("turn 2 showed turn 1:\n%s", only.Log)
	}
	failsWith(t, cs, "usage", "get_job_log", map[string]any{"name": "first", "turn": 9})

	ok(t, cs, "run_job", map[string]any{"target": "mini", "prompt": "DENY it", "name": "denied"})
	if r := ok(t, cs, "wait_job", map[string]any{"name": "denied"}); !slices.Equal(r.Denials, []string{"Bash: rm -rf build"}) {
		t.Errorf("denials = %s", r.text)
	}
	ok(t, cs, "run_job", map[string]any{"target": "mini", "prompt": "FAIL it", "name": "bad"})
	if r := ok(t, cs, "wait_job", map[string]any{"name": "bad"}); r.State != "failed" || r.Failure == nil || r.Failure.Code != "job_failed" {
		t.Errorf("failed job = %s", r.text)
	}
	// Neither an answer nor a prompt repeats the token.
	ok(t, cs, "run_job", map[string]any{"target": "mini", "prompt": "LEAK " + token, "name": "leak"})
	ok(t, cs, "wait_job", map[string]any{"name": "leak"})
	ok(t, cs, "get_job_log", map[string]any{"name": "leak"})
	ok(t, cs, "list_jobs", nil)

	ok(t, cs, "run_job", map[string]any{"target": "mini", "prompt": "HUGE answer", "name": "huge"})
	huge := ok(t, cs, "wait_job", map[string]any{"name": "huge"})
	if len(huge.text) > 60_000 || !strings.Contains(huge.Result, "cut") || !strings.HasPrefix(huge.Result, "aaaa") {
		t.Errorf("huge answer: %d bytes", len(huge.text))
	}
	hugeLog := ok(t, cs, "get_job_log", map[string]any{"name": "huge"})
	if len(hugeLog.text) > 60_000 || !strings.Contains(hugeLog.Log, "cut") || !strings.Contains(hugeLog.Log, "END") {
		t.Errorf("huge log: %d bytes", len(hugeLog.text))
	}

	jobs := ok(t, cs, "list_jobs", nil)
	if len(jobs.Jobs) != 5 || !strings.Contains(jobs.text, `"mini"`) {
		t.Errorf("list_jobs = %s", jobs.text)
	}

	tagged := ok(t, cs, "run_job", map[string]any{"target": "@farm", "prompt": "hello", "name": "all"})
	if len(tagged.Jobs) != 1 || tagged.Jobs[0].Name != "all-mini" {
		t.Errorf("tagged = %s", tagged.text)
	}
	generated := ok(t, cs, "run_job", map[string]any{"target": "mini", "prompt": "hello"})
	if len(generated.Jobs) != 1 || !strings.HasPrefix(generated.Jobs[0].Name, "job-") {
		t.Errorf("generated name = %s", generated.text)
	}

	// Errors name what would have been valid.
	for tool, args := range map[string]map[string]any{
		"run_job": {"target": "nope", "prompt": "hi"},
	} {
		if r := failsWith(t, cs, "unknown_machine", tool, args); !strings.Contains(r.Error.Message, "mini") {
			t.Errorf("%s", r.text)
		}
	}
	for _, tool := range []string{"wait_job", "stop_job", "get_job_log"} {
		if r := failsWith(t, cs, "unknown_job", tool, map[string]any{"name": "nope"}); !strings.Contains(r.Error.Message, "first") {
			t.Errorf("%s", r.text)
		}
	}
	ok(t, cs, "run_job", map[string]any{"target": "mini", "prompt": "hi", "name": "picked", "model": "haiku"})
	if r := ok(t, cs, "wait_job", map[string]any{"name": "picked"}); !strings.Contains(r.text, "claude-haiku-test") {
		t.Errorf("wait_job = %s", r.text)
	}
	ok(t, cs, "reply_job", map[string]any{"name": "picked", "prompt": "more", "model": "opus"})
	if r := ok(t, cs, "wait_job", map[string]any{"name": "picked"}); !strings.Contains(r.text, "claude-opus-test") {
		t.Errorf("wait_job = %s", r.text)
	}
	failsWith(t, cs, "bad_model", "run_job", map[string]any{"target": "mini", "prompt": "hi", "model": "gpt"})
	failsWith(t, cs, "bad_model", "reply_job", map[string]any{"name": "picked", "prompt": "hi", "model": "-x"})
	ok(t, cs, "run_job", map[string]any{"target": "mini", "prompt": "SIGNEDOUT", "name": "out"})
	out := ok(t, cs, "wait_job", map[string]any{"name": "out"})
	logged := ok(t, cs, "get_job_log", map[string]any{"name": "out"})
	if out.Failure == nil || out.Failure.Code != "login_required" || strings.Contains(out.text+logged.text, "/login") {
		t.Errorf("signed out: %s %s", out.text, logged.text)
	}
	// Later jobs need the machine to be set up again.
	if _, err := h.Setup(context.Background(), "mini", true); err != nil {
		t.Fatal(err)
	}
	failsWith(t, cs, "unknown_job", "reply_job", map[string]any{"name": "nope", "prompt": "hi"})
	failsWith(t, cs, "unknown_project", "run_job", map[string]any{"target": "mini:nope", "prompt": "hi"})
	failsWith(t, cs, "bad_name", "run_job", map[string]any{"target": "mini", "prompt": "hi", "name": "Bad Name"})
	failsWith(t, cs, "empty_prompt", "run_job", map[string]any{"target": "mini", "prompt": " "})
	failsWith(t, cs, "empty_prompt", "reply_job", map[string]any{"name": "first", "prompt": ""})

	activity, err := os.ReadFile(core.Path("activity.log"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"action":"run"`, `"action":"reply"`} {
		if !strings.Contains(string(activity), want) {
			t.Errorf("activity log lacks %s", want)
		}
	}
	if strings.Contains(string(activity), token) {
		t.Error("the token is in the activity log")
	}
}

func TestLongAndUnreachableJobs(t *testing.T) {
	h := newHost(t)
	c := pair(t, h, "mini")
	cs := connect(t)

	ok(t, cs, "run_job", map[string]any{"target": "mini", "prompt": "SLEEP", "name": "long"})
	start := time.Now()
	r := ok(t, cs, "wait_job", map[string]any{"name": "long", "timeout_seconds": 1})
	if took := time.Since(start); r.State != "running" || r.Note == "" || took > 5*time.Second {
		t.Errorf("after %s: %s", took, r.text)
	}
	if r := ok(t, cs, "stop_job", map[string]any{"name": "long"}); r.State != "stopped" || r.Machine != "mini" {
		t.Errorf("stop_job = %s", r.text)
	}
	activity, _ := os.ReadFile(core.Path("activity.log"))
	if !strings.Contains(string(activity), `"action":"stop"`) {
		t.Error("stop is not in the activity log")
	}

	c.Stop()
	failsWith(t, cs, "offline", "wait_job", map[string]any{"name": "long"})
	failsWith(t, cs, "offline", "run_job", map[string]any{"target": "mini", "prompt": "hi"})
}

// The command keeps stdout to the protocol and ends when its input does.
func TestCommandServesStdio(t *testing.T) {
	testenv.Home(t)
	inRead, inWrite := io.Pipe()
	outRead, outWrite := io.Pipe()
	var errOut strings.Builder
	exit := make(chan int, 1)
	go func() {
		code := cli.Run(context.Background(), []string{"--lang", "vi", "mcp"}, cli.IO{In: inRead, Out: outWrite, Err: &errOut})
		_ = outWrite.Close()
		exit <- code
	}()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cs, err := sdk.NewClient(&sdk.Implementation{Name: "test", Version: "1"}, nil).Connect(ctx, &sdk.IOTransport{Reader: outRead, Writer: inWrite}, nil)
	if err != nil {
		t.Fatal(err)
	}
	r := failsWith(t, cs, "not_host", "list_machines", nil)
	if !strings.Contains(r.Error.Message, "boxherd init") {
		t.Errorf("message = %q", r.Error.Message)
	}
	_ = inWrite.Close()
	select {
	case code := <-exit:
		if code != 0 || errOut.Len() != 0 {
			t.Errorf("exit %d: %s", code, errOut.String())
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the server did not end with its input")
	}
	_ = cs.Close()
}
