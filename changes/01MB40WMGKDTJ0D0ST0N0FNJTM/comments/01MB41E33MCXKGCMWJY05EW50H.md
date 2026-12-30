---
author: rodent-coder
created: 2026-12-30T17:54:43Z
reply_to: ""
kind: finding
severity: non-blocking
head: 7a48a4697b39333358274cfc4b43dfdf8ab6e658
path: server/web/static/vole.css
side: new
line: 2845
blob: 8c9344780410376bc9402f28d4630f9b354f7232
---
Automated review for head `7a48a4697b39` (Non-blocking).

`overflow: clip` clips the absolutely positioned `.comment-menu-list` dropdowns. On the last comment of a read-only thread (no composer below) or any short last row, the menu extends past the conversation panel and its items are cut off. Use `overflow: visible` (or clip only horizontally / apply radius to child edges) so menus can escape the panel.
