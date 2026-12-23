//go:build demo

package web

// TestDemo serves the UI with made-up machines, for looking at it in a browser:
//
//	BOXHERD_DEMO_URL=/tmp/url go test -tags demo -run TestDemo -timeout 0 ./internal/web
//
// BOXHERD_DEMO_ROLE picks "host" (default), "client", "paired", "both" or "none".

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"os/signal"
	"runtime"
	"syscall"
	"testing"
	"time"

	"boxherd/internal/client"
	"boxherd/internal/core"
	"boxherd/internal/host"
	"boxherd/internal/pairing"
)

func TestDemo(t *testing.T) {
	isolate(t)
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	role := os.Getenv("BOXHERD_DEMO_ROLE")
	if role == "" {
		role = "host"
	}
	cfg := core.Config{Awake: "jobs"}
	if role == "host" || role == "both" {
		cfg.HostID = "h-demo"
	}
	if role == "paired" || role == "both" {
		cfg.Paired = &core.Pairing{HostID: "h-above", Host: "100.101.12.7", Alias: "mini"}
	}
	if err := cfg.Save(); err != nil {
		t.Fatal(err)
	}
	sys := fakeSystem()
	sys.join = slowJoin(sys.join)
	sys.scan = func(context.Context) []pairing.Found {
		found := func(name, id, addr string, tailscale bool) pairing.Found {
			return pairing.Found{Info: pairing.Info{Name: name, HostID: id, Version: "0.1.0"}, Addr: addr, Port: pairing.Port, Tailscale: tailscale}
		}
		return []pairing.Found{found("Máy bàn phòng làm việc", "h-desk", "100.101.12.7", true), found("studio", "h-studio", "192.168.1.20", false)}
	}
	status := sys.clientStatus
	sys.clientStatus = func(ctx context.Context) *core.MachineStatus {
		report := status(ctx)
		report.ClaudeVersion = "2.1.301"
		return report
	}
	if runtime.GOOS == "darwin" {
		sys.sshCommand = func() (string, error) { return "systemsetup -f -setremotelogin on", nil }
	}

	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s, err := newServer(ctx, l.Addr().String(), sys)
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()
	if cfg.IsHost() {
		seedDemo(t, s)
	}
	url := "http://" + l.Addr().String() + "/#token=" + s.token
	if err := os.WriteFile(os.Getenv("BOXHERD_DEMO_URL"), []byte(url), 0o600); err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: s.handler(), ReadHeaderTimeout: 5 * time.Second}
	go func() {
		<-ctx.Done()
		_ = srv.Close()
	}()
	_ = srv.Serve(l)
}

