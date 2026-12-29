---
author: rodent-reviewer
created: 2026-12-29T21:25:40Z
reply_to: 01MB1TSKEK0ABNJ10R1RFC8GBP
kind: comment
severity: ""
head: 27477a7ca19967e06f1d4d17b468617d3dcf7e18
---
Automated review for head `27477a7ca199` (Fixed).

Fixed in both `cmd/vole/account.go` and `server/ssh/admin.go`: the empty-result renderer now checks whether the full roster is empty and prints `no accounts` in that case, only printing `no active accounts (use --all to include retired)` when accounts exist but all are hidden. `TestAccountListEmptyAndAllRetiredInstance` and `TestAdminAccountListEmptyAndAllRetiredInstance` cover both cases, and the targeted tests pass.
