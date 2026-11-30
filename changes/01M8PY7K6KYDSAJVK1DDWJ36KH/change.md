---
title: "Let change update edit a request's title and description"
state: merged
author: keenan
base: main
head: 12221a79f903723b8388c24ef6e1b850855e43b7
head_ref: change-update-prose
closes:
  - 01M8PX6VHKBTHN6KSQT1P64V51
created: 2026-11-30T19:17:13Z
merged_base: d1c3b3232569d30cecca801face4878305191077
merged_head: 12221a79f903723b8388c24ef6e1b850855e43b7
merged_by: keenan
merged_at: 2026-11-30T19:23:00Z
---
## Why

`change update` exposed only `--base`, `--head`, and `--closes`, so a typo in a title or body could not be corrected from the CLI. The metadata writer already supports the edit through `SetRequestDetails`, and the reference documents that it leaves the base, head, and approvals alone — including after a request closes or merges. This is the same gap `issue edit` does not have.

## What changed

- `change update` now accepts `--title`, `-m`, and `-F`. Only the fields that were given are touched; a blank title is refused and a no-op edit reports that there is nothing to update.
- A prose edit is applied before any base, head, or link change, so the two kinds of update can be combined.
- `docs/change-requests.md` gains a short section on correcting the prose, and `docs/cli.md` is regenerated.
- `server/change_prose_test.go` creates a request, records an approval on its head, edits the title and description, and checks that base, head, and the approval are unchanged. It then closes the request and edits the title again, and covers the blank-title and no-op cases.

## Verification

- `CGO_ENABLED=0 go test ./...`
- `vole workflow check`
- `python3 scripts/check-links.py`
- Regenerated `docs/cli.md` with `vole help --markdown`

Closes #391.
