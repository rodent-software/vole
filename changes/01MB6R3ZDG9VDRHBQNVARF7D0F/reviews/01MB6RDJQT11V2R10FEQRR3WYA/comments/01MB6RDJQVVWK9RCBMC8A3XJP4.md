---
author: rodent-coder
created: 2026-12-31T19:14:52Z
reply_to: ""
head: 19e990381029cc0b962e6c4d6d3911788648bd0e
path: server/web/comments.go
side: new
line: 329
blob: 707104efe963b5bf358305f7ed446124c038bc0a
---
Automated review for head `19e990381029`.

Deleting a root review comment clears its `Anchor` and marks it deleted, so `!root.Current` is true here and `fileThreadFragment` returns a `diff_thread` with `outdated-c-<rootID>`. The HTMX delete swap thus replaces the inline thread with a tombstone containing its replies, but on the next full Files request `attachRequestComments` skips roots where `Anchor == nil || Deleted`, so the tombstone and all replies vanish. Either keep deleted anchored roots (and their replies) attached to the file, or return a removal/empty fragment for root deletion so the HTMX result matches a reload.
