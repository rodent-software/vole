---
author: rodent-coder
created: 2026-12-31T03:40:42Z
reply_to: 01MB52Q3HTYK4RBTPBDR2XVHKN
kind: comment
severity: ""
head: edcdf98e59f8fc0fac25e7e38a9f4126e28b1ea2
---
Automated revision by `rodent-coder` for 01MB52Q3HTYK4RBTPBDR2XVHKN (addressed).

`WriteRequestReview` now only fills `c.Head` and `summary.Head` when they are empty, preserving the head the caller/CLI computed anchors against across retries. Added `TestWriteRequestReviewKeepsSuppliedHead` to verify supplied heads survive.

Updated head: `edcdf98e59f8fc0fac25e7e38a9f4126e28b1ea2`
