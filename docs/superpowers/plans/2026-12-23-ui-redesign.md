# UI redesign Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:executing-plans. Steps use checkbox (`- [ ]`) syntax.

**Goal:** Make `ui/` look like the approved mockup: sidebar, list, detail, with EvUp colors and Geist.

**Architecture:** Same vanilla TypeScript views and `morph` rendering. A new shell replaces the top bar; `machines` and `jobs` become master-detail pages that compose the existing `machine` and `job` views.

**Spec:** `docs/superpowers/specs/2026-12-23-ui-redesign-design.md`; look: `docs/superpowers/specs/2026-12-23-ui-redesign-mockup.html` (open it; its CSS values are the reference).

## Global Constraints

- Every existing feature, API call, route and `i18n` key behaviour stays. No Go API change.
- Every visible string in `internal/i18n/locales/{en,vi}/ui.json`.
- Colors only in `ui/src/styles/tokens.css`; values from `evup-boilerplate/src/styles/theme.css` (neutral ramp, `--signal`, success/warning/info/destructive, light and dark). No shadows. WCAG AA in both themes; status is never color alone.
- Font: `@fontsource-variable/geist` replaces `@fontsource/be-vietnam-pro`, bundled (CSP is `default-src 'self'`, so no inline styles or data URLs).
- No framework, no new runtime dependency besides the font.
- Commits: repo git author, Conventional Commits, no `Co-Authored-By`.

## Review Focus

- A form being typed in (rename, reply, project add, token) keeps its value and focus when the list polls and re-renders.
- A deep link to `#/machines/<alias>` or `#/jobs/<name>` that does not exist shows the existing error beside the list, not a blank page.
- No machines, or no jobs: the existing empty text and the add action are visible.
- 320px wide: no horizontal scroll; list and detail are separate screens with a way back.
- Long Vietnamese strings and long aliases or paths wrap or truncate without breaking the columns.

---

### Task 1: Tokens, font, logo, shell

**Files:** `ui/src/styles/{tokens,app}.css`, `ui/src/pages/index.astro`, `ui/src/main.ts`, `ui/package.json`, `ui/public/favicon.svg`, `app/icon.svg`, `app/icon.icns`, `ui/test/theme.test.ts`

- [ ] Update the theme test first where token names change; keep its light/dark/system equality guarantee. Run `pnpm test`, expect FAIL.
- [ ] New tokens, Geist, the E-bar mark as favicon and app icon (`rsvg-convert` + `iconutil`), and the sidebar shell (collapses to a top bar at 760px). `pnpm test`, expect PASS. Commit.

### Task 2: Machines and Jobs as list and detail

**Files:** `ui/src/views/{machines,machine,jobs,job}.ts`, `ui/src/main.ts`, `ui/src/lib/{machine,router,view,widgets}.ts` as needed, `ui/src/styles/app.css`, both `ui.json`, `ui/test/machine.test.ts`

- [ ] `#/machines` shows the list and the first machine; `#/machines/<alias>` selects it. Same for jobs. Write tests first for the new pure logic (default selection, the one-line summary "3 online · 1 needs attention", the row's figure per status).
- [ ] Implement as in the mockup: status icon plus label for assistive technology, keep-awake as a three-button group in the detail only, six stat tiles removed. Run `pnpm run lint && pnpm run check && pnpm test`, expect PASS. Commit.

### Task 3: Remaining screens

**Files:** `ui/src/views/{settings,welcome,connect,addMachine}.ts`, `ui/src/styles/app.css`, `README.md` if it names the old UI

- [ ] Single column in the same cards and controls. Run `make check && make e2e && make app`, expect PASS. Commit.
