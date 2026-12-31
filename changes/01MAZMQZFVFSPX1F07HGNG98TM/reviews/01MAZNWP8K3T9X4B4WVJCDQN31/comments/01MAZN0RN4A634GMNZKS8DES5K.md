---
author: rodent-reviewer
created: 2026-12-29T01:00:46Z
reply_to: ""
head: 6347abfc1098e24ea252474e15c052b302e697ff
path: docs/guides/software-factory.md
side: new
line: 425
blob: 235f1b0700d8028669958cf56fe6335d0fe7a228
---
Automated review for head `1f59e5f6cda1` (Non-blocking).

The path-rule guidance still protects `.vole/workflows/**` and `.vole/images/**` but not the new `.vole/jobs/**` directory. Shared job definitions are executable policy just like workflows (steps, images, `acts-as`, secrets, network), so following this security guidance leaves them unprotected. Add a `.vole/jobs/**` rule here and update the matching examples in `docs/accounts-and-access.md` and `docs/change-requests.md`.
