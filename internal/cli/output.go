package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/term"

	"boxherd/internal/core"
)

const (
	red    = "31"
	green  = "32"
	yellow = "33"
	blue   = "34"
	dim    = "2"
	bold   = "1"
)

// style colors text for a terminal, unless NO_COLOR is set.
func (a *app) style(tty bool, code, s string) string {
	if !tty || s == "" || os.Getenv("NO_COLOR") != "" {
		return s
	}
	return "\x1b[" + code + "m" + s + "\x1b[0m"
}

// Writes to the terminal have nowhere to report their own failure.
func (a *app) printf(format string, args ...any) { _, _ = fmt.Fprintf(a.Out, format+"\n", args...) }
func (a *app) errorf(format string, args ...any) { _, _ = fmt.Fprintf(a.Err, format+"\n", args...) }

// note is guidance for a person. Scripts and agents reading a pipe do not see it.
func (a *app) note(text string) {
	if a.ErrTTY && !a.json {
		a.errorf("%s", a.style(true, dim, text))
	}
}

func (a *app) next(text string) { a.note(a.p.T("cli.next") + ": " + text) }

func (a *app) warn(e *core.Error) {
	a.errorf("%s: %s", a.style(a.ErrTTY, yellow, a.p.T("cli.warning")), a.message(e))
}

