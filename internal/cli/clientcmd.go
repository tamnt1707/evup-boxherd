package cli

import (
	"context"
	"flag"
	"fmt"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"boxherd/internal/client"
	"boxherd/internal/core"
	"boxherd/internal/pairing"
)

func cmdJoin(a *app, f *flag.FlagSet) func([]string) error {
	alias := f.String("alias", "", a.p.T("cli.flag.alias"))
	yes := f.Bool("yes", false, a.p.T("cli.flag.yes"))
	list := f.Bool("list", false, a.p.T("cli.flag.list"))
	return func(args []string) error {
		switch {
		case *list:
			if len(args) > 0 {
				return core.E("usage", "detail", a.p.T("cli.wrong_args", "name", "join"))
			}
			return a.listHosts()
		case len(args) == 0:
			return a.joinFound("", *alias)
		}
		if address, ok := hostAddress(args[0]); ok {
			return a.joinFound(address, *alias)
		}
		return a.joinInvite(args[0], *alias, *yes)
	}
}

func (a *app) joinInvite(code, alias string, yes bool) error {
	// Refuse what cannot work before asking anything.
	invite, err := core.ParseInvite(code)
	if err != nil {
		return err
	}
	if time.Now().Unix() > invite.Expires {
		return core.E("invite_expired")
	}
	if client.OwnInvite(invite) {
		return core.E("own_invite")
	}
	key := "cli.join.key"
	if !client.HasTailscale() {
		key = "cli.join.key_lan"
	}
	if err := a.announceJoin(a.p.T(key, "addr", strings.Join(invite.Addrs, ", "), "path", core.AuthorizedKeysPath())); err != nil {
		return err
	}
	if core.LoadConfig().IsHost() {
		a.warnDual()
	}
	if err := a.confirm(a.p.T("cli.join.confirm"), yes); err != nil {
		return err
	}
	return a.join(client.JoinOptions{Invite: code, Alias: alias})
}

var inviteRE = regexp.MustCompile(`^bh[0-9]\.`)

