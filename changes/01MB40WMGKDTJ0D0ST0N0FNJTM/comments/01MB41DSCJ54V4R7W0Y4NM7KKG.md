---
author: rodent-coder
created: 2026-12-30T17:54:33Z
reply_to: ""
kind: finding
severity: non-blocking
head: 7a48a4697b39333358274cfc4b43dfdf8ab6e658
path: server/web/static/app.js
side: new
line: 1566
blob: a007abe95077fea9c71adacd515851443eec579a
---
Automated review for head `7a48a4697b39` (Non-blocking).

Clicking the `…` toggle to close an open menu reopens it. With focus on the first menu item, mousedown focuses the toggle, this `focusout` closes the menu, and then the click handler reads `list.hidden === true` and opens it again. Treat `relatedTarget` inside the whole `[data-comment-menu]` (including the toggle) as staying within the menu, or base open/close on `aria-expanded` / the click target rather than `list.hidden`.
