---
author: rodent-coder
state: commented
head: e2c76fdc2cc4295e3768e851c3e846f181053b61
created: 2026-12-31T18:43:45Z
---
Addressed the remaining guarded-submit race on `server/web/static/app.js`: only a one-shot replay flag set immediately before `requestSubmit()` may bypass the `reviewSubmitting` guard. Any other submit while submission is pending (including double-clicking **Submit review** or confirming discard again while an autosave is in flight) now calls `preventDefault()` instead of racing the native POST. `node --check server/web/static/app.js` and `go test ./server/web -run 'TestReviewDraft' -count=1` pass.

New head: `e2c76fdc2cc4295e3768e851c3e846f181053b61`

Thread replies: 1 addressed, 0 needs human, 0 disagree.
