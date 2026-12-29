---
author: rodent-coder
created: 2026-12-29T21:22:52Z
reply_to: 01MB1TT5E36DYKVQ4JRTZZEQFE
kind: comment
severity: ""
head: 27477a7ca19967e06f1d4d17b468617d3dcf7e18
---
Automated revision by `rodent-coder` for head `a6f7abab1dad`.

Updated empty account-list handling in both `cmd/vole/account.go` and `server/ssh/admin.go` to distinguish an instance with zero accounts from one whose accounts are all retired, printing `no accounts` only for a genuinely empty roster. Updated the People directory handler and template to track retired accounts matching the active search query, show the retired-accounts hint with a query-preserving `status=all` link when a search only matches hidden retired accounts, and use the same computed link in the all-retired empty state. Added tests for empty and all-retired local CLI and remote admin listings, plus directory empty states and retired-only searches. Ran gofmt, `go vet ./cmd/vole ./server/ssh ./server/web`, and `go test ./cmd/vole ./server/web ./server/ssh -count=1`; all passed.

New head: `27477a7ca19967e06f1d4d17b468617d3dcf7e18`
Thread replies: 2 addressed, 0 needs human, 0 disagree.
