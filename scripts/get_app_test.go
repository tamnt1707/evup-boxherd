package scripts_test

import (
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const image = "the disk image"

// fakes stand in for the macOS tools, so that nothing is mounted or installed
// for real and the script's tests also run on Linux.
var fakes = map[string]string{
	"uname": `case $1 in -s) echo "${FAKE_OS:-Darwin}" ;; -m) echo "${FAKE_ARCH:-arm64}" ;; esac`,
	// Attaching "mounts" a volume by filling the mount point, detaching empties it.
	"hdiutil": `echo "$*" >>"$FAKE_LOG"
case $1 in
attach)
	[ -z "${FAKE_ATTACH_FAILS:-}" ] || exit 1
	while [ $# -gt 0 ]; do
		if [ "$1" = -mountpoint ]; then cp -Rp "$FAKE_VOLUME/." "$2"; fi
		shift
	done ;;
detach) rm -rf "$2"/* ;;
esac`,
	"ditto":  `[ -z "${FAKE_DITTO_FAILS:-}" ] || { mkdir "$2"; exit 1; }; cp -Rp "$1" "$2"`,
	"pgrep":  `[ -n "${FAKE_RUNNING:-}" ]`,
	"sysctl": `[ -n "${FAKE_ROSETTA:-}" ] && echo 1`,
	// Fails only the move of the new app into its place.
	"mv": `case $1 in */new.app) [ -z "${FAKE_SWAP_FAILS:-}" ] || exit 1 ;; esac; exec /bin/mv "$@"`,
}

type mac struct {
	home, system, log string
	env               []string
}

func newMac(t *testing.T) mac {
	t.Helper()
	root := t.TempDir()
	bin, volume := filepath.Join(root, "bin"), filepath.Join(root, "volume")
	m := mac{home: filepath.Join(root, "home"), system: filepath.Join(root, `system "Applications"`), log: filepath.Join(root, "log")}
	for name, body := range fakes {
		write(t, filepath.Join(bin, name), "#!/bin/sh\n"+body+"\n")
	}
	write(t, filepath.Join(volume, "Boxherd.app", "Contents", "MacOS", "Boxherd"), "new")
	for _, dir := range []string{m.home, m.system} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	m.env = []string{
		"PATH=" + bin + string(os.PathListSeparator) + os.Getenv("PATH"),
		"HOME=" + m.home,
		"BOXHERD_SYSTEM_APP_DIR=" + m.system,
		"FAKE_VOLUME=" + volume,
		"FAKE_LOG=" + m.log,
	}
	return m
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
		t.Fatal(err)
	}
}

func appScript(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile("get-app.sh")
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func (m mac) run(t *testing.T, script string, env ...string) (string, error) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "/bin/sh")
	cmd.Stdin = strings.NewReader(script) // as with curl | sh
	cmd.Env = append(append([]string{}, m.env...), env...)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// appRelease is a release at the given path whose disk images have the given bytes.
func appRelease(at, served string) map[string]string {
	files := map[string]string{}
	list := fmt.Sprintf("%x  boxherd-darwin-arm64\n", sha256.Sum256(nil))
	for _, arch := range []string{"arm64", "amd64"} {
		name := "Boxherd-1.2.3-" + arch + ".dmg"
		list += fmt.Sprintf("%x  %s\n", sha256.Sum256([]byte(image+arch)), name)
		files[at+"/"+name] = served + arch
	}
	files[at+"/SHA256SUMS"] = list
	return files
}

