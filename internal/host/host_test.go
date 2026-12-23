package host

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"boxherd/internal/core"
)

// newHost makes a temporary home a host.
func newHost(t *testing.T) *Host {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("BOXHERD_HOME", filepath.Join(home, ".boxherd"))
	t.Setenv("BOXHERD_ADDRS", "127.0.0.1")
	t.Setenv("BOXHERD_LAN", "")
	t.Setenv("BOXHERD_PEERS", "")
	t.Setenv("BOXHERD_DISCOVERY_PORT", "0")
	if err := Init(); err != nil {
		t.Fatal(err)
	}
	h, err := Open()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.Store.Close() })
	return h
}

func put(t *testing.T, h *Host, m Machine) {
	t.Helper()
	if err := h.Store.Put(&m); err != nil {
		t.Fatal(err)
	}
}

func code(err error) string {
	if err == nil {
		return ""
	}
	return core.AsError(err).Code
}

func TestRoles(t *testing.T) {
	newHost(t)
	id := core.LoadConfig().HostID
	if err := Init(); err != nil || core.LoadConfig().HostID != id {
		t.Error("init twice changed the host ID", err)
	}
	for _, f := range []string{"id_ed25519", "registry.db"} {
		if st, err := os.Stat(core.Path(f)); err != nil || st.Mode().Perm() != 0o600 {
			t.Errorf("%s: %v %v", f, st.Mode(), err)
		}
	}
	pairing := &core.Pairing{HostID: "h-up", Host: "100.64.0.1", Alias: "mini"}
	if err := (core.Config{Paired: pairing}).Save(); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(); code(err) != "not_host" {
		t.Errorf("Open on a client: %v", err)
	}
	// A client may take the host role too, and stays a client.
	if err := Init(); err != nil {
		t.Fatalf("Init on a client: %v", err)
	}
	if cfg := core.LoadConfig(); !cfg.IsHost() || !cfg.IsClient() || *cfg.Paired != *pairing {
		t.Errorf("config = %+v", cfg)
	}
}

func TestRegistry(t *testing.T) {
	h := newHost(t)
	put(t, h, Machine{ID: "1", Alias: "mini", Exe: "/x/boxherd", HostKey: "k", Status: "ready", LatencyMS: 3})
	m, err := h.Store.Machine("mini")
	if err != nil || m.Exe != "/x/boxherd" || m.HostKey != "k" || m.LatencyMS != 3 || m.Tags == nil || m.Projects == nil {
		t.Fatalf("machine = %+v, %v", m, err)
	}
	if public, _ := json.Marshal(m); strings.Contains(string(public), "/x/boxherd") || strings.Contains(string(public), `"host_key"`) {
		t.Errorf("internal fields in JSON: %s", public)
	}
	if _, err := h.Store.Machine("min"); code(err) != "unknown_machine" || core.AsError(err).Args["valid"] != "mini" {
		t.Errorf("a near miss: %v", err)
	}

	job := JobRef{Name: "j", MachineID: "1", State: core.Running}
	if err := h.Store.AddJob(job); err != nil {
		t.Fatal(err)
	}
	if err := h.Store.AddJob(job); code(err) != "job_exists" {
		t.Errorf("second job: %v", err)
	}
	if err := h.Store.SetJobState("j", core.Done); err != nil {
		t.Fatal(err)
	}
	if j, err := h.Store.Job("j"); err != nil || j.State != core.Done || j.Machine != "mini" {
		t.Errorf("job = %+v, %v", j, err)
	}
	if _, err := h.Store.Job("k"); code(err) != "unknown_job" {
		t.Errorf("unknown job: %v", err)
	}
	if err := h.Forget("mini"); err != nil {
		t.Fatal(err)
	}
	if jobs, err := h.Store.Jobs(); err != nil || len(jobs) != 0 {
		t.Errorf("jobs after forget = %v, %v", jobs, err)
	}
}

