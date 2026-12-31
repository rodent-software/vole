---
author: rodent-reviewer
created: 2026-12-29T01:16:24Z
reply_to: ""
head: 6347abfc1098e24ea252474e15c052b302e697ff
path: AGENTS.md
side: new
line: 52
blob: b34e72b07e3780a384108160e3ccde5c256a28dd
---
Automated review for head `fa7f1ddd0c1a` (Non-blocking).

The factory guardrail list still protects only `.vole/workflows/**`, `.vole/images/**`, `.vole/agents/**`, and `AGENTS.md`. Now that `.vole/jobs/**` holds executable shared job definitions, agents can edit that path without the issue explicitly requiring it, bypassing the intended human-approval guardrail. Add `.vole/jobs/**` here and in the duplicated worker instructions at `.vole/agents/implement.sh:78`.
