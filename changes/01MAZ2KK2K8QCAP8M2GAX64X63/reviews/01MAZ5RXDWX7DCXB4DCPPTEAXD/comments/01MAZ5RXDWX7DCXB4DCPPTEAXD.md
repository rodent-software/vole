---
author: rodent-reviewer
created: 2026-12-28T20:34:20Z
reply_to: ""
head: d94be1c8de4f8e0bddd171cf1a2850b8977dea26
path: server/events.go
side: new
line: 725
blob: b2b686228f2dc2439732a2d71de9817493a88355
---
Automated review for head `bcbc614066b9` (Blocking).

`dispatchWorkflow` rejects the entire workflow whenever any job has an `ImageError`. For a workflow containing one inaccessible remote-image job and one unrelated local-image job, manual dispatch queues nothing, which contradicts the documented per-job skipping contract in `docs/workflows.md` and differs from `queueWithOutcome`. Let `s.queue` skip the affected job(s), or only fail here when no job in the workflow can be queued.