func TestRenameAndDescribe(t *testing.T) {
	h := newHost(t)
	put(t, h, Machine{ID: "1", Alias: "a", HostKey: "k"})
	put(t, h, Machine{ID: "2", Alias: "b", HostKey: "k"})
	for _, tt := range []struct{ from, to, want string }{
		{"a", "Bad Name", "bad_name"}, {"a", "b", "alias_taken"}, {"zz", "c", "unknown_machine"}, {"a", "c", ""},
	} {
		if got := code(h.Rename(tt.from, tt.to)); got != tt.want {
			t.Errorf("Rename(%q, %q) = %q, want %q", tt.from, tt.to, got, tt.want)
		}
	}
	text := "  builds  "
	if err := h.Describe("c", &text, []string{"z", "a", "z"}); err != nil {
		t.Fatal(err)
	}
	if m, _ := h.Store.Machine("c"); m.Description != "builds" || !slices.Equal(m.Tags, []string{"a", "z"}) {
		t.Errorf("machine = %+v", m)
	}
	if got := code(h.Describe("c", nil, []string{"no good"})); got != "bad_name" {
		t.Errorf("bad tag: %q", got)
	}
}

func TestResolve(t *testing.T) {
	h := newHost(t)
	app := []Project{{Name: "app", Path: "/p", Allow: []string{}}}
	put(t, h, Machine{ID: "1", Alias: "mini", OS: "darwin", Tags: []string{"fast"}, Projects: app})
	put(t, h, Machine{ID: "2", Alias: "gpu", OS: "linux", Tags: []string{"fast"}, Projects: app})
	put(t, h, Machine{ID: "3", Alias: "gone", OS: "linux", PendingRemoval: true})
	for _, tt := range []struct {
		target, err string
		aliases     []string
	}{
		{"mini", "", []string{"mini"}},
		{"mini:app", "", []string{"mini"}},
		{"@fast", "", []string{"gpu", "mini"}},
		{"@linux", "", []string{"gpu"}},
		{"@fast:app", "", []string{"gpu", "mini"}},
		{"min", "unknown_machine", nil},
		{"mini:ap", "unknown_project", nil},
		{"@slow", "unknown_tag", nil},
		{"gone", "pending_removal", nil},
	} {
		targets, err := h.Resolve(tt.target)
		var aliases []string
		for _, target := range targets {
			aliases = append(aliases, target.Machine.Alias)
			if strings.Contains(tt.target, ":") && target.Project.Path != "/p" {
				t.Errorf("%s: no project", tt.target)
			}
		}
		if code(err) != tt.err || !slices.Equal(aliases, tt.aliases) {
			t.Errorf("Resolve(%q) = %v, %v", tt.target, aliases, err)
		}
	}
}

func TestSetToken(t *testing.T) {
	newHost(t)
	for _, bad := range []string{"short", "has a space in the middle of it", "line\nbreak-and-long-enough-token"} {
		if got := code(SetToken(bad)); got != "bad_token" {
			t.Errorf("SetToken(%q) = %q", bad, got)
		}
	}
	if err := SetToken(" sk-ant-oat01-abcdefghijklmnop \n"); err != nil || Token() != "sk-ant-oat01-abcdefghijklmnop" {
		t.Fatal(Token(), err)
	}
	if st, err := os.Stat(tokenPath()); err != nil || st.Mode().Perm() != 0o600 {
		t.Error("token file mode", err)
	}
	if err := SetToken(""); err != nil || Token() != "" {
		t.Error("not cleared", err)
	}
	if err := SetToken(""); err != nil {
		t.Error("clearing twice", err)
	}
}

func TestAuditRedacts(t *testing.T) {
	newHost(t)
	// The cut at 500 bytes falls inside the token: none of it may survive.
	audit("run", "mini", strings.Repeat("x", 490)+" sk-ant-oat01-secretsecretsecret")
	b, err := os.ReadFile(core.Path("activity.log"))
	if err != nil || strings.Contains(string(b), "secret") || len(b) > 700 {
		t.Errorf("log = %q, %v", b, err)
	}
}

