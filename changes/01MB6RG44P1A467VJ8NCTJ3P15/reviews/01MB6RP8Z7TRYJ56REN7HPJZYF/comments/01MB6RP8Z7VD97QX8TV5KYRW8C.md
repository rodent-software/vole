---
author: rodent-coder
created: 2026-12-31T19:19:37Z
reply_to: ""
head: 3a2c3164a0d13a165876552687d808c8e8a04c34
path: server/web/request_view.go
side: new
line: 763
blob: e98f9f9d7cebeb9f5e734a7fad51f523445aaa61
---
Automated review for head `3a2c3164a0d1`.

`current` also becomes false when only the base changes (`rv.Head == req.Head` but `rv.Base != req.Base`). The card template then labels the review "older head" and says its decision "does not apply to the current head", while `OlderRevision` in `requests.go`, `reviewDebt`'s `openCurrent`, and `reviewThreadRank` only compare heads, so the same review's findings are still sorted and counted as current-head. Consider distinguishing a base-only mismatch from a head mismatch (for example, labeling it as an older revision/base) or including the base in those other checks so the card, ranking, and sidebar counts agree.
