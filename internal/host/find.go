package host

import (
	"context"
	"net"
	"net/netip"
	"slices"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"

	"boxherd/internal/core"
	"boxherd/internal/pairing"
)

// Name is what this host calls itself to machines looking for one.
func Name() string {
	if n := pairing.CleanName(core.LoadConfig().Name); n != "" {
		return n
	}
	return pairing.CleanName(core.ComputerName())
}

// FindOptions configures Findable. The zero value uses this machine's network
// for pairing.FindableFor.
type FindOptions struct {
	Network *pairing.Network
	TTL     time.Duration
	Wait    time.Duration // per request
	// Resolve looks up a name on the local network.
	Resolve func(ctx context.Context, name string) ([]netip.Addr, error)
}

func resolve(ctx context.Context, name string) ([]netip.Addr, error) {
	return net.DefaultResolver.LookupNetIP(ctx, "ip4", name)
}

// Findable lets new machines find this host and ask to join it, for a while.
// Each request needs the owner's approval through the returned listener.
func (h *Host) Findable(ctx context.Context, o FindOptions) (*pairing.Listener, error) {
	s, err := signer()
	if err != nil {
		return nil, err
	}
	network := pairing.Local()
	if o.Network != nil {
		network = *o.Network
	}
	if o.Resolve == nil {
		o.Resolve = resolve
	}
	var tailscale []string
	for _, a := range network.Tailscale {
		tailscale = append(tailscale, a.String())
	}
	l, err := pairing.Listen(ctx, pairing.Options{
		Network: network,
		Info:    pairing.Info{Name: Name(), HostID: core.LoadConfig().HostID, Version: core.Version},
		HostKey: strings.TrimSpace(string(ssh.MarshalAuthorizedKey(s.PublicKey()))),
		TTL:     o.TTL,
		Wait:    o.Wait,
		Pair: func(ctx context.Context, session *pairing.Session) (string, error) {
			return h.pairFound(ctx, s, network, tailscale, o.Resolve, session)
		},
		Log: func(r pairing.Request) {
			audit("join_request "+r.State, r.Alias, r.Name+" "+r.Addr)
		},
	})
	if err != nil {
		return nil, err
	}
	audit("findable", "", "until "+l.Expires.UTC().Format(time.RFC3339))
	return l, nil
}

// pairFound runs the pairing exchange with a client both people accepted.
func (h *Host) pairFound(ctx context.Context, key ssh.Signer, network pairing.Network, tailscale []string,
	lookup func(context.Context, string) ([]netip.Addr, error), s *pairing.Session,
) (string, error) {
	_, local := network.Subnet(s.Local)
	done, alias, err := h.exchange(exchange{
		secret: s.Secret, key: key, addrs: tailscale, first: s.First, send: s.Send, receive: s.Receive,
		wrong: func() {}, claim: func() bool { return true },
		accept: func(body []byte) (string, error) {
			return h.accept(ctx, body, func(c core.ClientHello) string {
				if local {
					return localAddress(ctx, lookup, c.LocalName, s.Source)
				}
				return s.Source.String()
			})
		},
	})
	if !done {
		return "", core.E("invite_closed")
	}
	return alias, err
}

// localAddress prefers a machine's name on the local network, which survives a
// new address from the router, when it leads to where the machine connected
// from. The SSH host key stays pinned whatever the name leads to.
func localAddress(ctx context.Context, lookup func(context.Context, string) ([]netip.Addr, error), label string, source netip.Addr) string {
	if label != "" {
		ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		name := label + ".local"
		found, err := lookup(ctx, name)
		if err == nil && slices.ContainsFunc(found, func(a netip.Addr) bool { return a.Unmap() == source }) {
			return name
		}
	}
	return source.String()
}
