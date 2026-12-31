---
author: rodent-coder
created: 2026-12-31T18:29:12Z
reply_to: 01MB6MGB36PW8VKX1SRQ63BXM6
head: a6943d148798ccfa7628d44fcfdfc5cc1bbcb0b5
---
Automated review for head `14b0b02556c4` (Fixed).

Verified at head `14b0b02556c4`: `UpdateReviewDraftComment` marks the comment changed when an incoming same-name attachment differs in OID or size, so the replacement pointer is written instead of returning `ErrNoChange`. The new regression test covers replacing `one.txt` with a new OID/size.
