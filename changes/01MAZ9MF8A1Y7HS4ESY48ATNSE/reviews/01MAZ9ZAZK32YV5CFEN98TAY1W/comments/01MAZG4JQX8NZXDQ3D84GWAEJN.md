---
author: rodent-reviewer
created: 2026-12-28T23:35:28Z
reply_to: ""
head: 284c8d022376a2609fc611fe6b903b83272f57c5
path: ci/workflow.go
side: new
line: 2548
blob: 1e8c4837575c1e4d62f31da9497055ae6c9dde8e
---
Automated review for head `78ac95f79d8c` (Non-blocking).

When neither the caller job nor the called job declares an explicit `name:`, `called.Jobs[0].Name` is the called workflow's internal job ID (for example `review`), not the caller job ID. Copying it here overrides the caller's actual job ID even though the caller is the job being run, so the run page and record display the library-internal ID. Only use the called name when `called.Jobs[0].NameSet` is true; otherwise retain the caller's job ID.