func seedDemo(t *testing.T, s *server) {
	h, err := s.openHost()
	if err != nil {
		t.Fatal(err)
	}
	const gb = 1 << 30
	now := time.Now().UTC()
	machine := func(alias, id, osName, arch, description string, status core.MachineStatus, tags []string, projects []host.Project) *fakeClient {
		status.OS, status.Arch, status.Version = osName, arch, "0.1.0"
		fake := newFakeClient(status)
		port, key := fake.listen(t)
		seed(t, h, host.Machine{ID: id, Alias: alias, OS: osName, Arch: arch, Description: description,
			Port: port, HostKey: key, Tags: tags, Projects: projects})
		return fake
	}
	ok := func(mem, used, cpu float64, awake string) core.MachineStatus {
		return core.MachineStatus{MemoryGB: int(mem), ClaudeVersion: "2.1.301", ClaudePath: "/usr/local/bin/claude",
			LoggedIn: true, Login: core.LoginToken, Awake: awake, Service: true,
			Metrics: &core.Metrics{CPUPercent: cpu, CPUs: 12, Load1: 1.4, MemTotalBytes: uint64(mem * gb),
				MemUsedBytes: uint64(used * gb), DiskTotalBytes: 960 * gb, DiskFreeBytes: 410 * gb, UptimeSeconds: 260000}}
	}

	gpu := machine("gpu", "SHA256:gpu", "linux", "amd64", "Linux, 64 GB, chạy mô hình và huấn luyện ban đêm",
		ok(64, 51.5, 87, "always"), []string{"gpu"}, []host.Project{
			{Name: "siftlume", Path: "/home/demo/code/siftlume", Allow: []string{"Bash(go test:*)", "Bash(git diff:*)"}},
		})
	gpu.jobs["danh-gia"] = &core.JobInfo{Name: "danh-gia", State: core.Running, Dir: "/home/demo/code/siftlume",
		Started: now.Add(-14 * time.Minute), SessionID: "s1", Turns: []core.Turn{
			{N: 1, State: core.Done, Model: "claude-opus-5-6", Prompt: "Đọc mã nguồn và tóm tắt kiến trúc.", Started: now.Add(-40 * time.Minute),
				Finished: now.Add(-37 * time.Minute), Result: "Dự án gồm ba phần: bộ thu thập, bộ xếp hạng và giao diện web.\nPhần xếp hạng chưa có kiểm thử.",
				Denials: []string{"Bash: rm -rf build/", "WebFetch: https://example.com/benchmark"}},
			{N: 2, State: core.Running, Prompt: "Viết kiểm thử cho phần xếp hạng rồi chạy toàn bộ.", Started: now.Add(-14 * time.Minute)},
		}}
	gpu.events["danh-gia"] = []json.RawMessage{
		json.RawMessage(`{"type":"assistant","message":{"content":[{"type":"text","text":"Tôi sẽ đọc bộ xếp hạng trước."}]}}`),
		json.RawMessage(`{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Read","input":{"file_path":"rank/score.go"}}]}}`),
		json.RawMessage(`{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Bash","input":{"command":"go test ./rank/..."}}]}}`),
	}
	own := ok(16, 9.2, 12, "jobs")
	own.Login = core.LoginOwn
	machine("mini", "SHA256:mini", "darwin", "arm64", "Mac mini in the living room", own, nil,
		[]host.Project{{Name: "blog", Path: "/Users/demo/blog", Allow: []string{}}})
	stale := ok(8, 7.4, 4, "jobs")
	stale.LoggedIn, stale.Login, stale.Problem = false, "", "logged_out"
	stale.Metrics.DiskFreeBytes = 31 * gb
	machine("pi", "SHA256:pi", "linux", "arm64", "Raspberry Pi 5", stale, []string{"home"}, nil)

	port, key := deadPort(t)
	last := ok(32, 8, 3, "off")
	seed(t, h, host.Machine{ID: "SHA256:laptop", Alias: "old-laptop", OS: "darwin", Arch: "amd64", Port: port, HostKey: key,
		Description: "MacBook Pro 2019", LastSeen: now.Add(-26 * time.Hour), Report: &last, Status: "offline"})

	for _, ref := range []host.JobRef{
		{Name: "danh-gia", MachineID: "SHA256:gpu", Project: "siftlume", Prompt: "Đọc mã nguồn và tóm tắt kiến trúc.", State: core.Running},
		{Name: "fix-rss", MachineID: "SHA256:mini", Project: "blog", Prompt: "Fix the broken RSS feed dates", State: core.Done},
		{Name: "backup-check", MachineID: "SHA256:laptop", Prompt: "Check that last night's backup finished", State: core.Lost},
	} {
		if err := h.Store.AddJob(ref); err != nil {
			t.Fatal(err)
		}
	}
	token := "sk-ant-oat01-demo-demo-demo-demo-demo"
	if err := host.SetToken(token); err != nil {
		t.Fatal(err)
	}
}

type joinFunc = func(context.Context, client.JoinOptions) (*client.JoinResult, error)

// slowJoin stays in the manual step long enough to look at it.
func slowJoin(next joinFunc) joinFunc {
	return func(ctx context.Context, o client.JoinOptions) (*client.JoinResult, error) {
		if o.Address != "" {
			o.Stage("compare")
			if err := o.Confirm(ctx, client.Compare{Code: "482913", Host: "studio", Addr: "192.168.1.20"}); err != nil {
				return nil, core.E("cancelled")
			}
			o.Stage("waiting_approval")
			select {
			case <-ctx.Done():
				return nil, core.E("cancelled")
			case <-time.After(20 * time.Second):
			}
		}
		for _, stage := range []string{"connecting", "enabling_ssh", "manual_ssh"} {
			o.Stage(stage)
			select {
			case <-ctx.Done():
				return nil, core.E("cancelled")
			case <-time.After(2 * time.Second):
			}
		}
		return next(ctx, o)
	}
}
