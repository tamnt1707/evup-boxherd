package web

// A stand-in for paired clients: a real SSH server on 127.0.0.1 that answers
// `boxherd agent` requests, so the tests run the real host code.

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"io"
	"net"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"boxherd/internal/client"
	"boxherd/internal/core"
	"boxherd/internal/host"
)

type fakeClient struct {
	mu     sync.Mutex
	status core.MachineStatus
	jobs   map[string]*core.JobInfo
	events map[string][]json.RawMessage
	calls  map[string]int
	params map[string]json.RawMessage
	delay  time.Duration
	during func(op string) // runs while the host waits for the answer
	ends   string          // when set, a new job has already ended this way
	old    bool            // an earlier release, without the newer operations
}

func (f *fakeClient) count(op string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls[op]
}

func (f *fakeClient) handle(req core.Request) (any, error) {
	time.Sleep(f.delay)
	if f.during != nil {
		f.during(req.Op)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls[req.Op]++
	f.params[req.Op] = req.Params
	var p struct {
		Name   string        `json:"name"`
		Offset int           `json:"offset"`
		Mode   string        `json:"mode"`
		Path   string        `json:"path"`
		Job    core.JobStart `json:"job"`
	}
	if err := json.Unmarshal(req.Params, &p); err != nil {
		return nil, err
	}
	switch req.Op {
	case "status":
		s := f.status
		for _, name := range sortedKeys(f.jobs) {
			if j := f.jobs[name]; j.State == core.Running {
				s.Running = append(s.Running, core.JobInfo{Name: j.Name, State: j.State, Started: j.Started})
			}
		}
		return s, nil
	case "token.clear":
		return struct{}{}, nil
	case "awake":
		f.status.Awake = p.Mode
		return struct{}{}, nil
	case "checkdir":
		if !strings.HasPrefix(p.Path, "/") {
			return nil, core.E("bad_dir", "path", p.Path, "detail", "not found")
		}
		return map[string]string{"path": p.Path}, nil
	case "logout":
		if f.old {
			break
		}
		var in client.LogoutParams
		if err := json.Unmarshal(req.Params, &in); err != nil {
			return nil, err
		}
		f.status.LoggedIn, f.status.Problem, f.status.Login = false, "logged_out", ""
		return client.LogoutResult{Removed: in.Login}, nil
	case "setup":
		f.status.LoggedIn, f.status.Problem = true, ""
		f.status.ClaudeVersion, f.status.ClaudePath = "2.1.300", "/usr/local/bin/claude"
		return client.SetupResult{Path: f.status.ClaudePath, Version: f.status.ClaudeVersion}, nil
	case "job.start", "job.start_model":
		if f.old && req.Op == "job.start_model" {
			break
		}
		now := time.Now().UTC()
		j := f.jobs[p.Job.Name]
		if j == nil {
			j = &core.JobInfo{Name: p.Job.Name, Dir: p.Job.Dir, Started: now, SessionID: "session-1"}
			f.jobs[j.Name] = j
		}
		j.State = core.Running
		j.Turns = append(j.Turns, core.Turn{N: len(j.Turns) + 1, State: core.Running, Prompt: p.Job.Prompt, Started: now})
		if f.ends != "" {
			j.State, j.Turns[len(j.Turns)-1].State = f.ends, f.ends
		}
		return j, nil
	case "job.get", "job.stop":
		j := f.jobs[p.Name]
		if j == nil {
			return nil, core.E("unknown_job", "name", p.Name)
		}
		if req.Op == "job.stop" {
			j.State = core.Stopped
			last := &j.Turns[len(j.Turns)-1]
			last.State, last.Finished = core.Stopped, time.Now().UTC()
		}
		return j, nil
	case "job.events":
		lines := f.events[p.Name]
		from := min(max(p.Offset, 0), len(lines))
		return core.Events{Lines: lines[from:], Offset: int64(len(lines))}, nil
	case "leave":
		return struct{}{}, nil
	}
	return nil, core.E("unknown_op", "op", req.Op)
}

func sortedKeys[V any](m map[string]V) []string {
	out := []string{}
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

func newFakeClient(status core.MachineStatus) *fakeClient {
	return &fakeClient{status: status, jobs: map[string]*core.JobInfo{}, events: map[string][]json.RawMessage{},
		calls: map[string]int{}, params: map[string]json.RawMessage{}}
}

// listen starts the SSH server and returns its port and public host key.
func (f *fakeClient) listen(t testing.TB) (int, string) {
	t.Helper()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(key)
	if err != nil {
		t.Fatal(err)
	}
	config := &ssh.ServerConfig{PublicKeyCallback: func(ssh.ConnMetadata, ssh.PublicKey) (*ssh.Permissions, error) {
		return &ssh.Permissions{}, nil
	}}
	config.AddHostKey(signer)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			go f.serve(conn, config)
		}
	}()
	return l.Addr().(*net.TCPAddr).Port, strings.TrimSpace(string(ssh.MarshalAuthorizedKey(signer.PublicKey())))
}

func (f *fakeClient) serve(conn net.Conn, config *ssh.ServerConfig) {
	defer conn.Close()
	_, channels, requests, err := ssh.NewServerConn(conn, config)
	if err != nil {
		return
	}
	go ssh.DiscardRequests(requests)
	for c := range channels {
		channel, reqs, err := c.Accept()
		if err != nil {
			return
		}
		go func() {
			defer channel.Close()
			for r := range reqs {
				if r.Type != "exec" {
					_ = r.Reply(false, nil)
					continue
				}
				_ = r.Reply(true, nil)
				f.answer(channel)
				_, _ = channel.SendRequest("exit-status", false, ssh.Marshal(struct{ Code uint32 }{0}))
				return
			}
		}()
	}
}

func (f *fakeClient) answer(rw io.ReadWriter) {
	var req core.Request
	if json.NewDecoder(rw).Decode(&req) != nil {
		return
	}
	data, err := f.handle(req)
	res := core.Response{OK: err == nil}
	if err != nil {
		res.Error = core.AsError(err)
	} else {
		// data can point into the fake, which a test may be changing.
		f.mu.Lock()
		res.Data, _ = json.Marshal(data)
		f.mu.Unlock()
	}
	_ = json.NewEncoder(rw).Encode(res)
}

// seed registers a machine in the host's registry.
func seed(t testing.TB, h *host.Host, m host.Machine) {
	t.Helper()
	if m.Tags == nil {
		m.Tags = []string{}
	}
	if m.Projects == nil {
		m.Projects = []host.Project{}
	}
	m.User, m.Addr, m.Exe = "demo", "127.0.0.1", "/usr/local/bin/boxherd"
	if err := h.Store.Put(&m); err != nil {
		t.Fatal(err)
	}
}

// deadPort returns a port on which nothing listens, and a valid host key.
func deadPort(t testing.TB) (int, string) {
	t.Helper()
	_, key := newFakeClient(core.MachineStatus{}).listen(t)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()
	return port, key
}
