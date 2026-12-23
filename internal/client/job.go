package client

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"boxherd/internal/core"
)

// stopGrace is how long Claude gets to react to each stop signal.
var stopGrace = 10 * time.Second

// lockRetry outlasts another process looking at a job's lock.
const lockRetry = 200 * time.Millisecond

// jobMeta is the fixed part of a job, stored in jobs/<name>/meta.json.
type jobMeta struct {
	Name    string    `json:"name"`
	Dir     string    `json:"dir"`
	Allow   []string  `json:"allow,omitempty"`
	Model   string    `json:"model,omitempty"` // as last asked for
	Created time.Time `json:"created"`
}

func jobDir(name string) string { return core.Path("jobs", name) }
func turnDir(name string, n int) string {
	return filepath.Join(jobDir(name), "turns", strconv.Itoa(n))
}

func lastTurn(name string) int {
	entries, _ := os.ReadDir(filepath.Join(jobDir(name), "turns"))
	last := 0
	for _, e := range entries {
		if n, err := strconv.Atoi(e.Name()); err == nil {
			last = max(last, n)
		}
	}
	return last
}

// lockWithin retries tryLock for a moment: another process checking whether
// the lock is held takes it for an instant.
func lockWithin(path string, d time.Duration) (*os.File, bool) {
	for end := time.Now().Add(d); ; time.Sleep(10 * time.Millisecond) {
		f, ok := tryLock(path)
		if ok || time.Now().After(end) {
			return f, ok
		}
	}
}

// tryLock takes an exclusive lock. The returned file holds it until closed by
// every process that inherited it, so a dead runner can never look alive.
func tryLock(path string) (*os.File, bool) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, false
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, false
	}
	if syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		f.Close()
		return nil, false
	}
	return f, true
}

func isLocked(path string) bool {
	f, ok := tryLock(path)
	if ok {
		f.Close()
	}
	return !ok
}

func readTurn(name string, n int) core.Turn {
	d := turnDir(name, n)
	t := core.Turn{N: n}
	alive := isLocked(filepath.Join(d, "lock")) // check before reading the result
	if core.ReadJSON(filepath.Join(d, "result.json"), &t) != nil {
		_ = core.ReadJSON(filepath.Join(d, "turn.json"), &t)
		switch {
		case alive:
			t.State = core.Running
		case stopRequested(d):
			t.State = core.Stopped
		default:
			t.State = core.Lost
		}
	}
	p, _ := os.ReadFile(filepath.Join(d, "prompt.txt"))
	t.Prompt = string(p)
	return t
}

func stopRequested(turnDir string) bool {
	_, err := os.Stat(filepath.Join(turnDir, "stop"))
	return err == nil
}

// GetJob returns one job with all of its turns.
func GetJob(name string) (*core.JobInfo, error) {
	var m jobMeta
	if !core.ValidName(name) || core.ReadJSON(filepath.Join(jobDir(name), "meta.json"), &m) != nil {
		return nil, core.E("unknown_job", "name", name, "valid", strings.Join(jobNames(), ", "))
	}
	info := &core.JobInfo{Name: m.Name, Dir: m.Dir, Started: m.Created, State: core.Lost, SessionID: sessionID(name)}
	for n := 1; n <= lastTurn(name); n++ {
		t := readTurn(name, n)
		info.Turns = append(info.Turns, t)
		info.State, info.Started = t.State, t.Started
	}
	return info, nil
}

func jobNames() []string {
	entries, _ := os.ReadDir(core.Path("jobs"))
	var out []string
	for _, e := range entries {
		out = append(out, e.Name())
	}
	sort.Strings(out)
	return out
}

func runningJobs() []core.JobInfo {
	out := []core.JobInfo{}
	for _, name := range jobNames() {
		n := lastTurn(name)
		if n > 0 && isLocked(filepath.Join(turnDir(name, n), "lock")) {
			t := readTurn(name, n)
			out = append(out, core.JobInfo{Name: name, State: core.Running, Started: t.Started})
		}
	}
	return out
}

func sessionID(name string) string {
	b, _ := os.ReadFile(filepath.Join(jobDir(name), "session"))
	return strings.TrimSpace(string(b))
}

func expandHome(p string) string {
	if p == "~" {
		return core.UserHome()
	}
	if rest, ok := strings.CutPrefix(p, "~/"); ok {
		return filepath.Join(core.UserHome(), rest)
	}
	return p
}

