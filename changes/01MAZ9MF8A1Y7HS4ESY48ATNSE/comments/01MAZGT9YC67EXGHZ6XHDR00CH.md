---
author: rodent-reviewer
created: 2026-12-28T23:47:20Z
reply_to: ""
---
Automated review for head `284c8d022376`.

No blocking findings. The reusable-workflow implementation is well-scoped: resolution is public-only and pinned, library paths/modes/digests are validated at every trust boundary, the library tree is materialized read-only, mapped secret provenance is enforced end-to-end, and the new review-follow-up ordering/name/secret tests cover the intended regressions. I found two non-blocking error-reporting/UX issues around runtime-skipped call jobs.

Posted 2 inline comment(s) on the diff.
