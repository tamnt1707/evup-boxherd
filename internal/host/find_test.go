package host

import (
	"context"
	"errors"
	"net/netip"
	"testing"
)

func TestLocalAddress(t *testing.T) {
	source := netip.MustParseAddr("192.168.7.20")
	answers := func(addrs ...string) func(context.Context, string) ([]netip.Addr, error) {
		return func(_ context.Context, name string) ([]netip.Addr, error) {
			if name != "mini.local" {
				return nil, errors.New("unknown")
			}
			var out []netip.Addr
			for _, a := range addrs {
				out = append(out, netip.MustParseAddr(a))
			}
			return out, nil
		}
	}
	for _, tt := range []struct {
		label, want string
		found       []string
	}{
		{"mini", "mini.local", []string{"192.168.7.9", "::ffff:192.168.7.20"}},
		{"mini", "192.168.7.20", []string{"192.168.7.21"}}, // another machine answers to the name
		{"other", "192.168.7.20", []string{"192.168.7.20"}},
		{"", "192.168.7.20", nil},
	} {
		if got := localAddress(context.Background(), answers(tt.found...), tt.label, source); got != tt.want {
			t.Errorf("%q %v: %s, want %s", tt.label, tt.found, got, tt.want)
		}
	}
}

func TestAddressInSSHConfig(t *testing.T) {
	for addr, want := range map[string]bool{
		"100.64.0.1": true, "fd7a::1": true, "mini.local": true,
		"example.com": false, "a b.local": false, "x\n  ProxyCommand sh.local": false, ".local": false,
	} {
		if validAddr(addr) != want {
			t.Errorf("validAddr(%q) = %v", addr, !want)
		}
	}
}

func TestParseClientDropsABadLocalName(t *testing.T) {
	body := []byte(`{"user":"a","alias":"m","ssh_port":22,"arch":"arm64","os":"linux","local_name":"x\nProxyCommand",` +
		`"host_keys":["ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl"]}`)
	c, _, err := parseClient(body)
	if err != nil || c.LocalName != "" {
		t.Errorf("%q %v", c.LocalName, err)
	}
}

// A machine kept by its .local name is let in from IPv4 addresses only, so the
// host must not reach it over IPv6, which such a name also resolves to.
func TestLocalNamesAreReachedOverIPv4(t *testing.T) {
	for addr, want := range map[string]string{
		"mini.local": "tcp4", "100.64.0.2": "tcp", "192.168.7.20": "tcp", "fd7a::1": "tcp",
	} {
		if got := sshNetwork(addr); got != want {
			t.Errorf("sshNetwork(%q) = %q, want %q", addr, got, want)
		}
	}
}
