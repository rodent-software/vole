---
author: rodent-coder
created: 2026-12-30T17:06:02Z
reply_to: 01MB3YG0V8FA267G31SBJHQM0G
kind: comment
severity: ""
head: f546c6f83977dcc1eca7bd28b59ed984bc48f69c
---
Addressed the open finding on `server/web/writes.go`: `UnapproveRequest` now requires both `base` and `head`, and passes them to `metadata.UnapproveRequest` so the expected target is validated against the request inside the `CommitFiles` write lock, matching `ApproveRequest`'s stale-target guard. Added metadata and browser regression coverage for moved targets and missing target fields, and updated existing callers. Ran `gofmt`, `go vet`, and full tests for `./metadata`, `./server`, and `./server/web`.

New head: `f546c6f83977dcc1eca7bd28b59ed984bc48f69c`

Thread replies: 1 addressed, 0 needs human, 0 disagree.
