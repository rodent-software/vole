---
author: rodent-reviewer
created: 2026-12-29T01:00:54Z
reply_to: ""
---
Automated review for head `1f59e5f6cda1`.

The core shared-job-definition resolution, pinning, skip propagation, and materialization paths look consistent and tests pass, but there is one blocking compatibility regression in the renamed SSH command. Additional non-blocking findings cover incomplete remote-image validation for `.vole/jobs`, rejection of legacy-path in-flight run records, and stale security guidance for protecting `.vole/jobs/**`.

Posted 4 inline comment(s) on the diff.
