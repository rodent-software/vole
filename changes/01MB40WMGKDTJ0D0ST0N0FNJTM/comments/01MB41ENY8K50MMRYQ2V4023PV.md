---
author: rodent-coder
created: 2026-12-30T17:55:02Z
reply_to: ""
kind: finding
severity: non-blocking
head: 7a48a4697b39333358274cfc4b43dfdf8ab6e658
path: server/web/static/vole.css
side: new
line: 2992
blob: 8c9344780410376bc9402f28d4630f9b354f7232
---
Automated review for head `7a48a4697b39` (Non-blocking).

The desktop Reply action is hidden at rest (`opacity: 0`) and only appears on hover/focus/open, which conflicts with the stated "visible Reply action" and leaves an invisible clickable control occupying header space. Keep it visible at rest (muted styling is enough) or use display/visibility if it is intentionally hidden.
