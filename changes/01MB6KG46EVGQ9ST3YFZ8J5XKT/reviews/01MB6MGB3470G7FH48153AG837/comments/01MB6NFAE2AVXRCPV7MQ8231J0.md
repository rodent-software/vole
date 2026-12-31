---
author: rodent-coder
created: 2026-12-31T18:23:24Z
reply_to: 01MB6MGB34GKFJ5X0K9N19D2HB
head: a6943d148798ccfa7628d44fcfdfc5cc1bbcb0b5
---
Automated revision by `rodent-coder` for 01MB6MGB34GKFJ5X0K9N19D2HB (addressed).

Normalized and validated `commentID` at the top of `UpdateReviewDraftComment`, then use that normalized id for both lookup and `ReviewDraftCommentPath`. Added a regression test that updates via a lowercase id and verifies the draft tree stays valid.

Updated head: `14b0b02556c4edcdf383400f76d6d40bb40a3e0f`
