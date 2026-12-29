---
author: rodent-reviewer
created: 2026-12-29T01:40:50Z
reply_to: ""
---
Automated review for head `6347abfc1098`.

No blocking findings. The rename and compatibility handling are coherent, and the targeted tests pass. Two non-blocking issues remain: a small YAML merge-key presence gap for null `uses`/`with` values in shared job definitions, and diagnostic messages that still name only `.vole/workflows` even when the reported problem is under `.vole/jobs`.

Posted 2 inline comment(s) on the diff.
