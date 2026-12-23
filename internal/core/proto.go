package core

import (
	"encoding/json"
	"time"
)

// Request is what the host writes to `boxherd agent` on a client.
type Request struct {
	Op     string          `json:"op"`
	Params json.RawMessage `json:"params,omitempty"`
}

// Response is what the client writes back.
type Response struct {
	OK    bool            `json:"ok"`
	Data  json.RawMessage `json:"data,omitempty"`
	Error *Error          `json:"error,omitempty"`
}

// MachineStatus is a client's report about itself.
type MachineStatus struct {
	Version       string    `json:"version"`
	OS            string    `json:"os"`
	Arch          string    `json:"arch"`
	MemoryGB      int       `json:"memory_gb"`
	ClaudePath    string    `json:"claude_path"`
	ClaudeVersion string    `json:"claude_version"`
	LoggedIn      bool      `json:"logged_in"`
	Login         string    `json:"login,omitempty"`   // LoginToken, LoginOwn or "" when there is none
	Problem       string    `json:"problem,omitempty"` // claude_missing, claude_old, claude_failing, logged_out
	Awake         string    `json:"awake"`
	AwakeError    string    `json:"awake_error,omitempty"`
	Service       bool      `json:"service"`
	Running       []JobInfo `json:"running"`
	Metrics       *Metrics  `json:"metrics,omitempty"`
}

// How Claude Code on a machine is signed in.
const (
	LoginToken = "token" // with the token the host shares
	LoginOwn   = "own"   // with the login of the machine's user
)

// Metrics is a snapshot of a machine's load. A value that could not be read is zero.
type Metrics struct {
	CPUPercent     float64 `json:"cpu_percent"` // of all CPUs together, 0 to 100
	CPUs           int     `json:"cpus"`
	Load1          float64 `json:"load1"`
	MemTotalBytes  uint64  `json:"mem_total_bytes"`
	MemUsedBytes   uint64  `json:"mem_used_bytes"`
	DiskTotalBytes uint64  `json:"disk_total_bytes"` // of the file system holding the home directory
	DiskFreeBytes  uint64  `json:"disk_free_bytes"`
	UptimeSeconds  int64   `json:"uptime_seconds"`
}

// Job states.
const (
	Running = "running"
	Done    = "done"
	Failed  = "failed"
	Stopped = "stopped"
	Lost    = "lost"
)

// Turn is one prompt and its outcome.
type Turn struct {
	N      int    `json:"n"`
	State  string `json:"state"`
	Prompt string `json:"prompt"`
	Model  string `json:"model,omitempty"` // what Claude said it ran on, else what was asked
	Result string `json:"result,omitempty"`
	// SignedOut says the turn failed for want of a login. The host sets it.
	SignedOut bool      `json:"signed_out,omitempty"`
	Error     string    `json:"error,omitempty"`
	Denials   []string  `json:"denials,omitempty"`
	ExitCode  int       `json:"exit_code"`
	Started   time.Time `json:"started"`
	Finished  time.Time `json:"finished,omitzero"`
}

// JobInfo describes a job and, when asked for, its turns.
type JobInfo struct {
	Name      string    `json:"name"`
	Dir       string    `json:"dir"`
	State     string    `json:"state"`
	SessionID string    `json:"session_id,omitempty"`
	Started   time.Time `json:"started"`
	Turns     []Turn    `json:"turns,omitempty"`
}

// JobStart asks a client to start a job or continue one.
type JobStart struct {
	Name     string   `json:"name"`
	Prompt   string   `json:"prompt"`
	Dir      string   `json:"dir,omitempty"`
	Allow    []string `json:"allow,omitempty"`
	Worktree bool     `json:"worktree,omitempty"`
	Model    string   `json:"model,omitempty"` // "": the default, or on a reply the job's own
	Reply    bool     `json:"reply,omitempty"`
}

// Events is a slice of a turn's event log.
type Events struct {
	Lines  []json.RawMessage `json:"lines"`
	Offset int64             `json:"offset"`
}
