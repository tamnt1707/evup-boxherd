package web

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"boxherd/internal/client"
	"boxherd/internal/core"
	"boxherd/internal/host"
	"boxherd/internal/pairing"
	"boxherd/internal/update"
)

const testAddr = "127.0.0.1:4321"

// isolate points every path the code writes to at temporary directories.
func isolate(t testing.TB) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("BOXHERD_HOME", t.TempDir())
	t.Setenv("BOXHERD_ADDRS", "127.0.0.1")
	// Discovery stays on this machine.
	t.Setenv("BOXHERD_LAN", "")
	t.Setenv("BOXHERD_PEERS", "")
	t.Setenv("BOXHERD_DISCOVERY_PORT", "0")
	// Serve must not ask GitHub for a release.
	t.Setenv("BOXHERD_NO_UPDATE_CHECK", "1")
}

func fakeSystem() system {
	return system{
		join: func(_ context.Context, o client.JoinOptions) (*client.JoinResult, error) {
			o.Stage("verifying")
			return &client.JoinResult{Alias: o.Alias, Host: "100.64.0.1"}, nil
		},
		leave: func() error {
			c := core.LoadConfig()
			c.Paired = nil
			return c.Save()
		},
		clientStatus: func(context.Context) *core.MachineStatus {
			return &core.MachineStatus{Version: "0.1.0", Service: true, LoggedIn: true, Awake: core.LoadConfig().Awake}
		},
		scan:       func(context.Context) []pairing.Found { return []pairing.Found{} },
		sshCommand: func() (string, error) { return "systemctl enable --now ssh", nil },
		elevate:    func(context.Context, string) error { return nil },
		systemLang: func() string { return "en" },
		findClaude: func() string { return "/fake/claude" },
		// Tests must not open a window on the machine that runs them.
		openTerminal: func([]string, ...string) error { return nil },
		// Nor ask GitHub, or replace the test binary.
		updater: func() *update.Client {
			c := update.New()
			c.API, c.Web = "http://127.0.0.1:1", "http://127.0.0.1:1"
			c.Current = "1.0.0" // a release, or nothing would be asked for
			c.Exe = func() (string, error) { return filepath.Join(os.Getenv("HOME"), "boxherd"), nil }
			return c
		},
		// Nor touch the real command; isolate has moved HOME.
		cli: commandSystem{
			link:   filepath.Join(os.Getenv("HOME"), "usr", "bin", "boxherd"),
			exe:    os.Executable,
			dialog: func() bool { return true },
			goos:   runtime.GOOS,

			readOnly: update.ReadOnly,
		},
	}
}

type api struct {
	t *testing.T
	s *server
	h http.Handler
	// stop ends the server before the test does.
	stop func()
}

func newAPI(t *testing.T) *api {
	t.Helper()
	isolate(t)
	ctx, cancel := context.WithCancel(context.Background())
	s, err := newServer(ctx, testAddr, fakeSystem())
	if err != nil {
		t.Fatal(err)
	}
	stop := sync.OnceFunc(func() {
		cancel()
		s.close()
	})
	t.Cleanup(stop)
	return &api{t, s, s.handler(), stop}
}

func (a *api) request(method, path, body string, edit func(*http.Request)) (int, string) {
	a.t.Helper()
	r := httptest.NewRequest(method, "http://"+testAddr+path, strings.NewReader(body))
	r.Header.Set("Authorization", "Bearer "+a.s.token)
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	if edit != nil {
		edit(r)
	}
	w := httptest.NewRecorder()
	a.h.ServeHTTP(w, r)
	b, _ := io.ReadAll(w.Result().Body)
	return w.Code, string(b)
}

// call expects success and decodes the answer into out.
func (a *api) call(method, path, body string, out any) {
	a.t.Helper()
	code, got := a.request(method, path, body, nil)
	if code != http.StatusOK {
		a.t.Fatalf("%s %s: %d %s", method, path, code, got)
	}
	if out != nil {
		if err := json.Unmarshal([]byte(got), out); err != nil {
			a.t.Fatal(err)
		}
	}
}

