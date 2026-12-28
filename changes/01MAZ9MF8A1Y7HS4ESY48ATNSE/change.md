---
title: "Address #649: Reusable workflows from pinned public library repositories"
state: open
author: rodent-coder
base: main
head: 77693fb21366f5795fe2325a1b9be749a0f04856
head_ref: contrib/rodent-coder/issue-01MAZ8BFQJHC8JP5HHYGAZHCHF
closes:
  - 01MAZ8BFQJHC8JP5HHYGAZHCHF
created: 2026-12-28T21:41:48Z
---
Automated implementation by `rodent-coder` for issue `01MAZ8BFQJHC8JP5HHYGAZHCHF`.

Run: `01MAZB8FTHJ1DP1MA2J054SXN4`

### Summary

Implemented all review follow-ups on the same branch:

- **Payload input isolation (`server/ci.go`)**: `callInputPayload` now runs for every resolved library job, even when the called workflow resolves no inputs. Empty/nil input maps are normalized to `{}`, replacing caller `workflow_dispatch` inputs while preserving the rest of the event payload.
- **`run_skips` lifecycle (`ci/runs/runs.go`)**: `RenameRepo` now removes stale target-name skip rows first (avoiding primary-key collisions/leaks) and moves the old repository’s skips. `ForgetRepo` deletes the repository’s skip rows. Added lifecycle/collision tests in `ci/runs/runs_test.go`.
- **Scoped library tree reading (`ci/library.go`)**: `ReadLibraryTree` now inspects only the root tree to locate `.vole`, then recursively lists just that subtree before applying path/file/byte validation. Preserves missing/non-directory `.vole` behavior.
- **Tests**: added dispatch caller-input isolation integration coverage in `server/integration_test.go` and scoped library-tree resolution coverage in `forge/workflows/resolver_test.go`.

Checks run:
- `gofmt -l ci server client cmd forge` — clean
- `go vet ./ci/... ./forge/... ./client ./cmd/vole ./server/...` — passed
- `go test ./ci/... ./forge/... ./client ./cmd/vole -count=1` — passed
- `env -u GIT_SSH_COMMAND -u VOLE_SSH_COMMAND go test ./server -count=1` — passed
