package cli

import (
	"encoding/json"
	"flag"
	"strings"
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
		a.printf("%s", a.style(a.OutTTY, bold, a.p.T("cli.logs.turn", "n", t.N, "state", clean(a.p.T("cli.state."+t.State)))))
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

// event is the part of a stream-json line worth showing to a person.
type event struct {
	Type    string `json:"type"`
	Message struct {
		Content json.RawMessage `json:"content"`
	} `json:"message"`
	Result  string `json:"result"`
	IsError bool   `json:"is_error"`
}

type block struct {
	Type    string          `json:"type"`
	Text    string          `json:"text"`
	Name    string          `json:"name"`
	Input   map[string]any  `json:"input"`
	Content json.RawMessage `json:"content"`
	IsError bool            `json:"is_error"`
}

func (a *app) describeEvent(line []byte) []string {
	var e event
	if json.Unmarshal(line, &e) != nil {
		return nil
	}
	if e.Type == "result" {
		mark, color := "✔", green
		if e.IsError {
			mark, color = "✘", red
		}
		return []string{a.style(a.OutTTY, color, mark) + " " + clean(e.Result)}
	}
	if e.Type != "assistant" && e.Type != "user" {
		return nil
	}
	var blocks []block
	if json.Unmarshal(e.Message.Content, &blocks) != nil {
		return nil // the prompt itself, already shown
	}
	var out []string
	for _, b := range blocks {
		switch {
		case b.Type == "text" && e.Type == "assistant":
			out = append(out, clean(b.Text))
		case b.Type == "tool_use":
			out = append(out, a.style(a.OutTTY, dim, "  → "+b.Name+" "+oneLine(toolSubject(b.Input), 100)))
		case b.Type == "tool_result" && b.IsError:
			out = append(out, a.style(a.OutTTY, red, "  ✘ "+oneLine(strings.Trim(string(b.Content), `"`), 160)))
		}
	}
	return out
}

func toolSubject(input map[string]any) string {
	for _, k := range []string{"command", "file_path", "path", "url", "pattern", "description"} {
		if v, ok := input[k].(string); ok {
			return v
		}
	}
	return ""
}
