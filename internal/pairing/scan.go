package pairing

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"time"

	"boxherd/internal/core"
)

// Found is one host that answered a probe.
type Found struct {
	Info
	Addr      string `json:"addr"`      // the address to connect to
	Port      int    `json:"port"`      // on it
	Tailscale bool   `json:"tailscale"` // Addr is a Tailscale address
}

// Bounds on a scan: a flood of answers must not fill the list.
const (
	maxHosts     = 32
	maxPeers     = 256
	probeWorkers = 32
	probeTimeout = 2 * time.Second
)

// TailscalePeers lists the addresses of the online machines on this machine's
// Tailscale network; none when Tailscale is not there. BOXHERD_PEERS
// (comma-separated; set but empty means none) replaces it.
func TailscalePeers(ctx context.Context) []netip.Addr {
	var out []netip.Addr
	if v, ok := os.LookupEnv("BOXHERD_PEERS"); ok {
		for _, s := range strings.Split(v, ",") {
			if a, err := netip.ParseAddr(s); err == nil {
				out = append(out, a)
			}
		}
		return out
	}
	cli := core.TailscaleCLI()
	if cli == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	b, err := exec.CommandContext(ctx, cli, "status", "--json").Output()
	if err != nil {
		return nil
	}
	return parsePeers(b)
}

// parsePeers reads the output of `tailscale status --json`, one address (IPv4
// first) for each online peer.
func parsePeers(b []byte) []netip.Addr {
	var status struct {
		Peer map[string]struct {
			Online       bool     `json:"Online"`
			TailscaleIPs []string `json:"TailscaleIPs"`
		} `json:"Peer"`
	}
	if json.Unmarshal(b, &status) != nil {
		return nil
	}
	var out []netip.Addr
	for _, p := range status.Peer {
		if !p.Online {
			continue
		}
		var best netip.Addr
		for _, s := range p.TailscaleIPs {
			if a, err := netip.ParseAddr(s); err == nil && IsTailscale(a) && (!best.IsValid() || a.Is4() && !best.Is4()) {
				best = a
			}
		}
		if best.IsValid() {
			out = append(out, best)
		}
	}
	slices.SortFunc(out, netip.Addr.Compare)
	return out[:min(len(out), maxPeers)]
}

// Probe asks one address whether a findable host listens there.
func Probe(ctx context.Context, host string, port int) (Found, error) {
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	address := Address(host, port)
	bad := core.E("host_not_listening", "addr", address)
	conn, err := dial(ctx, address, probeTimeout)
	if err != nil {
		return Found{}, bad
	}
	defer func() { _ = conn.Close() }()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	_ = conn.SetDeadline(time.Now().Add(probeTimeout))
	var m message
	if json.NewEncoder(conn).Encode(message{Type: "probe"}) != nil ||
		json.NewDecoder(io.LimitReader(conn, maxDatagram)).Decode(&m) != nil || m.Info == nil {
		return Found{}, bad
	}
	info, ok := m.Info.clean()
	if !ok {
		return Found{}, bad
	}
	a := addrOf(conn.RemoteAddr())
	return Found{Info: info, Addr: a.String(), Port: port, Tailscale: IsTailscale(a)}, nil
}

// ScanOptions says where to look.
type ScanOptions struct {
	Network Network
	Peers   []netip.Addr
	// Broadcast is where the UDP probes go; nil means the broadcast address of
	// each local subnet.
	Broadcast []netip.AddrPort
	Wait      time.Duration // for UDP answers; 0 means 1.5 s
	SkipID    string        // this machine's own host, when it has one
}

// Scan looks for hosts over Tailscale and on the local network. A host seen
// both ways is one entry, with its Tailscale address.
func Scan(ctx context.Context, o ScanOptions) []Found {
	if o.Wait <= 0 {
		o.Wait = 1500 * time.Millisecond
	}
	var mu sync.Mutex
	var all []Found
	add := func(f Found) {
		mu.Lock()
		defer mu.Unlock()
		// Room for every host twice: one address each way.
		if len(all) < 2*maxHosts {
			all = append(all, f)
		}
	}
	var wg sync.WaitGroup
	free := make(chan struct{}, probeWorkers)
	for _, peer := range o.Peers {
		wg.Add(1)
		free <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-free }()
			if f, err := Probe(ctx, peer.String(), o.Network.Port); err == nil {
				add(f)
			}
		}()
	}
	for _, p := range o.Network.LAN {
		targets := o.Broadcast
		if targets == nil {
			if b, ok := broadcast(p); ok {
				targets = []netip.AddrPort{netip.AddrPortFrom(b, uint16(o.Network.Port))} //nolint:gosec // a port
			}
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			probeUDP(ctx, p.Addr(), p, targets, o.Wait, add)
		}()
	}
	wg.Wait()
	return merge(all, o.SkipID)
}

// probeUDP asks from one local address and takes answers from its subnet only.
func probeUDP(ctx context.Context, from netip.Addr, subnet netip.Prefix, targets []netip.AddrPort, wait time.Duration,
	add func(Found),
) {
	conn, err := net.ListenUDP("udp4", net.UDPAddrFromAddrPort(netip.AddrPortFrom(from, 0)))
	if err != nil {
		return
	}
	defer func() { _ = conn.Close() }()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	_ = conn.SetReadDeadline(time.Now().Add(wait))
	probe, _ := json.Marshal(message{Type: "probe"})
	for _, t := range targets {
		_, _ = conn.WriteToUDPAddrPort(probe, t)
	}
	buf := make([]byte, maxDatagram+1)
	for range 4 * maxHosts { // however many answer
		n, peer, err := conn.ReadFromUDPAddrPort(buf)
		if err != nil {
			return
		}
		var m message
		if n > maxDatagram || !allowedPeer(peer.Addr()) || !subnet.Masked().Contains(peer.Addr().Unmap()) ||
			json.Unmarshal(buf[:n], &m) != nil || m.Info == nil {
			continue
		}
		info, ok := m.Info.clean()
		if !ok {
			continue
		}
		a := peer.Addr().Unmap()
		add(Found{Info: info, Addr: a.String(), Port: int(peer.Port()), Tailscale: IsTailscale(a)})
	}
}

// merge lists each address once. A host seen over Tailscale and at one local
// address is one entry, the Tailscale one. Anything can claim a host ID, so
// local addresses that share one all stay: none takes another's place.
func merge(all []Found, skip string) []Found {
	slices.SortFunc(all, func(a, b Found) int {
		if a.Tailscale != b.Tailscale {
			if a.Tailscale {
				return -1
			}
			return 1
		}
		return strings.Compare(Address(a.Addr, a.Port), Address(b.Addr, b.Port))
	})
	all = slices.CompactFunc(all, func(a, b Found) bool {
		return a.Addr == b.Addr && a.Port == b.Port && a.HostID == b.HostID
	})
	tailscale, local := map[string]bool{}, map[string]int{}
	for _, f := range all {
		if f.Tailscale {
			tailscale[f.HostID] = true
		} else {
			local[f.HostID]++
		}
	}
	out := []Found{}
	for _, f := range all {
		paired := !f.Tailscale && tailscale[f.HostID] && local[f.HostID] == 1
		if f.HostID != skip && !paired && len(out) < maxHosts {
			out = append(out, f)
		}
	}
	slices.SortStableFunc(out, func(a, b Found) int {
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	return out
}
