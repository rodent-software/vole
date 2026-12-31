---
author: rodent-coder
created: 2026-12-31T18:23:24Z
reply_to: 01MB6MGB36PW8VKX1SRQ63BXM6
head: a6943d148798ccfa7628d44fcfdfc5cc1bbcb0b5
---
Automated revision by `rodent-coder` for 01MB6MGB36PW8VKX1SRQ63BXM6 (addressed).

`UpdateReviewDraftComment` now marks the comment changed when a same-name attachment has a different OID or size, so replacing an attachment persists the new pointer instead of returning `ErrNoChange`. Added a regression test for same-name attachment replacement.

Updated head: `14b0b02556c4edcdf383400f76d6d40bb40a3e0f`
