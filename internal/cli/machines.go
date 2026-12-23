package cli

import (
	"flag"
	"strings"

	"boxherd/internal/client"
	"boxherd/internal/core"
	"boxherd/internal/host"
)

// withHost opens the registry for the length of one command.
func withHost(body func(h *host.Host) error) error {
	h, err := host.Open()
	if err != nil {
		return err
	}
	defer func() { _ = h.Store.Close() }()
	return body(h)
}

func cmdInit(a *app, _ *flag.FlagSet) func([]string) error {
	return func([]string) error {
		before := core.LoadConfig()
		if err := host.Init(); err != nil {
			return err
		}
		if before.IsClient() && !before.IsHost() {
			a.warnDual()
		}
		cfg := core.LoadConfig()
		return a.emit(map[string]string{"role": "host", "host_id": cfg.HostID}, func() {
			a.printf("%s", a.p.T("cli.init.done", "id", cfg.HostID))
			a.next(a.p.T("cli.init.next"))
		})
	}
}

func cmdInvite(a *app, f *flag.FlagSet) func([]string) error {
	ttl := f.Duration("ttl", host.InviteTTL, a.p.T("cli.flag.ttl"))
	return func([]string) error {
		if *ttl <= 0 || *ttl > host.InviteTTL {
			return core.E("usage", "detail", a.p.T("cli.invite.bad_ttl"))
		}
		return withHost(func(h *host.Host) error {
			inv, err := h.InviteFor(a.ctx, *ttl)
			if err != nil {
				return err
			}
			defer inv.Cancel()
			// Printed before waiting, so that a script can pass the invite on.
			if err := a.emitLine(inv, func() {
				a.printf("%s\n\n  boxherd join %s\n", a.p.T("cli.invite.run"), inv.Code)
			}); err != nil {
				return err
			}
			stop := a.progress(a.p.T("cli.invite.waiting", "time", a.age(*ttl)))
			alias, err := inv.Wait()
			stop()
			if err != nil {
				return err
			}
			return a.emitLine(map[string]string{"alias": alias}, func() {
				a.printf("%s", a.p.T("cli.invite.paired", "alias", alias))
				a.next(a.p.T("cli.invite.next", "alias", alias))
			})
		})
	}
}

func cmdSetup(a *app, f *flag.FlagSet) func([]string) error {
	login := f.Bool("login", false, a.p.T("cli.flag.login"))
	return func(args []string) error {
		alias := args[0]
		return withHost(func(h *host.Host) error {
			if _, err := h.Store.Machine(alias); err != nil {
				return err
			}
			var res *client.SetupResult
			var err error
			if *login {
				res, err = a.setupWithLogin(h, alias)
			} else {
				if host.Token() == "" && a.InTTY && !a.json {
					if err := a.askToken(); err != nil {
						return err
					}
				}
				res, err = a.setup(h, alias, true)
			}
			if err != nil {
				return err
			}
			return a.emit(res, func() {
				if res.Installed {
					a.printf("%s", a.p.T("cli.setup.installed", "version", clean(res.Version), "path", clean(res.Path)))
				}
				a.printf("%s", a.p.T("cli.setup.ready", "version", clean(res.Version), "name", alias))
				a.next(a.p.T("cli.setup.next", "name", alias))
			})
		})
	}
}

func (a *app) setup(h *host.Host, alias string, useToken bool) (*client.SetupResult, error) {
	stop := a.progress(a.p.T("cli.setup.running", "name", alias))
	defer stop()
	return h.Setup(a.ctx, alias, useToken)
}

// setupWithLogin uses the machine's own Claude login, starting one over SSH
// when there is none.
func (a *app) setupWithLogin(h *host.Host, alias string) (*client.SetupResult, error) {
	res, err := a.setup(h, alias, false)
	if err == nil {
		return res, nil
	}
	if code := core.AsError(err).Code; code != "token_invalid" && code != "test_failed" {
		return nil, err
	}
	if !a.InTTY || a.json {
		return nil, err
	}
	m, err := h.Store.Machine(alias)
	if err != nil {
		return nil, err
	}
	var status core.MachineStatus
	if err := host.Call(a.ctx, m, "status", struct{}{}, &status); err != nil {
		return nil, err
	}
	a.note(a.p.T("cli.setup.login", "name", alias))
	quoted := "'" + strings.ReplaceAll(status.ClaudePath, "'", `'\''`) + "'"
	if err := a.Interactive(a.ctx, "ssh", "-F", core.Path("ssh_config"), "-t", alias, quoted+" auth login"); err != nil {
		return nil, core.E("login_failed", "detail", err.Error())
	}
	return a.setup(h, alias, false)
}

