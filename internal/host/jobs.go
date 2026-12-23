package host

import (
	"context"
	"slices"
	"sort"
	"strings"
	"time"

	"boxherd/internal/core"
)

// Target is one resolved destination of a job.
type Target struct {
	Machine *Machine
	Project *Project
}

// Resolve turns "mini", "mini:app" or "@linux" into destinations. It never
// guesses: an unknown name is an error that lists the valid ones.
func (h *Host) Resolve(target string) ([]Target, error) {
	alias, proj, hasProject := strings.Cut(target, ":")
	var machines []*Machine
	if tag, ok := strings.CutPrefix(alias, "@"); ok {
		all, err := h.Store.Machines()
		if err != nil {
			return nil, err
		}
		valid := map[string]bool{}
		for _, m := range all {
			tags := append([]string{m.OS}, m.Tags...)
			for _, t := range tags {
				valid[t] = true
			}
			if slices.Contains(tags, tag) && !m.PendingRemoval {
				machines = append(machines, m)
			}
		}
		if len(machines) == 0 {
			names := []string{}
			for t := range valid {
				names = append(names, t)
			}
			sort.Strings(names)
			return nil, core.E("unknown_tag", "name", tag, "valid", strings.Join(names, ", "))
		}
	} else {
		m, err := h.Store.Machine(alias)
		if err != nil {
			return nil, err
		}
		if m.PendingRemoval {
			return nil, core.E("pending_removal", "name", m.Alias)
		}
		machines = []*Machine{m}
	}
	var out []Target
	for _, m := range machines {
		t := Target{Machine: m}
		if hasProject {
			p, err := project(m, proj)
			if err != nil {
				return nil, err
			}
			t.Project = &p
		}
		out = append(out, t)
	}
	return out, nil
}

func firstLine(s string) string {
	s, _, _ = strings.Cut(strings.TrimSpace(s), "\n")
	// Redact first: a token cut in half would no longer be recognized.
	s = core.Redact(s)
	if r := []rune(s); len(r) > 120 {
		s = string(r[:120]) + "…"
	}
	return s
}

// NewJobName returns a readable unused name.
func NewJobName() string { return "job-" + time.Now().Format("0102") + "-" + core.RandomHex(2) }

// Run starts a new job on one destination.
func (h *Host) Run(ctx context.Context, t Target, name, prompt string, worktree bool) (*core.JobInfo, error) {
	if !core.ValidName(name) {
		return nil, core.E("bad_name", "name", name)
	}
	req := core.JobStart{Name: name, Prompt: prompt, Worktree: worktree}
	ref := JobRef{Name: name, MachineID: t.Machine.ID, Prompt: firstLine(prompt), State: core.Running}
	if t.Project != nil {
		req.Dir, req.Allow, ref.Project = t.Project.Path, t.Project.Allow, t.Project.Name
	}
	if err := h.Store.AddJob(ref); err != nil {
		return nil, err
	}
	var info core.JobInfo
	if sent, err := call(ctx, t.Machine, "job.start", map[string]any{"job": req}, &info); err != nil {
		// A connection lost after sending may have started the job, so its name
		// stays reserved then.
		if !sent.sent || core.AsError(err).Code != "offline" {
			_ = h.Store.DeleteJob(name)
		}
		return nil, err
	}
	if err := h.Store.SetJobState(name, info.State); err != nil {
		return nil, err
	}
	audit("run", t.Machine.Alias, name+": "+prompt)
	return &info, nil
}

// jobMachine returns the machine a job lives on.
func (h *Host) jobMachine(name string) (*Machine, error) {
	ref, err := h.Store.Job(name)
	if err != nil {
		return nil, err
	}
	return h.Store.Machine(ref.Machine)
}

// Reply adds a turn to a job.
func (h *Host) Reply(ctx context.Context, name, prompt string) (*core.JobInfo, error) {
	m, err := h.jobMachine(name)
	if err != nil {
		return nil, err
	}
	if m.PendingRemoval {
		return nil, core.E("pending_removal", "name", m.Alias)
	}
	var info core.JobInfo
	if err := Call(ctx, m, "job.start", map[string]any{"job": core.JobStart{Name: name, Prompt: prompt, Reply: true}}, &info); err != nil {
		return nil, err
	}
	_ = h.Store.SetJobState(name, info.State)
	audit("reply", m.Alias, name+": "+prompt)
	return &info, nil
}

func (h *Host) jobCall(ctx context.Context, name, op string) (*core.JobInfo, string, error) {
	m, err := h.jobMachine(name)
	if err != nil {
		return nil, "", err
	}
	var info core.JobInfo
	if err := Call(ctx, m, op, map[string]string{"name": name}, &info); err != nil {
		return nil, m.Alias, err
	}
	return &info, m.Alias, h.Store.SetJobState(name, info.State)
}

// Job fetches a job from its machine and returns that machine's alias.
func (h *Host) Job(ctx context.Context, name string) (*core.JobInfo, string, error) {
	return h.jobCall(ctx, name, "job.get")
}

// Stop stops a running job.
func (h *Host) Stop(ctx context.Context, name string) (*core.JobInfo, error) {
	info, alias, err := h.jobCall(ctx, name, "job.stop")
	if err == nil {
		audit("stop", alias, name)
	}
	return info, err
}

// Events reads a turn's log from offset.
func (h *Host) Events(ctx context.Context, name string, turn int, offset int64) (*core.Events, error) {
	m, err := h.jobMachine(name)
	if err != nil {
		return nil, err
	}
	var ev core.Events
	return &ev, Call(ctx, m, "job.events", map[string]any{"name": name, "turn": turn, "offset": offset}, &ev)
}

// Wait polls until the job is no longer running. Short network drops are
// tolerated; the job carries on either way.
func (h *Host) Wait(ctx context.Context, name string) (*core.JobInfo, string, error) {
	misses := 0
	for {
		info, alias, err := h.Job(ctx, name)
		switch {
		case err == nil && info.State != core.Running:
			return info, alias, nil
		case err == nil:
			misses = 0
		case core.AsError(err).Code != "offline":
			return nil, alias, err
		default:
			if misses++; misses >= 5 {
				return nil, alias, err
			}
		}
		select {
		case <-ctx.Done():
			return nil, alias, ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
}
