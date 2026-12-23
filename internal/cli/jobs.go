package cli

import (
	"flag"
	"sync"
	"time"

	"boxherd/internal/core"
	"boxherd/internal/host"
)

// jobOutcome is what run, reply, wait and stop report about one job.
type jobOutcome struct {
	Name    string   `json:"name"`
	Machine string   `json:"machine"`
	State   string   `json:"state,omitempty"`
	Turn    int      `json:"turn,omitempty"`
	Model   string   `json:"model,omitempty"`
	Result  string   `json:"result,omitempty"`
	Error   string   `json:"error,omitempty"`
	Denials []string `json:"denials,omitempty"`
	Failure *failure `json:"failure,omitempty"` // boxherd itself could not do it

	err error
}

func outcomeOf(info *core.JobInfo, machine string) jobOutcome {
	// What the machine says is cleaned once, here, before it reaches a screen.
	o := jobOutcome{Name: clean(info.Name), Machine: machine, State: clean(info.State)}
	if n := len(info.Turns); n > 0 {
		t := info.Turns[n-1]
		o.Turn, o.Model, o.Result, o.Error, o.Denials = t.N, clean(t.Model), t.Result, t.Error, t.Denials
	}
	return o
}

func (a *app) failed(name, machine string, err error) jobOutcome {
	return jobOutcome{Name: name, Machine: machine, Failure: a.failure(err), err: err}
}

// await waits for a job to leave the running state.
func (a *app) await(h *host.Host, name, machine string) jobOutcome {
	info, alias, err := h.Wait(a.ctx, name)
	if alias != "" {
		machine = alias
	}
	if err != nil {
		if a.ctx.Err() != nil {
			err = core.E("interrupted")
		}
		return a.failed(name, machine, err)
	}
	o := outcomeOf(info, machine)
	o.err = host.StateError(o.State, o.Name, o.Machine, o.Error)
	return o
}

// report prints finished jobs: the answer on stdout, everything else on stderr.
// Several jobs, as from a tag, are always a JSON array.
func (a *app) report(outcomes []jobOutcome, many bool) error {
	var first error
	for _, o := range outcomes {
		if first == nil {
			first = o.err
		}
	}
	var value any = outcomes
	if !many {
		value = outcomes[0]
	}
	err := a.emit(value, func() {
		for _, o := range outcomes {
			a.printOutcome(o, many)
		}
	})
	if err != nil {
		return err
	}
	if first != nil {
		return reported{first}
	}
	return nil
}

func (a *app) printOutcome(o jobOutcome, many bool) {
	if many {
		a.printf("%s", a.style(a.OutTTY, bold, "== "+o.Machine+" · "+o.Name+" =="))
	}
	if o.Result != "" {
		a.printf("%s", clean(o.Result))
	}
	if len(o.Denials) > 0 {
		a.printf("\n%s", a.style(a.OutTTY, yellow, a.p.T("cli.run.denials")))
		for _, d := range o.Denials {
			a.printf("  - %s", oneLine(d, 200))
		}
	}
	if o.err == nil {
		a.next(a.p.T("cli.run.next_reply", "job", o.Name))
		return
	}
	a.printError(o.err)
	// For a missing login the message above already says what to do.
	if o.Error != "" && core.AsError(o.err).Code != "login_required" {
		a.errorf("%s", clean(o.Error))
	}
	if code := core.AsError(o.err).Code; code == "offline" || code == "interrupted" {
		a.errorf("%s %s: %s", a.p.T("cli.run.continues"), a.p.T("cli.next"), a.p.T("cli.run.next_wait", "job", o.Name))
	}
}

// started is the answer of --detach.
func (a *app) started(outcomes []jobOutcome, many bool) error {
	var first error
	var value any = outcomes
	if !many {
		value = outcomes[0]
	}
	err := a.emit(value, func() {
		for _, o := range outcomes {
			if o.err != nil {
				first = o.err
				a.printError(o.err)
				continue
			}
			a.printf("%s", a.p.T("cli.run.started", "job", o.Name, "machine", o.Machine))
			a.next(a.p.T("cli.run.next_wait", "job", o.Name))
		}
	})
	for _, o := range outcomes {
		if first == nil {
			first = o.err
		}
	}
	if err != nil {
		return err
	}
	if first != nil {
		return reported{first}
	}
	return nil
}

// parallel runs work for every index at once and collects the results in order.
func parallel[T any](n int, work func(i int) T) []T {
	out := make([]T, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() { out[i] = work(i) })
	}
	wg.Wait()
	return out
}

