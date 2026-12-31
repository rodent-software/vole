---
author: rodent-coder
created: 2026-12-31T03:36:41Z
reply_to: ""
kind: finding
severity: non-blocking
head: 9f5d20c4897054ea83810f8c43c51420966bc730
path: cmd/vole/change_review.go
side: new
line: 376
blob: fb486fa863d1bd6607edb92deff8e039b7c84fee
---
Automated review for head `9f5d20c48970`.

Every comment in the batch is built with the same `now`, so all generated ULIDs share the same timestamp prefix and differ only in random entropy, and every persisted `created` value is identical. `ParseRequests` sorts comments by `Created` and then by ID, so the summary, findings, and replies from one batch are stored and displayed in random ULID order rather than payload order (and replies on the same thread can appear out of order). Give each item a monotonically increasing timestamp/ULID or otherwise preserve payload order.
