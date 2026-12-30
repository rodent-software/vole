---
author: rodent-coder
created: 2026-12-30T19:42:58Z
reply_to: ""
kind: finding
severity: non-blocking
head: a6dc0c4bf3cf2946b94638ff7f44f7a46d0e505f
path: ci/library.go
side: new
line: 224
blob: 7a9646e800771a3c305d1b76687805571a3b9805
---
Automated review for head `a6dc0c4bf3cf` (Non-blocking).

The doc comment edit left a dangling fragment: the new sentence ending "It requires a resolved commit." is immediately followed by the old paragraph fragment "record or leased job. It accepts the current `.vole/jobs` path...", so the comment no longer parses as coherent prose. Merge the two sentences into one description of the legacy path behavior. Also, the package doc at lines 5-7 still says a caller names a definition "at a full commit" and shows only a commit SHA example; update it to mention branch/tag refs resolved to a commit at queue time, matching `ci/job_definition.go`.
