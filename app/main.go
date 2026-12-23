// Command app is Boxherd for macOS: the web UI in a window of its own.
//
// Without arguments it opens the window. With arguments, or run through the
// "boxherd" link that Settings installs, it is the boxherd command, because joining a host records the path of the running binary to
// run `agent`, `service` and `job-run` later.
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"boxherd/internal/cli"
	"boxherd/internal/core"
	"boxherd/internal/i18n"
	"boxherd/internal/web"
)

func main() {
	if args := os.Args[1:]; !wantsWindow(os.Args[0], args) {
		runCLI(args)
	}
	runWindow()
}

// wantsWindow reports whether the app was started to show its window: under its
// own name, not the command's, and with no arguments for the command. Older
// versions of Finder pass a process serial number.
func wantsWindow(name string, args []string) bool {
	if filepath.Base(name) == "boxherd" {
		return false
	}
	for _, arg := range args {
		if !strings.HasPrefix(arg, "-psn_") {
			return false
		}
	}
	return true
}

// runCLI does what cmd/boxherd does, and exits.
func runCLI(args []string) {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	context.AfterFunc(ctx, stop) // a second Ctrl-C ends the process
	code := cli.Run(ctx, args, cli.System())
	stop()
	os.Exit(code)
}

// runningServer is a UI server that listens.
type runningServer struct {
	url    string
	cancel context.CancelFunc
	done   chan struct{} // closed when Serve has returned
	err    error         // what Serve returned, valid after done
}

// stop ends the server and waits for it.
func (s *runningServer) stop() {
	s.cancel()
	<-s.done
}

// startServer runs serve and returns once it listens, or has failed to.
func startServer(ctx context.Context, serve func(context.Context, web.Options) error) (*runningServer, error) {
	ctx, cancel := context.WithCancel(ctx)
	s := &runningServer{cancel: cancel, done: make(chan struct{})}
	ready := make(chan string, 1)
	go func() {
		defer close(s.done)
		s.err = serve(ctx, web.Options{NoOpen: true, OnReady: func(url string) { ready <- url }})
	}()
	select {
	case s.url = <-ready:
		return s, nil
	case <-s.done:
		cancel()
		if s.err == nil {
			s.err = errors.New("the server stopped before it was listening")
		}
		return nil, s.err
	}
}

// userAgentMark tells the page that it is in this window, not in a browser.
// ui/src/lib/chrome.ts looks for it.
const userAgentMark = "BoxherdApp"

// windowOptions is a macOS window whose page reaches the top edge, under inset
// traffic lights, over a backdrop that shows through the sidebar.
func windowOptions(url string) application.WebviewWindowOptions {
	return application.WebviewWindowOptions{
		Title:  "Boxherd",
		Width:  1100,
		Height: 760,
		// Wider than the narrow layout, which has no room for the traffic lights.
		MinWidth:  780,
		MinHeight: 480,
		URL:       url,
		Mac: application.MacWindow{
			TitleBar: application.MacTitleBarHiddenInset,
			// The webview only lets it through when built with private_mac_apis.
			Backdrop: application.MacBackdropTranslucent,
			WebviewPreferences: application.MacWebviewPreferences{
				ApplicationNameForUserAgent: userAgentMark,
			},
		},
	}
}

func runWindow() {
	var app *application.App
	// After an update the app starts again. Only the page asks for one, and it
	// is shown by app, which therefore exists by then.
	relaunch := func(bundle string) error {
		if _, err := startRelaunch(os.Getpid(), bundle, "/usr/bin/open"); err != nil {
			return err
		}
		app.Quit()
		return nil
	}
	server, err := startServer(context.Background(), func(ctx context.Context, o web.Options) error {
		o.Relaunch = relaunch
		return web.Serve(ctx, o)
	})
	if err != nil {
		fail(err)
	}
	// Quitting on macOS exits the process without returning from Run, so the
	// server is stopped in OnShutdown.
	app = application.New(application.Options{
		Name:       "Boxherd",
		OnShutdown: server.stop,
		Mac:        application.MacOptions{ApplicationShouldTerminateAfterLastWindowClosed: true},
		RawMessageHandler: linkHandler(func(url string) error {
			return app.Browser.OpenURL(url)
		}),
	})
	menu := app.NewMenu()
	menu.AddRole(application.AppMenu)
	menu.AddRole(application.EditMenu)
	menu.AddRole(application.WindowMenu)
	app.Menu.SetApplicationMenu(menu)
	app.Window.NewWithOptions(windowOptions(server.url))
	if err := app.Run(); err != nil {
		server.stop()
		fmt.Fprintln(os.Stderr, "boxherd:", err)
		os.Exit(1)
	}
	server.stop()
}

// fail reports why the app cannot start, and exits 1.
func fail(err error) {
	p := i18n.New(language())
	text := message(p, err)
	fmt.Fprintf(os.Stderr, "%s: %s\n", p.T("cli.error"), text)
	exit := func() { os.Exit(1) }
	app := application.New(application.Options{Name: "Boxherd", OnShutdown: exit})
	// A dialog can only be shown once the application runs.
	app.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(*application.ApplicationEvent) {
		dialog := app.Dialog.Error().SetTitle("Boxherd").SetMessage(text)
		dialog.AddButton("OK").OnClick(exit)
		dialog.Show()
	})
	_ = app.Run()
	exit()
}

// language is the CLI's choice for a command line without --lang.
func language() string {
	if v := os.Getenv("BOXHERD_LANG"); v != "" {
		return v
	}
	if v := core.LoadConfig().Lang; v != "" {
		return v
	}
	return i18n.Detect()
}

// message renders err in the printer's language.
func message(p *i18n.Printer, err error) string {
	e := core.AsError(err)
	var args []any
	for k, v := range e.Args {
		args = append(args, k, v)
	}
	if text := p.T("err."+e.Code, args...); text != "err."+e.Code {
		return text
	}
	return e.Error()
}
