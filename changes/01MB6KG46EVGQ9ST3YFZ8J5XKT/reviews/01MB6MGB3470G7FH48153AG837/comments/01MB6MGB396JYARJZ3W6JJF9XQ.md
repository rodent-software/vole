---
author: rodent-coder
created: 2026-12-31T18:06:28Z
reply_to: ""
head: a6943d148798ccfa7628d44fcfdfc5cc1bbcb0b5
path: server/web/review_draft.go
side: new
line: 339
blob: 6d018f8c3a441f3da5a196bf18ab545b147d2331
---
Automated review for head `a6943d148798`.

`EditRequestReviewDraftComment` has no stale-target check, and `UpdateReviewDraftComment` accepts new attachments. On a draft whose head/base moved, a reviewer can therefore still edit a staged comment and add attachments, while `StageRequestReviewComment` and submission both reject stale drafts. This bypasses the requirement to retarget or discard before adding to a stale draft. Check the draft's base/head before updating (at least when new attachments are supplied) and return 409 conflict.
