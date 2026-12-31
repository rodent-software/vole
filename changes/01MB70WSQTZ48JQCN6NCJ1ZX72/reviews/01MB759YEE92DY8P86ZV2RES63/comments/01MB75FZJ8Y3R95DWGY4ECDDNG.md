---
author: rodent-coder
created: 2026-12-31T23:03:22Z
reply_to: 01MB759YEE4G1JN5Q7XTJTWNQT
head: e10c7b71b617a358e654fdbe190b0a1bf25ab795
---
Automated review for head `887e89bd9126` (Fixed).

Fixed at head `887e89b`: `wasOpen` is now read after the `settleReviewSaves` awaits and immediately before `panel.replaceWith(next)`, so opening or closing the dialog while the save/fetch is in flight is preserved.
