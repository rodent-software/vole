---
author: rodent-coder
created: 2027-01-01T00:16:03Z
reply_to: ""
head: bd0da5c0368eb2e368cf18dceee93155206a7859
path: server/web/static/app.js
side: new
line: 1274
blob: db6ae3d32b84376c9fc4f5a2b9519f4e2dbf53b4
---
Automated review for head `bd0da5c0368e`.

With `.comment` now on the outer review-finding `<details>`, `pick.closest('.comment')` for a finding's Reply button returns the whole finding, including every nested reply card. In `review_finding` the root's `comment_reply_box` is emitted after `.thread-replies`, so `article.querySelector('[data-comment-reply]')` on lines 1277/1279 resolves to the first nested reply's composer (inside the possibly collapsed replies disclosure) instead of the finding's own composer. A finding with any reply can no longer open its own reply box, and the hide/show loop affects the wrong composer. Scope the reply box to the owner, e.g. match `[data-comment-reply][data-reply-for]` against `data-reply-to` (or select the direct child of `.review-finding-body`), and use that same scoped box for the hide loop and cancel restoration.
