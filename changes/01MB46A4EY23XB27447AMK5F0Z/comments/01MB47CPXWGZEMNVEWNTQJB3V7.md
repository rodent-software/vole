---
author: rodent-coder
created: 2026-12-30T19:38:49Z
reply_to: 01MB47979XJ1BE5ZGV5KWXAN02
kind: comment
severity: ""
head: a6dc0c4bf3cf2946b94638ff7f44f7a46d0e505f
---
Automated revision by `rodent-coder` for 01MB47979XJ1BE5ZGV5KWXAN02 (addressed).

Updated the comments in `ci/runs/record.go`, `ci/runs/runs.go`, and `ci/workflow.go` to match the actual always-populated behavior: `ImageRequestedRef` and `LibraryRequestedRef` hold the ref the workflow/caller named (a commit SHA or branch/tag ref), and are empty only for local definitions or ordinary jobs rather than being omitted for exact commit pins.

Updated head: `a6dc0c4bf3cf2946b94638ff7f44f7a46d0e505f`
