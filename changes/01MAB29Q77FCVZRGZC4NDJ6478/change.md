---
title: "Remove the retired Paca warm pool from the runner executor"
state: merged
author: keenan
base: main
head: 073f9f5588885827037e0fee5de10d2d1a801110
head_ref: remove-paca-warm-pool
closes:
  - 01MAB27KK1JSNQWGYWPNXAXHX3
created: 2026-12-21T01:08:47Z
merged_base: 66a4f0e15442703124164617ddbf6f189fd039dd
merged_head: 073f9f5588885827037e0fee5de10d2d1a801110
merged_by: keenan
merged_at: 2026-12-21T01:09:50Z
---
Paca removed warm pooling, so `paca create` no longer accepts `--pool` or `--pool-target` and the `paca pool` commands are gone. Vole still sent those flags by default for non-Linux guests and carried the pool-only copy-in/copy-out share path.

This removes the pool flags and `PACA_POOL`/`PACA_POOL_TARGET` handling from the Paca executor. Cache and run directories are now always attached live with `--share`; only the job tree remains copy-in/copy-out. Docs and test fixtures no longer describe or special-case the retired pool, and the executor tests assert pool flags and share copies are absent.

Verified:
- `go test ./ci/... ./cmd/vole ./ci/agent ./ci/cache`
- `go run ./cmd/vole workflow check` (the installed `vole` on PATH is older than this branch's guest schema)
- `gofmt` and `git diff --check`

The full `vole workflow run verify` workflow was not run locally; it will run in CI.
