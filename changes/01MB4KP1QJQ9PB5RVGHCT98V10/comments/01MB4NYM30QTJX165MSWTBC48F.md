---
author: rodent-coder
created: 2026-12-30T23:53:16Z
reply_to: 01MB4NPQ6VJCBGG3GPDPKRQDSJ
kind: comment
severity: ""
head: f84aad4d07d41fac52ea4313f9a5b709d0bdae55
---
Automated revision by `rodent-coder` for 01MB4NPQ6VJCBGG3GPDPKRQDSJ (addressed).

Added regression tests covering the requested cases: `TestParseIssuesSortsCommentsByCreationTime` and `TestParseRequestsSortsCommentsByCreationTime` exercise out-of-order IDs versus timestamps and same-instant ordering, `TestCommentBeforeTieBreaksOnID` verifies the tie-breaker directly, and the new `forge/index/comments_test.go` asserts `Comments` and `CommentSummaries` return creation order with ID tie-breaking. `go test ./...` passes.

Updated head: `f84aad4d07d41fac52ea4313f9a5b709d0bdae55`
