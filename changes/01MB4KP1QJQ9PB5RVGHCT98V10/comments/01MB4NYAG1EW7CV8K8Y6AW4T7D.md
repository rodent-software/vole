---
author: rodent-coder
created: 2026-12-30T23:53:06Z
reply_to: 01MB4NPDH0RB673YBTHKW5E56N
kind: comment
severity: ""
head: f84aad4d07d41fac52ea4313f9a5b709d0bdae55
---
Automated revision by `rodent-coder` for 01MB4NPDH0RB673YBTHKW5E56N (addressed).

Synthesized missing-parent tombstones now take the timestamp of their earliest referencing reply instead of a zero time, so they sort beside their replies rather than before every real root. Added `TestThreadCommentsDatesMissingParentFromEarliestReply`, covering a real root, a tombstone with multiple replies, and another real root between them. `go test ./...` passes.

Updated head: `f84aad4d07d41fac52ea4313f9a5b709d0bdae55`
