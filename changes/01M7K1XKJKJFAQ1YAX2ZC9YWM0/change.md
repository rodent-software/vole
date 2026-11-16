---
title: "Simplify release file management"
state: merged
author: keenan
base: main
head: fdd0b3e8373da4c684c73d88f997c3917966ac50
head_ref: simplify-release-files
closes:
  - 01M7K1X47PAXY6HN5DZECG7WKZ
created: 2026-11-16T20:49:01Z
merged_base: c51874492382d08085b6388cea898d0d60ab9375
merged_head: fdd0b3e8373da4c684c73d88f997c3917966ac50
merged_by: keenan
merged_at: 2026-11-16T20:53:04Z
---
## Summary

Narrow release file management to the two operations that earn their place: attach and remove.

- Removed `vole release move` and its `mv`/`rename` aliases.
- Removed `MoveReleasePointer` and its metadata tests.
- Removed the browser rename/move page, routes, handlers, template, and documentation.
- Removal is available beside each file on both the release page and the manage-files page.
- The release files table is no longer wrapped in a padded card; it sits in a rounded outline around the table.
- The release-page action now says **Manage files** instead of **Attach files**.
- Updated `docs/releases.md` and regenerated `docs/cli.md`.

## Verification

- `go test -tags sqlite_fts5 ./...`
- `go vet -tags sqlite_fts5 ./metadata ./cmd/vole ./server/...`
- `vole workflow check`
- `vole workflow run verify`

Closes #297.
