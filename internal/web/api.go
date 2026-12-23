package web

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"os/user"
	"runtime"
	"slices"
	"strings"

	"boxherd/internal/core"
	"boxherd/internal/host"
	"boxherd/internal/i18n"
	"boxherd/internal/pairing"
)

// handlerFunc returns the response body, or an error with a stable code.
type handlerFunc func(r *http.Request) (any, error)

func (s *server) api() http.Handler {
	mux := http.NewServeMux()
	handle := func(pattern string, f handlerFunc) {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
			data, err := f(r)
			if err != nil {
				e := core.AsError(err)
				writeError(w, statusOf(e.Code), e)
				return
			}
			writeJSON(w, http.StatusOK, data)
		})
	}

	handle("GET /api/state", s.getState)
	handle("POST /api/role", s.postRole)
	handle("PUT /api/settings", s.putSettings)
	handle("PUT /api/token", s.putToken)
	handle("POST /api/token/terminal", s.postTokenTerminal)

	handle("GET /api/machines", s.getMachines)
	handle("POST /api/machines/refresh", s.postRefresh)
	handle("PATCH /api/machines/{alias}", s.patchMachine)
	handle("DELETE /api/machines/{alias}", s.deleteMachine)
	handle("PUT /api/machines/{alias}/awake", s.putMachineAwake)
	handle("POST /api/machines/{alias}/setup", s.postSetup)
	handle("POST /api/machines/{alias}/logout", s.postLogout)
	handle("POST /api/machines/{alias}/login/terminal", s.postLoginTerminal)
	handle("POST /api/machines/{alias}/projects", s.postProject)
	handle("DELETE /api/machines/{alias}/projects/{name}", s.deleteProject)
	handle("GET /api/operations/{id}", s.getOperation)

	handle("POST /api/invite", s.postInvite)
	handle("GET /api/invite", s.getInvite)
	handle("DELETE /api/invite", s.deleteInvite)

	handle("GET /api/discovery", s.getDiscovery)
	handle("PUT /api/discovery", s.putDiscovery)
	handle("POST /api/discovery/requests/{id}", s.postDecision)

	handle("GET /api/jobs", s.getJobs)
	handle("POST /api/jobs", s.postJob)
	handle("GET /api/jobs/{name}", s.getJob)
	handle("GET /api/jobs/{name}/events", s.getEvents)
	handle("POST /api/jobs/{name}/reply", s.postReply)
	handle("POST /api/jobs/{name}/stop", s.postStop)

	handle("POST /api/command", s.postCommand)
	handle("DELETE /api/command", s.deleteCommand)

	handle("GET /api/update", s.getUpdate)
	handle("POST /api/update/check", s.postUpdateCheck)
	handle("POST /api/update/install", s.postUpdateInstall)

	handle("GET /api/client", s.getClient)
	handle("PUT /api/client/awake", s.putClientAwake)
	handle("POST /api/client/leave", s.postLeave)
	handle("POST /api/scan", s.postScan)
	handle("POST /api/join/plan", s.postJoinPlan)
	handle("POST /api/join/confirm", s.postJoinConfirm)
	handle("POST /api/join", s.postJoin)
	handle("GET /api/join", s.getJoin)
	handle("DELETE /api/join", s.deleteJoin)

	handle("/api/", func(*http.Request) (any, error) { return nil, core.E("not_found") })
	return mux
}

func statusOf(code string) int {
	switch {
	case code == "not_found" || strings.HasPrefix(code, "unknown_"):
		return http.StatusNotFound
	case code == "offline" || code == "agent_failed":
		return http.StatusBadGateway
	case code == "internal":
		return http.StatusInternalServerError
	}
	return http.StatusBadRequest
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, e *core.Error) {
	writeJSON(w, status, map[string]any{"error": redacted(e)})
}

// redacted copies an error without any Claude credential in it.
func redacted(err error) *core.Error {
	if err == nil {
		return nil
	}
	e := core.AsError(err)
	out := &core.Error{Code: e.Code, Args: map[string]string{}}
	for k, v := range e.Args {
		out.Args[k] = core.Redact(v)
	}
	return out
}

// decode reads a JSON body. Requiring the JSON content type means a foreign
// page cannot send one without a preflight request.
func decode(r *http.Request, v any) error {
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		return core.E("bad_request")
	}
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		return core.E("bad_request")
	}
	if _, err := d.Token(); !errors.Is(err, io.EOF) {
		return core.E("bad_request")
	}
	return nil
}

var ok = map[string]bool{"ok": true}

func (s *server) getCatalog(w http.ResponseWriter, r *http.Request) {
	lang := r.PathValue("lang")
	if !slices.Contains(i18n.Languages, lang) {
		writeError(w, http.StatusNotFound, core.E("not_found"))
		return
	}
	writeJSON(w, http.StatusOK, i18n.Catalog(lang))
}

type stateView struct {
	IsHost     bool   `json:"is_host"`
	IsClient   bool   `json:"is_client"`
	Lang       string `json:"lang"` // "" follows the system
	SystemLang string `json:"system_lang"`
	Theme      string `json:"theme"`
	HasToken   bool   `json:"has_token"`
	Hostname   string `json:"hostname"`
	User       string `json:"user"`
	Platform   string `json:"platform"`
	Version    string `json:"version"`
	Alias      string `json:"alias"`
	HostAddr   string `json:"host_addr"`
	// MCP is how Claude Desktop connects to this machine; only a host has it.
	MCP *mcpView `json:"mcp,omitempty"`
	// Name is what this host calls itself to machines looking for one.
	Name string `json:"name,omitempty"`
	// Command is the boxherd command on PATH.
	Command *commandView `json:"command,omitempty"`
}

