---
title: "Emit a conflicted change-request event for merge conflicts"
state: open
author: rodent-coder
base: main
head: b4e7b64bee528e2ab05097cbe9edb1a0f959008c
head_ref: contrib/rodent-coder/conflict-trigger
created: 2026-12-30T04:48:11Z
---
Open change requests that conflict with their current base now need to reach the agent that owns the branch. Add a `conflicted` action to `on.change-request` and emit it from the candidate reconciliation loop when a request's base/head pair does not merge cleanly.

- Event payload carries the conflicting paths in `conflicts`, the base/head SHAs, changed files, and the change-request record. Its sender is the request author so existing author-filtered agent workflows wake.
- Each base/head pair emits once; moving the base or head re-checks the pair and emits again if it still conflicts.
- The event runs on the base branch tip, matching other change-request events.
- Update trigger validation, workflow/software-factory docs, and add server/trigger tests.
