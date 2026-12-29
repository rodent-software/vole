---
title: "Address #651: Rename reusable workflows to shared job definitions"
state: open
author: rodent-coder
base: main
head: abf3a5ba272f9a35ee333d2f1d41ed3b69589a5e
head_ref: contrib/rodent-coder/issue-01MAZKY3ASKVEZQJXRR9JKZDYD
closes:
  - 01MAZKY3ASKVEZQJXRR9JKZDYD
created: 2026-12-29T00:55:58Z
---
Automated implementation by `rodent-coder` for issue `01MAZKY3ASKVEZQJXRR9JKZDYD`.

Run: `01MAZN4B97WPMZ7NQM7R933GGA`

### Summary

Implemented all four review findings:

1. **SSH verb compatibility**
   - Server now accepts both `vole-job-definition-library` and the legacy `vole-workflow-library` alias.
   - Client continues sending `vole-workflow-library` so new clients also work against older servers.
   - Added server alias tests and client command compatibility test.

2. **Remote image validation in `.vole/jobs` definitions**
   - `ci/workflow.go` now resolves remote `image-file` references inside shared job definitions through the configured resolver, honoring `allowUnresolvedRemote`, and reports failures against the definition file.
   - Added tests covering valid remote images, private/missing sources, invalid images, wrong-platform images, and pre-receive unresolved behavior, plus a `vole workflow check` test.

3. **Legacy in-flight run record compatibility**
   - Added `ci.ValidateJobDefinitionSourceLegacy` accepting both `.vole/jobs/...` and flat legacy `.vole/workflows/...` paths.
   - Records and leased runner jobs accept the legacy path while `checkRecord` still enforces exact matching against the queued row.
   - Added run-store upgrade compatibility test and runner validation test, including forged/mismatched legacy path rejection.

4. **`.vole/jobs/**` security guidance**
   - Added `.vole/jobs/**` to path-rule examples and guidance in `docs/accounts-and-access.md`, `docs/change-requests.md`, `docs/guides/software-factory.md`, `docs/guides/open-source.md`, `docs/guides/private-teams.md`, and the access settings placeholder.

Checks run:
- `gofmt -l .` — clean
- `go vet ./...` — passed
- `GOOS=windows go vet ./...` — passed
- `go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.16.0 run ./...` — 0 issues
- `python3 scripts/check-links.py` — passed
- `go run ./cmd/vole help --markdown` vs `docs/cli.md` — no diff
- `go test ./... -count=1` — all passed except the pre-existing environment-dependent `server/TestAdminCLIForwardsToRemote` (`Permission denied (publickey)`)
- `mkdocs build --strict` — not run because `mkdocs` is not installed in this VM.
