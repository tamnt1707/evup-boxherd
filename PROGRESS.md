# Progress (2026-12-23)

The spec is `HANDOFF.md`. Read this file first, then `README.md`.

## Done

- V1, build steps 1-5: CLI, pairing, setup, jobs, keep-awake, monitoring (status, latency, CPU, RAM, disk), web UI in English and Vietnamese with light and dark themes.
- Code: `cmd/`, `internal/{core,client,host,cli,web,i18n}`, `ui/`, `test/e2e/`.
- Locales: `internal/i18n/locales/{en,vi}/{cli,ui}.json`.
- An independent security review was run; its 11 main findings, low items and gaps were then fixed with regression tests.
- After those fixes, the fixing agent reported `make check`, `make e2e` (Docker) and `make test-docker` passing.
- Before the review fixes, two real Claude Code 2.1.356 turns through the job runner worked (the second remembered the first).

## Next

1. Re-run `make check` and `make e2e` and confirm (a re-check was running when this was written).
2. Repeat the two-turn real Claude test, because the job code changed after the first one.
3. Try on real machines (HANDOFF section 12): a Mac and a Linux box over Tailscale: join, Remote Login, LaunchAgent, systemd user service, `systemd-inhibit`, `setup` with a real `claude setup-token`.
4. Open the UI in a real browser (Safari, Firefox); the redirect-file launch is untested.
5. CI has never run; there is no git remote.
6. After V1: MCP server, approvals in the UI, Windows.

## Known limits

- Pending removals finish only on `ls`, `jobs` or while the UI is open.
- A `jobs` poll racing a `reply` can show a stale state until the next read.
- The SSH alias conflict check ignores `Match` blocks, wildcards and `/etc/ssh/ssh_config`.
- After logging in by hand on a client, run `boxherd setup` again to clear a rejected-login mark.
- A client that uses `CLAUDE_CONFIG_DIR` profiles looks logged out over SSH; use the shared token.

## Working rules from the owner

- Git author `tamnt1707 <contact@tamnt.work>`, no `Co-Authored-By` line.
- Coding is delegated to Sonnet 5.6 agents; the main session coordinates and verifies.
- Test real connections with Docker.
- Clean, formatted, linted, tested code; UI friendly; Linux and macOS.
- On the owner's Mac: do not touch the real `~/.ssh` or `~/.boxherd`, and do not run `sudo` or `launchctl` in tests.