// emit prints v as JSON when asked to, and otherwise calls human.
func (a *app) emit(v any, human func()) error {
	if !a.json {
		human()
		return nil
	}
	enc := json.NewEncoder(a.Out)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

// emitLine is emit for a command that answers more than once: with --json each
// answer is one line (JSON Lines).
func (a *app) emitLine(v any, human func()) error {
	if !a.json {
		human()
		return nil
	}
	return json.NewEncoder(a.Out).Encode(v)
}

// cell is one table value; color never affects alignment.
type cell struct {
	text  string
	color string
}

// table prints aligned columns. Widths are counted in runes, which is right for
// the precomposed Vietnamese letters in the translation files.
func (a *app) table(header []string, rows [][]cell) {
	// Much of a table comes from other machines: no cell may move the cursor or
	// start a line.
	for _, row := range rows {
		for i := range row {
			row[i].text = strings.NewReplacer("\n", " ", "\t", " ").Replace(clean(row[i].text))
		}
	}
	widths := make([]int, len(header))
	all := make([][]cell, 0, len(rows)+1)
	head := make([]cell, len(header))
	for i, h := range header {
		head[i] = cell{h, bold}
	}
	all = append(all, head)
	all = append(all, rows...)
	for _, row := range all {
		for i, c := range row {
			widths[i] = max(widths[i], utf8.RuneCountInString(c.text))
		}
	}
	for _, row := range all {
		var line strings.Builder
		for i, c := range row {
			line.WriteString(a.style(a.OutTTY && c.color != "", c.color, c.text))
			if i < len(row)-1 {
				line.WriteString(strings.Repeat(" ", widths[i]-utf8.RuneCountInString(c.text)+2))
			}
		}
		a.printf("%s", strings.TrimRight(line.String(), " "))
	}
}

// clean removes terminal control sequences from text that came from elsewhere.
func clean(s string) string {
	return strings.Map(func(r rune) rune {
		if r != '\n' && r != '\t' && unicode.IsControl(r) {
			return -1
		}
		return r
	}, s)
}

// oneLine shortens text to a single line of at most n runes.
func oneLine(s string, n int) string {
	s = strings.Join(strings.Fields(clean(s)), " ")
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}

// age renders a duration with its largest useful units.
func (a *app) age(d time.Duration) string {
	switch d = max(d, 0); {
	case d < time.Minute:
		return a.p.T("cli.duration.seconds", "s", int(d.Seconds()))
	case d < time.Hour:
		return a.p.T("cli.duration.minutes", "m", int(d.Minutes()))
	case d < 48*time.Hour:
		return a.p.T("cli.duration.hours", "h", int(d.Hours()), "m", int(d.Minutes())%60)
	}
	return a.p.T("cli.duration.days", "d", int(d.Hours())/24)
}

// progress shows that work is going on, with the time it has taken. On a pipe
// it prints nothing. The returned function removes the line.
func (a *app) progress(text string) (stop func()) {
	if !a.ErrTTY || a.json {
		return func() {}
	}
	ctx, cancel := context.WithCancel(a.ctx)
	done := make(chan struct{})
	start := time.Now()
	go func() {
		defer close(done)
		tick := time.NewTicker(200 * time.Millisecond)
		defer tick.Stop()
		for i := 0; ; i++ {
			_, _ = fmt.Fprintf(a.Err, "\r\x1b[K%c %s %s", []rune("⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏")[i%10], text, a.age(time.Since(start)))
			select {
			case <-ctx.Done():
				_, _ = io.WriteString(a.Err, "\r\x1b[K")
				return
			case <-tick.C:
			}
		}
	}()
	return func() {
		cancel()
		<-done
	}
}

// readLine reads one line, giving up when ctx ends.
func (a *app) readLine(ctx context.Context) (string, error) {
	type answer struct {
		line string
		err  error
	}
	if a.reader == nil {
		a.reader = bufio.NewReader(a.In) // kept, so that nothing typed ahead is lost
	}
	reader := a.reader
	ch := make(chan answer, 1)
	go func() {
		line, err := reader.ReadString('\n')
		if line != "" {
			err = nil
		}
		ch <- answer{strings.TrimSpace(line), err}
	}()
	select {
	case r := <-ch:
		return r.line, r.err
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

// lines reads every line as it comes, for a command that must tell what was
// typed before a question from the answer to it. Use it alone, not with
// readLine, and never while another program reads the terminal.
func (a *app) lines() <-chan string {
	ch := make(chan string, 16)
	go func() {
		defer close(ch)
		scanner := bufio.NewScanner(a.In)
		for scanner.Scan() {
			select {
			case ch <- strings.TrimSpace(scanner.Text()):
			case <-a.ctx.Done():
				return
			}
		}
	}()
	return ch
}

// discard drops what was typed before now, so that it cannot answer a question
// that has not been asked yet. Use it just before showing what is asked about.
func (a *app) discard() {
	if a.reader != nil {
		_, _ = a.reader.Discard(a.reader.Buffered())
	}
	if a.Discard != nil {
		a.Discard()
	}
}

func yesAnswer(line string) bool {
	switch strings.ToLower(line) {
	case "y", "yes", "c", "có":
		return true
	}
	return false
}

// confirm asks before a change. Without a terminal, --yes is required.
func (a *app) confirm(question string, yes bool) error {
	if yes {
		return nil
	}
	if !a.InTTY || a.json {
		return core.E("confirm_required")
	}
	return a.ask(a.ctx, question)
}

// ask puts a yes-or-no question to the person at the terminal.
func (a *app) ask(ctx context.Context, question string) error {
	_, _ = fmt.Fprintf(a.Err, "%s %s ", question, a.p.T("cli.yes_no"))
	line, err := a.readLine(ctx)
	if err != nil || !yesAnswer(line) {
		return core.E("cancelled")
	}
	return nil
}

func readSecret(ctx context.Context) (string, error) {
	fd := int(os.Stdin.Fd())
	state, err := term.GetState(fd)
	if err != nil {
		return "", err
	}
	// Echo must come back even when the wait is interrupted.
	stop := context.AfterFunc(ctx, func() {
		_ = term.Restore(fd, state)
		_, _ = fmt.Fprintln(os.Stderr)
		os.Exit(core.ExitError)
	})
	defer stop()
	b, err := term.ReadPassword(fd)
	_, _ = fmt.Fprintln(os.Stderr)
	return string(b), err
}

func interactive(ctx context.Context, name string, args ...string) error {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	return cmd.Run()
}
