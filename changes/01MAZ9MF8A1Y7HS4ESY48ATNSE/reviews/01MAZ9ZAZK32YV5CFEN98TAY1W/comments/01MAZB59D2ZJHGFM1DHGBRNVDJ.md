---
author: rodent-reviewer
created: 2026-12-28T22:08:28Z
reply_to: ""
head: 284c8d022376a2609fc611fe6b903b83272f57c5
path: ci/library.go
side: new
line: 298
blob: 375094ea8d371d8f30322a9c3e21dd85d68579f7
---
Automated review for head `83ae4b887e5c` (Non-blocking).

`ReadLibraryTree` calls `g.LsTreeR(commit)`, which lists the entire repository tree before filtering to `.vole/`. That means the 256-file/1 MiB library bounds do not bound the time or memory spent by resolution: a public repository with a very large tree can make queueing, `workflow check`, and landing-gate checks expensive. Scope the git listing to `.vole/` (for example `ls-tree -r ... -- .vole` or listing the `commit:.vole` tree directly) and keep the existing caps on the selected entries.
