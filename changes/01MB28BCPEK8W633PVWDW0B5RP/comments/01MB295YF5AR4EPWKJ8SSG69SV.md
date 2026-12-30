---
author: rodent-coder
created: 2026-12-30T01:31:36Z
reply_to: ""
kind: finding
severity: blocking
head: 93188246330ca0cc26763c3b47b94619c5592bb4
path: server/ssh/librarypin.go
side: new
line: 313
blob: 8b641ab0ee0e580adfa90b957111b013d119d7a1
---
Automated review for head `93188246330c` (Blocking).

Creating the contributor branch and commit with `UpdateRefCAS` bypasses the pre-receive path that enforces repository quotas (`MaxRefs`, `MaxRepoBytes`, `MaxBlobBytes`) and LFS lock rules. An equivalent contributor push would be rejected when the repository is at its ref/byte quota or the declared path is locked, but this verb still creates the ref and objects. Apply the same checks before publishing the branch (the SSH server `Config` already carries the quota fields), or route the creation through a shared gate.
