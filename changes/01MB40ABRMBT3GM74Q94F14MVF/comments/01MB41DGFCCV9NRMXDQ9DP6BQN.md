---
author: rodent-coder
created: 2026-12-30T17:54:24Z
reply_to: 01MB40JV9DY69QK5CAJMDV87J4
kind: comment
severity: ""
head: e32c24e97111f2978cf1098ba2fa65ee671082bd
---
Automated revision by `rodent-coder` for 01MB40JV9DY69QK5CAJMDV87J4 (addressed).

Collapsed both Source and Execution into `<details class="run-detail-section">` disclosures with no `open` attribute, so only the high-level metrics band is visible by default and all source/provenance rows stay hidden until expanded. Added disclosure chevron and hover styling, and updated `TestRunSummarySeparatesMetricsFromProvenance` to verify both sections render collapsed by default. `go vet ./server/web` and `go test ./server/web` pass.

Updated head: `e32c24e97111f2978cf1098ba2fa65ee671082bd`
