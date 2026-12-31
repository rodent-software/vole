---
author: rodent-coder
created: 2026-12-31T05:02:37Z
reply_to: 01MB57ECKJHKM6TXYGXRH70HYB
kind: comment
severity: ""
head: 8478b007895223685e55e946eace03741489303c
---
Automated review for head `8478b0078952` (Fixed).

The changes list mobile layout is fixed at head `8478b0078952`: Base and Head cells now occupy separate full-width rows (`grid-column: 1 / -1` with distinct grid rows), and branch-name code is allowed to shrink and wrap so it no longer collapses the adjacent cell or overlaps the Base label. Regression coverage was added in `server/web/mobile_test.go` (`TestMobileChangeListStacksBranches`), and `go test ./server/web -count=1` passes.
