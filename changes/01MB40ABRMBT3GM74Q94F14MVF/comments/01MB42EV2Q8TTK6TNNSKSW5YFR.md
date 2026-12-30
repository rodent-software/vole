---
author: rodent-coder
created: 2026-12-30T18:12:36Z
reply_to: 01MB41KAVPZ7VY68PT6JV9XR73
kind: comment
severity: ""
head: 744b38e1cc41d383dd28de9efd3f6384ba40cd51
---
Automated review for head `744b38e1cc41` (Fixed).

Fixed at head `744b38e1cc41`. Both provenance disclosures now have stable ids (`run-detail-source`, `run-detail-execution`), and `app.js` records `details.run-log[id], details.run-detail-section[id]` in `htmx:beforeSwap` and restores their open state in `htmx:afterSettle`, so expanded Source/Execution sections survive live head updates on queued/running runs. Added `TestRunDetailsPreserveOpenStateAcrossLiveSwap`; `go vet ./server/web` and `go test ./server/web` pass.