// CheckDir resolves a project directory and verifies that it can be read.
func CheckDir(p string) (string, error) {
	p = expandHome(p)
	if !filepath.IsAbs(p) {
		p = filepath.Join(core.UserHome(), p)
	}
	if resolved, err := filepath.EvalSymlinks(p); err == nil {
		p = resolved
	}
	if _, err := os.ReadDir(p); err != nil {
		return "", core.E("bad_dir", "path", p, "detail", err.Error())
	}
	return p, nil
}

// StartJob records a turn and starts a detached runner for it.
func StartJob(req core.JobStart) (*core.JobInfo, error) {
	if !core.ValidName(req.Name) {
		return nil, core.E("bad_name", "name", req.Name)
	}
	if strings.TrimSpace(req.Prompt) == "" {
		return nil, core.E("empty_prompt")
	}
	if err := core.CheckModel(req.Model); err != nil {
		return nil, err
	}
	claude := FindClaude()
	if claude == "" {
		return nil, core.E("claude_missing")
	}
	if _, err := usableClaude(claude); err != nil {
		return nil, err
	}
	if !loggedIn(claude) {
		return nil, core.E("login_required")
	}
	start, ok := lockWithin(core.Path("start.lock"), 10*time.Second) // one start at a time
	if !ok {
		return nil, core.E("busy_starting")
	}
	defer start.Close()

	var m jobMeta
	metaPath := filepath.Join(jobDir(req.Name), "meta.json")
	exists := core.ReadJSON(metaPath, &m) == nil
	switch {
	case req.Reply && !exists:
		return nil, core.E("unknown_job", "name", req.Name, "valid", strings.Join(jobNames(), ", "))
	case !req.Reply && exists:
		return nil, core.E("job_exists", "name", req.Name)
	}
	if req.Reply {
		if isLocked(filepath.Join(turnDir(req.Name, lastTurn(req.Name)), "lock")) {
			return nil, core.E("job_running", "name", req.Name)
		}
		if sessionID(req.Name) == "" {
			return nil, core.E("no_session", "name", req.Name)
		}
	} else {
		dir := req.Dir
		if dir == "" {
			dir = core.Path("work", req.Name)
			if err := os.MkdirAll(dir, 0o700); err != nil {
				return nil, err
			}
		}
		dir, err := CheckDir(dir)
		if err != nil {
			return nil, err
		}
		if req.Worktree {
			if dir, err = addWorktree(dir, req.Name); err != nil {
				return nil, err
			}
		}
		m = jobMeta{Name: req.Name, Dir: dir, Allow: req.Allow, Created: time.Now().UTC()}
	}
	if req.Model != "" {
		m.Model = req.Model
	}
	sum := sha256.Sum256([]byte(m.Dir))
	dirLock, ok := lockWithin(core.Path("dirlocks", hex.EncodeToString(sum[:8])), lockRetry)
	if !ok {
		return nil, core.E("dir_busy", "path", m.Dir)
	}
	defer dirLock.Close()

	n := lastTurn(req.Name) + 1
	td := turnDir(req.Name, n)
	if err := os.MkdirAll(td, 0o700); err != nil {
		return nil, err
	}
	turnLock, ok := lockWithin(filepath.Join(td, "lock"), lockRetry)
	if !ok {
		return nil, core.E("job_running", "name", req.Name)
	}
	defer turnLock.Close()
	if err := core.WriteJSON(metaPath, m); err != nil {
		return nil, err
	}
	if err := core.WriteFile(filepath.Join(td, "prompt.txt"), []byte(req.Prompt), 0o600); err != nil {
		return nil, err
	}
	if err := core.WriteJSON(filepath.Join(td, "turn.json"), core.Turn{N: n, State: core.Running, Model: m.Model, Started: time.Now().UTC()}); err != nil {
		return nil, err
	}

	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	runner := exec.Command(exe, "job-run", req.Name, strconv.Itoa(n))
	runner.SysProcAttr = &syscall.SysProcAttr{Setsid: true} // survive the SSH session
	runner.ExtraFiles = []*os.File{turnLock, dirLock}
	if err := runner.Start(); err != nil {
		return nil, err
	}
	_ = core.WriteFile(filepath.Join(td, "pid"), []byte(strconv.Itoa(runner.Process.Pid)), 0o600)
	_ = runner.Process.Release()
	return GetJob(req.Name)
}

func git(dir string, args ...string) (string, error) {
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	if err != nil {
		return "", core.E("worktree_failed", "detail", tail(string(out), 300))
	}
	return strings.TrimSpace(string(out)), nil
}

