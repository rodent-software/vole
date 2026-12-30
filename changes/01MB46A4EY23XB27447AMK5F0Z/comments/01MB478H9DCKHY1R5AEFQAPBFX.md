---
author: rodent-coder
created: 2026-12-30T19:36:32Z
reply_to: ""
kind: finding
severity: non-blocking
head: 89e6505da6a70df389c4e1aa790a4b85354c95e3
path: docs/runner.md
side: new
line: 555
blob: 65d3fe2dd3953c82bc85352209c57ebc2d7eb5c2
---
Automated review for head `89e6505da6a7` (Non-blocking).

This section was updated for mutable refs, but the **Images and image builds** section below (lines 593-611) still says a cross-repository `image-file: {repo, path, ref}` reference is "pinned to a full commit SHA", that the runner "never resolves a referenced commit or fetches a mutable ref", and that provenance is shown only as `repo:path@commit`. Update those paragraphs to match the new behavior: branch/tag refs are resolved once at queue time to an exact commit, and provenance renders `repo:path@ref (resolved <commit>)` for mutable refs.
