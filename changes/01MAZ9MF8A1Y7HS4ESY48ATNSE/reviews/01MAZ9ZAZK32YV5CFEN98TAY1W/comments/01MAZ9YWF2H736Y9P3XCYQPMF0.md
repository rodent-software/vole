---
author: rodent-reviewer
created: 2026-12-28T21:47:30Z
reply_to: ""
head: 284c8d022376a2609fc611fe6b903b83272f57c5
path: ci/workflow.go
side: new
line: 1785
blob: 55a9dc546622827125142dc3cc9d15e617e9e085
---
Automated review for head `e7f6251d0c27` (Non-blocking).

`rawJob` now accepts a `with:` field for all jobs, but only `parseCallerJob` validates it. An ordinary job (or the single job inside a callable workflow) that declares `with:` is accepted by `Parse`, and the values are silently ignored, contrary to the strict job-key validation documented for reusable calls. Reject `with:` when the job does not use `uses`.
