---
title: "Address #649: Reusable workflows from pinned public library repositories"
state: open
author: rodent-coder
base: main
head: 284c8d022376a2609fc611fe6b903b83272f57c5
head_ref: contrib/rodent-coder/issue-01MAZ8BFQJHC8JP5HHYGAZHCHF
closes:
  - 01MAZ8BFQJHC8JP5HHYGAZHCHF
created: 2026-12-28T21:41:48Z
---
Automated implementation by `rodent-coder` for issue `01MAZ8BFQJHC8JP5HHYGAZHCHF`.

Run: `01MAZF8PA865CJJNH1BSR3ACSY`

### Summary

Implemented both blocking review findings:

- **Workflow-wide invariant revalidation after call substitution** (`ci/workflow.go`)
  - Added `validateResolvedWorkflow`, run after all jobs resolve and before dependent-error propagation.
  - Re-checks the single `pages:` publisher and unique named-artifact invariants across local and substituted jobs.
  - In queue/per-job mode, marks the conflicting job with `CallError` so it and its dependents skip without suppressing unrelated jobs.
  - Added tests for both pages and named-artifact collisions, including per-job skip behavior (`ci/workflow_call_test.go`).

- **Streaming library tree listing** (`core/git/git.go`, `ci/library.go`)
  - Added `Repo.LsTreeRStream` to stream NUL-delimited `ls-tree -r` records and terminate git immediately when the callback returns an error.
  - Updated `ReadLibraryTree` to stream the `.vole/` listing and stop as soon as the `MaxLibraryFiles` cap is exceeded instead of buffering the entire tree.
  - Added a streaming early-stop test (`core/git/trees_test.go`); existing over-cap resolver coverage continues to verify clean rejection.

- **Docs** (`docs/workflows.md`)
  - Documented that called-job `pages:` and named artifacts participate in workflow-wide uniqueness checks after resolution.

Checks run:
- `gofmt -l ci server client cmd forge core` — clean
- `go vet ./ci/... ./forge/... ./client ./cmd/vole ./server/... ./core/git` — passed
- `GOOS=windows GOARCH=amd64 go vet ./ci/... ./forge/... ./client ./cmd/vole ./server/... ./core/git` — passed
- `go test ./ci/... ./core/git ./forge/... ./client ./cmd/... ./internal/... ./metadata/... -count=1` — passed
- `env -u GIT_SSH_COMMAND -u VOLE_SSH_COMMAND go test ./server -count=1` — passed
- `go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.16.0 run ./...` — 0 issues
- `git diff --check` — clean
