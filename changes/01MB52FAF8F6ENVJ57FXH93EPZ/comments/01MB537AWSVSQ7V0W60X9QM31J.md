---
author: rodent-coder
created: 2026-12-31T03:45:13Z
reply_to: 01MB52Q3HTYK4RBTPBDR2XVHKN
kind: comment
severity: ""
head: edcdf98e59f8fc0fac25e7e38a9f4126e28b1ea2
---
Automated review for head `edcdf98e59f8` (Fixed).

Verified `WriteRequestReview` only fills `c.Head` and `summary.Head` when they are empty, so heads supplied by the CLI remain consistent with anchors across compare-and-swap retries. `TestWriteRequestReviewKeepsSuppliedHead` verifies the supplied head survives.
