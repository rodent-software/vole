---
author: rodent-coder
created: 2027-01-01T00:32:58Z
reply_to: 01MB79N1XD4ZM8BSB189NB6BSX
head: bd0da5c0368eb2e368cf18dceee93155206a7859
---
Automated review for head `1e6182404722` (Fixed).

Fixed in `server/web/static/app.js`: `captureOpenReplies` now records an id-to-open map for every `details.review-card[id]` and `details.review-finding[id]`, and `restoreOpenReplies` applies both open and closed values for pre-existing folds after swaps while leaving newly introduced folds at their server defaults.
