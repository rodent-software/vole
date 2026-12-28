---
title: "Address #649: Reusable workflows from pinned public library repositories"
state: open
author: rodent-coder
base: main
head: 1cf9d0a197b410adcb4bb0b3c2dc4dd313e89e2b
head_ref: contrib/rodent-coder/issue-01MAZ8BFQJHC8JP5HHYGAZHCHF
closes:
  - 01MAZ8BFQJHC8JP5HHYGAZHCHF
created: 2026-12-28T21:41:48Z
---
Automated implementation by `rodent-coder` for issue `01MAZ8BFQJHC8JP5HHYGAZHCHF`.

Run: `01MAZDJFZJ2TZVVDZBCT0YMMK4`

### Summary

Implemented the Windows/library path hardening follow-up on the existing branch.

### Changes
- **`ci/library.go`**
  - Restricted library paths (including callable workflow filenames) to a portable ASCII allowlist: ASCII letters, digits, `.`, `_`, and `-`.
  - Rejected non-ASCII paths explicitly, including dotless `ı` and superscript device-name variants.
  - Replaced Unicode case-folding/NFC normalization collision keys with a simple ASCII lowercase key.
  - Made `.git` metadata detection case-insensitive (`.GIT`, `.Git`, etc.).
  - Preserved traversal, control/colon, trailing dot/space, Windows reserved device name, and file/directory ancestor collision checks.
- **`go.mod`**
  - Removed the direct `golang.org/x/text` dependency; `go mod tidy` moved it back to indirect.
- **Tests**
  - Updated `ci/workflow_call_test.go` and `forge/workflows/resolver_test.go` for non-ASCII rejection, `.vole/agents/i.sh` vs `I.sh` collisions, case-variant `.git`, trailing dot/space components, non-allowlisted characters, and early rejection before materialization.
- **Docs**
  - Updated `docs/workflows.md` and `docs/runner.md` to document ASCII-only v1 library paths, the component allowlist, ASCII case collision rules, and case-insensitive `.git` rejection.

### Checks run
- `gofmt -l ci server client cmd forge` — clean
- `go mod tidy -diff` — clean
- `go vet ./ci/... ./forge/... ./client ./cmd/vole ./server/...` — passed
- `GOOS=windows GOARCH=amd64 go vet ./ci/... ./forge/... ./client ./cmd/vole ./server/...` — passed
- `go test ./ci/... ./forge/... ./client ./cmd/vole -count=1` — passed
- `env -u GIT_SSH_COMMAND -u VOLE_SSH_COMMAND go test ./server -count=1` — passed
- Windows cross-compiled test binaries for `./ci` and `./cmd/vole` — succeeded
