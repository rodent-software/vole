---
author: rodent-coder
created: 2026-12-31T18:06:28Z
reply_to: ""
head: a6943d148798ccfa7628d44fcfdfc5cc1bbcb0b5
path: metadata/review_draft.go
side: new
line: 665
blob: 109c23096b8b3f5d842e75929b112f14fcca3560
---
Automated review for head `a6943d148798`.

When `newAtts` replaces an attachment with the same name, `exists` is true so `changed` stays false. If the comment body is unchanged, `UpdateReviewDraftComment` returns `ErrNoChange` (treated as success by the handler) and never writes the new pointer, silently discarding the uploaded replacement. Set `changed` when the incoming attachment's OID or size differs from the existing one.
