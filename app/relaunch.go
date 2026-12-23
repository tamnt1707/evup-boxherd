package main

import (
	"os/exec"
	"strconv"
	"syscall"
)

// relaunchScript waits, for half a minute at most, for process $1 to end and
// then opens $2 with $3. The values are arguments, never part of the script.
const relaunchScript = `n=0
while kill -0 "$1" 2>/dev/null; do
	n=$((n+1))
	[ "$n" -lt 150 ] || exit 1
	sleep 0.2
done
exec "$3" "$2"`

// startRelaunch leaves behind a process that opens bundle again once pid has
// ended.
func startRelaunch(pid int, bundle, open string) (*exec.Cmd, error) {
	cmd := exec.Command("/bin/sh", "-c", relaunchScript, "relaunch", strconv.Itoa(pid), bundle, open)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} // it outlives the app
	return cmd, cmd.Start()
}
