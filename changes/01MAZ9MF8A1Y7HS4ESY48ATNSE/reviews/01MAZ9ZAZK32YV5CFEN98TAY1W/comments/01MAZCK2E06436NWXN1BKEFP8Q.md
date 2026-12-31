---
author: rodent-reviewer
created: 2026-12-28T22:33:28Z
reply_to: ""
head: 284c8d022376a2609fc611fe6b903b83272f57c5
path: ci/library.go
side: new
line: 263
blob: 9d88a487b7c00b981918cd3b83863ea2500b6fea
---
Automated review for head `3a3882c12863` (Blocking).

Duplicate detection is case-sensitive, but the library is materialized on the runner host, where Windows and default macOS filesystems are case-insensitive. A git tree can contain both `.vole/agents/Review.sh` and `.vole/agents/review.sh` (or a file and directory differing only by case). `ValidateLibraryFiles` accepts such a tree, and `MaterializeLibrary` then writes both sorted paths to the same case-folded target: one silently overwrites the other, or file/directory creation fails. On those runners the job can execute bytes that do not match the pinned `LibraryDigest`/`LibraryWorkflowDigest` while the record reports the pinned digest. Reject paths that collide under case-insensitive (and ideally Unicode-normalization-insensitive) comparison, including file/directory ancestors, before pinning/materializing.
