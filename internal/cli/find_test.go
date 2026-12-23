package cli_test

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"boxherd/internal/cli"
	"boxherd/internal/pairing"
	"boxherd/internal/testenv"
)

// output collects what a running command writes.
type output struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (o *output) Write(p []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.b.Write(p)
}

func (o *output) String() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.b.String()
}

// wait returns the first match of re, with its groups.
func (o *output) wait(t *testing.T, re string) []string {
	t.Helper()
	r := regexp.MustCompile(re)
	for end := time.Now().Add(20 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if m := r.FindStringSubmatch(o.String()); m != nil {
			return m
		}
		if time.Now().After(end) {
			t.Fatalf("no %q in:\n%s", re, o.String())
		}
	}
}

// accepting is `boxherd accept` running on the host.
type accepting struct {
	in       *io.PipeWriter
	out, err output
	code     chan int
	port     string
}

func accept(t *testing.T) *accepting {
	t.Helper()
	r, w := io.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	a := &accepting{in: w, code: make(chan int, 1)}
	go func() {
		a.code <- cli.Run(ctx, []string{"accept", "--json"}, cli.IO{In: r, Out: &a.out, Err: &a.err, InTTY: true})
	}()
	t.Cleanup(func() {
		cancel()
		_ = w.Close()
		select {
		case code := <-a.code:
			a.code <- code
		case <-time.After(20 * time.Second):
			t.Error("accept did not stop")
		}
	})
	a.port = a.out.wait(t, `"port":(\d+)`)[1]
	return a
}

func (a *accepting) exit(t *testing.T) int {
	t.Helper()
	select {
	case code := <-a.code:
		a.code <- code
		return code
	case <-time.After(20 * time.Second):
		t.Fatalf("accept still runs:\n%s%s", a.out.String(), a.err.String())
		return 0
	}
}

// joining is `boxherd join <address>` running on a new machine.
type joining struct {
	cmd      *exec.Cmd
	in       io.WriteCloser
	out, err output
}

func joinAt(t *testing.T, c *testenv.Client, port string, env ...string) *joining {
	t.Helper()
	j := &joining{cmd: c.Terminal("join", "127.0.0.1:"+port, "--alias", "mini", "--yes")}
	j.cmd.Env = append(j.cmd.Env, env...)
	j.cmd.Stdout, j.cmd.Stderr = &j.out, &j.err
	in, err := j.cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	j.in = in
	if err := j.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = j.cmd.Process.Kill() })
	return j
}

func (j *joining) exit(t *testing.T) int {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = j.cmd.Wait() // the exit code is read below
	}()
	select {
	case <-done:
		return j.cmd.ProcessState.ExitCode()
	case <-time.After(30 * time.Second):
		t.Fatalf("join still runs:\n%s%s", j.out.String(), j.err.String())
		return 0
	}
}

const codeLine = `Code: (\d{3} \d{3})`

// codes checks that both sides show the same code, and waits for both questions.
func codes(t *testing.T, a *accepting, j *joining) {
	t.Helper()
	mine, theirs := j.err.wait(t, codeLine)[1], a.err.wait(t, codeLine)[1]
	if mine != theirs {
		t.Fatalf("codes differ: client %s, host %s", mine, theirs)
	}
	a.err.wait(t, `Approve it\?`)
	j.err.wait(t, `Join it\?`)
}

// untouched fails when anything on the machine changed.
func untouched(t *testing.T, c *testenv.Client) {
	t.Helper()
	for _, file := range [][]string{{".ssh", "authorized_keys"}, {".boxherd", "config.json"}} {
		if got := c.Read(file...); got != "" {
			t.Errorf("%v: %s", file, got)
		}
	}
}

func TestJoinAHostFoundOnTheNetwork(t *testing.T) {
	testenv.Home(t)
	ok(t, "init")
	for _, tt := range []struct{ name, lan, from string }{
		{"over Tailscale", "BOXHERD_LAN=", `from="127.0.0.1",restrict,pty `},
		{"over the local network", "BOXHERD_LAN=127.0.0.1/8", `from="127.0.0.1,127.0.0.0/8",restrict,pty `},
	} {
		c := testenv.NewClient(t)
		a := accept(t)
		j := joinAt(t, c, a.port, tt.lan)
		codes(t, a, j)
		untouched(t, c)
		fmt.Fprintln(a.in, "y")
		time.Sleep(200 * time.Millisecond)
		untouched(t, c) // the host's approval alone changes nothing
		fmt.Fprintln(j.in, "y")
		if code := j.exit(t); code != 0 {
			t.Fatalf("%s: join exit %d\n%s", tt.name, code, j.err.String())
		}
		if code := a.exit(t); code != 0 {
			t.Fatalf("%s: accept exit %d\n%s%s", tt.name, code, a.out.String(), a.err.String())
		}
		if got := c.Read(".ssh", "authorized_keys"); !strings.HasPrefix(got, tt.from) {
			t.Errorf("%s: authorized_keys = %s", tt.name, got)
		}
		alias := a.out.wait(t, `"alias":"([a-z0-9-]+)"`)[1]
		if got := ok(t, "ls"); !strings.Contains(got, alias) {
			t.Errorf("%s: ls = %s", tt.name, got)
		}
		ok(t, "forget", alias, "--yes")
	}
}

