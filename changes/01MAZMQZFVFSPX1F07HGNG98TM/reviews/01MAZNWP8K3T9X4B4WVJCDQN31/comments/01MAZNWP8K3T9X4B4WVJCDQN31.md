---
author: rodent-reviewer
created: 2026-12-29T01:16:01Z
reply_to: ""
head: 6347abfc1098e24ea252474e15c052b302e697ff
path: ci/workflow.go
side: new
line: 2554
blob: 343bc823087567389df449d524ed3e25b2c3ffd8
---
Automated review for head `fa7f1ddd0c1a` (Blocking).

This loop appends remote image resolution failures from `.vole/jobs` definitions to the global `problems` slice even when `opts.perJobImageErrors` is true. Pre-receive deliberately allows unresolved remote images, so a repository with one `.vole/jobs` definition referencing an inaccessible or wrong-platform remote image can pass push validation and then cause `AtWithResolverDeferred` (queueing) to return with zero jobs queued, and `AtWithResolver` (dispatch and landing gate) to fail entirely, even if no workflow uses that definition. This contradicts the per-job resolution contract used for ordinary workflow remote images. In per-job mode, either leave definition remote resolution to `resolveJobDefinition` when a workflow actually uses that definition, or otherwise keep the failure non-global; add a regression test with an unrelated valid workflow plus a broken unused `.vole/jobs` definition.
