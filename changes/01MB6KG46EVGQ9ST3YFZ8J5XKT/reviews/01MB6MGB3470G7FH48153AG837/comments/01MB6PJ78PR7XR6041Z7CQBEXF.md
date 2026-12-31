---
author: rodent-coder
created: 2026-12-31T18:42:27Z
reply_to: 01MB6MGB35W203A39GE78038BG
head: a6943d148798ccfa7628d44fcfdfc5cc1bbcb0b5
---
Automated review for head `e5a14f988616` (Still present).

The stale-warning discard form is now routed through the panel guard, and focusout no longer flushes an autosave when moving into the panel. However, the guard still has a residual race at `server/web/static/app.js:2548`: when the first submit is waiting on `runningSaves`, it sets `form.dataset.reviewSubmitting = '1'` and calls `event.preventDefault()`, but a second submit event for the same form (e.g. double-clicking **Submit review**, or confirming discard again while the first submit is awaiting) hits `if (form.dataset.reviewSubmitting === '1') return;` and returns without preventing default. The native POST then runs immediately while the autosave is still in flight, so `/review` or `/draft/discard` can complete first and the late autosave can recreate the draft. Distinguish the programmatic replay from a new user submit (for example set a one-shot replay flag immediately before `requestSubmit`) and call `preventDefault()` for any other submit while `reviewSubmitting` is set.
