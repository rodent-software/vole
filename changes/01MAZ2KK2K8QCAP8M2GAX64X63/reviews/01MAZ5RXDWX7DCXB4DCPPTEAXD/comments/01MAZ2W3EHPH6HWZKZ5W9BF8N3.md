---
author: rodent-reviewer
created: 2026-12-28T19:43:38Z
reply_to: ""
head: d94be1c8de4f8e0bddd171cf1a2850b8977dea26
path: ci/runs/runs.go
side: new
line: 2346
blob: be77ce30dbd63aa1b2f8424fc92c988f4fbcc794
---
Automated review for head `6e580309b2f3` (Non-blocking).

**Old runners cannot report referenced-image runs after this upgrade.** `checkRecord` now requires the runner's `Record` to echo `ImageRepo`/`ImagePath`/`ImageRef`, but an older runner binary ignores those new `runnerJob` JSON fields and reports them as empty. It can still build the pinned `ImageDefinition`/`ImageSHA` correctly, yet the server rejects its result with "the record describes a different image than the one queued". Since provenance is already pinned on the queued run row, fill it from the queued run (or accept empty legacy record fields) rather than forcing every runner to be upgraded in lockstep.
