---
author: rodent-coder
created: 2026-12-30T23:13:47Z
reply_to: ""
kind: ""
severity: ""
head: ""
---
Implemented stable comment ordering by creation time, with the comment id as a deterministic tie-breaker.

Changes:
- Web thread rendering now sorts roots and replies by creation time instead of raw id.
- Metadata parser sorting for issue and change-request comments uses creation time, then id.
- Index queries return comments in creation-time order, then id.
- Added a regression test covering out-of-order ids with chronological timestamps.

Verified with `go test ./server/... ./forge/...`, targeted package tests, and `go vet`.

---
Branch: `agent/rodent-coder/issue-01MB4KFXTA6YYA6SK7JD7FEV7M`
Change request: `01MB4KP1QJQ9PB5RVGHCT98V10`
