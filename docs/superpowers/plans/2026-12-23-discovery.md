# Find a host and ask to join: design and plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:executing-plans. Steps use checkbox (`- [ ]`) syntax.

Approved by the owner on 2026-12-23: a client scans for hosts over Tailscale
**and** the local network, picks one by name, and the host approves. Invites
stay as they are.

## Design

**Host.** Settings has a host name (default: the computer's name) and a switch
"Let new machines find this one", off by default and off again after 10
minutes. While on (and only then) the host listens on TCP port 47771 on its
Tailscale and private LAN addresses, and answers UDP discovery probes on the
same port. The Add machine dialog offers it too. It needs the app, `boxherd ui`
or `boxherd accept` to be running.

**Client.** Connect lists hosts found: it probes the online peers from
`tailscale status --json` on the port, and broadcasts a UDP probe on each
private IPv4 interface. One host seen both ways is one entry (by host ID), and
Tailscale is preferred. `boxherd join` without an invite lists them and asks;
an address can also be typed.

**Trust.** The host will run commands on the client, so a name is never enough.
Use `crypto/ecdh` X25519 with a commit first, so neither side or a relay can
steer the code: the client sends a hash of its public key and nonce; the host
answers with its public key, nonce and SSH public key; then the client reveals.
Both show the same 6-digit code derived from the whole transcript. **Both** must
confirm: the client before anything on it changes, the host before it accepts.
The derived secret then drives the existing pairing exchange (the same MACs and
checks as an invite), with the host's SSH key bound into the transcript.

**Limits.** One pending request at a time per address, at most 3 in all, each
expires after 2 minutes; the reply to a probe carries only name, host ID and
version. Everything read from the network is size capped and validated, and
names are stripped of control characters.

**Control over the LAN.** When the pairing went over Tailscale nothing changes.
When it went over the LAN (no Tailscale path), the client's `from=` also allows
that interface's subnet, and the host records the client's `<name>.local` when
it resolves to the same address, else the address. Host keys stay pinned.
A machine can then be used with no Tailscale at all; README says so.

macOS: add `NSLocalNetworkUsageDescription` to `app/Info.plist`.

## Global Constraints

- Standard library for discovery and key exchange; no new dependency.
- The CLI keeps `--json` and stable error codes; strings in `en` and `vi`.
- Nothing listens unless the switch is on.
- Tests use loopback and temporary homes; no broadcast to the real network and no real `tailscale` call in tests (inject both).
- Commits: repo git author, Conventional Commits, no `Co-Authored-By`.

## Review Focus

- A relay between the two: the codes differ, or the MAC check fails.
- A second host with the same name: entries stay distinct (show the address).
- A stranger flooding requests while the switch is on.
- The dialog or app closed while waiting: nothing is left changed on either side.
- No Tailscale installed, or no LAN: the other way still works.

---

- [ ] Task 1: `internal/pairing` discovery and code exchange, tests first. Commit.
- [ ] Task 2: host accept and client join on top of it; LAN addresses; CLI (`accept`, `join` without invite); e2e step between two containers on one Docker network. Commit.
- [ ] Task 3: UI (Settings name and switch, Connect list, code and approval on both sides), Info.plist, README, PROGRESS. `make check && make e2e && make app`. Commit.