func cmdLogout(a *app, f *flag.FlagSet) func([]string) error {
	yes := f.Bool("yes", false, a.p.T("cli.flag.yes"))
	return func(args []string) error {
		alias := args[0]
		return withHost(func(h *host.Host) error {
			m, err := h.Store.Machine(alias)
			if err != nil {
				return err
			}
			// The question depends on how the machine is signed in now.
			var status core.MachineStatus
			if err := host.Call(a.ctx, m, "status", struct{}{}, &status); err != nil {
				return err
			}
			if status.Login == "" {
				// Signed in without saying how: a release from before logout.
				if status.LoggedIn {
					return core.E("unknown_op", "op", "logout", "machine", alias)
				}
				return a.emit(map[string]any{"alias": alias, "removed": "", "logged_in": false}, func() {
					a.printf("%s", a.p.T("cli.logout.nothing", "name", alias))
				})
			}
			if err := a.confirm(a.p.T("cli.logout.confirm_"+status.Login, "name", alias), *yes); err != nil {
				return err
			}
			res, err := h.Logout(a.ctx, alias, status.Login)
			if err != nil {
				return err
			}
			return a.emit(map[string]any{"alias": alias, "removed": res.Removed, "logged_in": res.LoggedIn}, func() {
				a.printf("%s", a.p.T("cli.logout.done_"+res.Removed, "name", alias))
				if res.LoggedIn {
					a.note(a.p.T("cli.logout.own_remains", "name", alias))
				}
			})
		})
	}
}

func cmdDescribe(a *app, _ *flag.FlagSet) func([]string) error {
	return func(args []string) error {
		text := strings.Join(args[1:], " ")
		return a.describe(args[0], &text, nil)
	}
}

func cmdTag(a *app, _ *flag.FlagSet) func([]string) error {
	return func(args []string) error {
		tags := []string{} // not nil: no tags clears them
		for _, arg := range args[1:] {
			tags = append(tags, strings.FieldsFunc(arg, func(r rune) bool { return r == ',' })...)
		}
		return a.describe(args[0], nil, tags)
	}
}

func (a *app) describe(alias string, description *string, tags []string) error {
	return withHost(func(h *host.Host) error {
		if err := h.Describe(alias, description, tags); err != nil {
			return err
		}
		m, err := h.Store.Machine(alias)
		if err != nil {
			return err
		}
		return a.emit(m, func() { a.printf("%s", a.p.T("cli.describe.done", "name", alias)) })
	})
}

func cmdRename(a *app, _ *flag.FlagSet) func([]string) error {
	return func(args []string) error {
		return withHost(func(h *host.Host) error {
			if err := h.Rename(args[0], args[1]); err != nil {
				return err
			}
			return a.emit(map[string]string{"alias": args[1], "was": args[0]}, func() {
				a.printf("%s", a.p.T("cli.rename.done", "from", args[0], "to", args[1]))
			})
		})
	}
}

func cmdRemove(a *app, f *flag.FlagSet) func([]string) error {
	yes := f.Bool("yes", false, a.p.T("cli.flag.yes"))
	return func(args []string) error {
		alias := args[0]
		return withHost(func(h *host.Host) error {
			if _, err := h.Store.Machine(alias); err != nil {
				return err
			}
			if err := a.confirm(a.p.T("cli.rm.confirm", "name", alias), *yes); err != nil {
				return err
			}
			pending, err := h.Remove(a.ctx, alias)
			if err != nil {
				return err
			}
			return a.emit(map[string]any{"alias": alias, "pending": pending}, func() {
				key := "cli.rm.done"
				if pending {
					key = "cli.rm.pending"
				}
				a.printf("%s", a.p.T(key, "name", alias))
			})
		})
	}
}

func cmdForget(a *app, f *flag.FlagSet) func([]string) error {
	yes := f.Bool("yes", false, a.p.T("cli.flag.yes"))
	return func(args []string) error {
		alias := args[0]
		return withHost(func(h *host.Host) error {
			if _, err := h.Store.Machine(alias); err != nil {
				return err
			}
			if err := a.confirm(a.p.T("cli.forget.confirm", "name", alias), *yes); err != nil {
				return err
			}
			if err := h.Forget(alias); err != nil {
				return err
			}
			return a.emit(map[string]string{"alias": alias}, func() {
				a.printf("%s", a.p.T("cli.forget.done", "name", alias))
			})
		})
	}
}

