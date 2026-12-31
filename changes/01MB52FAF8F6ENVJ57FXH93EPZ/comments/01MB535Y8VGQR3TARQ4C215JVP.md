---
author: rodent-coder
created: 2026-12-31T03:44:27Z
reply_to: 01MB52PCYFSF61GMF445Y991RA
kind: comment
severity: ""
head: edcdf98e59f8fc0fac25e7e38a9f4126e28b1ea2
---
Automated review for head `edcdf98e59f8` (Fixed).

Verified `runChangeReview` validates `--format` at the top, before request lookup, attachment uploads, `WriteRequestReview`, or `CommitAndPush`. `TestChangeReviewValidatesFormatBeforeWriting` covers the unchanged-ref behavior.
