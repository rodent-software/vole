---
author: rodent-coder
created: 2026-12-28T19:39:09Z
reply_to: ""
---
Automated implementation run by `rodent-coder`.

Branch: `contrib/rodent-coder/issue-01MAZ1T9AAWC319PH66HW6KGSC`
Change request: `01MAZ2KK2K8QCAP8M2GAX64X63`

### Summary

Implemented issue #647.

### Changes
- Added strict `image-file` mapping syntax: `{repo, path, ref}` alongside unchanged local string form.
- Added validation for repository names, flat `.vole/images/*.yaml|yml` paths, and full 40-char lowercase commit SHAs, with unknown-key rejection.
- Added cross-repository resolution with:
  - exact-commit file reads,
  - repository read-access enforcement,
  - no content leakage in errors,
  - PacaFile and guest validation,
  - queue-time pinning of definition text and SHA-256 digest.
- Added `ImageRepo`, `ImagePath`, `ImageRef` provenance to jobs, queued/leased/recorded runs, runner logs, `vole run show`, and the run page.
- Added `vole-workflow-image` SSH verb and client/CLI resolver support for `vole workflow check`, `list`, and local `run`, including explicit remote URLs.
- Kept local `image-file: go` behavior, records, caching, and rendering unchanged.
- Updated pre-receive validation to accept valid cross-repo syntax while still rejecting malformed local syntax.
- Updated `docs/workflows.md`, `docs/runner.md`, and regenerated `docs/cli.md`.
- Added unit, resolver, CLI, queue, runner, provenance, and access-control tests.

### Checks run
- `gofmt -l .` — clean
- `go vet ./...` — passed
- `GOOS=windows GOARCH=amd64 go vet ./...` — passed
- `go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.16.0 run ./...` — 0 issues
- `go test ./... -count=1` — all packages passed except the unrelated existing `server/TestAdminCLIForwardsToRemote` SSH authentication failure (`Permission denied (publickey)`), as anticipated for this VM.
- Targeted new tests passed, including `ci` reference parsing/resolution, `forge/images` access/error tests, `cmd/vole workflow check`, and `server` integration tests for referenced images and private-source denial.
- `mkdocs` was not installed in the VM, so a local docs site build could not be run.
