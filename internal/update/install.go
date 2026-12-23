package update

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"boxherd/internal/core"
)

// BundleID names the Mac app; app/Info.plist says the same.
const BundleID = "cloud.evup.boxherd"

// What an update replaces.
const (
	App     = "app"     // the Mac app, Boxherd.app
	Command = "command" // the boxherd program by itself
)

// Target is what an update replaces.
type Target struct {
	Kind string
	Path string // the bundle, or the program
}

// binary is the program inside the target.
func (t Target) binary() string {
	if t.Kind == App {
		return filepath.Join(t.Path, "Contents", "MacOS", "Boxherd")
	}
	return t.Path
}

const scripts = "curl -fsSL https://raw.githubusercontent.com/" + Repo + "/main/scripts/"

// installCommand is what to run when this program cannot replace itself.
func installCommand(kind string) string {
	if kind == App {
		return scripts + "get-app.sh | sh"
	}
	return scripts + "get.sh | sh"
}

// Target finds what runs now. The error says why it cannot be replaced; the
// target is set whenever it is known.
func (c *Client) Target() (Target, error) {
	exe, err := c.Exe()
	if err != nil {
		return Target{}, core.E("update_failed", "detail", err.Error())
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	t := Target{Kind: Command, Path: exe}
	if c.GOOS == "darwin" {
		if contents := filepath.Dir(filepath.Dir(exe)); filepath.Base(filepath.Dir(exe)) == "MacOS" &&
			filepath.Base(contents) == "Contents" && strings.HasSuffix(filepath.Dir(contents), ".app") {
			t = Target{Kind: App, Path: filepath.Dir(contents)}
		}
		// A disk image, or the copy macOS runs a downloaded app from, goes away.
		switch {
		case strings.Contains(exe, "/AppTranslocation/"):
			return t, core.E("update_translocated", "command", installCommand(t.Kind))
		case c.ReadOnly(exe):
			return t, core.E("update_disk_image", "command", installCommand(t.Kind))
		}
	}
	if dir := filepath.Dir(t.Path); unix.Access(dir, unix.W_OK) != nil {
		return t, core.E("update_not_writable", "path", dir, "command", installCommand(t.Kind))
	}
	return t, nil
}

// lock keeps two updates of what is in dir apart, in one process or several.
// It locks the directory itself, so it writes nothing.
func lock(dir string) (unlock func(), err error) {
	f, err := os.Open(dir)
	if err != nil {
		return nil, core.E("update_failed", "detail", err.Error())
	}
	if err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		_ = f.Close()
		return nil, core.E("update_busy")
	}
	return func() { _ = f.Close() }, nil
}

// Result is what an update did.
type Result struct {
	Installed        bool // false: it was there already
	ServiceRestarted bool
	ServiceError     error // the update stands; the service did not restart
}

// Install replaces target with release. stage, if not nil, is told what is
// being done. Until the last step, the installed program stays as it is.
func (c *Client) Install(ctx context.Context, release Release, target Target, stage func(string)) (Result, error) {
	if stage == nil {
		stage = func(string) {}
	}
	if !Newer(release.Version, c.Current) {
		return Result{}, nil
	}
	unlock, err := lock(filepath.Dir(target.Path))
	if err != nil {
		return Result{}, err
	}
	defer unlock()
	// Another update, or an install script, may have been here since this
	// process started. What is installed is never replaced by something older.
	if installed, ok := c.installed(ctx, target); ok {
		if Build(installed) != "" {
			return Result{}, core.E("update_dev_build", "path", target.Path)
		}
		if !Newer(release.Version, installed) {
			return Result{}, nil
		}
	}

	work, err := os.MkdirTemp("", "boxherd-update-*")
	if err != nil {
		return Result{}, core.E("update_failed", "detail", err.Error())
	}
	defer func() { _ = os.RemoveAll(work) }()

	stage("downloading")
	name := "boxherd-" + c.GOOS + "-" + c.GOARCH
	if target.Kind == App {
		name = "Boxherd-" + release.Version + "-" + c.GOARCH + ".dmg"
	}
	file := filepath.Join(work, name)
	if err := c.download(ctx, release, name, file, stage); err != nil {
		return Result{}, err
	}

	stage("installing")
	if target.Kind == App {
		err = c.installApp(ctx, release, target, work, file)
	} else {
		err = c.installCommand(ctx, release, target, file)
	}
	if err != nil {
		return Result{}, err
	}
	result := Result{Installed: true}
	if c.Service != nil {
		result.ServiceRestarted, result.ServiceError = c.Service(target.binary())
	}
	return result, nil
}

