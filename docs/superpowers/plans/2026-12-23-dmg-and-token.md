# .dmg installer and token button Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:executing-plans. Steps use checkbox (`- [ ]`) syntax.

**Goal:** Install the Mac app by drag and drop, and start `claude setup-token` from Settings.

**Spec:** `docs/superpowers/specs/2026-12-23-dmg-and-token-design.md`

**Starts after:** `2026-12-23-ui-redesign.md` is finished (same UI files).

## Global Constraints

- The opened command is fixed to `claude setup-token`; nothing from the request reaches it.
- Boxherd never runs `setup-token` itself or reads its output.
- Visible strings in both `ui.json` files. Same session-token, `Host` and `Origin` checks as other API routes.
- No new dependency. Tests replace the terminal opener and never run `setup-token`.
- Commits: repo git author, Conventional Commits, no `Co-Authored-By`.

## Review Focus

- `claude` path with spaces or quotes: still one quoted argument to the shell.
- `claude` not found, or no terminal (Linux): the command is shown with a copy button.
- Button pressed twice: two Terminal windows are harmless; the token field is untouched.
- macOS refuses to let the app control Terminal: falls back to the shown command.
- `make dmg` run twice overwrites the old image and leaves no mounted volume.

---

### Task 1: Get-a-token button

**Files:** `internal/web/{system,api}.go`, `internal/web/*_test.go`, `ui/src/views/settings.ts`, both `ui.json`

**Interfaces:** `POST /api/token/terminal` → `{"opened": bool, "command": "claude setup-token"}`; new `system` field `openTerminal func(claude string) error`. `claude` is located with `client.FindClaude()`. macOS: open a mode-0700 `.command` file in the state directory with `open`, removed after a minute (no Automation permission needed). Other systems: `opened: false`.

- [ ] Tests first: opened; opener fails → `opened:false` with the command; no `claude` → `opened:false`; unauthorized → 401; quoting of a path with `'` and spaces.
- [ ] Implement, add the button above the token field. `make check`. Commit.

### Task 2: `make dmg`

**Files:** `Makefile`, `README.md`

- [ ] `make dmg` depends on `app`, stages `Boxherd.app` and an `/Applications` symlink in a temp dir, writes `dist/Boxherd-$(VERSION)-<arch>.dmg` with `hdiutil create -format UDZO -ov`. README: install steps and the Open Anyway step.
- [ ] Verify: `hdiutil attach -nobrowse`, copy the app to a temp dir, run `Boxherd version`, detach. Commit.
