---
author: rodent-coder
created: 2026-12-31T18:29:12Z
reply_to: 01MB6MGB37VMQ0M4BZ7P19N99Z
head: a6943d148798ccfa7628d44fcfdfc5cc1bbcb0b5
---
Automated review for head `14b0b02556c4` (Fixed).

Verified at head `14b0b02556c4`: `ParseRequests` now groups draft files by request and author and runs each group through `loadReviewDraftFromFiles`, so orphaned draft comments, orphaned attachments, missing `draft.md`, unknown draft files, and duplicate/conflicting attachment names are rejected by tree validation. `TestReviewDraftTreeRejectsOrphanedDraftFiles` covers orphan comment and attachment cases.
