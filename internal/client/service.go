package client

import (
	"context"
	"encoding/xml"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"boxherd/internal/core"
)

const label = "dev.boxherd.agent"

// ServicePath is the file that registers the background service.
func ServicePath() string {
	if runtime.GOOS == "darwin" {
		return filepath.Join(core.UserHome(), "Library", "LaunchAgents", label+".plist")
	}
	return filepath.Join(core.UserHome(), ".config", "systemd", "user", "boxherd.service")
}

// ServiceEnabled is false when BOXHERD_NO_SERVICE is set, which leaves the
// system's service manager alone: for tests and for machines that run
// `boxherd service` some other way.
func ServiceEnabled() bool { return os.Getenv("BOXHERD_NO_SERVICE") == "" }

// launchAgent renders the macOS service definition. home is empty unless the
// state directory was moved.
func launchAgent(exe, home string) string {
	escape := func(s string) string {
		var b strings.Builder
		_ = xml.EscapeText(&b, []byte(s)) // writing to a Builder cannot fail
		return b.String()
	}
	env := ""
	if home != "" {
		env = fmt.Sprintf("\n  <key>EnvironmentVariables</key><dict><key>BOXHERD_HOME</key><string>%s</string></dict>", escape(home))
	}
	return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
  <key>Label</key><string>%s</string>
  <key>ProgramArguments</key><array><string>%s</string><string>service</string></array>
  <key>RunAtLoad</key><true/>
  <key>KeepAlive</key><true/>%s
</dict></plist>
`, label, escape(exe), env)
}

// systemdUnit renders the Linux service definition.
func systemdUnit(exe, home string) string {
	env := ""
	if home != "" {
		env = fmt.Sprintf("Environment=\"BOXHERD_HOME=%s\"\n", home)
	}
	return fmt.Sprintf("[Unit]\nDescription=boxherd client service\n\n[Service]\n%sExecStart=\"%s\" service\nRestart=always\nRestartSec=5\n\n[Install]\nWantedBy=default.target\n", env, exe)
}

func run(name string, args ...string) error {
	if out, err := exec.Command(name, args...).CombinedOutput(); err != nil {
		return core.E("service_failed", "detail", tail(err.Error()+" "+string(out), 300))
	}
	return nil
}

// InstallService registers and starts the background service.
func InstallService() error {
	if !ServiceEnabled() {
		return nil
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	home := os.Getenv("BOXHERD_HOME")
	if runtime.GOOS == "darwin" {
		if err := core.WriteFile(ServicePath(), []byte(launchAgent(exe, home)), 0o644); err != nil {
			return err
		}
		domain := fmt.Sprintf("gui/%d", os.Getuid())
		_ = run("launchctl", "bootout", domain+"/"+label) // fails when not loaded
		return run("launchctl", "bootstrap", domain, ServicePath())
	}
	return installSystemd(exe, home)
}

// installSystemd registers the systemd user service. A linger_failed error
// means that it runs, but only while the user is logged in.
func installSystemd(exe, home string) error {
	if err := core.WriteFile(ServicePath(), []byte(systemdUnit(exe, home)), 0o644); err != nil {
		return err
	}
	// Linger keeps user services running with nobody logged in.
	linger := run("loginctl", "enable-linger")
	for _, args := range [][]string{{"daemon-reload"}, {"enable", "boxherd.service"}, {"restart", "boxherd.service"}} {
		if err := run("systemctl", append([]string{"--user"}, args...)...); err != nil {
			return err
		}
	}
	if linger != nil {
		return core.E("linger_failed", "detail", core.AsError(linger).Args["detail"])
	}
	return nil
}

// RemoveService stops and unregisters the background service.
func RemoveService() {
	if !ServiceEnabled() {
		return
	}
	// Both fail when the service is not there, which is the wanted outcome.
	if runtime.GOOS == "darwin" {
		_ = run("launchctl", "bootout", fmt.Sprintf("gui/%d/%s", os.Getuid(), label))
	} else {
		_ = run("systemctl", "--user", "disable", "--now", "boxherd.service")
	}
	_ = os.Remove(ServicePath())
}

type heartbeat struct {
	Time       time.Time `json:"time"`
	AwakeError string    `json:"awake_error,omitempty"`
}

// serviceInterval is how often the service writes its heartbeat.
const serviceInterval = 3 * time.Second

// keeper holds the wake lock for as long as the keep-awake mode asks for it.
type keeper struct {
	hold    func() (release func(), err error)
	release func()
	problem string
	retry   time.Time
}

func (k *keeper) update(mode string, busy bool) {
	want := mode == "always" || mode == "jobs" && busy
	switch {
	case want && k.release == nil && time.Now().After(k.retry):
		release, err := k.hold()
		if err != nil { // try again later: a polkit rule may have been added
			k.problem, k.retry = core.AsError(err).Args["detail"], time.Now().Add(time.Minute)
			return
		}
		k.release, k.problem = release, ""
	case !want:
		k.stop()
	}
}

func (k *keeper) stop() {
	if k.release != nil {
		k.release()
		k.release = nil
	}
}

// Service writes a heartbeat and keeps the machine awake until ctx ends. A
// second instance returns at once.
func Service(ctx context.Context) error {
	lock, ok := tryLock(core.Path("service.lock"))
	if !ok {
		return nil
	}
	defer lock.Close()
	k := &keeper{hold: holdAwake}
	defer k.stop()
	for {
		k.update(core.LoadConfig().Awake, len(runningJobs()) > 0)
		if err := core.WriteJSON(core.Path("heartbeat.json"), heartbeat{Time: time.Now().UTC(), AwakeError: k.problem}); err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(serviceInterval):
		}
	}
}
