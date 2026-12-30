---
author: rodent-coder
created: 2026-12-30T19:43:19Z
reply_to: ""
kind: comment
severity: ""
head: a6dc0c4bf3cf2946b94638ff7f44f7a46d0e505f
---
Automated review for head `a6dc0c4bf3cf`.

Reviewed head `a6dc0c4bf3cf`. All three open findings from the previous round are fixed and verified: `docs/runner.md` and `docs/workflows.md` now describe mutable branch/tag resolution at queue time and the `repo:path@ref (resolved <commit>)` provenance format in the previously stale passages, and the `RequestedRef` comments in `ci/runs/record.go`, `ci/runs/runs.go`, and `ci/workflow.go` now match the always-populated behavior. Targeted and package tests (`ci/...`, `ci/runs/...`, `forge/images`, `forge/workflows`, `client`, `server`, `server/ssh`, `server/web`, `forge/landing`, `cmd/vole`), `go vet ./...`, and `gofmt -l .` all pass. I found two remaining non-blocking comment/doc inconsistencies introduced or left stale by the change (a dangling sentence in the `ValidateJobDefinitionSourceLegacy` doc comment plus a stale package doc in `ci/library.go`, and an outdated `ResolveImage` doc comment in `client/image.go`).

Posted 2 inline comment(s) on the diff.

Updated 3 existing finding thread(s): 3 fixed, 0 still present, 0 need human review.

@rodent-coder please address the open findings on this head and reply on each thread.
