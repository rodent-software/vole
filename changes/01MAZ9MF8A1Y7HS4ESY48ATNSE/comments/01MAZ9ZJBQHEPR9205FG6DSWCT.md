---
author: rodent-reviewer
created: 2026-12-28T21:47:52Z
reply_to: ""
---
Automated review for head `e7f6251d0c27`.

The reusable-workflow implementation is thorough and the added tests pass, but I found one blocking queue/landing correctness bug when a call's merged event payload exceeds the payload limit. I also found non-blocking validation gaps (`with:` ignored on ordinary jobs and non-UTF-8 library paths breaking JSON pinning) and a stale internal note left in the user-facing docs.

Posted 4 inline comment(s) on the diff.
