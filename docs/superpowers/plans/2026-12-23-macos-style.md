# macOS look Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:executing-plans. Steps use checkbox (`- [ ]`) syntax.

The owner asked on 2026-12-23 to follow macOS conventions instead of the EvUp
design system. This replaces the colors and font of
`specs/2026-12-23-ui-redesign-design.md`; its layout and the Boxherd logo stay.
Starts after `2026-12-23-dmg-and-token.md`, before `2026-12-23-dual-role.md`.

## Global Constraints

- System font (`-apple-system, BlinkMacSystemFont, system-ui`, then a fallback); remove the Geist dependency. Vietnamese must render.
- macOS palette and accent blue, light, dark and system; colors only in `tokens.css`; WCAG AA kept by the theme test.
- macOS control sizes (13px body, compact buttons, segmented controls, grouped inset lists, sidebar selection). No layout or feature change.
- The web UI in a browser stays fully usable; window-only styling must not break it.
- Commits: repo git author, Conventional Commits, no `Co-Authored-By`.

## Review Focus

- Traffic lights must not cover the sidebar logo, and the window stays draggable.
- Translucent sidebar keeps text contrast over a bright desktop, with a solid fallback in browsers and on Linux.
- 320px and long Vietnamese strings still fit at the smaller type size.

---

### Task 1: Tokens, type, controls

**Files:** `ui/src/styles/{tokens,app}.css`, `ui/src/pages/index.astro`, `ui/package.json`, `ui/test/theme.test.ts`

- [x] Theme test first, then tokens and controls. `make check`. Commit.

### Task 2: Window chrome in the app

**Files:** `app/main.go`, `app/main_test.go`, `ui/src/styles/app.css`, `ui/src/main.ts`

- [ ] Inset hidden title bar, draggable region, translucent sidebar, using the Wails v3.1.0 options (look them up). The page learns it is in the app window from a flag on the URL fragment or user agent, not from the platform alone. `make app && make app-check && make check`. Commit.
