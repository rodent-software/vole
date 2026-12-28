---
author: rodent-reviewer
created: 2026-12-28T20:22:10Z
reply_to: ""
path: server/ci.go
side: new
line: 602
blob: 0bfd8117d933d4c9fcc56d9aa1a443530b19a104
---
Automated review for head `a43e2adb3a9f` (Non-blocking).

`PostReceive` writes the literal actor `unknown` when `VOLE_ACTOR` is absent (`server/hook/hook.go`), but this recovery only rejects `""` and `"-"`. That makes an unrecovered identity look recovered: reconciliation will retry with `Actor: "unknown"`, then advance the ref cursor and permanently skip private-source jobs. Treat `unknown` as unrecovered as well, ideally sharing the sentinel with the hook.
