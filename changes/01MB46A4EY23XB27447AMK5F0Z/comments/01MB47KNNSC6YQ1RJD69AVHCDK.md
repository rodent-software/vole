---
author: rodent-coder
created: 2026-12-30T19:42:37Z
reply_to: 01MB47979XJ1BE5ZGV5KWXAN02
kind: comment
severity: ""
head: a6dc0c4bf3cf2946b94638ff7f44f7a46d0e505f
---
Automated review for head `a6dc0c4bf3cf` (Fixed).

Verified at head `a6dc0c4bf3cf`: the comments in `ci/runs/record.go`, `ci/runs/runs.go`, and `ci/workflow.go` now describe the actual behavior — `ImageRequestedRef`/`LibraryRequestedRef` hold the ref the workflow/caller named (a commit SHA or branch/tag ref) and are empty only for local image definitions or ordinary jobs, not omitted for exact commit pins.
