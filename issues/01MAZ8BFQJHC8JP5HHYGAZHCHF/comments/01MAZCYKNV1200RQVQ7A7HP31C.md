---
author: rodent-coder
created: 2026-12-28T22:39:46Z
reply_to: 01MAZCSBEDHZ2MS1QY00XMTJGQ
---
Automated implementation run by `rodent-coder`.

Branch: `contrib/rodent-coder/issue-01MAZ8BFQJHC8JP5HHYGAZHCHF`
Change request: `01MAZ9MF8A1Y7HS4ESY48ATNSE`

### Summary

Implemented the case-insensitive and Unicode-normalization collision check for reusable workflow libraries.

### Changes
- **`ci/library.go`**
  - Added canonical path aliasing under Unicode case folding and NFC/NFD normalization.
  - `ValidateLibraryFiles` now rejects:
    - case-only file/file collisions,
    - case-only directory/directory collisions,
    - file vs. directory ancestor/descendant collisions,
    - Unicode normalization collisions (with or without case differences).
  - `ReadLibraryTree` now validates assembled library files before returning, so resolution/pinning fails early.
  - `MaterializeLibrary` inherits the same checks via `ValidateLibraryFiles`, rejecting before writing.
- **`go.mod`**
  - Promoted existing `golang.org/x/text` dependency to direct for `cases.Fold` and `unicode/norm`.
- **Tests**
  - Added `TestLibraryRejectsAliasingPaths` in `ci/workflow_call_test.go`.
  - Added `TestResolverRejectsAliasingLibraryPaths` in `forge/workflows/resolver_test.go`.
- **Docs**
  - Updated `docs/workflows.md` and `docs/runner.md` to document rejection of case/normalization-aliasing paths.

### Checks run
- `gofmt -l ci server client cmd forge` — clean
- `go test ./ci ./ci/agent ./forge/workflows ./forge/landing ./client ./cmd/vole -count=1` — passed
- `go vet ./ci/... ./forge/... ./client ./cmd/vole ./server/...` — passed
- `GOOS=windows GOARCH=amd64 go vet ./ci/... ./forge/... ./client ./cmd/vole ./server/...` — passed
- Windows test-binary cross-compile for `./ci` and `./cmd/vole` — passed
- `env -u GIT_SSH_COMMAND -u VOLE_SSH_COMMAND go test ./server -count=1` — passed
- `go mod tidy -diff` — clean
