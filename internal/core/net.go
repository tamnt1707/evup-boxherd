package core

import (
	"context"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"sort"
	"strings"
	"time"
)

var (
	tsV4 = netip.MustParsePrefix("100.64.0.0/10")
	tsV6 = netip.MustParsePrefix("fd7a:115c:a1e0::/48")
)

// TailscaleCLI returns the path of the tailscale command, or "".
func TailscaleCLI() string {
	if p, err := exec.LookPath("tailscale"); err == nil {
		return p
	}
	for _, p := range []string{
		"/Applications/Tailscale.app/Contents/MacOS/Tailscale",
		"/opt/homebrew/bin/tailscale", "/usr/local/bin/tailscale", "/usr/bin/tailscale",
	} {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return ""
}

// TailscaleAddrs returns this machine's Tailscale addresses, IPv4 first.
// BOXHERD_ADDRS overrides them, for tests and for other private networks; set
// but empty, it means this machine has none.
func TailscaleAddrs() ([]string, error) {
	if v, ok := os.LookupEnv("BOXHERD_ADDRS"); ok {
		if v == "" {
			return nil, E("no_tailscale")
		}
		return strings.Split(v, ","), nil
	}
	var out []string
	if cli := TailscaleCLI(); cli != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if b, err := exec.CommandContext(ctx, cli, "ip").Output(); err == nil {
			for _, f := range strings.Fields(string(b)) {
				if _, err := netip.ParseAddr(f); err == nil {
					out = append(out, f)
				}
			}
		}
	}
	if len(out) == 0 { // the CLI can be missing or broken while the interface is up
		addrs, _ := net.InterfaceAddrs()
		for _, a := range addrs {
			p, err := netip.ParsePrefix(a.String())
			if err == nil && (tsV4.Contains(p.Addr()) || tsV6.Contains(p.Addr())) {
				out = append(out, p.Addr().String())
			}
		}
	}
	if len(out) == 0 {
		return nil, E("no_tailscale")
	}
	sort.SliceStable(out, func(i, j int) bool { return !strings.Contains(out[i], ":") && strings.Contains(out[j], ":") })
	return out, nil
}
