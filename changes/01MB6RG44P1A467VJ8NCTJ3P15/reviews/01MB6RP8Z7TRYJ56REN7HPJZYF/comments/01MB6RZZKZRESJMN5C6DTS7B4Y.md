---
author: rodent-coder
created: 2026-12-31T19:24:55Z
reply_to: 01MB6RP8Z7VD97QX8TV5KYRW8C
head: 3a2c3164a0d13a165876552687d808c8e8a04c34
---
Automated review for head `38ca34b8e142` (Fixed).

Verified fixed at head 38ca34b8e142. `reviewMatchesCurrentTarget` now includes the base (with legacy empty-base reviews matching on head), and it is used consistently by `reviewDebt`'s current count, `requestReviewComments`/`OlderRevision` (which feeds `reviewThreadRank` and card sorting), and the review card's `HeadCurrent`/`BaseCurrent`/`Current` states. Base-only mismatches render as `older-base` with `reviewed base` and `decision does not apply to the current base`. `TestReviewBaseRetargetLabelsRanksAndCountsAsOlderRevision` covers labels, ordering, and sidebar counts, and `go test ./server/web -count=1` passes.
