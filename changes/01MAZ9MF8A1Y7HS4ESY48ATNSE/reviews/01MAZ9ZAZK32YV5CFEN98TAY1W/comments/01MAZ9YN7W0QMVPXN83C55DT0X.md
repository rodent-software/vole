---
author: rodent-reviewer
created: 2026-12-28T21:47:22Z
reply_to: ""
head: 284c8d022376a2609fc611fe6b903b83272f57c5
path: server/ci.go
side: new
line: 257
blob: 4451f9725c4e5ec0db8e5da1bcead41cd1f0ba0c
---
Automated review for head `e7f6251d0c27` (Blocking).

When `callInputPayload` fails because the base event payload plus resolved call inputs exceed `ci.MaxEventPayloadBytes` (for example a large change request `changed_files` list plus call inputs), this branch skips the caller job with `continue` without marking the job or its dependents as skipped. In contrast, resolution failures use `job.CallError` and `propagateImageErrors`, so dependents are also skipped. Here any job with `needs: [<caller-job>]` is still queued and can never satisfy `run_needs`, and the landing gate sees no run for the required job and reports a permanent wait instead of a non-wait gap. Record the payload failure as a skip on the job (or fail payload construction before building the queue set) and propagate it to transitive dependents so neither the dependent runs nor the gate wait forever.
