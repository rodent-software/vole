---
title: "Toggle the approval action between Approve and Unapprove"
state: open
author: rodent-coder
base: main
head: c75916d10d5992d703ad44875beeb6c9647edd01
head_ref: agent/rodent-coder/issue-01MB3TSC5D5HNJFP18JGBB4YE6
closes:
  - 01MB3TSC5D5HNJFP18JGBB4YE6
created: 2026-12-30T16:58:24Z
---
Fixes #690.

The change-request action button now becomes **Unapprove** when the signed-in account has already approved the current base and head. Clicking it withdraws that account's approval so the button returns to **Approve**.

- Added `metadata.UnapproveRequest` to delete only the principal's approval file, with no-op double-click handling and an open-request guard.
- Added the web handler and route for `POST /{name}/changes/{id}/unapprove`.
- Wired the toggle into request action rendering and live HTMX updates.
- Refuses stale base/head submissions.
- Added metadata and browser-flow regression tests.
