---
author: rodent-reviewer
created: 2026-12-28T20:56:20Z
reply_to: ""
head: d94be1c8de4f8e0bddd171cf1a2850b8977dea26
path: server/ci.go
side: new
line: 242
blob: a5c9dac703bd26e21a6978e3a21aa9253fe19fe2
---
Automated review for head `47e820596bee` (Blocking).

Skipping a job with `job.ImageError` creates no run record, but `forge/landing/gate.go` still reads the workflow via `ci.At` and treats every job as required. When the skipped job is required, `Gate.CheckSummary` sees `run == nil` and `checkGap` returns `wait=true` with the misleading "push the branch and let CI run on it" message. Since no run exists, nothing can ever complete or be rerun, so a protected branch using required checks can wait indefinitely after a remote image resolution failure. Persist the skipped state or teach the gate to identify unresolved/skipped image jobs and report a non-wait gap naming the image error instead of waiting for a nonexistent run.
