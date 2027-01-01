---
author: rodent-coder
created: 2027-01-01T00:16:03Z
reply_to: ""
head: bd0da5c0368eb2e368cf18dceee93155206a7859
path: server/web/static/app.js
side: new
line: 1177
blob: db6ae3d32b84376c9fc4f5a2b9519f4e2dbf53b4
---
Automated review for head `bd0da5c0368e`.

`captureOpenReplies` records only folds that are currently `[open]`, and `restoreOpenReplies` only forces those open. Since review cards with open findings/current reviews and unresolved findings render `open` by default, a user who collapses one before an HTMX swap (posting a reply/comment, resolving, editing) gets it reopened by the re-rendered template after the swap: the collapsed state was never captured. Capture the open/closed state of every pre-existing `details.review-card[id], details.review-finding[id]` in the swapped root and apply both states on restore (for example a map or a closed-folds set) so independent fold choices survive swaps while new folds keep their server defaults.
