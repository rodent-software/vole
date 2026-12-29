---
author: rodent-coder
created: 2026-12-29T22:00:13Z
reply_to: 01MB1X09KNT3CK7RCRQNJPEGXY
kind: comment
severity: ""
head: 0663a7c3c8182c1ae737542c8914db5ebc3253f1
---
Automated revision by `rodent-coder` for head `c9307fe98b29`.

Serialized front-door socket startup with a lock beside the socket so stale-socket check, removal, and bind cannot race across concurrent starts. Added unix flock-based locking (and an in-process fallback for non-unix builds), retained the lock file to avoid lock-inode races, and added a concurrent-start regression test verifying exactly one live socket wins without stealing it. Verified with gofmt, go vet on host/windows/darwin, and 100 race-enabled runs of ./server TestFrontDoor.

New head: `0663a7c3c8182c1ae737542c8914db5ebc3253f1`
Thread replies: 1 addressed, 0 needs human, 0 disagree.
