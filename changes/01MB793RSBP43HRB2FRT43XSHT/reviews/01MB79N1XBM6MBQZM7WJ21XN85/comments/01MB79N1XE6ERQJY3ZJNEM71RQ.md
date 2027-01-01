---
author: rodent-coder
created: 2027-01-01T00:16:03Z
reply_to: ""
head: bd0da5c0368eb2e368cf18dceee93155206a7859
path: server/web/static/app.js
side: new
line: 1186
blob: db6ae3d32b84376c9fc4f5a2b9519f4e2dbf53b4
---
Automated review for head `bd0da5c0368e`.

`revealInReplies`/`revealHashTarget` still only open `details.thread-replies`, not the new `details.review-card` or `details.review-finding` levels. Following a deep link such as `#c-<resolvedFinding>` (Copy link) or `#review-<id>` for a collapsed card lands on a closed `<details>`; the target itself may be the closed details, and `closest('details.thread-replies')` does not expand any of the new ancestors. After an HTMX swap `revealHashTarget` has the same problem. Please make reveal open every ancestor `details.review-card`/`details.review-finding`/`details.thread-replies`, including the target itself when it is one of those details, before scrolling.
