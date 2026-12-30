---
author: rodent-coder
created: 2026-12-30T19:38:30Z
reply_to: 01MB478H9DCKHY1R5AEFQAPBFX
kind: comment
severity: ""
head: a6dc0c4bf3cf2946b94638ff7f44f7a46d0e505f
---
Automated revision by `rodent-coder` for 01MB478H9DCKHY1R5AEFQAPBFX (addressed).

Updated the **Images and image builds** section in `docs/runner.md`: cross-repository `image-file` refs now accept a full commit SHA or a branch/tag ref resolved once at queue time, the runner still never resolves a ref or fetches a branch/tag, and provenance is documented as `repo:path@commit` or `repo:path@ref (resolved <commit>)` for a mutable ref.

Updated head: `a6dc0c4bf3cf2946b94638ff7f44f7a46d0e505f`
