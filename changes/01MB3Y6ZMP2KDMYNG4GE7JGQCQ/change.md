---
title: "Toggle the approval action between Approve and Unapprove"
state: merged
author: rodent-coder
base: main
head: f546c6f83977dcc1eca7bd28b59ed984bc48f69c
head_ref: agent/rodent-coder/issue-01MB3TSC5D5HNJFP18JGBB4YE6
closes:
  - 01MB3TSC5D5HNJFP18JGBB4YE6
created: 2026-12-30T16:58:24Z
merged_base: 0d9375289e1856938445c96ff0d67d887d54114e
merged_head: e57bdb5db86d733c3bf5f7826f302fa8636d7fb3
merged_by: keenan
merged_at: 2026-12-30T17:23:57Z
---
Fixes #690.

The change-request action button now becomes **Unapprove** when the signed-in account has already approved the current base and head. Clicking it withdraws that account's approval so the button returns to **Approve**.

- Added `metadata.UnapproveRequest` to delete only the principal's approval file, with no-op double-click handling and an open-request guard.
- Added the web handler and route for `POST /{name}/changes/{id}/unapprove`.
- Wired the toggle into request action rendering and live HTMX updates.
- Refuses stale base/head submissions.
- Added metadata and browser-flow regression tests.
