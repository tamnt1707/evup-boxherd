package pairing

import (
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"regexp"
	"strings"
	"unicode"

	"boxherd/internal/core"
)

// Everything read from the network is bounded by these.
const (
	maxStream   = 64 << 10 // one TCP connection, both handshake and pairing
	maxDatagram = 1024
	maxName     = 64 // runes
)

const protocol = "boxherd-discovery-1"

// Info is all that a discovery probe learns about a host.
type Info struct {
	Name    string `json:"name"`
	HostID  string `json:"host_id"`
	Version string `json:"version"`
}

var versionRE = regexp.MustCompile(`^[A-Za-z0-9._+-]{1,32}$`)

// CleanName makes a name from the network safe to show: no control or
// invisible characters, which could hide or reorder text, and not too long.
func CleanName(s string) string {
	s = strings.Map(func(r rune) rune {
		if r == unicode.ReplacementChar || !unicode.IsPrint(r) {
			return -1
		}
		return r
	}, s)
	if r := []rune(s); len(r) > maxName {
		s = string(r[:maxName])
	}
	return strings.TrimSpace(s)
}

// clean validates a probe's answer and cleans its name.
func (i Info) clean() (Info, bool) {
	if !core.ValidName(i.HostID) || !versionRE.MatchString(i.Version) {
		return Info{}, false
	}
	if i.Name = CleanName(i.Name); i.Name == "" {
		i.Name = i.HostID
	}
	return i, true
}

// message is one line of the handshake:
//
//	probe:          client -> {type: probe}          host -> {info}
//	join:           client -> {type: join, name, commit}
//	                host   -> {info, key, nonce, host_key}
//	                client -> {key, nonce}
//
// after which both show the code and the pairing exchange of an invite runs
// with the derived secret (core.PairMsg).
type message struct {
	Type    string `json:"type,omitempty"`
	Name    string `json:"name,omitempty"`
	Commit  []byte `json:"commit,omitempty"`
	Info    *Info  `json:"info,omitempty"`
	Key     []byte `json:"key,omitempty"`
	Nonce   []byte `json:"nonce,omitempty"`
	HostKey string `json:"host_key,omitempty"`
	Error   string `json:"error,omitempty"`
}

const nonceSize = 32

// commitment binds a client to its key, nonce and name before it sees anything
// of the host's, so that nobody in between can steer the code.
func commitment(key, nonce []byte, name string) []byte {
	return core.MAC([]byte(protocol+" commit"), key, nonce, []byte(name))
}

// transcript is a hash over everything the two sides told each other.
type transcript struct {
	name                   string // the client's
	commit                 []byte
	info                   Info
	hostKey, hostNonce     []byte
	sshKey                 string
	clientKey, clientNonce []byte
}

// derive turns the shared key and the transcript into the pairing secret and
// the code both people compare.
func derive(mine *ecdh.PrivateKey, theirs []byte, t transcript) (secret []byte, code string, err error) {
	peer, err := ecdh.X25519().NewPublicKey(theirs)
	if err != nil {
		return nil, "", core.E("bad_pairing")
	}
	shared, err := mine.ECDH(peer)
	if err != nil {
		return nil, "", core.E("bad_pairing")
	}
	sum := core.MAC([]byte(protocol+" transcript"), []byte(t.name), t.commit, []byte(t.info.Name), []byte(t.info.HostID),
		[]byte(t.info.Version), t.hostKey, t.hostNonce, []byte(t.sshKey), t.clientKey, t.clientNonce)
	if secret, err = hkdf.Key(sha256.New, shared, sum, "pairing secret", 32); err != nil {
		return nil, "", err
	}
	digits, err := hkdf.Key(sha256.New, shared, sum, "pairing code", 8)
	if err != nil {
		return nil, "", err
	}
	return secret, fmt.Sprintf("%06d", binary.BigEndian.Uint64(digits)%1_000_000), nil
}

// ConfirmMAC proves that the client's "the codes match" comes from the other
// end of the key exchange.
func ConfirmMAC(secret, nonce []byte) []byte {
	return core.MAC(secret, []byte("confirm"), nonce)
}

// wire is one connection, read in the background so that the other side going
// away is noticed while a person decides.
type wire struct {
	enc  *json.Encoder
	dec  *json.Decoder
	msgs chan core.PairMsg
}

func newWire(conn net.Conn) *wire {
	return &wire{enc: json.NewEncoder(conn), dec: json.NewDecoder(io.LimitReader(conn, maxStream))}
}

// stream starts the background reads; msgs closes when the connection fails.
// done ends it when nobody is listening any more. Call it after the handshake's
// own reads.
func (w *wire) stream(done <-chan struct{}) {
	w.msgs = make(chan core.PairMsg)
	go func() {
		defer close(w.msgs)
		for {
			var m core.PairMsg
			if w.dec.Decode(&m) != nil {
				return
			}
			select {
			case w.msgs <- m:
			case <-done:
				return
			}
		}
	}()
}
