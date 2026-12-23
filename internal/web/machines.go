package web

import (
	"context"
	"net/http"
	"slices"
	"sync"
	"time"

	"boxherd/internal/core"
	"boxherd/internal/host"
)

const (
	statusMaxAge = 5 * time.Second
	historySize  = 60
)

// sample is one point of a machine's short history.
type sample struct {
	At      time.Time `json:"at"`
	Latency float64   `json:"latency_ms"`
	CPU     float64   `json:"cpu_percent"`
	Memory  float64   `json:"mem_percent"`
}

// monitor keeps the machine status fresh. Only one round of SSH connections
// runs at a time, however often the UI polls.
type monitor struct {
	mu      sync.Mutex
	done    chan struct{} // non-nil while a round runs
	again   bool          // something changed during the round
	at      time.Time
	err     *core.Error
	history map[string][]sample
}

func (m *monitor) wait() {
	for {
		m.mu.Lock()
		done := m.done
		m.mu.Unlock()
		if done == nil {
			return
		}
		<-done
	}
}

// refresh starts a round when the last one is older than maxAge.
func (s *server) refresh(h *host.Host, maxAge time.Duration) {
	m := &s.monitor
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.done != nil {
		m.again = m.again || maxAge == 0
		return
	}
	if maxAge > 0 && time.Since(m.at) < maxAge {
		return
	}
	done := make(chan struct{})
	m.done = done
	go func() {
		defer close(done)
		for {
			err := s.round(s.ctx, h)
			m.mu.Lock()
			m.at, m.err = time.Now(), redacted(err)
			if !m.again || s.ctx.Err() != nil {
				m.done = nil
				m.mu.Unlock()
				return
			}
			m.again = false
			m.mu.Unlock()
		}
	}()
}

func (s *server) round(ctx context.Context, h *host.Host) error {
	all, err := h.List(ctx)
	if err != nil {
		return err
	}
	s.record(all)
	return settleJobs(ctx, h, all)
}

func (s *server) record(all []*host.Machine) {
	m := &s.monitor
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.history == nil {
		m.history = map[string][]sample{}
	}
	for _, box := range all {
		if box.Status == "offline" {
			continue
		}
		p := sample{At: time.Now().UTC(), Latency: float64(box.LatencyMS)}
		if box.Report != nil && box.Report.Metrics != nil {
			x := box.Report.Metrics
			p.CPU = float64(x.CPUPercent)
			if x.MemTotalBytes > 0 {
				p.Memory = 100 * float64(x.MemUsedBytes) / float64(x.MemTotalBytes)
			}
		}
		m.history[box.ID] = append(m.history[box.ID], p)
		h := m.history[box.ID]
		m.history[box.ID] = h[max(0, len(h)-historySize):]
	}
}

// settleJobs asks for the outcome of jobs that are no longer running, so the
// job list does not keep saying "running".
func settleJobs(ctx context.Context, h *host.Host, all []*host.Machine) error {
	refs, err := h.Store.Jobs()
	if err != nil {
		return err
	}
	for _, ref := range refs {
		if ref.State != core.Running {
			continue
		}
		i := slices.IndexFunc(all, func(m *host.Machine) bool { return m.Alias == ref.Machine })
		if i < 0 || all[i].Status == "offline" || all[i].Report == nil {
			continue
		}
		if slices.ContainsFunc(all[i].Report.Running, func(j core.JobInfo) bool { return j.Name == ref.Name }) {
			continue
		}
		jobCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		_, _, err := h.Job(jobCtx, ref.Name)
		cancel()
		if err != nil && core.AsError(err).Code == "unknown_job" {
			if _, err := h.Store.MarkLost(ref.Name); err != nil { // it never started
				return err
			}
		}
	}
	return nil
}

type machineView struct {
	*host.Machine
	History []sample `json:"history"`
}

