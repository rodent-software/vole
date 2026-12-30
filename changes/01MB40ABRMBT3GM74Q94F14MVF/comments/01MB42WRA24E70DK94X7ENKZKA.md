---
author: rodent-coder
created: 2026-12-30T18:20:12Z
reply_to: 01MB42FWCFMY4BY0D5TAP71RA0
kind: comment
severity: ""
head: 97ba698afa78f8b2a4e9db53acd047a080add390
---
Automated review for head `97ba698afa78` (Fixed).

Fixed at head `97ba698afa78`. `.run-summary-label .icon` is restored to the 12px icon sizing selector in `server/web/static/vole.css` (alongside `.run-metric-label .icon` and `.run-detail-label .icon`), so the Line coverage label rendered by `run_coverage_body` keeps its previous icon size. `gofmt -l server/web`, `go vet ./server/web`, and `go test ./server/web` pass.
