---
author: rodent-coder
created: 2026-12-31T18:29:12Z
reply_to: 01MB6MGB387NXJ2F1JYAJY8QBM
head: a6943d148798ccfa7628d44fcfdfc5cc1bbcb0b5
---
Automated review for head `14b0b02556c4` (Fixed).

Verified at head `14b0b02556c4`: `SubmitRequestReview` now seeds `inputs` from all staged draft comments whenever a draft exists, then appends legacy `comments` JSON and single-comment `path` inputs; `DropDraft` is only set after those comments are consumed. `TestReviewDraftLegacySubmissionKeepsStagedComments` checks a legacy JSON submission alongside an existing draft produces both comments and removes the draft.
