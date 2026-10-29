---
title: "Rename Change requests to Changes in the web UI"
state: merged
author: keenan
base: main
head: db5e4382af514e7ffcdcd3a578a1c41a03927dbf
head_ref: changes-label
closes:
  - 01M64CVGZDED8JBWVJN6QNV393
created: 2026-10-29T17:57:37Z
merged_base: 55615c7a4b8472f8bfccab8048f608978d389821
merged_head: db5e4382af514e7ffcdcd3a578a1c41a03927dbf
merged_by: keenan
merged_at: 2026-10-29T18:16:08Z
---
## Summary

Use "Changes" as the web UI name for a proposed branch update. "Change request"
is a heavier name for the same idea, and the detail page already called the diff
tab "Changes".

- Repository tab and list heading are now **Changes**.
- New/open controls are **New change** and **Open change**.
- Overview sidebar, home page, activity chips and feed details, empty states,
  page titles, and permission errors use the same word.
- The changes list page gets the subtitle it was missing:
  "Branches proposed for a base branch, with review and approvals before they
  land."

Routes (`/requests`), metadata layout (`requests/<ulid>/request.md`), and Go
identifiers are unchanged.

## Testing

- `./vole workflow check`
- `go vet ./...`
- `go test ./...`

Closes #73
