package mcp

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"boxherd/internal/core"
	"boxherd/internal/host"
)

// Limits on what one answer carries, so that it fits an assistant's context.
const (
	maxResult  = 40_000 // bytes of an answer
	maxError   = 4_000
	maxLog     = 40_000
	maxDenials = 50
	maxJobs    = 50
)

// wait_job returns before the client gives up on the request, usually after a
// minute.
const (
	defaultWait = 45 * time.Second
	maxWait     = 50 * time.Second
	// logTime bounds reading a long log.
	logTime = 35 * time.Second
)

// head keeps the start of s, saying so when the rest was cut.
func head(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n] + fmt.Sprintf("\n[cut: %d more bytes]", len(s)-n)
}

// tail keeps the end of s, saying so when the start was cut.
func tail(s string, n int) string {
	if len(s) <= n {
		return s
	}
	from := len(s) - n
	for from < len(s) && !utf8.RuneStart(s[from]) {
		from++
	}
	return fmt.Sprintf("[cut: %d earlier bytes]\n", from) + s[from:]
}

type none struct{}

type load struct {
	CPUPercent    float64 `json:"cpu_percent"`
	CPUs          int     `json:"cpus"`
	Load1         float64 `json:"load1"`
	MemTotalBytes uint64  `json:"mem_total_bytes"`
	MemUsedBytes  uint64  `json:"mem_used_bytes"`
	DiskFreeBytes uint64  `json:"disk_free_bytes"`
}

// machine is what an assistant needs to choose one. Addresses, keys and paths
// of programs stay out.
type machine struct {
	Alias          string         `json:"alias"`
	Status         string         `json:"status"`
	Problem        string         `json:"problem,omitempty"`
	OS             string         `json:"os"`
	Arch           string         `json:"arch"`
	Description    string         `json:"description,omitempty"`
	Tags           []string       `json:"tags"`
	Projects       []host.Project `json:"projects"`
	Load           *load          `json:"load,omitempty"`
	Running        []string       `json:"running_jobs,omitempty"`
	LastSeen       time.Time      `json:"last_seen,omitzero"`
	PendingRemoval bool           `json:"pending_removal,omitempty"`
}

func (t *tools) listMachines(ctx context.Context, h *host.Host, _ none) (any, error) {
	all, err := h.List(ctx)
	if err != nil {
		return nil, err
	}
	out := []machine{}
	for _, m := range all {
		v := machine{Alias: m.Alias, Status: m.Status, Problem: m.Problem, OS: m.OS, Arch: m.Arch,
			Description: m.Description, Tags: m.Tags, Projects: m.Projects, LastSeen: m.LastSeen, PendingRemoval: m.PendingRemoval}
		// An unreachable machine's last report says nothing about it now.
		if r := m.Report; r != nil && m.Status != "offline" {
			if x := r.Metrics; x != nil {
				v.Load = &load{x.CPUPercent, x.CPUs, x.Load1, x.MemTotalBytes, x.MemUsedBytes, x.DiskFreeBytes}
			}
			for _, j := range r.Running {
				v.Running = append(v.Running, j.Name)
			}
		}
		out = append(out, v)
	}
	return map[string]any{"machines": out}, nil
}

// job is what is told about one job.
type job struct {
	Name    string   `json:"name"`
	Machine string   `json:"machine"`
	State   string   `json:"state,omitempty"`
	Turn    int      `json:"turn,omitempty"`
	Model   string   `json:"model,omitempty"`
	Result  string   `json:"result,omitempty"`
	Error   string   `json:"error,omitempty"`
	Denials []string `json:"denials,omitempty"`
	Failure *failure `json:"failure,omitempty"`
	Note    string   `json:"note,omitempty"`
}

func jobOf(info *core.JobInfo, alias string) job {
	o := job{Name: info.Name, Machine: alias, State: info.State}
	if n := len(info.Turns); n > 0 {
		turn := info.Turns[n-1]
		o.Turn, o.Model, o.Result, o.Error = turn.N, turn.Model, head(turn.Result, maxResult), head(turn.Error, maxError)
		for i, d := range turn.Denials {
			if i == maxDenials {
				o.Denials = append(o.Denials, fmt.Sprintf("[cut: %d more]", len(turn.Denials)-i))
				break
			}
			o.Denials = append(o.Denials, head(d, 300))
		}
	}
	return o
}