func (s *server) getState(*http.Request) (any, error) {
	cfg := core.LoadConfig()
	name, _ := os.Hostname()
	v := stateView{
		IsHost: cfg.IsHost(), IsClient: cfg.IsClient(), Lang: cfg.Lang, SystemLang: s.systemLang, Theme: theme(cfg.Theme),
		HasToken: cfg.IsHost() && host.Token() != "",
		Hostname: name, Platform: runtime.GOOS, Version: core.Version,
		Alias: cfg.Pairing().Alias, HostAddr: cfg.Pairing().Host,
	}
	if u, err := user.Current(); err == nil {
		v.User = u.Username
	}
	if command, _, err := s.sys.cli.inspect(); err == nil {
		v.Command = &command
	}
	if cfg.IsHost() {
		v.Name = host.Name()
	}
	if exe, err := os.Executable(); err == nil && cfg.IsHost() {
		// Claude Desktop does not inherit this process's environment.
		m := desktopConfig(runtime.GOOS, exe, os.Getenv("BOXHERD_HOME"))
		v.MCP = &m
	}
	return v, nil
}

// mcpView is shown in Settings, for the person to copy. Boxherd never edits
// Claude Desktop's configuration itself.
type mcpView struct {
	Config string `json:"config"` // the JSON to put in the file
	File   string `json:"file"`
}

func desktopConfig(goos, exe, home string) mcpView {
	type serverConfig struct {
		Command string            `json:"command"`
		Args    []string          `json:"args"`
		Env     map[string]string `json:"env,omitempty"`
	}
	c := serverConfig{Command: exe, Args: []string{"mcp"}}
	if home != "" {
		c.Env = map[string]string{"BOXHERD_HOME": home}
	}
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	_ = enc.Encode(map[string]any{"mcpServers": map[string]serverConfig{"boxherd": c}}) // strings only: it cannot fail
	dir := "~/.config"
	if goos == "darwin" {
		dir = "~/Library/Application Support"
	}
	return mcpView{Config: strings.TrimSpace(b.String()), File: dir + "/Claude/claude_desktop_config.json"}
}

func (s *server) postRole(r *http.Request) (any, error) {
	var in struct {
		Role string `json:"role"`
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	// The client role is taken by joining a host, so only "host" is set here.
	if in.Role != "host" {
		return nil, core.E("bad_request")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return ok, host.Init()
}

func (s *server) putSettings(r *http.Request) (any, error) {
	var in struct {
		Lang  *string `json:"lang"`
		Theme *string `json:"theme"`
		Name  *string `json:"name"` // of this host; "" means the computer's
		// AutoUpdate is whether to check for updates once a day.
		AutoUpdate *bool `json:"auto_update"`
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	if in.Lang != nil && *in.Lang != "" && !slices.Contains(i18n.Languages, *in.Lang) {
		return nil, core.E("bad_request")
	}
	if in.Theme != nil && *in.Theme != theme(*in.Theme) {
		return nil, core.E("bad_request")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	cfg := core.LoadConfig()
	if in.Lang != nil {
		cfg.Lang = *in.Lang
	}
	if in.Theme != nil {
		cfg.Theme = *in.Theme
	}
	if in.Name != nil {
		cfg.Name = pairing.CleanName(*in.Name)
	}
	if in.AutoUpdate != nil {
		cfg.NoUpdateCheck = !*in.AutoUpdate
	}
	return ok, cfg.Save()
}

// putToken stores or removes the shared token. No endpoint returns it.
func (s *server) putToken(r *http.Request) (any, error) {
	var in struct {
		Token string `json:"token"`
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	if _, err := s.openHost(); err != nil {
		return nil, err
	}
	return ok, host.SetToken(in.Token)
}

// postLoginTerminal signs a machine in with its own account: it runs "setup
// <alias> --login" of this program in a terminal, where the person follows
// Claude's sign-in. It reads nothing from the request but the machine's alias,
// which must be one in the registry.
func (s *server) postLoginTerminal(r *http.Request) (any, error) {
	h, err := s.openHost()
	if err != nil {
		return nil, err
	}
	m, err := h.Store.Machine(r.PathValue("alias"))
	if err != nil {
		return nil, err
	}
	if !core.ValidName(m.Alias) {
		return nil, core.E("bad_name", "name", m.Alias)
	}
	exe, err := s.sys.cli.exe()
	if err != nil {
		return nil, err
	}
	// The terminal does not inherit this process's environment.
	var env []string
	var prefix string
	if home := os.Getenv("BOXHERD_HOME"); home != "" {
		env = []string{"BOXHERD_HOME=" + home}
		prefix = "BOXHERD_HOME=" + host.ShellQuote(home) + " "
	}
	// To copy: "boxherd" where that is this program, else its full path.
	program := host.ShellQuote(exe)
	if command, _, err := s.sys.cli.inspect(); err == nil && (command.State == "installed" || command.State == "self") {
		program = "boxherd"
	}
	opened := s.sys.openTerminal(env, exe, "setup", m.Alias, "--login") == nil
	return map[string]any{"opened": opened, "command": prefix + program + " setup " + m.Alias + " --login"}, nil
}

// postTokenTerminal starts "claude setup-token" in a terminal on this machine.
// It reads nothing from the request. When no terminal opens, the UI shows the
// command instead.
func (s *server) postTokenTerminal(*http.Request) (any, error) {
	if _, err := s.openHost(); err != nil {
		return nil, err
	}
	claude := s.sys.findClaude()
	opened := claude != "" && s.sys.openTerminal(nil, claude, "setup-token") == nil
	return map[string]any{"opened": opened, "command": setupTokenCommand}, nil
}
