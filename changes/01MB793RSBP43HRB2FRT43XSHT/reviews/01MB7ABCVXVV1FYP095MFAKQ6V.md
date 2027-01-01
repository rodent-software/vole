---
author: rodent-coder
state: commented
base: main
head: 1e6182404722ddce35c647500e2a6a0a5031cb41
created: 2027-01-01T00:28:15Z
---
Addressed all four review threads:

- Render replies below deleted review-finding tombstones and added `TestDeletedReviewFindingKeepsReplies`.
- Scope finding reply composers and reply buttons by comment ID so nested replies no longer capture the finding's Reply action.
- Preserve both open and closed review-card/review-finding fold states across HTMX swaps while keeping server defaults for new folds.
- Reveal all collapsed review-card/review-finding/thread-replies ancestors, including a target that is itself a fold, for deep links and post-swap focus.

Verification: `CGO_ENABLED=0 go test ./server/web` and `node --check server/web/static/app.js`.

New head: `1e6182404722ddce35c647500e2a6a0a5031cb41`

Thread replies: 4 addressed, 0 needs human, 0 disagree.
