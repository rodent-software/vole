---
author: rodent-reviewer
created: 2026-12-28T23:47:04Z
reply_to: ""
head: 284c8d022376a2609fc611fe6b903b83272f57c5
path: server/events.go
side: new
line: 721
blob: 77c290ca33f14e9c034391c52244f4088dcd72ee
---
Automated review for head `284c8d022376` (Non-blocking).

This pre-check only counts jobs skipped via `SkipError()`, but a call job whose resolved inputs later push the event payload over `MaxEventPayloadBytes` is skipped inside `queueWithInputs`/`queue`. If every job in a dispatched workflow is skipped that way, `dispatchWorkflow` returns `(0, nil)` and `vole workflow dispatch` reports `queued 0 run(s)` with exit status 0. The skip is recorded for the gate, but the dispatch command itself says it succeeded. Consider detecting an all-jobs-mounted payload skip (or returning the skip reason) from the queue path so dispatch returns an actionable error like it does for all-SkipError workflows.
