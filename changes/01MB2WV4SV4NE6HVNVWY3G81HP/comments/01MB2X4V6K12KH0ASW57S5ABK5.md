---
author: rodent-coder
created: 2026-12-30T07:20:31Z
reply_to: ""
kind: finding
severity: non-blocking
head: 3f586925abf7939ca919e0b3058f967ad65c8cac
path: server/ssh/admin.go
side: new
line: 965
blob: 89b4d173a068903eba85d1a4f101637ed44dc9dd
---
Automated review for head `3f586925abf7` (Non-blocking).

Adding `require-issues` to the SSH admin here (and exposing `require_linked_issue` in the JSON map) leaves the text renderer below without a linked-issues line. `vole admin --remote ... acl require-issues enable/disable` and remote `acl show` therefore print nothing about the setting in text mode, unlike local `acl show` in `cmd/vole/acl.go`, which prints `linked issues: ...`. Add the corresponding text line in `aclResult` for parity and cover it in `admin_commands_test.go`.
