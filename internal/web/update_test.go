package web

import (
	"context"
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"boxherd/internal/core"
	"boxherd/internal/update"
)

type fakeReleases struct {
	program string // the installed one, in a temporary directory
	checks  atomic.Int32
	hold    chan struct{} // while open, the download waits
}

// releases makes the API see version 9.0.0.
func releases(t *testing.T, a *api) *fakeReleases {
	t.Helper()
	const script = "#!/bin/sh\necho '{\"version\":\"9.0.0\"}'\n"
	f := &fakeReleases{program: filepath.Join(t.TempDir(), "boxherd"), hold: make(chan struct{})}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/latest"):
			f.checks.Add(1)
			fmt.Fprint(w, `{"tag_name":"v9.0.0"}`)
		case strings.HasSuffix(r.URL.Path, "/SHA256SUMS"):
			fmt.Fprintf(w, "%x  boxherd-%s-%s\n", sha256.Sum256([]byte(script)), runtime.GOOS, runtime.GOARCH)
		default:
			select {
			case <-f.hold:
				fmt.Fprint(w, script)
			case <-r.Context().Done():
			}
		}
	}))
	t.Cleanup(server.Close)
	if err := os.WriteFile(f.program, []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	a.s.sys.updater = func() *update.Client {
		c := update.New()
		c.API, c.Web = server.URL, server.URL
		c.Exe = func() (string, error) { return f.program, nil }
		c.Service = func(string) (bool, error) { return false, nil }
		return c
	}
	return f
}

func (a *api) updateWhen(done func(updateView) bool) updateView {
	a.t.Helper()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		var v updateView
		a.call("GET", "/api/update", "", &v)
		if done(v) {
			return v
		}
		if time.Now().After(deadline) {
			a.t.Fatalf("still %+v", v)
		}
	}
}

func TestUpdate(t *testing.T) {
	a := newAPI(t)
	f := releases(t, a)
	var v updateView
	a.call("GET", "/api/update", "", &v)
	if v.Checked || v.Available != "" || !v.Auto || v.Current != core.Version || f.checks.Load() != 0 {
		t.Errorf("before a check: %+v", v)
	}
	a.fails("POST", "/api/update/install", "", http.StatusBadRequest, "update_none")

	a.call("POST", "/api/update/check", "", &v)
	a.call("POST", "/api/update/check", "", &v)
	if v.Available != "9.0.0" || v.Notes == "" || v.Restart != "ui" || f.checks.Load() != 1 {
		t.Errorf("checked %d times: %+v", f.checks.Load(), v)
	}

	// Nothing in the request chooses what is installed.
	a.call("POST", "/api/update/install", `{"version":"6.6.6","url":"https://evil.example/"}`, &v)
	if v.Stage == "" {
		t.Errorf("not installing: %+v", v)
	}
	a.fails("POST", "/api/update/install", "", http.StatusBadRequest, "update_busy")
	close(f.hold)
	v = a.updateWhen(func(v updateView) bool { return v.Stage == "" })
	if v.Installed != "9.0.0" || v.Available != "" || v.Error != nil {
		t.Errorf("installed: %+v", v)
	}
	a.fails("POST", "/api/update/install", "", http.StatusBadRequest, "update_none")
}

// The app is told to start again, and only the app.
func TestUpdateRelaunchesTheApp(t *testing.T) {
	a := newAPI(t)
	relaunched := make(chan string, 1)
	a.s.relaunch = func(bundle string) error { relaunched <- bundle; return nil }
	f := releases(t, a)
	close(f.hold)
	a.call("POST", "/api/update/check", "", nil)
	a.call("POST", "/api/update/install", "", nil)
	v := a.updateWhen(func(v updateView) bool { return v.Stage == "" })
	if v.Restart != "ui" {
		t.Errorf("a plain program restarts %q", v.Restart)
	}
	select {
	case bundle := <-relaunched:
		t.Errorf("relaunched %q", bundle)
	case <-time.After(relaunchDelay + 500*time.Millisecond):
	}
}

// Closing the server ends a download and waits for it to clean up.
func TestCloseEndsAnUpdate(t *testing.T) {
	a := newAPI(t)
	f := releases(t, a)
	a.call("POST", "/api/update/check", "", nil)
	a.call("POST", "/api/update/install", "", nil)
	a.stop()
	if got, err := os.ReadDir(filepath.Dir(f.program)); err != nil || len(got) != 1 {
		t.Errorf("left %v %v", got, err)
	}
	a.s.updates.mu.Lock()
	defer a.s.updates.mu.Unlock()
	if a.s.updates.stage != "" {
		t.Error("close did not wait")
	}
}

func TestCheckFailsQuietly(t *testing.T) {
	a := newAPI(t)
	var v updateView
	a.call("POST", "/api/update/check", "", &v)
	if v.CheckError == nil || v.CheckError.Code != "update_check_failed" || v.Available != "" {
		t.Errorf("%+v", v)
	}
}

func TestDailyCheckCanBeSwitchedOff(t *testing.T) {
	a := newAPI(t)
	f := releases(t, a)
	t.Setenv("BOXHERD_NO_UPDATE_CHECK", "") // only the switch is under test
	a.call("PUT", "/api/settings", `{"auto_update":false}`, nil)
	var v updateView
	a.call("GET", "/api/update", "", &v)
	if v.Auto {
		t.Error("still on")
	}
	daily := func() {
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
		defer cancel()
		a.s.checkDaily(ctx, 10*time.Millisecond)
	}
	daily()
	if f.checks.Load() != 0 {
		t.Error("checked while off")
	}
	a.call("PUT", "/api/settings", `{"auto_update":true}`, nil)
	daily()
	if f.checks.Load() != 1 {
		t.Errorf("checked %d times", f.checks.Load())
	}
}
