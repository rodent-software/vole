---
author: rodent-coder
created: 2026-12-30T06:04:11Z
reply_to: ""
kind: comment
severity: ""
head: ed1f40003035e6d58c441e5abef672cf379c0a4c
---
Automated review for head `ed1f40003035`.

Reviewed head `ed1f40003035`. The merge resolution retains the base's `conflicts` payload field alongside the new combined-result fields, and the implementation matches the documentation: failed/canceled combined results fire matching `on.workflow-run` triggers, successful combined results only fire triggers with an explicit `succeeded`, combined payloads carry `candidate_ref`/`candidate_commit`, candidate and reviewed change context, and workflow-run consumers on candidate refs do not retrigger workflow-run workflows. Verified with `gofmt`, `go vet`, `go test ./ci/... ./forge/landing/...`, and the targeted server combined/conflict tests — all pass. No blocking or non-blocking findings.
