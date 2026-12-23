package update

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"boxherd/internal/core"
)

func TestNewer(t *testing.T) {
	for _, tt := range []struct {
		offered, current string
		want             bool
	}{
		{"1.2.0", "1.1.9", true},
		{"1.10.0", "1.9.0", true},
		{"2.0.0", "1.99.99", true},
		{"1.1.0", "1.1.0", false},
		{"1.0.9", "1.1.0", false},
		{"1.2.0-rc.1", "1.1.0", false},
		{"1.2.0+build", "1.1.0", false},
		{"v1.2.0", "1.1.0", false}, // the tag's v is taken off before
		{"1.2", "1.1.0", false},
		{"1.2.0.1", "1.1.0", false},
		{"9999999999999999999.0.0", "1.1.0", false},
		{"1.2.0", "dev", false},
		{"../../etc", "1.1.0", false},
	} {
		if got := Newer(tt.offered, tt.current); got != tt.want {
			t.Errorf("Newer(%q, %q) = %v", tt.offered, tt.current, got)
		}
	}
}

// release is a fake GitHub release served over loopback.
type release struct {
	tag    string
	assets map[string]string
	sums   string // overrides the computed SHA256SUMS
	extra  func(w http.ResponseWriter, r *http.Request) bool
	server *httptest.Server
	asked  []string
}

func newRelease(t *testing.T) *release {
	r := &release{tag: "v1.2.0", assets: map[string]string{}}
	r.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		r.asked = append(r.asked, req.URL.Path)
		if r.extra != nil && r.extra(w, req) {
			return
		}
		if req.URL.Path == "/repos/"+Repo+"/releases/latest" {
			fmt.Fprintf(w, `{"tag_name":%q,"draft":false,"prerelease":false,"html_url":"https://evil.example/"}`, r.tag)
			return
		}
		name, ok := strings.CutPrefix(req.URL.Path, "/"+Repo+"/releases/download/"+r.tag+"/")
		switch {
		case !ok:
			http.NotFound(w, req)
		case name == "SHA256SUMS" && r.sums != "":
			fmt.Fprint(w, r.sums)
		case name == "SHA256SUMS":
			for n, body := range r.assets {
				fmt.Fprintf(w, "%x  %s\n", sha256.Sum256([]byte(body)), n)
			}
		case r.assets[name] != "":
			fmt.Fprint(w, r.assets[name])
		default:
			http.NotFound(w, req)
		}
	}))
	t.Cleanup(r.server.Close)
	return r
}

func (r *release) client() *Client {
	c := New()
	c.API, c.Web = r.server.URL, r.server.URL
	c.Current, c.GOOS, c.GOARCH = "1.1.0", "linux", "arm64"
	c.Service = func(string) (bool, error) { return false, nil }
	return c
}

// program is a stand-in for a boxherd binary that reports its version.
func program(version string) string {
	return "#!/bin/sh\necho '{\"version\": \"" + version + "\"}'\n"
}

func code(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil || core.AsError(err).Code != want {
		t.Errorf("error = %v, want %s", err, want)
	}
}

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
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

// entries lists a directory, to show that nothing was left in it.
func entries(t *testing.T, dir string) []string {
	t.Helper()
	list, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range list {
		names = append(names, e.Name())
	}
	return names
}

func tempDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestLatest(t *testing.T) {
	r := newRelease(t)
	got, err := r.client().Latest(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	// The link to the notes is built here, not taken from the answer.
	want := Release{Version: "1.2.0", Notes: r.server.URL + "/" + Repo + "/releases/tag/v1.2.0"}
	if got != want {
		t.Errorf("Latest = %+v, want %+v", got, want)
	}
}

func TestLatestFailures(t *testing.T) {
	for name, answer := range map[string]func(http.ResponseWriter){
		"private":    func(w http.ResponseWriter) { w.WriteHeader(http.StatusNotFound) },
		"not json":   func(w http.ResponseWriter) { fmt.Fprint(w, "<html>") },
		"bad tag":    func(w http.ResponseWriter) { fmt.Fprint(w, `{"tag_name":"v1.2.0/../.."}`) },
		"prerelease": func(w http.ResponseWriter) { fmt.Fprint(w, `{"tag_name":"v1.2.0","prerelease":true}`) },
		"huge": func(w http.ResponseWriter) {
			fmt.Fprint(w, `{"tag_name":"v1.2.0","body":"`+strings.Repeat("a", 2<<20)+`"}`)
		},
	} {
		r := newRelease(t)
		r.extra = func(w http.ResponseWriter, _ *http.Request) bool { answer(w); return true }
		_, err := r.client().Latest(context.Background())
		if err == nil || core.AsError(err).Code != "update_check_failed" {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestRedirects(t *testing.T) {
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		t.Error("followed a redirect to another host")
		fmt.Fprint(w, "x")
	}))
	defer other.Close()
	r := newRelease(t)
	r.extra = func(w http.ResponseWriter, req *http.Request) bool {
		http.Redirect(w, req, other.URL+req.URL.Path, http.StatusFound)
		return true
	}
	c := r.client()
	_, err := c.Latest(context.Background())
	code(t, err, "update_check_failed")

	for url, want := range map[string]bool{
		"https://github.com/a":                               true,
		"https://objects.githubusercontent.com/a":            true,
		"https://release-assets.githubusercontent.com/a?s=1": true,
		"https://api.github.com/a":                           true,
		"http://github.com/a":                                false,
		"https://github.com.evil.example/a":                  false,
		"https://raw.githubusercontent.com/a":                false,
		"https://user@github.com/a":                          false,
		"file:///etc/passwd":                                 false,
		"http://127.0.0.1:1/a":                               false,
	} {
		req, err := http.NewRequest(http.MethodGet, url, nil)
		if err != nil {
			t.Fatal(err)
		}
		if got := New().allowed(req.URL); got != want {
			t.Errorf("allowed(%s) = %v", url, got)
		}
	}
}

func TestBuild(t *testing.T) {
	for v, want := range map[string]string{
		"1.2.0": "", "0.0.0-dev": Development, "0.2.0-3-gabc-dev": Development,
		"0.2.0-rc.1": Unknown, "": Unknown, "abc": Unknown,
	} {
		if got := Build(v); got != want {
			t.Errorf("Build(%q) = %q, want %q", v, got, want)
		}
	}
}

// commandInstall is an installed command and a release that has a newer one.
func commandInstall(t *testing.T) (*release, *Client, string) {
	t.Helper()
	r := newRelease(t)
	r.assets["boxherd-linux-arm64"] = program("1.2.0")
	c := r.client()
	bin := filepath.Join(tempDir(t), "boxherd")
	write(t, bin, program("1.1.0"))
	c.Exe = func() (string, error) { return bin, nil }
	return r, c, bin
}

func install(c *Client) (Result, error) {
	target, err := c.Target()
	if err != nil {
		return Result{}, err
	}
	return c.Install(context.Background(), Release{Version: "1.2.0"}, target, nil)
}

func TestInstallCommand(t *testing.T) {
	_, c, bin := commandInstall(t)
	var restarted string
	c.Service = func(path string) (bool, error) { restarted = path; return true, nil }
	result, err := install(c)
	if err != nil {
		t.Fatal(err)
	}
	if !result.Installed || !result.ServiceRestarted || restarted != bin {
		t.Errorf("result %+v, restarted %q", result, restarted)
	}
	if read(t, bin) != program("1.2.0") {
		t.Error("the program was not replaced")
	}
	if info, err := os.Stat(bin); err != nil || info.Mode().Perm() != 0o755 {
		t.Errorf("mode: %v %v", info.Mode(), err)
	}
	if got := entries(t, filepath.Dir(bin)); !slices.Equal(got, []string{"boxherd"}) {
		t.Errorf("left %q", got)
	}
}

// A link to the command stays a link; the file it names is replaced.
func TestInstallThroughALink(t *testing.T) {
	_, c, bin := commandInstall(t)
	link := filepath.Join(tempDir(t), "boxherd")
	if err := os.Symlink(bin, link); err != nil {
		t.Fatal(err)
	}
	c.Exe = func() (string, error) { return link, nil }
	if _, err := install(c); err != nil {
		t.Fatal(err)
	}
	if got, err := os.Readlink(link); err != nil || got != bin || read(t, bin) != program("1.2.0") {
		t.Errorf("link %q %v", got, err)
	}
}

// Whatever fails, the old program stays and nothing is left beside it.
func TestInstallFailures(t *testing.T) {
	for _, tt := range []struct {
		name, want string
		damage     func(*release, *Client)
	}{
		{"checksum", "update_checksum", func(r *release, _ *Client) {
			r.sums = strings.Repeat("0", 64) + "  boxherd-linux-arm64\n"
		}},
		{"not listed", "update_missing_asset", func(r *release, _ *Client) {
			r.sums = strings.Repeat("0", 64) + "  boxherd-linux-amd64\n"
		}},
		{"listed twice", "update_missing_asset", func(r *release, _ *Client) {
			line := strings.Repeat("0", 64) + "  boxherd-linux-arm64\n"
			r.sums = line + line
		}},
		{"missing", "update_download_failed", func(r *release, _ *Client) {
			r.sums = strings.Repeat("0", 64) + "  boxherd-linux-arm64\n"
			delete(r.assets, "boxherd-linux-arm64")
		}},
		{"too big", "update_download_failed", func(_ *release, c *Client) { c.MaxAsset = 8 }},
		{"cut off", "update_download_failed", func(r *release, _ *Client) {
			r.extra = func(w http.ResponseWriter, req *http.Request) bool {
				if !strings.HasSuffix(req.URL.Path, "arm64") {
					return false
				}
				w.Header().Set("Content-Length", "1000")
				fmt.Fprint(w, "#!/bin/sh\n")
				return true
			}
		}},
		{"does not run", "update_invalid", func(r *release, _ *Client) {
			r.assets["boxherd-linux-arm64"] = "#!/bin/sh\nexit 1\n"
		}},
		{"another version", "update_invalid", func(r *release, _ *Client) {
			r.assets["boxherd-linux-arm64"] = program("1.0.0")
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r, c, bin := commandInstall(t)
			tt.damage(r, c)
			_, err := install(c)
			code(t, err, tt.want)
			if read(t, bin) != program("1.1.0") {
				t.Error("the old program changed")
			}
			if got := entries(t, filepath.Dir(bin)); !slices.Equal(got, []string{"boxherd"}) {
				t.Errorf("left %q", got)
			}
		})
	}
}

func TestInstallCancelled(t *testing.T) {
	_, c, bin := commandInstall(t)
	target, err := c.Target()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = c.Install(ctx, Release{Version: "1.2.0"}, target, nil)
	code(t, err, "update_download_failed")
	if read(t, bin) != program("1.1.0") {
		t.Error("the old program changed")
	}
}

// What is installed may be newer than the process that asks: after an update
// that was not followed by a restart, or an install script.
func TestInstallNeverDowngrades(t *testing.T) {
	for _, installed := range []string{"1.2.0", "1.3.0"} {
		r, c, bin := commandInstall(t)
		write(t, bin, program(installed))
		result, err := install(c)
		if err != nil || result.Installed || read(t, bin) != program(installed) {
			t.Errorf("%s: %+v %v", installed, result, err)
		}
		if len(r.asked) != 0 {
			t.Errorf("%s: downloaded %q", installed, r.asked)
		}
	}
	_, c, _ := commandInstall(t)
	c.Current = "1.2.0"
	result, err := install(c)
	if err != nil || result.Installed {
		t.Errorf("same version: %+v %v", result, err)
	}
}

func TestOneUpdateAtATime(t *testing.T) {
	_, c, bin := commandInstall(t)
	unlock, err := lock(filepath.Dir(bin))
	if err != nil {
		t.Fatal(err)
	}
	_, err = install(c)
	code(t, err, "update_busy")
	unlock()
	if _, err := install(c); err != nil {
		t.Fatal(err)
	}
}

func TestTargetRefusals(t *testing.T) {
	c := New()
	c.GOOS = "darwin"
	c.ReadOnly = func(path string) bool { return strings.HasPrefix(path, "/mnt/image/") }
	for path, want := range map[string]string{
		"/mnt/image/Boxherd.app/Contents/MacOS/Boxherd":                        "update_disk_image",
		"/private/var/folders/x/AppTranslocation/y/d/Boxherd.app/C/MacOS/B":    "update_translocated",
		"/private/var/x/AppTranslocation/y/d/Boxherd.app/Contents/MacOS/Boxhe": "update_translocated",
	} {
		c.Exe = func() (string, error) { return path, nil }
		_, err := c.Target()
		code(t, err, want)
	}
	// A disk that can be written to is not an image because of where it is.
	c.Exe = func() (string, error) { return "/Volumes/Disk/Boxherd.app/Contents/MacOS/Boxherd", nil }
	_, err := c.Target()
	code(t, err, "update_not_writable") // there is no such folder
}

// What is on disk may be a build of the person's own.
func TestInstallLeavesADevelopmentBuild(t *testing.T) {
	for _, installed := range []string{"0.0.0-dev", "1.2.0-rc.1"} {
		m := newMac(t)
		bundle(t, m.app, BundleID, installed)
		_, err := install(m.client)
		code(t, err, "update_dev_build")
		if m.version(t) != program(installed) || len(m.release.asked) != 0 {
			t.Errorf("%s: replaced, or downloaded %q", installed, m.release.asked)
		}
	}
}

func TestInstallNeedsANewEnoughMacOS(t *testing.T) {
	for _, tt := range []struct {
		needs, has string
		ok         bool
	}{
		{"15.0", "14.7.2", false},
		{"14.10", "14.9", false},
		{"15.0", "nonsense", false},
		{"15.0", "15.0", true},
		{"13.0", "26.3", true},
		{"15", "15.0.1", true},
	} {
		m := newMac(t)
		m.macOS = tt.has
		write(t, filepath.Join(m.volume, "Boxherd.app", "Contents", "Info.plist"), strings.Replace(plist(BundleID, "1.2.0"),
			"<dict>", "<dict><key>LSMinimumSystemVersion</key><string>"+tt.needs+"</string>", 1))
		_, err := install(m.client)
		if tt.ok {
			if err != nil {
				t.Errorf("%+v: %v", tt, err)
			}
			continue
		}
		code(t, err, "update_invalid")
		if err != nil && !strings.Contains(core.AsError(err).Args["detail"], tt.needs) {
			t.Errorf("%+v: %v", tt, err)
		}
		if m.version(t) != program("1.1.0") {
			t.Errorf("%+v: the old app changed", tt)
		}
	}
}

// A swap that fails without having moved the old app leaves nothing behind.
func TestInstallWhenTheAppIsTakenAway(t *testing.T) {
	m := newMac(t)
	inner := m.client.Run
	m.client.Run = func(ctx context.Context, name string, args ...string) ([]byte, error) {
		if filepath.Base(name) == "codesign" {
			if err := os.RemoveAll(m.app); err != nil {
				t.Fatal(err)
			}
		}
		return inner(ctx, name, args...)
	}
	_, err := install(m.client)
	code(t, err, "update_failed")
	if err != nil && strings.Contains(core.AsError(err).Args["detail"], "the app is left in") {
		t.Errorf("points at an app that is not there: %v", err)
	}
	if got := entries(t, filepath.Dir(m.app)); len(got) != 0 {
		t.Errorf("left %q", got)
	}
}

func TestTargetNotWritable(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root writes anywhere")
	}
	_, c, bin := commandInstall(t)
	if err := os.Chmod(filepath.Dir(bin), 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(filepath.Dir(bin), 0o755) })
	target, err := c.Target()
	code(t, err, "update_not_writable")
	if !strings.Contains(core.AsError(err).Args["command"], "scripts/get.sh") || target.Path != bin {
		t.Errorf("%v %+v", err, target)
	}
}

