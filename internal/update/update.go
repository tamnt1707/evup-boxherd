// Package update replaces this program with the latest GitHub release.
//
// What it downloads is checked against the release's SHA256SUMS, which trusts
// the GitHub account and HTTPS as the install scripts do: releases are not
// signed. Nothing but a temporary directory is written before that check.
package update

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"boxherd/internal/client"
	"boxherd/internal/core"
)

// Repo is where releases come from.
const Repo = "tamnt1707/evup-boxherd"

// Variables only so that a trial build can point at a release served on this
// machine, with -ldflags -X. Nothing changes them while the program runs.
var (
	apiBase = "https://api.github.com"
	webBase = "https://github.com"
)

// The hosts GitHub serves releases from.
var githubHosts = []string{
	"api.github.com", "github.com",
	"objects.githubusercontent.com", "release-assets.githubusercontent.com",
}

const (
	maxRelease      = 1 << 20   // the API's description of a release
	maxSums         = 64 << 10  // SHA256SUMS
	maxAsset        = 200 << 20 // a program or a disk image
	checkTimeout    = 20 * time.Second
	downloadTimeout = 15 * time.Minute
)

// Why a version cannot be compared with releases.
const (
	Development = "development" // built without a version
	Unknown     = "unknown"
)

// Build says why v cannot be compared, or "" when it can.
func Build(v string) string {
	switch _, ok := parse(v); {
	case ok:
		return ""
	case strings.HasSuffix(v, "-dev"):
		return Development
	}
	return Unknown
}

// Client checks for and installs releases. No field comes from a request.
type Client struct {
	API, Web     string // where the release is asked for and downloaded from
	Current      string // the version that runs
	GOOS, GOARCH string
	MaxAsset     int64
	Exe          func() (string, error)
	// ReadOnly reports whether a file is on a volume that cannot be written to.
	ReadOnly func(path string) bool
	// Run runs a tool of the system, or the downloaded program, and returns
	// what it printed.
	Run func(ctx context.Context, name string, args ...string) ([]byte, error)
	// Service restarts the background service if it runs the replaced program.
	Service func(path string) (bool, error)
}

// New returns a client for this program.
func New() *Client {
	return &Client{
		API: apiBase, Web: webBase, Current: core.Version,
		GOOS: runtime.GOOS, GOARCH: runtime.GOARCH, MaxAsset: maxAsset,
		Exe: os.Executable, ReadOnly: ReadOnly, Run: run, Service: client.RestartService,
	}
}

func run(ctx context.Context, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.WaitDelay = 10 * time.Second
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return out, core.E("update_failed", "detail", strings.TrimSpace(err.Error()+" "+clip(stderr.String())))
	}
	return out, nil
}

func clip(s string) string { return s[max(0, len(s)-300):] }

// Release is one that can be installed.
type Release struct {
	Version string // x.y.z
	Notes   string // the page that describes it
}

var versionRE = regexp.MustCompile(`^(\d{1,6})\.(\d{1,6})\.(\d{1,6})$`)

func parse(v string) (parts [3]int, ok bool) {
	m := versionRE.FindStringSubmatch(v)
	if m == nil {
		return parts, false
	}
	for i := range parts {
		parts[i], _ = strconv.Atoi(m[i+1]) // at most six digits
	}
	return parts, true
}

// Newer reports whether offered is a release after current. A pre-release, or
// a version that cannot be compared, is never offered.
func Newer(offered, current string) bool {
	a, okA := parse(offered)
	b, okB := parse(current)
	return okA && okB && slices.Compare(a[:], b[:]) > 0
}

// Latest asks for the newest release. Every failure is update_check_failed: a
// private repository and no network are both ordinary.
func (c *Client) Latest(ctx context.Context) (Release, error) {
	ctx, cancel := context.WithTimeout(ctx, checkTimeout)
	defer cancel()
	failed := func(detail string) (Release, error) {
		return Release{}, core.E("update_check_failed", "detail", detail)
	}
	var body strings.Builder
	if err := c.get(ctx, c.API+"/repos/"+Repo+"/releases/latest", &body, maxRelease); err != nil {
		return failed(err.Error())
	}
	var in struct {
		Tag        string `json:"tag_name"`
		Draft      bool   `json:"draft"`
		Prerelease bool   `json:"prerelease"`
	}
	if err := json.Unmarshal([]byte(body.String()), &in); err != nil {
		return failed(err.Error())
	}
	version, tagged := strings.CutPrefix(in.Tag, "v")
	if _, ok := parse(version); !ok || !tagged || in.Draft || in.Prerelease {
		return failed("no release")
	}
	return Release{Version: version, Notes: c.Web + "/" + Repo + "/releases/tag/v" + version}, nil
}

func loopback(host string) bool {
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// allowed reports whether u may be fetched: HTTPS to a host of GitHub, or the
// configured server itself when that is on this machine, as in tests.
func (c *Client) allowed(u *url.URL) bool {
	if u.User != nil {
		return false
	}
	if u.Scheme == "https" && slices.Contains(githubHosts, u.Host) {
		return true
	}
	for _, base := range []string{c.API, c.Web} {
		if b, err := url.Parse(base); err == nil && loopback(b.Hostname()) && u.Scheme == b.Scheme && u.Host == b.Host {
			return true
		}
	}
	return false
}

// get writes the answer at address into w, at most limit bytes of it.
func (c *Client) get(ctx context.Context, address string, w io.Writer, limit int64) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return err
	}
	if !c.allowed(req.URL) {
		return core.E("update_download_failed", "detail", "refused "+req.URL.Host)
	}
	req.Header.Set("User-Agent", "boxherd")
	web := &http.Client{CheckRedirect: func(next *http.Request, via []*http.Request) error {
		if len(via) > 5 || !c.allowed(next.URL) {
			return core.E("update_download_failed", "detail", "refused a redirect to "+next.URL.Host)
		}
		return nil
	}}
	res, err := web.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return core.E("update_download_failed", "detail", res.Status)
	}
	if res.ContentLength > limit {
		return core.E("update_download_failed", "detail", "too large")
	}
	n, err := io.Copy(w, io.LimitReader(res.Body, limit+1))
	if err != nil {
		return err
	}
	if n > limit {
		return core.E("update_download_failed", "detail", "too large")
	}
	return nil
}
