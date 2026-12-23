package core

import (
	"errors"
	"os"
	"regexp"
	"strings"
	"syscall"
)

// Config is the per-machine settings file. A machine may be a host, a client
// of one other host, or both.
type Config struct {
	HostID string   `json:"host_id,omitempty"` // this machine's own id, when it is a host
	Paired *Pairing `json:"paired,omitempty"`  // the host above, when it is a client
	Name   string   `json:"name,omitempty"`    // what a findable host calls itself
	Lang   string   `json:"lang,omitempty"`
	Theme  string   `json:"theme,omitempty"`
	Awake  string   `json:"awake,omitempty"`
	// NoUpdateCheck switches off the daily check for a new release.
	NoUpdateCheck bool `json:"no_update_check,omitempty"`
}

// Pairing is what a client knows about its host.
type Pairing struct {
	HostID string `json:"host_id"`
	Host   string `json:"host_addr"`
	Alias  string `json:"alias"` // the name the host gave this machine
}

// IsHost reports whether this machine manages others.
func (c Config) IsHost() bool { return c.HostID != "" }

// IsClient reports whether a host manages this machine.
func (c Config) IsClient() bool { return c.Paired != nil }

// Pairing returns the host above, or the zero value when there is none.
func (c Config) Pairing() Pairing {
	if c.Paired == nil {
		return Pairing{}
	}
	return *c.Paired
}

// ClientTokenPath is where the token received from the host above is kept. The
// host's own shared token is in claude-token.
func ClientTokenPath() string {
	LoadConfig() // converts an old client, which renames its token
	return Path("client-claude-token")
}

// ComputerName is the first label of this machine's host name, or "".
func ComputerName() string {
	name, _ := os.Hostname()
	name, _, _ = strings.Cut(name, ".")
	return name
}

// LocalNameLabel matches what may precede ".local" in a machine's name.
var LocalNameLabel = regexp.MustCompile(`^[A-Za-z0-9-]{1,63}$`)

// LoadConfig reads config.json; a missing file gives the zero config.
func LoadConfig() Config {
	c, role := readConfig()
	if role == "client" {
		c = convertClient()
	}
	if c.Awake == "" {
		c.Awake = "jobs"
	}
	return c
}

// readConfig reads the file in its present form or in the older one, which had
// a role and allowed only one. oldRole is empty for the present form.
func readConfig() (c Config, oldRole string) {
	var f struct {
		Config
		Role  string `json:"role"`
		Host  string `json:"host_addr"`
		Alias string `json:"alias"`
	}
	if ReadJSON(Path("config.json"), &f) != nil {
		return Config{}, ""
	}
	if f.Role == "client" {
		f.Paired, f.HostID = &Pairing{HostID: f.HostID, Host: f.Host, Alias: f.Alias}, ""
	}
	return f.Config, f.Role
}

// convertClient moves an old client to the present form: its token to the
// client's file, then its pairing. An interrupted conversion is finished by the
// next call. An old host needs none of this, so its file is left as it is until
// something saves it: an older boxherd that is still running keeps working.
func convertClient() Config {
	// Several processes may start at once, and a later one must not rename the
	// token a host has stored since the first one converted.
	if f, err := os.OpenFile(Path("config.lock"), os.O_CREATE|os.O_RDWR, 0o600); err == nil {
		defer func() { _ = f.Close() }()
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_EX)
	}
	c, role := readConfig()
	if role != "client" {
		return c
	}
	err := os.Rename(Path("claude-token"), Path("client-claude-token"))
	if err == nil || errors.Is(err, os.ErrNotExist) {
		_ = c.Save() // on failure the next load tries again
	}
	return c
}

// Save writes config.json.
func (c Config) Save() error { return WriteJSON(Path("config.json"), c) }
