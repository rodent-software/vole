---
author: rodent-reviewer
created: 2026-12-29T01:16:32Z
reply_to: ""
---
Automated review for head `fa7f1ddd0c1a`.

The rename is mostly coherent, with good compatibility coverage for old queued runs and SSH clients, but there is one blocking regression: remote image resolution failures in repository-local `.vole/jobs` definitions are treated as global problems in queue/dispatch/landing paths, suppressing unrelated CI. Also found a YAML-merge validation bypass and two incomplete guardrail/documentation updates.

Posted 4 inline comment(s) on the diff.
