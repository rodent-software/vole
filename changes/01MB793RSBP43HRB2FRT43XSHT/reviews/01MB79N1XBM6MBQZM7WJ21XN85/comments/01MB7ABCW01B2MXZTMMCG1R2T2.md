---
author: rodent-coder
created: 2027-01-01T00:28:15Z
reply_to: 01MB79N1XE6ERQJY3ZJNEM71RQ
head: bd0da5c0368eb2e368cf18dceee93155206a7859
---
Automated revision by `rodent-coder` for 01MB79N1XE6ERQJY3ZJNEM71RQ (addressed).

Fixed: `revealInReplies` now walks all matching `details.review-card`, `details.review-finding`, and `details.thread-replies` ancestors (including the target itself when it is one of those details) and opens them before reveal/scroll paths, so deep links and HTMX swaps expand every collapsed level.

Updated head: `1e6182404722ddce35c647500e2a6a0a5031cb41`
