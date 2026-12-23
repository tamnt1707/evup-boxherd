#!/usr/bin/env bash
# End to end: a host and a client in two containers, talking over a real
# network to a real sshd. Only Claude Code is a stand-in.
set -euo pipefail

here=$(cd "$(dirname "$0")" && pwd)
root=$(cd "$here/../.." && pwd)
suffix=$$
image=boxherd-e2e
net=boxherd-e2e-$suffix
host=bh-host-$suffix
client=bh-client-$suffix
subnet=${BOXHERD_E2E_SUBNET:-10.213.77}
token=sk-ant-oat01-e2e-token-0123456789
context=$(mktemp -d)

cleanup() {
	docker rm -f "$host" "$client" >/dev/null 2>&1 || true
	docker network rm "$net" >/dev/null 2>&1 || true
	rm -rf "$context"
}
trap cleanup EXIT

step() { printf '\n== %s\n' "$*"; }
fail() {
	printf 'FAIL: %s\n' "$*" >&2
	exit 1
}
# expect <text> <needle>
expect() { case "$1" in *"$2"*) ;; *) fail "expected \"$2\" in: $1" ;; esac }
refute() { case "$1" in *"$2"*) fail "did not expect \"$2\" in: $1" ;; esac }

# Run a shell command as the user of each machine.
h() { docker exec -i -u owner -w /home/owner -e HOME=/home/owner -e BOXHERD_ADDRS="$subnet.10" "$host" sh -c "$1"; }
c() { docker exec -i -u dev -w /home/dev -e HOME=/home/dev "$client" sh -c "$1"; }
# status <machine function> <command>: prints the exit code.
status() {
	local code=0
	"$1" "$2" >/dev/null 2>&1 || code=$?
	echo "$code"
}

step "build"
arch=$(docker info --format '{{.Architecture}}')
case "$arch" in aarch64 | arm64) arch=arm64 ;; x86_64 | amd64) arch=amd64 ;; *) fail "unknown architecture $arch" ;; esac
(cd "$root" && CGO_ENABLED=0 GOOS=linux GOARCH=$arch go build -trimpath -o "$context/boxherd" ./cmd/boxherd)
cp "$here/Dockerfile" "$here/install-claude.sh" "$here/systemctl" "$root/internal/testenv/fakeclaude.sh" "$context/"
docker build -q -t "$image" "$context" >/dev/null

step "start the machines"
docker network create --subnet "$subnet.0/24" "$net" >/dev/null
docker run -d --init --name "$host" --hostname hostbox --network "$net" --ip "$subnet.10" "$image" >/dev/null
docker run -d --init --name "$client" --hostname mini --network "$net" --ip "$subnet.20" "$image" >/dev/null

# invite [flags]: starts `boxherd invite` on the host and sets $code.
invite() {
	h 'rm -f invite.out invite.exit'
	docker exec -d -u owner -w /home/owner -e HOME=/home/owner -e BOXHERD_ADDRS="$subnet.10" "$host" \
		sh -c "boxherd invite --json $* > invite.out 2>&1; echo \$? > invite.exit"
	code=
	for _ in $(seq 50); do
		code=$(h 'sed -n "s/.*\"invite\":\"\(bh1\.[^\"]*\)\".*/\1/p" invite.out 2>/dev/null' || true)
		[ -n "$code" ] && return
		sleep 0.2
	done
	fail "no invite: $(h 'cat invite.out')"
}
invite_result() {
	for _ in $(seq 100); do
		h 'test -s invite.exit' && break
		sleep 0.2
	done
	h 'cat invite.out; printf "exit="; cat invite.exit'
}

step "init"
expect "$(status h 'boxherd ls')" 1
h 'boxherd init'
printf 'Host example\n  User me\n' | h 'umask 077; mkdir -p .ssh && cat > .ssh/config'

step "an expired invite is rejected"
invite --ttl 1s
sleep 2
out=$(c "boxherd join $code --yes --json" || true)
expect "$out" invite_expired
expect "$(invite_result)" invite_expired

step "join turns the SSH server on and pairs"
c 'pgrep -x sshd' && fail "sshd is already running"
invite
expect "$(c "boxherd join $code --json" || true)" confirm_required
out=$(c "boxherd join $code --alias mini --yes 2>&1") || fail "join: $out"
printf '%s\n' "$out"
expect "$out" "Joining will change this machine"
expect "$out" "systemctl enable --now ssh"
expect "$out" 'Paired as "mini"'
expect "$out" "background service could not be started"
c 'pgrep -x sshd' >/dev/null || fail "sshd was not started"
expect "$(invite_result)" 'exit=0'
# The client has no Tailscale, so its own subnet is allowed too.
expect "$(c 'cat .ssh/authorized_keys')" "from=\"$subnet.10,$subnet.0/24\",restrict,pty ssh-ed25519"

