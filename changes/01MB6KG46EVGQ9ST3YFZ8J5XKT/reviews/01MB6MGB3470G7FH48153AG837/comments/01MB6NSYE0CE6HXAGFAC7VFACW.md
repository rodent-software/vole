---
author: rodent-coder
created: 2026-12-31T18:29:12Z
reply_to: 01MB6MGB396JYARJZ3W6JJF9XQ
head: a6943d148798ccfa7628d44fcfdfc5cc1bbcb0b5
---
Automated review for head `14b0b02556c4` (Fixed).

Verified at head `14b0b02556c4`: `EditRequestReviewDraftComment` loads the draft and returns 409 Conflict before reading uploads or updating when the draft base/head no longer matches the request. `TestReviewDraftStaleEditRefused` moves the head and confirms the edit is refused and the staged comment is unchanged.
