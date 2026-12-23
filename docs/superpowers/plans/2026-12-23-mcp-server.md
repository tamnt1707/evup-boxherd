# MCP server: design and plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:executing-plans. Steps use checkbox (`- [ ]`) syntax.

Approved by the owner on 2026-12-23.

## Design

`boxherd mcp` serves MCP over stdio on the host, so Claude Desktop can hand
work to the client machines. It opens no network port. It calls
`internal/host`, like the CLI and the web UI.

**Approaches:** an MCP server in the binary (chosen); or Claude running the CLI
in a shell, which only works where Claude has a terminal.

| Tool | Does |
|---|---|
| `list_machines` | aliases, status, load, description, tags, projects with their allowed tools |
| `run_job` `{target, prompt, name?, worktree?}` | starts and returns at once; `@tag` gives one job per machine |
| `wait_job` `{name, timeout_seconds?}` | waits (default 45, at most 50 s), returns state, answer and denials; still running is not an error |
| `reply_job` `{name, prompt}` | next turn, returns at once |
| `stop_job` `{name}` | stops |
| `list_jobs`, `get_job_log` `{name, turn?}` | read; output is capped in size |

**Not offered:** invite, remove, forget, rename, token, setup, keep-awake,
project add or remove. The owner does those, so that Claude cannot widen its
own permissions.

## Global Constraints

- The token and session tokens never appear in a tool result or log.
- stdout carries only the protocol.
- Errors keep the stable English codes of the CLI, with a message saying what to do.
- A machine that is not a host answers every tool with the `not_host` error; the server still starts.
- Job actions are written to the activity log as they are from the CLI.
- Use the official Go MCP SDK; look its API up (Context7 or the module source).
- Visible strings in the UI go in both `ui.json` files. Tool names and descriptions are English.
- Tests use temporary homes and the fake SSH clients of `internal/testenv`.
- Commits: repo git author, Conventional Commits, no `Co-Authored-By`.

## Review Focus

- A job longer than the client's request timeout: `wait_job` returns "running" in time.
- Huge answers or logs: capped, with a note that they were cut.
- An unknown alias or job: the error lists the valid ones.
- The server runs for days while the registry changes through the app: it sees the changes.
- The app binary with `mcp` as argument serves MCP and opens no window.

---

### Task 1: `boxherd mcp`

**Files:** `internal/mcp/` (new), `internal/cli/`, `cli.json` (both), `README.md`

- [ ] Tests first, driving the server with the SDK's client over in-memory or pipe transport against fake clients; assert the tool list exactly. Implement. `make check`. Commit.

### Task 2: Show how to connect Claude Desktop

**Files:** `internal/web/api.go`, `ui/src/views/settings.ts`, `ui.json` (both), `README.md`, `PROGRESS.md`

- [ ] Settings on a host shows the `mcpServers` JSON for Claude Desktop with the running binary's absolute path (`os.Executable`), a Copy button, the config file's location, and "restart Claude Desktop". It does not edit that file. `make check && make app`. Commit.
