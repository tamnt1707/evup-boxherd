# HANDOFF: Boxherd

Status: design agreed in discussion, no code written yet. Date: 2026-12-23.
The name is **Boxherd**; the command is `boxherd`. On 2026-12-23 the name was unused on npm and PyPI and no GitHub repository had it. Domains, trademarks and Homebrew have not been checked; do that before publishing.

## 1. What we are building

One app for macOS and Linux that lets a person manage many of their own machines from a single host machine, and lets an AI agent on that host hand work to Claude Code on the others.

The problem: the owner has several machines, and setting up SSH, installing Claude Code and logging in on each one takes too long. Adding a machine should come down to installing the app, entering an invite, and clicking Connect.

**Terms**

- **Host**: the machine that manages the others and sends work.
- **Client**: a machine that receives work.
- **Orchestrator**: an AI agent running on the host, usually Claude Code, that calls `boxherd`.
- **Job**: one Claude Code conversation on one client. It can have many turns.

## 2. Requirements and decisions

**Asked for by the owner**

- One app, installed the same way on every machine. The user picks the role: host or client.
  A machine may hold both roles at once, with one host above it (decided 2026-12-23,
  `docs/superpowers/plans/2026-12-23-dual-role.md`).
- Runs on macOS and Linux, with a management UI.
- UI in English and Vietnamese.
- Light and dark themes.
- From the host: connect to clients, install Claude Code, log in, send work.
- A keep-awake control, so clients do not sleep while connected.
- The host shows the connection status of every client.
- Short aliases that agents can use to address a machine.
- The orchestrator can read responses and continue the conversation.

**Proposed by Claude, not objected to**

- Go, shipped as a single binary for both roles.
- Tailscale for networking, the operating system's own `sshd` for SSH.
- CLI first, then a web UI served by the same binary on localhost.
- An MCP server for the orchestrator, after V1.
- Windows is out of scope for V1.

Items marked **Default** below were chosen while writing this document. The owner has not reviewed them, and they can change.

## 3. Architecture

```text
HOST                                        CLIENT
boxherd binary                              boxherd binary
  CLI  <- used by people and agents           join (pairing)
  Web UI on 127.0.0.1                         background service:
  machine registry                              keep-awake, heartbeat
  SSH client -------- Tailscale --------->  sshd (from the OS)
                                              boxherd job ... --json
                                                claude -p ...
                                                job log on disk
```

- All control goes from host to client over SSH. The client exposes no control API.
- The host calls the `boxherd` binary on the client over SSH and exchanges JSON. This avoids building long, quoted shell commands.
- SSH must keep working when the client's background service is down.

**Default libraries**

- `golang.org/x/crypto/ssh` for connections.
- SQLite without cgo for the host registry, so cross-compiling stays simple.
- Astro, built to static files and embedded with `go:embed`, for the UI.

Targets: `darwin/arm64`, `darwin/amd64`, `linux/amd64`, `linux/arm64`.

## 4. Pairing

1. On the host, `boxherd invite` creates a single-use invite that expires in 10 minutes. It contains the host's Tailscale address, a port, a random secret of at least 128 bits, and the fingerprint of the host's SSH public key.
2. The host opens a pairing listener on its Tailscale address only, and only while an invite is active.
3. On the client, the user pastes the invite and clicks Connect, or runs `boxherd join <invite>`.
4. Both sides prove they know the secret with an HMAC over the exchanged data. The secret itself is never sent.
5. The client sends its SSH host key, OS, architecture, username and proposed alias. The host sends its public key.
6. The client enables `sshd` and adds the host's key to `authorized_keys`.
7. The host connects over SSH, checks the client's host key against the one it received, and marks the machine as paired.

Enabling `sshd` needs admin rights, so expect one password prompt. Tell the user what will change before asking.

The `authorized_keys` entry should be limited to the host:

```text
from="<host tailscale IPv4>,<host tailscale IPv6>",restrict,pty ssh-ed25519 AAAA... boxherd:<host-id>
```

**Rules**

- Never accept an unknown or changed host key automatically.
- Never overwrite `authorized_keys` or `~/.ssh/config`. Make a targeted edit and keep a backup.
- `boxherd leave` on the client removes the host's key, the Claude token and the background service.
- `boxherd rm <alias>` does the same from the host. If the client is offline, say that cleanup is still pending.

## 5. Machines, aliases and status

An alias is lowercase ASCII with digits and hyphens, for example `mini` or `gpu`. It is only a label: identity is the SSH host key, so renaming needs no new pairing.

| Address | Meaning |
|---|---|
| `mini` | One machine |
| `mini:siftlume` | A machine and a registered project directory |
| `@linux` | Every machine with that tag |

