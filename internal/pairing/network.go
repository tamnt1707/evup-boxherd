// Package pairing lets a client find a host and ask to join it without an
// invite: discovery on Tailscale and the local network, and a key exchange that
// both people check by comparing a code.
package pairing

import (
	"net"
	"net/netip"
	"os"
	"strconv"
	"strings"

	"boxherd/internal/core"
)

// Port is where a host that lets itself be found listens, TCP and UDP.
const Port = 47771

// Network is the part of this machine's network that discovery uses.
type Network struct {
	Tailscale []netip.Addr   // this machine's Tailscale addresses
	LAN       []netip.Prefix // its private IPv4 addresses, with their subnets
	Port      int            // 0 picks one; for tests
}

var (
	tsV4 = netip.MustParsePrefix("100.64.0.0/10")
	tsV6 = netip.MustParsePrefix("fd7a:115c:a1e0::/48")
)

// IsTailscale reports whether a is an address Tailscale hands out.
func IsTailscale(a netip.Addr) bool {
	a = a.Unmap()
	return tsV4.Contains(a) || tsV6.Contains(a)
}

// allowedPeer reports whether a may talk to discovery at all: nothing from the
// open internet does.
func allowedPeer(a netip.Addr) bool {
	a = a.Unmap()
	return a.IsPrivate() || a.IsLoopback() || a.IsLinkLocalUnicast() || IsTailscale(a)
}

// Local returns this machine's network. For tests and unusual setups
// BOXHERD_ADDRS replaces the Tailscale addresses, BOXHERD_LAN the local subnets
// (comma-separated address/bits; set but empty means none) and
// BOXHERD_DISCOVERY_PORT the port.
func Local() Network {
	n := Network{Port: Port}
	if v, err := strconv.Atoi(os.Getenv("BOXHERD_DISCOVERY_PORT")); err == nil {
		n.Port = v
	}
	if addrs, err := core.TailscaleAddrs(); err == nil {
		for _, s := range addrs {
			if a, err := netip.ParseAddr(s); err == nil {
				n.Tailscale = append(n.Tailscale, a)
			}
		}
	}
	if v, ok := os.LookupEnv("BOXHERD_LAN"); ok {
		for _, s := range strings.Split(v, ",") {
			if p, err := netip.ParsePrefix(s); err == nil {
				n.LAN = append(n.LAN, p)
			}
		}
		return n
	}
	interfaces, _ := net.Interfaces()
	for _, i := range interfaces {
		const want = net.FlagUp | net.FlagBroadcast
		if i.Flags&want != want || i.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, _ := i.Addrs()
		for _, a := range addrs {
			if p, err := netip.ParsePrefix(a.String()); err == nil && p.Addr().Is4() && p.Addr().IsPrivate() {
				n.LAN = append(n.LAN, p)
			}
		}
	}
	return n
}

// Subnet returns the local subnet that holds a, one of this machine's own
// addresses; false when a is not on the local network.
func (n Network) Subnet(a netip.Addr) (netip.Prefix, bool) {
	a = a.Unmap()
	if IsTailscale(a) {
		return netip.Prefix{}, false
	}
	for _, p := range n.LAN {
		if p.Addr() == a {
			return p.Masked(), true
		}
	}
	return netip.Prefix{}, false
}

// listenAddrs are the addresses a discoverable host accepts connections on.
func (n Network) listenAddrs() []netip.Addr {
	var out []netip.Addr
	seen := map[netip.Addr]bool{}
	add := func(a netip.Addr) {
		if !seen[a] && allowedPeer(a) {
			seen[a] = true
			out = append(out, a)
		}
	}
	for _, a := range n.Tailscale {
		add(a)
	}
	for _, p := range n.LAN {
		add(p.Addr())
	}
	return out
}

// broadcast is the directed broadcast address of an IPv4 subnet.
func broadcast(p netip.Prefix) (netip.Addr, bool) {
	if !p.Addr().Is4() || p.Bits() > 30 {
		return netip.Addr{}, false
	}
	b := p.Addr().As4()
	for i := p.Bits(); i < 32; i++ {
		b[i/8] |= 1 << (7 - i%8)
	}
	return netip.AddrFrom4(b), true
}
