package web

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"boxherd/internal/core"
	"boxherd/internal/host"
)

const jobMaxAge = 1500 * time.Millisecond

// jobCache keeps polling from opening one SSH connection per request.
type jobCache struct {
	mu      sync.Mutex
	entries map[string]*jobEntry
}

type jobEntry struct {
	mu      sync.Mutex // held while fetching
	at      time.Time
	info    *core.JobInfo
	machine string
	err     error
}

func (c *jobCache) entry(name string) *jobEntry {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = map[string]*jobEntry{}
	}
	if c.entries[name] == nil {
		c.entries[name] = &jobEntry{}
	}
	return c.entries[name]
}

func (c *jobCache) forget(name string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.entries, name)
}

func (s *server) getJobs(*http.Request) (any, error) {
	h, err := s.openHost()
	if err != nil {
		return nil, err
	}
	s.refresh(h, statusMaxAge)
	jobs, err := h.Store.Jobs()
	if err != nil {
		return nil, err
	}
	return map[string]any{"jobs": jobs}, nil
}

type startFailure struct {
	Machine string      `json:"machine"`
	Error   *core.Error `json:"error"`
}

type startView struct {
	Started []string       `json:"started"`
	Failed  []startFailure `json:"failed"`
}

// postJob starts one job per destination; "@tag" may name several.
func (s *server) postJob(r *http.Request) (any, error) {
	var in struct {
		Target   string `json:"target"`
		Prompt   string `json:"prompt"`
		Name     string `json:"name"`
		Worktree bool   `json:"worktree"`
		Model    string `json:"model"`
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	if strings.TrimSpace(in.Prompt) == "" {
		return nil, core.E("empty_prompt")
	}
	if err := core.CheckModel(in.Model); err != nil {
		return nil, err
	}
	h, err := s.openHost()
	if err != nil {
		return nil, err
	}
	targets, err := h.Resolve(in.Target)
	if err != nil {
		return nil, err
	}
	if in.Name == "" {
		in.Name = host.NewJobName()
	}
	errs := make([]error, len(targets))
	names := make([]string, len(targets))
	var wg sync.WaitGroup
	for i, t := range targets {
		names[i] = in.Name
		if len(targets) > 1 {
			names[i] += "-" + t.Machine.Alias
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			// A closed tab must not leave a job half started.
			ctx, cancel := context.WithTimeout(s.ctx, time.Minute)
			defer cancel()
			_, errs[i] = h.Run(ctx, t, names[i], in.Prompt, in.Worktree, in.Model)
		}()
	}
	wg.Wait()
	s.refresh(h, 0)
	if len(targets) == 1 && errs[0] != nil {
		return nil, errs[0]
	}
	v := startView{Started: []string{}, Failed: []startFailure{}}
	for i, err := range errs {
		s.jobs.forget(names[i])
		if err != nil {
			v.Failed = append(v.Failed, startFailure{targets[i].Machine.Alias, redacted(err)})
		} else {
			v.Started = append(v.Started, names[i])
		}
	}
	return v, nil
}

type jobView struct {
	Ref   host.JobRef   `json:"ref"`
	Job   *core.JobInfo `json:"job,omitempty"`
	Error *core.Error   `json:"error,omitempty"` // why the machine could not be asked
}

// getJob returns what the host knows even when the machine cannot be reached.
func (s *server) getJob(r *http.Request) (any, error) {
	h, err := s.openHost()
	if err != nil {
		return nil, err
	}
	name := r.PathValue("name")
	if _, err := h.Store.Job(name); err != nil {
		return nil, err
	}
	e := s.jobs.entry(name)
	e.mu.Lock()
	defer e.mu.Unlock()
	if time.Since(e.at) >= jobMaxAge {
		ctx, cancel := context.WithTimeout(s.ctx, 30*time.Second)
		defer cancel()
		e.info, e.machine, e.err = h.Job(ctx, name)
		e.at = time.Now()
	}
	ref, err := h.Store.Job(name)
	if err != nil {
		return nil, err
	}
	return jobView{Ref: ref, Job: e.info, Error: redacted(e.err)}, nil
}

func (s *server) getEvents(r *http.Request) (any, error) {
	turn, err1 := strconv.Atoi(r.URL.Query().Get("turn"))
	offset, err2 := strconv.ParseInt(r.URL.Query().Get("offset"), 10, 64)
	if err1 != nil || err2 != nil || turn < 1 || offset < 0 {
		return nil, core.E("bad_request")
	}
	h, err := s.openHost()
	if err != nil {
		return nil, err
	}
	return h.Events(r.Context(), r.PathValue("name"), turn, offset)
}

func (s *server) postReply(r *http.Request) (any, error) {
	var in struct {
		Prompt string `json:"prompt"`
		Model  string `json:"model"`
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	if strings.TrimSpace(in.Prompt) == "" {
		return nil, core.E("empty_prompt")
	}
	h, err := s.openHost()
	if err != nil {
		return nil, err
	}
	name := r.PathValue("name")
	ctx, cancel := context.WithTimeout(s.ctx, time.Minute)
	defer cancel()
	info, err := h.Reply(ctx, name, in.Prompt, in.Model)
	s.jobs.forget(name)
	if err != nil {
		return nil, err
	}
	s.refresh(h, 0)
	return info, nil
}

func (s *server) postStop(r *http.Request) (any, error) {
	h, err := s.openHost()
	if err != nil {
		return nil, err
	}
	name := r.PathValue("name")
	ctx, cancel := context.WithTimeout(s.ctx, time.Minute)
	defer cancel()
	info, err := h.Stop(ctx, name)
	s.jobs.forget(name)
	if err != nil {
		return nil, err
	}
	s.refresh(h, 0)
	return info, nil
}
