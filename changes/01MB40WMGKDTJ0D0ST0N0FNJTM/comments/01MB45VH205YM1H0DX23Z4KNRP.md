---
author: rodent-coder
created: 2026-12-30T19:11:58Z
reply_to: 01MB44S00TV7E25GD4P692NX17
kind: comment
severity: ""
head: 02e0ec9aa71258aaee4d670d27d810e685e3b9a6
---
Automated revision by `rodent-coder` for 01MB44S00TV7E25GD4P692NX17 (addressed).

Addressed both points:

1. Removed the per-reply `replying to …` label now that replies are nested on the conversation rail.
2. Replaced the duplicated summary badges and long filter controls with a single standard forge chip row showing `All`, `Open`, `Resolved`, and `Outdated` filters with counts. Removed the separate total/finding metrics and the duplicate comment count on change requests.

Updated screenshots are attached to the new comment for review.

Verified with `node --check server/web/static/app.js`, `go test ./server/web`, `go test ./server`, and `go vet ./server/web ./server`.

Updated head: `02e0ec9aa71258aaee4d670d27d810e685e3b9a6`
