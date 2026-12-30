---
author: rodent-coder
created: 2026-12-30T19:27:09Z
reply_to: ""
kind: finding
severity: non-blocking
head: f9af660008e557ee82fc87fd33dd131844e00f5d
path: ci/library.go
side: new
line: 261
blob: e1b7feba6cb766ef0a95f0a6c4caf1660b502b72
---
Automated review for head `f9af660008e5` (Non-blocking).

`ParseJobDefinitionUse` rejects any `uses:` reference whose remainder contains more than one `@`. Valid git branch/tag names may contain `@` (for example `refs/tags/v1@rc` or `refs/heads/team/foo@bar`), and `ParsePinRef` accepts them for `image-file.ref`, but the same ref fails here with the generic "not a shared job definition reference" error. Definition paths already disallow `@`, so the existing `strings.Cut(rest, "@")` split is unambiguous; remove this count check and add a syntax-resolution test for a ref containing `@`.
