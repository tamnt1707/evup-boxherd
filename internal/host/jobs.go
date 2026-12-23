package host

import (
	"context"
	"errors"
	"slices"
	"sort"
	"strings"
	"sync"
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

// PlanRun resolves a target and names the job of each destination: a tag runs
// one job per machine, named name-alias. Every name is checked first, so that a
// bad one starts nothing.
func (h *Host) PlanRun(target, name string) ([]Target, []string, error) {
	targets, err := h.Resolve(target)
	if err != nil {
		return nil, nil, err
	}
	names := make([]string, len(targets))
	for i, t := range targets {
		names[i] = name
		if strings.HasPrefix(target, "@") {
			names[i] += "-" + t.Machine.Alias
		}
		if !core.ValidName(names[i]) {
			return nil, nil, core.E("bad_name", "name", names[i])
		}
	}
	return targets, names, nil
}

// StateError turns a finished job's state into the failure it stands for, or
// nil. errText is what Claude reported.
func StateError(state, name, machine, errText string) error {
	switch state {
	case core.Failed:
		if core.IsAuthFailure(errText) {
			return core.E("login_required", "machine", machine)
		}
		return core.E("job_failed", "name", name)
	case core.Lost:
		return core.E("job_lost", "name", name)
	case core.Stopped:
		return core.E("job_stopped", "name", name)
	}
	return nil
}

// RefreshRunning updates the jobs last seen running. A machine that cannot be
// reached keeps its last known state.
func (h *Host) RefreshRunning(ctx context.Context, jobs []JobRef) error {
	errs := make([]error, len(jobs))
	var wg sync.WaitGroup
	for i := range jobs {
		if jobs[i].State != core.Running {
			continue
		}
		wg.Go(func() {
			info, _, err := h.Job(ctx, jobs[i].Name)
			switch {
			case err == nil:
				jobs[i].State = info.State
			case core.AsError(err).Code == "unknown_job": // the machine never got it, or it was deleted there
				lost, err := h.Store.MarkLost(jobs[i].Name)
				if lost {
					jobs[i].State = core.Lost
				}
				errs[i] = err
			}
		})
	}
	wg.Wait()
	return errors.Join(errs...)
}

// startJob asks a machine to start a turn. With a model the operation has a
// name of its own, so that a release unable to choose one refuses instead of
// running on another.
func startJob(ctx context.Context, m *Machine, req core.JobStart, info *core.JobInfo) (callInfo, error) {
	op := "job.start"
	if req.Model != "" {
		op = "job.start_model"
	}
	sent, err := call(ctx, m, op, map[string]any{"job": req}, info)
	if err != nil && req.Model != "" && core.AsError(err).Code == "unknown_op" {
		err = core.E("model_unsupported", "machine", m.Alias)
	}
	return sent, err
}

// signedOutError stands for Claude's words when they tell people to type a
// command that means nothing here.
const signedOutError = "not logged in"

// explain marks the turns that failed for want of a login, so that each screen
// says in its own words what to do.
func explain(info *core.JobInfo) {
	for i := range info.Turns {
		if t := &info.Turns[i]; t.State == core.Failed && core.IsAuthFailure(t.Error) {
			t.SignedOut = true
			if strings.Contains(t.Error, "/login") {
				t.Error = signedOutError
			}
		}
	}
}

// Run starts a new job on one destination. An empty model is the machine's own
// default.
func (h *Host) Run(ctx context.Context, t Target, name, prompt string, worktree bool, model string) (*core.JobInfo, error) {
	if !core.ValidName(name) {
		return nil, core.E("bad_name", "name", name)
	}
	if err := core.CheckModel(model); err != nil {
		return nil, err
	}
	req := core.JobStart{Name: name, Prompt: prompt, Worktree: worktree, Model: model}
	ref := JobRef{Name: name, MachineID: t.Machine.ID, Prompt: firstLine(prompt), State: core.Running}
	if t.Project != nil {
		req.Dir, req.Allow, ref.Project = t.Project.Path, t.Project.Allow, t.Project.Name
	}
	if err := h.Store.AddJob(ref); err != nil {
		return nil, err
	}
	var info core.JobInfo
	if sent, err := startJob(ctx, t.Machine, req, &info); err != nil {
		// A connection lost after sending may have started the job, so its name
		// stays reserved then.
		if !sent.sent || core.AsError(err).Code != "offline" {
			_ = h.Store.DeleteJob(name)
		}
		return nil, err
	}
	explain(&info)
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

// Reply adds a turn to a job. An empty model keeps the job's.
func (h *Host) Reply(ctx context.Context, name, prompt, model string) (*core.JobInfo, error) {
	if err := core.CheckModel(model); err != nil {
		return nil, err
	}
	m, err := h.jobMachine(name)
	if err != nil {
		return nil, err
	}
	if m.PendingRemoval {
		return nil, core.E("pending_removal", "name", m.Alias)
	}
	var info core.JobInfo
	req := core.JobStart{Name: name, Prompt: prompt, Reply: true, Model: model}
	if _, err := startJob(ctx, m, req, &info); err != nil {
		return nil, err
	}
	explain(&info)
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
	explain(&info)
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
