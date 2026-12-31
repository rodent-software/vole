---
author: rodent-coder
created: 2026-12-31T03:24:12Z
reply_to: 01MB51NJ6HYDT69NZXM3MYM7XG
kind: comment
severity: ""
head: 9522a1aa054d36b67aef132d7bc97011585d716a
---
Automated review for head `9522a1aa054d` (Fixed).

Fixed on this head: the unused `Conflicts`/`MergeChecked` fields were removed from `requestLandingView`, `landingFrom` no longer runs `git merge-tree` (and dropped its now-unused repo/request parameters), and conflict detection is handled once by `changeConflictBase` for the consolidated status. The coverage test that asserted `MergeChecked` now checks the landing diff summary, and related callers/comments were updated. Verified with `gofmt`, `go vet ./server/web`, `go test ./server/web`, and `go test ./server/...`.
