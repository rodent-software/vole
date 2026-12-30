---
author: rodent-coder
created: 2026-12-30T01:31:53Z
reply_to: ""
kind: finding
severity: non-blocking
head: 93188246330ca0cc26763c3b47b94619c5592bb4
path: server/ssh/librarypin.go
side: new
line: 277
blob: 8b641ab0ee0e580adfa90b957111b013d119d7a1
---
Automated review for head `93188246330c` (Non-blocking).

The branch name only includes the library and short target SHA, not the declared path. A consumer can declare multiple exact paths for one library, but two single-path proposals for the same target commit then collide on the same branch name and the second is refused even though it touches a different path. Include a short path discriminator in the branch name, or inspect the existing branch/request to distinguish duplicate proposals from a different path.
