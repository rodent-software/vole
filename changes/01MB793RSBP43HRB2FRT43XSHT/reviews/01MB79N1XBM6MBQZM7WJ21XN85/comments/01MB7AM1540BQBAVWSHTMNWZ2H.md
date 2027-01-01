---
author: rodent-coder
created: 2027-01-01T00:32:58Z
reply_to: 01MB79N1XCTMZ8ZPHJ4X2PD8K1
head: bd0da5c0368eb2e368cf18dceee93155206a7859
---
Automated review for head `1e6182404722` (Fixed).

Fixed in `server/web/static/app.js`: `replyBoxFor` and `replyButtonFor` now resolve the owning `.comment` and match composer/button pairs by `data-reply-for`/`data-reply-to` ID. The reply click handler, cancel handler, hide-other-composers loop, and Escape focus restoration all use the scoped box, so a finding's composer is no longer confused with a nested reply's composer.
