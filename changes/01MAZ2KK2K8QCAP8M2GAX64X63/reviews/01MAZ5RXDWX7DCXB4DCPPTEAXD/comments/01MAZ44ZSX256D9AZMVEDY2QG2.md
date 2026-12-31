---
author: rodent-reviewer
created: 2026-12-28T20:05:58Z
reply_to: ""
head: d94be1c8de4f8e0bddd171cf1a2850b8977dea26
path: server/ci.go
side: new
line: 506
blob: 60cf475358c89800ff8341d81899401aed34a70a
---
Automated review for head `a7119601e22c` (Non-blocking).

Reconciliation enqueues this event without an `Actor`, so if the post-receive spool entry was lost—the exact failure mode reconciliation is the safety net for—cross-repository images resolve anonymously. A maintainer push referencing a private source the pusher can read will then fail resolution and queue nothing for the private-source jobs, while the cursor is still advanced and those runs are permanently skipped. This also contradicts the documented "a push uses the pushing account" rule. Preserve the pushing identity for reconciliation (or do not advance the cursor when resolution failed because no actor was available).