// addWorktree makes a worktree of the repository holding dir and returns the
// same directory inside it: a project may be a subdirectory of a repository.
func addWorktree(dir, job string) (string, error) {
	sub, err := git(dir, "rev-parse", "--show-prefix")
	if err != nil {
		return "", err
	}
	dest := core.Path("worktrees", job)
	if _, err := git(dir, "worktree", "add", "-b", "boxherd/"+job, dest); err != nil {
		return "", err
	}
	resolved, err := CheckDir(filepath.Join(dest, sub))
	if err != nil { // the subdirectory has nothing committed: leave no trace
		_, _ = git(dir, "worktree", "remove", "--force", dest)
		_, _ = git(dir, "branch", "-D", "boxherd/"+job)
		return "", err
	}
	return resolved, nil
}

// StopJob asks the runner to stop: SIGINT first, then SIGTERM.
func StopJob(name string) (*core.JobInfo, error) {
	if _, err := GetJob(name); err != nil {
		return nil, err
	}
	td := turnDir(name, lastTurn(name))
	lock := filepath.Join(td, "lock")
	if !isLocked(lock) {
		return nil, core.E("job_not_running", "name", name)
	}
	b, err := os.ReadFile(filepath.Join(td, "pid"))
	pid, _ := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil || pid <= 1 {
		return nil, core.E("job_not_running", "name", name)
	}
	if err := core.WriteFile(filepath.Join(td, "stop"), nil, 0o600); err != nil {
		return nil, err
	}
	_ = syscall.Kill(pid, syscall.SIGINT)
	for i := 0; i < 250 && isLocked(lock); i++ {
		time.Sleep(100 * time.Millisecond)
	}
	return GetJob(name)
}

