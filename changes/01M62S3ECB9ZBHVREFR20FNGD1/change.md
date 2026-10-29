---
title: "Give merged change requests their own colour and filter"
state: merged
author: keenan
base: main
head: 0e35a6a00a03201f382c9669d01c2af81f3dbdd5
head_ref: merged-status-filter
created: 2026-10-29T02:51:22Z
merged_base: f2360c206115f6600856c6b468192234828ea66d
merged_head: 0e35a6a00a03201f382c9669d01c2af81f3dbdd5
merged_by: keenan
merged_at: 2026-10-29T03:32:37Z
---
## Why

The `Merged` state chip used `--accent`, and Everforest sets `--accent` to its green — the same hue as `--good`, which colours `Open`. A merged change request therefore read as still open.

The list also had no way to narrow to landed requests. `Closed` included merged requests, so the only route to them was `All`.

## What changed

- Added `--merged` / `--merged-soft` tokens with a purple hue in the fallback dark and light palettes and in every Everforest variant. `.state.merged` now uses them, so it is visibly distinct from `.state.open`.
- Added a `Merged` filter chip with its own count.
- `Closed` now counts only requests closed without landing, so `Open`, `Merged`, and `Closed` partition the list instead of overlapping.
- Updated the no-open-requests empty state to mention merged requests and link to their filter.
- Added a server test that lands one request, leaves one open, and checks the `Merged` and `Closed` filters and their counts.

## Checks

- `go test ./server/...`
- `go vet ./...`
- `vole workflow check`
- `vole workflow run verify`
