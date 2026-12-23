package cli

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"boxherd/internal/client"
	"boxherd/internal/core"
	"boxherd/internal/i18n"
)

// What was typed before the code was on screen does not confirm it.
func TestTypedAheadDoesNotConfirmTheCode(t *testing.T) {
	var out bytes.Buffer
	var shownAtDiscard []string
	a := &app{ctx: context.Background(), p: i18n.New("en"), IO: IO{
		In: strings.NewReader("1\ny\n"), Out: &out, Err: &out, InTTY: true,
		Discard: func() { shownAtDiscard = append(shownAtDiscard, out.String()) },
	}}
	// An earlier question leaves the "y" in the buffer.
	if line, err := a.readLine(a.ctx); err != nil || line != "1" {
		t.Fatal(line, err)
	}
	err := a.compareCode(context.Background(), client.Compare{Code: "123456", Host: "studio"})
	if err == nil || core.AsError(err).Code != "cancelled" {
		t.Errorf("typed ahead, and confirmed: %v", err)
	}
	// The terminal's own queue is emptied before the code is shown.
	if len(shownAtDiscard) != 1 || strings.Contains(shownAtDiscard[0], "123 456") {
		t.Errorf("discards: %q", shownAtDiscard)
	}
	if !strings.Contains(out.String(), "123 456") {
		t.Errorf("output: %s", out.String())
	}
}
