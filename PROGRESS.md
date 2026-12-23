# Progress (2026-12-23)

The spec is `HANDOFF.md`. Read this file first, then `README.md`.

## Done

- V1, build steps 1-5: CLI, pairing, setup, jobs, keep-awake, monitoring (status, latency, CPU, RAM, disk), web UI in English and Vietnamese with light and dark themes.
- Code: `cmd/`, `internal/{core,client,host,cli,web,i18n}`, `ui/`, `app/`, `test/e2e/`.
- Locales: `internal/i18n/locales/{en,vi}/{cli,ui}.json`.
- An independent security review of V1 was run; its 11 main findings, low items and gaps were then fixed with regression tests. The work below has not had one.
- Two real Claude Code 2.1.356 turns through the job runner worked (the second remembered the first).
- Since V1 (plans in `docs/superpowers/plans/`):
  - Mac app (`make app`): the web UI in its own window.
  - `make dmg`: a drag-and-drop installer for this Mac's architecture; "Get a token" in Settings opens `claude setup-token` in a terminal.
  - macOS look: system colors, font and control sizes; in the app, an inset title bar and a translucent sidebar.
  - Dual role: a machine may be a host and the client of one other host. Separate tokens (`claude-token`, `client-claude-token`); old configurations are converted when read.
  - MCP server: `boxherd mcp` (stdio, on a host) lets Claude Desktop list machines and run, follow, continue and stop jobs; Settings shows the configuration to copy.
- Finding a host without an invite (plan `2026-12-23-discovery.md`): `internal/pairing` (probes over Tailscale and UDP broadcast, commit-first X25519 exchange with a code both sides compare), `boxherd accept`, `boxherd join` without an invite, Settings/Add machine/Connect in the UI. A client without Tailscale also allows its subnet in `from=` on invite joins, so `scripts/docker-client.sh` needs no `BOXHERD_ADDRS`. An independent security review found five issues (host ID takeover by listing another machine's host key, typed-ahead confirmation, sleep stretching the 10 minutes, scan spoofing, silent budget exhaustion); all fixed with tests.
- Added since: host discovery with a code both sides confirm (security reviewed), MCP server, command install, context menus, `logout`, model choice, copyable commands. Discovery and a first job were tried against a Docker client; none of it on two real machines.
- The repository is on GitHub (`origin`: `tamnt1707/evup-boxherd`). GitHub Actions only builds (push to `main`) and releases (a `v*` tag: binaries and the `.dmg`). Tests and lint run locally: `make check`, `make e2e`. A release holds the four binaries, `Boxherd-<version>-{arm64,amd64}.dmg` and `SHA256SUMS`; `scripts/get.sh` and `scripts/get-app.sh` install from it. The release job has never run.
- Last local check, after finding a host: `make check`, `make e2e` (includes a join by broadcast between two containers), `make app` and `make app-check` pass.

## Not verified yet

- Finding a host on real machines: UDP broadcast on a macOS host (binding the subnet's broadcast address; only Linux was exercised), the macOS Local Network prompt and firewall prompt, `.local` names, `tailscale status --json` probing between real peers, a real Wi-Fi network.

- Real machines (HANDOFF section 12): a Mac and a Linux box over Tailscale: join, Remote Login, LaunchAgent, systemd user service, `systemd-inhibit`, `setup` with a real `claude setup-token`.
- Dual role: only containers, tests and the demo UI. Not tried on two real machines that manage each other, or on the owner's existing install.
- Mac app: the window itself after the macOS restyle (dragging, double-click to zoom, traffic lights, translucency over a bright desktop); pairing this Mac from the app.
- `.dmg`: not rebuilt after the dual role; installing on another Mac and the Gatekeeper "Open Anyway" steps.
- "Get a token" opening a real terminal, on macOS and on Linux desktops.
- MCP: tested with the SDK's client and a handshake with the built binary, not with Claude Desktop itself. `e2e` does not exercise it.
- The UI in Safari and Firefox; the redirect-file launch.

## Next

1. The items above.
2. After V1: approvals in the UI, Windows.

## Known limits

- Pending removals finish only on `ls`, `jobs` or while the UI is open.
- A `jobs` poll racing a `reply` can show a stale state until the next read.
- The SSH alias conflict check ignores `Match` blocks, wildcards and `/etc/ssh/ssh_config`.
- After logging in by hand on a client, run `boxherd setup` again to clear a rejected-login mark.
- A client that uses `CLAUDE_CONFIG_DIR` profiles looks logged out over SSH; use the shared token.
- A machine cannot give up the host role, and has at most one host above it.
- A boxherd older than the dual role does not understand a converted `config.json`: it reads the machine as having no role, and choosing one there would replace the host ID or drop the pairing. Quit old `boxherd ui` and app processes after updating. A host's file is converted only when something next saves it.

## Working rules from the owner

- Git author `tamnt1707 <contact@tamnt.work>`, no `Co-Authored-By` line.
- Coding is delegated to Sonnet 5.6 agents; the main session coordinates and verifies.
- Test real connections with Docker.
- Clean, formatted, linted, tested code; UI friendly; Linux and macOS.
- Rebuild `bin/Boxherd.app` (`make app`) after finishing a change.
- On the owner's Mac: do not touch the real `~/.ssh` or `~/.boxherd`, and do not run `sudo` or `launchctl` in tests.
