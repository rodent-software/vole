---
title: "Address #649: Reusable workflows from pinned public library repositories"
state: merged
author: rodent-coder
base: main
head: 284c8d022376a2609fc611fe6b903b83272f57c5
head_ref: contrib/rodent-coder/issue-01MAZ8BFQJHC8JP5HHYGAZHCHF
closes:
  - 01MAZ8BFQJHC8JP5HHYGAZHCHF
created: 2026-12-28T21:41:48Z
merged_base: d94be1c8de4f8e0bddd171cf1a2850b8977dea26
merged_head: 284c8d022376a2609fc611fe6b903b83272f57c5
merged_by: keenan
merged_at: 2026-12-29T00:01:22Z
---
Automated implementation by `rodent-coder` for issue `01MAZ8BFQJHC8JP5HHYGAZHCHF`.

Run: `01MAZG891A9EF411VSRKTC3DVF`

### Summary

Implemented the review follow-ups on the existing branch:

- **Invariant ordering**: Resolution failures now propagate to dependent jobs before workflow-wide `pages:` / named-artifact validation, and validation-conflict skips propagate afterward. For queue-time resolution, added deferred invariant validation so runtime skips (including call payload-limit failures) are known first and don’t suppress unrelated runnable jobs.
- **Default job names**: A called workflow’s internal job ID is only copied when it explicitly declared `name:`. Otherwise the caller job ID remains the default.
- **Mapped secret provenance**: `checkRecord` now requires the runner record’s `Source` to exactly match a mapped caller secret source; unmapped secrets may still omit it.
- **Tests**: Added regression coverage for the A/B/C resolution-failure ordering case, deferred runtime-skip validation, default caller job naming, and mapped vs. ordinary secret source records.

Checks run:
- `gofmt -l ci server client cmd forge core` — clean
- `go vet ./ci/... ./forge/... ./client ./cmd/vole ./server/...` — passed
- `GOOS=windows GOARCH=amd64 go vet ./ci/... ./forge/... ./client ./cmd/vole ./server/...` — passed
- `go test ./ci/... ./forge/... ./client ./cmd/vole -count=1` — passed
- `env -u GIT_SSH_COMMAND -u VOLE_SSH_COMMAND go test ./server -count=1` — passed
- `git diff --check` — clean
