#!/bin/sh
# Installs the Boxherd Mac app from the latest GitHub release:
#
#   curl -fsSL https://raw.githubusercontent.com/tamnt1707/evup-boxherd/main/scripts/get-app.sh | sh
#
# BOXHERD_VERSION picks a release, BOXHERD_APP_DIR the directory (otherwise
# /Applications when writable, else ~/Applications). BOXHERD_REPO and
# BOXHERD_BASE_URL change where it downloads from. It never uses sudo.
#
# Everything is in functions called on the last line, so a download that is
# cut off runs nothing.
set -eu

fail() {
	echo "get-app.sh: $*" >&2
	exit 1
}

# fetch <url> <file>
fetch() {
	curl -fsSL -o "$2" "$1" || fail "could not download $1
There may be no release yet, or the repository is private."
}

not_running() {
	if pgrep -x Boxherd >/dev/null 2>&1; then
		fail "Boxherd is running. Quit it, then run this again."
	fi
}

# Runs however the script ends. It detaches the image, puts the old app back
# if the new one did not take its place, and removes what was staged.
cleanup() {
	set +e
	if [ -n "$mount" ]; then
		hdiutil detach "$mount" -quiet >/dev/null 2>&1 ||
			hdiutil detach "$mount" -force -quiet >/dev/null 2>&1
	fi
	if [ -n "$stage" ]; then
		if [ -e "$stage/old.app" ] && [ ! -e "$target" ] && ! mv "$stage/old.app" "$target"; then
			echo "get-app.sh: the old app is left in $stage/old.app" >&2
		else
			rm -rf "$stage"
		fi
	fi
	if [ -n "$work" ]; then
		rm -rf "$work"
	fi
}

main() {
	[ "$(uname -s)" = Darwin ] || fail "the app is for macOS only; for the command line use get.sh"
	for tool in curl shasum hdiutil ditto pgrep; do
		command -v "$tool" >/dev/null 2>&1 || fail "$tool is needed"
	done
	case $(uname -m) in
	arm64) arch=arm64 ;;
	x86_64)
		arch=amd64
		# A shell running under Rosetta on Apple silicon says x86_64 too.
		if [ "$(sysctl -n hw.optional.arm64 2>/dev/null || true)" = 1 ]; then
			arch=arm64
		fi
		;;
	*) fail "there is no release for $(uname -m)" ;;
	esac

	base=${BOXHERD_BASE_URL:-https://github.com/${BOXHERD_REPO:-tamnt1707/evup-boxherd}/releases}
	version=${BOXHERD_VERSION:-}
	version=${version#v}
	if [ -n "$version" ]; then
		url=$base/download/v$version
	else
		url=$base/latest/download
	fi

	dir=${BOXHERD_APP_DIR:-}
	if [ -z "$dir" ]; then
		system=${BOXHERD_SYSTEM_APP_DIR:-/Applications} # changed by tests only
		if [ -d "$system" ] && [ -w "$system" ]; then
			dir=$system
		else
			dir=$HOME/Applications
		fi
	fi
	target=$dir/Boxherd.app
	if [ -e "$target" ] && [ ! -d "$target" ]; then
		fail "$target is not an application"
	fi
	not_running

	work=
	mount=
	stage=
	trap cleanup EXIT
	trap 'exit 1' HUP INT TERM
	work=$(mktemp -d)

	fetch "$url/SHA256SUMS" "$work/SHA256SUMS"
	# The name holds the version, which "latest" does not say: take it from the list.
	name=$(awk -v suffix="-$arch.dmg" '
		index($2, "Boxherd-") == 1 && substr($2, length($2) - length(suffix) + 1) == suffix { print $2; exit }
	' "$work/SHA256SUMS")
	if [ -n "$version" ]; then
		name=${name:+Boxherd-$version-$arch.dmg}
	fi
	[ -n "$name" ] || fail "$url/SHA256SUMS does not list an app for $arch"
	want=$(awk -v name="$name" '$2 == name { print $1 }' "$work/SHA256SUMS")
	[ -n "$want" ] || fail "$url/SHA256SUMS does not list $name"

	echo "Downloading $name"
	fetch "$url/$name" "$work/$name"
	got=$(shasum -a 256 "$work/$name")
	[ "${got%% *}" = "$want" ] || fail "checksum mismatch for $name: nothing was installed"

	mkdir "$work/mnt"
	mount=$work/mnt
	hdiutil attach "$work/$name" -nobrowse -readonly -mountpoint "$mount" -quiet </dev/null ||
		fail "could not open $name"
	[ -d "$mount/Boxherd.app" ] || fail "$name holds no Boxherd.app"

	mkdir -p "$dir"
	# Copy next to the target first, so a failed copy leaves the old app as it is.
	stage=$(mktemp -d "$dir/.boxherd-install.XXXXXX")
	ditto "$mount/Boxherd.app" "$stage/new.app" || fail "could not copy the app to $dir"
	not_running
	if [ -e "$target" ]; then
		mv "$target" "$stage/old.app" || fail "could not replace $target; it may belong to another user"
	fi
	mv "$stage/new.app" "$target" || fail "could not put the app at $target"
	echo "Installed $target"
	echo "Open it with:  open \"$target\""
}

main "$@"
