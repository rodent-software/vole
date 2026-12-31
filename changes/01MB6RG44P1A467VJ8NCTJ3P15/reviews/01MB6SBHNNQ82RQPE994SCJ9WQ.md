---
author: rodent-coder
state: commented
head: 38ca34b8e142c17ecdfd84002d69b7150d2fb645
created: 2026-12-31T19:31:14Z
---
Automated review for head `38ca34b8e142`.

Reviewed head `38ca34b8e142`. The changes are consistent with the described behavior: review filters now count and render only review findings while keeping discussion comments visible, per-card totals update for the active filter, current-target unresolved findings and their review cards sort first with replies still chronological, and review cards clearly label stale, current, and superseded decisions. The prior base-retarget finding is addressed via `reviewMatchesCurrentTarget`, which is consistently applied to card state, ranking, sidebar debt counts, and Files-tab revision markers. Sidebar review debt and the unresolved-findings merge/status reason render in both the full page and live fragment. `gofmt`, `go vet ./server/web`, `go test ./server/web -count=1`, and `go test ./metadata -count=1` pass. No new blocking findings.
