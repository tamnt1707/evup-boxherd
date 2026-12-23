// Package client is everything that runs on a machine receiving work.
package client

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"boxherd/internal/core"
)

// MinClaude is the first Claude Code release with --permission-prompts.
const MinClaude = "2.1.259"

func tokenPath() string      { return core.ClientTokenPath() }
func claudePathFile() string { return core.Path("claude-path") }

// FindClaude returns the absolute path of claude, or "". Non-interactive SSH
// shells have a short PATH, so common install locations are checked too.
func FindClaude() string {
	if b, err := os.ReadFile(claudePathFile()); err == nil {
		if p := strings.TrimSpace(string(b)); isExec(p) {
			return p
		}
	}
	if p, err := exec.LookPath("claude"); err == nil {
		if abs, err := filepath.Abs(p); err == nil {
			return abs
		}
	}
	h := core.UserHome()
	for _, p := range []string{
		filepath.Join(h, ".local/bin/claude"), filepath.Join(h, ".claude/local/claude"),
		"/opt/homebrew/bin/claude", "/usr/local/bin/claude", "/usr/bin/claude",
	} {
		if isExec(p) {
			return p
		}
	}
	return ""
}

func isExec(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir() && st.Mode()&0o111 != 0
}

// claudeEnv builds the environment of a Claude process. The shared token is
// added here and nowhere else.
func claudeEnv(claude string) []string {
	var env []string
	token, _ := os.ReadFile(tokenPath())
	hasToken := len(bytes.TrimSpace(token)) > 0
	path := os.Getenv("PATH")
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		switch k {
		case "ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN": // these outrank the subscription token
			continue
		case "ANTHROPIC_BASE_URL": // the shared token must not go to another endpoint
			if hasToken {
				continue
			}
		case "CLAUDE_CODE_OAUTH_TOKEN":
			if hasToken {
				continue
			}
		case "PATH":
			continue
		}
		env = append(env, kv)
	}
	h := core.UserHome()
	env = append(env, "PATH="+strings.Join([]string{filepath.Dir(claude), path, filepath.Join(h, ".local/bin"), "/opt/homebrew/bin", "/usr/local/bin", "/usr/bin", "/bin"}, ":"))
	if hasToken {
		env = append(env, "CLAUDE_CODE_OAUTH_TOKEN="+string(bytes.TrimSpace(token)))
	}
	return env
}

func claudeCmd(ctx context.Context, claude string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, claude, args...)
	cmd.Env = claudeEnv(claude)
	cmd.WaitDelay = 5 * time.Second
	return cmd
}

var versionRE = regexp.MustCompile(`\d+\.\d+\.\d+`)

func claudeVersion(claude string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	out, err := claudeCmd(ctx, claude, "--version").Output()
	if err != nil {
		return ""
	}
	return versionRE.FindString(string(out))
}

func versionLess(a, b string) bool {
	x, y := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < len(x) && i < len(y); i++ {
		m, _ := strconv.Atoi(x[i])
		n, _ := strconv.Atoi(y[i])
		if m != n {
			return m < n
		}
	}
	return len(x) < len(y)
}

// loginFailedPath marks that Claude rejected the login during a job. A stored
// token or a saved login can look fine and still be expired or revoked.
func loginFailedPath() string { return core.Path("login-failed") }

func loginRejected() bool {
	_, err := os.Stat(loginFailedPath())
	return err == nil
}

