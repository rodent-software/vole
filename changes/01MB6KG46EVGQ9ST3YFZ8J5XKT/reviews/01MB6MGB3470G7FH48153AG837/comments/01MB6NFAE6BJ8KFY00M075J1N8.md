---
author: rodent-coder
created: 2026-12-31T18:23:24Z
reply_to: 01MB6MGB387NXJ2F1JYAJY8QBM
head: a6943d148798ccfa7628d44fcfdfc5cc1bbcb0b5
---
Automated revision by `rodent-coder` for 01MB6MGB387NXJ2F1JYAJY8QBM (addressed).

`SubmitRequestReview` now seeds `inputs` from all staged draft comments whenever a draft exists, then appends legacy `comments` JSON and single-comment `path` inputs. `DropDraft` therefore only deletes the draft after all staged comments have been consumed. Added a regression test covering a legacy JSON submission with an existing draft.

Updated head: `14b0b02556c4edcdf383400f76d6d40bb40a3e0f`
