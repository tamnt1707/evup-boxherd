# Native app Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:executing-plans. Steps use checkbox (`- [ ]`) syntax.

**Goal:** `Boxherd.app` on macOS: a native window holding the existing web UI.

**Architecture:** A nested module `app/` builds one binary. Without arguments it
starts `web.Serve` on a random loopback port and opens a Wails window on the URL
it reports; with arguments it behaves exactly as `boxherd`.

**Tech Stack:** Go 1.27, `github.com/wailsapp/wails/v3 v3.1.0`, cgo (macOS).

**Spec:** `docs/superpowers/specs/2026-12-23-native-app-design.md`

## Global Constraints

- The root `go.mod` gains no dependency; `make check`, `make dist` and the Docker targets do not build `app/`.
- No `wails3` CLI: the bundle is assembled by the Makefile and macOS tools.
- The `Host`, `Origin` and token checks of `internal/web` are unchanged.
- Visible strings go through `internal/i18n` (both `en` and `vi`).
- Tests never touch the real `~/.ssh` or `~/.boxherd`; no `sudo`, no `launchctl`.
- Commits: author from the repo's git config, Conventional Commits, no `Co-Authored-By`.

## Review Focus

- Started by Finder with a legacy `-psn_…` argument: opens the window, not a CLI error.
- The server cannot start: the app says so and exits non-zero, no blank window or hang.
- Window closed: the process ends and the server with it.
- Copying the invite command inside the webview works, or the text stays selectable.
- Started from the Dock with a short `PATH`: `tailscale` is still found (`core.TailscaleCLI`).

---

### Task 1: The app module

**Files:**
- Create: `app/go.mod` (module `boxherd/app`, `replace boxherd => ../`), `app/go.sum`, `app/main.go`, `app/main_test.go`

**Interfaces:**
- Consumes: `cli.Run(ctx, args, cli.System()) int`, `web.Serve(ctx, web.Options{NoOpen: true, OnReady})`
- Produces: `func wantsWindow(args []string) bool` (args without the program name)

- [ ] Write `TestWantsWindow`: `nil` → true; `["-psn_0_12345"]` → true; `["agent"]`, `["service"]`, `["job-run","j","1"]`, `["ui"]`, `["--help"]` → false. Run `cd app && go test ./...`; expect FAIL.
- [ ] Implement `main`: CLI path identical to `cmd/boxherd/main.go`. Window path: one window titled "Boxherd", about 1100×760, `ApplicationShouldTerminateAfterLastWindowClosed: true`; cancel the server's context on quit and wait for `Serve` to return; if `Serve` fails before `OnReady`, print the error, show it in a dialog and exit 1. Include the standard macOS menus so copy, paste and quit shortcuts work.
- [ ] Run `cd app && go test ./... && go vet ./...`; expect PASS. Commit `feat: add a native app window`.

### Task 2: Bundle, install, document

**Files:**
- Create: `app/Info.plist`, `app/icon.svg`, `app/icon.icns`
- Modify: `Makefile`, `README.md`, `.gitignore` (only if needed)

**Interfaces:**
- Consumes: Task 1's module.
- Produces: `make app` → `bin/Boxherd.app`; `make app-install` → `~/Applications/Boxherd.app`; `make app-check` → tests and vet in `app/`.

- [ ] `make app` depends on `ui`, builds with `CGO_ENABLED=1` and the root `LDFLAGS`, writes `Contents/{MacOS/Boxherd,Info.plist,Resources/icon.icns}` with `CFBundleIdentifier` `cloud.evup.boxherd` and the root `VERSION`, then ad-hoc signs (`codesign --sign - --force`).
- [ ] Icon from `ui/public/favicon.svg`, rendered at the iconset sizes and packed with `iconutil`; commit the `.icns`.
- [ ] README: a short "Mac app" section (build, install, uses the real `~/.boxherd`, do not move the app after pairing this Mac as a client).
- [ ] Run `make app && make app-check && make check`; expect all to pass, and `bin/Boxherd.app/Contents/MacOS/Boxherd version` prints `boxherd 0.1.0`. Commit `build: package the Mac app`.
