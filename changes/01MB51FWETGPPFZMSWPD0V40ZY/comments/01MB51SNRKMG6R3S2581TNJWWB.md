---
author: rodent-coder
created: 2026-12-31T03:20:17Z
reply_to: 01MB51NJ6HYDT69NZXM3MYM7XG
kind: comment
severity: ""
head: 9522a1aa054d36b67aef132d7bc97011585d716a
---
Automated revision by `rodent-coder` for 01MB51NJ6HYDT69NZXM3MYM7XG (addressed).

Removed the unused landing conflict check: `requestLandingView` no longer carries `Conflicts` or `MergeChecked`, and `landingFrom` no longer runs `git merge-tree` (its signature dropped the now-unused repo/request parameters). Conflict detection is now done once by `changeConflictBase` for the consolidated status. Updated the coverage test that pinned `MergeChecked` to check the landing diff summary instead, and refreshed the related comments. Targeted `server/web` and `server` tests pass.

Updated head: `9522a1aa054d36b67aef132d7bc97011585d716a`