func TestSSHConfig(t *testing.T) {
	h := newHost(t)
	key := testKey(t)
	put(t, h, Machine{ID: "SHA256:Ab+/c", Alias: "mini", Addr: "100.64.0.2", Port: 22, User: "me", HostKey: key})
	// A damaged entry is left out instead of breaking every ssh command.
	put(t, h, Machine{ID: "2", Alias: "tab", Addr: "100.64.0.3", Port: 22, User: "a\tb", HostKey: key})
	put(t, h, Machine{ID: "3", Alias: "inject", Addr: "x\n  ProxyCommand sh", Port: 22, User: "me", HostKey: key})
	put(t, h, Machine{ID: "5", Alias: "named", Addr: "named.local", Port: 22, User: "me", HostKey: key})
	put(t, h, Machine{ID: "4", Alias: "keyline", Addr: "100.64.0.4", Port: 22, User: "me", HostKey: key + "\nother " + key})
	if err := h.syncSSHConfig(); err != nil {
		t.Fatal(err)
	}
	config, err := os.ReadFile(core.Path("ssh_config"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Host mini\n", "HostName 100.64.0.2", "User me", "HostKeyAlias boxherd-ab-c", "StrictHostKeyChecking yes"} {
		if !strings.Contains(string(config), want) {
			t.Errorf("config lacks %q:\n%s", want, config)
		}
	}
	// Only a .local name is held to IPv4.
	if strings.Count(string(config), "AddressFamily inet\n") != 1 || !strings.Contains(string(config), "HostName named.local") {
		t.Errorf("IPv4 rule:\n%s", config)
	}
	if strings.Count(string(config), "\nHost ") != 2 {
		t.Errorf("unsafe entries were written:\n%s", config)
	}
	known, err := os.ReadFile(core.Path("known_hosts"))
	if err != nil || !strings.Contains(string(known), "boxherd-ab-c "+key+"\n") || strings.Count(string(known), "\n") != 2 {
		t.Errorf("known_hosts = %q, %v", known, err)
	}
}

// guess connects to an invite and answers with a wrong proof.
func guess(t *testing.T, inv core.Invite, secret []byte) {
	t.Helper()
	conn, err := net.Dial("tcp", net.JoinHostPort(inv.Addrs[0], itoa(inv.Port)))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	enc, dec := json.NewEncoder(conn), json.NewDecoder(conn)
	nonce := []byte(core.RandomHex(16))
	var hello, answer core.PairMsg
	if err := enc.Encode(core.PairMsg{Nonce: nonce}); err != nil {
		t.Fatal(err)
	}
	if err := dec.Decode(&hello); err != nil {
		t.Fatal(err)
	}
	body := []byte(`{}`)
	if err := enc.Encode(core.PairMsg{Body: body, MAC: core.MAC(secret, []byte("client"), nonce, hello.Nonce, body)}); err != nil {
		t.Fatal(err)
	}
	if dec.Decode(&answer) == nil {
		t.Error("the host answered a wrong secret")
	}
}

// A stranger who guesses is ignored after a few tries, without closing the
// invite for the machine it was made for.
func TestWrongSecretsBlockTheirSourceOnly(t *testing.T) {
	h := newHost(t)
	invitation, err := h.Invite(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer invitation.Cancel()
	inv, err := core.ParseInvite(invitation.Code)
	if err != nil || len(inv.Secret) != 32 || time.Until(invitation.Expires) > InviteTTL {
		t.Fatal(inv, err)
	}
	for range maxFailures {
		guess(t, inv, []byte("wrong secret, but long"))
	}
	conn, err := net.Dial("tcp", net.JoinHostPort(inv.Addrs[0], itoa(inv.Port)))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	_ = json.NewEncoder(conn).Encode(core.PairMsg{Nonce: []byte(core.RandomHex(16))})
	var hello core.PairMsg
	if json.NewDecoder(conn).Decode(&hello) == nil {
		t.Error("a blocked source was still answered")
	}
	if finished, _, err := invitation.State(); finished {
		t.Errorf("the invite was closed: %v", err)
	}
	if !invitation.blocked("127.0.0.1") || invitation.blocked("100.64.0.9") {
		t.Error("the block is not per source")
	}
	if list, _ := h.Store.Machines(); len(list) != 0 {
		t.Error("a machine was added")
	}
}

func TestInviteCancel(t *testing.T) {
	h := newHost(t)
	invitation, err := h.Invite(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	invitation.Cancel()
	if _, err := invitation.Wait(); code(err) != "invite_cancelled" {
		t.Errorf("err = %v", err)
	}
}

func TestAcceptValidatesTheClient(t *testing.T) {
	h := newHost(t)
	good := core.ClientHello{HostKeys: []string{testKey(t)}, User: "me", Alias: "a", Exe: "/x", SSHPort: 22, OS: "linux", Arch: "arm64"}
	for _, user := range []string{"me", "_svc", "John.Doe", "host$", "a-b"} {
		hello := good
		hello.User = user
		body, _ := json.Marshal(hello)
		if _, _, err := parseClient(body); err != nil {
			t.Errorf("user %q refused: %v", user, err)
		}
	}
	for name, change := range map[string]func(*core.ClientHello){
		"no key":         func(c *core.ClientHello) { c.HostKeys = nil },
		"bad key":        func(c *core.ClientHello) { c.HostKeys = []string{"junk"} },
		"user tab":       func(c *core.ClientHello) { c.User = "a\tb" },
		"user hash":      func(c *core.ClientHello) { c.User = "#x" },
		"user $ inside":  func(c *core.ClientHello) { c.User = "a$b" },
		"bad arch":       func(c *core.ClientHello) { c.Arch = "x\x1b" },
		"too many keys":  func(c *core.ClientHello) { c.HostKeys = make([]string, maxHostKeys+1) },
		"user option":    func(c *core.ClientHello) { c.User = "me\n  ProxyCommand x" },
		"user space":     func(c *core.ClientHello) { c.User = "a b" },
		"bad alias":      func(c *core.ClientHello) { c.Alias = "a b" },
		"bad port":       func(c *core.ClientHello) { c.SSHPort = 0 },
		"newline in exe": func(c *core.ClientHello) { c.Exe = "a\nb" },
	} {
		hello := good
		change(&hello)
		body, _ := json.Marshal(hello)
		if _, err := h.accept(context.Background(), body, func(core.ClientHello) string { return "127.0.0.1" }); code(err) != "bad_pairing" {
			t.Errorf("%s: %v", name, err)
		}
	}
	hello := good
	hello.OS = "windows"
	body, _ := json.Marshal(hello)
	if _, err := h.accept(context.Background(), body, func(core.ClientHello) string { return "127.0.0.1" }); code(err) != "unsupported_os" {
		t.Errorf("windows: %v", err)
	}
}

func TestClassify(t *testing.T) {
	busy := &core.MachineStatus{Running: []core.JobInfo{{}}, Problem: "logged_out"}
	for _, tt := range []struct {
		report          *core.MachineStatus
		err             error
		status, problem string
	}{
		{&core.MachineStatus{}, nil, "ready", ""},
		{busy, nil, "working", ""},
		{&core.MachineStatus{Problem: "claude_old"}, nil, "attention", "claude_old"},
		{nil, core.E("offline"), "offline", ""},
		{nil, core.E("host_key_changed"), "attention", "host_key_changed"},
	} {
		m := &Machine{Report: tt.report, Problem: "old"}
		if classify(m, tt.err); m.Status != tt.status || m.Problem != tt.problem {
			t.Errorf("classify(%v, %v) = %q %q", tt.report, tt.err, m.Status, m.Problem)
		}
	}
}

func TestHelpers(t *testing.T) {
	if got := describe("darwin", "arm64", 16); got != "macOS arm64, 16 GB" {
		t.Error(got)
	}
	if got := describe("plan9", "386", 0); got != "plan9 386" {
		t.Error(got)
	}
	if got := ShellQuote(`/a b/it's`); got != `'/a b/it'\''s'` {
		t.Error(got)
	}
	if got := string(lastLine([]byte("Welcome!\n{\"ok\":true}\n"))); got != `{"ok":true}` {
		t.Error(got)
	}
	if got := firstLine("  one sk-ant-x1\ntwo"); got != "one [redacted]" {
		t.Error(got)
	}
	if got := firstLine(strings.Repeat("é", 200)); len([]rune(got)) != 121 {
		t.Error(len([]rune(got)))
	}
	if a, b := NewJobName(), NewJobName(); !core.ValidName(a) || a == b {
		t.Error(a, b)
	}
}

func testKey(t *testing.T) string {
	t.Helper()
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(testSigner(t).PublicKey())))
}

func testSigner(t *testing.T) ssh.Signer {
	t.Helper()
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(private)
	if err != nil {
		t.Fatal(err)
	}
	return signer
}

func TestUpdateNeverBringsAMachineBack(t *testing.T) {
	h := newHost(t)
	put(t, h, Machine{ID: "1", Alias: "a", Description: "keep"})
	put(t, h, Machine{ID: "2", Alias: "b"})
	if err := h.Store.Update("1", func(m *Machine) { m.Tags = []string{"x"} }); err != nil {
		t.Fatal(err)
	}
	if m, _ := h.Store.Machine("a"); m.Description != "keep" || len(m.Tags) != 1 {
		t.Errorf("machine = %+v", m)
	}
	if got := code(h.Store.Update("1", func(m *Machine) { m.Alias = "b" })); got != "alias_taken" {
		t.Errorf("taken alias: %q", got)
	}
	if err := h.Store.Delete("1"); err != nil {
		t.Fatal(err)
	}
	if got := code(h.Store.Update("1", func(*Machine) {})); got != "machine_gone" {
		t.Errorf("after delete: %q", got)
	}
	if all, _ := h.Store.Machines(); len(all) != 1 {
		t.Errorf("machines = %d", len(all))
	}
}

func TestMarkLostWaitsForAStartingJob(t *testing.T) {
	h := newHost(t)
	put(t, h, Machine{ID: "1", Alias: "a"})
	if err := h.Store.AddJob(JobRef{Name: "j", MachineID: "1", State: core.Running}); err != nil {
		t.Fatal(err)
	}
	if lost, err := h.Store.MarkLost("j"); lost || err != nil {
		t.Errorf("a new job: %v %v", lost, err)
	}
	old := time.Now().Add(-startGrace - time.Second).Unix()
	if _, err := h.Store.db.Exec(`UPDATE jobs SET updated=?`, old); err != nil {
		t.Fatal(err)
	}
	if lost, err := h.Store.MarkLost("j"); !lost || err != nil {
		t.Errorf("an old job: %v %v", lost, err)
	}
	if callTimeouts["job.start"] >= startGrace {
		t.Error("a start may outlast the grace period")
	}
}

// stubServer is an SSH server that answers every command with reply, or not at
// all when reply is empty.
func stubServer(t *testing.T, reply []byte) *Machine {
	t.Helper()
	signer := testSigner(t)
	config := &ssh.ServerConfig{PublicKeyCallback: func(ssh.ConnMetadata, ssh.PublicKey) (*ssh.Permissions, error) {
		return &ssh.Permissions{}, nil
	}}
	config.AddHostKey(signer)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	serve := func(conn net.Conn) {
		_, channels, requests, err := ssh.NewServerConn(conn, config)
		if err != nil {
			return
		}
		go ssh.DiscardRequests(requests)
		for c := range channels {
			channel, reqs, err := c.Accept()
			if err != nil {
				return
			}
			go func() {
				for r := range reqs {
					_ = r.Reply(true, nil)
					if len(reply) > 0 {
						_, _ = channel.Write(reply)
						_ = channel.Close()
					}
				}
			}()
		}
	}
	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			go serve(conn)
		}
	}()
	return &Machine{Alias: "m", Addr: "127.0.0.1", Port: l.Addr().(*net.TCPAddr).Port, User: "u", Exe: "/x",
		HostKey: strings.TrimSpace(string(ssh.MarshalAuthorizedKey(signer.PublicKey())))}
}

