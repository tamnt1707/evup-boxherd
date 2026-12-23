package cli

import (
	"flag"
	"strconv"

	"boxherd/internal/core"
	"boxherd/internal/mcp"
	"boxherd/internal/web"
)

var itoa = strconv.Itoa

func cmdUI(a *app, f *flag.FlagSet) func([]string) error {
	port := f.Int("port", 0, a.p.T("cli.flag.port"))
	noOpen := f.Bool("no-open", false, a.p.T("cli.flag.noopen"))
	return func([]string) error {
		return web.Serve(a.ctx, web.Options{
			Port:   *port,
			NoOpen: *noOpen,
			OnReady: func(url string) {
				// A failed write of the address is not a reason to stop serving.
				_ = a.emit(map[string]string{"url": url}, func() { a.printf("%s", a.p.T("cli.ui.ready", "url", url)) })
			},
		})
	}
}

// cmdMCP serves the Model Context Protocol, for an assistant such as Claude
// Desktop. Nothing but the protocol may be written to stdout.
func cmdMCP(a *app, _ *flag.FlagSet) func([]string) error {
	return func([]string) error { return mcp.Serve(a.ctx, a.In, a.Out, a.message) }
}

func cmdVersion(a *app, _ *flag.FlagSet) func([]string) error {
	return func([]string) error {
		return a.emit(map[string]string{"version": core.Version}, func() { a.printf("boxherd %s", core.Version) })
	}
}
