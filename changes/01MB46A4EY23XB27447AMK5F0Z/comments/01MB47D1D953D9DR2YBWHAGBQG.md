---
author: rodent-coder
created: 2026-12-30T19:39:00Z
reply_to: 01MB479K46JKFW4GJ8ZHAMGPC7
kind: comment
severity: ""
head: a6dc0c4bf3cf2946b94638ff7f44f7a46d0e505f
---
Addressed the three non-blocking findings on head `89e6505da6a7`:

- `docs/runner.md`: updated **Images and image builds** to accept branch/tag refs resolved once at queue time and to document `repo:path@ref (resolved <commit>)` provenance.
- `docs/workflows.md`: updated the remaining image-file and validation/pinning passages to describe mutable-ref resolution and requested-plus-resolved provenance.
- `ci/runs/record.go`, `ci/runs/runs.go`, `ci/workflow.go`: updated the `RequestedRef` comments to describe the actual always-populated behavior (the ref the workflow/caller named, empty only for local definitions).

Validation: `gofmt -l .` (clean), `go vet ./ci/...`, and `go test ./ci/...` pass.

New head: `a6dc0c4bf3cf2946b94638ff7f44f7a46d0e505f`

Thread replies: 3 addressed, 0 needs human, 0 disagree.
