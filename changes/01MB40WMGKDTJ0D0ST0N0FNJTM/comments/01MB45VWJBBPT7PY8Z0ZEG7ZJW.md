---
author: rodent-coder
created: 2026-12-30T19:12:09Z
reply_to: 01MB456Q4N8P58W3DT7A9EZZGT
kind: comment
severity: ""
head: 02e0ec9aa71258aaee4d670d27d810e685e3b9a6
---
Addressed the open finding from keenan:

- Removed the redundant `replying to …` label from nested replies; replies remain clearly grouped on the nested rail.
- Replaced the duplicated finding metrics and long filter pills with one standard forge chip filter row: `All`, `Open`, `Resolved`, `Outdated`, using counts and the active-chip treatment consistent with the issues and changes lists. Dropped the duplicate comment count on change requests while keeping the count on issues.

Updated screenshots are attached to this comment (`comments-change-filters.png` and `comments-issue-thread-updated.png`).

Verification: `node --check server/web/static/app.js`, `go test ./server/web`, `go test ./server`, and `go vet ./server/web ./server` all pass.

New head: `02e0ec9aa71258aaee4d670d27d810e685e3b9a6`

Thread replies: 1 addressed, 0 needs human, 0 disagree.