func plist(id, version string) string {
	return `<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict>
	<key>CFBundleIdentifier</key>
	<string>` + id + `</string>
	<key>CFBundleShortVersionString</key>
	<string>` + version + `</string>
	<key>NSAppTransportSecurity</key>
	<dict><key>CFBundleIdentifier</key><string>nested</string></dict>
</dict></plist>
`
}

func bundle(t *testing.T, path, id, version string) {
	t.Helper()
	write(t, filepath.Join(path, "Contents", "Info.plist"), plist(id, version))
	write(t, filepath.Join(path, "Contents", "MacOS", "Boxherd"), program(version))
}

type mac struct {
	release *release
	client  *Client
	app     string // the installed bundle
	volume  string // what the disk image holds
	calls   []string
	fail    map[string]bool // tool name, or "attach"
	macOS   string
}

func newMac(t *testing.T) *mac {
	t.Helper()
	m := &mac{release: newRelease(t), fail: map[string]bool{}, macOS: "14.5"}
	m.release.assets["Boxherd-1.2.0-arm64.dmg"] = "the disk image"
	m.client = m.release.client()
	m.client.GOOS = "darwin"
	root := tempDir(t)
	m.app = filepath.Join(root, "Applications", "Boxherd.app")
	m.volume = filepath.Join(root, "volume")
	bundle(t, m.app, BundleID, "1.1.0")
	bundle(t, filepath.Join(m.volume, "Boxherd.app"), BundleID, "1.2.0")
	m.client.Exe = func() (string, error) { return filepath.Join(m.app, "Contents", "MacOS", "Boxherd"), nil }
	m.client.Run = func(ctx context.Context, name string, args ...string) ([]byte, error) {
		tool := filepath.Base(name)
		m.calls = append(m.calls, tool+" "+strings.Join(args, " "))
		if m.fail[tool] || tool == "hdiutil" && m.fail[args[0]] {
			return nil, errors.New(tool + " failed")
		}
		switch tool {
		case "hdiutil":
			if args[0] == "attach" {
				mount := args[slices.Index(args, "-mountpoint")+1]
				return exec.CommandContext(ctx, "cp", "-Rp", m.volume+"/.", mount).CombinedOutput()
			}
			return nil, nil
		case "ditto":
			return exec.CommandContext(ctx, "cp", "-Rp", args[0], args[1]).CombinedOutput()
		case "codesign":
			return nil, nil
		case "sw_vers":
			return []byte(m.macOS + "\n"), nil
		}
		return run(ctx, name, args...)
	}
	return m
}