func cmdRun(a *app, f *flag.FlagSet) func([]string) error {
	name := f.String("name", "", a.p.T("cli.flag.name"))
	detach := f.Bool("detach", false, a.p.T("cli.flag.detach"))
	worktree := f.Bool("worktree", false, a.p.T("cli.flag.worktree"))
	model := f.String("model", "", a.p.T("cli.flag.model"))
	return func(args []string) error {
		target, prompt := args[0], args[1]
		if err := core.CheckModel(*model); err != nil {
			return err
		}
		return withHost(func(h *host.Host) error {
			if *name == "" {
				*name = host.NewJobName()
			}
			targets, names, err := h.PlanRun(target, *name)
			if err != nil {
				return err
			}
			many := target[0] == '@'
			outcomes := parallel(len(targets), func(i int) jobOutcome {
				t := targets[i]
				info, err := h.Run(a.ctx, t, names[i], prompt, *worktree, *model)
				if err != nil {
					return a.failed(names[i], t.Machine.Alias, err)
				}
				return outcomeOf(info, t.Machine.Alias)
			})
			if !many && outcomes[0].err != nil {
				return outcomes[0].err
			}
			if *detach {
				return a.started(outcomes, many)
			}
			stop := a.progress(a.p.T("cli.run.running", "job", *name, "machine", target))
			outcomes = parallel(len(outcomes), func(i int) jobOutcome {
				if o := outcomes[i]; o.err != nil {
					return o
				}
				return a.await(h, outcomes[i].Name, outcomes[i].Machine)
			})
			stop()
			return a.report(outcomes, many)
		})
	}
}

// waitAndReport is the shared second half of reply and wait.
func (a *app) waitAndReport(h *host.Host, name string) error {
	ref, err := h.Store.Job(name)
	if err != nil {
		return err
	}
	stop := a.progress(a.p.T("cli.run.running", "job", name, "machine", ref.Machine))
	o := a.await(h, name, ref.Machine)
	stop()
	return a.report([]jobOutcome{o}, false)
}

func cmdReply(a *app, f *flag.FlagSet) func([]string) error {
	detach := f.Bool("detach", false, a.p.T("cli.flag.detach"))
	model := f.String("model", "", a.p.T("cli.flag.model"))
	return func(args []string) error {
		return withHost(func(h *host.Host) error {
			info, err := h.Reply(a.ctx, args[0], args[1], *model)
			if err != nil {
				return err
			}
			if *detach {
				ref, err := h.Store.Job(args[0])
				if err != nil {
					return err
				}
				return a.started([]jobOutcome{outcomeOf(info, ref.Machine)}, false)
			}
			return a.waitAndReport(h, args[0])
		})
	}
}

func cmdWait(a *app, _ *flag.FlagSet) func([]string) error {
	return func(args []string) error {
		return withHost(func(h *host.Host) error { return a.waitAndReport(h, args[0]) })
	}
}

func cmdStop(a *app, _ *flag.FlagSet) func([]string) error {
	return func(args []string) error {
		return withHost(func(h *host.Host) error {
			info, err := h.Stop(a.ctx, args[0])
			if err != nil {
				return err
			}
			ref, err := h.Store.Job(args[0])
			if err != nil {
				return err
			}
			o := outcomeOf(info, ref.Machine)
			return a.emit(o, func() {
				a.printf("%s", a.p.T("cli.stop.done", "job", o.Name, "state", clean(a.p.T("cli.state."+o.State))))
			})
		})
	}
}

func cmdJobs(a *app, _ *flag.FlagSet) func([]string) error {
	return func([]string) error {
		return withHost(func(h *host.Host) error {
			if err := h.FinishRemovals(a.ctx); err != nil {
				return err
			}
			jobs, err := h.Store.Jobs()
			if err != nil {
				return err
			}
			if err := h.RefreshRunning(a.ctx, jobs); err != nil {
				return err
			}
			return a.emit(jobs, func() {
				if len(jobs) == 0 {
					a.printf("%s", a.p.T("cli.jobs.empty"))
					return
				}
				colors := map[string]string{core.Running: blue, core.Done: green, core.Failed: red, core.Lost: red, core.Stopped: yellow}
				var rows [][]cell
				for _, j := range jobs {
					where := j.Machine
					if j.Project != "" {
						where += ":" + j.Project
					}
					rows = append(rows, []cell{
						{text: j.Name, color: bold}, {text: where},
						{text: a.p.T("cli.state." + j.State), color: colors[j.State]},
						{text: a.age(time.Since(j.Updated))}, {text: oneLine(j.Prompt, 60)},
					})
				}
				header := []string{}
				for _, k := range []string{"job", "machine", "state", "updated", "prompt"} {
					header = append(header, a.p.T("cli.jobs."+k))
				}
				a.table(header, rows)
			})
		})
	}
}
