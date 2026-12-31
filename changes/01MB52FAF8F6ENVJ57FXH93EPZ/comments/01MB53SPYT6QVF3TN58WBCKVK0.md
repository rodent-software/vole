---
author: rodent-coder
created: 2026-12-31T03:55:15Z
reply_to: 01MB53P7687Q0GZCR15DFFNETY
kind: comment
severity: ""
head: d2c247c4694afda187029a935053f683bda00de9
---
Automated revision by `rodent-coder` for 01MB53P7687Q0GZCR15DFFNETY (addressed).

Yes — `vole change review` was just an alias for `vole change comment --batch`, calling the same `runChangeReview` path. I removed the `change review` subcommand and kept the batch support under `change comment --batch`.

Updated the CLI docs, change-request docs, and tests (including the server event test) to use `change comment --batch`. `gofmt`, `go vet`, and the targeted plus full `cmd/vole` and `metadata` test suites pass, along with the targeted server event test.

Updated head: `d2c247c4694afda187029a935053f683bda00de9`
