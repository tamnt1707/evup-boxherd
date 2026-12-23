package cli

import (
	"flag"

	"boxherd/internal/core"
	"boxherd/internal/update"
)

// newUpdater is replaced by tests, which must not replace the test binary.
var newUpdater = update.New

// updateReport is what "update --json" prints.
type updateReport struct {
	Current   string `json:"current"`
	Latest    string `json:"latest"`
	Available bool   `json:"available"`
	Notes     string `json:"notes"`
	Updated   bool   `json:"updated"`
	// Build is why Current cannot be compared with releases.
	Build string `json:"build,omitempty"`
}

func cmdUpdate(a *app, f *flag.FlagSet) func([]string) error {
	check := f.Bool("check", false, a.p.T("cli.flag.check"))
	yes := f.Bool("yes", false, a.p.T("cli.flag.yes"))
	return func([]string) error {
		u := newUpdater()
		if build := update.Build(u.Current); build != "" {
			return a.emit(updateReport{Current: u.Current, Build: build}, func() {
				key := "cli.update.uncomparable"
				if build == update.Development {
					key = "cli.update.development"
				}
				a.printf("%s", a.p.T(key, "version", u.Current))
			})
		}
		release, err := u.Latest(a.ctx)
		if err != nil {
			return err
		}
		report := updateReport{
			Current: u.Current, Latest: release.Version, Notes: release.Notes,
			Available: update.Newer(release.Version, u.Current),
		}
		show := func(text string) error {
			return a.emit(report, func() { a.printf("%s", text) })
		}
		upToDate := a.p.T("cli.update.current", "version", u.Current)
		if !report.Available {
			return show(upToDate)
		}
		available := a.p.T("cli.update.available", "version", release.Version, "current", u.Current, "url", release.Notes)
		if *check {
			return show(available)
		}
		// Refuse before asking, when this program cannot be replaced.
		target, err := u.Target()
		if err != nil {
			return err
		}
		if !*yes && a.InTTY && !a.json {
			a.errorf("%s", available)
		}
		if err := a.confirm(a.p.T("cli.update.confirm", "path", target.Path), *yes); err != nil {
			return err
		}
		result, err := u.Install(a.ctx, release, target, func(stage string) {
			a.note(a.p.T("cli.update." + stage))
		})
		if err != nil {
			return err
		}
		if !result.Installed {
			return show(a.p.T("cli.update.already", "version", release.Version))
		}
		report.Updated = true
		if result.ServiceError != nil {
			a.warn(core.AsError(result.ServiceError))
		}
		return a.emit(report, func() {
			a.printf("%s", a.p.T("cli.update.done", "version", release.Version, "path", target.Path))
			if target.Kind == update.App {
				a.printf("%s", a.p.T("cli.update.reopen"))
			}
			if result.ServiceRestarted {
				a.printf("%s", a.p.T("cli.update.service"))
			}
		})
	}
}
