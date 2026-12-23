package client

import (
	"context"
	"encoding/json"
	"io"
	"runtime"
	"time"

	"boxherd/internal/core"
)

// Status collects this machine's report.
func Status(ctx context.Context) *core.MachineStatus {
	cfg := core.LoadConfig()
	s := &core.MachineStatus{Version: core.Version, OS: runtime.GOOS, Arch: runtime.GOARCH, MemoryGB: memoryGB(), Awake: cfg.Awake, Running: runningJobs(), Metrics: collectMetrics(ctx)}
	var hb heartbeat
	if core.ReadJSON(core.Path("heartbeat.json"), &hb) == nil && time.Since(hb.Time) < 20*time.Second {
		s.Service, s.AwakeError = true, hb.AwakeError
	}
	// Said even when Claude does not work, so the token can still be removed.
	if hasToken() {
		s.Login = core.LoginToken
	}
	s.ClaudePath = FindClaude()
	if s.ClaudePath == "" {
		s.Problem = "claude_missing"
		return s
	}
	s.ClaudeVersion = claudeVersion(s.ClaudePath)
	s.LoggedIn = s.ClaudeVersion != "" && loggedIn(s.ClaudePath)
	if s.LoggedIn && s.Login == "" {
		s.Login = core.LoginOwn
	}
	switch {
	case s.ClaudeVersion == "":
		s.Problem = "claude_failing"
	case versionLess(s.ClaudeVersion, MinClaude):
		s.Problem = "claude_old"
	case !s.LoggedIn:
		s.Problem = "logged_out"
	}
	return s
}

// SetAwake changes the keep-awake mode.
func SetAwake(mode string) error {
	if mode != "off" && mode != "jobs" && mode != "always" {
		return core.E("bad_awake", "mode", mode)
	}
	c := core.LoadConfig()
	c.Awake = mode
	return c.Save()
}

// Serve answers one request from the host.
func Serve(in io.Reader, out io.Writer) error {
	var req core.Request
	var data any
	err := json.NewDecoder(io.LimitReader(in, 8<<20)).Decode(&req)
	if err == nil {
		data, err = dispatch(context.Background(), req)
	}
	res := core.Response{OK: err == nil}
	if err != nil {
		res.Error = core.AsError(err)
	} else if res.Data, err = json.Marshal(data); err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(res)
}

func dispatch(ctx context.Context, req core.Request) (any, error) {
	var p struct {
		Name   string        `json:"name"`
		Turn   int           `json:"turn"`
		Offset int64         `json:"offset"`
		Mode   string        `json:"mode"`
		Path   string        `json:"path"`
		Token  string        `json:"token"`
		Login  string        `json:"login"`
		Job    core.JobStart `json:"job"`
	}
	if len(req.Params) > 0 {
		if err := json.Unmarshal(req.Params, &p); err != nil {
			return nil, err
		}
	}
	if !core.LoadConfig().IsClient() {
		return nil, core.E("not_paired")
	}
	switch req.Op {
	case "status":
		return Status(ctx), nil
	case "setup":
		return Setup(ctx, SetupParams{Token: p.Token})
	case "logout":
		return Logout(ctx, LogoutParams{Login: p.Login})
	case "token.clear":
		return struct{}{}, ClearToken()
	case "awake":
		return struct{}{}, SetAwake(p.Mode)
	case "checkdir":
		dir, err := CheckDir(p.Path)
		return map[string]string{"path": dir}, err
	// A release before models ignores one in "job.start". Asking for it by
	// another name makes such a release say so.
	case "job.start", "job.start_model":
		return StartJob(p.Job)
	case "job.get":
		return GetJob(p.Name)
	case "job.events":
		return JobEvents(p.Name, p.Turn, p.Offset)
	case "job.stop":
		return StopJob(p.Name)
	case "leave":
		return struct{}{}, Leave()
	}
	return nil, core.E("unknown_op", "op", req.Op)
}
