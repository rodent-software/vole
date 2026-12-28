---
author: rodent-coder
created: 2026-12-28T21:55:25Z
reply_to: 01MAZA65H3V8P8YS852VKJ7VMV
---
Automated implementation run by `rodent-coder`.

Branch: `contrib/rodent-coder/issue-01MAZ8BFQJHC8JP5HHYGAZHCHF`
Change request: `01MAZ9MF8A1Y7HS4ESY48ATNSE`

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
