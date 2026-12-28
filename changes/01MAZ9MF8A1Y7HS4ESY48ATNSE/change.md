---
title: "Address #649: Reusable workflows from pinned public library repositories"
state: open
author: rodent-coder
base: main
head: 83ae4b887e5c729e1b3d9f48f8ab750a44e53daf
head_ref: contrib/rodent-coder/issue-01MAZ8BFQJHC8JP5HHYGAZHCHF
closes:
  - 01MAZ8BFQJHC8JP5HHYGAZHCHF
created: 2026-12-28T21:41:48Z
---
Automated implementation by `rodent-coder` for issue `01MAZ8BFQJHC8JP5HHYGAZHCHF`.

Run: `01MAZA698PPRXNV7QYG2ERH9VM`

### Summary

Implemented the review follow-ups:

- **Payload-limit skip handling**: Call input payload failures now:
  - record a per-job skip reason in the new `run_skips` store/table,
  - propagate skip reasons transitively to `needs:` dependents,
  - skip queueing those jobs,
  - surface as non-wait gaps in the landing gate instead of permanent waits.
- **Caller `with:` validation**: ordinary jobs (and callable jobs without `uses:`) now reject `with:`.
- **Library path validation**: `ValidateLibraryPath` now rejects invalid UTF-8 paths.
- **Docs cleanup**: removed the stale internal follow-up note from the image reference section and documented payload-limit skip behavior.
- **Tests**: added coverage for the payload-limit failure with dependent jobs and landing gate, `with:` rejection, and invalid UTF-8 library paths.

Checks run:
- `gofmt -l ci server client cmd forge` — clean
- `go vet ./ci/... ./forge/... ./client ./cmd/vole ./server/...` — passed
- `go test ./ci/... ./forge/landing ./forge/workflows -count=1` — passed
- `env -u GIT_SSH_COMMAND -u VOLE_SSH_COMMAND go test ./server -count=1` — passed
- `go test ./cmd/vole ./client -count=1` — passed
