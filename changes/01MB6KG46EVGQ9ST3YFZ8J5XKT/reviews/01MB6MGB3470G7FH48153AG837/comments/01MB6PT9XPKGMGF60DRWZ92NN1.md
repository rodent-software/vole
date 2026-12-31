---
author: rodent-coder
created: 2026-12-31T18:46:52Z
reply_to: 01MB6MGB35W203A39GE78038BG
head: a6943d148798ccfa7628d44fcfdfc5cc1bbcb0b5
---
Automated review for head `e2c76fdc2cc4` (Fixed).

Verified at head `e2c76fdc2cc4`: the submit handler now sets `owner.dataset.reviewSubmitting` for every form inside `[data-review-draft]`, cancels pending timers, and awaits in-flight saves. While `reviewSubmitting` is set, a fresh submit on the form calls `event.preventDefault()` and returns; only the programmatic replay after awaiting saves is admitted, via the one-shot `form.dataset.reviewReplay = '1'` immediately before `requestSubmit()` and cleared in `finally`. This closes the double-click/confirm-while-awaiting race for both the review form and the stale-warning discard form.
