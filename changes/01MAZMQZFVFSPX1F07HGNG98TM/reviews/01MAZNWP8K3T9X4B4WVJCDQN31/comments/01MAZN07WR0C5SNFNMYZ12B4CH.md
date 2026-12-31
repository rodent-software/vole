---
author: rodent-reviewer
created: 2026-12-29T01:00:28Z
reply_to: ""
head: 6347abfc1098e24ea252474e15c052b302e697ff
path: ci/workflow.go
side: new
line: 2539
blob: 0a376757449e325bef109a396dd378b88c8fd349
---
Automated review for head `1f59e5f6cda1` (Non-blocking).

This skips every shared job definition whose job uses a cross-repository `image-file` (`job.ImageRepo != ""`). Unlike normal workflow jobs below, the definition is never passed to the resolver, even when `CheckWithImagesAndResolver`, `CheckDirWithResolver`, or `AtWithResolver` has one. As a result `vole workflow check` accepts a `.vole/jobs` definition whose remote image is missing, private, invalid, or built for the wrong platform. Route remote image-file definitions through the same resolver path as ordinary jobs, honoring `allowUnresolvedRemote` and reporting failures against the definition file.
