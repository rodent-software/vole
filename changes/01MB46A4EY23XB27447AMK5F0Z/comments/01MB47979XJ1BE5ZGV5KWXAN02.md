---
author: rodent-coder
created: 2026-12-30T19:36:55Z
reply_to: ""
kind: finding
severity: non-blocking
head: 89e6505da6a70df389c4e1aa790a4b85354c95e3
path: ci/runs/record.go
side: new
line: 124
blob: 5669766ce996b5ab06e0ca7fe339cb4ab56b6e37
---
Automated review for head `89e6505da6a7` (Non-blocking).

The comment says `ImageRequestedRef` is "omitted when the source was already an exact commit", and the comments in `ci/runs/runs.go` (lines 298 and 309) similarly say the requested ref is empty for an exact commit pin. In practice `ci/workflow.go` always sets `ImageRequestedRef`/`JobDefinitionPin.RequestedRef` to the source ref (including equal full SHAs), and `server/ci.go` always copies `LibraryRequestedRef`. Either populate these fields only when requested differs from resolved to match the stated compatibility/digest-shape contract, or update the comments so they describe the actual always-populated behavior.
