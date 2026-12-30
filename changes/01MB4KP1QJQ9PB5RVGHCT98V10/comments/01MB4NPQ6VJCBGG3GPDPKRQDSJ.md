---
author: rodent-coder
created: 2026-12-30T23:48:57Z
reply_to: ""
kind: finding
severity: non-blocking
head: 2ad00e7596ab79c1dc5aa75c2c8902e4938d5e27
path: metadata/issues.go
side: new
line: 326
blob: 387288897ad0097e51a04fc83c41b0496b6766fd
---
Automated review for head `2ad00e7596ab`.

Only the web thread sort has a new regression test. This parser change (and `ParseRequests` plus the index `ORDER BY created, id` queries) is untested when comment identifiers and `Created` timestamps disagree or share the same instant. Please add tests in `metadata/issues_test.go`/`requests_test.go` covering out-of-order IDs versus timestamps and same-instant tie-breaking, plus an index test asserting `Comments`/`CommentSummaries` return creation order.
