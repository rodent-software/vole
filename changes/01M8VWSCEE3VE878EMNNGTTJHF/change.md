---
title: "Show every commit of a change request, paginated"
state: merged
author: keenan
base: main
head: ea92d7546124954c790c34f3f7655c35cb70bf76
head_ref: request-commits-tab
closes:
  - 01M8SFM0PYXNV7HJXCCPGYQNS5
created: 2026-12-02T17:28:11Z
merged_base: 5bc57be7092ffc4b15a3694010f25ea7924a5044
merged_head: 27eeea557af0ab13c2988a364d0c739eabca1be6
merged_by: keenan
merged_at: 2026-12-02T17:42:34Z
---
Adds the missing view of the individual commits a change request carries.

## What changed

A new **Commits** tab on the change request page lists the branch's commits
oldest first, each linking to its existing commit page. The tab sits between
Conversation and Changes, so the review order is conversation → commits →
files → runs.

- `server/web/request_commits.go` resolves the range, loads the commits, and
  pages them with the existing `pager`.
- `server/web/templates/request_commits.html` renders the list and its empty
  states. `request_commit_list` is a separate fragment so a page step swaps
  only the list through HTMX, keeping the header, tabs, and sidebar in place.
- `server/routes.go` adds `GET /{name}/changes/{id}/commits`.
- `server/web/templates/requests.html` adds the tab.
- `server/web/seo.go` keeps the new list out of crawlers, like Files and Runs.
- `docs/change-requests.md` names the tab in the review walkthrough.

## Range

- Open request: the base..head range behind the existing `base...head`
  inventory, so the list matches what the change carries.
- Landed request: the recorded pre-landing base..head, so the commits that were
  reviewed remain visible after landing and the landing merge commit is not
  listed as part of the change.
- A landed record written before `merged_base` existed has no range to show; the
  tab shows an "already merged" note instead of the repository's whole history.

## Pagination

No truncation. `requestCommitPageSize` is 50 rows, and `newPager` supplies the
total, page bounds, and Previous/Next links. A `?page=` past the end clamps to
the last page. The pager keeps its `hx-target="#request-commits"`, and the
handler returns only the list fragment for an HTMX request.

## Verification

- `CGO_ENABLED=0 go test ./...` passes.
- `TestRequestCommitsTabPaginatesTheBranch` builds a 55-commit branch and checks:
  the tab is linked from the conversation page; page one holds the oldest 50
  commits in order with working commit links; page two holds the final 5 and
  does not repeat page one; the pager reports `page 1 of 2` and `page 2 of 2`;
  the HTMX response is the list fragment with the pager target; and a landed
  request still lists all 55 after the merge.
- `vole workflow check` and `vole workflow run verify` pass.