step "a used invite is rejected"
out=$(c "boxherd leave --yes" && c "boxherd join $code --yes --json" || true)
expect "$out" host_unreachable
refute "$(c 'cat .ssh/authorized_keys')" boxherd:
h 'boxherd forget mini --yes'
invite
c "boxherd join $code --alias mini --yes" >/dev/null 2>&1 || fail "rejoin"
expect "$(invite_result)" 'exit=0'

step "plain ssh uses the alias"
expect "$(h 'ssh mini echo reached-$USER')" reached-
expect "$(h 'cat .ssh/config')" "Host example"

step "setup installs Claude Code and sends the token"
expect "$(h 'boxherd ls')" "Needs attention: Claude Code is missing"
printf '%s\n' "$token" | h 'boxherd token set'
out=$(h 'boxherd setup mini 2>&1') || fail "setup: $out"
expect "$out" "Installed Claude Code"
expect "$(c 'stat -c %a .boxherd/client-claude-token')" 600

step "status, load and keep-awake"
# No systemd here, so the service is started by hand.
docker exec -d -u dev -w /home/dev -e HOME=/home/dev "$client" boxherd service
sleep 1
h 'boxherd awake mini always'
sleep 4
out=$(h 'boxherd ls --json')
for key in '"status": "ready"' '"latency_ms"' '"cpu_percent"' '"mem_total_bytes"' '"disk_free_bytes"' '"uptime_seconds"' '"service": true' '"awake_error"'; do
	expect "$out" "$key"
done
h 'boxherd ls'
expect "$(h 'boxherd --lang vi ls')" "Sẵn sàng"
watch=$(h 'timeout 4 boxherd ls --watch --interval 1s --json' || true)
[ "$(printf '%s\n' "$watch" | wc -l)" -ge 2 ] || fail "watch: $watch"
h 'boxherd awake mini jobs'

step "logout removes the token, then signs the machine itself out"
expect "$(h 'boxherd logout mini --json' || true)" confirm_required
h 'boxherd run mini "SLEEP" --name busy --detach'
expect "$(h 'boxherd logout mini --yes --json' || true)" logout_busy
h 'boxherd stop busy' >/dev/null
out=$(h 'boxherd logout mini --yes --json') || fail "logout: $out"
expect "$out" '"removed": "token"'
c 'test ! -e .boxherd/client-claude-token' || fail "the token stayed"
c 'test ! -e .local/bin/logouts' || fail "the machine's own login was signed out"
out=$(h 'boxherd logout mini --yes --json') || fail "logout of the own login: $out"
expect "$out" '"removed": "own"'
expect "$(c 'cat .local/bin/logouts')" logout
expect "$(h 'boxherd ls')" "Needs attention"
c 'rm .local/bin/logged-out'
h 'boxherd setup mini' >/dev/null 2>&1 || fail "setup after logout"

step "projects and a two-turn conversation"
c 'mkdir -p code/app && cd code/app && git init -q && git config user.email e2e@example.invalid && git config user.name e2e && git commit -q --allow-empty -m init'
h 'boxherd project add mini:app "~/code/app"'
out=$(h 'boxherd run mini:app "remember 42" --name talk')
expect "$out" "first prompt was: remember 42"
out=$(h 'boxherd reply talk "what did I say?"')
expect "$out" "first prompt was: remember 42"
expect "$(h 'boxherd logs talk')" "Turn 2"
expect "$(h 'boxherd jobs')" mini:app
expect "$(h 'boxherd run mini:app "hi" --name tree --worktree')" "first prompt was: hi"

step "a model is chosen for a job and kept by a reply"
expect "$(h 'boxherd run mini "hi" --name picked --model haiku --json')" '"model": "claude-haiku-test"'
expect "$(h 'boxherd reply picked "more" --json')" '"model": "claude-haiku-test"'
expect "$(h 'boxherd reply picked "more" --model opus --json')" '"model": "claude-opus-test"'
expect "$(h 'boxherd run mini hi --model gpt --json' || true)" bad_model

step "stop"
h 'boxherd run mini "SLEEP" --name long --detach'
expect "$(h 'boxherd ls')" "Working"
# The token must not be visible in any process's arguments.
refute "$(docker exec "$client" ps -eo args)" "$token"
refute "$(docker exec "$host" ps -eo args)" "$token"
expect "$(h 'boxherd stop long')" stopped
expect "$(status h 'boxherd wait long')" 3

