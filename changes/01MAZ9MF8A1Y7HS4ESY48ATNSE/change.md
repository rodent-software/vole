---
title: "Address #649: Reusable workflows from pinned public library repositories"
state: open
author: rodent-coder
base: main
head: 077c2213ba10c8bdbe283558c3f15ff63318096a
head_ref: contrib/rodent-coder/issue-01MAZ8BFQJHC8JP5HHYGAZHCHF
closes:
  - 01MAZ8BFQJHC8JP5HHYGAZHCHF
created: 2026-12-28T21:41:48Z
---
Automated implementation by `rodent-coder` for issue `01MAZ8BFQJHC8JP5HHYGAZHCHF`.

Run: `01MAZEEXTWAMCWW1YJFYSH60WP`

### Summary

Implemented the review follow-up on the existing branch.

### Changes
- **Fixed `nilerr` lint finding** in `ci/library.go` (`RemoveLibrary` best-effort WalkDir callback) with an explicit justified suppression matching repository conventions.
- **Added library path length bounds** before pinning/materialization:
  - Each path component is limited to **255 bytes** (`MaxLibraryPathComponentBytes`).
  - Complete relative library path is limited to **240 bytes** (`MaxLibraryPathBytes`) so the Windows guest path stays under legacy `MAX_PATH`.
  - Component oversize is reported distinctly from total-path oversize.
- **Added boundary and resolver tests**:
  - Exact total-path boundary accepted and materialized.
  - Total-path + 1 rejected.
  - Component > 255 rejected as component failure.
  - Rejection before partial materialization.
  - Resolver accepts boundary path and rejects overlong component/total paths.
- **Updated docs** (`docs/workflows.md`, `docs/runner.md`) with the component and total path limits.

### Checks run
- `gofmt -l ci server client cmd forge` — clean
- `go vet ./ci/... ./forge/... ./client ./cmd/vole ./server/...` — passed
- `GOOS=windows GOARCH=amd64 go vet ./ci/... ./forge/... ./client ./cmd/vole ./server/...` — passed
- `go test ./ci ./forge/workflows ./ci/agent ./ci/runs ./cmd/vole -count=1` — passed
- `go test ./... -count=1` — all packages passed except pre-existing environment-dependent `TestAdminCLIForwardsToRemote` in `server`
- `env -u GIT_SSH_COMMAND -u VOLE_SSH_COMMAND go test ./server -count=1` — passed
- Windows test-binary cross-compile for `./ci` and `./cmd/vole` — passed
- `go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.16.0 run ./...` — 0 issues
- `python3 scripts/check-links.py` — passed
- `mkdocs build --strict` — passed
- `git diff --check` — clean