func (a *api) fails(method, path, body string, status int, errCode string) {
	a.t.Helper()
	code, got := a.request(method, path, body, nil)
	if code != status || !strings.Contains(got, `"code":"`+errCode+`"`) {
		a.t.Errorf("%s %s: got %d %s, want %d %s", method, path, code, got, status, errCode)
	}
}

func eventually(t *testing.T, what string, f func() bool) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); !f(); {
		if time.Now().After(end) {
			t.Fatal("timed out waiting for " + what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestRejectsForeignRequests(t *testing.T) {
	a := newAPI(t)
	cases := []struct {
		name   string
		status int
		edit   func(*http.Request)
	}{
		{"good", 200, nil},
		{"localhost", 200, func(r *http.Request) { r.Host = "localhost:4321" }},
		{"own origin", 200, func(r *http.Request) { r.Header.Set("Origin", "http://"+testAddr) }},
		{"no token", 401, func(r *http.Request) { r.Header.Del("Authorization") }},
		{"wrong token", 401, func(r *http.Request) { r.Header.Set("Authorization", "Bearer nope") }},
		{"rebound host", 403, func(r *http.Request) { r.Host = "evil.example:4321" }},
		{"other port", 403, func(r *http.Request) { r.Host = "127.0.0.1:1" }},
		{"foreign origin", 403, func(r *http.Request) { r.Header.Set("Origin", "http://evil.example") }},
		{"null origin", 403, func(r *http.Request) { r.Header.Set("Origin", "null") }},
		{"cross site", 403, func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "cross-site") }},
	}
	for _, c := range cases {
		if code, body := a.request("GET", "/api/state", "", c.edit); code != c.status {
			t.Errorf("%s: got %d %s, want %d", c.name, code, body, c.status)
		}
	}
}

func TestBodiesMustBeJSON(t *testing.T) {
	a := newAPI(t)
	code, _ := a.request("PUT", "/api/settings", `{"theme":"dark"}`, func(r *http.Request) { r.Header.Set("Content-Type", "text/plain") })
	if code != http.StatusBadRequest {
		t.Fatalf("got %d", code)
	}
	for _, body := range []string{`{`, `{"nope":1}`, `{"theme":"dark"} {}`} {
		a.fails("PUT", "/api/settings", body, 400, "bad_request")
	}
}

func TestCatalogIsPublicAndComplete(t *testing.T) {
	a := newAPI(t)
	for _, lang := range []string{"en", "vi"} {
		code, body := a.request("GET", "/api/i18n/"+lang, "", func(r *http.Request) { r.Header.Del("Authorization") })
		var m map[string]string
		if code != 200 || json.Unmarshal([]byte(body), &m) != nil || m["ui.nav.machines"] == "" {
			t.Errorf("%s: %d", lang, code)
		}
	}
	a.fails("GET", "/api/i18n/xx", "", 404, "not_found")
	a.fails("GET", "/api/nothing", "", 404, "not_found")
}

func TestSettingsAndFirstPaint(t *testing.T) {
	a := newAPI(t)
	a.fails("PUT", "/api/settings", `{"theme":"pink"}`, 400, "bad_request")
	a.fails("PUT", "/api/settings", `{"lang":"fr"}`, 400, "bad_request")
	a.call("PUT", "/api/settings", `{"lang":"vi","theme":"dark"}`, nil)
	var state stateView
	a.call("GET", "/api/state", "", &state)
	if state.Lang != "vi" || state.Theme != "dark" || state.IsHost || state.IsClient {
		t.Fatalf("%+v", state)
	}
	page := string(personalize([]byte(`<html lang="en" data-theme="system">`), "vi", "dark"))
	if page != `<html lang="vi" data-theme="dark">` {
		t.Fatal(page)
	}
}

func TestHostOnlyBeforeInit(t *testing.T) {
	a := newAPI(t)
	a.fails("GET", "/api/machines", "", 400, "not_host")
	a.fails("POST", "/api/role", `{"role":"client"}`, 400, "bad_request")
	a.call("POST", "/api/role", `{"role":"host"}`, nil)
	var v machinesView
	a.call("GET", "/api/machines", "", &v)
	if len(v.Machines) != 0 {
		t.Fatal(v.Machines)
	}
}

func TestTokenIsNeverReturned(t *testing.T) {
	a := newAPI(t)
	a.call("POST", "/api/role", `{"role":"host"}`, nil)
	const token = "sk-ant-oat01-abcdefghijklmnopqrstuvwxyz"
	a.fails("PUT", "/api/token", `{"token":"short"}`, 400, "bad_token")
	a.call("PUT", "/api/token", `{"token":"`+token+`"}`, nil)
	for _, path := range []string{"/api/state", "/api/machines"} {
		if _, body := a.request("GET", path, "", nil); strings.Contains(body, "sk-ant") {
			t.Errorf("%s leaks the token: %s", path, body)
		}
	}
	var state stateView
	a.call("GET", "/api/state", "", &state)
	if !state.HasToken {
		t.Fatal("token not stored")
	}
	a.call("PUT", "/api/token", `{"token":""}`, nil)
	if host.Token() != "" {
		t.Fatal("token not removed")
	}
}

// hostWith sets up a host with one reachable and one unreachable machine.
func TestModelOfAJob(t *testing.T) {
	a, fake := hostWith(t)
	a.waitStatus("gpu", "ready")
	a.fails("POST", "/api/jobs", `{"target":"gpu","prompt":"hi","name":"x","model":"gpt"}`, 400, "bad_model")

	a.call("POST", "/api/jobs", `{"target":"gpu","prompt":"hi","name":"x","model":"sonnet"}`, nil)
	if fake.count("job.start_model") != 1 || !strings.Contains(string(fake.params["job.start_model"]), `"model":"sonnet"`) {
		t.Fatalf("%s", fake.params["job.start_model"])
	}
	a.fails("POST", "/api/jobs/x/reply", `{"prompt":"go on","model":"gpt"}`, 400, "bad_model")

	// An older release would run it on another model without saying so.
	fake.old = true
	code, body := a.request("POST", "/api/jobs", `{"target":"gpu","prompt":"hi","name":"y","model":"opus"}`, nil)
	if code == 200 || !strings.Contains(body, `"model_unsupported"`) || !strings.Contains(body, `"machine":"gpu"`) {
		t.Fatalf("%d %s", code, body)
	}
	// Without a model it works as before, and the refused name is free.
	a.call("POST", "/api/jobs", `{"target":"gpu","prompt":"hi","name":"y"}`, nil)
}

func TestLogout(t *testing.T) {
	a, fake := hostWith(t)
	a.waitStatus("gpu", "ready")
	a.fails("POST", "/api/machines/gpu/logout", `{"login":"all"}`, 400, "bad_request")
	a.fails("POST", "/api/machines/nope/logout", `{"login":"own"}`, 404, "unknown_machine")
	a.fails("POST", "/api/machines/mini/logout", `{"login":"own"}`, 502, "offline")

	var got client.LogoutResult
	a.call("POST", "/api/machines/gpu/logout", `{"login":"own"}`, &got)
	if got.Removed != "own" || got.LoggedIn || fake.count("logout") != 1 {
		t.Fatalf("%+v", got)
	}
	// Seen at once, not at the next round of checks.
	if m := a.machines()["gpu"]; m.Problem != "logged_out" || m.Report.LoggedIn {
		t.Fatalf("%+v", m.Machine)
	}
}

func TestLogoutOnAnOlderMachine(t *testing.T) {
	a, fake := hostWith(t)
	a.waitStatus("gpu", "ready")
	fake.old = true
	code, body := a.request("POST", "/api/machines/gpu/logout", `{"login":"own"}`, nil)
	if code == 200 || !strings.Contains(body, `"unknown_op"`) || !strings.Contains(body, `"machine":"gpu"`) {
		t.Fatalf("%d %s", code, body)
	}
}

func hostWith(t *testing.T) (*api, *fakeClient) {
	t.Helper()
	a := newAPI(t)
	a.call("POST", "/api/role", `{"role":"host"}`, nil)
	h, err := a.s.openHost()
	if err != nil {
		t.Fatal(err)
	}
	fake := newFakeClient(core.MachineStatus{OS: "linux", Awake: "jobs", LoggedIn: true, ClaudeVersion: "2.1.300",
		Metrics: &core.Metrics{CPUPercent: 25, MemTotalBytes: 100, MemUsedBytes: 40}})
	port, key := fake.listen(t)
	seed(t, h, host.Machine{ID: "SHA256:one", Alias: "gpu", OS: "linux", Port: port, HostKey: key})
	port, key = deadPort(t)
	seed(t, h, host.Machine{ID: "SHA256:two", Alias: "mini", OS: "darwin", Port: port, HostKey: key})
	return a, fake
}

func (a *api) machines() map[string]machineView {
	a.t.Helper()
	var v machinesView
	a.call("GET", "/api/machines", "", &v)
	out := map[string]machineView{}
	for _, m := range v.Machines {
		out[m.Alias] = m
	}
	return out
}

func (a *api) waitStatus(alias, status string) {
	a.t.Helper()
	eventually(a.t, alias+" "+status, func() bool {
		m, found := a.machines()[alias]
		return found && m.Status == status
	})
}

func TestMachineStatusIsCached(t *testing.T) {
	a, fake := hostWith(t)
	fake.delay = 100 * time.Millisecond
	for range 20 {
		a.machines()
	}
	a.waitStatus("gpu", "ready")
	a.waitStatus("mini", "offline")
	for range 20 {
		a.machines()
	}
	if n := fake.count("status"); n != 1 {
		t.Fatalf("polling made %d status calls", n)
	}
	history := a.machines()["gpu"].History
	if len(history) != 1 || history[0].CPU != 25 || history[0].Memory != 40 {
		t.Fatalf("%+v", history)
	}
	if len(a.machines()["mini"].History) != 0 {
		t.Fatal("offline machine has samples")
	}
}

func TestMachineActions(t *testing.T) {
	a, fake := hostWith(t)
	a.waitStatus("gpu", "ready")

	a.fails("PUT", "/api/machines/gpu/awake", `{"mode":"sometimes"}`, 400, "bad_awake")
	a.call("PUT", "/api/machines/gpu/awake", `{"mode":"always"}`, nil)
	a.fails("PUT", "/api/machines/mini/awake", `{"mode":"off"}`, 502, "offline")

	a.fails("POST", "/api/machines/gpu/projects", `{"name":"app","path":"relative"}`, 400, "bad_dir")
	a.call("POST", "/api/machines/gpu/projects", `{"name":"app","path":"/srv/app","allow":["Bash(go test:*)"]}`, nil)
	if p := a.machines()["gpu"].Projects; len(p) != 1 || p[0].Allow[0] != "Bash(go test:*)" {
		t.Fatalf("%+v", p)
	}
	a.call("DELETE", "/api/machines/gpu/projects/app", "", nil)
	a.fails("DELETE", "/api/machines/gpu/projects/app", "", 404, "unknown_project")

	a.fails("PATCH", "/api/machines/gpu", `{"alias":"Bad Name"}`, 400, "bad_name")
	a.call("PATCH", "/api/machines/gpu", `{"alias":"box","description":" runs models ","tags":["gpu"]}`, nil)
	if m := a.machines()["box"]; m.Description != "runs models" || len(m.Tags) != 1 {
		t.Fatalf("%+v", m.Machine)
	}

	var removed map[string]bool
	a.call("DELETE", "/api/machines/mini", "", &removed)
	if !removed["pending"] || !a.machines()["mini"].PendingRemoval {
		t.Fatal("offline removal should stay pending")
	}
	a.call("DELETE", "/api/machines/mini?forget=1", "", nil)
	a.call("DELETE", "/api/machines/box", "", &removed)
	if removed["pending"] || fake.count("leave") != 1 || len(a.machines()) != 0 {
		t.Fatal("not removed")
	}
}

func TestSetupRunsInTheBackground(t *testing.T) {
	a, fake := hostWith(t)
	a.fails("POST", "/api/machines/gpu/setup", `{"use_token":true}`, 400, "no_token")
	a.fails("POST", "/api/machines/nope/setup", `{"use_token":false}`, 404, "unknown_machine")
	fake.delay = 100 * time.Millisecond
	var first, second operation
	a.call("POST", "/api/machines/gpu/setup", `{"use_token":false}`, &first)
	a.call("POST", "/api/machines/gpu/setup", `{"use_token":false}`, &second)
	if first.State != "running" || second.ID != first.ID {
		t.Fatalf("%+v %+v", first, second)
	}
	eventually(t, "setup", func() bool {
		var op operation
		a.call("GET", "/api/operations/"+first.ID, "", &op)
		return op.State == "done"
	})
	if fake.count("setup") != 1 {
		t.Fatal("setup ran twice")
	}
}

func TestJobLifecycle(t *testing.T) {
	a, fake := hostWith(t)
	a.waitStatus("gpu", "ready")
	a.fails("POST", "/api/jobs", `{"target":"gpu","prompt":"  "}`, 400, "empty_prompt")
	a.fails("POST", "/api/jobs", `{"target":"nope","prompt":"hi"}`, 404, "unknown_machine")
	var started startView
	a.call("POST", "/api/jobs", `{"target":"gpu","prompt":"run the tests","name":"tests"}`, &started)
	if len(started.Started) != 1 || started.Started[0] != "tests" {
		t.Fatalf("%+v", started)
	}
	a.waitStatus("gpu", "working")

	var job jobView
	a.call("GET", "/api/jobs/tests", "", &job)
	a.call("GET", "/api/jobs/tests", "", &job)
	if job.Job == nil || job.Job.Turns[0].Prompt != "run the tests" || fake.count("job.get") != 1 {
		t.Fatalf("%+v, %d calls", job, fake.count("job.get"))
	}
	fake.events["tests"] = []json.RawMessage{json.RawMessage(`{"type":"system"}`)}
	var events core.Events
	a.call("GET", "/api/jobs/tests/events?turn=1&offset=0", "", &events)
	if len(events.Lines) != 1 {
		t.Fatalf("%+v", events)
	}
	a.fails("GET", "/api/jobs/tests/events?turn=0&offset=0", "", 400, "bad_request")

	a.call("POST", "/api/jobs/tests/stop", "", nil)
	a.call("POST", "/api/jobs/tests/reply", `{"prompt":"again"}`, nil)
	a.call("GET", "/api/jobs/tests", "", &job)
	if len(job.Job.Turns) != 2 || job.Ref.State != core.Running {
		t.Fatalf("%+v", job)
	}

	// A finished job is noticed even when nobody opens it.
	fake.mu.Lock()
	fake.jobs["tests"].State = core.Done
	fake.mu.Unlock()
	eventually(t, "job done", func() bool {
		a.call("POST", "/api/machines/refresh", "", nil)
		var v struct{ Jobs []host.JobRef }
		a.call("GET", "/api/jobs", "", &v)
		return v.Jobs[0].State == core.Done
	})
	a.fails("GET", "/api/jobs/nope", "", 404, "unknown_job")
}

func TestJobsForATag(t *testing.T) {
	a, _ := hostWith(t)
	var started startView
	a.call("POST", "/api/jobs", `{"target":"@linux","prompt":"hi","name":"all"}`, &started)
	if len(started.Started) != 1 || len(started.Failed) != 0 {
		t.Fatalf("%+v", started)
	}
}

func TestInvite(t *testing.T) {
	a := newAPI(t)
	a.call("POST", "/api/role", `{"role":"host"}`, nil)
	var v inviteView
	a.call("POST", "/api/invite", "", &v)
	if !v.Active || !strings.HasPrefix(v.Invite, "bh1.") || time.Until(v.Expires) < 9*time.Minute {
		t.Fatalf("%+v", v)
	}
	var again inviteView
	a.call("GET", "/api/invite", "", &again)
	if again.Invite != v.Invite {
		t.Fatal("invite changed")
	}
	a.call("DELETE", "/api/invite", "", nil)
	var after inviteView
	a.call("GET", "/api/invite", "", &after)
	if after.Active || after.Invite != "" {
		t.Fatalf("%+v", after)
	}
}

func TestJoinAndLeave(t *testing.T) {
	a := newAPI(t)
	invite := core.Invite{Addrs: []string{"100.64.0.1"}, Port: 1, Secret: make([]byte, 32), Expires: time.Now().Add(time.Minute).Unix()}.Encode()
	a.fails("POST", "/api/join/plan", `{"invite":"junk"}`, 400, "bad_invite")
	var plan joinPlan
	a.call("POST", "/api/join/plan", `{"invite":"`+invite+`"}`, &plan)
	if plan.SSHCommand == "" || plan.HostAddrs[0] != "100.64.0.1" || plan.Alias == "" {
		t.Fatalf("%+v", plan)
	}
	a.fails("POST", "/api/join", `{"invite":"`+invite+`","alias":"Not OK"}`, 400, "bad_name")
	a.call("POST", "/api/join", `{"invite":"`+invite+`","alias":"mini"}`, nil)
	eventually(t, "join", func() bool {
		var v joinView
		a.call("GET", "/api/join", "", &v)
		return v.State == "done" && v.Result.Alias == "mini"
	})
	a.call("DELETE", "/api/join", "", nil)

	a.fails("POST", "/api/client/leave", "", 400, "not_paired")
	if err := (core.Config{Paired: &core.Pairing{HostID: "h-up", Host: "100.64.0.1", Alias: "mini"}}).Save(); err != nil {
		t.Fatal(err)
	}
	a.call("PUT", "/api/client/awake", `{"mode":"always"}`, nil)
	var v clientView
	a.call("GET", "/api/client", "", &v)
	if !v.Paired || v.AwakeMode != "always" || v.Report == nil {
		t.Fatalf("%+v", v)
	}
	a.call("POST", "/api/client/leave", "", nil)
}

func TestBothRoles(t *testing.T) {
	a := newAPI(t)
	pairing := &core.Pairing{HostID: "h-up", Host: "100.64.0.1", Alias: "mini"}
	if err := (core.Config{Paired: pairing}).Save(); err != nil {
		t.Fatal(err)
	}
	var state stateView
	a.call("GET", "/api/state", "", &state)
	if state.IsHost || !state.IsClient {
		t.Fatalf("client: %+v", state)
	}
	a.call("POST", "/api/role", `{"role":"host"}`, nil)
	a.call("GET", "/api/state", "", &state)
	if !state.IsHost || !state.IsClient || state.Alias != "mini" || state.HostAddr != "100.64.0.1" {
		t.Fatalf("both: %+v", state)
	}
	a.call("POST", "/api/invite", "", nil)
	var own inviteView
	a.call("GET", "/api/invite", "", &own)
	for _, path := range []string{"/api/join/plan", "/api/join"} {
		a.fails("POST", path, `{"invite":"`+own.Invite+`"}`, 400, "own_invite")
	}
	// Another host's invite is welcome on a host.
	other := core.Invite{Addrs: []string{"100.64.0.2"}, Port: 1, Secret: make([]byte, 32), Expires: time.Now().Add(time.Minute).Unix()}.Encode()
	a.call("POST", "/api/join/plan", `{"invite":"`+other+`"}`, nil)
}

func TestCancelJoin(t *testing.T) {
	a := newAPI(t)
	a.s.sys.join = func(ctx context.Context, _ client.JoinOptions) (*client.JoinResult, error) {
		<-ctx.Done()
		return nil, core.E("cancelled") // as client.Join does
	}
	invite := core.Invite{Addrs: []string{"100.64.0.1"}, Port: 1, Secret: make([]byte, 32)}.Encode()
	a.call("POST", "/api/join", `{"invite":"`+invite+`"}`, nil)
	a.call("DELETE", "/api/join", "", nil)
	eventually(t, "cancel", func() bool {
		var v joinView
		a.call("GET", "/api/join", "", &v)
		return v.State == "error" && v.Error.Code == "cancelled"
	})
}

func TestElevatePassesTheCommandAsAnArgument(t *testing.T) {
	const command = `systemctl enable --now ssh || echo "it's"`
	for _, goos := range []string{"darwin", "linux"} {
		_, args := elevateCommand(goos, command)
		if args[len(args)-1] != command {
			t.Errorf("%s: %q", goos, args)
		}
	}
}

func TestServeListensOnLoopbackAndStops(t *testing.T) {
	isolate(t)
	ctx, cancel := context.WithCancel(context.Background())
	ready := make(chan string, 1)
	done := make(chan error, 1)
	go func() { done <- Serve(ctx, Options{NoOpen: true, OnReady: func(u string) { ready <- u }}) }()
	url := <-ready
	if !strings.HasPrefix(url, "http://127.0.0.1:") || !strings.Contains(url, "/#token=") {
		t.Fatal(url)
	}
	base, _, _ := strings.Cut(url, "#")
	res, err := http.Get(base + "api/state")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusUnauthorized || res.Header.Get("Content-Security-Policy") == "" {
		t.Fatal(res.Status)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestStateShowsHowToConnectClaudeDesktop(t *testing.T) {
	a := newAPI(t)
	var state stateView
	a.call("GET", "/api/state", "", &state)
	if state.MCP != nil {
		t.Fatalf("a machine that is not a host offers MCP: %+v", state.MCP)
	}
	a.call("POST", "/api/role", `{"role":"host"}`, nil)
	a.call("GET", "/api/state", "", &state)
	if state.MCP == nil {
		t.Fatal("no MCP configuration")
	}
	var config struct {
		MCPServers map[string]struct {
			Command string            `json:"command"`
			Args    []string          `json:"args"`
			Env     map[string]string `json:"env"`
		} `json:"mcpServers"`
	}
	if err := json.Unmarshal([]byte(state.MCP.Config), &config); err != nil {
		t.Fatalf("%v\n%s", err, state.MCP.Config)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	s := config.MCPServers["boxherd"]
	// This test runs with BOXHERD_HOME set, which Claude Desktop does not inherit.
	if s.Command != exe || !filepath.IsAbs(s.Command) || !slices.Equal(s.Args, []string{"mcp"}) || s.Env["BOXHERD_HOME"] != core.Home() {
		t.Errorf("config = %s", state.MCP.Config)
	}
	if !strings.HasSuffix(state.MCP.File, "/Claude/claude_desktop_config.json") {
		t.Errorf("file = %q", state.MCP.File)
	}
}

func TestClaudeDesktopConfig(t *testing.T) {
	const exe = "/Applications/Boxherd.app/Contents/MacOS/Boxherd"
	got := desktopConfig("darwin", exe, "")
	if got.File != "~/Library/Application Support/Claude/claude_desktop_config.json" || strings.Contains(got.Config, "env") ||
		!strings.Contains(got.Config, `"command": "`+exe+`"`) {
		t.Errorf("%+v", got)
	}
	if got := desktopConfig("linux", "/usr/bin/boxherd", ""); got.File != "~/.config/Claude/claude_desktop_config.json" {
		t.Errorf("file = %q", got.File)
	}
}
