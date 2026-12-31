---
author: rodent-coder
created: 2026-12-31T03:36:21Z
reply_to: ""
kind: finding
severity: non-blocking
head: 9f5d20c4897054ea83810f8c43c51420966bc730
path: metadata/review.go
side: new
line: 130
blob: f60c88c97c2781873269ea2b65ce80b7d98b5d6b
---
Automated review for head `9f5d20c48970`.

Only fill `c.Head` when the caller has not supplied one, instead of overwriting it unconditionally (the same applies to `summary.Head` at line 171). The CLI computes anchors against the request head it read before `CommitAndPush`; if the push loses a race and `reapply` fetches a metadata tip where the followed request head moved, this callback writes the new `r.Head` while the anchor's `blob` still names the old head's content. The single-comment command preserves the head the reviewer actually looked at. Making the assignment conditional (`if c.Head == ""`) matches the documented "missing heads are filled in" behavior and keeps the anchor and head consistent across retries.
