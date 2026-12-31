---
author: rodent-reviewer
created: 2026-12-28T23:47:12Z
reply_to: ""
head: 284c8d022376a2609fc611fe6b903b83272f57c5
path: forge/landing/gate.go
side: new
line: 283
blob: e7033ef58510b0e208001cb75a9c0f63a375baaf
---
Automated review for head `284c8d022376` (Non-blocking).

This treats every `CallError` as `its reusable workflow could not be resolved`, but `validateResolvedWorkflow` and `propagateImageErrorsSkipping` also store workflow-wide `pages:`/named-artifact conflicts and dependency-skip messages in `CallError` for ordinary jobs. For example, a local job skipped because a called job duplicates its `pages:` declaration is reported as a reusable-workflow resolution failure. The gate still blocks correctly as a non-wait gap, but the refusal message is misleading; consider keeping a distinct reason/kind or wording the gap generically around `SkipError()`.
