// Package web serves the management UI and its local API on 127.0.0.1.
package web

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"embed"
	"encoding/base64"
	"errors"
	"fmt"
	"html"
	"io/fs"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"boxherd/internal/client"
	"boxherd/internal/core"
	"boxherd/internal/host"
	"boxherd/internal/i18n"
	"boxherd/internal/pairing"
	"boxherd/internal/update"
)

//go:embed all:static
var embedded embed.FS

// Options configures Serve.
type Options struct {
	Port    int  // 0 picks a free port
	NoOpen  bool // do not open a browser
	OnReady func(url string)
	// Relaunch starts the Mac app again after it was updated. Without it the
	// person is asked to restart.
	Relaunch func(bundle string) error
}

// system is what the server does to this machine outside its state directory.
// Tests replace it, so that they never touch services or ask for admin rights.
type system struct {
	join         func(context.Context, client.JoinOptions) (*client.JoinResult, error)
	leave        func() error
	scan         func(context.Context) []pairing.Found
	clientStatus func(context.Context) *core.MachineStatus
	sshCommand   func() (string, error)
	elevate      func(context.Context, string) error
	systemLang   func() string
	findClaude   func() string
	openTerminal func(env []string, argv ...string) error
	cli          commandSystem
	updater      func() *update.Client
}

func realSystem() system {
	return system{
		join:         client.Join,
		leave:        client.Leave,
		scan:         client.Scan,
		clientStatus: client.Status,
		sshCommand:   client.SSHCommand,
		elevate:      elevate,
		systemLang:   i18n.Detect,
		findClaude:   client.FindClaude,
		openTerminal: openTerminal,
		cli:          realCommandSystem(),
		updater:      update.New,
	}
}

type server struct {
	ctx        context.Context
	token      string
	hosts      map[string]bool // accepted Host headers
	sys        system
	systemLang string
	static     fs.FS

	mu   sync.Mutex // guards host and config writes
	host *host.Host
	// One change to the command at a time; it may wait for a password.
	command sync.Mutex

	monitor monitor
	jobs    jobCache
	ops     operations
	invite  inviteState
	find    findState
	join    joinState
	status  clientCache
	updates updates
	// relaunch is nil outside the Mac app.
	relaunch func(bundle string) error
}

func newServer(ctx context.Context, addr string, sys system) (*server, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return nil, err
	}
	static, err := fs.Sub(embedded, "static")
	if err != nil {
		return nil, err
	}
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	return &server{
		ctx:        ctx,
		token:      base64.RawURLEncoding.EncodeToString(raw),
		hosts:      map[string]bool{"127.0.0.1:" + port: true, "localhost:" + port: true},
		sys:        sys,
		systemLang: sys.systemLang(),
		static:     static,
	}, nil
}

// Serve runs the UI until ctx ends.
func Serve(ctx context.Context, o Options) error {
	listener, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(o.Port)))
	if err != nil {
		return core.E("listen_failed", "detail", err.Error())
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	s, err := newServer(ctx, listener.Addr().String(), realSystem())
	if err != nil {
		listener.Close()
		return err
	}
	defer func() {
		cancel() // stops the SSH calls that close waits for
		s.close()
	}()
	s.relaunch = o.Relaunch
	go s.checkDaily(ctx, time.Hour)

	srv := &http.Server{Handler: s.handler(), ReadHeaderTimeout: 10 * time.Second}
	url := "http://" + listener.Addr().String() + "/#token=" + s.token
	if o.OnReady != nil {
		o.OnReady(url)
	}
	if !o.NoOpen {
		// The address was also handed to OnReady, so failing to open it is not fatal.
		if remove, err := openPrivately(openBrowser, url); err == nil {
			defer remove()
			defer time.AfterFunc(launchPageLifetime, remove).Stop()
		}
	}
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		<-ctx.Done()
		shutdown, done := context.WithTimeout(context.Background(), 3*time.Second)
		defer done()
		if srv.Shutdown(shutdown) != nil {
			_ = srv.Close()
		}
	}()
	if err := srv.Serve(listener); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	<-stopped
	return nil
}

// launchPageLifetime is how long the browser has to read the launch page.
const launchPageLifetime = time.Minute