func TestARequestNotConfirmedChangesNothing(t *testing.T) {
	testenv.Home(t)
	ok(t, "init")
	for _, name := range []string{"host rejects", "client says no", "client leaves", "host stops"} {
		c := testenv.NewClient(t)
		a := accept(t)
		j := joinAt(t, c, a.port)
		codes(t, a, j)
		switch name {
		case "host rejects":
			fmt.Fprintln(j.in, "y")
			fmt.Fprintln(a.in, "n")
			if j.exit(t) == 0 || !strings.Contains(j.err.String(), "did not accept") {
				t.Errorf("%s: %s", name, j.err.String())
			}
		case "client says no":
			fmt.Fprintln(j.in, "n")
			if j.exit(t) == 0 {
				t.Errorf("%s: join succeeded", name)
			}
			a.err.wait(t, "no longer waiting")
		case "client leaves":
			fmt.Fprintln(a.in, "y")
			_ = j.cmd.Process.Kill()
			j.exit(t)
			a.err.wait(t, "no longer waiting")
		case "host stops":
			fmt.Fprintln(j.in, "y")
			_ = a.in.Close()
			if j.exit(t) == 0 {
				t.Errorf("%s: join succeeded", name)
			}
		}
		untouched(t, c)
		if got := decode[[]machine](t, ok(t, "ls", "--json")); len(got) != 0 {
			t.Errorf("%s: the host recorded %+v", name, got)
		}
	}
}

func TestJoiningAHostNeedsAPerson(t *testing.T) {
	testenv.Home(t)
	ok(t, "init")
	c := testenv.NewClient(t)
	// --yes does not stand in for comparing the code.
	stdout, _, exit := c.Boxherd("join", "127.0.0.1:1", "--yes", "--json")
	if exit == 0 || !strings.Contains(stdout, "confirm_required") {
		t.Errorf("join without a terminal: %d %s", exit, stdout)
	}
	if stdout, _, _ := boxherd(t, "", "accept", "--json"); !strings.Contains(stdout, "confirm_required") {
		t.Errorf("accept without a terminal: %s", stdout)
	}
	// Listing works anywhere, and finds nothing when nothing listens.
	stdout, _, exit = c.Boxherd("join", "--list", "--json")
	if exit != 0 || !strings.Contains(stdout, `"hosts": []`) {
		t.Errorf("list: %d %s", exit, stdout)
	}
}

func TestListHosts(t *testing.T) {
	testenv.Home(t)
	ok(t, "init")
	c := testenv.NewClient(t)
	a := accept(t)
	env := c.Terminal("join", "--list", "--json")
	env.Env = append(env.Env, "BOXHERD_PEERS=127.0.0.1", "BOXHERD_DISCOVERY_PORT="+a.port)
	stdout, err := env.Output()
	if err != nil || !strings.Contains(string(stdout), `"host_id": "h-`) || !strings.Contains(string(stdout), `"addr": "127.0.0.1"`) {
		t.Errorf("list: %v %s", err, stdout)
	}
}

// A machine lists another machine's public host key before its own: the host
// must not take it for that machine.
func TestAClientCannotTakeOverARecordedMachine(t *testing.T) {
	testenv.Home(t)
	ok(t, "init")
	victim := pair(t, "victim")
	before := ok(t, "ls", "--json")
	known, err := os.ReadFile(os.Getenv("BOXHERD_HOME") + "/known_hosts")
	if err != nil {
		t.Fatal(err)
	}

	attacker := testenv.NewClient(t)
	own, err := os.ReadFile(attacker.HostKeyFile("ed25519"))
	if err != nil {
		t.Fatal(err)
	}
	theirs, err := os.ReadFile(victim.HostKeyFile("ed25519"))
	if err != nil {
		t.Fatal(err)
	}
	for kind, key := range map[string]string{"ed25519": string(theirs), "ecdsa": string(own)} {
		if err := os.WriteFile(attacker.HostKeyFile(kind), []byte(key), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	code, done := invite(t)
	stdout, stderr, exit := attacker.Boxherd("join", code, "--alias", "mallory", "--yes", "--json")
	if exit == 0 || decode[errorReply](t, stdout).Error.Code != "host_key_changed" {
		t.Errorf("join: %d %s%s", exit, stdout, stderr)
	}
	done()
	machines := decode[[]machine](t, ok(t, "ls", "--json"))
	if len(machines) != 1 || machines[0].Alias != "victim" || machines[0].Status != decode[[]machine](t, before)[0].Status {
		t.Errorf("machines = %+v", machines)
	}
	if now, _ := os.ReadFile(os.Getenv("BOXHERD_HOME") + "/known_hosts"); string(now) != string(known) {
		t.Errorf("known_hosts changed:\n%s\nwas\n%s", now, known)
	}
	if attacker.Read(".ssh", "authorized_keys") != "" {
		t.Error("the refused client kept the host's key")
	}
}

// exhaust uses up the exchanges one address may make, then tries once more.
func exhaust(t *testing.T, address string) {
	t.Helper()
	for i := 0; i < 20; i++ {
		o, err := pairing.Ask(context.Background(), address, "stranger")
		if err != nil {
			return
		}
		o.Close()
		time.Sleep(30 * time.Millisecond) // until the host has let it go
	}
	t.Fatal("no end to the exchanges")
}

func TestAcceptSaysWhenTooManyHaveTried(t *testing.T) {
	testenv.Home(t)
	ok(t, "init")
	a := accept(t)
	exhaust(t, "127.0.0.1:"+a.port)
	a.err.wait(t, `Too many attempts`)
	a.out.wait(t, `"too_many_attempts":true`)
}