// A client reports all its host keys; its SSH server may offer only one.
func TestProbePinsTheKeyTheServerHolds(t *testing.T) {
	newHost(t)
	m := stubServer(t, []byte(`{"ok":true,"data":{"os":"linux"}}`))
	served := m.HostKey
	var keys []ssh.PublicKey
	for _, line := range []string{testKey(t), served} {
		key, _, _, _, err := ssh.ParseAuthorizedKey([]byte(line))
		if err != nil {
			t.Fatal(err)
		}
		keys = append(keys, key)
	}
	report, err := probe(context.Background(), m, keys)
	if err != nil || report.OS != "linux" || m.HostKey != served {
		t.Errorf("probe: %+v %v, pinned %q", report, err, m.HostKey)
	}
	if _, err := probe(context.Background(), m, keys[:1]); code(err) != "host_key_changed" {
		t.Errorf("only a wrong key: %v", err)
	}
}

func TestRemoteCallsAreBounded(t *testing.T) {
	newHost(t)
	old := callTimeouts["status"]
	callTimeouts["status"] = 500 * time.Millisecond
	defer func() { callTimeouts["status"] = old }()
	start := time.Now()
	err := Call(context.Background(), stubServer(t, nil), "status", struct{}{}, nil)
	if code(err) != "offline" || time.Since(start) > 5*time.Second {
		t.Errorf("silent machine: %v after %s", err, time.Since(start))
	}
	b := &cappedBuffer{max: 4}
	for _, part := range []string{"abc", "def", "ghi"} {
		if n, err := b.Write([]byte(part)); n != 3 || err != nil {
			t.Fatal(n, err)
		}
	}
	if b.String() != "abcd" || !b.overflow {
		t.Errorf("capped = %q %v", b.String(), b.overflow)
	}
}
