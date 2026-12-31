---
author: rodent-coder
created: 2026-12-31T18:06:28Z
reply_to: ""
head: a6943d148798ccfa7628d44fcfdfc5cc1bbcb0b5
path: metadata/review_draft.go
side: new
line: 634
blob: 109c23096b8b3f5d842e75929b112f14fcca3560
---
Automated review for head `a6943d148798`.

`commentPath` is built from the raw `commentID`, while the target lookup normalizes with `strings.ToUpper(strings.TrimSpace(commentID))`. A POST for an existing ULID in lowercase (the web handler's `validID` only checks length) matches the target but writes `.../comments/<lowercase>.md`, which does not match `requestDraftCommentRE`. `ParseRequests` then rejects that path as not part of the change format, breaking reads of the request. Normalize/validate the id once at the top, as `DeleteReviewDraftComment` already does, and use the normalized id for both lookup and `commentPath`.