type runInput struct {
	Target   string `json:"target" jsonschema:"a machine alias such as mini, a project on it such as mini:app, or a tag such as @linux"`
	Prompt   string `json:"prompt" jsonschema:"what Claude Code should do there"`
	Name     string `json:"name,omitempty" jsonschema:"job name: lowercase letters, digits and hyphens; generated when empty"`
	Worktree bool   `json:"worktree,omitempty" jsonschema:"work in a new git worktree of the project"`
	Model    string `json:"model,omitempty" jsonschema:"opus, sonnet, haiku or fable; the machine's own default when empty"`
}

func (t *tools) runJob(ctx context.Context, h *host.Host, in runInput) (any, error) {
	if strings.TrimSpace(in.Prompt) == "" {
		return nil, core.E("empty_prompt")
	}
	if in.Name == "" {
		in.Name = host.NewJobName()
	}
	if err := core.CheckModel(in.Model); err != nil {
		return nil, err
	}
	targets, names, err := h.PlanRun(in.Target, in.Name)
	if err != nil {
		return nil, err
	}
	jobs := make([]job, len(targets))
	errs := make([]error, len(targets))
	var wg sync.WaitGroup
	for i, target := range targets {
		wg.Go(func() {
			// A cancelled request must not leave a job half started.
			info, err := h.Run(context.WithoutCancel(ctx), target, names[i], in.Prompt, in.Worktree, in.Model)
			if err != nil {
				jobs[i], errs[i] = job{Name: names[i], Machine: target.Machine.Alias, Failure: t.failure(err)}, err
				return
			}
			jobs[i] = jobOf(info, target.Machine.Alias)
		})
	}
	wg.Wait()
	if len(targets) == 1 && errs[0] != nil {
		return nil, errs[0]
	}
	return map[string]any{"jobs": jobs}, nil
}

type waitInput struct {
	Name    string `json:"name" jsonschema:"job name"`
	Timeout int    `json:"timeout_seconds,omitempty" jsonschema:"how long to wait, 45 by default and at most 50"`
}

func (t *tools) waitJob(ctx context.Context, h *host.Host, in waitInput) (any, error) {
	ref, err := h.Store.Job(in.Name)
	if err != nil {
		return nil, err
	}
	timeout := defaultWait
	if in.Timeout > 0 {
		timeout = min(time.Duration(min(in.Timeout, 3600))*time.Second, maxWait)
	}
	wctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	// The wait has its own registry: a machine that stops answering in the
	// middle of a handshake must not hold this answer back.
	waiting, err := host.Open()
	if err != nil {
		return nil, err
	}
	type answer struct {
		info  *core.JobInfo
		alias string
		err   error
	}
	done := make(chan answer, 1)
	go func() {
		defer func() { _ = waiting.Store.Close() }()
		info, alias, err := waiting.Wait(wctx, in.Name)
		done <- answer{info, alias, err}
	}()
	var a answer
	select {
	case a = <-done:
	case <-wctx.Done():
		a.err = wctx.Err()
	}
	switch {
	case ctx.Err() != nil:
		return nil, ctx.Err()
	case a.err != nil && wctx.Err() != nil:
		return job{Name: in.Name, Machine: ref.Machine, State: core.Running,
			Note: "No final answer yet. Call wait_job again; list_machines shows whether the machine is reachable."}, nil
	case a.err != nil:
		return nil, a.err
	}
	o := jobOf(a.info, a.alias)
	if err := host.StateError(o.State, o.Name, o.Machine, o.Error); err != nil {
		o.Failure = t.failure(err)
	}
	return o, nil
}

type replyInput struct {
	Name   string `json:"name" jsonschema:"job name"`
	Prompt string `json:"prompt" jsonschema:"the next instruction"`
	Model  string `json:"model,omitempty" jsonschema:"opus, sonnet, haiku or fable; keeps the job's model when empty"`
}

func (t *tools) replyJob(ctx context.Context, h *host.Host, in replyInput) (any, error) {
	if strings.TrimSpace(in.Prompt) == "" {
		return nil, core.E("empty_prompt")
	}
	ref, err := h.Store.Job(in.Name)
	if err != nil {
		return nil, err
	}
	info, err := h.Reply(context.WithoutCancel(ctx), in.Name, in.Prompt, in.Model)
	if err != nil {
		return nil, err
	}
	return jobOf(info, ref.Machine), nil
}