// installed is the version now on disk. The program says it in full; the
// bundle's property list, which holds numbers only, stands in when an app's
// does not run.
func (c *Client) installed(ctx context.Context, target Target) (string, bool) {
	if v, err := c.reported(ctx, target.binary()); err == nil {
		return v, true
	}
	if target.Kind != App {
		return "", false
	}
	info, err := readPlist(filepath.Join(target.Path, "Contents", "Info.plist"))
	return info["CFBundleShortVersionString"], err == nil
}

// reported asks a boxherd program for its version.
func (c *Client) reported(ctx context.Context, program string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	out, err := c.Run(ctx, program, "version", "--json")
	if err != nil {
		return "", err
	}
	var v struct {
		Version string `json:"version"`
	}
	err = json.Unmarshal(out, &v)
	return v.Version, err
}

// reason is what a failed tool said, without the code around it.
func reason(err error) string {
	var e *core.Error
	if errors.As(err, &e) && e.Args["detail"] != "" {
		return e.Args["detail"]
	}
	return err.Error()
}

// runs checks that program starts on this machine and is the release, so a
// release built for another machine or broken never replaces a working one.
func (c *Client) runs(ctx context.Context, program, version string) error {
	got, err := c.reported(ctx, program)
	if err != nil {
		return core.E("update_invalid", "detail", "it does not run: "+reason(err))
	}
	if got != version {
		return core.E("update_invalid", "detail", "it is version "+got+", not "+version)
	}
	return nil
}

// download puts the asset of release called name into file and checks it
// against the release's SHA256SUMS.
func (c *Client) download(ctx context.Context, release Release, name, file string, stage func(string)) error {
	ctx, cancel := context.WithTimeout(ctx, downloadTimeout)
	defer cancel()
	base := c.Web + "/" + Repo + "/releases/download/v" + release.Version + "/"
	failed := func(err error) error {
		var e *core.Error
		if errors.As(err, &e) {
			return e
		}
		return core.E("update_download_failed", "detail", err.Error())
	}
	var sums bytes.Buffer
	if err := c.get(ctx, base+"SHA256SUMS", &sums, maxSums); err != nil {
		return failed(err)
	}
	var wanted []string
	for line := range strings.Lines(sums.String()) {
		if f := strings.Fields(line); len(f) == 2 && f[1] == name {
			wanted = append(wanted, f[0])
		}
	}
	if len(wanted) != 1 {
		return core.E("update_missing_asset", "name", name)
	}
	f, err := os.OpenFile(file, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o700)
	if err != nil {
		return failed(err)
	}
	defer func() { _ = f.Close() }()
	sum := sha256.New()
	if err := c.get(ctx, base+name, io.MultiWriter(f, sum), c.MaxAsset); err != nil {
		return failed(err)
	}
	if err := f.Close(); err != nil {
		return failed(err)
	}
	stage("verifying")
	if !strings.EqualFold(hex.EncodeToString(sum.Sum(nil)), wanted[0]) {
		return core.E("update_checksum", "name", name)
	}
	return nil
}

// installCommand copies the program next to the old one and renames it over,
// which the file system does in one step.
func (c *Client) installCommand(ctx context.Context, release Release, target Target, file string) error {
	failed := func(err error) error { return core.E("update_failed", "detail", err.Error()) }
	mode := fs.FileMode(0o755)
	if info, err := os.Stat(target.Path); err == nil {
		mode = info.Mode().Perm() | 0o100
	}
	in, err := os.Open(file)
	if err != nil {
		return failed(err)
	}
	defer func() { _ = in.Close() }()
	out, err := os.CreateTemp(filepath.Dir(target.Path), ".boxherd-update.*")
	if err != nil {
		return failed(err)
	}
	defer func() { _ = os.Remove(out.Name()) }() // gone already after the rename
	defer func() { _ = out.Close() }()
	if _, err := io.Copy(out, in); err != nil {
		return failed(err)
	}
	if err := errors.Join(out.Chmod(mode), out.Sync(), out.Close()); err != nil {
		return failed(err)
	}
	if err := c.runs(ctx, out.Name(), release.Version); err != nil {
		return err
	}
	if err := os.Rename(out.Name(), target.Path); err != nil {
		return failed(err)
	}
	return nil
}

// tool runs a tool of the system.
func (c *Client) tool(ctx context.Context, name string, args ...string) error {
	_, err := c.Run(ctx, name, args...)
	var e *core.Error
	if err != nil && !errors.As(err, &e) {
		return core.E("update_failed", "detail", err.Error())
	}
	return err
}

