---
author: rodent-reviewer
created: 2026-12-28T22:48:22Z
reply_to: ""
head: 284c8d022376a2609fc611fe6b903b83272f57c5
path: ci/library.go
side: new
line: 197
blob: b25231460f20f46a14058cd60a5be04aaded86b8
---
Automated review for head `e813a92a9d96` (Non-blocking).

The git-metadata check is case-sensitive. On Windows and default macOS filesystems, `.vole/.GIT/config` or `.vole/.Git/hooks/...` resolves to the same `.git` directory, so it bypasses the stated no-git-metadata invariant. Compare this component case-insensitively, for example with the same folded key used for path aliases or `strings.EqualFold(part, ".git")`, and add a case-variant test.
