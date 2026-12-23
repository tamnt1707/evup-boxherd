package web

import (
	"context"
	"net/http"
	"os"
	"sync"
	"time"

	"boxherd/internal/core"
	"boxherd/internal/update"
)

const (
	checkEvery  = 24 * time.Hour
	checkReused = time.Minute // opening Settings again does not ask again
	// How long the page has to read that the update is done before the app
	// starts again.
	relaunchDelay = 1500 * time.Millisecond
)

// updates is what is known about releases and about an update under way.
type updates struct {
	checking sync.Mutex // one question to GitHub at a time

	mu        sync.Mutex
	checked   time.Time
	release   update.Release
	failed    *core.Error // of the last check
	stage     string      // "" when nothing is being installed
	err       *core.Error // of the last install
	installed string      // the version an install put in place
	manual    bool        // the app is left for the person to restart
	wg        sync.WaitGroup
}

// updateView is what the UI shows.
type updateView struct {
	Current string `json:"current"`
	// Build is why Current cannot be compared with releases; then none is asked for.
	Build     string `json:"build,omitempty"`
	Auto      bool   `json:"auto"`
	Checked   bool   `json:"checked"`
	Available string `json:"available,omitempty"` // a newer version
	Notes     string `json:"notes,omitempty"`
	// CheckError is a check that failed; Blocked is why this program cannot
	// replace itself; Error is how an install failed.
	CheckError *core.Error `json:"check_error,omitempty"`
	Blocked    *core.Error `json:"blocked,omitempty"`
	Error      *core.Error `json:"error,omitempty"`
	Stage      string      `json:"stage,omitempty"`
	Installed  string      `json:"installed,omitempty"`
	// Restart is what follows an install: "relaunch" when the app starts again
	// by itself, "app" or "ui" when the person has to.
	Restart string `json:"restart,omitempty"`
}

func (s *server) updateView() updateView {
	u := s.sys.updater()
	target, blocked := u.Target()
	s.updates.mu.Lock()
	defer s.updates.mu.Unlock()
	v := updateView{
		Current: u.Current, Build: update.Build(u.Current), Auto: !core.LoadConfig().NoUpdateCheck, Checked: !s.updates.checked.IsZero(),
		CheckError: redactedOrNil(s.updates.failed), Error: redactedOrNil(s.updates.err),
		Stage: s.updates.stage, Installed: s.updates.installed, Restart: "ui",
	}
	if target.Kind == update.App {
		v.Restart = "app"
		if s.relaunch != nil && !s.updates.manual {
			v.Restart = "relaunch"
		}
	}
	latest := s.updates.release
	if update.Newer(latest.Version, u.Current) && latest.Version != s.updates.installed {
		v.Available, v.Notes = latest.Version, latest.Notes
		if blocked != nil {
			v.Blocked = redacted(blocked)
		}
	}
	return v
}

func redactedOrNil(e *core.Error) *core.Error {
	if e == nil {
		return nil
	}
	return redacted(e)
}

// check asks for the latest release, unless that was just done.
func (s *server) check(ctx context.Context) {
	u := s.sys.updater()
	if update.Build(u.Current) != "" {
		return
	}
	s.updates.checking.Lock()
	defer s.updates.checking.Unlock()
	s.updates.mu.Lock()
	// Round drops the monotonic clock, which stands still while a Mac sleeps.
	recent := s.updates.failed == nil && time.Since(s.updates.checked.Round(0)) < checkReused
	s.updates.mu.Unlock()
	if recent {
		return
	}
	release, err := u.Latest(ctx)
	s.updates.mu.Lock()
	defer s.updates.mu.Unlock()
	s.updates.checked, s.updates.failed = time.Now(), nil
	if err != nil {
		s.updates.failed = core.AsError(err)
		return
	}
	s.updates.release = release
}

// checkDaily checks now and then once a day, while the switch is on. A check
// that failed is tried again at the next tick.
func (s *server) checkDaily(ctx context.Context, tick time.Duration) {
	for {
		s.updates.mu.Lock()
		due := s.updates.failed != nil || time.Since(s.updates.checked.Round(0)) >= checkEvery
		s.updates.mu.Unlock()
		if !core.LoadConfig().NoUpdateCheck && os.Getenv("BOXHERD_NO_UPDATE_CHECK") == "" && due {
			s.check(ctx)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(tick):
		}
	}
}

func (s *server) getUpdate(*http.Request) (any, error) { return s.updateView(), nil }

func (s *server) postUpdateCheck(r *http.Request) (any, error) {
	s.check(r.Context())
	return s.updateView(), nil
}

// postUpdateInstall installs the latest release. It reads nothing from the
// request: what to download and what to replace are this program's to say.
func (s *server) postUpdateInstall(*http.Request) (any, error) {
	u := s.sys.updater()
	target, err := u.Target()
	if err != nil {
		return nil, err
	}
	s.updates.mu.Lock()
	release := s.updates.release
	switch {
	case s.updates.stage != "":
		err = core.E("update_busy")
	case !update.Newer(release.Version, u.Current) || release.Version == s.updates.installed:
		err = core.E("update_none")
	default:
		s.updates.stage, s.updates.err, s.updates.manual = "downloading", nil, false
		s.updates.wg.Add(1)
	}
	s.updates.mu.Unlock()
	if err != nil {
		return nil, err
	}
	// It goes on when the page is closed, and ends when the server does.
	go s.install(u, release, target)
	return s.updateView(), nil
}

func (s *server) install(u *update.Client, release update.Release, target update.Target) {
	defer s.updates.wg.Done()
	result, err := u.Install(s.ctx, release, target, func(stage string) {
		s.updates.mu.Lock()
		defer s.updates.mu.Unlock()
		s.updates.stage = stage
	})
	s.updates.mu.Lock()
	defer s.updates.mu.Unlock()
	s.updates.stage = ""
	switch {
	case err != nil:
		s.updates.err = core.AsError(err)
		return
	case result.ServiceError != nil: // the update stands
		s.updates.err = core.AsError(result.ServiceError)
		s.updates.manual = true // or the reason would be gone with the window
	}
	s.updates.installed = release.Version
	if target.Kind == update.App && s.relaunch != nil && !s.updates.manual {
		// Not waited for: relaunching stops this server, which waits for installs.
		time.AfterFunc(relaunchDelay, func() {
			if err := s.relaunch(target.Path); err != nil {
				s.updates.mu.Lock()
				defer s.updates.mu.Unlock()
				s.updates.err = core.E("update_relaunch", "detail", err.Error())
			}
		})
	}
}
