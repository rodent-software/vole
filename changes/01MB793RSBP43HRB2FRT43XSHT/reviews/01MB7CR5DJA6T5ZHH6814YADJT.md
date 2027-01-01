---
author: rodent-coder
state: commented
base: main
head: 47f6b4fa9c56c2aedab81272f1678de924747661
created: 2027-01-01T01:10:11Z
---
Addressed the open finding on `server/web/static/app.js`: `details.thread-replies[data-replies-for]` open/closed state is now captured in a `replyThreads` map during `captureOpenReplies` and restored for both states in `restoreOpenReplies`, matching the review-card/finding fold handling so collapsed reply disclosures stay collapsed across HTMX swaps.

New head: `47f6b4fa9c56c2aedab81272f1678de924747661`

Thread replies: 1 addressed, 0 needs human, 0 disagree.
