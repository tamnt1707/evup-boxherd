#!/usr/bin/env bash
# Try Boxherd on one computer: this machine is the host, a container is a Linux
# client. Needs Docker (tested with OrbStack on macOS), Tailscale and a built
# bin/boxherd. The host side uses your real ~/.boxherd.
#
#   scripts/docker-client.sh up             build and start the client
#   scripts/docker-client.sh ui             open the host's UI, able to reach it
#   scripts/docker-client.sh join <invite>  pair the client with the host
#   scripts/docker-client.sh down           remove the client
set -euo pipefail

root=$(cd "$(dirname "$0")/.." && pwd)
name=boxherd-client
port=${BOXHERD_CLIENT_PORT:-2222}

mac_addr() { tailscale ip -4 2>/dev/null | head -n 1; }
# The client sees the host's SSH connections coming from Docker's gateway.
gateway() { docker inspect -f '{{range .NetworkSettings.Networks}}{{.Gateway}}{{end}}' "$name"; }
host_env() {
	local addr
	addr=$(mac_addr)
	[ -n "$addr" ] || { echo "Tailscale is not connected" >&2; exit 1; }
	echo "BOXHERD_ADDRS=$addr,$(gateway)"
}

case "${1:-}" in
up)
	context=$(mktemp -d)
	trap 'rm -rf "$context"' EXIT
	arch=$(docker info --format '{{.Architecture}}')
	case "$arch" in aarch64 | arm64) arch=arm64 ;; x86_64 | amd64) arch=amd64 ;; *) echo "unknown architecture $arch" >&2; exit 1 ;; esac
	(cd "$root" && CGO_ENABLED=0 GOOS=linux GOARCH=$arch go build -o "$context/boxherd" ./cmd/boxherd)
	cp "$root/scripts/docker-client/Dockerfile" "$root/test/e2e/systemctl" "$context/"
	docker build -q -t "$name" "$context" >/dev/null
	docker rm -f "$name" >/dev/null 2>&1 || true
	addr=$(mac_addr)
	[ -n "$addr" ] || { echo "Tailscale is not connected" >&2; exit 1; }
	docker run -d --init --name "$name" --hostname docker-box -p "$addr:$port:$port" \
		-e BOXHERD_SSH_PORT="$port" "$name" >/dev/null
	echo "Client is running. Next: $0 ui  (or: $(host_env) boxherd invite)"
	;;
ui)
	env "$(host_env)" "$root/bin/boxherd" ui
	;;
invite)
	env "$(host_env)" "$root/bin/boxherd" invite
	;;
join)
	[ $# -eq 2 ] || { echo "usage: $0 join <invite>" >&2; exit 2; }
	docker exec -u dev -w /home/dev -e HOME=/home/dev "$name" boxherd join "$2" --alias docker --yes
	# There is no systemd, so the background service is started by hand.
	docker exec -d -u dev -w /home/dev -e HOME=/home/dev "$name" boxherd service
	;;
down)
	docker rm -f "$name"
	;;
*)
	sed -n '2,10p' "$0" >&2
	exit 2
	;;
esac
