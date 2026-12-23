package cli

import (
	"flag"
	"fmt"

	"boxherd/internal/core"
	"boxherd/internal/host"
	"boxherd/internal/pairing"
)

// cmdAccept makes this host findable and asks about each machine that wants to
// join. It needs a terminal: a person compares the code.
func cmdAccept(a *app, f *flag.FlagSet) func([]string) error {
	ttl := f.Duration("ttl", pairing.FindableFor, a.p.T("cli.flag.ttl"))
	return func([]string) error {
		if *ttl <= 0 || *ttl > pairing.FindableFor {
			return core.E("usage", "detail", a.p.T("cli.invite.bad_ttl"))
		}
		if !a.InTTY {
			return core.E("confirm_required")
		}
		return withHost(func(h *host.Host) error {
			l, err := h.Findable(a.ctx, host.FindOptions{TTL: *ttl})
			if err != nil {
				return err
			}
			defer func() {
				l.Close()
				<-l.Done() // a pairing both sides approved is finished first
			}()
			if err := a.emitLine(map[string]any{"name": host.Name(), "port": l.Port, "expires": l.Expires}, func() {
				a.printf("%s", a.p.T("cli.accept.ready", "name", clean(host.Name()), "time", a.age(*ttl)))
			}); err != nil {
				return err
			}
			return a.answerRequests(l)
		})
	}
}

// answerRequests asks about the requests one at a time, until one machine has
// joined or the time is up.
func (a *app) answerRequests(l *pairing.Listener) error {
	lines := a.lines()
	var asking *pairing.Request
	asked, reported := map[string]bool{}, map[string]bool{}
	told := false
	for {
		over := false
		select {
		case <-a.ctx.Done():
			return core.E("cancelled")
		case <-l.Done():
			over = true
		case <-l.Changed():
		case line, ok := <-lines:
			if !ok {
				return core.E("cancelled")
			}
			if asking == nil {
				continue
			}
			yes := yesAnswer(line)
			// The request may have ended while the question was open.
			if err := l.Decide(asking.ID, yes); err != nil {
				a.errorf("%s", a.message(core.AsError(err)))
			} else if yes {
				a.errorf("%s", a.p.T("cli.accept.approved"))
			} else {
				a.errorf("%s", a.p.T("cli.accept.rejected"))
				reported[asking.ID] = true
			}
			asking = nil
		}

		if !told && l.Exhausted() {
			told = true
			if err := a.emitLine(map[string]bool{"too_many_attempts": true}, func() {}); err != nil {
				return err
			}
			a.errorf("\n%s", a.style(a.ErrTTY, yellow, a.p.T("cli.accept.too_many")))
		}
		requests := l.Requests()
		for _, r := range requests {
			if reported[r.ID] || r.State == pairing.Waiting || r.State == pairing.Approved {
				continue
			}
			reported[r.ID] = true
			if asking != nil && asking.ID == r.ID {
				asking = nil
				a.errorf("")
			}
			switch r.State {
			case pairing.Paired:
				return a.emitLine(map[string]string{"alias": r.Alias}, func() {
					a.printf("%s", a.p.T("cli.invite.paired", "alias", r.Alias))
					a.next(a.p.T("cli.invite.next", "alias", r.Alias))
				})
			case pairing.Failed:
				a.warn(r.Error)
			default:
				a.errorf("%s", a.p.T("cli.accept.gone", "name", clean(r.Name)))
			}
		}
		if over || !l.Listening() && asking == nil && len(requests) == 0 {
			return core.E("accept_expired")
		}
		for _, r := range requests {
			if asking != nil || asked[r.ID] || r.State != pairing.Waiting {
				continue
			}
			asked[r.ID], asking = true, &r
			// What was typed before the question does not answer it.
			a.discard()
			for drained := false; !drained; {
				select {
				case <-lines:
				default:
					drained = true
				}
			}
			if err := a.emitLine(map[string]any{"request": r}, func() {}); err != nil {
				return err
			}
			a.errorf("\n%s\n%s", a.p.T("cli.accept.request", "name", clean(r.Name), "addr", r.Addr),
				a.style(a.ErrTTY, bold, a.p.T("cli.join.code", "code", spaced(r.Code))))
			_, _ = fmt.Fprintf(a.Err, "%s %s ", a.p.T("cli.accept.approve"), a.p.T("cli.yes_no"))
		}
	}
}
