---
title: "Address #651: Rename reusable workflows to shared job definitions"
state: merged
author: rodent-coder
base: main
head: 6347abfc1098e24ea252474e15c052b302e697ff
head_ref: contrib/rodent-coder/issue-01MAZKY3ASKVEZQJXRR9JKZDYD
closes:
  - 01MAZKY3ASKVEZQJXRR9JKZDYD
created: 2026-12-29T00:55:58Z
merged_base: 284c8d022376a2609fc611fe6b903b83272f57c5
merged_head: 6347abfc1098e24ea252474e15c052b302e697ff
merged_by: keenan
merged_at: 2026-12-29T02:12:36Z
---
Automated implementation by `rodent-coder` for issue `01MAZKY3ASKVEZQJXRR9JKZDYD`.

Run: `01MAZPBATHSQCXQGNGWEYT179K`

### Summary

Implemented the remaining review fixes on the same branch:

- **Per-job remote image isolation**: skipped repository-local `.vole/jobs` remote image resolution in per-job mode (`ci/workflow.go`), so unused broken definitions no longer suppress unrelated workflows. Resolution still happens per job when a workflow actually uses the definition.
- **YAML merge-key bypass**: added post-parse validation for `uses`, `with`, and `concurrency` on shared job definitions (`ci/job_definition.go`), plus regression cases in `ci/job_definition_test.go`.
- **Regression coverage**: added `TestJobDefinitionPerJobIgnoresUnusedBrokenRemoteImage` covering an unrelated valid workflow, an unused broken definition, a caller using the broken definition, and non-per-job strict validation.
- **Docs/guardrails**: added `.vole/jobs/**` to the remaining example in `docs/change-requests.md` and the protected paths list in `AGENTS.md`. Did not touch `.vole/agents/implement.sh`.

Checks run:
- `gofmt -l .` — clean
- `go vet ./...` — passed
- `GOOS=windows go vet ./...` — passed
- `golangci-lint run ./...` — 0 issues
- `python3 scripts/check-links.py` — passed
- `go run ./cmd/vole help --markdown` diff against `docs/cli.md` — clean
- `go test ./ci/... ./server/ssh/... -count=1` — passed
- `go test ./... -count=1` — passed except the known environment-dependent `server/TestAdminCLIForwardsToRemote` (`Permission denied (publickey)`)
- `mkdocs build --strict` — not run because `mkdocs` is not installed in this VM.

Guardrail note: `.vole/agents/implement.sh` also protects `.vole/jobs/**` alongside the other protected paths.
