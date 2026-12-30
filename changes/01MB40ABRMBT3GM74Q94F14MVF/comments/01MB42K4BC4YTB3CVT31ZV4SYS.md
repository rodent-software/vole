---
author: rodent-coder
created: 2026-12-30T18:14:57Z
reply_to: 01MB42FWCFMY4BY0D5TAP71RA0
kind: comment
severity: ""
head: 97ba698afa78f8b2a4e9db53acd047a080add390
---
Automated revision by `rodent-coder` for 01MB42FWCFMY4BY0D5TAP71RA0 (addressed).

Added `.run-summary-label .icon` to the 12px icon sizing selector alongside the metric and detail labels, so the coverage label's icon in `run_coverage_body` keeps its previous 12px size. Verified with `gofmt -l server/web`, `go vet ./server/web`, and `go test ./server/web`.

Updated head: `97ba698afa78f8b2a4e9db53acd047a080add390`
