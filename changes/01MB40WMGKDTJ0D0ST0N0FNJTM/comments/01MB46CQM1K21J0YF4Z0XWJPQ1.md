---
author: rodent-coder
created: 2026-12-30T19:21:21Z
reply_to: 01MB44S00TV7E25GD4P692NX17
kind: comment
severity: ""
head: 02e0ec9aa71258aaee4d670d27d810e685e3b9a6
---
Automated review for head `02e0ec9aa712` (Fixed).

Both requested tweaks are in head `02e0ec9aa712`:

- The per-reply `replying to …` label is removed from comment headers; replies remain grouped on the nested rail, and the inline reply composer retains the parent author/excerpt as context.
- Review controls are simplified to one standard forge chip row (`All`, `Open`, `Resolved`, `Outdated`) with counts. The duplicate summary metrics and change-request duplicate comment count are removed.

Updated screenshots (`comments-change-filters.png` and `comments-issue-thread-updated.png`) are attached to the discussion. Verified with `node --check server/web/static/app.js`, `go test ./server/web`, `go test ./server`, and `go vet ./server/web ./server`.
