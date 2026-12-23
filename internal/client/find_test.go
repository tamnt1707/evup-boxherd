package client

import (
	"context"
	"testing"

	"golang.org/x/crypto/ssh"

	"boxherd/internal/core"
)

func TestAPairedClientRefusesAnotherHost(t *testing.T) {
	isolate(t)
	known, fake := testPublicKey(t), testPublicKey(t)
	parse := func(s string) ssh.PublicKey {
		k, _, _, _, err := ssh.ParseAuthorizedKey([]byte(s))
		if err != nil {
			t.Fatal(err)
		}
		return k
	}
	if err := checkPaired(core.Config{}, "h-any", parse(fake)); err != nil {
		t.Errorf("unpaired: %v", err)
	}
	cfg := core.Config{Paired: &core.Pairing{HostID: "h-1", Host: "100.64.0.1"}}
	if err := core.SetAuthorizedKey(core.AuthorizedKeysPath(), "boxherd:h-1", `from="100.64.0.1" `+known+" boxherd:h-1"); err != nil {
		t.Fatal(err)
	}
	if err := checkPaired(cfg, "h-1", parse(known)); err != nil {
		t.Errorf("the same host again: %v", err)
	}
	// Its ID is no secret: a probe tells it to anyone.
	for _, id := range []string{"h-2", "h-1"} {
		if err := checkPaired(cfg, id, parse(fake)); err == nil || core.AsError(err).Code != "already_paired" {
			t.Errorf("another key as %s: %v", id, err)
		}
	}
}

func TestJoinFoundNeedsConfirm(t *testing.T) {
	isolate(t)
	_, err := Join(context.Background(), JoinOptions{Address: "127.0.0.1:1", Alias: "mini"})
	if core.AsError(err).Code != "confirm_required" {
		t.Errorf("err = %v", err)
	}
}