func (m *mac) version(t *testing.T) string {
	t.Helper()
	return read(t, filepath.Join(m.app, "Contents", "MacOS", "Boxherd"))
}

func (m *mac) used(prefix string) bool {
	return slices.ContainsFunc(m.calls, func(c string) bool { return strings.HasPrefix(c, prefix) })
}

func TestInstallApp(t *testing.T) {
	m := newMac(t)
	var stages []string
	target, err := m.client.Target()
	if err != nil {
		t.Fatal(err)
	}
	if target.Kind != App || target.Path != m.app {
		t.Fatalf("target %+v", target)
	}
	result, err := m.client.Install(context.Background(), Release{Version: "1.2.0"}, target,
		func(s string) { stages = append(stages, s) })
	if err != nil || !result.Installed {
		t.Fatalf("%+v %v", result, err)
	}
	if m.version(t) != program("1.2.0") {
		t.Error("the app was not replaced")
	}
	if got := entries(t, filepath.Dir(m.app)); !slices.Equal(got, []string{"Boxherd.app"}) {
		t.Errorf("left %q", got)
	}
	if !m.used("hdiutil detach") || !m.used("codesign --verify") {
		t.Errorf("calls %q", m.calls)
	}
	if want := []string{"downloading", "verifying", "installing"}; !slices.Equal(stages, want) {
		t.Errorf("stages %q", stages)
	}
}

