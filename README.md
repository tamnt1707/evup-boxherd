# Boxherd

Manage your own macOS and Linux machines from one **host**, and hand work to
Claude Code on the others (**clients**). One binary does both, and a machine may
hold both roles. All control goes from the host to a client over SSH, on your
[Tailscale](https://tailscale.com) network, or on your local network when the
machine was added there. The client opens no control port.

[Latest release](https://github.com/tamnt1707/evup-boxherd/releases/latest) ·
[Tiếng Việt](#cài-đặt)

## Install

**Mac app** (macOS 13 or later, Apple silicon or Intel):

```sh
curl -fsSL https://raw.githubusercontent.com/tamnt1707/evup-boxherd/main/scripts/get-app.sh | sh
```

**Command line only** (macOS or Linux, `arm64` or `amd64`):

```sh
curl -fsSL https://raw.githubusercontent.com/tamnt1707/evup-boxherd/main/scripts/get.sh | sh
```

**From source** (Go 1.27+, Node and pnpm; the app also needs the Xcode command
line tools):

```sh
git clone https://github.com/tamnt1707/evup-boxherd.git && cd evup-boxherd
make install      # the command, in ~/.local/bin
make app-install  # the Mac app, in ~/Applications
```

**The app is not signed with a Developer ID and not notarized.** The command
above downloads it without the quarantine flag, so it opens directly. A `.dmg`
downloaded in a browser is blocked the first time: open Boxherd once, dismiss the
warning, then choose **Open Anyway** in **System Settings → Privacy & Security**.

Both [scripts](scripts) check the download against the release's `SHA256SUMS`
and never use `sudo`. The app goes to `/Applications` if you can write there,
else to `~/Applications`; quit Boxherd before updating it. The command goes to
`/usr/local/bin`, else `~/.local/bin`. `BOXHERD_VERSION` picks a release,
`BOXHERD_APP_DIR` and `BOXHERD_BIN_DIR` another directory; set them on the `sh`
side of the pipe, as in `… | BOXHERD_VERSION=0.1.0 sh`.

### Cài đặt

[Bản phát hành mới nhất](https://github.com/tamnt1707/evup-boxherd/releases/latest)

Ứng dụng Mac (macOS 13 trở lên, chip Apple hoặc Intel):

```sh
curl -fsSL https://raw.githubusercontent.com/tamnt1707/evup-boxherd/main/scripts/get-app.sh | sh
```

Chỉ dòng lệnh (macOS hoặc Linux):

```sh
curl -fsSL https://raw.githubusercontent.com/tamnt1707/evup-boxherd/main/scripts/get.sh | sh
```

Từ mã nguồn (cần Go, Node, pnpm; ứng dụng cần thêm Xcode command line tools):
`make install` cho lệnh, `make app-install` cho ứng dụng.

**Ứng dụng chưa được ký bằng Developer ID và chưa notarize.** Lệnh cài ở trên
tải về không bị gắn cờ cách ly nên mở được ngay. File `.dmg` tải bằng trình
duyệt sẽ bị chặn lần đầu: mở Boxherd một lần, đóng cảnh báo, rồi chọn **Open
Anyway** trong **System Settings → Privacy & Security**.

Tailscale, signed in to the same network on both sides, is recommended. Without
it, a machine can be added and used over the local network (see
[Without an invite](#without-an-invite)). Clients also need an
SSH server: built into macOS (Remote Login), `openssh-server` on Linux.

## Quick start

```sh
# On the host
boxherd init
boxherd invite                       # prints: boxherd join bh1.…

# On the machine to add (lists what will change, then asks)
boxherd join bh1.… --alias mini

# Back on the host
claude setup-token                   # once; copy the token
boxherd token set                    # paste it (hidden)
boxherd setup mini                   # installs Claude Code and runs a test prompt
boxherd ls                           # status, ping, CPU, RAM, current job
boxherd project add mini:app ~/code/app --allow 'Bash(go test:*)'
boxherd run mini:app "fix the failing test" --name fix
boxherd reply fix "now update the changelog"
```

`boxherd ui` opens the same controls in a browser, on `127.0.0.1` only.

## Without an invite

The new machine can look for the host instead, and the host approves it.

```sh
boxherd accept                # on the host: findable for 10 minutes
boxherd join                  # on the new machine: pick the host by name
boxherd join --list           # only list the hosts found
boxherd join 192.168.1.20     # or name the host's address
```

In the UI, switch on **Let new machines find this one** (Settings, or the **Add
machine** dialog; the host's name is set in Settings), then open **Connect** on
the new machine. The app, `boxherd ui` or `boxherd accept` has to be running.

Hosts are found among the online machines of your Tailscale network and by a
broadcast on the local network, on port 47771 (TCP and UDP). A name proves
nothing, so **both sides show a six-digit code**: confirm on each only when they
are the same. Nothing changes on the new machine before both have confirmed.
`--yes` does not skip this, and both commands need a terminal.

- The host listens only while the switch is on, on its Tailscale and private
  local addresses. It switches off after 10 minutes and after a restart. A probe
  learns only the host's name, ID and version.
- The codes come from an X25519 key exchange in which the new machine commits to
  its key first, so someone in between cannot make both codes equal except by
  luck. Requests are limited (one per address, three in all, 2 minutes each, 30
  per switch-on), which keeps that chance near 30 in a million. When they run
  out, the host says so: switch off and on again.
- A probe answer from outside the local subnet is ignored. A host seen over
  Tailscale and at one local address is listed once; two local addresses that
  claim the same host are both listed.
- When the pairing goes over the local network, the host's key is also accepted
  from that network's subnet, and the host records the machine as `<name>.local`
  when that leads to it, else by its address. Host keys stay pinned. On a
  network you share with strangers, prefer Tailscale.
- On macOS the first use asks to allow access to the local network.

## Both roles on one machine

A machine may manage others and, at the same time, be managed by **one** host:
run `boxherd init` on a client, or `boxherd join` on a host. A machine cannot
join its own invite. The two roles keep separate Claude tokens (`claude-token`
is the one you share as a host, `client-claude-token` the one received from the
host above), and `leave` removes only the client side. There is no command to
give up the host role.

Whoever controls the host above such a machine can run commands on it, and from
it on the machines it manages.

Configurations written by earlier versions are converted when first read. Quit
any older `boxherd ui` or Boxherd app first: an older program does not
understand the converted file.

## Commands

| Command | What it does |
|---|---|
| `init` | Make this machine a host |
| `invite [--ttl 10m]` | Create a single-use invite and wait for a machine |
| `join <invite> [--alias x] [--yes]` | Pair this machine with a host |
| `accept [--ttl 10m]` | Let new machines find this host, and approve them |
| `join [<address>] [--alias x]`, `join --list` | Find a host on the network and join it |
| `setup <alias> [--login]` | Install Claude Code; send the shared token, or log in on that machine |
| `logout <alias> [--yes]` | Sign Claude Code out on a machine (see below) |
| `leave [--yes]` | Disconnect this machine; works without the host |
| `ls [--watch] [--interval 3s]` | Every machine's status, latency, CPU, RAM and current job |
| `describe <alias> <text>`, `tag <alias> [tag…]` | Help yourself and agents choose a machine |
| `rename <alias> <new>` | Rename; no new pairing needed |
| `rm <alias>` / `forget <alias>` | Unpair and clean up / drop without contacting it |
| `project add <alias>:<name> <path> [--allow tool]`, `project rm`, `project ls` | Registered directories |
| `awake [<alias>] off\|jobs\|always` | Keep-awake mode (without an alias: this client) |
| `token set\|clear\|status` | The shared Claude token on the host |
| `run <target> "<prompt>" [--name j] [--model m] [--detach] [--worktree]` | Start a job on `mini`, `mini:app` or `@tag` |
| `reply <job> "<prompt>" [--model m] [--detach]` | Continue the conversation |
| `jobs`, `logs <job> [--follow] [--turn n]`, `wait <job>`, `stop <job>` | Follow and control jobs |
| `ui [--port n] [--no-open]` | Management UI |
| `mcp` | MCP server on stdio, for [Claude Desktop](#claude-desktop-mcp) |
| `version`, `help [command]` | |

`boxherd agent`, `service` and `job-run` are run by Boxherd itself.

Signing a machine in with its own account needs a person to open a link and
paste a code. `setup <alias> --login` does that in a terminal; in the UI, **Sign
in in Terminal** on the machine's page opens one running it.

`logout` removes the shared token from a machine. When the machine uses its own
login instead, it runs `claude auth logout` there, which signs that user out of
Claude Code outside Boxherd too. It asks first, and is refused while a job runs
on that machine. After removing the shared token, a machine that also has its own
login goes on using that one. It is not offered over MCP.

`--model` takes `opus`, `sonnet`, `haiku` or `fable`, the aliases of
`claude --model`. Without it `run` uses the machine's own default and `reply`
keeps the job's model. A machine with an older Boxherd refuses a model rather
than ignoring it. `run_job` and `reply_job` over MCP take `model` too.

Every operating system is also a tag (`@linux`, `@darwin`). A tag starts one job
per machine, named `<name>-<alias>`.

## Claude Desktop (MCP)

`boxherd mcp` lets an assistant hand work to your machines. It runs on the host,
speaks the [Model Context Protocol](https://modelcontextprotocol.io) on stdin
and stdout, and opens no network port. Add it to Claude Desktop's configuration
(macOS: `~/Library/Application Support/Claude/claude_desktop_config.json`,
Linux: `~/.config/Claude/claude_desktop_config.json`), with the absolute path of
your `boxherd`, then quit and reopen Claude Desktop. **Settings** on a host
shows this with the right path filled in:

```json
{
  "mcpServers": {
    "boxherd": { "command": "/Users/you/.local/bin/boxherd", "args": ["mcp"] }
  }
}
```

| Tool | What it does |
|---|---|
| `list_machines` | Aliases, status, load, description, tags, projects and their allowed tools |
| `run_job` | Start a job on `mini`, `mini:app` or `@tag`; returns at once |
| `wait_job` | Wait at most 50 s for the state, answer and denied actions; call again while it is `running` |
| `reply_job`, `stop_job` | Continue a conversation, stop a job |
| `list_jobs`, `get_job_log` | Read; long output is cut, and says so |

It cannot pair, rename or remove machines, register projects, or touch the token
or settings, so an assistant cannot widen its own permissions. A removal you
started on a machine that was offline is still finished when it lists machines
or jobs, as `boxherd ls` does. Jobs it starts run on your machines with your
Claude token, under the same rules as `boxherd run`, and are recorded in the
activity log. What a job answers comes from that machine: review what the
assistant does with it.

## Mac app

The web UI in a window of its own, with an icon in the Dock. It needs macOS 13
or later; see [Install](#install). Building it needs the Xcode command line
tools.

```sh
make app          # bin/Boxherd.app
make app-install  # copy it to ~/Applications
make dmg          # dist/Boxherd-<version>-<arch>.dmg; APP_ARCH=amd64 or arm64
```

To install from a `.dmg`, open it and drag **Boxherd** onto **Applications**.
A release has one for Apple silicon (`arm64`) and one for Intel (`amd64`).

- The app uses your real `~/.boxherd`, the same as the `boxherd` command.
- **Settings → Command line** puts `boxherd` at `/usr/local/bin/boxherd`, as a
  link to the program in the app, so updating the app updates the command. It
  asks for an administrator password only when it has to, and never overwrites a
  file. Move the app to Applications first.
- Closing the window quits the app. Jobs on your machines keep running.
- Run with arguments, the binary inside is the `boxherd` command. Pairing this
  Mac as a client records the path of that binary, so do not move the app
  afterwards.
- The app is signed ad hoc, not notarized. Built where it runs, it opens without
  a warning.

## For agents and scripts

- `--json` on every command that returns data. Keys, states and error codes are
  always English. A failure is `{"error":{"code","args","message"}}`.
- `run`, `reply` and `wait` print only the final answer and any denied actions.
  Progress and hints appear only on a terminal.
- A command that would ask for confirmation needs `--yes` without a terminal.
- `boxherd invite --json` prints [JSON Lines](https://jsonlines.org): first
  `{"invite","expires"}` at once, then `{"alias"}` when a machine has joined.
- `boxherd ls --watch --json` prints one JSON line per refresh.

| Exit code | Meaning |
|---|---|
| 0 | Success |
| 1 | Other error |
| 2 | Wrong usage |
| 3 | Job failed, lost or stopped |
| 4 | Machine offline |
| 5 | Unknown machine, project, tag or job |
| 6 | Login problem |

## Language

English and Vietnamese. The order is `--lang en|vi`, `BOXHERD_LANG`, the setting
chosen in the UI, then the system language. Strings live in
`internal/i18n/locales/<lang>/*.json`; tests fail when a key or placeholder is
missing in one language.

## Security

- Only join a host you control: it runs commands as your user. A compromised
  host means every client is compromised, and every machine managed by a client
  that is also a host.
- `rm` reports success only when the machine confirms the cleanup. If it
  refuses the host's key, run `boxherd leave` there and `boxherd forget` here.
- A machine cannot take an alias that is already a `Host` in your
  `~/.ssh/config`.
- A login that Claude rejects during a job shows as "not logged in" until
  `boxherd setup` succeeds again.
- What the host does is recorded in `~/.boxherd/activity.log`, without secrets.
- The host's key is accepted only from the host's addresses, with forwarding
  disabled. It is also accepted from the client's own subnet when the client has
  no Tailscale, or was added without an invite over the local network. Host keys are pinned; a changed one is refused.
- `authorized_keys` and `~/.ssh/config` get targeted edits, with a
  `.boxherd-bak` copy of the file as it was before Boxherd first changed it.
- The Claude token travels over SSH on stdin, is stored with mode `0600`, and is
  given only to the Claude process. `ANTHROPIC_API_KEY` and
  `ANTHROPIC_AUTH_TOKEN` are removed from it, and so is `ANTHROPIC_BASE_URL`
  when the shared token is used, so the token is not sent to another endpoint.
  Removing the file does not revoke the token.
- Jobs run with `acceptEdits` and deny everything else that would need approval.
- `claude -p` loads a project's hooks and MCP servers without asking: register
  only projects you trust.

## Limits

- Closing a laptop lid usually still puts it to sleep, and a sleeping machine
  cannot be woken. An offline machine may be asleep, off or disconnected.
- Not yet checked on real hardware: enabling Remote Login and Full Disk Access,
  file access to Desktop/Documents/Downloads from SSH jobs, the LaunchAgent,
  `caffeinate`, `systemd-inhibit` and user services on a real Linux desktop or
  server. See section 12 of [HANDOFF.md](HANDOFF.md).

## Development

```sh
make check        # format check, lint, Go and UI tests, build
make app-check    # tests and vet of the Mac app (app/)
make e2e          # two Docker containers: real sshd, real network, fake Claude
make test-docker  # go test -race on Linux
make lint-docker  # golangci-lint on Linux
```

GitHub Actions only builds and releases (push a `v*` tag to publish the binaries,
both `.dmg` files and `SHA256SUMS`), so run `make check` and `make e2e` before
pushing.

Build with `make build`, not `go build` alone: the web UI has to be built first
(`make ui`) to be embedded in the binary. `make dist` cross-compiles for `darwin`
and `linux`, `arm64` and `amd64`, into `dist/`; to install a prebuilt binary,
`scripts/install.sh dist/boxherd-linux-amd64`.

Tests use temporary home directories and set `BOXHERD_NO_SERVICE=1`, so they
never touch your `~/.ssh`, `~/.boxherd` or service manager.

Environment variables for tests and unusual setups: `BOXHERD_HOME` (state
directory), `BOXHERD_ADDRS` (comma-separated addresses instead of Tailscale's),
`BOXHERD_LAN` (comma-separated `address/bits` instead of the local subnets),
`BOXHERD_PEERS` (addresses to look for hosts at instead of the Tailscale peers),
`BOXHERD_DISCOVERY_PORT`,
`BOXHERD_SSH_PORT`, `BOXHERD_HOSTKEY_DIR`, `BOXHERD_CLAUDE_INSTALL` (installer
command), `BOXHERD_NO_SERVICE`.

### Try it on one computer

A Linux container can stand in for a second machine (Docker and Tailscale
needed, tested with OrbStack): `make build`, then
`scripts/docker-client.sh up`, `scripts/docker-client.sh ui`, choose **Add
machine**, and run `scripts/docker-client.sh join <invite>`. Remove it with
`scripts/docker-client.sh down`. With the switch on in **Add machine**,
`scripts/docker-client.sh join` without an invite finds this host instead. The host side uses your real `~/.boxherd`. The
container has no Tailscale, so the host's key is also accepted from the Docker
network it is on; no `BOXHERD_ADDRS` is needed.

## Bắt đầu nhanh

Boxherd quản lý nhiều máy macOS/Linux của bạn từ một **máy chủ** và giao việc
cho Claude Code trên các **máy khách**. Nên cài Tailscale trên cả hai máy; không
có thì vẫn dùng được trong cùng mạng nội bộ.

Cài đặt ở [đầu trang](#cài-đặt). Trên máy Mac đã có ứng dụng, lệnh `boxherd` lấy
ở **Cài đặt → Dòng lệnh**.

```sh
boxherd init                        # trên máy chủ
boxherd invite                      # in ra lệnh: boxherd join bh1.…

boxherd join bh1.… --alias mini     # trên máy muốn thêm

claude setup-token                  # trên máy chủ, một lần
boxherd token set                   # dán token (không hiển thị)
boxherd setup mini                  # cài và kiểm tra Claude Code
boxherd ls --watch                  # theo dõi trạng thái, độ trễ, CPU, RAM
boxherd run mini "kiểm tra dung lượng đĩa và báo lại" --name dia
boxherd reply dia "dọn bớt file tạm"
boxherd ui                          # giao diện web
```

Không cần lời mời: chạy `boxherd accept` trên máy chủ (hoặc bật **Cho máy mới
tìm thấy máy này** trong giao diện), rồi chạy `boxherd join` trên máy mới (hoặc
mở **Kết nối**). Hai máy hiện một mã 6 số; chỉ xác nhận khi hai mã giống nhau.

Chọn model: thêm `--model opus|sonnet|haiku|fable` vào `run` hoặc `reply` (MCP:
tham số `model`). Không chọn thì `run` dùng mặc định của máy đó, `reply` giữ
model của công việc. Máy chạy Boxherd cũ sẽ báo cần cập nhật chứ không bỏ qua.

Đăng nhập bằng tài khoản riêng của máy cần người mở link và dán mã:
`boxherd setup <máy> --login` làm việc đó trong terminal; trong giao diện, nút
**Đăng nhập trong Terminal** ở trang của máy mở terminal chạy lệnh này.

Đăng xuất Claude Code trên một máy: `boxherd logout mini`. Lệnh gỡ token dùng
chung; nếu máy đó dùng đăng nhập riêng thì chạy `claude auth logout` ở đó, tức
là đăng xuất người dùng đó cả ngoài Boxherd. Lệnh hỏi lại trước khi làm và bị
từ chối khi máy đó đang chạy công việc. Máy còn đăng nhập riêng sau khi gỡ token
sẽ dùng đăng nhập đó.

Thêm `--lang vi` để dùng tiếng Việt nếu hệ thống đang để tiếng Anh. Để ngắt một
máy khách khỏi máy chủ, chạy `boxherd leave` ngay trên máy đó.

Một máy có thể vừa là máy chủ, vừa là máy khách của **một** máy chủ khác (chạy
`boxherd init` trên máy khách, hoặc `boxherd join` trên máy chủ). Khi đó ai kiểm
soát máy chủ ở trên sẽ chạy được lệnh trên máy này, và từ đây trên các máy bạn
đang quản lý.

Boxherd dùng giấy phép [Apache 2.0](LICENSE).

## License

[Apache License 2.0](LICENSE). Copyright 2026 EvUp; see [NOTICE](NOTICE).
