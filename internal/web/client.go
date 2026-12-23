package web

import (
	"context"
	"net"
	"net/http"
	"net/netip"
	"sync"
	"time"

	"boxherd/internal/client"
	"boxherd/internal/core"
	"boxherd/internal/pairing"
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
	Expires    time.Time `json:"expires,omitzero"` // of an invite
	SSHCommand string    `json:"ssh_command"`      // "" when the SSH server is already on
	// LAN is set when the host's key will also be accepted from this network's
	// subnet.
	LAN bool `json:"lan"`
}

// joinTarget is how to reach the host: the invite it gave, or its address.
type joinTarget struct {
	Invite  string `json:"invite"`
	Address string `json:"address"`
}

// resolve checks the target and returns the address to dial, "" for an invite.
func (t joinTarget) resolve() (address string, invite core.Invite, err error) {
	if t.Address != "" {
		address, ok := pairing.Target(t.Address, pairing.Local().Port)
		if !ok || t.Invite != "" {
			return "", invite, core.E("bad_address", "addr", t.Address)
		}
		return address, invite, nil
	}
	if invite, err = core.ParseInvite(t.Invite); err != nil {
		return "", invite, err
	}
	if client.OwnInvite(invite) {
		return "", invite, core.E("own_invite")
	}
	return "", invite, nil
}

// postJoinPlan lists what joining would change, before anything is changed.
func (s *server) postJoinPlan(r *http.Request) (any, error) {
	var in joinTarget
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	address, invite, err := in.resolve()
	if err != nil {
		return nil, err
	}
	plan := joinPlan{Alias: core.Slug(core.ComputerName())}
	if address != "" {
		host, _, err := net.SplitHostPort(address)
		if err != nil {
			return nil, err
		}
		ip, err := netip.ParseAddr(host)
		plan.HostAddrs, plan.LAN = []string{host}, err != nil || !pairing.IsTailscale(ip)
	} else {
		plan.Expires = time.Unix(invite.Expires, 0).UTC()
		if time.Now().After(plan.Expires) {
			return nil, core.E("invite_expired")
		}
		plan.HostAddrs, plan.LAN = invite.Addrs, !client.HasTailscale()
	}
	if plan.SSHCommand, err = s.sys.sshCommand(); err != nil {
		return nil, err
	}
	return plan, nil
}

type joinView struct {
	State   string             `json:"state"` // idle, running, done, error
	Stage   string             `json:"stage,omitempty"`
	Command string             `json:"command,omitempty"` // for the manual SSH step
	Compare *client.Compare    `json:"compare,omitempty"` // with a host found on the network
	Result  *client.JoinResult `json:"result,omitempty"`
	Error   *core.Error        `json:"error,omitempty"`
}

type joinState struct {
	mu        sync.Mutex
	view      joinView
	cancel    context.CancelFunc
	confirmed chan struct{} // closed when the person says the codes match
	done      chan struct{} // closed when the join has returned
}

// stop cancels a running join and returns a channel that closes when it has.
func (j *joinState) stop() <-chan struct{} {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.done == nil {
		done := make(chan struct{})
		close(done)
		return done
	}
	j.cancel()
	return j.done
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
		joinTarget
		Alias string `json:"alias"`
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	if in.Alias != "" && !core.ValidName(in.Alias) {
		return nil, core.E("bad_name", "name", in.Alias)
	}
	address, _, err := in.resolve()
	if err != nil {
		return nil, err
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
	confirmed, done := make(chan struct{}), make(chan struct{})
	j.confirmed, j.done = confirmed, done
	go func() {
		defer close(done)
		defer cancel()
		result, err := s.sys.join(ctx, client.JoinOptions{
			Invite:  in.Invite,
			Address: address,
			Alias:   in.Alias,
			Elevate: s.sys.elevate,
			Stage: func(stage string) {
				j.mu.Lock()
				defer j.mu.Unlock()
				j.view.Stage = stage
			},
			Confirm: func(ctx context.Context, c client.Compare) error {
				j.mu.Lock()
				j.view.Compare = &c
				j.mu.Unlock()
				select {
				case <-confirmed:
					return nil
				case <-ctx.Done():
					return ctx.Err()
				}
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

// postJoinConfirm says that the host shows the same code. The code is sent
// back, so that the answer cannot apply to a comparison the person has not seen.
func (s *server) postJoinConfirm(r *http.Request) (any, error) {
	var in struct {
		Code string `json:"code"`
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	j := &s.join
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.view.State != "running" || j.view.Compare == nil || j.view.Compare.Code != in.Code {
		return nil, core.E("request_gone")
	}
	if j.confirmed != nil {
		close(j.confirmed)
		j.confirmed = nil
	}
	return ok, nil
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

func (s *server) postScan(r *http.Request) (any, error) {
	return map[string]any{"hosts": s.sys.scan(r.Context())}, nil
}
