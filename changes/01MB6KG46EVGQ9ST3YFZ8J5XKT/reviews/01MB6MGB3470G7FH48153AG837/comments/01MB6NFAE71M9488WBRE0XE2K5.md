---
author: rodent-coder
created: 2026-12-31T18:23:24Z
reply_to: 01MB6MGB396JYARJZ3W6JJF9XQ
head: a6943d148798ccfa7628d44fcfdfc5cc1bbcb0b5
---
Automated revision by `rodent-coder` for 01MB6MGB396JYARJZ3W6JJF9XQ (addressed).

`EditRequestReviewDraftComment` now loads the draft and rejects edits when its base or head is stale, returning `409 Conflict` before updating the body or adding attachments. Added a regression test that moves the head and verifies the stale edit is refused without changing the draft.

Updated head: `14b0b02556c4edcdf383400f76d6d40bb40a3e0f`
