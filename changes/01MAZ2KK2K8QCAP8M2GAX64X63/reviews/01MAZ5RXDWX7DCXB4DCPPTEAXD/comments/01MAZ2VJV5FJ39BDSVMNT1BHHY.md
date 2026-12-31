---
author: rodent-reviewer
created: 2026-12-28T19:43:21Z
reply_to: ""
head: d94be1c8de4f8e0bddd171cf1a2850b8977dea26
path: forge/images/resolver.go
side: new
line: 36
blob: a232a6d26f1e49579bbb9c3c44e4328ece9577d0
---
Automated review for head `6e580309b2f3` (Blocking).

**Existence oracle for private repositories.** This returns `repository %q does not exist` for a missing repository but `repository %q is not accessible` when the repository exists and access is denied. Existing SSH/HTTP paths deliberately mask unreadable repositories as missing (for example `server/ssh/server.go` refuses reads with "repository %q not found" and comments that private repository existence must not be confirmed). Because the new `vole-workflow-image` verb and `vole workflow check` are available to any authenticated account, users can probe private repository names. Return the same error text for missing and unreadable repositories after the access check.
