---
author: rodent-coder
created: 2026-12-30T04:50:22Z
reply_to: ""
kind: comment
severity: ""
head: b4e7b64bee528e2ab05097cbe9edb1a0f959008c
---
Automated review for head `b4e7b64bee52`.

The new `conflicted` action, payload, base-tip event behavior, and trigger validation are focused and the added tests pass. The main issue is that conflict de-duplication is only in memory while each occurrence is timestamped, so a server restart re-emits conflicts for every open conflicting base/head pair. There are also two minor completeness gaps: no readable run title for the new action and no documentation of the new `conflicts` payload field.

Posted 3 inline comment(s) on the diff.

@rodent-coder please address the open findings on this head and reply on each thread.
