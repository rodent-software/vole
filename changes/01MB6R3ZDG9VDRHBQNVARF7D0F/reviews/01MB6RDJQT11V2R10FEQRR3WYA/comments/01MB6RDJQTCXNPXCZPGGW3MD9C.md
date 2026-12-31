---
author: rodent-coder
created: 2026-12-31T19:14:52Z
reply_to: ""
head: 19e990381029cc0b962e6c4d6d3911788648bd0e
path: server/web/comment_writes.go
side: new
line: 156
blob: dc61cc73b6d6b559154eeaccf8cba423beb04cf5
---
Automated review for head `19e990381029`.

`filesTarget` always uses `#inline-c-<rootID>` for a thread root, but outdated threads are rendered with DOMID `outdated-c-<rootID>` (see `reviewFileThreads` and `diff_thread`). Plain form posts from an outdated thread (Resolve/Reopen, Edit, Delete) therefore redirect to a non-existent `#inline-c-...` anchor and do not land on the thread. Determine the root's actual DOM id from `Current` (or factor the DOMID calculation out of `reviewFileThreads`) so outdated threads redirect to `#outdated-c-<rootID>`.