var hostNameRE = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?(\.[A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?)+\.?$`)

// hostAddress tells a host's address from an invite, and adds the discovery
// port when none is given.
func hostAddress(s string) (string, bool) {
	port := pairing.Local().Port
	if _, err := netip.ParseAddr(s); err == nil {
		return pairing.Address(s, port), true
	}
	if ap, err := netip.ParseAddrPort(s); err == nil {
		return ap.String(), true
	}
	if !inviteRE.MatchString(s) && hostNameRE.MatchString(s) {
		return pairing.Address(s, port), true
	}
	return "", false
}

func (a *app) scan() []pairing.Found {
	stop := a.progress(a.p.T("cli.join.scanning"))
	defer stop()
	return client.Scan(a.ctx)
}

func (a *app) listHosts() error {
	found := a.scan()
	return a.emit(map[string]any{"hosts": found}, func() {
		if len(found) == 0 {
			a.printf("%s", a.p.T("cli.join.none"))
			return
		}
		rows := make([][]cell, len(found))
		for i, f := range found {
			rows[i] = []cell{{text: itoa(i + 1)}, {text: f.Name}, {text: f.Addr}, {text: a.via(f)}}
		}
		a.table([]string{"#", a.p.T("cli.join.col_name"), a.p.T("cli.join.col_addr"), a.p.T("cli.join.col_via")}, rows)
	})
}

func (a *app) via(f pairing.Found) string {
	if f.Tailscale {
		return "Tailscale"
	}
	return a.p.T("cli.join.via_lan")
}

// choose lists the hosts found and asks which to join.
func (a *app) choose() (string, error) {
	found := a.scan()
	if len(found) == 0 {
		a.errorf("%s", a.p.T("cli.join.none"))
	}
	for i, f := range found {
		a.errorf("  %d. %s  %s  (%s)", i+1, clean(f.Name), f.Addr, a.via(f))
	}
	_, _ = fmt.Fprintf(a.Err, "%s ", a.p.T("cli.join.choose"))
	line, err := a.readLine(a.ctx)
	if err != nil || line == "" {
		return "", core.E("cancelled")
	}
	if n, err := strconv.Atoi(line); err == nil {
		if n < 1 || n > len(found) {
			return "", core.E("usage", "detail", a.p.T("cli.join.bad_choice", "choice", line))
		}
		return pairing.Address(found[n-1].Addr, found[n-1].Port), nil
	}
	if address, ok := hostAddress(line); ok {
		return address, nil
	}
	return "", core.E("usage", "detail", a.p.T("cli.join.bad_choice", "choice", line))
}

// joinFound joins a host on the network. Two people compare a code, so there is
// no way to do it without a terminal, and --yes does not skip the question.
func (a *app) joinFound(address, alias string) error {
	if !a.InTTY {
		return core.E("confirm_required")
	}
	if address == "" {
		var err error
		if address, err = a.choose(); err != nil {
			return err
		}
	}
	host, _, _ := net.SplitHostPort(address)
	key := a.p.T("cli.join.key", "addr", host, "path", core.AuthorizedKeysPath())
	if ip, err := netip.ParseAddr(host); err != nil || !pairing.IsTailscale(ip) {
		key = a.p.T("cli.join.key_lan", "addr", host, "path", core.AuthorizedKeysPath())
	}
	if err := a.announceJoin(key); err != nil {
		return err
	}
	if core.LoadConfig().IsHost() {
		a.warnDual()
	}
	return a.join(client.JoinOptions{
		Address: address,
		Alias:   alias,
		Confirm: func(ctx context.Context, c client.Compare) error {
			a.errorf("\n%s", a.style(a.ErrTTY, bold, a.p.T("cli.join.code", "code", spaced(c.Code))))
			return a.ask(ctx, a.p.T("cli.join.match", "host", clean(c.Host)))
		},
	})
}

// spaced sets a six-digit code apart in two halves.
func spaced(code string) string {
	if len(code) != 6 {
		return code
	}
	return code[:3] + " " + code[3:]
}

func (a *app) join(o client.JoinOptions) error {
	o.Elevate = a.elevate
	o.Stage = func(stage string) {
		// The comparison of codes has its own words.
		if !a.json && stage != "compare" {
			a.errorf("%s", a.p.T("cli.stage."+stage))
		}
	}
	res, err := client.Join(a.ctx, o)
	if err != nil {
		return err
	}
	if res.Warning != nil {
		a.warn(res.Warning)
	}
	return a.emit(res, func() {
		a.printf("%s", a.p.T("cli.join.done", "alias", res.Alias, "host", res.Host))
		a.next(a.p.T("cli.join.next", "alias", res.Alias))
	})
}

// announceJoin lists what joining will change, before anything does. keyChange
// says from where the host will be let in.
func (a *app) announceJoin(keyChange string) error {
	command, err := client.SSHCommand()
	if err != nil {
		return err
	}
	ssh := a.p.T("cli.join.ssh_on")
	if command != "" {
		ssh = a.p.T("cli.join.ssh", "command", command)
	}
	changes := []string{
		keyChange,
		ssh,
		a.p.T("cli.join.state", "path", core.Home()),
	}
	if client.ServiceEnabled() {
		changes = append(changes, a.p.T("cli.join.service", "path", client.ServicePath()))
		if runtime.GOOS == "linux" {
			changes = append(changes, a.p.T("cli.join.linger"))
		}
	}
	if a.json {
		return nil
	}
	a.errorf("%s", a.p.T("cli.join.changes"))
	for _, c := range changes {
		a.errorf("  • %s", clean(c))
	}
	a.errorf("%s", a.style(a.ErrTTY, yellow, a.p.T("cli.join.warn_user")))
	return nil
}

// warnDual says what holding both roles gives the host above. It goes to
// stderr, also with --json.
func (a *app) warnDual() {
	a.errorf("%s", a.style(a.ErrTTY, yellow, a.p.T("cli.dual.warn")))
}

// elevate runs command as administrator. sudo asks for the password itself.
func (a *app) elevate(ctx context.Context, command string) error {
	args := []string{"sh", "-c", command}
	if os.Getuid() != 0 {
		args = append([]string{"sudo"}, args...)
	}
	cmd := exec.CommandContext(ctx, args[0], args[1:]...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = a.In, a.Err, a.Err
	return cmd.Run()
}

func cmdLeave(a *app, f *flag.FlagSet) func([]string) error {
	yes := f.Bool("yes", false, a.p.T("cli.flag.yes"))
	return func([]string) error {
		if !core.LoadConfig().IsClient() {
			return core.E("not_paired")
		}
		if err := a.confirm(a.p.T("cli.leave.confirm"), *yes); err != nil {
			return err
		}
		if err := client.Leave(); err != nil {
			return err
		}
		return a.emit(map[string]bool{"left": true}, func() { a.printf("%s", a.p.T("cli.leave.done")) })
	}
}

func cmdAgent(a *app, _ *flag.FlagSet) func([]string) error {
	return func([]string) error { return client.Serve(a.In, a.Out) }
}

func cmdService(a *app, _ *flag.FlagSet) func([]string) error {
	return func([]string) error { return client.Service(a.ctx) }
}

func cmdJobRun(_ *app, _ *flag.FlagSet) func([]string) error {
	return func(args []string) error {
		turn, err := strconv.Atoi(args[1])
		if err != nil || !core.ValidName(args[0]) {
			return core.E("usage", "detail", "job-run <job> <turn>")
		}
		return client.RunTurn(args[0], turn)
	}
}
