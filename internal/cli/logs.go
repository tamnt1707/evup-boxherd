package cli

import (
	"flag"
	"time"

	"boxherd/internal/core"
	"boxherd/internal/host"
)

// followInterval is how often logs --follow asks for more.
const followInterval = time.Second

func cmdLogs(a *app, f *flag.FlagSet) func([]string) error {
	follow := f.Bool("follow", false, a.p.T("cli.flag.follow"))
	turn := f.Int("turn", 0, a.p.T("cli.flag.turn"))
	return func(args []string) error {
		return withHost(func(h *host.Host) error {
			name := args[0]
			info, _, err := h.Job(a.ctx, name)
			if err != nil {
				return err
			}
			if *turn < 0 || *turn > len(info.Turns) {
				return core.E("usage", "detail", "--turn 1.."+itoa(len(info.Turns)))
			}
			for _, t := range info.Turns {
				if *turn != 0 && t.N != *turn {
					continue
				}
				if err := a.printTurn(h, name, t, *follow); err != nil {
					return err
				}
			}
			return nil
		})
	}
}

// printTurn shows one turn's events. With --json they are printed as Claude
// wrote them, one per line.
func (a *app) printTurn(h *host.Host, job string, t core.Turn, follow bool) error {
	if !a.json {
		title := a.p.T("cli.logs.turn", "n", t.N, "state", clean(a.p.T("cli.state."+t.State)))
		if t.Model != "" {
			title += " · " + clean(t.Model)
		}
		a.printf("%s", a.style(a.OutTTY, bold, title))
		a.printf("%s %s", a.style(a.OutTTY, blue, ">"), clean(t.Prompt))
	}
	running := t.State == core.Running
	var offset int64
	for {
		events, err := h.Events(a.ctx, job, t.N, offset)
		if err != nil {
			return err
		}
		for _, line := range events.Lines {
			if a.json {
				// JSON may carry raw C1 control characters, which some terminals obey.
				a.printf("%s", clean(string(line)))
				continue
			}
			for _, text := range a.describeEvent(line) {
				a.printf("%s", text)
			}
		}
		more := events.Offset > offset
		offset = events.Offset
		switch {
		case more:
			continue
		case !follow || !running:
			return nil
		}
		// Check the state before the last read, so no event is missed.
		info, _, err := h.Job(a.ctx, job)
		if err != nil {
			return err
		}
		running = len(info.Turns) >= t.N && info.Turns[t.N-1].State == core.Running
		if running {
			select {
			case <-a.ctx.Done():
				return nil
			case <-time.After(followInterval):
			}
		}
	}
}

func (a *app) describeEvent(line []byte) []string {
	var out []string
	for _, item := range core.ReadEvent(line) {
		switch item.Kind {
		case core.LogResult:
			out = append(out, a.style(a.OutTTY, green, "✔")+" "+clean(item.Text))
		case core.LogResultError:
			text := clean(item.Text)
			if core.IsAuthFailure(item.Text) {
				text = a.p.T("cli.logs.signed_out")
			}
			out = append(out, a.style(a.OutTTY, red, "✘")+" "+text)
		case core.LogText:
			out = append(out, clean(item.Text))
		case core.LogTool:
			out = append(out, a.style(a.OutTTY, dim, "  → "+clean(item.Name)+" "+oneLine(item.Text, 100)))
		case core.LogToolError:
			out = append(out, a.style(a.OutTTY, red, "  ✘ "+oneLine(item.Text, 160)))
		}
	}
	return out
}
