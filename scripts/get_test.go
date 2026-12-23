// Package scripts_test runs get.sh against a local stand-in for GitHub releases.
package scripts_test

import (
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

const program = "#!/bin/sh\necho boxherd\n"

var asset = "boxherd-" + runtime.GOOS + "-" + runtime.GOARCH

// releases serves the files of GitHub's releases address, by path below it.
func releases(t *testing.T, files map[string]string) string {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, ok := files[strings.TrimPrefix(r.URL.Path, "/")]
		if !ok {
			http.Error(w, "<html>Not Found</html>", http.StatusNotFound)
			return
		}
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(server.Close)
	return server.URL
}

func sums(content string) string {
	return fmt.Sprintf("%x  boxherd-other\n%x  %s\n", sha256.Sum256(nil), sha256.Sum256([]byte(content)), asset)
}

// release is a release of program that serves the given bytes as its binary.
func release(at, served string) map[string]string {
	return map[string]string{at + "/" + asset: served, at + "/SHA256SUMS": sums(program)}
}

// get runs the script. HOME and both install directories are temporary, so it
// can never write to this machine's own.
func get(t *testing.T, script string, env ...string) (home, output string, err error) {
	t.Helper()
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("no release for " + runtime.GOOS)
	}
	home = t.TempDir()
	cmd := exec.CommandContext(t.Context(), "/bin/sh")
	cmd.Stdin = strings.NewReader(script) // as with curl | sh
	cmd.Env = append([]string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + home,
		"BOXHERD_SYSTEM_DIR=" + filepath.Join(home, "system"),
	}, env...)
	out, err := cmd.CombinedOutput()
	return home, string(out), err
}

func script(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile("get.sh")
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func installed(t *testing.T, dir string) {
	t.Helper()
	path := filepath.Join(dir, "boxherd")
	got, err := os.ReadFile(path)
	if err != nil || string(got) != program {
		t.Fatalf("installed %q, %v", got, err)
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o755 {
		t.Errorf("mode %v, %v", info.Mode(), err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Errorf("left behind: %v", entries)
	}
}

func TestInstall(t *testing.T) {
	url := releases(t, release("latest/download", program))
	dir := filepath.Join(t.TempDir(), `my "bin" it's`)
	_, out, err := get(t, script(t), "BOXHERD_BASE_URL="+url, "BOXHERD_BIN_DIR="+dir)
	if err != nil {
		t.Fatal(err, out)
	}
	installed(t, dir)
	if !strings.Contains(out, "export PATH=") {
		t.Errorf("no PATH hint: %s", out)
	}
}

func TestInstallChoosesTheDirectory(t *testing.T) {
	url := releases(t, release("latest/download", program))
	// The system directory does not exist: the home one is used.
	home, out, err := get(t, script(t), "BOXHERD_BASE_URL="+url)
	if err != nil {
		t.Fatal(err, out)
	}
	installed(t, filepath.Join(home, ".local", "bin"))

	system := t.TempDir()
	home, out, err = get(t, script(t), "BOXHERD_BASE_URL="+url, "BOXHERD_SYSTEM_DIR="+system)
	if err != nil {
		t.Fatal(err, out)
	}
	installed(t, system)
	if _, err := os.Stat(filepath.Join(home, ".local")); err == nil {
		t.Error("also used the home directory")
	}
}

// The link the app's Settings makes is replaced, not written through.
func TestInstallOverALink(t *testing.T) {
	url := releases(t, release("latest/download", program))
	app := filepath.Join(t.TempDir(), "Boxherd")
	if err := os.WriteFile(app, []byte("app"), 0o755); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.Symlink(app, filepath.Join(dir, "boxherd")); err != nil {
		t.Fatal(err)
	}
	_, out, err := get(t, script(t), "BOXHERD_BASE_URL="+url, "BOXHERD_BIN_DIR="+dir)
	if err != nil {
		t.Fatal(err, out)
	}
	installed(t, dir)
	if b, err := os.ReadFile(app); err != nil || string(b) != "app" {
		t.Errorf("the app changed: %q %v", b, err)
	}
	if !strings.Contains(out, app) {
		t.Errorf("did not say what the link was: %s", out)
	}
}

func TestInstallAVersion(t *testing.T) {
	url := releases(t, release("download/v1.2.3", program))
	for _, version := range []string{"1.2.3", "v1.2.3"} {
		dir := t.TempDir()
		_, out, err := get(t, script(t), "BOXHERD_BASE_URL="+url, "BOXHERD_BIN_DIR="+dir, "BOXHERD_VERSION="+version)
		if err != nil {
			t.Fatal(err, out)
		}
		installed(t, dir)
	}
}

func TestNothingIsInstalled(t *testing.T) {
	cases := []struct {
		name  string
		files map[string]string
		says  string
	}{
		{"tampered", release("latest/download", program+"evil\n"), "checksum"},
		{"truncated", release("latest/download", program[:9]), "checksum"},
		{"no release, or a private repository", nil, "no release"},
		{"no binary for this machine", map[string]string{"latest/download/SHA256SUMS": sums(program)}, "no release"},
		{"not a checksum list", map[string]string{"latest/download/SHA256SUMS": "<html>", "latest/download/" + asset: program}, "does not list"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "boxherd"), []byte("old"), 0o755); err != nil {
				t.Fatal(err)
			}
			_, out, err := get(t, script(t), "BOXHERD_BASE_URL="+releases(t, tc.files), "BOXHERD_BIN_DIR="+dir)
			if err == nil || !strings.Contains(out, tc.says) || strings.Contains(out, "<html>") {
				t.Errorf("err %v, output %q", err, out)
			}
			got, _ := os.ReadFile(filepath.Join(dir, "boxherd"))
			if entries, _ := os.ReadDir(dir); string(got) != "old" || len(entries) != 1 {
				t.Errorf("directory changed: %q %v", got, entries)
			}
		})
	}
}

// A download of the script that stops part way does nothing.
func TestCutOffScript(t *testing.T) {
	url := releases(t, release("latest/download", program))
	whole := strings.TrimRight(script(t), "\n")
	last := strings.LastIndex(whole, "\n") + 1
	if !strings.HasPrefix(whole[last:], "main ") {
		t.Fatalf("the last line is %q", whole[last:])
	}
	for end := 0; end <= last+len("mai"); end += 7 {
		dir := t.TempDir()
		_, _, _ = get(t, whole[:end], "BOXHERD_BASE_URL="+url, "BOXHERD_BIN_DIR="+dir)
		if entries, _ := os.ReadDir(dir); len(entries) != 0 {
			t.Fatalf("cut at %d installed %v", end, entries)
		}
	}
}
