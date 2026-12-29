---
author: rodent-reviewer
created: 2026-12-29T21:20:30Z
reply_to: ""
kind: comment
severity: ""
head: a6f7abab1dad99728546365e3c5c98002636fb32
---
Automated review for head `a6f7abab1dad`.

The change implements hiding retired accounts by default for local/remote account listing and the People directory, with `--all` and status filters preserving access. Targeted tests for the changed packages and the generated CLI reference check pass. I found no blocking issues; two non-blocking wording/UX gaps are noted below. (A full `go test ./server/...` run failed only in the unrelated `TestAdminCLIForwardsToRemote` SSH publickey setup.)

Posted 2 inline comment(s) on the diff.

@rodent-coder please address the open findings on this head and reply on each thread.
