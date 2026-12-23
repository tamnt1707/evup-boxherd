package core

import (
	"os"
	"testing"
)

// oldConfig writes a configuration and a token as earlier versions did.
func oldConfig(t *testing.T, config, token string) {
	t.Helper()
	t.Setenv("BOXHERD_HOME", t.TempDir())
	if err := WriteFile(Path("config.json"), []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	if token != "" {
		if err := WriteFile(Path("claude-token"), []byte(token), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

const (
	oldHost   = `{"role":"host","lang":"vi","theme":"dark","host_id":"h-own","awake":"off"}`
	oldClient = `{"role":"client","lang":"vi","host_id":"h-up","host_addr":"100.64.0.1","alias":"mini"}`
)

func TestOldHostConfig(t *testing.T) {
	oldConfig(t, oldHost, "host-token")
	c := LoadConfig()
	if !c.IsHost() || c.IsClient() || c.HostID != "h-own" || c.Lang != "vi" || c.Theme != "dark" || c.Awake != "off" {
		t.Fatalf("loaded = %+v", c)
	}
	// Reading alone changes nothing: an older boxherd may still be running.
	if got := read(t, Path("config.json")); got != oldHost {
		t.Errorf("config was rewritten: %s", got)
	}
	if got := read(t, Path("claude-token")); got != "host-token" {
		t.Errorf("host token = %q", got)
	}
	if _, err := os.Stat(Path("client-claude-token")); !os.IsNotExist(err) {
		t.Errorf("the host's token was taken for a client's: %v", err)
	}
	// The next save writes the new form.
	if err := c.Save(); err != nil {
		t.Fatal(err)
	}
	if got := LoadConfig(); got != c || read(t, Path("config.json")) == oldHost {
		t.Errorf("after saving = %+v", got)
	}
}

func wantOldClient(t *testing.T, c Config) {
	t.Helper()
	want := Pairing{HostID: "h-up", Host: "100.64.0.1", Alias: "mini"}
	if c.IsHost() || !c.IsClient() || *c.Paired != want || c.Lang != "vi" || c.Awake != "jobs" {
		t.Fatalf("loaded = %+v %+v", c, c.Paired)
	}
	if got := read(t, Path("client-claude-token")); got != "upstream" {
		t.Errorf("client token = %q", got)
	}
	if _, err := os.Stat(Path("claude-token")); !os.IsNotExist(err) {
		t.Errorf("the old token file stayed: %v", err)
	}
	var stored map[string]any
	if err := ReadJSON(Path("config.json"), &stored); err != nil || stored["role"] != nil || stored["paired"] == nil || stored["host_id"] != nil {
		t.Errorf("stored = %v, %v", stored, err)
	}
}

func TestOldClientConfig(t *testing.T) {
	oldConfig(t, oldClient, "upstream")
	wantOldClient(t, LoadConfig())
	wantOldClient(t, LoadConfig())
}

func TestInterruptedConversionIsFinished(t *testing.T) {
	oldConfig(t, oldClient, "upstream")
	if err := os.Rename(Path("claude-token"), Path("client-claude-token")); err != nil {
		t.Fatal(err)
	}
	wantOldClient(t, LoadConfig())
}

func TestOldClientWithItsOwnLogin(t *testing.T) {
	oldConfig(t, oldClient, "")
	if c := LoadConfig(); !c.IsClient() || c.IsHost() {
		t.Fatalf("loaded = %+v", c)
	}
}
