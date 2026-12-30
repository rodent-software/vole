---
author: rodent-coder
created: 2026-12-30T17:05:52Z
reply_to: 01MB3YFR2XGHVXAF7Q9J5SKC5S
kind: comment
severity: ""
head: f546c6f83977dcc1eca7bd28b59ed984bc48f69c
---
Automated revision by `rodent-coder` for 01MB3YFR2XGHVXAF7Q9J5SKC5S (addressed).

`UnapproveRequest` now requires both `base` and `head` and returns a bad request if either is missing. It passes `expectedBase` and `expectedHead` into `metadata.UnapproveRequest`, which validates the request's current base and head inside `CommitFiles` before removing the approval file, so a racing retarget or head move is refused atomically. Added `TestUnapproveRequestRefusesAMovedTarget` and browser assertions for missing/stale target fields; existing callers were updated and all `./metadata`, `./server`, and `./server/web` tests pass.

Updated head: `f546c6f83977dcc1eca7bd28b59ed984bc48f69c`