type machinesView struct {
	Machines   []machineView `json:"machines"`
	Checked    bool          `json:"checked"` // false until the first round ends
	Refreshing bool          `json:"refreshing"`
	Error      *core.Error   `json:"error,omitempty"`
}

// getMachines answers at once from the registry and refreshes in the background.
func (s *server) getMachines(*http.Request) (any, error) {
	h, err := s.openHost()
	if err != nil {
		return nil, err
	}
	s.refresh(h, statusMaxAge)
	all, err := h.Store.Machines()
	if err != nil {
		return nil, err
	}
	m := &s.monitor
	m.mu.Lock()
	defer m.mu.Unlock()
	v := machinesView{Machines: []machineView{}, Checked: !m.at.IsZero(), Refreshing: m.done != nil, Error: m.err}
	for _, box := range all {
		history := append([]sample{}, m.history[box.ID]...)
		v.Machines = append(v.Machines, machineView{box, history})
	}
	return v, nil
}

func (s *server) postRefresh(*http.Request) (any, error) {
	h, err := s.openHost()
	if err != nil {
		return nil, err
	}
	s.refresh(h, 0)
	return ok, nil
}

func (s *server) patchMachine(r *http.Request) (any, error) {
	var in struct {
		Alias       *string  `json:"alias"`
		Description *string  `json:"description"`
		Tags        []string `json:"tags"`
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	h, err := s.openHost()
	if err != nil {
		return nil, err
	}
	alias := r.PathValue("alias")
	if in.Description != nil || in.Tags != nil {
		if err := h.Describe(alias, in.Description, in.Tags); err != nil {
			return nil, err
		}
	}
	if in.Alias != nil && *in.Alias != alias {
		if err := h.Rename(alias, *in.Alias); err != nil {
			return nil, err
		}
		alias = *in.Alias
	}
	return map[string]string{"alias": alias}, nil
}

func (s *server) deleteMachine(r *http.Request) (any, error) {
	h, err := s.openHost()
	if err != nil {
		return nil, err
	}
	alias := r.PathValue("alias")
	if r.URL.Query().Get("forget") == "1" {
		return map[string]bool{"pending": false}, h.Forget(alias)
	}
	pending, err := h.Remove(r.Context(), alias)
	if err != nil {
		return nil, err
	}
	return map[string]bool{"pending": pending}, nil
}

func (s *server) putMachineAwake(r *http.Request) (any, error) {
	var in struct {
		Mode string `json:"mode"`
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	if !validAwake(in.Mode) {
		return nil, core.E("bad_awake", "mode", in.Mode)
	}
	h, err := s.openHost()
	if err != nil {
		return nil, err
	}
	return ok, h.SetAwake(r.Context(), r.PathValue("alias"), in.Mode)
}

func (s *server) postLogout(r *http.Request) (any, error) {
	var in struct {
		Login string `json:"login"`
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	// "" is a release that does not say how it is signed in; it answers that it
	// needs an update.
	if in.Login != "" && in.Login != core.LoginToken && in.Login != core.LoginOwn {
		return nil, core.E("bad_request")
	}
	h, err := s.openHost()
	if err != nil {
		return nil, err
	}
	return h.Logout(r.Context(), r.PathValue("alias"), in.Login)
}

func validAwake(mode string) bool { return mode == "off" || mode == "jobs" || mode == "always" }

func (s *server) postProject(r *http.Request) (any, error) {
	var in struct {
		Name  string   `json:"name"`
		Path  string   `json:"path"`
		Allow []string `json:"allow"`
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	if in.Path == "" {
		return nil, core.E("bad_request")
	}
	h, err := s.openHost()
	if err != nil {
		return nil, err
	}
	return h.AddProject(r.Context(), r.PathValue("alias"), in.Name, in.Path, in.Allow)
}

func (s *server) deleteProject(r *http.Request) (any, error) {
	h, err := s.openHost()
	if err != nil {
		return nil, err
	}
	return ok, h.RemoveProject(r.PathValue("alias"), r.PathValue("name"))
}
