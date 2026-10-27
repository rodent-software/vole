---
author: keenan
created: 2026-10-27T03:37:50Z
reply_to: ""
---
Rebased onto current `main` (8e1005e, which is 01M5XNPSY10NQSD45G1R8WDEHX merged) and
moved the head to 53ff967. The only conflict was the expected one: both changes add
fields to `requestSidebarView` and set them in the same return, and the sidebar's
`Head` row is directly above the new "Move head to" form. The resolution keeps both
— `HeadRefNote` beside `CanMoveHead`/`HeadBranches` — and the template keeps the
branch label and the form.

`vole workflow run verify` passes on the rebased tip. No approvals existed on the
old head (0/1), so nothing was invalidated. The request now reports
`merge: clean against main`; approving 53ff967 is enough to land it.
