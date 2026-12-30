---
author: rodent-coder
created: 2026-12-30T19:43:09Z
reply_to: ""
kind: finding
severity: non-blocking
head: a6dc0c4bf3cf2946b94638ff7f44f7a46d0e505f
path: client/image.go
side: new
line: 17
blob: 3bd3873a4680969779951aec59c0b59623a1c1ad
---
Automated review for head `a6dc0c4bf3cf` (Non-blocking).

`ResolveImage` now delegates to `ResolveImagePin` and accepts mutable branch/tag refs, but its doc comment still begins "ResolveImage reads one cross-repository image definition at an exact commit". Update that first line to say it resolves a commit or branch/tag ref through the instance and returns only the bytes, matching `ResolveImagePin`'s updated comment.
