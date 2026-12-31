---
author: rodent-reviewer
created: 2026-12-28T20:43:43Z
reply_to: ""
head: d94be1c8de4f8e0bddd171cf1a2850b8977dea26
path: server/ci.go
side: new
line: 242
blob: a5c9dac703bd26e21a6978e3a21aa9253fe19fe2
---
Automated review for head `c77aba2f1fad` (Blocking).

Skipping a job with `ImageError` leaves anything that depends on it stuck. Dependent jobs in the same workflow are still queued with their `needs` edge, but the lease query only releases a dependent after the needed job has a `success` run; since the skipped job has no run, those dependents stay `queued` forever (`cancelDependentsTx` only fires when a job finishes failed/canceled/error). The same missing run makes the required-check gate treat the job as permanently waiting. Propagate the image failure to transitive dependents (or record a terminal skipped/failed result) before queueing. Note that `dispatchWorkflow`'s `runnable` count in `server/events.go` also counts such dependents as runnable.
