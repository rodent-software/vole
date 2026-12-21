---
title: "Add forge-wide contributors to the home page"
state: open
author: keenan
base: main
head: 5e2e75ae6a785a63dc5c086a46986770780115c0
head_ref: home-contributors
created: 2026-12-21T22:44:20Z
---
## Summary

- Add a **Contributors** section to the home rail, reusing the repository overview’s account links, bot badge, and work-count tooltips.
- Aggregate merged changes, fixed issues, reported issues, and reviews across every repository the viewer can read.
- Share the contributor list template and ranking between the repository overview and home page so they stay consistent.
- Keep private-repository work out of anonymous and unauthorized views.

## Verification

- `go test ./... -count=1` passes.
- Added index coverage for multi-repository aggregation and a web test for a contributor across public/private repositories.
