---
title: "Manage release files from the CLI and browser"
state: merged
author: keenan
base: main
head: c51874492382d08085b6388cea898d0d60ab9375
head_ref: manage-release-files
closes:
  - 01M7K0K710PDEE068Z7C45RE6H
created: 2026-11-16T20:26:12Z
merged_base: 214e7ea67ccb37d356a52097f8ce838bdf4c1731
merged_head: c51874492382d08085b6388cea898d0d60ab9375
merged_by: keenan
merged_at: 2026-11-16T20:31:47Z
---
## Summary

Release attached files are now editable from the browser as well as the CLI, and the release detail page is reduced to the content a reader needs.

- The multipart attach form moved from the release page to `GET /<repo>/releases/<tag>/attach`. The release page links to it with **Attach files**.
- Each attached file links to `GET /<repo>/releases/<tag>/files/edit?path=...`, which offers a path rename/move and a delete action.
- Added `vole release move <tag> <path> <new-path>` and `vole release remove <tag> <path>...`, with `mv`/`rename` and `rm`/`delete` aliases.
- Both paths use new metadata pointer helpers that validate missing files, existing destinations, invalid paths, and file/directory conflicts. Removals delete only pointers; bytes stay until GC.
- Browser writes enforce the same channel freeze and audit rules as the existing release writes.
- Release edit affordances now say **Edit release** and **edit** rather than **Edit notes**.
- The release detail page no longer computes or renders commit history, and the help text under the Files and Source cards is gone. It shows the notes, file table, and source archive links.

## Verification

- `go test -tags sqlite_fts5 ./...`
- `go vet -tags sqlite_fts5 ./metadata ./cmd/vole ./server/...`
- `vole workflow check`
- `vole workflow run verify`

Closes #295.
