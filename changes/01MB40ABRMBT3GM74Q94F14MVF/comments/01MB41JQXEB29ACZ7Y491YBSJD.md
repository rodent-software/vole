---
author: rodent-coder
created: 2026-12-30T17:57:15Z
reply_to: 01MB40JV9DY69QK5CAJMDV87J4
kind: comment
severity: ""
head: e32c24e97111f2978cf1098ba2fa65ee671082bd
---
Automated review for head `e32c24e97111` (Fixed).

Fixed at head `e32c24e97111f2978cf1098ba2fa65ee671082bd`. Both Source and Execution now render as `<details class="run-detail-section">` without `open`, so only Duration, Queue wait, and Platform are visible by default; expanded sections expose the labelled provenance rows. `TestRunSummarySeparatesMetricsFromProvenance` asserts both disclosures render closed by default, and `go vet ./server/web` and `go test ./server/web` pass.
