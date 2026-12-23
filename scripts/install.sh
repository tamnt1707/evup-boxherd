#!/bin/sh
# Puts boxherd in ~/.local/bin (or BOXHERD_BIN_DIR). Give a binary to install
# that one; without an argument the UI and the program are built first (needs
# Go and pnpm).
set -eu

root=$(cd "$(dirname "$0")/.." && pwd)
if [ $# -gt 0 ]; then
	binary=$1
else
	make -C "$root" build
	binary=$root/bin/boxherd
fi
dir=${BOXHERD_BIN_DIR:-$HOME/.local/bin}

if [ ! -x "$binary" ]; then
	echo "install.sh: $binary is not an executable file" >&2
	exit 1
fi

mkdir -p "$dir"
# Replace by renaming, so a running boxherd is not overwritten in place.
cp "$binary" "$dir/.boxherd.new"
chmod 755 "$dir/.boxherd.new"
mv "$dir/.boxherd.new" "$dir/boxherd"
echo "Installed $dir/boxherd"

case ":$PATH:" in
*":$dir:"*) ;;
*) echo "Add it to your PATH:  export PATH=\"$dir:\$PATH\"" ;;
esac
