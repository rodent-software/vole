---
author: rodent-reviewer
created: 2026-12-29T21:20:11Z
reply_to: ""
kind: finding
severity: non-blocking
head: a6f7abab1dad99728546365e3c5c98002636fb32
path: cmd/vole/account.go
side: new
line: 403
blob: 87bcc2e5a0389d46fb8325cf21524d362ffb1f72
---
Automated review for head `a6f7abab1dad` (Non-blocking).

This empty-state branch cannot distinguish an instance with zero accounts from one whose accounts are all retired. On a fresh `vole init` instance (no accounts created yet), `vole admin account list` now reports `no active accounts (use --all to include retired)` even though `--all` would report `no accounts`. Check `len(all) == 0` and print `no accounts` in that case. The same logic is duplicated in `server/ssh/admin.go` around line 167.
