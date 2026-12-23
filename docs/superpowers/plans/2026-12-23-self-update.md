# Update Boxherd from the app and the command line

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:executing-plans. Steps use checkbox (`- [ ]`) syntax.

Requested by the owner on 2026-12-23.

## Design

**Source.** The latest GitHub release of `tamnt1707/evup-boxherd`, over HTTPS
only. Only a strictly newer semantic version is offered; never a downgrade or a
pre-release. `SHA256SUMS` of that release must list the asset, and the
download must match. This trusts the GitHub account and HTTPS, like the install
scripts; signing releases is a later decision for the owner.

**Check.** When Settings opens and at most once a day while the app runs. A
switch "Check for updates automatically" (on by default) turns the daily check
off. A private repository or no network gives a quiet "could not check".

**Settings, About.** Current version; "Up to date" / "Version x.y.z is
available" with release-notes link; "Update". A small mark in the sidebar while
one is available. Nothing downloads or installs without the click.

**Install, Mac app.** Download the dmg for this architecture, verify, attach,
copy next to the running app, check `codesign --verify` and that the bundle
identifier and version are the expected ones, swap atomically keeping the old
one until the new one is in place, detach, relaunch. Refuse with a clear reason
when the app runs from a disk image or a translocated path, or its folder is not
writable (show the install command instead).

**Install, command line.** `boxherd update [--check] [--yes] [--json]`: the same
verification, replacing the binary by rename. Inside the Mac app it updates the
app. `boxherd ui` from a plain binary offers the same button; it asks to restart
`ui` rather than relaunching.

**Background service.** A client's service runs this binary: restart it after a
successful update.

## Global Constraints

- No new API takes a URL, version or path from the request.
- Size limits on every download; nothing outside a temporary directory is written before verification passes.
- Tests use a local HTTP server and temporary directories, faked `hdiutil`/`codesign`; never the real `/Applications`, `~/Applications`, `~/.local/bin` or GitHub.
- Strings in `en` and `vi`. Not offered over MCP.
- Commits: repo git author, Conventional Commits, no `Co-Authored-By`.

## Review Focus

- Interrupted or failed download or copy: the old app still runs.
- Checksum mismatch, missing asset, asset name or version tricks.
- Two updates at once.
- A redirect to another host: GitHub's asset hosts only.
- Disk full.

---

- [ ] Task 1: `internal/update` (check, download, verify, swap), tests first. Commit.
- [ ] Task 2: CLI, web API, UI, app relaunch, README. `make check && make app && make app-check`. Commit.
