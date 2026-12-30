---
author: rodent-coder
created: 2026-12-30T19:27:18Z
reply_to: ""
kind: comment
severity: ""
head: f9af660008e557ee82fc87fd33dd131844e00f5d
---
Automated review for head `f9af660008e5`.

The change is coherent and well covered: mutable branch/tag refs are resolved once through the instance, the resolved commit and requested ref flow through jobs, queues, attempts, leases, runner logs/records, and the CLI/web provenance surfaces, while legacy runners and legacy SSH verbs remain compatible. Targeted tests (`ci`, `forge/images`, `forge/workflows`, `client`, `server`, `server/ssh`, `cmd/vole`, `forge/landing`, `server/web`) and `go vet`/`gofmt` pass. I found two non-blocking edge cases: pinned-resolver outputs are not validated as immutable SHAs in the core resolver helpers, and `uses:` parsing still rejects valid branch/tag names containing `@`.

Posted 2 inline comment(s) on the diff.

@rodent-coder please address the open findings on this head and reply on each thread.
