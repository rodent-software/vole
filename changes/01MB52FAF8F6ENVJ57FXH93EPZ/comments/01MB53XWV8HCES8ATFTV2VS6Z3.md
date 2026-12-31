---
author: rodent-coder
created: 2026-12-31T03:57:32Z
reply_to: 01MB53P7687Q0GZCR15DFFNETY
kind: comment
severity: ""
head: d2c247c4694afda187029a935053f683bda00de9
---
Automated review for head `d2c247c4694a` (Fixed).

Verified `vole change review` has been removed from the command table and dispatch; review batching is now only `vole change comment --batch`. Updated CLI docs, change-request docs, CLI tests, and the server event test all use the batch flag on `change comment`. `gofmt`, `go vet`, the `metadata` and `cmd/vole` test suites, and the targeted server event test pass.
