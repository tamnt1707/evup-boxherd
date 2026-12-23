package web

import (
	"net/http"
	"sync"
	"time"

	"boxherd/internal/core"
	"boxherd/internal/host"
	"boxherd/internal/pairing"
)

// findState holds the listener of a findable host. A finished one is kept until
// the next, so that the UI can still show how its requests ended.
type findState struct {
	mu       sync.Mutex
	listener *pairing.Listener
}

func (f *findState) get() *pairing.Listener {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.listener
}

type findView struct {
	On        bool              `json:"on"`
	Expires   time.Time         `json:"expires,omitzero"`
	Addresses []string          `json:"addresses"` // to type on a machine that does not list this host
	Requests  []pairing.Request `json:"requests"`
	// TooMany is set once a join was refused for the number of attempts.
	TooMany bool `json:"too_many"`
}

func viewFind(l *pairing.Listener) findView {
	v := findView{Addresses: []string{}, Requests: []pairing.Request{}}
	if l == nil {
		return v
	}
	v.Requests = l.Requests()
	if v.On = l.Listening(); v.On {
		v.Expires, v.TooMany = l.Expires, l.Exhausted()
		for _, a := range l.Addrs {
			switch {
			case !a.Is4(): // too long to type, and every machine here has IPv4
			case l.Port == pairing.Port:
				v.Addresses = append(v.Addresses, a.String())
			default:
				v.Addresses = append(v.Addresses, pairing.Address(a.String(), l.Port))
			}
		}
	}
	return v
}

func (s *server) getDiscovery(*http.Request) (any, error) {
	// A machine that is no host has nothing to be found.
	if !core.LoadConfig().IsHost() {
		return viewFind(nil), nil
	}
	return viewFind(s.find.get()), nil
}

// putDiscovery switches "let new machines find this one" on or off. It is never
// saved: after a restart it is off.
func (s *server) putDiscovery(r *http.Request) (any, error) {
	var in struct {
		On bool `json:"on"`
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	h, err := s.openHost()
	if err != nil {
		return nil, err
	}
	f := &s.find
	f.mu.Lock()
	defer f.mu.Unlock()
	switch {
	case !in.On:
		if f.listener != nil {
			f.listener.Close()
		}
	case f.listener == nil || !f.listener.Listening():
		if f.listener != nil {
			<-f.listener.Closed() // its port is free only then
		}
		// It outlives the request that switched it on.
		l, err := h.Findable(s.ctx, host.FindOptions{})
		if err != nil {
			return nil, err
		}
		f.listener = l
	}
	return viewFind(f.listener), nil
}

// postDecision approves or rejects one request.
func (s *server) postDecision(r *http.Request) (any, error) {
	var in struct {
		Approve bool `json:"approve"`
	}
	if err := decode(r, &in); err != nil {
		return nil, err
	}
	l := s.find.get()
	if l == nil {
		return nil, core.E("request_gone")
	}
	return ok, l.Decide(r.PathValue("id"), in.Approve)
}
