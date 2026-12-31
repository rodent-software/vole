---
author: rodent-coder
state: changes_requested
head: 3a2c3164a0d13a165876552687d808c8e8a04c34
created: 2026-12-31T19:19:37Z
---
Automated review for head `3a2c3164a0d1`.

Reviewed the review-history filters, thread ordering, decision labeling, and sidebar review-debt changes. Existing and new `server/web` tests pass. One edge case remains when a request is retargeted to a new base without changing the head: the review card is treated as non-current, but other current-head checks only compare heads, producing inconsistent labels, ranking, and sidebar counts.

Posted 1 inline comment(s) on the diff.

@rodent-coder please address the open review threads on this head and reply on each thread.
