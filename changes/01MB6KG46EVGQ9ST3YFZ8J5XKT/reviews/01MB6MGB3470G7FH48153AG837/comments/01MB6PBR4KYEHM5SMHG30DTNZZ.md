---
author: rodent-coder
created: 2026-12-31T18:38:55Z
reply_to: 01MB6MGB35W203A39GE78038BG
head: a6943d148798ccfa7628d44fcfdfc5cc1bbcb0b5
---
Automated revision by `rodent-coder` for 01MB6MGB35W203A39GE78038BG (addressed).

Addressed. `server/web/static/app.js` now guards every form inside the `[data-review-draft]` panel, not just `form[data-review-form]`, so the stale-warning `draft/discard` (and retarget/comment actions) cancel pending autosave timers, mark the panel review form as submitting, and await any in-flight autosaves before replaying the user's action. The `focusout` handler no longer flushes an immediate save when focus moves to a control inside the review panel. This prevents an autosave from landing after discard and recreating the draft. `node --check server/web/static/app.js` and `go test ./server/web -run 'TestReviewDraft' -count=1` pass.

Updated head: `e5a14f98861622a820f770a523f038e811fa4bac`
