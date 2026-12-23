#!/usr/bin/env bash
# Try Boxherd on one computer: this machine is the host, a container is a Linux
# client. Needs Docker (tested with OrbStack on macOS), Tailscale and a built
# bin/boxherd. The host side uses your real ~/.boxherd.
#
#   scripts/docker-client.sh up             build and start the client
#   scripts/docker-client.sh ui             open the host's UI
#   scripts/docker-client.sh invite         or make an invite on the command line
#   scripts/docker-client.sh join           find hosts that are open to new machines
#   scripts/docker-client.sh join <invite>  or pair with an invite
#   scripts/docker-client.sh down           remove the client
#
# BOXHERD_CLIENT_NAME and BOXHERD_CLIENT_PORT run a second client.
set -euo pipefail

root=$(cd "$(dirname "$0")/.." && pwd)
name=${BOXHERD_CLIENT_NAME:-boxherd-client}
port=${BOXHERD_CLIENT_PORT:-2222}

mac_addr() { tailscale ip -4 2>/dev/null | head -n 1; }

case "${1:-}" in
up)
	context=$(mktemp -d)
	trap 'rm -rf "$context"' EXIT
	arch=$(docker info --format '{{.Architecture}}')
	case "$arch" in aarch64 | arm64) arch=arm64 ;; x86_64 | amd64) arch=amd64 ;; *) echo "unknown architecture $arch" >&2; exit 1 ;; esac
	(cd "$root" && CGO_ENABLED=0 GOOS=linux GOARCH=$arch go build -o "$context/boxherd" ./cmd/boxherd)
	cp "$root/scripts/docker-client/Dockerfile" "$root/test/e2e/systemctl" "$context/"
	docker build -q --build-arg "SSH_PORT=$port" -t "$name" "$context" >/dev/null
	docker rm -f "$name" >/dev/null 2>&1 || true
	addr=$(mac_addr)
	[ -n "$addr" ] || { echo "Tailscale is not connected" >&2; exit 1; }
	docker run -d --init --name "$name" --hostname docker-box -p "$addr:$port:$port" \
		-e BOXHERD_SSH_PORT="$port" -e BOXHERD_PEERS="$addr" "$name" >/dev/null
	echo "Client is running. Next: $0 ui  (or: $0 invite)"
	;;
ui)
	"$root/bin/boxherd" ui
	;;
invite)
	"$root/bin/boxherd" invite
	;;
join)
	[ $# -le 2 ] || { echo "usage: $0 join [<invite>]" >&2; exit 2; }
	run=(docker exec -u dev -w /home/dev -e HOME=/home/dev)
	if [ $# -eq 2 ]; then
		"${run[@]}" "$name" boxherd join "$2" --alias docker --yes
	else
		# The container has no Tailscale and no real network of its own, so it
		# is told where to look (BOXHERD_PEERS, set by "up").
		"${run[@]}" -it "$name" boxherd join --alias docker
	fi
	# There is no systemd, so the background service is started by hand.
	"${run[@]}" -d "$name" boxherd service
	;;
down)
	docker rm -f "$name"
	;;
*)
	sed -n '2,14p' "$0" >&2
	exit 2
	;;
esac
