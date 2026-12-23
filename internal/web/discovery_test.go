package web

import (
	"context"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"boxherd/internal/client"
	"boxherd/internal/core"
	"boxherd/internal/pairing"
)

func TestDiscoveryIsOffUntilSwitchedOn(t *testing.T) {
	a := newAPI(t)
	// Only a host can be found.
	a.fails("PUT", "/api/discovery", `{"on":true}`, http.StatusBadRequest, "not_host")
	a.call("POST", "/api/role", `{"role":"host"}`, nil)
	var v findView
	a.call("GET", "/api/discovery", "", &v)
	if v.On || a.s.find.get() != nil {
		t.Fatalf("listening without being asked: %+v", v)
	}
	a.call("PUT", "/api/settings", `{"name":"  Studio\u001b[2J  "}`, nil)
	var state stateView
	a.call("GET", "/api/state", "", &state)
	if state.Name != "Studio[2J" {
		t.Errorf("name = %q", state.Name)
	}

	a.call("PUT", "/api/discovery", `{"on":true}`, &v)
	if !v.On || v.Expires.IsZero() || len(v.Addresses) != 1 {
		t.Fatalf("view = %+v", v)
	}
	address := v.Addresses[0]
	offer, err := pairing.Ask(context.Background(), address, "new-mini")
	if err != nil {
		t.Fatal(err)
	}
	defer offer.Close()
	eventually(t, "the request", func() bool {
		a.call("GET", "/api/discovery", "", &v)
		return len(v.Requests) == 1
	})
	r := v.Requests[0]
	if r.Code != offer.Code || r.Name != "new-mini" || r.State != pairing.Waiting {
		t.Errorf("request = %+v", r)
	}
	a.fails("POST", "/api/discovery/requests/nope", `{"approve":true}`, http.StatusBadRequest, "request_gone")
	// An approval needs the session token like everything else.
	if code, _ := a.request("POST", "/api/discovery/requests/"+r.ID, `{"approve":true}`, func(req *http.Request) {
		req.Header.Del("Authorization")
	}); code != http.StatusUnauthorized {
		t.Errorf("approved without the token: %d", code)
	}

	// Switching off refuses what is waiting and stops listening.
	a.call("PUT", "/api/discovery", `{"on":false}`, &v)
	if v.On {
		t.Errorf("view = %+v", v)
	}
	if m := <-offer.Messages(); core.AsError(pairing.HostError(m.Error)).Code != "request_rejected" {
		t.Errorf("host said %+v", m)
	}
	<-a.s.find.get().Done()
	if c, err := net.Dial("tcp", address); err == nil {
		_ = c.Close()
		t.Error("still listening")
	}
	a.call("PUT", "/api/discovery", `{"on":true}`, &v)
	if !v.On || len(v.Requests) != 0 {
		t.Errorf("switched on again: %+v", v)
	}
}

func TestJoinAFoundHostWaitsForTheCode(t *testing.T) {
	a := newAPI(t)
	var asked client.JoinOptions
	a.s.sys.join = func(ctx context.Context, o client.JoinOptions) (*client.JoinResult, error) {
		asked = o
		o.Stage("compare")
		if err := o.Confirm(ctx, client.Compare{Code: "123456", Host: "studio", Addr: "100.64.0.1"}); err != nil {
			return nil, core.E("cancelled")
		}
		o.Stage("waiting_approval")
		return &client.JoinResult{Alias: o.Alias, Host: "100.64.0.1"}, nil
	}
	a.s.sys.scan = func(context.Context) []pairing.Found {
		return []pairing.Found{{Info: pairing.Info{Name: "studio", HostID: "h-1", Version: "1"}, Addr: "100.64.0.1", Port: 47771, Tailscale: true}}
	}
	if _, got := a.request("POST", "/api/scan", "", nil); !strings.Contains(got, `"name":"studio"`) {
		t.Errorf("scan: %s", got)
	}
	var plan joinPlan
	a.call("POST", "/api/join/plan", `{"address":"100.64.0.1:47771"}`, &plan)
	if plan.LAN || plan.HostAddrs[0] != "100.64.0.1" {
		t.Errorf("plan = %+v", plan)
	}
	a.call("POST", "/api/join/plan", `{"address":"192.168.1.9"}`, &plan)
	if !plan.LAN {
		t.Errorf("plan over the local network = %+v", plan)
	}
	for _, bad := range []string{`{"address":"rm -rf"}`, `{"address":"bh1.x"}`, `{"address":"10.0.0.1","invite":"bh1.x"}`} {
		a.fails("POST", "/api/join/plan", bad, http.StatusBadRequest, "bad_address")
		a.fails("POST", "/api/join", bad, http.StatusBadRequest, "bad_address")
	}

	a.fails("POST", "/api/join/confirm", `{"code":"123456"}`, http.StatusBadRequest, "request_gone")
	a.call("POST", "/api/join", `{"address":"100.64.0.1","alias":"mini"}`, nil)
	var v joinView
	eventually(t, "the code", func() bool {
		a.call("GET", "/api/join", "", &v)
		return v.Compare != nil
	})
	if asked.Address != "100.64.0.1:0" || asked.Invite != "" {
		t.Errorf("options = %+v", asked)
	}
	a.fails("POST", "/api/join/confirm", `{"code":"000000"}`, http.StatusBadRequest, "request_gone")
	a.call("GET", "/api/join", "", &v)
	if v.State != "running" || v.Stage != "compare" {
		t.Errorf("went on without the right code: %+v", v)
	}
	a.call("POST", "/api/join/confirm", `{"code":"123456"}`, nil)
	eventually(t, "the join", func() bool {
		a.call("GET", "/api/join", "", &v)
		return v.State == "done"
	})

	// Closing the server ends a comparison nobody answered.
	a.call("DELETE", "/api/join", "", nil)
	a.call("POST", "/api/join", `{"address":"100.64.0.1","alias":"mini"}`, nil)
	<-a.s.join.stop()
	if got := a.s.join.get(); got.State != "error" {
		t.Errorf("after closing: %+v", got)
	}
}

func TestDiscoveryTellsWhenTooManyHaveTried(t *testing.T) {
	a := newAPI(t)
	a.call("POST", "/api/role", `{"role":"host"}`, nil)
	var v findView
	a.call("PUT", "/api/discovery", `{"on":true}`, &v)
	if v.TooMany {
		t.Fatal("too many already")
	}
	for range 20 {
		o, err := pairing.Ask(context.Background(), v.Addresses[0], "stranger")
		if err != nil {
			break
		}
		o.Close()
		time.Sleep(30 * time.Millisecond)
	}
	a.call("GET", "/api/discovery", "", &v)
	if !v.TooMany {
		t.Errorf("view = %+v", v)
	}
	// Switching off and on starts again.
	a.call("PUT", "/api/discovery", `{"on":false}`, nil)
	a.call("PUT", "/api/discovery", `{"on":true}`, &v)
	if v.TooMany {
		t.Error("still too many")
	}
}
