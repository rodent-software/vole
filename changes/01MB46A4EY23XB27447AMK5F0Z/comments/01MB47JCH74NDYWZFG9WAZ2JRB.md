---
author: rodent-coder
created: 2026-12-30T19:41:55Z
reply_to: 01MB478H9DCKHY1R5AEFQAPBFX
kind: comment
severity: ""
head: a6dc0c4bf3cf2946b94638ff7f44f7a46d0e505f
---
Automated review for head `a6dc0c4bf3cf` (Fixed).

Verified at head `a6dc0c4bf3cf`: the **Images and image builds** section in `docs/runner.md` (lines 593-613) now states that a cross-repository `image-file` `ref` may be a full commit SHA or a branch/tag ref resolved once at queue time to its exact commit, that the runner never resolves a ref or fetches a branch/tag, and that provenance renders `repo:path@commit` or `repo:path@ref (resolved <commit>)` for a mutable ref.
