package cli

import (
	"flag"
	"strings"
	"unicode/utf8"

	"boxherd/internal/core"
)

// flagKeys maps flags whose name is not usable in a translation key.
var flagKeys = map[string]string{"no-open": "noopen"}

func cmdHelp(a *app, _ *flag.FlagSet) func([]string) error {
	return func(args []string) error {
		if len(args) == 0 {
			a.overview()
			return nil
		}
		for _, c := range commands() {
			if c.name == args[0] && c.group != "" {
				a.commandHelp(c)
				return nil
			}
		}
		return core.E("usage", "detail", a.p.T("cli.unknown_command", "name", args[0])+". "+a.p.T("cli.more"))
	}
}

func (a *app) overview() {
	a.printf("%s\n\n%s: boxherd %s [%s]", a.p.T("cli.about"), a.p.T("cli.usage"),
		"<"+strings.ToLower(a.p.T("cli.commands"))+">", strings.ToLower(a.p.T("cli.flags")))
	width := 0
	for _, c := range commands() {
		width = max(width, len(c.name))
	}
	for _, g := range groups {
		a.printf("\n%s", a.style(a.OutTTY, bold, a.p.T("cli.group."+g)))
		for _, c := range commands() {
			if c.group == g {
				a.printf("  %-*s  %s", width, c.name, a.p.T("cli.cmd."+c.name))
			}
		}
	}
	a.printf("\n%s\n  --json          %s\n  --lang en|vi    %s\n\n%s",
		a.p.T("cli.flags"), a.p.T("cli.flag.json"), a.p.T("cli.flag.lang"), a.p.T("cli.more"))
}

func (a *app) commandHelp(c command) {
	a.printf("%s\n\n%s: boxherd %s %s\n\n%s", a.p.T("cli.cmd."+c.name), a.p.T("cli.usage"), c.name, c.args, a.p.T("cli.flags"))
	f, _ := a.flags(c)
	f.VisitAll(func(fl *flag.Flag) {
		key := fl.Name
		if k, ok := flagKeys[key]; ok {
			key = k
		}
		name := "--" + fl.Name
		a.printf("  %s%s  %s", name, strings.Repeat(" ", max(0, 12-utf8.RuneCountInString(name))), a.p.T("cli.flag."+key))
	})
}
