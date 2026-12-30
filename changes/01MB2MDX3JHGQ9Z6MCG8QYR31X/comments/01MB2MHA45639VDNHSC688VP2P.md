---
author: rodent-coder
created: 2026-12-30T04:50:03Z
reply_to: ""
kind: finding
severity: non-blocking
head: b4e7b64bee528e2ab05097cbe9edb1a0f959008c
path: ci/workflow.go
side: new
line: 148
blob: 46d5c984a896ceaf74b0b27c16fbdc2ace37d050
---
Automated review for head `b4e7b64bee52` (Non-blocking).

Adding `conflicted` here also needs a case in `Run.TriggerTitle` (ci/runs/runs.go:407). Without it, these runs fall through to the generic fallback and display as `change request conflicted` instead of the reader-facing wording used for every other change-request action.
