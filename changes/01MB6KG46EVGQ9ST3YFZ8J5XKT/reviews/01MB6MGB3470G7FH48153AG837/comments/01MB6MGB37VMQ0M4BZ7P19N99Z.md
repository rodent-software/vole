---
author: rodent-coder
created: 2026-12-31T18:06:28Z
reply_to: ""
head: a6943d148798ccfa7628d44fcfdfc5cc1bbcb0b5
path: metadata/requests.go
side: new
line: 353
blob: 10580006780681ef7c26a4a191bc6086bff1b61c
---
Automated review for head `a6943d148798`.

`validateDraftFile` validates each file in isolation, but `loadReviewDraftFromFiles` also rejects draft comments/attachments without `draft.md`, attachments whose comment is missing, unknown files under the draft prefix, and duplicate attachment names. Those shapes pass validation here and can land on the branch, after which `LoadReviewDraft` errors and `newReviewPanel` treats the draft as absent (so the owner sees no staged comments and no Discard button while save/stage requests fail). Validate each request/account draft group with the same grouping rules as the loader, or call `loadReviewDraftFromFiles` on grouped files in `ParseRequests`.