func TestInstallAppFailures(t *testing.T) {
	staged := func(t *testing.T, m *mac, id, version string) {
		bundle(t, filepath.Join(m.volume, "Boxherd.app"), id, version)
	}
	for _, tt := range []struct {
		name, want string
		damage     func(*testing.T, *mac)
	}{
		{"checksum", "update_checksum", func(_ *testing.T, m *mac) {
			m.release.sums = strings.Repeat("0", 64) + "  Boxherd-1.2.0-arm64.dmg\n"
		}},
		{"wrong architecture only", "update_missing_asset", func(_ *testing.T, m *mac) { m.client.GOARCH = "amd64" }},
		{"attach", "update_failed", func(_ *testing.T, m *mac) { m.fail["attach"] = true }},
		{"empty image", "update_invalid", func(t *testing.T, m *mac) {
			if err := os.Rename(filepath.Join(m.volume, "Boxherd.app"), filepath.Join(m.volume, "Other.app")); err != nil {
				t.Fatal(err)
			}
		}},
		{"copy, as on a full disk", "update_failed", func(_ *testing.T, m *mac) { m.fail["ditto"] = true }},
		{"signature", "update_invalid", func(_ *testing.T, m *mac) { m.fail["codesign"] = true }},
		{"another app", "update_invalid", func(t *testing.T, m *mac) { staged(t, m, "com.example.other", "1.2.0") }},
		{"another version", "update_invalid", func(t *testing.T, m *mac) { staged(t, m, BundleID, "1.1.5") }},
		{"does not run", "update_invalid", func(t *testing.T, m *mac) {
			write(t, filepath.Join(m.volume, "Boxherd.app", "Contents", "MacOS", "Boxherd"), "#!/bin/sh\nexit 1\n")
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m := newMac(t)
			tt.damage(t, m)
			_, err := install(m.client)
			code(t, err, tt.want)
			if m.version(t) != program("1.1.0") {
				t.Error("the old app changed")
			}
			if got := entries(t, filepath.Dir(m.app)); !slices.Equal(got, []string{"Boxherd.app"}) {
				t.Errorf("left %q", got)
			}
			if m.used("hdiutil attach") && !m.fail["attach"] && !m.used("hdiutil detach") {
				t.Errorf("the image stays attached: %q", m.calls)
			}
		})
	}
}

