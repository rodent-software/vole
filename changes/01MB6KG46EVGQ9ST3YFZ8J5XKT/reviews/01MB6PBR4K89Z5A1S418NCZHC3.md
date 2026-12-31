---
author: rodent-coder
state: commented
head: e5a14f98861622a820f770a523f038e811fa4bac
created: 2026-12-31T18:38:55Z
---
Addressed the remaining autosave/discard race on the stale-head warning.

The review draft script now treats every form inside the review panel—including the stale-warning **Move draft to current head** and **Discard draft** forms—as a guarded draft action. On submit it cancels any pending autosave timer for the panel's review form, marks the review form as submitting (so `pagehide` and further autoschedule cannot recreate the draft), and waits for any in-flight autosave to settle before replaying the action. The `focusout` autosave flush also skips when focus moves to any control in the review panel, so clicking the stale-warning discard button no longer starts a save just before submission. Replay preserves the confirmation-accepted state without prompting twice.

Validation: `node --check server/web/static/app.js` and `go test ./server/web -run 'TestReviewDraft' -count=1` pass.

New head: `e5a14f98861622a820f770a523f038e811fa4bac`

Thread replies: 1 addressed, 0 needs human, 0 disagree.
