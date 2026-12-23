package cli

import (
	"context"
	"flag"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"

	"boxherd/internal/client"
	"boxherd/internal/core"
)

func cmdJoin(a *app, f *flag.FlagSet) func([]string) error {
	alias := f.String("alias", "", a.p.T("cli.flag.alias"))
	yes := f.Bool("yes", false, a.p.T("cli.flag.yes"))
	return func(args []string) error {
		// Refuse what cannot work before asking anything.
		invite, err := core.ParseInvite(args[0])
		if err != nil {
			return err
		}
		if time.Now().Unix() > invite.Expires {
			return core.E("invite_expired")
		}
		if client.OwnInvite(invite) {
			return core.E("own_invite")
		}
		if err := a.announceJoin(invite); err != nil {
			return err
		}
		if core.LoadConfig().IsHost() {
			a.warnDual()
		}
		if err := a.confirm(a.p.T("cli.join.confirm"), *yes); err != nil {
			return err
		}
		res, err := client.Join(a.ctx, client.JoinOptions{
			Invite: args[0],
			Alias:  *alias,
			Stage: func(stage string) {
				if !a.json {
					a.errorf("%s", a.p.T("cli.stage."+stage))
				}
			},
			Elevate: a.elevate,
		})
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
}

// announceJoin lists what joining will change, before anything does.
func (a *app) announceJoin(invite core.Invite) error {
	command, err := client.SSHCommand()
	if err != nil {
		return err
	}
	ssh := a.p.T("cli.join.ssh_on")
	if command != "" {
		ssh = a.p.T("cli.join.ssh", "command", command)
	}
	changes := []string{
		a.p.T("cli.join.key", "addr", strings.Join(invite.Addrs, ", "), "path", core.AuthorizedKeysPath()),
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
