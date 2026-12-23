package host

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"boxherd/internal/client"
	"boxherd/internal/core"
)

// Host runs the operations shared by the CLI and the web UI.
type Host struct {
	Store   *Store
	pairing sync.Mutex // one new machine is recorded at a time
}

var itoa = strconv.Itoa

// Init makes this machine a host. It may be the client of another one.
func Init() error {
	if _, err := signer(); err != nil {
		return err
	}
	cfg := core.LoadConfig()
	if !cfg.IsHost() {
		cfg.HostID = "h-" + core.RandomHex(6)
		return cfg.Save()
	}
	return nil
}

// Open returns the host, failing when this machine is not one.
func Open() (*Host, error) {
	if !core.LoadConfig().IsHost() {
		return nil, core.E("not_host")
	}
	s, err := OpenStore()
	if err != nil {
		return nil, err
	}
	return &Host{Store: s}, nil
}

// audit appends to the activity log: what was done, where and when.
func audit(action, machine, detail string) {
	f, err := os.OpenFile(core.Path("activity.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	// Redact first: a token cut in half would no longer be recognized.
	if detail = core.Redact(detail); len(detail) > 500 {
		detail = strings.ToValidUTF8(detail[:500], "") + "…"
	}
	_ = json.NewEncoder(f).Encode(map[string]string{"time": time.Now().UTC().Format(time.RFC3339),
		"action": action, "machine": machine, "detail": detail})
}

func (h *Host) syncSSHConfig() error {
	all, err := h.Store.Machines()
	if err != nil {
		return err
	}
	return writeSSHConfig(all)
}

func classify(m *Machine, err error) {
	m.Problem = ""
	switch {
	case err != nil:
		e := core.AsError(err)
		if e.Code == "offline" {
			m.Status = "offline"
		} else {
			m.Status, m.Problem = "attention", e.Code
		}
	case m.Report != nil && len(m.Report.Running) > 0:
		m.Status = "working"
	case m.Report != nil && m.Report.Problem != "":
		m.Status, m.Problem = "attention", m.Report.Problem
	default:
		m.Status = "ready"
	}
}

// refresh asks one machine for its status and records what was seen.
func (h *Host) refresh(ctx context.Context, m *Machine) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var report core.MachineStatus
	info, err := call(ctx, m, "status", struct{}{}, &report)
	m.LatencyMS = 0
	if info.latency > 0 {
		m.LatencyMS = int(max(info.latency.Milliseconds(), 1))
	}
	if err == nil {
		m.Report, m.LastSeen = &report, time.Now().UTC()
	}
	classify(m, err)
}

// List returns every machine with a fresh status, asking all of them at once.
// Removals that were waiting for a machine to come back are finished here.
func (h *Host) List(ctx context.Context) ([]*Machine, error) {
	all, err := h.Store.Machines()
	if err != nil {
		return nil, err
	}
	var wg sync.WaitGroup
	for _, m := range all {
		wg.Add(1)
		go func() {
			defer wg.Done()
			h.refresh(ctx, m)
		}()
	}
	wg.Wait()
	out := []*Machine{}
	for _, m := range all {
		if m.PendingRemoval && m.Status != "offline" {
			if pending, err := h.Remove(ctx, m.Alias); err == nil && !pending {
				continue
			}
		}
		// Only what was just learned is written, and only to a machine that is
		// still there: it may have been renamed or removed meanwhile.
		var updated *Machine
		err := h.Store.Update(m.ID, func(now *Machine) {
			now.Report, now.LastSeen, now.Status, now.Problem, now.LatencyMS = m.Report, m.LastSeen, m.Status, m.Problem, m.LatencyMS
			updated = now
		})
		switch {
		case err == nil:
			out = append(out, updated)
		case core.AsError(err).Code != "machine_gone":
			return nil, err
		}
	}
	slices.SortFunc(out, func(a, b *Machine) int { return strings.Compare(a.Alias, b.Alias) })
	return out, nil
}

// Rename changes an alias. Identity is the host key, so no new pairing is needed.
func (h *Host) Rename(alias, to string) error {
	if !core.ValidName(to) {
		return core.E("bad_name", "name", to)
	}
	m, err := h.Store.Machine(alias)
	if err != nil {
		return err
	}
	if to == alias {
		return nil
	}
	if _, err := h.Store.Machine(to); err == nil {
		return core.E("alias_taken", "name", to)
	}
	if userSSHHosts()[to] {
		return core.E("alias_in_ssh_config", "name", to)
	}
	if err := h.Store.Update(m.ID, func(m *Machine) { m.Alias = to }); err != nil {
		return err
	}
	audit("rename", alias, to)
	return h.syncSSHConfig()
}

// Describe sets a machine's description and tags; nil leaves a value alone.
func (h *Host) Describe(alias string, description *string, tags []string) error {
	m, err := h.Store.Machine(alias)
	if err != nil {
		return err
	}
	for _, t := range tags {
		if !core.ValidName(t) {
			return core.E("bad_name", "name", t)
		}
	}
	err = h.Store.Update(m.ID, func(m *Machine) {
		if description != nil {
			m.Description = strings.TrimSpace(*description)
		}
		if tags != nil {
			slices.Sort(tags)
			m.Tags = slices.Compact(tags)
		}
	})
	if err != nil {
		return err
	}
	if description != nil {
		audit("describe", alias, *description)
	}
	if tags != nil {
		audit("tag", alias, strings.Join(tags, ","))
	}
	return nil
}

// Remove unpairs a machine. When it is offline, cleanup stays pending.
func (h *Host) Remove(ctx context.Context, alias string) (pending bool, err error) {
	m, err := h.Store.Machine(alias)
	if err != nil {
		return false, err
	}
	err = Call(ctx, m, "leave", struct{}{}, nil)
	if err != nil {
		switch core.AsError(err).Code {
		case "offline":
			audit("remove_pending", alias, "")
			return true, h.Store.Update(m.ID, func(m *Machine) { m.PendingRemoval = true })
		case "access_denied":
			// The key may be gone, or this may only be a changed setup on that
			// machine. Either way nothing shows that it was cleaned.
			audit("remove_unverified", alias, "")
			return false, core.E("cleanup_unverified", "name", alias)
		case "not_paired": // it says so itself: already left
		default:
			return false, err
		}
	}
	if err := h.Store.Delete(m.ID); err != nil {
		return false, err
	}
	audit("remove", alias, "")
	return false, h.syncSSHConfig()
}

// Forget drops a machine without contacting it.
func (h *Host) Forget(alias string) error {
	m, err := h.Store.Machine(alias)
	if err != nil {
		return err
	}
	if err := h.Store.Delete(m.ID); err != nil {
		return err
	}
	audit("forget", alias, "")
	return h.syncSSHConfig()
}

// SetAwake changes a client's keep-awake mode.
func (h *Host) SetAwake(ctx context.Context, alias, mode string) error {
	m, err := h.Store.Machine(alias)
	if err != nil {
		return err
	}
	if err := Call(ctx, m, "awake", map[string]string{"mode": mode}, nil); err != nil {
		return err
	}
	err = h.Store.Update(m.ID, func(m *Machine) {
		if m.Report != nil {
			m.Report.Awake = mode
		}
	})
	if err != nil {
		return err
	}
	audit("awake", alias, mode)
	return nil
}

func tokenPath() string { return core.Path("claude-token") }

// Token returns the stored shared token, or "".
func Token() string {
	b, _ := os.ReadFile(tokenPath())
	return strings.TrimSpace(string(b))
}

// SetToken stores or, when empty, removes the shared token.
func SetToken(token string) error {
	token = strings.TrimSpace(token)
	if token == "" {
		if err := os.Remove(tokenPath()); err != nil && !os.IsNotExist(err) {
			return err
		}
		audit("token_removed", "", "")
		return nil
	}
	if strings.ContainsAny(token, " \t\r\n") || len(token) < 20 {
		return core.E("bad_token")
	}
	if err := core.WriteFile(tokenPath(), []byte(token+"\n"), 0o600); err != nil {
		return err
	}
	audit("token_stored", "", "")
	return nil
}

// Setup installs Claude Code on a machine and logs it in. With useToken false
// the machine uses its own login: a shared token sent earlier would override
// it, so it is removed first.
func (h *Host) Setup(ctx context.Context, alias string, useToken bool) (*client.SetupResult, error) {
	m, err := h.Store.Machine(alias)
	if err != nil {
		return nil, err
	}
	params := map[string]string{}
	if useToken {
		if Token() == "" {
			return nil, core.E("no_token")
		}
		params["token"] = Token()
	} else {
		audit("token_clear", alias, "")
		if err := Call(ctx, m, "token.clear", struct{}{}, nil); err != nil {
			return nil, err
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	var res client.SetupResult
	audit("setup", alias, "")
	if err := Call(ctx, m, "setup", params, &res); err != nil {
		return nil, loginAdvice(err, alias, useToken)
	}
	return &res, nil
}

// Logout signs a machine's Claude Code out of the login named: the shared
// token, or the login of the user there.
func (h *Host) Logout(ctx context.Context, alias, login string) (*client.LogoutResult, error) {
	m, err := h.Store.Machine(alias)
	if err != nil {
		return nil, err
	}
	var res client.LogoutResult
	if err := Call(ctx, m, "logout", client.LogoutParams{Login: login}, &res); err != nil {
		return nil, err
	}
	audit("logout", alias, res.Removed)
	err = h.Store.Update(m.ID, func(m *Machine) {
		if m.Report == nil {
			return
		}
		m.Report.LoggedIn, m.Report.Login = res.LoggedIn, ""
		if res.LoggedIn {
			m.Report.Login = core.LoginOwn
		} else {
			m.Report.Problem = "logged_out"
		}
		classify(m, nil)
	})
	return &res, err
}

// loginAdvice makes a failed test prompt say what to do. Without a token the
// machine simply is not signed in; releases before this one call that a
// rejected token too.
func loginAdvice(err error, alias string, useToken bool) error {
	e := core.AsError(err)
	if e.Code != "token_invalid" {
		return err
	}
	if !useToken {
		return core.E("not_signed_in", "machine", alias)
	}
	if strings.Contains(e.Args["detail"], "/login") {
		delete(e.Args, "detail")
	}
	return e
}

// AddProject registers a directory on a machine after checking that it exists.
func (h *Host) AddProject(ctx context.Context, alias, name, path string, allow []string) (*Project, error) {
	if !core.ValidName(name) {
		return nil, core.E("bad_name", "name", name)
	}
	m, err := h.Store.Machine(alias)
	if err != nil {
		return nil, err
	}
	var res struct {
		Path string `json:"path"`
	}
	if err := Call(ctx, m, "checkdir", map[string]string{"path": path}, &res); err != nil {
		return nil, err
	}
	if allow == nil {
		allow = []string{}
	}
	p := Project{Name: name, Path: res.Path, Allow: allow}
	err = h.Store.Update(m.ID, func(m *Machine) {
		m.Projects = append(slices.DeleteFunc(m.Projects, func(x Project) bool { return x.Name == name }), p)
	})
	if err != nil {
		return nil, err
	}
	audit("project_add", alias, name+" "+res.Path+" "+strings.Join(allow, ","))
	return &p, nil
}

// RemoveProject unregisters a directory. Nothing on the machine is deleted.
func (h *Host) RemoveProject(alias, name string) error {
	m, err := h.Store.Machine(alias)
	if err != nil {
		return err
	}
	if _, err := project(m, name); err != nil {
		return err
	}
	err = h.Store.Update(m.ID, func(m *Machine) {
		m.Projects = slices.DeleteFunc(m.Projects, func(x Project) bool { return x.Name == name })
	})
	if err != nil {
		return err
	}
	audit("project_rm", alias, name)
	return nil
}

func project(m *Machine, name string) (Project, error) {
	names := []string{}
	for _, p := range m.Projects {
		if p.Name == name {
			return p, nil
		}
		names = append(names, p.Name)
	}
	return Project{}, core.E("unknown_project", "name", name, "machine", m.Alias, "valid", strings.Join(names, ", "))
}

// FinishRemovals cleans up machines that were offline when they were removed
// and can be reached now.
func (h *Host) FinishRemovals(ctx context.Context) error {
	all, err := h.Store.Machines()
	if err != nil {
		return err
	}
	var wg sync.WaitGroup
	for _, m := range all {
		if !m.PendingRemoval {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _ = h.Remove(ctx, m.Alias) // still pending if it cannot be done now
		}()
	}
	wg.Wait()
	return nil
}

// userSSHHosts are the names the user's own SSH configuration already uses. A
// machine must not take one: boxherd's entry would override the user's.
func userSSHHosts() map[string]bool {
	return core.SSHHosts(filepath.Join(core.UserHome(), ".ssh", "config"), core.Path("ssh_config"))
}
