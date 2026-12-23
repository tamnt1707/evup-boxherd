package cli

import (
	"encoding/json"
	"flag"
	"fmt"
	"strings"
	"time"

	"boxherd/internal/core"
	"boxherd/internal/host"
)

func cmdList(a *app, f *flag.FlagSet) func([]string) error {
	watch := f.Bool("watch", false, a.p.T("cli.flag.watch"))
	interval := f.Duration("interval", 3*time.Second, a.p.T("cli.flag.interval"))
	return func([]string) error {
		return withHost(func(h *host.Host) error {
			if !*watch {
				machines, err := h.List(a.ctx)
				if err != nil {
					return err
				}
				return a.emit(machines, func() { a.machineTable(machines) })
			}
			return a.watch(h, max(*interval, time.Second))
		})
	}
}

// watch refreshes the list until interrupted. With --json each refresh is one line.
func (a *app) watch(h *host.Host, interval time.Duration) error {
	for {
		machines, err := h.List(a.ctx)
		switch {
		case a.ctx.Err() != nil:
			return nil
		case err != nil:
			return err
		case a.json:
			if err := json.NewEncoder(a.Out).Encode(machines); err != nil {
				return err
			}
		default:
			if a.OutTTY {
				_, _ = a.Out.Write([]byte("\x1b[H\x1b[2J"))
			}
			a.machineTable(machines)
			a.note(a.p.T("cli.ls.watching", "interval", a.age(interval)))
		}
		select {
		case <-a.ctx.Done():
			return nil
		case <-time.After(interval):
		}
	}
}

func (a *app) machineTable(machines []*host.Machine) {
	if len(machines) == 0 {
		a.printf("%s", a.p.T("cli.ls.empty"))
		return
	}
	header := []string{}
	for _, k := range []string{"machine", "status", "latency", "cpu", "ram", "awake", "job", "about"} {
		header = append(header, a.p.T("cli.ls."+k))
	}
	now := time.Now()
	rows := make([][]cell, 0, len(machines))
	for _, m := range machines {
		rows = append(rows, a.machineRow(m, now))
	}
	a.table(header, rows)
}

func (a *app) machineRow(m *host.Machine, now time.Time) []cell {
	const none = "-"
	latency, cpu, ram, awake, job := none, none, none, none, none
	status := cell{text: "● " + a.p.T("cli.status."+m.Status)}
	switch m.Status {
	case "ready":
		status.color = green
	case "working":
		status.color = blue
	case "attention":
		status.color = yellow
		if m.Problem != "" {
			status.text += ": " + a.p.T("cli.problem."+m.Problem)
		}
	default:
		status.color = dim
		seen := a.p.T("cli.ls.never")
		if !m.LastSeen.IsZero() {
			seen = a.p.T("cli.ls.last_seen", "time", a.age(now.Sub(m.LastSeen)))
		}
		status.text += " (" + seen + ")"
	}
	if m.PendingRemoval {
		status.text += " · " + a.p.T("cli.ls.pending")
	}
	// An unreachable machine's last report says nothing about it now.
	if r := m.Report; r != nil && m.Status != "offline" {
		if m.LatencyMS > 0 {
			latency = fmt.Sprintf("%d ms", m.LatencyMS)
		}
		if x := r.Metrics; x != nil {
			cpu = fmt.Sprintf("%.0f%%", x.CPUPercent)
			ram = memory(x)
		}
		awake = a.p.T("cli.awake." + r.Awake)
		if len(r.Running) > 0 {
			first := r.Running[0]
			job = fmt.Sprintf("%s (%s)", first.Name, a.age(now.Sub(first.Started)))
			if more := len(r.Running) - 1; more > 0 {
				job += fmt.Sprintf(" +%d", more)
			}
		}
	}
	about := oneLine(m.Description, 40)
	for _, t := range m.Tags {
		about = strings.TrimSpace(about + " @" + t)
	}
	return []cell{{text: m.Alias, color: bold}, status, {text: latency}, {text: cpu}, {text: ram}, {text: awake}, {text: job}, {text: about}}
}

func memory(x *core.Metrics) string {
	if x.MemTotalBytes == 0 {
		return "-"
	}
	const gb = 1 << 30
	return fmt.Sprintf("%.1f/%.0f GB", float64(x.MemUsedBytes)/gb, float64(x.MemTotalBytes)/gb)
}
