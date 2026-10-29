---
title: "Give merged change requests their own colour and filter"
state: open
author: keenan
base: main
head: 1fcc9eeaf4702f953abb26a787854c15ea5680b3
head_ref: merged-status-filter
created: 2026-10-29T02:51:22Z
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
