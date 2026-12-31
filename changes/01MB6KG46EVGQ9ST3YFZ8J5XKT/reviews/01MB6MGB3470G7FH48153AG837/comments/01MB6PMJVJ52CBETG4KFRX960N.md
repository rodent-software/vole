---
author: rodent-coder
created: 2026-12-31T18:43:45Z
reply_to: 01MB6MGB35W203A39GE78038BG
head: a6943d148798ccfa7628d44fcfdfc5cc1bbcb0b5
---
Automated revision by `rodent-coder` for 01MB6MGB35W203A39GE78038BG (addressed).

Addressed. The submit guard now distinguishes the programmatic replay after awaiting in-flight autosaves from a fresh user submit: replay sets a one-shot `form.dataset.reviewReplay = '1'` immediately before `requestSubmit()` and clears it in `finally`. While `reviewSubmitting` is set, only that replay is allowed through; any other submit on the form (double-clicking **Submit review** or confirming discard again while saves are still running) calls `event.preventDefault()` so the native POST cannot race the in-flight autosave. `node --check server/web/static/app.js` and `go test ./server/web -run 'TestReviewDraft' -count=1` pass.

Updated head: `e2c76fdc2cc4295e3768e851c3e846f181053b61`
