package web

import (
	"context"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"boxherd/internal/client"
	"boxherd/internal/core"
)

const clientMaxAge = 8 * time.Second

// clientCache avoids running the Claude Code checks on every poll.
type clientCache struct {
	mu     sync.Mutex
	at     time.Time
	report *core.MachineStatus
}

func (c *clientCache) clear() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.at = time.Time{}
}

type clientView struct {
	Paired    bool                `json:"paired"`
	Alias     string              `json:"alias"`
	HostAddr  string              `json:"host_addr"`
	SSHOn     bool                `json:"ssh_on"`
	Report    *core.MachineStatus `json:"report,omitempty"`
	AwakeMode string              `json:"awake"`
}

func (s *server) getClient(r *http.Request) (any, error) {
	cfg := core.LoadConfig()
	v := clientView{Paired: cfg.IsClient(), Alias: cfg.Pairing().Alias, HostAddr: cfg.Pairing().Host, AwakeMode: cfg.Awake}
	if !v.Paired {
		return v, nil
	}
	command, err := s.sys.sshCommand()
	v.SSHOn = err == nil && command == ""
	s.status.mu.Lock()
	defer s.status.mu.Unlock()
	if time.Since(s.status.at) >= clientMaxAge {
		s.status.report, s.status.at = s.sys.clientStatus(r.Context()), time.Now()
	}
	v.Report = s.status.report
	return v, nil
}

func (s *server) putClientAwake(r *http.Request) (any, error) {
	var in struct {
		Mode string `json:"mode"`
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !core.LoadConfig().IsClient() {
		return nil, core.E("not_paired")
	}
	defer s.status.clear()
	return ok, client.SetAwake(in.Mode)
}

func (s *server) postLeave(*http.Request) (any, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !core.LoadConfig().IsClient() {
		return nil, core.E("not_paired")
	}
	defer s.status.clear()
	return ok, s.sys.leave()
}

type joinPlan struct {
	Alias      string    `json:"alias"`
	HostAddrs  []string  `json:"host_addrs"`
	Expires    time.Time `json:"expires"`
	SSHCommand string    `json:"ssh_command"` // "" when the SSH server is already on
}

// postJoinPlan lists what joining would change, before anything is changed.
func (s *server) postJoinPlan(r *http.Request) (any, error) {
	var in struct {
		Invite string `json:"invite"`
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	invite, err := core.ParseInvite(in.Invite)
	if err != nil {
		return nil, err
	}
	expires := time.Unix(invite.Expires, 0).UTC()
	if time.Now().After(expires) {
		return nil, core.E("invite_expired")
	}
	if client.OwnInvite(invite) {
		return nil, core.E("own_invite")
	}
	command, err := s.sys.sshCommand()
	if err != nil {
		return nil, err
	}
	name, _ := os.Hostname()
	name, _, _ = strings.Cut(name, ".")
	return joinPlan{Alias: core.Slug(name), HostAddrs: invite.Addrs, Expires: expires, SSHCommand: command}, nil
}

type joinView struct {
	State   string             `json:"state"` // idle, running, done, error
	Stage   string             `json:"stage,omitempty"`
	Command string             `json:"command,omitempty"` // for the manual SSH step
	Result  *client.JoinResult `json:"result,omitempty"`
	Error   *core.Error        `json:"error,omitempty"`
}

type joinState struct {
	mu     sync.Mutex
	view   joinView
	cancel context.CancelFunc
}

func (j *joinState) get() joinView {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.view.State == "" {
		return joinView{State: "idle"}
	}
	return j.view
}

func (s *server) postJoin(r *http.Request) (any, error) {
	var in struct {
		Invite string `json:"invite"`
		Alias  string `json:"alias"`
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	if in.Alias != "" && !core.ValidName(in.Alias) {
		return nil, core.E("bad_name", "name", in.Alias)
	}
	invite, err := core.ParseInvite(in.Invite)
	if err != nil {
		return nil, err
	}
	if client.OwnInvite(invite) {
		return nil, core.E("own_invite")
	}
	command, err := s.sys.sshCommand()
	if err != nil {
		return nil, err
	}

	j := &s.join
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.view.State == "running" {
		return j.view, nil
	}
	ctx, cancel := context.WithTimeout(s.ctx, 10*time.Minute)
	j.view, j.cancel = joinView{State: "running", Stage: "connecting", Command: command}, cancel
	go func() {
		defer cancel()
		result, err := s.sys.join(ctx, client.JoinOptions{
			Invite:  in.Invite,
			Alias:   in.Alias,
			Elevate: s.sys.elevate,
			Stage: func(stage string) {
				j.mu.Lock()
				defer j.mu.Unlock()
				j.view.Stage = stage
			},
		})
		s.status.clear()
		j.mu.Lock()
		defer j.mu.Unlock()
		if err != nil {
			j.view = joinView{State: "error", Stage: j.view.Stage, Error: redacted(err)}
			return
		}
		j.view = joinView{State: "done", Stage: j.view.Stage, Result: result}
	}()
	return j.view, nil
}

func (s *server) getJoin(*http.Request) (any, error) { return s.join.get(), nil }

// deleteJoin cancels a running join, or clears a finished one.
func (s *server) deleteJoin(*http.Request) (any, error) {
	j := &s.join
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.view.State == "running" {
		j.cancel()
		return ok, nil
	}
	j.view = joinView{}
	return ok, nil
}