// installApp copies the app of the disk image next to the installed one,
// checks the copy, and exchanges the two.
func (c *Client) installApp(ctx context.Context, release Release, target Target, work, image string) error {
	mount := filepath.Join(work, "mnt")
	if err := os.Mkdir(mount, 0o700); err != nil {
		return core.E("update_failed", "detail", err.Error())
	}
	// Also when attaching failed part way, and after the context has ended.
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		if _, err := c.Run(ctx, "/usr/bin/hdiutil", "detach", mount, "-quiet"); err != nil {
			_, _ = c.Run(ctx, "/usr/bin/hdiutil", "detach", mount, "-force", "-quiet")
		}
	}()
	if err := c.tool(ctx, "/usr/bin/hdiutil", "attach", image, "-nobrowse", "-readonly", "-mountpoint", mount, "-quiet"); err != nil {
		return err
	}
	source := filepath.Join(mount, "Boxherd.app")
	if info, err := os.Lstat(source); err != nil || !info.IsDir() {
		return core.E("update_invalid", "detail", "no Boxherd.app in the disk image")
	}

	stage, err := os.MkdirTemp(filepath.Dir(target.Path), ".boxherd-update.*")
	if err != nil {
		return core.E("update_failed", "detail", err.Error())
	}
	keep := false
	defer func() {
		if !keep {
			_ = os.RemoveAll(stage)
		}
	}()
	staged := filepath.Join(stage, "new.app")
	if err := c.tool(ctx, "/usr/bin/ditto", source, staged); err != nil {
		return err
	}
	if _, err := c.Run(ctx, "/usr/bin/codesign", "--verify", "--deep", "--strict", staged); err != nil {
		return core.E("update_invalid", "detail", "its signature is broken: "+reason(err))
	}
	info, err := readPlist(filepath.Join(staged, "Contents", "Info.plist"))
	if err != nil || info["CFBundleIdentifier"] != BundleID || info["CFBundleShortVersionString"] != release.Version {
		return core.E("update_invalid", "detail", "it is not Boxherd "+release.Version)
	}
	if err := c.macOSAtLeast(ctx, info["LSMinimumSystemVersion"]); err != nil {
		return err
	}
	if err := c.runs(ctx, Target{Kind: App, Path: staged}.binary(), release.Version); err != nil {
		return err
	}
	old := filepath.Join(stage, "old.app")
	if err := swap(staged, target.Path, old); err != nil {
		// Should the old app not be where it was, it must not be deleted.
		if _, moved := os.Lstat(old); moved == nil {
			keep = true
			return core.E("update_failed", "detail", err.Error()+"; the app is left in "+old)
		}
		return core.E("update_failed", "detail", err.Error())
	}
	return nil
}

// macOSAtLeast refuses an app that needs a newer macOS than this one has:
// it would replace one that works with one that does not open.
func (c *Client) macOSAtLeast(ctx context.Context, needs string) error {
	if needs == "" {
		return nil
	}
	out, err := c.Run(ctx, "/usr/bin/sw_vers", "-productVersion")
	if err != nil {
		return core.E("update_failed", "detail", "could not tell the version of macOS: "+reason(err))
	}
	has := strings.TrimSpace(string(out))
	want, wantOK := systemVersion(needs)
	got, gotOK := systemVersion(has)
	if !wantOK || !gotOK || slices.Compare(got[:], want[:]) < 0 {
		return core.E("update_invalid", "detail", "it needs macOS "+needs+" or later; this Mac has "+has)
	}
	return nil
}

// systemVersion reads "15", "15.0" or "15.0.1".
func systemVersion(v string) (parts [3]int, ok bool) {
	fields := strings.Split(v, ".")
	if len(fields) > len(parts) {
		return parts, false
	}
	for i, f := range fields {
		n, err := strconv.Atoi(f)
		if err != nil || n < 0 {
			return parts, false
		}
		parts[i] = n
	}
	return parts, true
}

// renameSwap moves target to old and staged to target, and moves old back when
// the second step fails.
func renameSwap(staged, target, old string) error {
	if err := os.Rename(target, old); err != nil {
		return err
	}
	if err := os.Rename(staged, target); err != nil {
		return errors.Join(err, os.Rename(old, target))
	}
	return nil
}

// readPlist returns the strings of the top dictionary of an XML property list.
func readPlist(path string) (map[string]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	d := xml.NewDecoder(io.LimitReader(f, 1<<20))
	values := map[string]string{}
	depth, key := 0, ""
	for {
		token, err := d.Token()
		if errors.Is(err, io.EOF) {
			return values, nil
		}
		if err != nil {
			return nil, err
		}
		switch t := token.(type) {
		case xml.StartElement:
			depth++
			// plist, dict, then the entries at depth 3.
			if depth != 3 || t.Name.Local != "key" && t.Name.Local != "string" {
				if depth == 3 {
					key = ""
				}
				continue
			}
			var text string
			if err := d.DecodeElement(&text, &t); err != nil {
				return nil, err
			}
			depth--
			if t.Name.Local == "key" {
				key = text
			} else if key != "" {
				values[key], key = text, ""
			}
		case xml.EndElement:
			depth--
		}
	}
}
