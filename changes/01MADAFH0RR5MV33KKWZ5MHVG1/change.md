---
title: "Add repository directory and home page pins"
state: open
author: keenan
base: main
head: f68226731791b2169d82be2d681155b70461ca6b
head_ref: add-repos-page
created: 2026-12-21T22:10:15Z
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