// Without an atomic exchange the old app is moved away first and put back if
// the new one cannot take its place.
func TestSwapByRenaming(t *testing.T) {
	dir := tempDir(t)
	stage, target := filepath.Join(dir, "stage"), filepath.Join(dir, "app")
	write(t, filepath.Join(target, "v"), "old")
	write(t, filepath.Join(stage, "new", "v"), "new")
	if err := renameSwap(filepath.Join(stage, "new"), target, filepath.Join(stage, "old")); err != nil {
		t.Fatal(err)
	}
	if read(t, filepath.Join(target, "v")) != "new" {
		t.Error("not swapped")
	}
	err := renameSwap(filepath.Join(stage, "gone"), target, filepath.Join(stage, "older"))
	if err == nil || read(t, filepath.Join(target, "v")) != "new" {
		t.Errorf("err %v, the app is gone", err)
	}
}

func TestSwap(t *testing.T) {
	dir := tempDir(t)
	a, b := filepath.Join(dir, "a"), filepath.Join(dir, "b")
	write(t, filepath.Join(a, "v"), "a")
	write(t, filepath.Join(b, "v"), "b")
	if err := swap(a, b, filepath.Join(dir, "old")); err != nil {
		t.Fatal(err)
	}
	if read(t, filepath.Join(b, "v")) != "a" {
		t.Error("not swapped")
	}
	if runtime.GOOS == "darwin" && read(t, filepath.Join(a, "v")) != "b" {
		t.Error("not exchanged in one step")
	}
}
