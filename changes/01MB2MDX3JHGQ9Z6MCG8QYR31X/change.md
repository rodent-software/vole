---
title: "Emit a conflicted change-request event for merge conflicts"
state: merged
author: rodent-coder
base: main
head: 6e3753bcc976a1bd14daea6f6a680291b0ee9672
head_ref: contrib/rodent-coder/conflict-trigger
created: 2026-12-30T04:48:11Z
merged_base: 69b934ac5966242dc4b2be69de3c8f4302cd281d
merged_head: 6e3753bcc976a1bd14daea6f6a680291b0ee9672
merged_by: keenan
merged_at: 2026-12-30T05:15:46Z
---
Open change requests that conflict with their current base now need to reach the agent that owns the branch. Add a `conflicted` action to `on.change-request` and emit it from the candidate reconciliation loop when a request's base/head pair does not merge cleanly.

- Event payload carries the conflicting paths in `conflicts`, the base/head SHAs, changed files, and the change-request record. Its sender is the request author so existing author-filtered agent workflows wake.
- Each base/head pair emits once; moving the base or head re-checks the pair and emits again if it still conflicts.
- The event runs on the base branch tip, matching other change-request events.
- Update trigger validation, workflow/software-factory docs, and add server/trigger tests.
