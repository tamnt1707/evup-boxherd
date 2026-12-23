package main

import (
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// links are the only addresses the window opens in the browser.
// ui/src/lib/links.ts lists the same ones.
var links = []string{
	"https://github.com/tamnt1707",
	"https://ko-fi.com/tamnt",
	"https://github.com/tamnt1707/evup-boxherd",
	"https://github.com/tamnt1707/evup-boxherd/releases/latest",
}

// linkHandler receives the page's "open:<url>" messages. The webview opens no
// new windows, so without it a link would do nothing. The text is the page's:
// only an exact match of links, sent by the page itself and not a frame in it,
// is opened.
func linkHandler(open func(string) error) func(application.Window, string, *application.OriginInfo) {
	return func(_ application.Window, message string, origin *application.OriginInfo) {
		url, ok := strings.CutPrefix(message, "open:")
		if !ok || origin == nil || !origin.IsMainFrame || !slices.Contains(links, url) {
			return
		}
		if err := open(url); err != nil {
			fmt.Fprintln(os.Stderr, "boxherd:", err)
		}
	}
}