// cmdAwake changes a client from the host, or this machine when no alias is given.
func cmdAwake(a *app, _ *flag.FlagSet) func([]string) error {
	return func(args []string) error {
		mode := args[len(args)-1]
		if mode != "off" && mode != "jobs" && mode != "always" {
			return core.E("bad_awake", "mode", mode)
		}
		done := func(name string) error {
			return a.emit(map[string]string{"awake": mode}, func() {
				a.printf("%s", a.p.T("cli.awake.done", "name", name, "mode", a.p.T("cli.awake."+mode)))
				if mode != "off" {
					a.note(a.p.T("cli.awake.limits"))
				}
			})
		}
		if len(args) == 1 {
			if !core.LoadConfig().IsClient() {
				return core.E("not_paired")
			}
			if err := client.SetAwake(mode); err != nil {
				return err
			}
			return done(a.p.T("cli.awake.this"))
		}
		return withHost(func(h *host.Host) error {
			if err := h.SetAwake(a.ctx, args[0], mode); err != nil {
				return err
			}
			return done(args[0])
		})
	}
}

type projectRow struct {
	Machine string `json:"machine"`
	host.Project
}

func cmdProject(a *app, f *flag.FlagSet) func([]string) error {
	var allow []string
	f.Func("allow", a.p.T("cli.flag.allow"), func(v string) error {
		allow = append(allow, v)
		return nil
	})
	return func(args []string) error {
		usage := core.E("usage", "detail", a.p.T("cli.wrong_args", "name", "project"))
		verb, rest := args[0], args[1:]
		var alias, name string
		if verb == "add" || verb == "rm" {
			var ok bool
			if len(rest) == 0 {
				return usage
			}
			if alias, name, ok = strings.Cut(rest[0], ":"); !ok {
				return usage
			}
		}
		switch {
		case verb == "add" && len(rest) == 2:
			return withHost(func(h *host.Host) error {
				p, err := h.AddProject(a.ctx, alias, name, rest[1], allow)
				if err != nil {
					return err
				}
				return a.emit(projectRow{alias, *p}, func() {
					a.printf("%s", a.p.T("cli.project.added", "target", rest[0], "path", clean(p.Path)))
					a.note(a.p.T("cli.project.trust"))
				})
			})
		case verb == "rm" && len(rest) == 1:
			return withHost(func(h *host.Host) error {
				if err := h.RemoveProject(alias, name); err != nil {
					return err
				}
				return a.emit(map[string]string{"machine": alias, "name": name}, func() {
					a.printf("%s", a.p.T("cli.project.removed", "target", rest[0]))
				})
			})
		case verb == "ls" && len(rest) <= 1:
			return a.listProjects(rest)
		}
		return usage
	}
}

func (a *app) listProjects(only []string) error {
	return withHost(func(h *host.Host) error {
		machines, err := h.Store.Machines()
		if err != nil {
			return err
		}
		if len(only) == 1 {
			m, err := h.Store.Machine(only[0])
			if err != nil {
				return err
			}
			machines = []*host.Machine{m}
		}
		rows := []projectRow{}
		for _, m := range machines {
			for _, p := range m.Projects {
				rows = append(rows, projectRow{m.Alias, p})
			}
		}
		return a.emit(rows, func() {
			if len(rows) == 0 {
				a.printf("%s", a.p.T("cli.project.empty"))
				return
			}
			var cells [][]cell
			for _, r := range rows {
				cells = append(cells, []cell{{text: r.Machine + ":" + r.Name}, {text: clean(r.Path)}, {text: clean(strings.Join(r.Allow, ", "))}})
			}
			a.table([]string{a.p.T("cli.project.target"), a.p.T("cli.project.path"), a.p.T("cli.project.allow")}, cells)
		})
	})
}

// askToken reads the shared token and stores it. On a pipe it takes one line.
func (a *app) askToken() error {
	var token string
	var err error
	if a.InTTY {
		_, _ = a.Err.Write([]byte(a.p.T("cli.token.prompt")))
		token, err = a.ReadSecret(a.ctx)
	} else {
		token, err = a.readLine(a.ctx)
	}
	if err != nil || strings.TrimSpace(token) == "" {
		return core.E("bad_token")
	}
	return host.SetToken(token)
}

func cmdToken(a *app, _ *flag.FlagSet) func([]string) error {
	return func(args []string) error {
		if !core.LoadConfig().IsHost() {
			return core.E("not_host")
		}
		key := ""
		switch args[0] {
		case "set":
			if err := a.askToken(); err != nil {
				return err
			}
			key = "cli.token.saved"
		case "clear":
			if err := host.SetToken(""); err != nil {
				return err
			}
			key = "cli.token.cleared"
		case "status":
			key = "cli.token.unset"
			if host.Token() != "" {
				key = "cli.token.set"
			}
		default:
			return core.E("usage", "detail", a.p.T("cli.wrong_args", "name", "token"))
		}
		return a.emit(map[string]bool{"stored": host.Token() != ""}, func() { a.printf("%s", a.p.T(key)) })
	}
}
