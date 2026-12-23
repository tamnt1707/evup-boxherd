package client

import (
	"encoding/xml"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
)

// servicePrograms find the program in the files launchAgent and systemdUnit write.
var (
	agentProgram = regexp.MustCompile(`<key>ProgramArguments</key><array><string>([^<]*)</string>`)
	unitProgram  = regexp.MustCompile(`(?m)^ExecStart="(.*)" service$`)
)

// serviceProgram is the program a service definition runs, or "".
func serviceProgram(goos, definition string) string {
	if goos == "darwin" {
		m := agentProgram.FindStringSubmatch(definition)
		if m == nil {
			return ""
		}
		var path string
		if xml.Unmarshal([]byte("<s>"+m[1]+"</s>"), &path) != nil {
			return ""
		}
		return path
	}
	if m := unitProgram.FindStringSubmatch(definition); m != nil {
		return strings.TrimSpace(m[1])
	}
	return ""
}

// RestartService restarts the background service when it runs exe, so that it
// runs what is at that path now. It reports whether it did.
func RestartService(exe string) (bool, error) {
	if !ServiceEnabled() {
		return false, nil
	}
	definition, err := os.ReadFile(ServicePath())
	if err != nil {
		return false, nil // no service
	}
	same := func(path string) string {
		if resolved, err := filepath.EvalSymlinks(path); err == nil {
			return resolved
		}
		return path
	}
	program := serviceProgram(runtime.GOOS, string(definition))
	if program == "" || same(program) != same(exe) {
		return false, nil
	}
	if runtime.GOOS == "darwin" {
		err = run("launchctl", "kickstart", "-k", fmt.Sprintf("gui/%d/%s", os.Getuid(), label))
	} else {
		err = run("systemctl", "--user", "restart", "boxherd.service")
	}
	return err == nil, err
}
