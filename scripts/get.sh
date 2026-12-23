#!/bin/sh
# Installs the boxherd command from the latest GitHub release:
#
#   curl -fsSL https://raw.githubusercontent.com/tamnt1707/evup-boxherd/main/scripts/get.sh | sh
#
# BOXHERD_VERSION picks a release, BOXHERD_BIN_DIR the directory (otherwise
# /usr/local/bin when writable, else ~/.local/bin). BOXHERD_REPO and
# BOXHERD_BASE_URL change where it downloads from. It never uses sudo.
#
# Everything is in functions called on the last line, so a download that is
# cut off runs nothing.
set -eu

fail() {
	echo "get.sh: $*" >&2
	exit 1
}

# fetch <url> <file>
fetch() {
	curl -fsSL -o "$2" "$1" || fail "could not download $1
There may be no release yet, or the repository is private."
}

sha256() {
	if command -v sha256sum >/dev/null 2>&1; then
		sha256sum "$1"
	elif command -v shasum >/dev/null 2>&1; then
		shasum -a 256 "$1"
	else
		fail "sha256sum or shasum is needed to check the download"
	fi
}

main() {
	command -v curl >/dev/null 2>&1 || fail "curl is needed"
	case $(uname -s) in
	Darwin) os=darwin ;;
	Linux) os=linux ;;
	*) fail "there is no release for $(uname -s)" ;;
	esac
	case $(uname -m) in
	arm64 | aarch64) arch=arm64 ;;
	x86_64 | amd64) arch=amd64 ;;
	*) fail "there is no release for $(uname -m)" ;;
	esac
	name=boxherd-$os-$arch

	base=${BOXHERD_BASE_URL:-https://github.com/${BOXHERD_REPO:-tamnt1707/evup-boxherd}/releases}
	version=${BOXHERD_VERSION:-}
	if [ -n "$version" ]; then
		url=$base/download/v${version#v}
	else
		url=$base/latest/download
	fi

	dir=${BOXHERD_BIN_DIR:-}
	if [ -z "$dir" ]; then
		system=${BOXHERD_SYSTEM_DIR:-/usr/local/bin} # changed by tests only
		if [ -d "$system" ] && [ -w "$system" ]; then
			dir=$system
		else
			dir=$HOME/.local/bin
		fi
	fi
	target=$dir/boxherd
	[ ! -d "$target" ] || fail "$target is a directory"

	work=$(mktemp -d)
	new=
	trap 'rm -rf "$work" ${new:+"$new"}' EXIT
	trap 'exit 1' HUP INT TERM

	fetch "$url/SHA256SUMS" "$work/SHA256SUMS"
	want=$(awk -v name="$name" '$2 == name { print $1 }' "$work/SHA256SUMS")
	[ -n "$want" ] || fail "$url/SHA256SUMS does not list $name"
	fetch "$url/$name" "$work/$name"
	got=$(sha256 "$work/$name")
	[ "${got%% *}" = "$want" ] || fail "checksum mismatch for $name: nothing was installed"

	mkdir -p "$dir"
	# Copy next to the target and rename, so it is never half written.
	new=$(mktemp "$dir/.boxherd.XXXXXX")
	cp "$work/$name" "$new"
	chmod 755 "$new"
	if [ -L "$target" ]; then
		echo "Replacing the link to $(readlink "$target")"
	fi
	mv -f "$new" "$target"
	new=
	echo "Installed $target"

	case ":$PATH:" in
	*":$dir:"*) ;;
	*) echo "Add it to your PATH:  export PATH=\"$dir:\$PATH\"" ;;
	esac
}

main "$@"
