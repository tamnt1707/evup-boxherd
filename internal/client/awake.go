package client

import (
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"boxherd/internal/core"
)

// awakeStartup is how long a refused inhibitor takes to give up.
const awakeStartup = 300 * time.Millisecond

// awakeCommand is the system's tool for blocking sleep while process pid lives.
func awakeCommand(goos string, pid int) []string {
	id := strconv.Itoa(pid)
	if goos == "darwin" {
		return []string{"/usr/bin/caffeinate", "-i", "-s", "-w", id}
	}
	return []string{"systemd-inhibit", "--what=sleep:idle", "--who=boxherd", "--why=boxherd is working",
		"--mode=block", "tail", "--pid=" + id, "-f", "/dev/null"}
}

// holdAwake blocks sleep until release is called or this process exits.
func holdAwake() (release func(), err error) {
	return hold(awakeCommand(runtime.GOOS, os.Getpid()))
}

// hold runs an inhibitor command and keeps it running until release is called.
func hold(command []string) (release func(), err error) {
	cmd := exec.Command(command[0], command[1:]...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	var stderr strings.Builder
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return func() {}, core.E("awake_refused", "detail", err.Error())
	}
	done := make(chan struct{})
	go func() {
		_ = cmd.Wait() // only that it ended matters
		close(done)
	}()
	select {
	case <-done: // refused, for example by polkit
		return func() {}, core.E("awake_refused", "detail", tail(stderr.String(), 300))
	case <-time.After(awakeStartup):
	}
	return func() {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
		<-done
	}, nil
}

// checkAwake reports why sleep cannot be blocked here, or "".
func checkAwake() string {
	release, err := holdAwake()
	release()
	if err != nil {
		return core.AsError(err).Args["detail"]
	}
	return ""
}
