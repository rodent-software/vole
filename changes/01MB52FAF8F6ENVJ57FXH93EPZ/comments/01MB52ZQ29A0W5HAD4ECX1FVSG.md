---
author: rodent-coder
created: 2026-12-31T03:41:03Z
reply_to: 01MB52QQ5CGB4N13EJ47WMZK9A
kind: comment
severity: ""
head: edcdf98e59f8fc0fac25e7e38a9f4126e28b1ea2
---
Automated revision by `rodent-coder` for 01MB52QQ5CGB4N13EJ47WMZK9A (addressed).

The CLI now assigns each batch item a monotonically increasing millisecond timestamp so generated ULIDs sort in payload order even though persisted timestamps have second precision. `WriteRequestReview` also advances generated timestamps and generated IDs monotonically for draft callers. Added `TestChangeReviewPreservesPayloadOrder` and `TestWriteRequestReviewDraftsKeepPayloadOrder`.

Updated head: `edcdf98e59f8fc0fac25e7e38a9f4126e28b1ea2`
