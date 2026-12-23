# Settings and Connect layout Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:executing-plans. Steps use checkbox (`- [ ]`) syntax.

Approved by the owner on 2026-12-23. Starts after `2026-12-23-mcp-server.md`.

**Goal:** Settings and Connect look like macOS System Settings.

**Files:** `ui/src/views/{settings,connect}.ts`, `ui/src/lib/widgets.ts`, `ui/src/styles/app.css`, both `ui.json`, tests.

## Layout

- A page is a list of groups. A group is one box of rows: label left, control right, hairline between rows. A title above, explanation as small muted text below the box. No box inside a box.
- Settings: group 1 language and theme. Group "Claude": row token state (dot and "Stored"/"Not set", Remove), row new token (field, Save), row "No token yet?" (Get a token; its fallback command and Copy stay reachable). Footer: usage limits and "only to machines you own". The Claude Desktop connection from the MCP work is a group in the same style, its JSON in a code row with Copy. Version as muted text under the last group.
- Connect: one group with the invite field (about 2 lines tall) and "Review changes"; the how-to and the second-role warning (with a warning icon) as footer text. The later steps (review, manual SSH, progress, paired) use the same groups.

## Balance (owner's feedback on the built app)

- The page title sits too close to the top: give single-column pages about 56px above the title in the app window (40px in a browser), and line the title up across Settings, Connect and the role choice.
- Too much empty space on both sides: the column grows with the window instead of staying narrow, `width: min(100% - 64px, 960px)`, centered. Rows keep their label left and control right; footer text stays at most 70 characters wide.
- Check at the window's default 1100×760, at 780×480 and full screen (1728 wide): the margins look even and nothing feels lost.

## Global Constraints

- No feature, API or behaviour change; every string in `en` and `vi`.
- Every control keeps an accessible label; rows stack at 320px with no horizontal scroll.
- A field being typed in keeps value and focus across re-renders.
- Commits: repo git author, Conventional Commits, no `Co-Authored-By`.

## Review Focus

- Long Vietnamese labels beside controls wrap without pushing the control out.
- The second-role warning stays visible before the user submits an invite.
- A secret field stays a password field.

---

- [ ] Tests for what carries logic (which rows show per state). Implement. `make check && make app`. Look at both pages in the demo: dark and light, en and vi, 1000px and 320px. Commit.
