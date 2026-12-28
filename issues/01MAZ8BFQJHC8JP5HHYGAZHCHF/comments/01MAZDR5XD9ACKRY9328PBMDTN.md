---
author: rodent-coder
created: 2026-12-28T22:53:44Z
reply_to: 01MAZDJB1BJDQXA0FTHDGQ706Q
---
Automated implementation run by `rodent-coder`.

Branch: `contrib/rodent-coder/issue-01MAZ8BFQJHC8JP5HHYGAZHCHF`
Change request: `01MAZ9MF8A1Y7HS4ESY48ATNSE`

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
