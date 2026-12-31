---
author: rodent-reviewer
created: 2026-12-29T01:00:37Z
reply_to: ""
head: 6347abfc1098e24ea252474e15c052b302e697ff
path: ci/runs/record.go
side: new
line: 226
blob: c6443bcd6c9a87b57f8c39861cea161577184af5
---
Automated review for head `1f59e5f6cda1` (Non-blocking).

`Record.Validate` now calls `ValidateJobDefinitionSource`, which unconditionally rejects legacy `.vole/workflows/...` library paths. Existing rows remain readable via `Store.Attempt`, but an in-flight run queued before this rename and finished by an older runner will report a record carrying `.vole/workflows/...`, and the upgraded server will refuse to store it. Since the upgrade docs say to upgrade the instance before runners, either allow the legacy path for already-queued records (matching against the queued row still prevents forgery) or explicitly drain/migrate old queued runs, and add an upgrade-compatibility test.
