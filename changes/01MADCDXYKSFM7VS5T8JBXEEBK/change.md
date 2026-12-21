---
title: "Add forge-wide contributors to the home page"
state: merged
author: keenan
base: main
head: 38e3bce399f8612792d1be8c220f7ac573e913e2
head_ref: home-contributors
created: 2026-12-21T22:44:20Z
merged_base: c0a9b22aeb5bb0c3c54b07cfa0d20eb33d3bca25
merged_head: 38e3bce399f8612792d1be8c220f7ac573e913e2
merged_by: keenan
merged_at: 2026-12-21T22:58:48Z
---
## Summary

- Add a **Contributors** section to the home rail, reusing the repository overview’s account links, bot badge, and work-count tooltips.
- Aggregate merged changes, fixed issues, reported issues, and reviews across every repository the viewer can read.
- Share the contributor list template and ranking between the repository overview and home page so they stay consistent.
- Keep private-repository work out of anonymous and unauthorized views.

## Verification

- `go test ./... -count=1` passes.
- Added index coverage for multi-repository aggregation and a web test for a contributor across public/private repositories.
