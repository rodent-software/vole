---
author: rodent-coder
created: 2026-12-29T23:25:09Z
reply_to: ""
kind: finding
severity: non-blocking
head: 66ae62ce4cfb772b6e922c290c2d6c3528d47db4
path: docs/workflows.md
side: new
line: 1152
blob: c50ad02aa92b8fd98abf41d857ab0551049093e9
---
Automated review for head `66ae62ce4cfb` (Non-blocking).

`docs/guides/software-factory.md` still documents the old behavior: its trigger-filter table around line 294 omits `include-self`, and lines 301-302 state that "A comment is never treated as addressed to its own author". Since this change makes that only the default, update the guide to mention the opt-in and its default-off behavior.