- Each machine has a short description, such as "Linux, 32 GB, runs models". `boxherd ls --json` includes it so an agent can choose a machine.
- An unknown alias is an error that lists the valid ones. Never guess the nearest match.
- Write entries to a separate file and `Include` it from `~/.ssh/config`, so `ssh mini` works in any tool.

| Status | Meaning |
|---|---|
| Ready | SSH works and Claude Code is logged in |
| Working | A job is running; show its name and duration |
| Needs attention | SSH works, but Claude Code is missing, failing or logged out |
| Offline | Unreachable; show when it was last seen |

The host cannot tell whether an offline machine is asleep, switched off or disconnected. The UI must not claim to know.

## 6. Keep-awake

| Mode | Behavior |
|---|---|
| Off | Normal sleep behavior |
| During jobs (default) | Awake while a job runs |
| Always | Awake while the service runs |

The mode can be changed on the client or from the host.

- macOS: `caffeinate`
- Linux: `systemd-inhibit`

A small background service holds the lock, so a dropped connection does not let the machine sleep. Use a LaunchAgent on macOS and a systemd user service on Linux.

Show these limits in the UI: closing a laptop lid will usually still put it to sleep, and the host generally cannot wake a sleeping machine.

## 7. Claude Code setup and login

`boxherd setup <alias>` installs Claude Code, configures login and runs a short test prompt.

**Default: shared token.** The user runs `claude setup-token` once and pastes the result into a hidden prompt. The host sends it to clients over SSH.

- It lasts one year and uses the owner's Claude subscription.
- It does not support Remote Control or claude.ai connectors.
- All machines share the plan's usage limits.

**Alternative: login per machine**, using `claude auth login` in an interactive SSH session.

**Token rules**

- Send it over stdin. Never put it in arguments, logs, UI responses or error messages.
- Store it in a file with mode `0600` and pass it only to the Claude process as `CLAUDE_CODE_OAUTH_TOKEN`.
- `ANTHROPIC_API_KEY` and `ANTHROPIC_AUTH_TOKEN` take priority over this token. Remove them from the job's environment, or usage may be billed elsewhere.
- Do not use `--bare`: it ignores this token. The docs say `--bare` will become the default for `-p` in a future release, so test each Claude Code upgrade.
- Only send the token to machines the owner controls. Removing the file from a client does not revoke the token itself.

## 8. Jobs and conversations

First turn, run in the project directory:

```bash
claude -p "<prompt>" --output-format stream-json --verbose \
  --permission-mode acceptEdits --permission-prompts none
```

Later turns add `--resume <session_id>`. Boxherd stores the session ID, so the orchestrator only needs the job name.

- Jobs run detached from SSH. A dropped connection must not stop them.
- Store each job on the client: metadata, prompt, event log, stderr, exit code and final result.
- `run`, `reply` and `wait` return only the final result by default. Full events go to the log, which protects the orchestrator's context window.
- Check `is_error` before treating `result` as an answer. `subtype` can be `success` even when an API error ended the run.
- To stop a job, send SIGINT first, then SIGTERM if it does not exit.
- If the job's process is gone and there is no result, report it as `lost`, never as done.
- **Default:** one running job per project directory. Offer a git worktree for parallel work.

**Permissions**

- **Default:** `acceptEdits`, plus an allowlist per project passed with `--allowedTools`. Anything else that needs approval is denied, and the denial is shown in the job result.
- Never make `bypassPermissions` the default.
- `claude -p` loads a project's hooks and MCP servers without a trust prompt. Only register trusted project directories.
- After V1: send approval requests to the host UI with `--permission-prompt-tool`. A person, not the orchestrator, should approve risky actions such as deletes and deploys.

Require Claude Code v2.1.259 or later, which introduced `--permission-prompts`.

## 9. CLI

```text
boxherd init                              set up this machine as the host
boxherd invite                            create an invite
boxherd join <invite> [--alias mini]      pair this machine with a host
boxherd leave                             disconnect this machine
boxherd setup <alias>                     install Claude Code and log in
boxherd ls                                list machines and status
boxherd rename <alias> <new>              rename a machine
boxherd rm <alias>                        remove a machine
boxherd project add <alias>:<name> <path> register a project directory
boxherd awake <alias> off|jobs|always     set keep-awake mode
boxherd run <target> "<prompt>" --name <job> [--detach]
boxherd reply <job> "<prompt>" [--detach]
boxherd jobs                              list jobs
boxherd logs <job> [--follow]
boxherd wait <job>
boxherd stop <job>
boxherd ui                                open the management UI
```

- Every command that returns data supports `--json`.
- JSON keys, status values and error codes are always English, whatever the UI language.
- Use distinct exit codes for: job failed, machine offline, unknown target, login problem.

## 10. Management UI

**Screens**

