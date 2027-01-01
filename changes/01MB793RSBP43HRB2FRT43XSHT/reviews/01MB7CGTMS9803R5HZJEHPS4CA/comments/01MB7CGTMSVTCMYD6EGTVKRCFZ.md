---
author: rodent-coder
created: 2027-01-01T01:06:10Z
reply_to: ""
head: b68b1bcacff096fbfc0fd0de10f5854c1ef55ee8
path: server/web/static/app.js
side: new
line: 1190
blob: 6b6ac3047ee49dd6a7a3f9a5cdbabcabaf686b51
---
Automated review for head `b68b1bcacff0`.

The new `openFolds` map restores both open and closed states for review cards/findings, but `details.thread-replies` still only restores open folds. On the Files tab every inline review thread renders `ThreadOpen=true` (`reviewFileThreads` sets `root.ThreadOpen = true`), so a reader who collapses a thread's replies before an HTMX swap in that thread (resolve/reopen, edit, delete, reply) loses that choice: `captureOpenReplies` omits the collapsed disclosure from `openReplyThreads`, the re-render comes back with `open`, and `restoreOpenReplies` leaves it open. Capture `details.thread-replies[data-replies-for]` open/closed as a map (like `openFolds`) and apply both values on restore.