// holds checks that dir has the app with the given program and nothing else.
func holds(t *testing.T, dir, program string) {
	t.Helper()
	got, err := os.ReadFile(filepath.Join(dir, "Boxherd.app", "Contents", "MacOS", "Boxherd"))
	if err != nil || string(got) != program {
		t.Errorf("the app holds %q, %v", got, err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Errorf("left behind: %v", entries)
	}
}

func (m mac) calls(t *testing.T) string {
	t.Helper()
	b, _ := os.ReadFile(m.log)
	return string(b)
}

func TestInstallApp(t *testing.T) {
	url := releases(t, appRelease("latest/download", image))
	for _, tc := range []struct {
		name, asset string
		env         []string
	}{
		{"Apple silicon", "arm64", nil},
		{"Intel", "amd64", []string{"FAKE_ARCH=x86_64"}},
		{"Rosetta", "arm64", []string{"FAKE_ARCH=x86_64", "FAKE_ROSETTA=1"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := newMac(t)
			out, err := m.run(t, appScript(t), append(tc.env, "BOXHERD_BASE_URL="+url)...)
			if err != nil {
				t.Fatal(err, out)
			}
			holds(t, m.system, "new")
			if !strings.Contains(out, "Boxherd-1.2.3-"+tc.asset+".dmg") {
				t.Errorf("output %q", out)
			}
			if log := m.calls(t); !strings.Contains(log, "attach ") || !strings.Contains(log, "detach ") {
				t.Errorf("calls %q", log)
			}
		})
	}
}

func TestInstallAppChoosesTheDirectory(t *testing.T) {
	url := "BOXHERD_BASE_URL=" + releases(t, appRelease("latest/download", image))

	m := newMac(t)
	if err := os.Remove(m.system); err != nil { // as when it is not writable
		t.Fatal(err)
	}
	if out, err := m.run(t, appScript(t), url); err != nil {
		t.Fatal(err, out)
	}
	holds(t, filepath.Join(m.home, "Applications"), "new")

	m = newMac(t)
	dir := filepath.Join(t.TempDir(), "my apps")
	if out, err := m.run(t, appScript(t), url, "BOXHERD_APP_DIR="+dir); err != nil {
		t.Fatal(err, out)
	}
	holds(t, dir, "new")
	if entries, _ := os.ReadDir(m.system); len(entries) != 0 {
		t.Errorf("also used the system directory: %v", entries)
	}
}

func TestInstallAppAVersion(t *testing.T) {
	url := releases(t, appRelease("download/v1.2.3", image))
	for _, version := range []string{"1.2.3", "v1.2.3"} {
		m := newMac(t)
		if out, err := m.run(t, appScript(t), "BOXHERD_BASE_URL="+url, "BOXHERD_VERSION="+version); err != nil {
			t.Fatal(err, out)
		}
		holds(t, m.system, "new")
	}
}

func TestReplaceApp(t *testing.T) {
	url := releases(t, appRelease("latest/download", image))
	m := newMac(t)
	stale := filepath.Join(m.system, "Boxherd.app", "Contents", "stale")
	write(t, stale, "old")
	if out, err := m.run(t, appScript(t), "BOXHERD_BASE_URL="+url); err != nil {
		t.Fatal(err, out)
	}
	holds(t, m.system, "new")
	if _, err := os.Stat(stale); err == nil {
		t.Error("merged into the old app")
	}
}

func TestAppIsNotInstalled(t *testing.T) {
	good := appRelease("latest/download", image)
	for _, tc := range []struct {
		name  string
		files map[string]string
		env   []string
		says  string
	}{
		{"tampered", appRelease("latest/download", image+"evil"), nil, "checksum"},
		{"no release, or a private repository", nil, nil, "no release"},
		{"no app in the release", map[string]string{"latest/download/SHA256SUMS": sums(program)}, nil, "does not list"},
		{"image missing", map[string]string{"latest/download/SHA256SUMS": good["latest/download/SHA256SUMS"]}, nil, "could not download"},
		{"image does not open", good, []string{"FAKE_ATTACH_FAILS=1"}, "could not open"},
		{"image without the app", good, []string{"FAKE_VOLUME=/nonexistent/."}, "holds no Boxherd.app"},
		{"copy fails", good, []string{"FAKE_DITTO_FAILS=1"}, "could not copy"},
		{"swap fails", good, []string{"FAKE_SWAP_FAILS=1"}, "could not put"},
		{"running", good, []string{"FAKE_RUNNING=1"}, "Quit it"},
		{"not a Mac", good, []string{"FAKE_OS=Linux"}, "macOS only"},
		{"unknown architecture", good, []string{"FAKE_ARCH=ppc"}, "no release"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := newMac(t)
			write(t, filepath.Join(m.system, "Boxherd.app", "Contents", "MacOS", "Boxherd"), "old")
			out, err := m.run(t, appScript(t), append(tc.env, "BOXHERD_BASE_URL="+releases(t, tc.files))...)
			if err == nil || !strings.Contains(out, tc.says) {
				t.Errorf("err %v, output %q", err, out)
			}
			holds(t, m.system, "old")
			log := m.calls(t)
			if strings.Contains(log, "attach ") && !strings.Contains(log, "detach ") {
				t.Errorf("left attached: %q", log)
			}
		})
	}
}

// A download of the script that stops part way does nothing.
func TestCutOffAppScript(t *testing.T) {
	url := releases(t, appRelease("latest/download", image))
	whole := strings.TrimRight(appScript(t), "\n")
	last := strings.LastIndex(whole, "\n") + 1
	if !strings.HasPrefix(whole[last:], "main ") {
		t.Fatalf("the last line is %q", whole[last:])
	}
	m := newMac(t)
	for end := 0; end <= last+len("mai"); end += 11 {
		_, _ = m.run(t, whole[:end], "BOXHERD_BASE_URL="+url)
		if entries, _ := os.ReadDir(m.system); len(entries) != 0 {
			t.Fatalf("cut at %d installed %v", end, entries)
		}
	}
}
