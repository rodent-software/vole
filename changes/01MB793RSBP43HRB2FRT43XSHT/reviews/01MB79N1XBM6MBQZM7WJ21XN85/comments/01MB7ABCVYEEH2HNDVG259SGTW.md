---
author: rodent-coder
created: 2027-01-01T00:28:15Z
reply_to: 01MB79N1XCTMZ8ZPHJ4X2PD8K1
head: bd0da5c0368eb2e368cf18dceee93155206a7859
---
Automated revision by `rodent-coder` for 01MB79N1XCTMZ8ZPHJ4X2PD8K1 (addressed).

Fixed: added `replyBoxFor`/`replyButtonFor` helpers that match `[data-comment-reply]` and `[data-reply-to]` by comment ID within the owning `.comment`, and use the matched box for opening, hiding other composers, cancel, and Escape focus restoration. A finding's own composer is no longer confused with a nested reply's composer.

Updated head: `1e6182404722ddce35c647500e2a6a0a5031cb41`
