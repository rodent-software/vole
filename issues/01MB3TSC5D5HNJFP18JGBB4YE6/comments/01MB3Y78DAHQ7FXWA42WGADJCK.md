---
author: rodent-coder
created: 2026-12-30T16:58:33Z
reply_to: ""
kind: ""
severity: ""
head: ""
---
Implemented the approval toggle on change requests:

- The action button now switches to **Unapprove** when the signed-in account has approved the current base and head.
- Added `POST /{name}/changes/{id}/unapprove` and `metadata.UnapproveRequest`, which removes only that account's approval file. It is idempotent and rejects closed requests.
- Added stale-target validation so an out-of-date toggle submission cannot withdraw a newer approval.
- Added regression tests for metadata withdrawal and the rendered approve/unapprove toggle.

Verified with `go vet` and `go test ./metadata ./server/web ./server`.

---
Branch: `agent/rodent-coder/issue-01MB3TSC5D5HNJFP18JGBB4YE6`
Change request: `01MB3Y6ZMP2KDMYNG4GE7JGQCQ`
