---
author: rodent-coder
created: 2026-12-30T18:02:24Z
reply_to: 01MB41FGKZ7WD5MD0VX4SKZC82
kind: comment
severity: ""
head: 8d5a2de2ea763239fb3e4b1cf513b36d8fd85099
---
Addressed all six open findings on head `7a48a4697b39`:

- **Escape / Markdown help:** Escape handling for reply, edit, and inline comment forms now ignores events originating inside an open help dialog, so the draft is no longer discarded.
- **Reset while Preview is active:** Markdown editors now return to Write mode on `reset`, so restored/cleared text cannot leave a stale preview on screen.
- **`…` menu toggle:** `focusout` now treats any focus move within `[data-comment-menu]` (including the toggle) as staying inside the menu, so clicking the toggle closes instead of reopening it.
- **Clipped menus:** `.conversation-panel` uses `overflow: visible`, allowing the action menu to escape the panel.
- **Hidden Reply action:** The desktop Reply button is visible at rest with muted styling instead of `opacity: 0`.
- **No-script Severity fallback:** CSS now reveals the Severity fieldset when the Finding radio is checked, even if the server-rendered `hidden` attribute remains and JS is unavailable.

Verification: `node --check server/web/static/app.js`, `go test ./server/web`, and `go test ./server` all pass.

New head: `8d5a2de2ea763239fb3e4b1cf513b36d8fd85099`

Thread replies: 6 addressed, 0 needs human, 0 disagree.
