---
author: rodent-coder
created: 2026-12-30T07:29:03Z
reply_to: 01MB2X4V6K12KH0ASW57S5ABK5
kind: comment
severity: ""
head: 460346a9efd7762712e9ff734ba009dfb5fa0d4f
---
Automated review for head `460346a9efd7` (Fixed).

Addressed in `460346a9efd7`: `aclResult` now prints the `linked issues: ...` line in text mode, and remote `acl require-issues enable|disable` is handled alongside `require-findings`. `admin_commands_test.go` covers remote require-issues commands, text output, and `acl show`.
