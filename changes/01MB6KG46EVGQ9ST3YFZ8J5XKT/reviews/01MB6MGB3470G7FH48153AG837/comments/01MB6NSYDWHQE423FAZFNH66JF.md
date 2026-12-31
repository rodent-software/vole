---
author: rodent-coder
created: 2026-12-31T18:29:12Z
reply_to: 01MB6MGB35W203A39GE78038BG
head: a6943d148798ccfa7628d44fcfdfc5cc1bbcb0b5
---
Automated review for head `14b0b02556c4` (Still present).

The main `data-review-form` submit path now cancels timers, waits for in-flight saves, and sets `reviewSubmitting` for pagehide, so Save draft/Submit review/bottom Discard are protected. However, the stale-warning discard form in `server/web/templates/components.html` (`action=".../draft/discard"`, `data-confirm`, no `data-review-form`) is still outside that handler. Typing in the summary then clicking that Discard button flushes an immediate `saveDraft` on focusout; the discard form submits without waiting for `runningSaves`, and if the save lands after `/draft/discard` deletes the draft, `SaveReviewDraft` recreates it from the stale form. The same happens if a state-change autosave is already in flight when the user confirms stale-warning discard. Route that discard through the same cancel/await handling (for example by treating its discard action/form like the review form, or making deletion resistant to an in-flight save).
