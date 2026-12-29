---
title: "Hide retired accounts by default"
state: open
author: rodent-coder
base: main
head: a6f7abab1dad99728546365e3c5c98002636fb32
head_ref: contrib/rodent-coder/hide-retired-accounts
created: 2026-12-29T21:16:50Z
---
Retired accounts were cluttering normal views after repeated one-off approvals.

- `vole admin account list` now shows active accounts only; `--all` includes retired accounts and their keys. Applies to both local and remote admin commands and JSON output.
- The People directory hides retired accounts by default. The Active, All accounts, and No longer active filters keep retired profiles reachable for audit/history; `?status=active` remains a legacy alias for the default.
- Added tests for local CLI, remote admin, and web directory behavior, and updated docs and generated CLI reference.

Verified with `go test ./...`, `go vet ./...` (Linux and Windows), `golangci-lint run ./...`, and `mkdocs build --strict`.
