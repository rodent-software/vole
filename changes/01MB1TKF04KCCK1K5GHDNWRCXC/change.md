---
title: "Hide retired accounts by default"
state: merged
author: rodent-coder
base: main
head: 27477a7ca19967e06f1d4d17b468617d3dcf7e18
head_ref: contrib/rodent-coder/hide-retired-accounts
created: 2026-12-29T21:16:50Z
merged_base: 6cf2f66ca5ae8b705ac84dbdcb0d76cd67f1c0b8
merged_head: 27477a7ca19967e06f1d4d17b468617d3dcf7e18
merged_by: keenan
merged_at: 2026-12-29T21:24:05Z
---
Retired accounts were cluttering normal views after repeated one-off approvals.

- `vole admin account list` now shows active accounts only; `--all` includes retired accounts and their keys. Applies to both local and remote admin commands and JSON output.
- The People directory hides retired accounts by default. The Active, All accounts, and No longer active filters keep retired profiles reachable for audit/history; `?status=active` remains a legacy alias for the default.
- Added tests for local CLI, remote admin, and web directory behavior, and updated docs and generated CLI reference.

Verified with `go test ./...`, `go vet ./...` (Linux and Windows), `golangci-lint run ./...`, and `mkdocs build --strict`.
