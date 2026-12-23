package web

import (
	"net/http"
	"sync"
	"time"

	"boxherd/internal/core"
	"boxherd/internal/host"
)

// operation is a slow action that the UI polls.
type operation struct {
	ID      string      `json:"id"`
	Machine string      `json:"machine"`
	State   string      `json:"state"` // running, done, error
	Result  any         `json:"result,omitempty"`
	Error   *core.Error `json:"error,omitempty"`
	Started time.Time   `json:"started"`
}

type operations struct {
	mu   sync.Mutex
	byID map[string]*operation
}

// start runs f in the background, unless one is already running for machine.
func (o *operations) start(machine string, f func() (any, error)) operation {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.byID == nil {
		o.byID = map[string]*operation{}
	}
	for _, op := range o.byID {
		if op.Machine == machine && op.State == "running" {
			return *op
		}
	}
	op := &operation{ID: core.RandomHex(8), Machine: machine, State: "running", Started: time.Now().UTC()}
	o.byID[op.ID] = op
	started := *op
	go func() {
		result, err := f()
		o.mu.Lock()
		defer o.mu.Unlock()
		if err != nil {
			op.State, op.Error = "error", redacted(err)
			return
		}
		op.State, op.Result = "done", result
	}()
	return started
}

func (s *server) postSetup(r *http.Request) (any, error) {
	var in struct {
		UseToken bool `json:"use_token"`
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	h, err := s.openHost()
	if err != nil {
		return nil, err
	}
	alias := r.PathValue("alias")
	if _, err := h.Store.Machine(alias); err != nil {
		return nil, err
	}
	if in.UseToken && host.Token() == "" {
		return nil, core.E("no_token")
	}
	return s.ops.start(alias, func() (any, error) {
		res, err := h.Setup(s.ctx, alias, in.UseToken)
		s.refresh(h, 0)
		return res, err
	}), nil
}

func (s *server) getOperation(r *http.Request) (any, error) {
	s.ops.mu.Lock()
	defer s.ops.mu.Unlock()
	op, found := s.ops.byID[r.PathValue("id")]
	if !found {
		return nil, core.E("not_found")
	}
	return *op, nil
}

// inviteState holds the one invite that the UI has open.
type inviteState struct {
	mu      sync.Mutex
	current *host.Invitation
}

func (i *inviteState) cancel() {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.current != nil {
		i.current.Cancel()
	}
}

type inviteView struct {
	Active  bool        `json:"active"`
	Invite  string      `json:"invite,omitempty"`
	Expires time.Time   `json:"expires,omitzero"`
	Alias   string      `json:"alias,omitempty"` // of the machine that joined
	Error   *core.Error `json:"error,omitempty"`
}

func viewInvite(i *host.Invitation) inviteView {
	if i == nil {
		return inviteView{}
	}
	finished, alias, err := i.State()
	if !finished {
		return inviteView{Active: true, Invite: i.Code, Expires: i.Expires}
	}
	return inviteView{Alias: alias, Error: redacted(err), Expires: i.Expires}
}

func (s *server) postInvite(*http.Request) (any, error) {
	h, err := s.openHost()
	if err != nil {
		return nil, err
	}
	s.invite.mu.Lock()
	defer s.invite.mu.Unlock()
	if old := s.invite.current; old != nil {
		old.Cancel()
	}
	// The invite outlives the request that created it.
	invitation, err := h.Invite(s.ctx)
	if err != nil {
		return nil, err
	}
	s.invite.current = invitation
	return viewInvite(invitation), nil
}

func (s *server) getInvite(*http.Request) (any, error) {
	s.invite.mu.Lock()
	defer s.invite.mu.Unlock()
	return viewInvite(s.invite.current), nil
}

func (s *server) deleteInvite(*http.Request) (any, error) {
	s.invite.mu.Lock()
	defer s.invite.mu.Unlock()
	if s.invite.current != nil {
		s.invite.current.Cancel()
		s.invite.current = nil
	}
	return ok, nil
}
