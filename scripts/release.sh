#!/bin/sh
# Builds a release on this Mac and publishes it on GitHub:
#
#   make release VERSION=1.2.3            checks, tags, builds, publishes
#   DRY_RUN=1 make release VERSION=1.2.3  builds from HEAD, publishes nothing
#
# A real release needs a clean main that is already pushed, and gh signed in.
# It builds from a fresh checkout of the tag, so nothing uncommitted gets in.
set -eu

fail() {
	echo "release.sh: $*" >&2
	exit 1
}

version=${1:-}
version=${version#v}
echo "$version" | grep -Eq '^[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.]+)?$' ||
	fail "give the version to release: make release VERSION=1.2.3"
tag=v$version
dry=${DRY_RUN:-}
cd "$(dirname "$0")/.."

[ "$(uname -s)" = Darwin ] || fail "the disk images can only be built on macOS"
if [ -z "$dry" ]; then
	command -v gh >/dev/null 2>&1 || fail "gh is needed"
	[ "$(git rev-parse --abbrev-ref HEAD)" = main ] || fail "release from main"
	[ -z "$(git status --porcelain)" ] || fail "commit or stash your changes first"
	git fetch --quiet --tags origin main
	[ "$(git rev-parse HEAD)" = "$(git rev-parse origin/main)" ] || fail "push main first"
	if git rev-parse -q --verify "refs/tags/$tag" >/dev/null; then
		[ "$(git rev-parse "$tag^{commit}")" = "$(git rev-parse HEAD)" ] ||
			fail "$tag already points at another commit"
	fi
	if gh release view "$tag" >/dev/null 2>&1; then
		fail "$tag is already released"
	fi
	make check
fi

work=$(mktemp -d)
cleanup() {
	git worktree remove --force "$work/src" >/dev/null 2>&1 || true
	rm -rf "$work"
}
trap cleanup EXIT
trap 'exit 1' HUP INT TERM

ref=HEAD
if [ -z "$dry" ]; then
	git rev-parse -q --verify "refs/tags/$tag" >/dev/null || git tag -a "$tag" -m "Boxherd $version"
	ref=$tag
fi
git worktree add --quiet --detach "$work/src" "$ref"

make -C "$work/src" dist VERSION="$version"
make -C "$work/src" dmg VERSION="$version" APP_ARCH=arm64
make -C "$work/src" dmg VERSION="$version" APP_ARCH=amd64
make -C "$work/src" checksums VERSION="$version"
(cd "$work/src/dist" && shasum -a 256 -c SHA256SUMS)

if [ -n "$dry" ]; then
	echo "Dry run: built Boxherd $version from HEAD; nothing was tagged or published."
	exit 0
fi

git push origin "$tag"
pre=
case $version in *-*) pre=--prerelease ;; esac
# shellcheck disable=SC2086 # pre is empty or one word
gh release create "$tag" "$work"/src/dist/boxherd-* "$work"/src/dist/*.dmg "$work"/src/dist/SHA256SUMS \
	--verify-tag --title "$tag" --generate-notes $pre
