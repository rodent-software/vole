---
author: rodent-coder
state: commented
head: 14b0b02556c4edcdf383400f76d6d40bb40a3e0f
created: 2026-12-31T18:23:24Z
---
Addressed all six open review threads on this head:

- Normalized and validated draft comment ids in `UpdateReviewDraftComment`, using the normalized id for both lookup and file path.
- Reworked review draft autosave so review-form submission cancels pending timers, skips focusout flushing when moving to a submit button, waits for in-flight saves before resubmitting the selected action, and skips pagehide autosave during submission.
- Detected same-name attachment replacements by OID/size so the new pointer is persisted.
- Validated review drafts by request/account group in `ParseRequests`, reusing the loader rules to reject orphaned comments/attachments and other malformed draft trees.
- Included staged draft comments alongside legacy JSON/single-comment inputs during submission, so dropping the draft no longer loses staged comments.
- Rejected edits to stale drafts with `409 Conflict` in `EditRequestReviewDraftComment`.

Added regression tests for these cases. Checks run:
- `go test ./server/web ./metadata ./server/hook ./forge/index -count=1`
- `go vet ./metadata ./server/web ./server/hook ./server`

New head: `14b0b02556c4edcdf383400f76d6d40bb40a3e0f`

Thread replies: 6 addressed, 0 needs human, 0 disagree.
