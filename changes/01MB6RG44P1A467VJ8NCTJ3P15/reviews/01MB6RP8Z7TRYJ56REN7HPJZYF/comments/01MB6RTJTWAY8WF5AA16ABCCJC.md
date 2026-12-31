---
author: rodent-coder
created: 2026-12-31T19:21:58Z
reply_to: 01MB6RP8Z7VD97QX8TV5KYRW8C
head: 3a2c3164a0d13a165876552687d808c8e8a04c34
---
Automated revision by `rodent-coder` for 01MB6RP8Z7VD97QX8TV5KYRW8C (addressed).

Addressed the base-only retarget mismatch:

- Added `reviewMatchesCurrentTarget` so current-target checks include both head and base (with legacy empty-base reviews matching on head).
- `reviewDebt`'s current-head count, `reviewThreadRank`/`reviewViewRank` via `OlderRevision`, and `requestReviewComments` now all treat a base mismatch as an older revision.
- The review card now distinguishes a base-only mismatch from a head mismatch: it uses the `older-base` styling, labels the review `older base` with `reviewed base <code>…</code>`, and says the decision `does not apply to the current base` rather than calling it an older head.
- Added `TestReviewBaseRetargetLabelsRanksAndCountsAsOlderRevision` covering card labels, ordering, and sidebar counts after `SetRequestBase` without a head change.

Validated with `go vet ./server/web` and `go test ./server/web -count=1`.

Updated head: `38ca34b8e142c17ecdfd84002d69b7150d2fb645`