// openPrivately opens url in the browser without putting it, and the session
// token in it, on a command line that other users of the machine can list: the
// browser gets a file only this user can read, which redirects to url.
func openPrivately(open func(target string), url string) (remove func(), err error) {
	path := core.Path("open-ui-" + core.RandomHex(8) + ".html")
	page := `<!doctype html><meta charset="utf-8"><title>Boxherd</title><meta http-equiv="refresh" content="0;url=` +
		html.EscapeString(url) + `">`
	if err := core.WriteFile(path, []byte(page), 0o600); err != nil {
		return nil, err
	}
	open(path)
	return func() { _ = os.Remove(path) }, nil
}

// closeTimeout is how long closing waits for a pairing under way to finish or
// to be undone.
const closeTimeout = 5 * time.Second

func (s *server) close() {
	s.invite.cancel()
	timeout := time.After(closeTimeout)
	wait := func(done <-chan struct{}) {
		select {
		case <-done:
		case <-timeout:
		}
	}
	if l := s.find.get(); l != nil {
		l.Close()
		wait(l.Done())
	}
	wait(s.join.stop())
	s.monitor.wait()
	// An update has ended with the context; let it take its leftovers away.
	installed := make(chan struct{})
	go func() {
		defer close(installed)
		s.updates.wg.Wait()
	}()
	wait(installed)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.host != nil {
		_ = s.host.Store.Close()
		s.host = nil
	}
}

// openHost opens the registry once, failing when this machine is not a host.
func (s *server) openHost() (*host.Host, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.host == nil {
		h, err := host.Open()
		if err != nil {
			return nil, err
		}
		s.host = h
	}
	return s.host, nil
}

func (s *server) handler() http.Handler {
	mux := http.NewServeMux()
	// Translations hold no private data and are needed to explain a bad token.
	mux.HandleFunc("GET /api/i18n/{lang}", s.getCatalog)
	mux.Handle("/api/", s.authorized(s.api()))
	mux.HandleFunc("/", s.serveStatic)
	return s.guard(mux)
}

// guard rejects requests that a page from another site could have caused,
// including DNS rebinding, and sets the security headers.
func (s *server) guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		if !s.hosts[r.Host] {
			writeError(w, http.StatusForbidden, core.E("bad_host"))
			return
		}
		if origin := r.Header.Get("Origin"); origin != "" {
			name, ok := strings.CutPrefix(origin, "http://")
			if !ok || !s.hosts[name] {
				writeError(w, http.StatusForbidden, core.E("bad_origin"))
				return
			}
		}
		if site := r.Header.Get("Sec-Fetch-Site"); site == "cross-site" && strings.HasPrefix(r.URL.Path, "/api/") {
			writeError(w, http.StatusForbidden, core.E("bad_origin"))
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *server) authorized(next http.Handler) http.Handler {
	want := []byte("Bearer " + s.token)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), want) != 1 {
			writeError(w, http.StatusUnauthorized, core.E("unauthorized"))
			return
		}
		next.ServeHTTP(w, r)
	})
}

// serveStatic serves the built UI. The saved language and theme are written
// into the page, so the first paint already has the right colors.
func (s *server) serveStatic(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if r.URL.Path != "/" && r.URL.Path != "/index.html" {
		http.FileServerFS(s.static).ServeHTTP(w, r)
		return
	}
	cfg := core.LoadConfig()
	lang := cfg.Lang
	if lang == "" {
		lang = s.systemLang
	}
	page, err := fs.ReadFile(s.static, "index.html")
	if err != nil {
		http.Error(w, i18n.New(lang).T("ui.app.not_built"), http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(personalize(page, i18n.Normalize(lang), theme(cfg.Theme)))
}

func personalize(page []byte, lang, theme string) []byte {
	page = bytes.Replace(page, []byte(`lang="en"`), fmt.Appendf(nil, `lang=%q`, lang), 1)
	return bytes.Replace(page, []byte(`data-theme="system"`), fmt.Appendf(nil, `data-theme=%q`, theme), 1)
}

func theme(t string) string {
	if t == "light" || t == "dark" {
		return t
	}
	return "system"
}
