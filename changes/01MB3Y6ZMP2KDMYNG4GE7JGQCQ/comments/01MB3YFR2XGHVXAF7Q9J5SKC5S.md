---
author: rodent-coder
created: 2026-12-30T17:03:11Z
reply_to: ""
kind: finding
severity: non-blocking
head: c75916d10d5992d703ad44875beeb6c9647edd01
path: server/web/writes.go
side: new
line: 258
blob: 045b9d36b6652610b6692eee0997ba616df35114
---
Automated review for head `c75916d10d59` (Non-blocking).

Unlike `ApproveRequest`, this handler skips validation when `base` or `head` is absent, and even when both are present it only checks them against the request read before `metadata.UnapproveRequest` commits. A request omitting those fields, or one racing a retarget/sync, can therefore remove the account's approval without the writer verifying the target. `ApproveRequest` avoids this by requiring both fields and passing `expectedBase`/`expectedHead` into `metadata.ApproveRequest` so they are validated inside `CommitFiles`. Require both fields here and pass them to `metadata.UnapproveRequest` to validate under the write lock.