step "a job survives the network going away"
h 'boxherd run mini "SLEEP" --name away --detach'
docker network disconnect "$net" "$client"
expect "$(h 'boxherd ls')" Offline
expect "$(status h 'boxherd run mini hi')" 4
c 'touch .local/bin/wake'
sleep 2
docker network connect --ip "$subnet.20" "$net" "$client"
expect "$(h 'boxherd wait away')" "woke up"

step "exit codes"
expect "$(status h 'boxherd run nobody hi')" 5
expect "$(status h 'boxherd run mini FAIL')" 3

step "the token is in no log or output"
c "grep -rl '$token' .boxherd/jobs .boxherd/activity.log 2>/dev/null" && fail "token in client files"
refute "$(h 'cat .boxherd/activity.log; boxherd logs talk --json; boxherd ls --json')" "$token"

step "management UI answers only with its session"
docker exec -d -u owner -w /home/owner -e HOME=/home/owner -e BOXHERD_NO_UPDATE_CHECK=1 "$host" sh -c 'boxherd ui --no-open --port 7777 > ui.out 2>&1'
sleep 1
expect "$(h 'cat ui.out')" "http://127.0.0.1:7777"
expect "$(h 'curl -s -o /dev/null -w %{http_code} http://127.0.0.1:7777/api/machines')" 401
expect "$(h 'curl -s -o /dev/null -w %{http_code} -H "Host: evil.example" http://127.0.0.1:7777/')" 403

step "rm without proof of cleanup is not reported as done"
c 'boxherd leave --yes' >/dev/null
out=$(h 'boxherd rm mini --yes --json' || true)
expect "$out" cleanup_unverified
expect "$(h 'boxherd ls')" mini
h 'boxherd forget mini --yes'
invite
c "boxherd join $code --alias mini --yes" >/dev/null 2>&1 || fail "rejoin"
expect "$(invite_result)" 'exit=0'
h 'boxherd setup mini' >/dev/null 2>&1 || fail "setup again"

step "rm cleans the client"
h 'boxherd rm mini --yes'
refute "$(c 'cat .ssh/authorized_keys')" boxherd:
c 'test ! -e .boxherd/client-claude-token' || fail "the token stayed"
expect "$(h 'boxherd ls')" "No machines yet"

step "leave works without the host"
invite
c "boxherd join $code --alias mini --yes" >/dev/null 2>&1 || fail "rejoin"
expect "$(invite_result)" 'exit=0'
docker network disconnect "$net" "$client"
c 'boxherd leave --yes'
docker network connect --ip "$subnet.20" "$net" "$client"
refute "$(c 'cat .ssh/authorized_keys')" boxherd:
expect "$(h 'boxherd ls')" "Needs attention: key refused"
h 'boxherd forget mini --yes'

# as_old_client: rewrites the client's files as earlier versions stored them.
as_old_client() {
	c "printf '%s' '{\"role\":\"client\",\"host_id\":\"$upstream\",\"host_addr\":\"$subnet.10\",\"alias\":\"mini\"}' > .boxherd/config.json"
}

step "an old client is converted while a job runs"
invite
c "boxherd join $code --alias mini --yes" >/dev/null 2>&1 || fail "rejoin"
expect "$(invite_result)" 'exit=0'
h 'boxherd setup mini' >/dev/null 2>&1 || fail "setup"
upstream=$(h 'sed -n "s/.*\"host_id\": \"\([^\"]*\)\".*/\1/p" .boxherd/config.json')
c 'rm -f .local/bin/wake'
h 'boxherd run mini "SLEEP" --name upgrade --detach'
c 'mv .boxherd/client-claude-token .boxherd/claude-token'
as_old_client
expect "$(h 'boxherd ls')" "Working"
expect "$(c 'cat .boxherd/config.json')" '"paired"'
c 'test -s .boxherd/client-claude-token && test ! -e .boxherd/claude-token' || fail "the token was not moved"
c 'touch .local/bin/wake'
expect "$(h 'boxherd wait upgrade')" "woke up"
h 'boxherd reply upgrade "still there?"' >/dev/null
expect "$(c 'cat .local/bin/env')" "CLAUDE_CODE_OAUTH_TOKEN=$token"

step "an interrupted conversion is finished"
as_old_client # the token has its new name already
expect "$(h 'boxherd ls')" "Ready"
expect "$(c 'cat .boxherd/config.json')" '"paired"'
c 'test -s .boxherd/client-claude-token' || fail "the token was lost"

