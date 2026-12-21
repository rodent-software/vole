---
title: "Add repository directory and home page pins"
state: merged
author: keenan
base: main
head: 23075c8106ec98dd4485ac4586e0d93f45fe1c5c
head_ref: add-repos-page
created: 2026-12-21T22:10:15Z
merged_base: 76e260d3e835b7e5f2d516364938cc3aa5402830
merged_head: 23075c8106ec98dd4485ac4586e0d93f45fe1c5c
merged_by: keenan
merged_at: 2026-12-21T22:19:40Z
---
## Summary

- Add a dedicated, paginated `/-/repos` page with search by repository name.
- Reorder the global navigation to **Repos, Users, Activity, Admin**, with Repos marked current on repository pages and its directory.
- Truncate the home page repository list to 10 cards and add an **all repos** link beside the Repositories heading.
- Let instance admins pin and unpin repositories from the directory, repository settings, and home cards. Pins are stored in `instance.db` keyed by stable repository id, so they survive index rebuilds and repository renames.
- Add pin ordering to the home list, a pin icon, and update the page sitemap.

## Verification

- `go test ./... -count=1` passes.
- `vole workflow check` was attempted but currently fails on the existing `.vole/workflows/*.yaml` files with `field guest is not a known key here`; those files were not modified by this change, so `vole workflow run verify` could not be run locally.
