---
author: rodent-reviewer
created: 2026-12-28T23:35:19Z
reply_to: ""
head: 284c8d022376a2609fc611fe6b903b83272f57c5
path: ci/workflow.go
side: new
line: 2794
blob: 1e8c4837575c1e4d62f31da9497055ae6c9dde8e
---
Automated review for head `78ac95f79d8c` (Blocking).

`validateResolvedWorkflow` runs before `propagateImageErrors`, so jobs whose dependencies have unresolved references are still treated as runnable when claiming the `pages:` publisher or a named artifact. For example, if job B declares `pages:` and needs job A whose image resolution fails, and called job C also declares `pages:`, validation skips A but lets B claim `pages:` and marks C as conflicting; propagation then skips B because A was skipped, leaving no site publisher even though C was independent and runnable. Propagate resolution failures before validating workflow-wide invariants (or make validation consider transitive resolution skips).