step "an old host config still works"
h "printf '%s' '{\"role\":\"host\",\"host_id\":\"$upstream\"}' > .boxherd/config.json"
expect "$(h 'boxherd ls')" mini
h 'test -s .boxherd/claude-token' || fail "the host token moved"

step "the client takes the host role too"
own=sk-ant-oat01-own-host-token-0123456789
out=$(c 'boxherd init 2>&1') || fail "init on the client: $out"
expect "$out" "Whoever controls the host above"
printf '%s\n' "$own" | c 'boxherd token set'
expect "$(c 'boxherd ls')" "No machines yet"
h 'boxherd run mini "which token?"' >/dev/null
env=$(c 'cat .local/bin/env')
expect "$env" "CLAUDE_CODE_OAUTH_TOKEN=$token"
refute "$env" "$own"

step "a machine cannot join its own invite"
invite
expect "$(h "boxherd join $code --yes --json" || true)" own_invite

step "leaving keeps the host role"
key=$(c 'cat .boxherd/id_ed25519.pub')
c 'boxherd leave --yes' >/dev/null
expect "$(c 'cat .boxherd/claude-token')" "$own"
expect "$(c 'cat .boxherd/id_ed25519.pub')" "$key"
c 'test ! -e .boxherd/client-claude-token' || fail "the client token stayed"
expect "$(c 'boxherd ls')" "No machines yet"

step "a host joins another host"
h 'boxherd forget mini --yes'
invite
expect "$(c "boxherd join $code --alias mini --json" || true)" confirm_required
out=$(c "boxherd join $code --alias mini --yes 2>&1") || fail "join on a host: $out"
expect "$out" "Whoever controls the host above"
expect "$(invite_result)" 'exit=0'
expect "$(c 'cat .boxherd/claude-token')" "$own"
h 'boxherd rm mini --yes'
expect "$(c 'cat .boxherd/claude-token')" "$own"

step "a host is found on the network and both sides compare a code"
# No invite and no Tailscale: broadcast discovery and pairing over the Docker
# network. script gives each side the terminal the comparison needs, and what is
# typed comes from a file that grows.
c 'boxherd leave --yes' >/dev/null 2>&1 || true
# on_terminal <container> <user> <name> <command>
on_terminal() {
	docker exec -d -u "$2" -w "/home/$2" -e "HOME=/home/$2" -e NO_COLOR=1 "$1" \
		sh -c "rm -f $3.in; : > $3.in; tail -f $3.in | script -qfec '$4' /dev/null > $3.out 2>&1"
}
# seen <machine function> <file> <text>
seen() {
	for _ in $(seq 100); do
		$1 "grep -qF '$3' $2" 2>/dev/null && return
		sleep 0.2
	done
	fail "no \"$3\" in $2: $($1 "cat $2")"
}
# The host is not asked to use BOXHERD_ADDRS, so it has only the local network.
on_terminal "$host" owner accept "boxherd accept"
seen h accept.out "can be found"
out=$(c 'boxherd join --list --json')
expect "$out" '"name": "hostbox"'
expect "$out" "\"addr\": \"$subnet.10\""
on_terminal "$client" dev join "boxherd join --alias found"
seen c join.out "Number, or the host"
# A "y" typed before the code is on screen must not confirm it.
c 'printf "1\ny\n" >> join.in'
seen c join.out "Join it?"
sleep 1
refute "$(c 'cat join.out')" "Waiting for the host"
seen h accept.out "Approve it?"
mine=$(c 'sed -n "s/.*Code: \([0-9]* [0-9]*\).*/\1/p" join.out')
[ -n "$mine" ] || fail "no code on the client: $(c 'cat join.out')"
expect "$(h 'cat accept.out')" "Code: $mine"
refute "$(c 'cat .ssh/authorized_keys')" boxherd:
h 'echo y >> accept.in'
sleep 1
refute "$(c 'cat .ssh/authorized_keys')" boxherd:
c 'echo y >> join.in'
seen c join.out 'Paired as "found"'
seen h accept.out "found joined"
expect "$(c 'cat .ssh/authorized_keys')" "from=\"$subnet.0/24\",restrict,pty ssh-ed25519"
expect "$(h 'boxherd ls --json')" "\"addr\": \"$subnet.20\""
expect "$(h 'ssh found whoami')" dev
refute "$(c 'boxherd join --list --json')" hostbox # nothing listens any more
h 'boxherd rm found --yes'

printf '\nPASS\n'
