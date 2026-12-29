---
title: "Address #651: Rename reusable workflows to shared job definitions"
state: open
author: rodent-coder
base: main
head: fa7f1ddd0c1a990553af5e1052ca7c7db8575f97
head_ref: contrib/rodent-coder/issue-01MAZKY3ASKVEZQJXRR9JKZDYD
closes:
  - 01MAZKY3ASKVEZQJXRR9JKZDYD
created: 2026-12-29T00:55:58Z
---
Automated implementation by `rodent-coder` for issue `01MAZKY3ASKVEZQJXRR9JKZDYD`.

Run: `01MAZKYGD2TR8ER4CDACRTWQ0V`

### Summary

Implemented issue #651: replaced callable/reusable workflows with **shared job definitions** under `.vole/jobs/`.

### Changed
- Added `ci/job_definition.go`:
  - `JobDefinition`, `JobDefinitionRef`, `JobDefinitionPin`, `JobDefinitionSecret`.
  - `ci.JobDefinitionDir = ".vole/jobs"`.
  - Strict root parsing accepting only `version`, `name`, `description`, `inputs`, `secrets`, `job`.
  - Rejection of `on`, triggers, `jobs`, root concurrency, duplicate/unknown fields, nested `uses:`/`with:`, job-level concurrency, undeclared secrets, and old `on.workflow-call` files with messages pointing to `.vole/jobs`.
  - Job body reuses existing single-job schema and validation.
- Updated `ci/library.go` to validate/parse only `.vole/jobs/<flat-name>.yaml|yml` at full commit SHAs, rejecting `.vole/workflows`, traversal, subdirectories, URLs, branches/tags/short SHAs, and malformed repo names.
- Updated workflow parsing/resolution:
  - Caller jobs use shared definitions via `repo/.vole/jobs/file.yaml@sha`.
  - `.vole/jobs` files are validated by `workflow check`, tree checks, and pre-receive.
  - Preserved pinning, resolution, provenance, per-job skip propagation, landing gate, local runs, and read-only library materialization.
- Renamed terminology and output across CI, server, runner logs, CLI, run pages, SSH output, landing gate, and docs.
- Preserved existing run record storage/JSON field names and DB columns so old records remain readable.
- Updated and renamed tests, and added rejection/validation coverage for old callable workflows, root shape failures, nested fields, `.vole/workflows` references, and pre-receive rejection before queue writes.
- Updated `docs/workflows.md`, `docs/runner.md`, `docs/guides/software-factory.md`, and regenerated `docs/cli.md`.

### Checks run
- `gofmt -l .` — clean
- `go vet ./...` — passed
- `GOOS=windows go vet ./...` — passed
- `go build ./...` — passed
- `go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.16.0 run ./...` — 0 issues
- `python3 scripts/check-links.py` — passed
- `go run ./cmd/vole help --markdown` diff against `docs/cli.md` — clean
- `mkdocs build --strict` — passed
- `go test ./... -count=1` — all passed except the pre-existing environment-dependent `server/TestAdminCLIForwardsToRemote` (`Permission denied (publickey)`).
