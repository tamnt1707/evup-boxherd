package main

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/wailsapp/wails/v3/pkg/application"

	"boxherd/internal/core"
	"boxherd/internal/i18n"
	"boxherd/internal/web"
)

func TestWantsWindow(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want bool
	}{
		{nil, true},
		{[]string{"-psn_0_12345"}, true}, // added by older versions of Finder
		{[]string{"agent"}, false},
		{[]string{"service"}, false},
		{[]string{"job-run", "j", "1"}, false},
		{[]string{"ui"}, false},
		{[]string{"mcp"}, false}, // Claude Desktop starts it this way
		{[]string{"--help"}, false},
	} {
		if got := wantsWindow("/Applications/Boxherd.app/Contents/MacOS/Boxherd", tc.args); got != tc.want {
			t.Errorf("wantsWindow(%q) = %v, want %v", tc.args, got, tc.want)
		}
	}
}

// Typed in a terminal, "boxherd" alone prints the help instead of a window.
func TestRunAsTheCommand(t *testing.T) {
	for _, name := range []string{"boxherd", "/usr/local/bin/boxherd"} {
		if wantsWindow(name, nil) {
			t.Errorf("%s opens a window", name)
		}
	}
}

func TestWindowOptions(t *testing.T) {
	o := windowOptions("http://127.0.0.1:1/#token=x")
	if o.URL != "http://127.0.0.1:1/#token=x" {
		t.Errorf("URL = %q", o.URL)
	}
	if o.Mac.TitleBar != application.MacTitleBarHiddenInset {
		t.Errorf("TitleBar = %+v", o.Mac.TitleBar)
	}
	if o.Mac.Backdrop != application.MacBackdropTranslucent {
		t.Errorf("Backdrop = %v", o.Mac.Backdrop)
	}
	// The narrow layout has no room for the traffic lights.
	if o.MinWidth <= 760 {
		t.Errorf("MinWidth = %d, want more than the narrow breakpoint", o.MinWidth)
	}
}

// The page knows it is in the window by the user agent, so both sides must
// spell the mark the same way.
func TestPageLooksForTheUserAgentMark(t *testing.T) {
	mark := windowOptions("").Mac.WebviewPreferences.ApplicationNameForUserAgent
	page, err := os.ReadFile("../ui/src/lib/chrome.ts")
	if err != nil {
		t.Fatal(err)
	}
	if mark == "" || !strings.Contains(string(page), "'"+mark+"'") {
		t.Errorf("ui/src/lib/chrome.ts does not look for %q", mark)
	}
}

func TestStartServerStopWaitsForServe(t *testing.T) {
	returned := false
	s, err := startServer(context.Background(), func(ctx context.Context, o web.Options) error {
		if !o.NoOpen {
			t.Error("the server would open a browser")
		}
		o.OnReady("http://127.0.0.1:1/#token=x")
		<-ctx.Done()
		returned = true
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if s.url != "http://127.0.0.1:1/#token=x" {
		t.Errorf("url = %q", s.url)
	}
	s.stop()
	if !returned {
		t.Error("stop returned before Serve did")
	}
}

func TestStartServerFailure(t *testing.T) {
	want := core.E("listen_failed", "detail", "busy")
	_, err := startServer(context.Background(), func(context.Context, web.Options) error { return want })
	if !errors.Is(err, want) {
		t.Errorf("err = %v, want %v", err, want)
	}
}

func TestStartServerThatStopsWithoutListening(t *testing.T) {
	_, err := startServer(context.Background(), func(context.Context, web.Options) error { return nil })
	if err == nil {
		t.Error("no error for a server that never listened")
	}
}

func TestMessageIsTranslated(t *testing.T) {
	err := core.E("listen_failed", "detail", "busy")
	for _, lang := range []string{"en", "vi"} {
		want := i18n.New(lang).T("err.listen_failed", "detail", "busy")
		if got := message(i18n.New(lang), err); got != want {
			t.Errorf("%s: message = %q, want %q", lang, got, want)
		}
	}
}
