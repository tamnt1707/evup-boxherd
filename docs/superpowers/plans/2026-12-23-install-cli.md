# Install the command: from Settings, and without the app

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:executing-plans. Steps use checkbox (`- [ ]`) syntax.

Requested by the owner on 2026-12-23: a Settings button that puts `boxherd`
on the global PATH, and a way to install the command line without the app, for
when the repository is public.

## Design

**Settings button (host and client).** A group "Command line" with the state and
one button.
- Install makes `/usr/local/bin/boxherd` a symlink to the running binary, so app
  updates update the command. It tries without rights first, then asks for
  administrator rights with the system dialog (`elevate`), passing paths as
  arguments or safely quoted: no path may be read as shell syntax.
- States: not installed; installed (points to this binary); another `boxherd` is
  there (show where it points, offer Replace only for a symlink, never overwrite
  a regular file); unavailable because the app runs from a disk image or a
  translocated path (say to move it to Applications).
- Remove deletes it only when it is our symlink.
- When another `boxherd` earlier in the usual PATH (`~/.local/bin`) would win,
  say so.
- Without a dialog (Linux without pkexec), show the command to run with Copy.

**Installer script** `scripts/get.sh` (POSIX sh), for
`curl -fsSL https://raw.githubusercontent.com/tamnt1707/evup-boxherd/main/scripts/get.sh | sh`:
detects darwin/linux and arm64/amd64, downloads the binary and `SHA256SUMS` of
the latest GitHub release (`BOXHERD_VERSION` picks one), refuses on a checksum
mismatch, installs atomically to `BOXHERD_BIN_DIR`, else `/usr/local/bin` when
writable, else `~/.local/bin`; never calls sudo; prints the PATH hint. The whole
body is in a function called on the last line, so a cut-off download runs
nothing. `BOXHERD_REPO` and `BOXHERD_BASE_URL` override the source.

The script works only after the repository is public and a release exists.
README says so. Do not create a tag or release.

## Global Constraints

- Strings in `en` and `vi`; the Settings group uses the existing group/row helpers.
- No new API that takes a path or command from the request.
- Tests use temporary directories for the link location; never write the real
  `/usr/local/bin` or `~/.local/bin`, never show a real password dialog.
- Commits: repo git author, Conventional Commits, no `Co-Authored-By`.

## Review Focus

- A path with spaces or quotes (`~/My Apps/Boxherd.app`).
- The person cancels the password dialog: state unchanged, clear message.
- `/usr/local/bin` does not exist (fresh Apple silicon Mac).
- No release yet, or a private repository: the script says so, not an HTML error.
- A tampered or truncated download is never installed.

---

- [ ] Task 1: the Settings button, tests first. `make check && make app`. Commit.
- [ ] Task 2: `scripts/get.sh` with a test against a local HTTP server or `file://` base URL (good install, bad checksum, missing release), and README (English and Vietnamese quick start). `make check`. Commit.
