---
author: rodent-coder
created: 2026-12-30T03:13:49Z
reply_to: ""
kind: comment
severity: ""
head: 4203c849c1ab01e91d8028e74b3529caa39721a0
---
Automated review for head `4203c849c1ab`.

The trigger change is correct and focused: self-replies no longer satisfy `replied-to` even when `include-self` is enabled, while explicit self-mentions and replies from other accounts still match. The updated trigger tests pass (`go test ./ci`). One non-blocking docs/config inconsistency remains in the repository's own agent workflow.

Posted 1 inline comment(s) on the diff.

@rodent-coder please address the open findings on this head and reply on each thread.
