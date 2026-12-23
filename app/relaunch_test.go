package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// The app is opened again only after the old one has ended.
func TestRelaunchWaitsForTheApp(t *testing.T) {
	dir := t.TempDir()
	opened := filepath.Join(dir, "opened")
	open := filepath.Join(dir, "open")
	if err := os.WriteFile(open, []byte("#!/bin/sh\nprintf %s \"$1\" >'"+opened+"'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	old := exec.Command("sleep", "60")
	if err := old.Start(); err != nil {
		t.Fatal(err)
	}
	const bundle = `/x/My "Apps" $HOME;y/Boxherd.app`
	helper, err := startRelaunch(old.Process.Pid, bundle, open)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(500 * time.Millisecond)
	if _, err := os.Stat(opened); err == nil {
		t.Error("opened while the app still ran")
	}
	_ = old.Process.Kill()
	_ = old.Wait()
	if err := helper.Wait(); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(opened); err != nil || string(got) != bundle {
		t.Errorf("opened %q %v", got, err)
	}
}