1. **First run**: choose host or client.
2. **Machines** (host): alias, description, status, keep-awake mode, current job, Add machine.
3. **Machine detail** (host): projects, Claude Code version and login state, recent jobs, rename, remove.
4. **Jobs** (host): progress, conversation, reply box, stop.
5. **Connect** (client): invite field, connection state, keep-awake mode, Disconnect.
6. **Settings**: language, theme, Claude token.

**Languages**

- English and Vietnamese, with every visible string in translation files. No hard-coded text.
- Follow the system language on first run, fall back to English, and let the user switch without a restart.
- CLI help and messages are translated too, with `--lang en|vi` to override.
- Do not translate aliases, job names, logs or Claude's replies.
- Check layouts with Vietnamese text and use a font that covers all Vietnamese diacritics.
- A CI check fails when a key exists in one language and not the other.

**Themes**

- Light, dark, and System (default). System follows OS changes live.
- Define colors as design tokens (CSS variables). Components never use raw color values.
- Apply the saved theme before first paint, so the page does not flash.
- Meet WCAG AA contrast in both themes. Status always has a text label or icon as well as color.

**Local security**

- Bind to `127.0.0.1` only.
- Require a random session token, and check the `Host` and `Origin` headers, so other websites cannot send commands to the app.

## 11. Security summary

A compromised host means every client is compromised. Therefore:

- The host's private key never leaves the host. Store it with mode `0600`.
- Clients accept the host's key only from the host's Tailscale addresses.
- Every client has a local Disconnect that works without the host.
- Do not store the user's admin password.
- Keep an activity log on the host: what was sent, where and when, with secrets removed.

## 12. Check these on real machines first

These are expected platform problems. They have not been tested.

- **macOS, enabling Remote Login:** `systemsetup -setremotelogin on` may need Full Disk Access. Have a fallback that guides the user to System Settings.
- **macOS, file access:** jobs started over SSH may be blocked from Desktop, Documents and Downloads.
- **macOS, Tailscale CLI:** its location differs between the App Store and standalone versions.
- **macOS, signing:** downloaded binaries need signing and notarization before they are shared with others.
- **Linux, inhibitor rights:** `systemd-inhibit` may be refused outside a local desktop session. A polkit rule may be needed.
- **Linux, user services:** may need `loginctl enable-linger` to run without a logged-in user.
- **Linux, SSH service name:** `ssh` on Debian and Ubuntu, `sshd` on most others.
- **PATH over SSH:** non-interactive shells may not find `claude`. Save its absolute path during setup.

## 13. Build order

| Step | Scope | Done when |
|---|---|---|
| 1. Pairing | `init`, `invite`, `join`, `leave`, `ls`, aliases | A new Mac and a new Linux machine each pair with one command; an expired or reused invite is rejected |
| 2. Setup | `setup`, token handling | A test prompt succeeds on both; the token appears in no log or process list |
| 3. Jobs | `run`, `reply`, `jobs`, `logs`, `wait`, `stop` | A second turn remembers the first; a job survives the host going offline and its result can be read later |
| 4. Awake and status | background service, `awake`, heartbeat | A client stays awake during a job and can sleep afterwards; all four statuses display correctly |
| 5. UI | screens above, two languages, themes | Every V1 action works in both languages and both themes |
| 6. After V1 | MCP server, approvals in the UI, Windows | Plan separately |

Start with a small spike: pair one Mac with one Linux machine, then run two turns of the same conversation. It tests most of section 12 early.

## 14. Open questions for the owner

1. **Which user account should jobs run under?** A separate account without sudo is safer, but it cannot easily reach existing projects. Default: the current user, with a clear warning.
2. **Is Tailscale acceptable as a requirement?** Default: yes. Boxherd detects it and guides installation.
3. **Will other people use this app?** If so, signing, updates and separate Claude accounts need planning. Default: personal use only.

## 15. Existing projects to look at

Only their descriptions were read. Neither was tested.

- [hyodar/hive](https://github.com/hyodar/hive): sets up AI tools and Tailscale on workers over SSH.
- [claude-coordinator](https://pypi.org/project/claude-coordinator/): coordinates Claude Code workers across machines.

Claude Desktop also supports SSH sessions and installs Claude Code on the remote machine. It covers hands-on work, but not pairing or orchestration as described here.

## 16. References

- [Claude Code authentication](https://code.claude.com/docs/en/authentication)
- [Run Claude Code programmatically](https://code.claude.com/docs/en/headless)
- [Claude Code CLI reference](https://code.claude.com/docs/en/cli-reference)
- [Claude Desktop SSH sessions](https://code.claude.com/docs/en/desktop-ssh)
- [Tailscale SSH](https://tailscale.com/docs/features/tailscale-ssh): its server does not support Windows, and on macOS needs the open source variant. This is why Boxherd uses the OS `sshd`.