// modelName is what a model Claude reports may look like.
var modelName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:@/\[\]-]{0,99}$`)

type resultEvent struct {
	Type      string `json:"type"`
	Subtype   string `json:"subtype"`
	SessionID string `json:"session_id"`
	Model     string `json:"model"` // of the init event
	IsError   bool   `json:"is_error"`
	Result    string `json:"result"`
	Denials   []struct {
		Tool  string         `json:"tool_name"`
		Input map[string]any `json:"tool_input"`
	} `json:"permission_denials"`
}

// claudeArgs are the arguments of one turn. The prompt travels over stdin.
func claudeArgs(allow []string, session, model string) []string {
	args := []string{"-p", "--output-format", "stream-json", "--verbose",
		"--permission-mode", "acceptEdits", "--permission-prompts", "none"}
	if len(allow) > 0 {
		args = append(args, "--allowedTools", strings.Join(allow, ","))
	}
	if session != "" {
		args = append(args, "--resume", session)
	}
	if model != "" {
		args = append(args, "--model", model)
	}
	return args
}

// recordEvents copies Claude's event stream into the turn's log, remembering
// the session ID and the model, and returns the result event if one arrived.
func recordEvents(stream io.Reader, log io.Writer, job string, model *string) *resultEvent {
	var result *resultEvent
	session := sessionID(job)
	r := bufio.NewReader(stream)
	for {
		line, err := r.ReadBytes('\n')
		if len(line) > 0 {
			line = []byte(core.Redact(string(line)))
			_, _ = log.Write(line)
			var ev resultEvent
			if json.Unmarshal(bytes.TrimSpace(line), &ev) == nil {
				if ev.SessionID != "" && ev.SessionID != session {
					session = ev.SessionID
					_ = core.WriteFile(filepath.Join(jobDir(job), "session"), []byte(session), 0o600)
				}
				if ev.Type == "system" && ev.Subtype == "init" && modelName.MatchString(ev.Model) {
					*model = ev.Model
				}
				if ev.Type == "result" {
					result = &ev
				}
			}
		}
		if err != nil {
			return result
		}
	}
}

// supervise waits for the process to exit. A signal to the runner stops the
// whole process group: SIGINT first, then SIGTERM, then SIGKILL.
func supervise(cmd *exec.Cmd, sigs <-chan os.Signal) (stopped bool, err error) {
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	var escalate <-chan time.Time
	next := syscall.SIGTERM
	for {
		select {
		case <-sigs:
			if !stopped {
				stopped = true
				_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGINT)
				escalate = time.After(stopGrace)
			}
		case <-escalate:
			_ = syscall.Kill(-cmd.Process.Pid, next)
			next = syscall.SIGKILL
			escalate = time.After(stopGrace / 2)
		case err = <-done:
			return stopped, err
		}
	}
}

// outcome fills in a turn from how Claude ended and returns its state.
func outcome(turn *core.Turn, result *resultEvent, stderr string, stopped bool) string {
	if result != nil {
		turn.Result = result.Result
		for _, d := range result.Denials {
			turn.Denials = append(turn.Denials, describeDenial(d.Tool, d.Input))
		}
	}
	switch {
	case stopped:
		return core.Stopped
	case result == nil && turn.ExitCode <= 0: // no answer and no error: never "done"
		return core.Lost
	case result == nil:
		turn.Error = tail(stderr, 800)
		return core.Failed
	case result.IsError: // subtype can be "success" even here
		turn.Error, turn.Result = tail(result.Result, 800), ""
		if turn.Error == "" {
			turn.Error = result.Subtype
		}
		return core.Failed
	}
	return core.Done
}

// RunTurn runs Claude for one turn. It is the body of the detached runner,
// which inherits the turn and directory locks.
func RunTurn(name string, n int) error {
	sigs := make(chan os.Signal, 4)
	signal.Notify(sigs, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(sigs)
	signal.Ignore(syscall.SIGHUP)
	syscall.CloseOnExec(3) // Claude and its children must not keep the locks
	syscall.CloseOnExec(4)

	var m jobMeta
	if err := core.ReadJSON(filepath.Join(jobDir(name), "meta.json"), &m); err != nil {
		return err
	}
	td := turnDir(name, n)
	var turn core.Turn
	_ = core.ReadJSON(filepath.Join(td, "turn.json"), &turn)
	finish := func(state string) error {
		turn.State, turn.Finished = state, time.Now().UTC()
		return core.WriteJSON(filepath.Join(td, "result.json"), turn)
	}
	fail := func(err error) error {
		turn.Error, turn.ExitCode = core.Redact(err.Error()), -1
		return finish(core.Failed)
	}
	if stopRequested(td) {
		return finish(core.Stopped)
	}

	prompt, err := os.Open(filepath.Join(td, "prompt.txt"))
	if err != nil {
		return fail(err)
	}
	defer prompt.Close()
	events, err := os.OpenFile(filepath.Join(td, "events.jsonl"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return fail(err)
	}
	defer events.Close()

	claude := FindClaude()
	cmd := exec.Command(claude, claudeArgs(m.Allow, sessionID(name), turn.Model)...)
	var stderr bytes.Buffer
	pr, pw := io.Pipe()
	cmd.Env, cmd.Dir, cmd.Stdin, cmd.Stdout, cmd.Stderr = claudeEnv(claude), m.Dir, prompt, pw, &stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.WaitDelay = 10 * time.Second
	if err := cmd.Start(); err != nil {
		return fail(err)
	}

	release := func() {}
	if core.LoadConfig().Awake != "off" {
		release, _ = holdAwake()
	}
	defer release()

	read := make(chan *resultEvent, 1)
	// The turn is not touched again until the reader is done.
	go func() { read <- recordEvents(pr, events, name, &turn.Model) }()
	stopped, waitErr := supervise(cmd, sigs)
	_ = pw.Close()
	result := <-read

	errText := core.Redact(stderr.String())
	_ = core.WriteFile(filepath.Join(td, "stderr.log"), []byte(errText), 0o600)
	var exitErr *exec.ExitError
	if errors.As(waitErr, &exitErr) {
		turn.ExitCode = exitErr.ExitCode()
		if turn.ExitCode < 0 && result == nil && !stopped && !stopRequested(td) {
			return finish(core.Lost) // killed before answering
		}
	}
	state := outcome(&turn, result, errText, stopped || stopRequested(td))
	if state == core.Failed && core.IsAuthFailure(turn.Error) {
		if err := core.WriteFile(loginFailedPath(), nil, 0o600); err != nil {
			return err
		}
	}
	return finish(state)
}

func describeDenial(tool string, input map[string]any) string {
	for _, k := range []string{"command", "file_path", "url", "pattern"} {
		if v, ok := input[k].(string); ok {
			return tool + ": " + tail(v, 200)
		}
	}
	return tool
}

// JobEvents returns the complete lines of a turn's log from offset.
func JobEvents(name string, n int, offset int64) (*core.Events, error) {
	if !core.ValidName(name) {
		return nil, core.E("bad_name", "name", name)
	}
	out := &core.Events{Lines: []json.RawMessage{}, Offset: offset}
	f, err := os.Open(filepath.Join(turnDir(name, n), "events.jsonl"))
	if errors.Is(err, os.ErrNotExist) {
		return out, nil
	} else if err != nil {
		return nil, err
	}
	defer f.Close()
	if _, err := f.Seek(offset, io.SeekStart); err != nil {
		return nil, err
	}
	r := bufio.NewReader(f)
	for size := 0; size < 512<<10; {
		line, err := r.ReadBytes('\n')
		if err != nil {
			break // a partial line is read again next time
		}
		out.Offset += int64(len(line))
		if t := bytes.TrimSpace(line); json.Valid(t) {
			out.Lines = append(out.Lines, t)
			size += len(t)
		}
	}
	return out, nil
}
