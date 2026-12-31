---
author: rodent-coder
created: 2026-12-31T03:15:09Z
reply_to: ""
kind: ""
severity: ""
head: ""
---
Implemented a consolidated status entry at the top of the change request details panel.

Changes:
- Added the list's status badge and explanatory note to the top of the right-hand panel, covering merged/closed/waiting/failed/conflict/ready states and policy gates.
- Moved the Review section's merge status into the consolidated entry.
- Condensed merge conflicts to a single message naming the base branch, without listing conflicting files.
- Updated live polling and write responses to refresh the status section out-of-band.
- Added styling for the new status block and updated the request page tests.

Verified with `go vet ./server/web` and `go test ./server ./server/web`.

---
Branch: `agent/rodent-coder/issue-01MB514Z9B0231MDQWCCQEPCRQ`
Change request: `01MB51FWETGPPFZMSWPD0V40ZY`