type nameInput struct {
	Name string `json:"name" jsonschema:"job name"`
}

func (t *tools) stopJob(ctx context.Context, h *host.Host, in nameInput) (any, error) {
	ref, err := h.Store.Job(in.Name)
	if err != nil {
		return nil, err
	}
	info, err := h.Stop(ctx, in.Name)
	if err != nil {
		return nil, err
	}
	return jobOf(info, ref.Machine), nil
}

func (t *tools) listJobs(ctx context.Context, h *host.Host, _ none) (any, error) {
	if err := h.FinishRemovals(ctx); err != nil {
		return nil, err
	}
	jobs, err := h.Store.Jobs()
	if err != nil {
		return nil, err
	}
	var note string
	if len(jobs) > maxJobs {
		note = fmt.Sprintf("Only the newest %d of %d jobs are listed.", maxJobs, len(jobs))
		jobs = jobs[:maxJobs]
	}
	if err := h.RefreshRunning(ctx, jobs); err != nil {
		return nil, err
	}
	out := map[string]any{"jobs": jobs}
	if note != "" {
		out["note"] = note
	}
	return out, nil
}

type logInput struct {
	Name string `json:"name" jsonschema:"job name"`
	Turn int    `json:"turn,omitempty" jsonschema:"show only this turn, counted from 1; all turns when empty"`
}

func (t *tools) jobLog(ctx context.Context, h *host.Host, in logInput) (any, error) {
	ctx, cancel := context.WithTimeout(ctx, logTime)
	defer cancel()
	info, alias, err := h.Job(ctx, in.Name)
	if err != nil {
		return nil, err
	}
	turns := info.Turns
	if in.Turn != 0 {
		if in.Turn < 1 || in.Turn > len(turns) {
			return nil, core.E("usage", "detail", fmt.Sprintf("turn 1..%d", len(turns)))
		}
		turns = turns[in.Turn-1 : in.Turn]
	}
	// Newest first, until the limit is filled: the end matters most.
	var log string
	for i := len(turns) - 1; i >= 0; i-- {
		if len(log) >= maxLog {
			log = fmt.Sprintf("[cut: %d earlier turns]\n", i+1) + log
			break
		}
		text, err := readTurn(ctx, h, in.Name, turns[i])
		if err != nil {
			return nil, err
		}
		log = text + log
	}
	return map[string]any{"name": in.Name, "machine": alias, "state": info.State, "log": tail(log, maxLog)}, nil
}

// readTurn renders one turn, keeping no more than its last maxLog bytes.
func readTurn(ctx context.Context, h *host.Host, name string, turn core.Turn) (string, error) {
	text := fmt.Sprintf("== Turn %d (%s)\n> %s\n", turn.N, turn.State, head(turn.Prompt, 2_000))
	var events []byte
	var cut bool
	var offset int64
	for {
		ev, err := h.Events(ctx, name, turn.N, offset)
		if err != nil {
			if ctx.Err() == nil {
				return "", err
			}
			return text + lastBytes(events) + "[cut: the log was too long to read to its end]\n", nil
		}
		for _, line := range ev.Lines {
			for _, item := range core.ReadEvent(line) {
				events = append(append(events, describe(item)...), '\n')
			}
			if len(events) > 2*maxLog {
				events, cut = events[:copy(events, events[len(events)-maxLog:])], true
			}
		}
		if ev.Offset <= offset {
			break
		}
		offset = ev.Offset
	}
	if cut || len(events) > maxLog {
		text += "[cut: earlier events]\n"
	}
	return text + lastBytes(events), nil
}

// lastBytes is at most the last maxLog bytes of b, without a broken character.
func lastBytes(b []byte) string {
	return strings.ToValidUTF8(string(b[max(len(b)-maxLog, 0):]), "")
}

func describe(item core.LogItem) string {
	switch item.Kind {
	case core.LogResult:
		return "✔ " + tail(item.Text, maxResult/2)
	case core.LogResultError:
		if core.IsAuthFailure(item.Text) {
			return "✘ Claude Code was not signed in."
		}
		return "✘ " + tail(item.Text, maxError)
	case core.LogTool:
		return "  → " + item.Name + " " + head(oneLine(item.Text), 200)
	case core.LogToolError:
		return "  ✘ " + head(oneLine(item.Text), 300)
	}
	return item.Text
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }
