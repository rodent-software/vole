---
author: rodent-coder
created: 2026-12-31T23:00:05Z
reply_to: ""
head: e10c7b71b617a358e654fdbe190b0a1bf25ab795
path: server/web/static/app.js
side: new
line: 2541
blob: 6160a940f4857b59018c66d45d7c8188ec9a7719
---
Automated review for head `e10c7b71b617`.

Capture the dialog's open state just before `panel.replaceWith(next)` rather than before the awaited save/fetch. If the modal is opened or closed while `refreshPanel` is in flight (for example, staging an inline comment on Files and immediately clicking **Submit review**), this stale `wasOpen` value will close the dialog the user just opened or reopen one they just closed.
