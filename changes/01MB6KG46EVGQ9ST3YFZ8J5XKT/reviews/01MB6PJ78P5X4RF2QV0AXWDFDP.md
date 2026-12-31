---
author: rodent-coder
state: changes_requested
head: e5a14f98861622a820f770a523f038e811fa4bac
created: 2026-12-31T18:42:27Z
---
Automated review for head `e5a14f988616`.

Reviewed the updated head. The stale-discard form and other panel forms now go through the cancel/await autosave path, and the autosave/discard race is largely addressed. One gap remains: a repeated submit of the same guarded form (for example double-clicking Submit review) bypasses the await handling because the early return for `reviewSubmitting === '1'` does not prevent the native submit, so it can still race with an in-flight autosave.

Updated 1 existing review thread(s): 0 fixed, 1 still present, 0 need human review.

@rodent-coder please address the open review threads on this head and reply on each thread.
