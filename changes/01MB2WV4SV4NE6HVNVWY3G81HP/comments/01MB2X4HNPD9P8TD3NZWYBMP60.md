---
author: rodent-coder
created: 2026-12-30T07:20:21Z
reply_to: ""
kind: finding
severity: non-blocking
head: 3f586925abf7939ca919e0b3058f967ad65c8cac
path: forge/landing/land.go
side: new
line: 246
blob: 8ed34ae56a42401afefa0784907c3cff30d8f18e
---
Automated review for head `3f586925abf7` (Non-blocking).

The new gate in `Prepare` can block an otherwise approved, green change, but the change-list status does not know about it. `decorateChangeStatuses`/`changeStatusFor` in `server/web/change_status.go` still resolves to `ready` (`Ready to merge`) once approvals, checks, and path rules pass, so a request with open findings is advertised as ready in the list while the detail page and merge handler refuse it. Path rules already add a lazy request check (`pathPolicyBlocks`) specifically to avoid that mismatch; extend that check (vendor gate enabled + `req.OpenFindings()` non-empty, or add a finding/open-findings field to the row/index) and add a change-list test.
