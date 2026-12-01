---
title: "Remove repository tab polling and rename Code to Source"
state: merged
author: keenan
base: main
head: 370b1527a24feacc92ac4cbe08f3f560dd06012a
head_ref: source-tab-no-count-poll
created: 2026-12-01T02:18:00Z
merged_base: bbbfad25f18c22f6b3362a243c00beaff110d0e0
merged_head: c888299072b967b86617595aeb2ca97e861c043e
merged_by: keenan
merged_at: 2026-12-01T06:08:21Z
---
## What changed

- Removed the `/​{name}/counts` endpoint, the repository tab row's `hx-trigger` poll, the out-of-band badge updates, and the badge-change animation.
- Removed the "updates paused" note shown for an unfocused window. Other live regions still skip polls while unfocused and still mark queued/running rows stale.
- Renamed the repository Code tab to **Source** and moved its endpoint from `/{name}/code` to `/{name}/source`. Links, the sitemap, markdown tree-root links, and tests use the new route. No redirect from the old route, as requested.
- Removed the redundant **Browse code** button from the repository overview page.
- Gave tables in rendered markdown a border, rounded corners, and the same panel surface as other tables.

## Verification

- `go test ./...`
- `go test ./server/...` after the overview button removal and markdown table styling
- `vole workflow check`