// forgetRejectedLogin clears the mark once the login has been seen to work.
func forgetRejectedLogin() error {
	if err := os.Remove(loginFailedPath()); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

func hasToken() bool {
	b, err := os.ReadFile(tokenPath())
	return err == nil && len(bytes.TrimSpace(b)) > 0
}

func loggedIn(claude string) bool {
	if loginRejected() {
		return false
	}
	if hasToken() {
		return true
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	out, _ := claudeCmd(ctx, claude, "auth", "status").Output()
	var s struct {
		LoggedIn bool `json:"loggedIn"`
	}
	return json.Unmarshal(out, &s) == nil && s.LoggedIn
}

// SetupParams configures Claude Code on this machine.
type SetupParams struct {
	Token string `json:"token,omitempty"` // empty: keep the current login
}

// usableClaude returns the version of claude, refusing one too old to run jobs.
func usableClaude(claude string) (string, error) {
	switch v := claudeVersion(claude); {
	case v == "":
		return "", core.E("claude_failing")
	case versionLess(v, MinClaude):
		return "", core.E("claude_old", "version", v, "min", MinClaude)
	default:
		return v, nil
	}
}

// ClearToken removes the shared token, so the machine's own login is used.
func ClearToken() error {
	if err := os.Remove(tokenPath()); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// LogoutParams names the login that whoever asked was told would be removed.
type LogoutParams struct {
	Login string `json:"login"` // core.LoginToken or core.LoginOwn
}

// LogoutResult reports what logout did.
type LogoutResult struct {
	Removed string `json:"removed"`
	// LoggedIn says Claude still has a login: removing the shared token can
	// uncover the machine's own one.
	LoggedIn bool `json:"logged_in"`
}

// Logout signs Claude Code out. It removes the shared token or, only when that
// was asked for, the login of this machine's user. It refuses while a job runs.
func Logout(ctx context.Context, p LogoutParams) (*LogoutResult, error) {
	if p.Login != core.LoginToken && p.Login != core.LoginOwn {
		return nil, core.E("bad_request")
	}
	if jobs := runningJobs(); len(jobs) > 0 {
		names := make([]string, len(jobs))
		for i, j := range jobs {
			names[i] = j.Name
		}
		return nil, core.E("logout_busy", "names", strings.Join(names, ", "))
	}
	claude := FindClaude()
	if p.Login == core.LoginToken {
		if err := ClearToken(); err != nil {
			return nil, err
		}
	} else {
		// The person agreed to sign out this user's Claude, not to something else.
		if hasToken() {
			return nil, core.E("login_changed")
		}
		if claude == "" {
			return nil, core.E("claude_missing")
		}
		ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		if out, err := claudeCmd(ctx, claude, "auth", "logout").CombinedOutput(); err != nil {
			return nil, core.E("logout_failed", "detail", tail(string(out), 400))
		}
	}
	// A login that was rejected is gone now.
	if err := forgetRejectedLogin(); err != nil {
		return nil, err
	}
	res := &LogoutResult{Removed: p.Login, LoggedIn: claude != "" && loggedIn(claude)}
	if p.Login == core.LoginOwn && res.LoggedIn {
		return nil, core.E("still_logged_in")
	}
	return res, nil
}

// SetupResult reports what setup did.
type SetupResult struct {
	Installed bool   `json:"installed"`
	Path      string `json:"path"`
	Version   string `json:"version"`
}

// Setup installs Claude Code if needed, stores the token and runs a test prompt.
func Setup(ctx context.Context, p SetupParams) (*SetupResult, error) {
	res := &SetupResult{}
	claude := FindClaude()
	if claude == "" || versionLess(claudeVersion(claude), MinClaude) {
		script := os.Getenv("BOXHERD_CLAUDE_INSTALL")
		if script == "" {
			script = "curl -fsSL https://claude.ai/install.sh | bash"
		}
		out, err := exec.CommandContext(ctx, "bash", "-o", "pipefail", "-c", script).CombinedOutput()
		if err != nil {
			return nil, core.E("install_failed", "detail", tail(string(out), 600))
		}
		res.Installed = true
		_ = os.Remove(claudePathFile())
		// The installer's own location wins over an older copy earlier in PATH.
		if local := filepath.Join(core.UserHome(), ".local/bin/claude"); isExec(local) {
			claude = local
		} else if claude = FindClaude(); claude == "" {
			return nil, core.E("claude_missing")
		}
	}
	v, err := usableClaude(claude)
	if err != nil {
		return nil, err
	}
	if err := core.WriteFile(claudePathFile(), []byte(claude+"\n"), 0o600); err != nil {
		return nil, err
	}
	previous, _ := os.ReadFile(tokenPath())
	if t := strings.TrimSpace(p.Token); t != "" {
		if err := core.WriteFile(tokenPath(), []byte(t+"\n"), 0o600); err != nil {
			return nil, err
		}
	}
	if err := testPrompt(ctx, claude); err != nil {
		if p.Token != "" { // do not leave a token that does not work
			if previous == nil {
				_ = os.Remove(tokenPath())
			} else {
				_ = core.WriteFile(tokenPath(), previous, 0o600)
			}
		}
		return nil, err
	}
	if err := forgetRejectedLogin(); err != nil {
		return nil, err
	}
	res.Path, res.Version = claude, v
	return res, nil
}

func testPrompt(ctx context.Context, claude string) error {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	dir := core.Path("work")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	cmd := claudeCmd(ctx, claude, "-p", "--output-format", "json", "--permission-prompts", "none")
	cmd.Dir = dir
	cmd.Stdin = strings.NewReader("Reply with the single word OK.")
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	runErr := cmd.Run()
	var r struct {
		IsError bool   `json:"is_error"`
		Result  string `json:"result"`
	}
	if json.Unmarshal(stdout.Bytes(), &r) == nil && !r.IsError && runErr == nil {
		return nil
	}
	detail := tail(strings.TrimSpace(r.Result+" "+stderr.String()), 400)
	if core.IsAuthFailure(detail) {
		return core.E("token_invalid", "detail", detail)
	}
	return core.E("test_failed", "detail", detail)
}

func tail(s string, n int) string {
	// Redact first: a token cut in half would no longer be recognized.
	s = core.Redact(strings.TrimSpace(s))
	if len(s) > n {
		s = "…" + strings.ToValidUTF8(s[len(s)-n:], "")
	}
	return s
}
