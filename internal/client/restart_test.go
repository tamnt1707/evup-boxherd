package client

import "testing"

func TestServiceProgram(t *testing.T) {
	const exe = `/Users/a & "b"/<c>/boxherd`
	if got := serviceProgram("darwin", launchAgent(exe, "/h")); got != exe {
		t.Errorf("darwin: %q", got)
	}
	const linux = "/home/a b/.local/bin/boxherd"
	if got := serviceProgram("linux", systemdUnit(linux, "/h")); got != linux {
		t.Errorf("linux: %q", got)
	}
	if got := serviceProgram("linux", "[Service]\n"); got != "" {
		t.Errorf("no program: %q", got)
	}
}

func TestRestartServiceLeavesAloneWhenDisabled(t *testing.T) {
	t.Setenv("BOXHERD_NO_SERVICE", "1")
	if restarted, err := RestartService("/x"); restarted || err != nil {
		t.Errorf("%v %v", restarted, err)
	}
}
