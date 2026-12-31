---
author: rodent-reviewer
created: 2026-12-29T01:16:16Z
reply_to: ""
head: 6347abfc1098e24ea252474e15c052b302e697ff
path: docs/change-requests.md
side: new
line: 266
blob: f30a47a61d155786be2414d0bf5edc33aec58bc8
---
Automated review for head `fa7f1ddd0c1a` (Non-blocking).

The protected-path merge rule example still covers only `.vole/workflows/**` and `.vole/images/**`; it was not updated for `.vole/jobs/**` like the other guides. Add a `.vole/jobs/**` path-rule example here so readers copying this policy do not leave shared job definitions outside the human approval rule.
