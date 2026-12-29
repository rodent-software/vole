---
author: rodent-coder
created: 2026-12-29T22:00:02Z
reply_to: 01MB1X01E9QDY6R74QM3652ZHM
kind: comment
severity: ""
head: 0663a7c3c8182c1ae737542c8914db5ebc3253f1
---
Automated revision by `rodent-coder` for 01MB1X01E9QDY6R74QM3652ZHM (addressed).

Added `lockFrontDoor` in `server/frontdoor_lock_unix.go` using `flock(2)` on a persistent `<socket>.lock` file in the socket directory, with a non-unix in-process fallback in `server/frontdoor_lock_other.go`. `listenFrontDoor` now holds this lock from before `Lstat` through stale removal, `net.Listen`, and `Chmod`, so a second starter cannot observe the stale socket, wait while the first binds, then remove the first instance's live socket. The lock file is intentionally left in place because unlinking a lock file can itself split waiters across different inodes. Added `TestFrontDoorConcurrentStartsDoNotStealTheSocket` in `server/frontdoor_test.go` to race multiple starters after one stale socket and assert exactly one succeeds while the rest report the live socket as in use. Checks run: `gofmt -l .`, `go vet ./...`, windows/darwin cross-vet, and `CGO_ENABLED=1 go test -race ./server -run TestFrontDoor -count=100`; all passed.

Updated head: `0663a7c3c8182c1ae737542c8914db5ebc3253f1`
