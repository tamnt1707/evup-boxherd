package web

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"boxherd/internal/core"
	"boxherd/internal/host"
)

// The session token must not appear in the browser's arguments.
func TestBrowserIsOpenedWithoutTheTokenInItsArguments(t *testing.T) {
	isolate(t)
	bin := t.TempDir()
	record := filepath.Join(bin, "record")
	// Records its arguments and what the file they name contains.
	script := "#!/bin/sh\n{ echo \"ARGS $*\"; stat -c %a \"$1\" 2>/dev/null || stat -f %Lp \"$1\"; cat \"$1\"; } > " + record + ".tmp\nmv " + record + ".tmp " + record + "\n"
	for _, name := range []string{"open", "xdg-open"} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte(script), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin+":/bin:/usr/bin")
	ctx, cancel := context.WithCancel(context.Background())
	ready := make(chan string, 1)
	done := make(chan error, 1)
	go func() { done <- Serve(ctx, Options{OnReady: func(u string) { ready <- u }}) }()
	url := <-ready
	_, token, _ := strings.Cut(url, "#token=")
	eventually(t, "browser", func() bool { _, err := os.Stat(record); return err == nil })
	got, err := os.ReadFile(record)
	if err != nil {
		t.Fatal(err)
	}
	args, rest, _ := strings.Cut(string(got), "\n")
	mode, page, _ := strings.Cut(rest, "\n")
	if token == "" || strings.Contains(args, token) {
		t.Errorf("arguments carry the token: %q", args)
	}
	if mode != "600" || !strings.Contains(page, url) {
		t.Errorf("launch page: mode %s, %q", mode, page)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if left, _ := filepath.Glob(core.Path("open-ui-*")); len(left) != 0 {
		t.Errorf("launch page left behind: %v", left)
	}
}

func TestKeepingTheOwnLoginRemovesTheSharedToken(t *testing.T) {
	a, fake := hostWith(t)
	if err := host.SetToken("sk-ant-oat01-0123456789abcdef"); err != nil {
		t.Fatal(err)
	}
	setup := func(body string) {
		var op operation
		a.call("POST", "/api/machines/gpu/setup", body, &op)
		eventually(t, "setup", func() bool {
			a.call("GET", "/api/operations/"+op.ID, "", &op)
			return op.State == "done"
		})
	}
	setup(`{"use_token":true}`)
	if n := fake.count("token.clear"); n != 0 {
		t.Fatalf("cleared %d times while sending the token", n)
	}
	setup(`{"use_token":false}`)
	if n := fake.count("token.clear"); n != 1 {
		t.Errorf("token.clear calls = %d", n)
	}
}

// A rename, removal or second project made during a slow call must survive it.
func TestSlowCallsDoNotUndoOtherChanges(t *testing.T) {
	a, fake := hostWith(t)
	h, err := a.s.openHost()
	if err != nil {
		t.Fatal(err)
	}
	fake.during = func(op string) {
		if op == "checkdir" {
			fake.during = nil
			if err := h.Rename("gpu", "box"); err != nil {
				t.Error(err)
			}
			if _, err := h.AddProject(context.Background(), "box", "other", "/srv/other", nil); err != nil {
				t.Error(err)
			}
		}
	}
	if _, err := h.AddProject(context.Background(), "gpu", "app", "/srv/app", nil); err != nil {
		t.Fatal(err)
	}
	m, err := h.Store.Machine("box")
	if err != nil || len(m.Projects) != 2 {
		t.Fatalf("after a concurrent rename and add: %+v %v", m, err)
	}
	for _, op := range []string{"awake", "checkdir"} {
		fake.during = func(got string) {
			if got == op {
				fake.during = nil
				if err := h.Forget("box"); err != nil {
					t.Error(err)
				}
			}
		}
		if op == "awake" {
			err = h.SetAwake(context.Background(), "box", "off")
		} else {
			_, err = h.AddProject(context.Background(), "box", "late", "/srv/late", nil)
		}
		if core.AsError(err).Code != "machine_gone" {
			t.Errorf("%s: %v", op, err)
		}
		if all, err := h.Store.Machines(); err != nil || len(all) != 1 { // only mini
			t.Fatalf("%s brought a removed machine back: %v %v", op, all, err)
		}
		if op == "awake" {
			port, key := fake.listen(t)
			seed(t, h, host.Machine{ID: "SHA256:one", Alias: "box", OS: "linux", Port: port, HostKey: key})
		}
	}
}

func TestAJobStillStartingIsNotMarkedLost(t *testing.T) {
	a, fake := hostWith(t)
	a.waitStatus("gpu", "ready")
	h, err := a.s.openHost()
	if err != nil {
		t.Fatal(err)
	}
	// A poll arrives after the name is reserved and before the job exists there.
	fake.during = func(op string) {
		if op != "job.start" {
			return
		}
		all, err := h.Store.Machines()
		if err != nil {
			t.Error(err)
		}
		for _, m := range all {
			if m.Alias == "gpu" {
				m.Report.Running, m.Status = nil, "ready"
				if err := settleJobs(context.Background(), h, []*host.Machine{m}); err != nil {
					t.Error(err)
				}
			}
		}
		if ref, err := h.Store.Job("early"); err != nil || ref.State != core.Running {
			t.Errorf("while starting: %+v %v", ref, err)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	targets, err := h.Resolve("gpu")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.Run(ctx, targets[0], "early", "hi", false, ""); err != nil {
		t.Fatal(err)
	}
	if fake.count("job.get") == 0 {
		t.Error("the poll did not ask about the job")
	}
}

func TestTheStateAJobStartedInIsKept(t *testing.T) {
	a, fake := hostWith(t)
	fake.ends = core.Failed
	h, err := a.s.openHost()
	if err != nil {
		t.Fatal(err)
	}
	targets, err := h.Resolve("gpu")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.Run(context.Background(), targets[0], "quick", "hi", false, ""); err != nil {
		t.Fatal(err)
	}
	if ref, err := h.Store.Job("quick"); err != nil || ref.State != core.Failed {
		t.Errorf("ref = %+v, %v", ref, err)
	}
}
