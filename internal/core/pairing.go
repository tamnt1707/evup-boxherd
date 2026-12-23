package core

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"strings"
)

// Invite is what the host gives to a new client.
type Invite struct {
	Addrs       []string `json:"a"`
	Port        int      `json:"p"`
	Secret      []byte   `json:"s"` // 256 bits; never sent over the network
	Fingerprint string   `json:"f"` // of the host's SSH public key
	Expires     int64    `json:"e"`
}

const invitePrefix = "bh1."

// Encode renders the invite as one pasteable string.
func (i Invite) Encode() string {
	b, _ := json.Marshal(i)
	return invitePrefix + base64.RawURLEncoding.EncodeToString(b)
}

// ParseInvite reverses Encode.
func ParseInvite(s string) (Invite, error) {
	var i Invite
	s = strings.TrimSpace(s)
	raw, ok := strings.CutPrefix(s, invitePrefix)
	if !ok {
		return i, E("bad_invite")
	}
	b, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil || json.Unmarshal(b, &i) != nil || len(i.Secret) < 16 || len(i.Addrs) == 0 {
		return i, E("bad_invite")
	}
	return i, nil
}

// MAC proves knowledge of the secret over length-prefixed parts.
func MAC(secret []byte, parts ...[]byte) []byte {
	h := hmac.New(sha256.New, secret)
	for _, p := range parts {
		var n [8]byte
		binary.BigEndian.PutUint64(n[:], uint64(len(p)))
		h.Write(n[:])
		h.Write(p)
	}
	return h.Sum(nil)
}

// PairMsg is one line of the pairing exchange:
//
//	client -> host  {nonce}
//	host   -> client {nonce, body: HostHello, mac}
//	client -> host  {body: ClientHello, mac}
//	host   -> client {body: PairResult, mac}
type PairMsg struct {
	Nonce []byte `json:"nonce,omitempty"`
	Body  []byte `json:"body,omitempty"`
	MAC   []byte `json:"mac,omitempty"`
	// Error is why a host refuses a request to join made without an invite.
	Error string `json:"error,omitempty"`
}

// HostHello is the host's half of pairing.
type HostHello struct {
	HostID    string   `json:"host_id"`
	PublicKey string   `json:"public_key"`
	Addrs     []string `json:"addrs"`
}

// ClientHello is the client's half of pairing.
type ClientHello struct {
	HostKeys []string `json:"host_keys"`
	OS       string   `json:"os"`
	Arch     string   `json:"arch"`
	MemoryGB int      `json:"memory_gb"`
	User     string   `json:"user"`
	Alias    string   `json:"alias"`
	Exe      string   `json:"exe"`
	SSHPort  int      `json:"ssh_port"`
	// LocalName is the machine's name on the local network, without ".local".
	LocalName string `json:"local_name,omitempty"`
}

// PairResult ends pairing.
type PairResult struct {
	Alias string `json:"alias,omitempty"`
	Error *Error `json:"error,omitempty"`
}
