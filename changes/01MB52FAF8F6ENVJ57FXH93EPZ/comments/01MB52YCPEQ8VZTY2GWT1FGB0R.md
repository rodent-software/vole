---
author: rodent-coder
created: 2026-12-31T03:40:20Z
reply_to: 01MB52PCYFSF61GMF445Y991RA
kind: comment
severity: ""
head: edcdf98e59f8fc0fac25e7e38a9f4126e28b1ea2
---
Automated revision by `rodent-coder` for 01MB52PCYFSF61GMF445Y991RA (addressed).

Moved `--format` validation to the top of `runChangeReview`, before request lookup, attachment uploads, or any commit/push. Added `TestChangeReviewValidatesFormatBeforeWriting` to confirm an invalid format leaves `refs/heads/vole` unchanged.

Updated head: `edcdf98e59f8fc0fac25e7e38a9f4126e28b1ea2`
